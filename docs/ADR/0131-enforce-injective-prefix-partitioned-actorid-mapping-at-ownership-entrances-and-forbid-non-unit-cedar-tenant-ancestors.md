---
title: 全主体種別の予約接頭辞付き単射 ActorID 写像を全所有権書き込み入口で強制し、非 unit Cedar エンティティの Tenant 祖先を禁止する
status: accepted
date: 2026-12-13
depends-on: ["0026", "0030", "0042", "0093", "0094", "0104", "0111"]
---

# 0131: 全主体種別の予約接頭辞付き単射 ActorID 写像を全所有権書き込み入口で強制し、非 unit Cedar エンティティの Tenant 祖先を禁止する

## コンテキスト

2026-12-13 のレビューにおいて、認可主体（`identity.Principal`）と葉パス所有権 `ActorID` および Cedar テナント階層との信頼境界に、次の 2 つの未閉鎖ギャップが確認された。いずれも将来採択予定のサーバ側認証・認可配線 ADR（[[0112]]、`proposed`）の採択・実装を待たずに、`core/identity`・`core/resource`・`core/resource/refcedar`・`core/wire` のライブラリ境界自体で閉じておくべき不変条件違反である。

1. **`ScopeResolver == nil` 既定経路および `Objects` 入口における所有権 `ActorID` 衝突と未検証**：
   - [[0030]] 決定 5 は `resource.Config.ScopeResolver` が `nil` のライブラリ利用時に、非空主体を `"<Type>:<ID>"`（空主体は `"system:anonymous"`）へ写像することを許容している（`core/resource/objects.go:41, 195-204`）。[[0093]] 決定 5.4 はこのうち `Nayutar::Unit` についてのみ `id.ActorID()`（`spiffe://...`）へ切り替え、`spiffe://` 接頭辞の偽称を遮断した（`core/resource/objects.go:42, 164-166, 184-186`）。
   - しかし [[0111]] 決定 1.1 で 7 種別の SPIFFE ID に対する正準 `ActorID`（`controller:<name>`・`controller:unit-placement`［[[0104]]］・`node:<node>`・`user:<user>`［および `user:<user>/<fieldManager>`］・`spiffe://...`・および `KindGate`/`KindLive` の空 `""`）が `core/identity/identity.go:494-514` と `spec/Nayutar/Identity.lean:135-147` に実装された現在、次の 3 経路で所有権偽称・衝突が生じる：
     - `identity.IsReservedPrincipalType`（`core/identity/identity.go:43-48`）は `"Nayutar::"` 接頭辞のみを検査するため、非 `Nayutar::` 主体（例：`Principal{Type: "controller", ID: "workload"}`、`Principal{Type: "controller", ID: "unit-placement"}`、`Principal{Type: "user", ID: "alice"}`、`Principal{Type: "node", ID: "n1"}`、`Principal{Type: "system", ID: "anonymous"}`）が `checkPrincipal` を通過し、`ScopeResolver == nil` 時に `"<Type>:<ID>"` として SPIFFE 由来 `ActorID` や `"system:anonymous"` と完全に衝突する。
     - 生結合 `"<Type>:<ID>"` は区切り文字 `:` をエスケープも長さ符号化もしないため、`Principal{Type: "a:b", ID: "c"}` と `Principal{Type: "a", ID: "b:c"}` のように異なる主体同士が同一 `ActorID` へ衝突する。さらに片側空主体（`Type != "" && ID == ""` 等）は `objects.go:195-200` で黙って `"system:anonymous"` へフォールバックする。
     - `ScopeResolver != nil` の場合でも、`resolveOwnership`（`core/resource/objects.go:175-194`）は `"spiffe://"` 接頭辞しか主体種別と照合しておらず、`controller:`・`node:`・`user:`・`system:`・`ext:` の偽称、URI フラグメント `#` の混入（[[0111]] 決定 1.1 で禁止）、および `ActorID` なし種別（`KindGate`・`KindLive`）の所有権取得を入口で阻止していない。
   - この結果、ある主体が別主体（コントローラ・スケジューラ・他利用者・匿名）の所有する葉を改変・退役・`Adopt` / `Release` できる潜在的な権限昇格経路が残っている。

2. **Cedar 静的エンティティ構築における非 `Nayutar::Unit` エンティティの `Nayutar::Tenant` 祖先未禁止**：
   - `core/resource/refcedar/refcedar.go:40-98` の `refcedar.New` は、静的 `entities` の親グラフに対して循環安全な `validateTransitiveTenants`（`refcedar.go:100-129`）を呼び出しているが、その対象を `Nayutar::Tenant`（`:63-73`）と `Nayutar::Unit`（`:74-88`）の 2 型のみに限定している。また `:78` は [[0111]] で全 7 種別を受理するようになった `identity.Parse` を直接呼んでおり、`parsedID.Kind() == identity.KindUnit` を検査していないため、非 `unit` SPIFFE URI（例：`Nayutar::Unit::"spiffe://<td >/user/alice"`）を持つ静的エンティティも構築時に素通りする。
   - そのため、`Nayutar::User`・`Nayutar::Group`・`Nayutar::Controller`・`Nayutar::Node`・あるいは `Nayutar::` 外の任意型（`User`・`Group`・`ServiceAccount` 等）が直接または推移的に `Nayutar::Tenant` 祖先を持っていても `refcedar.New` が受理してしまう。クラスタ横断の非 `unit` 主体（`IsTenantScoped() == false`、[[0111]] 決定 1.1）が `principal in Nayutar::Tenant::"<t>"` を満たし得る構造的抜け穴となる。
   - 一方、2026-12-13 のレビューで議論された「`Nayutar::Unit` 要求時に `requestEntities` が `Nayutar::Tenant::"<id.Tenant()>"` を空の親・空の属性で上書き合成する動作」（`core/resource/refcedar/refcedar.go:302-307`）は、静的 `Nayutar::Tenant` エンティティによる親グループや属性の詐称を防ぐための **[[0093]] 決定 5.2・5.5.1 の必須要件**であり（`core/resource/refcedar/refcedar_test.go:980-993` が固定）、撤去してはならない。

3. **保護された Lean モデル閉包との関係**：
   - [[0042]] により `spec/Nayutar/Ownership.lean` は `spec/Nayutar/Statements/Ownership.lean:1`・`spec/Nayutar/Statements.lean:8` から import されるユーザー所有の保護モデルであり（`.claude/settings.json:37`、`spec/comparator.json:58-73` の 16 定理）、`ActorID` は制御文字を含まない非空文字列（`spec/Nayutar/Ownership.lean:15, 20-24`、`core/resource/ownership/types.go:260-278`）として意図的に抽象化されている。
   - これに対し、`spec/Nayutar/Identity.lean` は `Statements/` の推移的 import 閉包外（[[0093]] 決定 7.4、`.claude/settings.json:26-48` に非掲載）であり、`nayutar-drt identity` の実行可能モデルとしてエージェントが拡張・DRT 照合できる。

## 決定

[[0030]] 決定 5 および [[0093]] 決定 4.1（非 SPIFFE 暫定経路の `expectedTD` 適用境界）・5.4・5.5.1 の既存本文は書き換えず、`depends-on` による条項単位の改定として、**「主体から所有権 `ActorID` への予約接頭辞付き単射写像と全 8 所有権書き込み入口での検証強制」および「Cedar における `Nayutar::Tenant` 祖先保持可能エンティティ型の限定」**を次のとおり固定する。なお [[0093]] 決定 5.2・5.5.1 が定める `Nayutar::Unit` 要求時の `Nayutar::Tenant` 上書き合成および [[0111]] 決定 1.1 の `IsReservedPrincipalType` 原子的適用要件は変更しない。

### 1. 6 つの予約接頭辞による `ActorID` 名前空間分割と単一・単射の既定写像（`core/identity`、[[0030]] 決定 5・[[0093]] 決定 5.4 改定）

1. **互いに接頭辞非重複な 6 予約接頭辞の固定**：
   - `core/identity` に次の 6 定数と判定関数 `IsReservedActorPrefix(actor string) bool`、および長さ上限 `MaxActorIDLen = MaxIDLen`（2048 バイト）を定義する。いずれも小文字 ASCII で `:` または `://` で終端し、どの接頭辞も他の接頭辞の接頭辞にならないため構文上完全に互いに素である。

   | 予約接頭辞定数 | 文字列 | 生成できる唯一の主体種別と正準形 |
   | --- | --- | --- |
   | `ActorPrefixSPIFFE` | `"spiffe://"` | 検証済み `KindUnit` のみ：`spiffe://<td >/tenant/<tenant>/unit/<unit>`（[[0093]] 不変） |
   | `ActorPrefixController` | `"controller:"` | 検証済み `KindController`（`controller:<name>`、`<name>` は RFC 1123 ラベルかつ `unit-placement`・`live` 禁止、[[0111]]）および検証済み `KindScheduler`（`controller:unit-placement`、[[0104]]・[[0111]]）のみ |
   | `ActorPrefixNode` | `"node:"` | 検証済み `KindNode` のみ：`node:<node>`（`<node>` は RFC 1123 ラベル、[[0111]]） |
   | `ActorPrefixUser` | `"user:"` | 検証済み `KindUser` のみ：`user:<user>`（既定）または `user:<user>/<fieldManager>`（`<fieldManager>` は RFC 1123 ラベル 1–63B、`ID.UserActorID(fieldManager)` で生成；[[0111]]） |
   | `ActorPrefixSystem` | `"system:"` | 完全空主体 `Principal{}` に対する `"system:anonymous"` のみ（[[0112]] 採択・実装による匿名廃止後は全面禁止） |
   | `ActorPrefixExternal` | `"ext:"` | 非 SPIFFE 非空主体のみ：`"ext:<len(Type)>:<Type>:<ID>"`（`<len(Type)>` は `p.Type` の UTF-8 バイト長を表す十進整数） |

   - `KindGate` および `KindLive` は [[0111]] 決定 1.1 のとおり `id.ActorID() == ""` であり、いかなる接頭辞の所有権 `ActorID` も持たない。
   - `ValidateUserFieldManager(fm string) error`（`keyspace.ValidateTenant(fm)` と同一の RFC 1123 ラベル 1–63 バイト）および `(id ID) UserActorID(fieldManager string) (string, error)`（`id.Kind() == KindUser` のみ受理、空なら `"user:" + id.User()`、非空なら `ValidateUserFieldManager` 通過時のみ `"user:" + id.User() + "/" + fieldManager`、`#` や `/` や不正ラベルは拒否）を追加する。
   - 新規番兵エラー `ErrNoActorID`（所有権アクタを持たない種別 `KindGate`/`KindLive`）および `ErrActorMismatch`（主体と `ActorID` の束縛・接頭辞違反）を `core/identity` に追加する。

2. **単一の全域的（妥当な所有権アクタ主体上）・種別間非衝突・単射な既定写像 `DefaultActorID(p Principal, expectedTD TrustDomain) (string, error)`**：
   - 生結合 `principal.Type + ":" + principal.ID`（`core/resource/objects.go:199`）を廃止し、すべての既定 `ActorID` 解決を `core/identity.DefaultActorID` へ一本化する。検査順序（エラー優先順位）を次のとおり固定する：
     1. `strings.HasPrefix(p.Type, "Nayutar::") && !isKnownPrincipalType(p.Type)`（未登録・非主体の `Nayutar::*` 型、例：`Nayutar::Tenant`・`Nayutar::Object`・`Nayutar::Group`・`Nayutar::Action`）→ `ErrUnknownKind`。
        - **設計上の責務分離**：既存の `FromPrincipal`（`core/identity/identity.go:381`）と同様に、`core/identity` の純粋写像自体は全 7 既知種別を扱えるようにし、`IsReservedPrincipalType`（`identity.go:43-48`、[[0111]] 決定 1.1 の原子的適用要件により [[0112]] まで 5 非 `Unit`/非 `User` 種別を拒否）は 3 実行境界（`Objects.checkPrincipal`・`refcedar.Authorizer.Authorize`・`wire.Handler.authorizePrincipal`）で先行強制する。これにより、[[0112]] より前でも全 7 種別の写像と `KindGate`/`KindLive` の `ErrNoActorID` を `core/identity` 単体試験・ファズ試験・`nayutar-drt identity` で到達可能かつ機械照合可能にする。
     2. `p.Type == "" && p.ID == ""` → `"system:anonymous"`。
     3. `(p.Type == "") != (p.ID == "")`（片側空主体） → `ErrInvalidPrincipal`（現行 `objects.go:195-200` の匿名フォールバックを塞ぐ）。
     4. `p.Type` または `p.ID` が不正 UTF-8、ASCII 制御文字（`0x00..0x1F`, `0x7F`）、URI フラグメント `'#'`（`0x23`、[[0111]] 決定 1.1 禁止）、または ASCII 空白 `0x20` のみで構成される場合、もしくは非 `Nayutar::Unit` 主体で `strings.HasPrefix(p.Type+":"+p.ID, "spiffe://")` を満たす場合 → `ErrInvalidPrincipal`。（ASCII 空白のみを検査対象とするのは、`\t`/`\n`/`\r` が制御文字検査で既に弾かれ、かつ Go `strings.TrimSpace` と Lean `Char.isWhitespace` の非 ASCII 空白差異を避けて DRT 厳密一致を保つためであり、また `"ext:<len>:"` 接頭辞の存在により出力は常に `ownership.ValidateActorID` と `Ownership.lean` の `validActor` の双方を満たす。）
     5. SPIFFE 主体経路：`p.Type == PrincipalTypeUnit`、または `isKnownPrincipalType(p.Type)` かつ（`strings.HasPrefix(p.ID, "spiffe://")` または `p.Type != PrincipalTypeUser`）のとき、`id, err := FromPrincipal(p, expectedTD)` を実行する。失敗ならその誤り（ゼロ値 `expectedTD` は `ErrInvalidTrustDomain`）を返し、`id.ActorID() == ""`（`KindGate`・`KindLive`）なら `ErrNoActorID` を返し、それ以外は `id.ActorID()` を返す。
     6. 非 SPIFFE 主体経路（非 `Nayutar::` 型、および [[0112]] 適用まで暫定維持する非 SPIFFE の `Nayutar::User`）：`actor := fmt.Sprintf("ext:%d:%s:%s", len(p.Type), p.Type, p.ID)` を構成し、`len(actor) > MaxActorIDLen` なら `ErrInvalidPrincipal`、そうでなければ `actor` を返す。
   - **`expectedTD` 検証境界の明示（[[0093]] 決定 4.1 の適用範囲明確化）**：
     - Go の `TrustDomain` は非公開フィールドを持つため、正当な値以外はゼロ値 `TrustDomain{}` のみであり、すべての SPIFFE 主体経路（手順 5）では従来どおり `FromPrincipal` がゼロ値 `expectedTD` を `ErrInvalidTrustDomain` で fail-closed 拒否する。一方、[[0112]] 適用まで暫定維持する完全空主体（手順 2）および非 SPIFFE 経路（手順 6）は `expectedTD` を参照しないため、既存の `Config.TrustDomain` 未設定ライブラリ利用（例：`core/resource/objects_ownership_test.go:351-369` の `withTrustDomain=false` 試験）を壊さないようゼロ値 `expectedTD` を許容する。`nayutar-drt identity`（Lean は生 `String` を受ける）では `expected_td` に空文字列 `""` または `ParseTrustDomain` 合格値のみを渡す（非空不正 `expected_td` は手順 5 のみで `invalid_trust_domain` を返す）。
   - **単射性・非衝突性の不変条件**：
     - 6 接頭辞が互いに接頭辞非重複であること、`KindController` が `"unit-placement"` と `"live"` を禁止していること（`core/identity/identity.go:141-143`）、`user:<user>/<fm>` の `<user>`（DNS サブドメイン）と `<fm>`（RFC 1123 ラベル）がともに `/` を含まないこと、および `ext:<len(Type)>:<Type>:<ID>` が先頭十進バイト長により `(p.Type, p.ID)` を一意に復号できることから、**異なる主体種別は絶対に同一 `ActorID` へ写像されず、種別内でも `KindScheduler`（[[0104]] により意図的に `controller:unit-placement` へ単一集約）を除く全主体について写像は厳密に単射である**。

3. **検証オラクル（決定 1）**：
   - `core/identity/identity_test.go` に全主体種別横断の衝突否定・単射性テスト（`TestDefaultActorIDCrossKindDisjointAndInjective`：`{Type:"controller", ID:"workload"}`・`{Type:"controller", ID:"unit-placement"}`・`{Type:"user", ID:"alice"}`・`{Type:"node", ID:"n1"}`・`{Type:"system", ID:"anonymous"}`・`{Type:"ext", ID:"4:user:alice"}`・`{Type:"a:b", ID:"c"}` vs `{Type:"a", ID:"b:c"}`・非 SPIFFE `Nayutar::User` vs SPIFFE `KindUser`・片側空主体・`#` 混入・`KindGate`/`KindLive` 拒否・2048B 境界）を追加する。
   - `core/identity/fuzz_test.go` に `FuzzDefaultActorIDInjective` を追加し、任意 2 主体対 `(p1, p2)` の非衝突性（`KindScheduler` 集約を除く）および受理結果が必ず `ownership.ValidateActorID` を満たすことを検証する。
   - `spec/Nayutar/Identity.lean` に `isReservedPrincipalType`・`isReservedActorPrefix`・`validateUserFieldManager`・`ID.userActorID`・`defaultActorID`・`validateActorBinding` を追加し、`nayutar-drt identity`（`spec/Nayutar/Drt/Identity.lean`・`core/drt/identity_drt_test.go`）に `default_actor_id`・`user_actor_id`・`validate_actor_binding` 操作を加えて Go と Lean の完全一致を機械照合する。

### 2. `ScopeResolver == nil` の扱いと全 8 所有権書き込み入口における `ActorID` 結合検証（`core/resource`・`core/wire`、[[0030]] 決定 5・[[0093]] 決定 5.4–5.5・[[0094]]）

1. **`ScopeResolver == nil` は構築時拒否せず、`identity.DefaultActorID` へ一本化する**：
   - `core/resource.NewObjects(st, cfg)` はエラーを返さないライブラリ API 契約（`core/resource/objects.go:81`）を維持しつつ、`o.scopeResolver == nil` 時の `resolveOwnership`（`objects.go:195-204`）から生結合 `principal.Type + ":" + principal.ID` を完全に削除し、`identity.DefaultActorID(principal, o.trustDomain)` のみを呼ぶように改める。失敗時は `ownership.CodePolicyDenied`（`K401`）を返す。
   - `core/wire.New` の `Authenticate`・`Authorizer`・`ScopeResolver`・`TrustDomain` 一括必須化と匿名・非 SPIFFE 主体の撤去は [[0111]] 決定 1.1 の原子的適用要件および [[0112]] 決定 2.3 に委ねるが、それまでの間も `openWriteObjects`（`core/wire/handler.go:791-815`）経由で `Objects` の `DefaultActorID` と下記入口検証が必ず働くため、`wire.Handler` 上でも予約接頭辞衝突は起きない。

2. **主体と `ActorID` の厳格結合検証関数 `identity.ValidateActorBinding(p Principal, expectedTD TrustDomain, actor string) error` を全 8 所有権書き込み入口で強制する**：
   - `Objects` の全 11 書き込み入口（[[0052]]・[[0094]]・[[0126]]）のうち `principal` を受け取る **全 8 所有権書き込み入口**（`Create`・`Update`・`Patch`・`Apply`・`Prune`・`ApplyExact`・`Adopt`・`Release`、`core/resource/objects.go:596, 771, 933, 1144, 1223, 1279, 1606, 1611`；`UpdateStatus:871`・`PatchStatus:1042`・`Delete:1748` は [[0026]] 決定 9 により [[0112]] まで `principal` を取らない）は、すべて `resolveOwnership`（`objects.go:170`；呼び出し元 `:617, 792, 954, 1193, 1258, 1314` および `runResolve:1615` 内の `:1638`）を経由し、ストア読み取り・`checkRefs`・`Txn` より前に次を fail-closed 強制する（したがって [[0126]] の `Txn` 後フェンス再読込障害→`ErrReadFailed` 写像には影響しない）：
     1. **事前 `checkPrincipal`（`ScopeResolver` 呼び出し前、副作用ゼロ）**：`identity.IsReservedPrincipalType(principal.Type)`（[[0111]] 決定 1.1 の原子的適用要件を維持し、[[0112]] まで `Nayutar::Gate`/`Controller`/`Scheduler`/`Live`/`Node` を先行遮断）、片側空主体、非 `Nayutar::Unit` の `spiffe://` 偽装、ならびに SPIFFE 主体（`Nayutar::Unit`、および `isKnownPrincipalType` かつ `spiffe://` 接頭辞または非 `User` 既知型）に対する `FromPrincipal`・`CheckTenant`（`KindUnit` 時）・`id.ActorID() == ""`（`KindGate`/`KindLive`）の違反を、**`ScopeResolver` を 1 回も呼ばずに `K401`（`ownership.CodePolicyDenied`）で拒否**する。
     2. **解決後 `ActorID` 結合検証（`ScopeResolver != nil` と `ScopeResolver == nil` の双方に適用）**：
        - まず `ownership.ValidateActorID(actor)`（空・空白のみ・不正 UTF-8・制御文字 → 現行どおり `K101`）を検査する。
        - 次に **`identity.ValidateActorBinding(principal, o.trustDomain, string(actor))`** を呼び、違反時は **`K401`（`ownership.CodePolicyDenied`）**を返す。`ValidateActorBinding` は `DefaultActorID` と同一の主体前段規則（未登録 `Nayutar::*` 拒否・全 7 既知種別対応・非 SPIFFE 経路の `expectedTD` 扱い）に従ったうえで次のすべてを要求する：
          - `len(actor) <= MaxActorIDLen`（2048 バイト）かつ `'#'` を含まないこと。
          - **検証済み SPIFFE 主体**：`KindUnit` は `actor == id.ActorID()`、`KindController` は `actor == id.ActorID()`、`KindScheduler` は `actor == "controller:unit-placement"`、`KindNode` は `actor == id.ActorID()`、`KindUser` は `actor == id.ActorID()` または `actor == id.UserActorID(fm)`（`ValidateUserFieldManager(fm) == nil`）のみ許可。`KindGate`・`KindLive` は常に拒否。
          - **完全空主体 `Principal{}`**：`actor == "system:anonymous"` のみ許可。
          - **非 SPIFFE 非空主体**：`actor == fmt.Sprintf("ext:%d:%s:%s", len(p.Type), p.Type, p.ID)`（`DefaultActorID` の結果と完全一致）のみ許可。**これにより `ScopeResolver != nil` の経路を含め、非 SPIFFE 主体が `spiffe://`・`controller:`・`node:`・`user:`・`system:`・別主体の `ext:`・または任意の未接頭辞 `ActorID` を生成・詐称する経路を完全に封鎖する**（`ScopeResolver` が決定できるのは `ownership.Scope` と、検証済み `KindUser` に対する妥当な `fieldManager` 接尾辞のみとなる）。
   - **ワイヤ層 `core/wire` の多層防御整合**：`Handler.authorizePrincipal`（`core/wire/handler.go:397-424`）も、現行の `IsReservedPrincipalType` と `Nayutar::Unit` 検査に加え、片側空主体・非 `Nayutar::Unit` の `spiffe://` 偽装・および SPIFFE 形式 `Nayutar::User`（`strings.HasPrefix(principal.ID, "spiffe://")`）の `FromPrincipal` 失敗を全ルート振り分け前に HTTP `403 Forbidden`（`KindForbidden`）で遮断する。

3. **検証オラクル（決定 2）**：
   - `core/resource/objects_ownership_test.go` に全 8 入口（`Create`・`Update`・`Patch`・`Apply`・`Prune`・`ApplyExact`・`Adopt`・`Release`）横断の拒否・非衝突テストを追加する：
     - `TestObjectsDefaultActorIDNoCollisionAcrossPrincipalKinds`：`ScopeResolver == nil` で `{Type:"controller", ID:"workload"}`・`{Type:"user", ID:"alice"}`・SPIFFE `Nayutar::User`（`spiffe://cluster.local/user/alice`）・`{Type:"a:b", ID:"c"}`・`{Type:"a", ID:"b:c"}` が互いに異なる所有者として分離され、片方が所有する葉を他方が変更・退役しようとすると `K201` で拒否されること、また片側空主体と `spiffe://` 偽装主体が全 8 入口で `K401` 拒否されること。
     - `TestObjectsRejectsForgedActorIDAtAllEightEntrances`：`ScopeResolver != nil` が `controller:workload`・`controller:unit-placement`・`node:n1`・`user:alice`・`user:alice/bad#fm`・`user:alice/../bob`・`system:anonymous`・`spiffe://...`・別主体の `ext:...`・任意未接頭辞文字列・2049B 超文字列を返した場合、および検証済み `Nayutar::Unit` / SPIFFE `Nayutar::User` に対して不一致の `ActorID` を返した場合、全 8 入口がストア書き込みを行わず `K401`（空・制御文字は `K101`）で拒否すること、さらに事前拒否対象で `ScopeResolver` 呼び出し回数が 0 であること。
   - `core/wire/wire_ownership_test.go`・`core/wire/wire_test.go` に、HTTP/2 経由の片側空主体・`spiffe://` 偽装・不正 SPIFFE `Nayutar::User` および `ScopeResolver` 偽称 `ActorID` が全所有権サブリソースで HTTP `403`（`K401`）を返す試験を追加する。

### 3. Cedar エンティティ構築における `Nayutar::Tenant` 祖先許可規則（`core/resource/refcedar`、[[0026]] 決定 5・[[0093]] 決定 5.5.1 拡張）

1. **`Nayutar::Tenant` 祖先を持てるエンティティ型の限定規則**：
   - **静的 `entities`（`refcedar.New`、`core/resource/refcedar/refcedar.go:40-98`、および将来の [[0112]] `core/authz` 静的エンティティ読込器）**：
     - **`Nayutar::Tenant` を親または推移的祖先として持てる静的エンティティ型は `Nayutar::Unit` のみ**とする（かつ自身の `Nayutar::Tenant::"<id.Tenant()>"` を直接の親とする場合のみ許可し、異テナント祖先は直接・推移的を問わず禁止）。
     - **`Nayutar::Unit` 以外のすべての静的エンティティ**——`Nayutar::Tenant` 自身、`Nayutar::Group`・`Nayutar::User`・`Nayutar::Controller`・`Nayutar::Scheduler`・`Nayutar::Node`・`Nayutar::Gate`・`Nayutar::Live`、および `Nayutar::` 外の任意エンティティ型（`Group`・`User`・`ServiceAccount` 等）——は、**直接の親にも推移的祖先にも `Nayutar::Tenant` を一切含んではならない**。
     - 実装上、`refcedar.New` のループ（`refcedar.go:45-89`）で (i) すべてのエントリについて `uid == ent.UID` を強制し（現行は `Tenant`/`Unit` のみ検査）、(ii) `uid.Type == unitEntityType` の検査（`:78`）を `identity.Parse` から `identity.FromPrincipal(identity.Principal{Type: identity.PrincipalTypeUnit, ID: string(uid.ID)}, trustDomain)` へ改めて非 `KindUnit` SPIFFE URI を拒否し、(iii) `uid.Type != unitEntityType` である**すべてのエンティティ**に対して循環安全な `validateTransitiveTenants(cloned, uid, "")` を呼び出す（現行 `:70` の `tenantEntityType` 限定検査を全非 `unit` 型へ一般化）。これにより、非 `unit` 主体のテナント所属偽称だけでなく、`Nayutar::Unit` が中間グループ経由で（自テナントであっても）`Nayutar::Tenant` を推移継承する構成および非 `unit` SPIFFE ID を掲げる静的 `Nayutar::Unit` エントリも一括排除される。
   - **要求スコープの合成エンティティ（`requestEntities`、`core/resource/refcedar/refcedar.go:276-310`）**：
     - サーバが検証済み要求・アイデンティティから合成注入するテナント所属エンティティ（`Nayutar::Unit::"<canonical-spiffe-id>"` → 親 `Nayutar::Tenant::"<id.Tenant()>"`、および将来 [[0112]] でテナント親を付与する合成リソース `Nayutar::Object`・`Nayutar::Collection`［いずれも静的 `entities` 禁止］）のみが `Nayutar::Tenant` 親を持つ。
     - **[[0093]] 決定 5.2・5.5.1 の必須要件の維持**：`Nayutar::Unit` 要求時に `requestEntities`（`refcedar.go:302-307`）が `Nayutar::Tenant::"<id.Tenant()>"` を「親が空・属性が空」のエンティティで上書き合成する動作は**必ず維持する**。これにより静的 `entities` に非テナント親（例：`Nayutar::Group::"super"`）や任意属性を付けた `Nayutar::Tenant` が存在しても、`Nayutar::Unit` への権限伝播を遮断し続ける（`core/resource/refcedar/refcedar_test.go:980-993, 1107-1126`）。

2. **検証オラクル（決定 3）**：
   - `core/resource/refcedar/refcedar_test.go` に `TestNewRejectsNonUnitWithTenantAncestor` を追加し、`Nayutar::User`・`Nayutar::Group`・`Nayutar::Controller`・`Nayutar::Node`・`User`・`Group`・`ServiceAccount` が直接または多段グループ経由（循環グラフ含む）で `Nayutar::Tenant` 祖先を持つ場合、さらに `Nayutar::Unit -> Group -> Nayutar::Tenant`（同一テナント含む）、非 `KindUnit` SPIFFE URI を持つ `Nayutar::Unit`（例：`spiffe://cluster.local/user/alice`）、および非 `Unit`/非 `Tenant` エントリの `uid != ent.UID` がすべて `refcedar.New` でエラー拒否されることを検証する。
   - あわせて既存テスト `TestAuthorizeUnitPrincipalEnforcementAndInjection`（`refcedar_test.go:769`、特に `:980-993` のサブテスト `"static tenant entity cannot spoof extra parents or attributes"`）および `TestNewTransitiveTenantAncestry`（`refcedar_test.go:1019-1127`）が引き続きすべて合格することを確認し、`Nayutar::Unit` 要求時の `Nayutar::Tenant` 上書き合成が維持されていることを証明する。

### 4. ユーザー所有ファイル・Lean 保護モデル・`ownership` DRT・ファイル版 `kisage` の扱い

- **`spec/Nayutar/Ownership.lean`（ユーザー所有・保護対象）および `ownership` DRT**：`spec/Nayutar/Statements/Ownership.lean:1`・`spec/Nayutar/Statements.lean:8` の推移的 import 閉包に含まれ（`.claude/settings.json:37`、`spec/comparator.json:58-73` の 16 定理を保護）、`validActor`（`Ownership.lean:23-24`）・`core/resource/ownership/types.go:264-278` の `ValidateActorID`・`core/resource/ownership/ownership.schema.lkal:33-42`（`actors` は `min-length = 1` のみで接頭辞や最大長の制約なし）はいずれも「空／空白のみ・不正 UTF-8・ASCII 制御文字を除いた任意文字列」を受理する。6 予約接頭辞および `ext:<len>:<Type>:<ID>` はすべてこれらを無条件に満たすため、`core/resource/ownership.ValidateActorID`・`spec/Nayutar/Ownership.lean`・`ownership.schema.lkal`・`core/drt/ownership_drt_test.go`・`spec/Nayutar/Drt/Ownership.lean` は一切変更しない。
- **ファイル版 `kisage`（`config/dev.lkal`）との相互運用**：ローカル開発環境宣言 `config/dev.lkal` を照合する外部 `kisage` CLI／MCP サーバは、`KISAGE_HOST_CONFIG`（`~/.config/kisage/nayutar.json`）とローカル状態ストア（`~/.local/state/kisage/`）上で独自のアクタ ID を使って動作し、Nayutar の `core/identity`・`core/resource.Objects`・`core/wire` 経路を通らない（[[0013]] 決定 7 のとおり API サーバ版とは独立）。したがって本 ADR の 6 予約接頭辞および `ValidateActorBinding` が `kisage plan` / `kisage apply` を破壊することはない。
- **`spec/Nayutar/Identity.lean`（非保護・DRT モデル）**：`Statements/` の推移的 import 閉包外であり（[[0093]] 決定 7.4、`.claude/settings.json:26-48` に非掲載）、`spec/Nayutar/Drt/Identity.lean` のみが import する。したがって決定 1 の Lean モデル拡張と `nayutar-drt identity` 拡張はエージェント編集可能範囲に収まる。
- **結論**：本 ADR の実装において変更が必要となる**ユーザー所有ファイル（`spec/Nayutar/Statements.lean`・`spec/Nayutar/Statements/**`・`spec/Nayutar/Fixture*`・`spec/comparator.json`・`spec/Nayutar/Ownership.lean` を含む保護モデル閉包・`spec/lakefile.*`・`.claude/settings.json`）は 0 件である**（将来別 ADR で `spec/Nayutar/Identity.lean` 上の単射性・非衝突性定理を保護閉包へ昇格させる場合のみ、その ADR でユーザー所有ファイルの変更を扱う）。

### 5. スコープ構成（1 本の ADR としての採択・実装）

- **分割せず 1 本の ADR として採択・実装する**：本 ADR の決定 1–2（`core/identity`・`core/resource`・`core/wire`・`spec/Nayutar/Identity.lean` の `ActorID` 写像および全 8 入口検証）と決定 3（`core/resource/refcedar` の非 `Nayutar::Unit` 静的エンティティ `Nayutar::Tenant` 祖先禁止）は、同一レビューで発見された主体隔離ギャップであり、決定 3 を別 ADR へ切り出さず 1 本の ADR として一括採択・実装した。

## 根拠（調査結果・出典）

1. **内部不変条件（葉パス所有権の単一所有者排他と主体隔離）**：
   - [[0013]]・[[0030]] の葉パス所有権は「異なる実行主体は異なる `ActorID` を持ち、他者所有葉は `K201` で拒否される」ことを前提に安全性を成り立たせている。`core/resource/objects.go:195-200` の `principal.Type + ":" + principal.ID` は `:` が区切りと本体文字の両方に現れ得る非単射結合であり、かつ `core/identity/identity.go:494-514` が定める `controller:`・`node:`・`user:` および `objects.go:41` の `system:anonymous` と先頭一致衝突するため、単一所有者排他の前提が破れる。
   - 長さ接頭辞形式 `"ext:<len(Type)>:<Type>:<ID>"` は、先頭の十進 UTF-8 バイト長と直後の `:` により任意バイト列 `(Type, ID)` の境界を一意に復号できるため、エスケープ表や正規化規則を持たずに全域・単射かつ他 5 予約接頭辞と完全に素な表現を与える。Go の `len(p.Type)` と Lean 4 の `p.type.toUTF8.size` はともに UTF-8 バイト長であり、`nayutar-drt identity` で非 ASCII UTF-8 を含めて厳密一致を検証できる。
   - 現行 `core/resource/objects.go:150-168, 170-205` では `Objects` の主体を取る全 8 入口（`Create:596`・`Update:771`・`Patch:933`・`Apply:1144`・`Prune:1223`・`ApplyExact:1279`・`Adopt:1606`・`Release:1611`；`resolveOwnership` 呼び出し `:617, 792, 954, 1193, 1258, 1314, 1638`）が単一の `resolveOwnership`（`:170`）へ収束しているため、ここに `identity.DefaultActorID` と `identity.ValidateActorBinding` を置くことで全 8 入口を漏れなく保護できる。
2. **既存テスト・シミュレーション資産との整合**：
   - `git grep` で確認したとおり、製品ライブラリ側（`core/controller`・`core/work`・`core/resource`・`core/wire`）の非テストコードに `controller:unit-placement` をハードコードする箇所は `core/identity/identity.go:38` と `core/ca/spiffe.go:170` のみである（シミュレーション用ハーネス `core/sim/clustersim/ctrl_harness.go:107` を除く）。既存の試験およびシミュレーション用 `ScopeResolver`（`core/sim/clustersim/sim.go:466-481`、`core/sim/clustersim/ctrl_harness.go:94-113`、`core/controller/controller_test.go:47-66`、`core/controller/roc_stale_term_test.go:249`、`core/work/work_test.go:66-83`、`core/work/device_allocation_binding_test.go:455-464`、`core/work/workload_name_bound_test.go:204-206`、`core/resource/objects_apply_exact_test.go:40-50`、`core/resource/objects_ownership_test.go:28-43`、`core/resource/objects_adr0052_test.go:123`、`core/resource/objects_defaulted_test.go:93, 1247`、`core/resource/objects_term_fence_test.go:274`、`core/resource/schema_test.go:1335`、`core/resource/spec_validator_test.go:494, 658`、`core/wire/wire_ownership_test.go:40-57`、`core/wire/wire_apply_exact_test.go:58-70`、`core/wire/spec_validator_test.go:530`、`core/k8sdiff/scenarios_k8sdiff_test.go:290-301`）は非 SPIFFE 主体を用いているため、本 ADR 実装時に `identity.DefaultActorID(p, td)` を返す形（および `core/sim/clustersim/sim.go:1586-1589` 等の所有者比較値）へ揃えることで、テスト専用の迂回フラグ（bypass）を導入せずに本番と同一の厳格検証を通過できる。
3. **Cedar テナント隔離の不変条件と [[0093]] との両立**：
   - [[0093]] 決定 5.2・5.5.1 および [[0111]] 決定 1.1 により、7 主体型のうちテナント所属（`IsTenantScoped() == true`）は `Nayutar::Unit` のみであり、他の 6 主体型および `Nayutar::Group` はクラスタ横断エンティティである。`core/resource/refcedar/refcedar.go:63-88` が `validateTransitiveTenants` を `Tenant` と `Unit` のみに限っていたため、非 `Unit` 静的エンティティへの `Nayutar::Tenant` 親付与が素通りしていた。
   - 既存の `core/resource/refcedar/refcedar_test.go:980-993`（静的 `Nayutar::Tenant` の親 `Nayutar::Group::"super"` が要求時上書きで無効化されること）および `:1107-1126`（`Nayutar::Tenant` を含まないグループ循環の停止性）は、いずれも非 `Unit` エンティティが `Nayutar::Tenant` 祖先を持たないため、本 ADR の規則と完全に両立する。
4. **保護モデル閉包の確認**：
   - `spec/Nayutar/Statements.lean:1-12`・`spec/Nayutar/Statements/Ownership.lean:1`・`spec/comparator.json:58-73`・`.claude/settings.json:26-48` の実査により、`spec/Nayutar/Ownership.lean` は保護対象、`spec/Nayutar/Identity.lean` は閉包外であることを確認済み。

## 検討した代替案

1. **`NewObjects` または `wire.New` で `ScopeResolver == nil` を構築時拒否する**：
   - **不採用の理由**：`resource.NewObjects(st, cfg) *Objects`（`core/resource/objects.go:81`）はエラーを返さない公開シグネチャであり、多数のライブラリ単体試験・シミュレータが既定モードを利用する。仮に `wire.New` だけで `nil` を拒否しても、`Objects` 直接呼び出し側の `<Type>:<ID>` 衝突と `ScopeResolver != nil` 側の予約接頭辞偽称は残る。逆に `nil` 経路を `identity.DefaultActorID` へ一本化し、かつ全 8 入口で `ValidateActorBinding` を強制すれば、`nil` と非 `nil` の双方で衝突が構造上不可能になる。`wire.New` における `Authenticate`・`Authorizer`・`ScopeResolver`・`TrustDomain` の一括必須化は [[0111]] 決定 1.1 の原子的適用要件どおり [[0112]] に委ねる。
2. **本件の修正をすべて [[0112]]（`proposed`）の採択・実装まで先送りする**：
   - **不採用の理由**：[[0112]] は全 API の mTLS 認証・Cedar 認可・ノード制限・監査ログを含む大規模設計であり、未採択である。一方、ライブラリ境界の `ActorID` 衝突と `refcedar.New` の非 `unit` `Tenant` 祖先未禁止は現行コード上に実在する独立した不変条件違反であり、[[0112]] 実装後も多層防御としてそのまま必要になるため、先行して閉じるべきである。
3. **予約接頭辞・`#` 禁止・最大長検査を `core/resource/ownership.ValidateActorID` および `spec/Nayutar/Ownership.lean` へ押し込む**：
   - **不採用の理由**：`spec/Nayutar/Ownership.lean` は 16 個の保護定理を支えるユーザー所有ファイルであり、純粋な所有権代数（`Plan`・圧縮トライ・CAS プロトコル）自体は `ActorID` の内部接頭辞構造に依存しない。主体種別と `ActorID` の対応検査はもともと `Principal` を知らない `ownership` パッケージでは完結できない（`spiffe://` や `controller:` が正当な主体由来か判定不能）ため、`core/identity` と `core/resource.Objects` に置くのが責務分離と保護モデル最小変更の双方で優れる。
4. **`ext:` 符号化で長さ接頭辞ではなくエスケープ（パーセント符号化等）を用いる**：
   - **不採用の理由**：パーセント符号化は非正準表記（大文字／小文字 hex、不要エスケープ等）の拒否規則を別途設計・検証する必要があり、`core/identity` の自前パーサと `spec/Nayutar/Identity.lean` の双方を複雑化する。`ext:<len(Type)>:<Type>:<ID>` は 1 行の連結で全域・単射・正準形一意を同時に満たす。
5. **`refcedar` の `Nayutar::Unit` 要求時 `Nayutar::Tenant` 上書き合成（`refcedar.go:302-307`）を撤去する**：
   - **不採用の理由**：[[0093]] 決定 5.2・5.5.1 が明示的に要求するセキュリティ防御（静的 `Nayutar::Tenant` からの偽親・偽属性注入の遮断、および静的 `entities` が空でも `principal in Nayutar::Tenant::"<t>"` を評価可能にする保証）を破壊し、`core/resource/refcedar/refcedar_test.go:980-993` の既存契約に反する。
6. **静的 Cedar エンティティで `Nayutar::Group` や `Nayutar::User` に `Nayutar::Tenant` 祖先を持つことを許容する**：
   - **不採用の理由**：[[0111]] 決定 1.1 のとおり `Nayutar::User` や `Nayutar::Group` はクラスタ横断エンティティであり、`Nayutar::Tenant` 階層はワークロード（`Nayutar::Unit`）およびテナント資源の隔離境界を表す。非 `Unit` に `Tenant` 祖先を許すと、`principal in Nayutar::Tenant::"<t>"` ポリシーが意図せず非 `Unit` 主体や他テナント `Unit` の共有グループに適用される危険を生む（テナント単位の管理権限は [[0112]] のとおり `Nayutar::Group::"tenant-admin:<tenant>"` 等のグループ所属で表す）。

## 影響とトレードオフ

- **得るもの**：
  - `ScopeResolver == nil` と `ScopeResolver != nil` の双方において、非 SPIFFE 主体が `controller:`・`node:`・`user:`・`spiffe://`・`system:` や別主体の `ext:` を詐称する経路、および `<Type>:<ID>` の区切り衝突・片側空主体の匿名フォールバックが全 8 所有権書き込み入口で完全に消滅する。
  - `refcedar.New` で非 `Nayutar::Unit` エンティティが直接・推移的に `Nayutar::Tenant` 祖先を持つ構成が構築時に拒否され、[[0093]] の `Nayutar::Unit` 要求時 `Nayutar::Tenant` 上書き保護もそのまま維持される。
  - ユーザー所有の保護 Lean ファイル（`spec/Nayutar/Ownership.lean`・`Statements/`・`comparator.json`）を一切変更せず、`spec/Nayutar/Identity.lean` と `nayutar-drt identity` で機械照合できる。
- **失うもの・保存済み `/own/` データ互換性・移行コスト**：
  - **保存済み `/own/` データの互換性と移行不要の根拠**：`ScopeResolver == nil` 時に非 SPIFFE 主体が書き込む `/own/` の `ActorID` は `"User:alice"` 等から `"ext:4:User:alice"` へ変わる。仮に旧形式 `"<Type>:<ID>"` で書かれた `/own/` 記録がストアに残存していた場合、`ownership.Decode` は引き続き復号できる一方、同一主体からの後続書込は `"ext:<len>:<Type>:<ID>"` へ写像されるため**旧所有葉は孤立（orphaned）し、全変更・退役が `K201`（`ErrOwnershipConflict`）で拒否される**。さらに `Release` は現所有者一致を要求し（`core/resource/ownership/plan.go:1063`）、`Adopt` は他者所有葉の重複を `K201` で拒否するため（`plan.go:1014-1015`）、`ValidateActorBinding` 下では通常 API から旧所有葉を回収できず、`Delete` またはストア初期化でのみ回復できる。ただし現行リポジトリの `cmd/` に存在するのは `check-protected-theorems`・`dev-etcd`・`k8sdiff-record`・`lk-node`・`nayutar-harness` のみであり、API サーバ（`lk-gate`）バイナリも本番ストアデータも存在せず、`config/dev.lkal` は開発用 etcd 構成のみを宣言しファイル版 `kisage` は独立ストアを使うため、オンラインデータ移行は不要である（開発者が手動実験で `$XDG_STATE_HOME/nayutar/dev-etcd` に旧形式データを書いている場合のみローカルデータの初期化で足りる）。
  - **既存テスト・シミュレーションヘルパの同時更新**：`ScopeResolver != nil` で非 SPIFFE 主体に対して `"controller:..."`・`"User:..."`・`"ServiceAccount:..."` を返す既存シミュレーションおよびテストコード（`core/sim/clustersim/sim.go:466-481, 1586-1589`、`core/sim/clustersim/ctrl_harness.go:94-113`、`core/controller/controller_test.go`、`core/controller/roc_stale_term_test.go`、`core/work/work_test.go`、`core/work/device_allocation_binding_test.go`、`core/work/workload_name_bound_test.go`、`core/resource/objects_apply_exact_test.go`、`core/resource/objects_ownership_test.go`、`core/resource/objects_adr0052_test.go`、`core/resource/objects_defaulted_test.go`、`core/resource/objects_term_fence_test.go`、`core/resource/schema_test.go`、`core/resource/spec_validator_test.go`、`core/wire/*_test.go`、`core/k8sdiff/scenarios_k8sdiff_test.go`）は、`identity.DefaultActorID` を使う形へ同一実装 PR で更新する。
  - **[[0111]] 原子的適用要件との整合**：[[0111]] 決定 1.1 の原子的適用要件を維持するため、[[0112]] が採択・実装されるまで `Nayutar::Controller`・`Nayutar::Scheduler`・`Nayutar::Node`・`Nayutar::Gate`・`Nayutar::Live` は引き続き 3 実行境界の `IsReservedPrincipalType` で拒否される。一方 `core/identity` の `DefaultActorID`・`ValidateActorBinding` 自体は `isKnownPrincipalType` 基準で全 7 種別と `ErrNoActorID` を扱うため、`core/identity` 単体試験・ファズ試験・`nayutar-drt identity` で全 7 種別を先行検証でき、`Objects` 結合試験は SPIFFE `Nayutar::Unit` / `Nayutar::User` と非 SPIFFE 主体で検証し、残り 5 種別の `Objects` 結合試験は [[0112]] 配線時に有効化する。
- **検証ゲート**：
  - 実装完了時に `gofmt -l .`、`go vet ./...`、`go test -race ./...`（`core/boundaries_test.go` 含む）、`go test -tags drt ./core/drt`、`(cd spec && lake build)`、`check-protected-theorems`、`lake comparator`、`docdag validate && docdag lint --strict` の全通過を必須とする。

## 関連ADR

- [[0026]]：参照検査における `core/resource/refcedar` の Cedar 認可基盤（決定 5）。
- [[0030]]：葉パス所有権の実現。本 ADR は決定 5 の `ScopeResolver == nil` 既定写像（`"<Type>:<ID>"`）を `depends-on` による条項単位で改定し、`ownership` 純粋核および `Ownership.lean` の契約は維持する。
- [[0042]]：`Statements/` 推移的 import 閉包による製品 Lean モデル保護規則（`Ownership.lean` が保護対象であり、`Identity.lean` が閉包外である根拠）。
- [[0093]]：ワークロード SPIFFE ID と Cedar 主体・`ActorID` の 1 対 1 写像およびテナント詐称防止。本 ADR は決定 4.1 の `expectedTD` 適用境界（SPIFFE 経路は fail-closed 維持、非 SPIFFE 暫定経路は不参照）を明確化し、決定 5.4 を全 6 予約接頭辞へ拡張改定し、決定 5.5.1 の静的エンティティ検証を全非 `Nayutar::Unit` 型および `Nayutar::Unit` 種別厳密照合へ拡張する一方、決定 5.2・5.5.1 の `Nayutar::Unit` 要求時 `Nayutar::Tenant` 上書き合成を維持する。
- [[0094]]：8 番目の所有権書き込み入口 `ApplyExact` の追加（全 8 入口検証の対象；[[0052]]・[[0126]] の全 11 書き込み入口のうち `principal` を取る 8 入口が対象であり、[[0126]] の `Txn` 後フェンス再読込障害→`ErrReadFailed` 写像とは非干渉）。
- [[0104]]：スケジューラの単一 `ActorID` `controller:unit-placement` 集約（本 ADR の `controller:` 空間規則が維持する不変条件）。
- [[0111]]：7 種別 SVID → `ActorID` 対応表、予約コントローラ名（`unit-placement`・`live`）禁止、`#` フラグメント禁止、および `IsReservedPrincipalType` 原子的適用要件（決定 1.1）。
- [[0112]]（`proposed`、`depends-on` 外）：将来のサーバ側 SPIFFE mTLS 認証・全ルート Cedar 認可・`ScopeRegistry` 配線。本 ADR は [[0112]] の採択を待たずにライブラリ境界の `ActorID` 衝突と静的エンティティ `Tenant` 祖先ギャップを閉じ、[[0112]] 決定 1.1 の静的エンティティ不変条件（現行は `Nayutar::Unit` の異テナント祖先のみ禁止）も本 ADR 決定 3 の全非 `Nayutar::Unit` 禁止へ揃える前提を提供する。
