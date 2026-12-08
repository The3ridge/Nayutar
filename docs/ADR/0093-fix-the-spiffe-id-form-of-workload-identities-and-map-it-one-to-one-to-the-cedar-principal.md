---
title: ワークロードの SPIFFE ID 形式を固定し、純粋関数で Cedar の認可主体と 1 対 1 に対応づける
status: accepted
date: 2026-12-06
depends-on: ["0003", "0006", "0010", "0013", "0017", "0022", "0026", "0029", "0030", "0051", "0071", "0080"]
---

# 0093: ワークロードの SPIFFE ID 形式を固定し、純粋関数で Cedar の認可主体と 1 対 1 に対応づける

## コンテキスト

[[0080]] の決定 3 は、G1 以降のワークロードの暗号学的アイデンティティ標準形式として SPIFFE ID（`spiffe://<trust-domain>/tenant/<tenant>/unit/<unit>`）を採用し、[[0026]] の Cedar 認可エンジン（`cedar-go`）が評価する `Principal` エンティティと一意に対応づけることで、API アクセス認可・書き込み時 `Ref` 認可（[[0010]]）・将来の L4 mTLS 境界で単一の主体モデルを共有する方針を定めた。

しかし現行コードベースでは、主体表現と境界検査が未整備のままである。

- **自由形式の主体型**：`core/resource/refs/refs.go:559-562` の `refs.Principal{Type, ID}` は任意の非空文字列を許す。`core/resource/refcedar/refcedar.go:104, 131` は `req.Principal.Type` を `cedar.NewEntityType` で検証せずそのまま `cedar.EntityType(req.Principal.Type)` へ変換しており、`req.Principal` が名指すテナントと `req.Tenant` の一致検査も無い。
- **エンティティ階層の欠如**：`core/resource/refcedar/refcedar.go:143-157, 164-174` の `requestEntities` は対象リソース `Nayutar::Object` だけを動的に注入し、主体側の構造化エンティティ（`tenant` 親エンティティや属性）を提供していない。
- **所有権 ActorID の導出**：`core/resource/objects.go:95-128` の `resolveOwnership` は `ScopeResolver` 未設定時に `principal.Type + ":" + principal.ID`（空なら `system:anonymous`、`objects.go:38`）を `ownership.ActorID` とする。`core/resource/ownership/types.go:261-278` の `ValidateActorID` は非空・妥当 UTF-8・ASCII 制御文字禁止のみを検査し、SPIFFE ID との対応規約を持たない。
- **ワイヤ層の認証フックと未配線経路**：`core/wire/handler.go:37-49, 265-339` は全要求で `authenticateRequest` を実行するものの、`Authenticate == nil` では `DefaultPrincipal` にフォールバックし、得られた `principal` を `handleCreate`・`handleUpdate`・`handlePatch`・`handleApplyOrPrune`・`handleResolve` にしか渡していない（`Get`・`List`・`Watch`・`Delete`・`UpdateStatus`・`PatchStatus`・`Explain` では無視される）。
- **認証 ADR との境界**：[[0051]] の決定 2(a)〜(d) は、ワイヤ層の認証、`ControllerScope` からの `ScopeResolver` 導出、`UpdateStatus`・`PatchStatus`・`Delete`・読み取り・watch への主体導入（[[0026]] 決定 9 の置き換え）、および `ScopedClient` を通さない否定試験を G1 の認証 ADR に委ねている。

認証基盤（SPIRE か組み込み発行器か、SVID 形式とローテーション、mTLS、全ルート認可）を設計する前に、SPIFFE ID の厳格な文法・正準形・種別名前空間・トラストドメイン境界・Cedar 主体および所有権 `ActorID` への 1 対 1 写像・テナント詐称防止の不変条件を純粋関数として先に固定する必要がある。本 ADR は既存実装の都合に合わせて形を妥協せず、あるべき仕様を確定する。

## 決定

ワークロード（`unit`）の SPIFFE ID 文法、解析・整形、Cedar 主体および所有権 `ActorID` への 1 対 1 写像、ならびにテナント詐称防止規則を、純粋パッケージ `core/identity` と 3 つの境界（`core/resource/refcedar`・`core/resource`・`core/wire`）および Lean 4 モデル＋DRT として次のとおり固定する。

### 1. スコープ境界（本 ADR が固定することと G1 認証 ADR へ残すこと）

- **本 ADR が固定すること（後続の G1 認証 ADR はこれに準拠して構築する）**：
  1. `unit` の SPIFFE ID 形式 `spiffe://<trust-domain>/tenant/<tenant>/unit/<unit>`、厳格な正準形とバイト上限、および非正準表記の拒否規則（決定 2）。
  2. パス第 1 セグメントによるアイデンティティ種別の名前空間予約と、未知・未実装種別の fail-closed 拒否（決定 3）。
  3. 単一トラストドメイン前提、全純粋関数への明示的 `TrustDomain` 引数、および他トラストドメインの拒否（決定 4）。
  4. Cedar 主体 `Nayutar::Unit::"<canonical-spiffe-id>"`・親エンティティ `Nayutar::Tenant::"<tenant>"`・所有権 `ActorID = <canonical-spiffe-id>` への全射的 1 対 1 写像と、3 境界でのテナント詐称遮断（決定 5）。
  5. パッケージ `core/identity` の型・関数・誤り識別子・検査順序（決定 6）および検証オラクル（決定 7）。
- **本 ADR の対象外（G1 認証 ADR が自由に決定できる範囲）**：
  - アイデンティティの発行基盤（SPIRE 連携か Nayutar 組み込み CA／発行器か）。
  - SVID の形式（X.509-SVID／JWT-SVID）、鍵種別、有効期間、ローテーション、信頼バンドル配布。
  - HTTP/2 ワイヤ層でのクライアント認証（mTLS のピア証明書検証等）と `wire.Config.Authenticate` の製品実装、`DefaultPrincipal` と `system:anonymous` の廃止。
  - [[0051]] 決定 2(a)〜(d) が要求するサーバ側の全ルート認可強制（`Get`・`List`・`Watch`・`UpdateStatus`・`PatchStatus`・`Delete`・`Explain` への主体と `ControllerScope` 強制、および [[0026]] 決定 9 の置き換え）。
  - 予約済み非 `unit` 種別（`controller`・`node`・`user`）の詳細パス文法と発行方式。
  - クラスタ全体のトラストドメインを宣言する LKAL 設定ファイルのパスとスキーマ。

### 2. SPIFFE ID の厳格な文法・長さ上限・正準形（D1）

SPIFFE ID 標準（`SPIFFE-ID.md` §2.1〜§2.4）を基礎とし、Nayutar のキー空間文法（[[0022]]）を埋め込んだうえで、**1 つのアイデンティティにちょうど 1 つの文字列だけが対応する正準形**を定める。

1. **全体の形**：`spiffe://<trust-domain>/tenant/<tenant>/unit/<unit>`（ASCII バイト列のみ、非 ASCII UTF-8・空白・制御文字・NUL バイトはすべて拒否する）。
2. **スキームと URI 構成要素**：
   - スキームは小文字完全一致の `"spiffe://"` のみを受理する。`SPIFFE-ID.md` §2.4 は RFC 3986 上のスキームとトラストドメインの大文字小文字非区別を述べるが、Nayutar の解析は**正規化せず、大文字を含むスキーム（`SPIFFE://` 等）を拒否する**。
   - `SPIFFE-ID.md` §2.1〜§2.2 に従い、`userinfo`（`@`）、`port`（`:`）、`query`（`?`）、`fragment`（`#`）、およびパーセント符号化（`%`）をトラストドメインとパスの双方で禁止する。パーサは `net/url.Parse` による暗黙のアンエスケープや正規化を行わず、生バイト列を直接検査する。
   - パスは空セグメント（`//`）、末尾の `/`、および相対パス修飾子（`.`・`..`）を禁止する。
3. **トラストドメイン（`<trust-domain>`）**：
   - `SPIFFE-ID.md` §2.1・§2.3 に従い、長さ **1〜255 バイト**、全バイトが小文字 ASCII `[a-z0-9._-]` に限る（大文字は正規化せず拒否する）。
4. **パス埋め込み（`<tenant>` と `<unit>`）**：
   - パスは大文字小文字を区別し、リテラルセグメントは小文字完全一致の `"tenant"` および `"unit"` とする。
   - `<tenant>` は [[0022]] の `keyspace.ValidateTenant`（RFC 1123 ラベル：`[a-z0-9]([a-z0-9-]*[a-z0-9])?`、**1〜63 バイト**、`core/store/keyspace/validate.go:40-45, 66-68`）に一致しなければならない。
   - `<unit>` は [[0022]] の `keyspace.ValidateName`（DNS サブドメイン：`[a-z0-9]([a-z0-9-]*[a-z0-9])?` の要素を `.` で連結、全体 **1〜253 バイト**、`core/store/keyspace/validate.go:47-63, 91-94`）に一致しなければならない。
   - **双方向の包含関係**：`SPIFFE-ID.md` §2.2 のパスセグメント文字集合は `[a-zA-Z0-9._-]`（`.` と `..` を除く、`%` 禁止）である。`<tenant>` の文字集合 `[a-z0-9-]` と `<unit>` の文字集合 `[a-z0-9.-]` はその真部分集合であり、かつ DNS サブドメインのどの要素も `[a-z0-9]` で始まり `[a-z0-9]` で終わるため `.` や `..` になりえない。したがって、**すべての妥当な Nayutar の `<tenant>`・`<unit>` はパーセント符号化もエスケープも無しにそのまま妥当な SPIFFE パスセグメントになる**。逆に SPIFFE 標準が許す大文字 `A-Z`・`_`・先頭／末尾の `-` や `.`・長さ超過は Nayutar のセグメント文法に違反するため必ず拒否する。
   - **[[0071]] の 63 バイト上限との関係**：`core/work/bridge.go:18, 48-50` と `core/node/node.schema.lkal:136-142` は現行ノード実装の制約として unit ID を 63 バイト以下に制限し、[[0071]]・[[0088]] は `workload` 名を 59 バイトに制限して子 `unit` 名（`<= 63` バイト）がノードで実行可能になることを保証している。一方ストア上の `work.nayutar/unit` キー文法自体は 1〜253 バイト（`keyspace.ValidateName`）であり、アイデンティティ文法をノード実装の 63 バイト制約に結合させると、将来ノード側がハッシュ等で 63 バイト上限を緩和したときや単体 `unit` に対して全射性が崩れる。よって SPIFFE ID の `<unit>` は `keyspace.ValidateName`（1〜253 バイト）に結合する。[[0071]] を満たすすべての `unit`（1〜63 バイト）はその真部分集合として自動的に受理される。
5. **バイト長上限**：
   - SPIFFE 標準の相互運用上限（`SPIFFE-ID.md` §2.3）に従い、入力 SPIFFE ID 全体のハード上限を **`MaxIDLen = 2048` バイト**とする（2049 バイト以上は即拒否する）。
   - `unit` 形式の厳密な長さ範囲は、最小 **`MinUnitIDLen = 26` バイト**（`spiffe://a/tenant/a/unit/a`）、最大 **`MaxUnitIDLen = 594` バイト**（`"spiffe://"` 9 + `<trust-domain>` 255 + `"/tenant/"` 8 + `<tenant>` 63 + `"/unit/"` 6 + `<unit>` 253 = 594 ≤ 2048）とする。
6. **正準形と全単射性**：
   - 受理された任意の文字列 `s` と `expectedTD` について、`id, err := Parse(s, expectedTD)` が成功すれば `id.String() == s` が必ず成り立ち、任意の妥当な `id` について `Parse(id.String(), id.TrustDomain()) == (id, nil)` が成り立つ。非正準な綴りはすべて `Parse` が拒否する。

### 3. `unit` 以外のアイデンティティ種別の名前空間予約（D2）

コントローラ・ノードエージェント（`lk-node`）・人間／運用者主体も API へ到達するため、後続 ADR で種別を追加した際に `unit` と衝突・誤認されないようパス第 1 セグメントと下位種別を予約する。

1. **第 1 パスセグメントによる空間分離**：
   - `/tenant/<tenant>/<subkind>/...`：テナントに属する主体の名前空間として予約する。本 ADR で受理するのは **`<subkind> = "unit"` かつ厳密に 4 セグメント（`/tenant/<tenant>/unit/<unit>`）のみ**である。余剰セグメント（`/tenant/<a>/unit/<u>/extra`）、不足セグメント（`/tenant/<a>`）、および `"unit"` 以外の `<subkind>`（例：将来のテナント限定コントローラ `/tenant/<a>/controller/<c>` や利用者 `/tenant/<a>/user/<u>`）はすべて `ErrUnknownKind` で fail-closed 拒否する。
   - `/controller/...`（クラスタ制御面コントローラ）、`/node/...`（`lk-node`）、`/user/...`（人間／運用者主体）：非 `unit` 主体用に第 1 セグメントを予約する。本 ADR ではこれらの詳細文法と発行方式を定義せず、パーサはすべて `ErrUnknownKind` で fail-closed 拒否する。
   - 上記以外の任意の第 1 セグメント、および空パス（`spiffe://<td >`）も `ErrUnknownKind` で拒否する。
2. **非衝突性**：`<tenant>` と `<unit>` は `/` を含まず空セグメントも許さないため、`unit` のパス（長さ 4・第 1 セグメント `"tenant"`・第 3 セグメント `"unit"`）は予約済みの他種別パスと構文上完全に互いに素であり、将来どの種別を追加しても `unit` へ誤認される経路は存在しない。

### 4. トラストドメインの宣言・単一ドメイン前提・他ドメイン拒否（D3）

1. **LKAL 設定の扱い（宣言位置の明示的留保）**：
   - 現行リポジトリの `config/dev.lkal` はローカル開発用 3 メンバー etcd の定義のみを持ち、クラスタ制御面設定ファイルと `cmd/lk-api` はまだ存在しない。したがってクラスタのトラストドメインを宣言する LKAL ファイルのパスとスキーマは G1 の認証／制御面設定 ADR に委ねる。
   - ただし不変条件として、クラスタのトラストドメインは人間が書く LKAL 設定で 1 つ明示宣言し、**`core/identity` 内に既定値（`"cluster.local"` 等）や環境・ホスト名からの暗黙推測を一切置かない**。すべての解析・変換関数は期待する `TrustDomain` を必須引数として受け取る。
   - ゼロ値（未設定）の `TrustDomain` はワイルドカードとして扱わず、`ErrInvalidTrustDomain` で必ず拒否する。
2. **単一トラストドメインとフェデレーションの留保**：
   - 本 ADR および G1 は**クラスタあたり単一のトラストドメイン**のみを扱う。複数トラストドメイン間のフェデレーション（信頼バンドル交換・越境マッピング・フェデレーション向け Cedar 規則）は G1 以降のフェデレーション ADR に送る。
   - 決定 5 で Cedar `EntityUID.ID` に完全な SPIFFE URI（`<trust-domain>` を含む）を保持することで、将来フェデレーションを導入しても異なるトラストドメインの同名テナント／unit が Cedar 空間上で衝突しない設計にする。
3. **他トラストドメインの拒否**：
   - `Parse(raw, expectedTD)` および `FromPrincipal(p, expectedTD)` は、SPIFFE 構文検査の直後・種別判定より前に `td == expectedTD` をバイト完全一致で検査し、不一致なら `ErrForeignTrustDomain` で拒否する。

### 5. Cedar 主体・所有権 ActorID への 1 対 1 写像とテナント詐称防止（D4）

1. **Cedar エンティティ型と UID**：
   - `unit` 主体の Cedar `EntityType` を **`Nayutar::Unit`**（`PrincipalTypeUnit = "Nayutar::Unit"`）、`EntityUID.ID` を **正準 SPIFFE URI 全体**（`"spiffe://<trust-domain>/tenant/<tenant>/unit/<unit>"`）に固定する。
   - 根拠：`cedar-go` v1.9.3（`go.mod:8`）の `types.NewEntityType`（`types/entity_uid.go:24-45`）・`scanner.IsPath`（`internal/scanner/path.go:10-17`）・`scanner.IsIdent`（`internal/scanner/ident.go:5-25`）は `::` 区切りの非予約識別子列を要求するため、`Nayutar::Unit` および `Nayutar::Tenant` は妥当な `cedar.EntityType` である。また `EntityUID.ID` は任意の `cedar.String`（`types/entity_uid.go:48-59`, `types/string.go:11`）であり、正準 SPIFFE URI の文字集合 `[a-z0-9._-:/]` は Cedar 文字列リテラル上でエスケープ不要である。
   - **全射的 1 対 1 写像**：期待する `expectedTD` 上で受理されるすべての `ID` に対し、`ToPrincipal`（`id.Principal()` → `Principal{Type: "Nayutar::Unit", ID: id.String()}`）は全域かつ単射であり、`FromPrincipal(p, expectedTD)` が厳密な逆写像となる（`FromPrincipal(id.Principal(), td) == (id, nil)` かつ受理された `p` について `id.Principal() == p`）。API 認可・書き込み時 `Ref` 認可・L4 mTLS 境界・監査ログのすべてで同一の SPIFFE URI 文字列を共有できる。
2. **親エンティティ `Nayutar::Tenant` と属性合成（`core/resource/refcedar`）**：
   - 階層ベースの Cedar ポリシー（例：`principal in Nayutar::Tenant::"acme"`）と属性ベースのポリシー（例：`principal is Nayutar::Unit` かつ `principal.tenant == resource.tenant`）の双方を安全に書けるよう、`core/resource/refcedar` は `UnitEntity(id identity.ID) (cedar.Entity, error)` を提供し、評価時に次のエンティティを要求スコープの `EntityGetter` へ合成注入する。
     - `Nayutar::Unit::"<canonical-spiffe-id>"`：
       - `Parents`：`Nayutar::Tenant::"<id.Tenant()>"` を必ず含む（静的 `entities` に検証済みの非 `Nayutar::Tenant`・非 `Nayutar::Object`・非 `Nayutar::Unit` なグループ親があればそれのみ合流する）。
       - `Attributes`：`trustDomain`・`tenant`・`unit`・`spiffeID`（いずれも `id` から導出した `cedar.String` で固定し、静的 `entities` からの上書きを許さない）。
     - `Nayutar::Tenant::"<id.Tenant()>"`：親が空・属性が空のエンティティとして `requestEntities` に存在を保証し、静的 `entities` が空でも `principal in Nayutar::Tenant::"<tenant>"` が評価できるようにする。
3. **既存 `refs.Principal{Type, ID}` との関係**：
   - `core/identity` に `type Principal struct { Type string; ID string }` を置き、`core/resource/refs/refs.go:559-562` の `refs.Principal` は**削除する**。主体は参照検査の型ではなく API 全体の認可主体であり、定義の正しい置き場は `core/identity` である。型エイリアスや再 export は残さず、`refs.Principal` を使う全パッケージ（`core/resource`・`core/resource/refcedar`・`core/wire`・`core/controller`・`core/work`・`core/netpol`・`core/sim/clustersim`・`core/k8sdiff`）を `identity.Principal` へ書き換える。`core/identity` は `LKAL` や `cedar-go` に依存しない。
   - `core/resource/refcedar/refcedar.go:131` はすべての要求で `cedar.NewEntityType(req.Principal.Type)` を検証するよう改め、不正な Cedar 型文字列を拒否する。
   - `req.Principal.Type == "Nayutar::Unit"` の要求には、妥当な SPIFFE ID・トラストドメイン一致・テナント一致を例外なく強制する。それ以外の型（`Nayutar::User` 等）の SPIFFE ID 化と未認証既定主体の撤去は G1 認証 ADR の責務とする（決定 1）。ただし `Nayutar::` 名前空間のうち `Nayutar::Unit`（および G1 認証 ADR まで暫定維持する `Nayutar::User`）以外の予約型（`Nayutar::Tenant`・`Nayutar::Object`・`Nayutar::Action`・`Nayutar::Group`・未実装種別等）は主体として受理せず、3 境界すべてで不正な `unit` 主体と同様に fail-closed 拒否する。
4. **所有権 `ownership.ActorID` との関係とバイト上限**：
   - `unit` 主体の所有権 `ActorID` は、**正準 SPIFFE URI そのもの**（`ownership.ActorID(id.ActorID())`、すなわち `"spiffe://<trust-domain>/tenant/<tenant>/unit/<unit>"`）から直接導出する。`principal.Type + ":" + principal.ID` の連結（`Nayutar::Unit:spiffe://...`）は使わない。
   - バイト長は `KindUnit` で **26〜594 バイト**、将来の全 SPIFFE 種別を含めても **最大 2048 バイト**に収まる。全バイトが印字可能 ASCII `[a-z0-9._-:/]` であるため `ownership.ValidateActorID`（`core/resource/ownership/types.go:264-278`）および `core/resource/ownership/ownership.schema.lkal:32-40`（`actors` 辞書は `min-length = 1`、オブジェクトごとに一意な Actor を 1 度だけ格納）を常に満たし、既存の `system:anonymous` や `<CedarType>:<ID>` とも接頭辞 `"spiffe://"` により衝突しない。
   - `core/resource/objects.go:95-128` の `resolveOwnership` は、`principal.Type == identity.PrincipalTypeUnit` かつ `scopeResolver == nil` のとき `id.ActorID()` を用いる（`principal.Type + ":" + principal.ID` は非 `Nayutar::Unit` 暫定主体のみに残す）。不変条件として、接頭辞 `"spiffe://"` で始まる所有権 `ActorID` は `Nayutar::Unit` 検査を通過した主体に対してのみ生成し、かつその正準 SPIFFE URI と一致しなければならない。他の主体から導出される `ActorID`（既定の `Type + ":" + ID` および `ScopeResolver` の返り値）または `ScopeResolver` が返した不一致の `"spiffe://"` `ActorID` は、`Objects` の主体を取る全 7 入口で `ScopeResolver` 副作用（既定導出の詐称時）および `checkRefs` より前に `K401`（`ownership.CodePolicyDenied`）で拒否する。
5. **テナント詐称防止規則（多層強制）**：
   - **不変条件**：SPIFFE ID がテナント `A` を名指す主体（`spiffe://<td >/tenant/<A>/unit/<unit>`）は、いかなるポリシーや設定の下でもテナント `B`（`A != B`）の主体として評価・受理されてはならない。
   - この検査は単一箇所に頼らず、次の 3 境界すべてで fail-closed に強制する。
     1. **`core/resource/refcedar`（Cedar 認可境界）**：
        - `refcedar.New(policies *cedar.PolicySet, entities cedar.EntityMap, trustDomain identity.TrustDomain) (*Authorizer, error)` は、非ゼロの妥当な `trustDomain` を構築時に必須とする。評価用エンティティ集合において、任意の `Nayutar::Unit` の推移的祖先には自身の `Nayutar::Tenant` ちょうど 1 つだけが含まれ、任意の `Nayutar::Tenant` の推移的祖先には他の `Nayutar::Tenant` が含まれてはならない。既存の `Nayutar::Object` 禁止（`refcedar.go:35-50`）に加え、静的 `entities` の親グラフを循環安全に推移走査して、(i) 不正テナント ID や直接・推移的に `Nayutar::Tenant` 祖先を持つ `Nayutar::Tenant`、(ii) `identity.Parse(string(uid.ID), trustDomain)` に通らない・直接または推移的に異なる `Nayutar::Tenant` 祖先を持つ・予約属性（`trustDomain`/`tenant`/`unit`/`spiffeID`）が解析結果と矛盾する `Nayutar::Unit`、(iii) `Nayutar::Unit` を親に持つ任意のエンティティを、構築時に拒否し、評価時に合成注入する `Nayutar::Unit`／`Nayutar::Tenant` も同一 UID の静的エンティティで不変条件を破られないようにする。
        - `Authorizer.Authorize(req)` は `req.Principal.Type == identity.PrincipalTypeUnit` のとき、`identity.FromPrincipal(req.Principal, a.trustDomain)` と `id.CheckTenant(req.Tenant)` を **`cedar.Authorize` の呼び出し前に**実行し、いずれか失敗すれば `false`（拒否）を即返却する。これにより `permit(principal, action, resource);` のような広範なポリシーがあっても異テナント評価は絶対に起きない。
     2. **`core/resource`（`Objects` ストア結合境界）**：
        - `resource.Config` に `TrustDomain identity.TrustDomain` を追加する。
        - `Objects` の主体を受け取るすべての入口（`Create`・`Update`・`Patch`・`Apply`・`Prune`・`Adopt`・`Release`）は、`principal.Type == identity.PrincipalTypeUnit` のとき `ScopeResolver` 呼び出しおよび `checkRefs` より前に `identity.FromPrincipal(principal, o.trustDomain)` と `id.CheckTenant(o.tenant)` を検査する（`o.trustDomain` 未設定も含めてすべて fail-closed）。違反時は `ownership.CodePolicyDenied`（`K401`）を返す。これにより `Ref` を含まない書き込みでも他テナントの `unit` を確実に遮断する。
     3. **`core/wire`（HTTP/2 ワイヤ層境界）**：
        - `wire.Config` に `TrustDomain identity.TrustDomain` を追加し、`openWriteObjects`（`core/wire/handler.go:599-606`）へ引き渡す。
        - `Handler.ServeHTTP` は `authenticateRequest(r)` と `validateRouteSegments(route)` の直後（`core/wire/handler.go:274` 付近）、**全ルート（`Get`・`List`・`Watch`・`Explain`・`Delete`・`UpdateStatus`・`PatchStatus` を含む）への振り分け前**に、`principal.Type == identity.PrincipalTypeUnit` なら `identity.FromPrincipal(principal, h.trustDomain)` と `id.CheckTenant(route.tenant)` を検査し、失敗時は HTTP `403 Forbidden`（`KindForbidden`）を返して処理を打ち切る。

### 6. パッケージ配置・公開 API・エラー識別子・ライブラリ選定（D5）

1. **パッケージ配置と領域文書の義務**：
   - 新規トップレベル領域 **`core/identity`**（パッケージ名 `identity`）を置く。`core/resource`・`core/resource/refcedar`・`core/wire`・将来の `core/node`・`core/netpol`・L4 mTLS のすべてから循環依存なく参照できるようにするため、`core/resource/` 配下には置かない。
   - 依存は **Go 標準ライブラリと `core/store/keyspace` のみ**とし、`LKAL`・`cedar-go`・外部モジュール・時計・乱数・ネットワーク・ファイル I/O・ゴルーチン・`sync` を一切持たない純粋パッケージとする（`core/boundaries_test.go` の効果境界検査を満たす）。
   - ルート `AGENTS.md` の領域規則に従い、実装では **`core/identity/AGENTS.md`**・**`core/identity/CLAUDE.md`**（`@AGENTS.md` の 1 行）・ルート **`AGENTS.md`** の領域表への行追加、ならびに `core/resource/AGENTS.md`・`core/wire/AGENTS.md`・`core/drt/AGENTS.md` の更新を必須義務とする。
2. **ライブラリ選定：自前の極小純粋パーサを採用し、`github.com/spiffe/go-spiffe/v2` は本 ADR で導入しない**：
   - `github.com/spiffe/go-spiffe/v2`（Apache License 2.0）は SPIFFE 公式の Go 実装であるが、単一 Go モジュールとしての `go.mod` に Workload API・JWT-SVID 用の `google.golang.org/grpc`・`google.golang.org/protobuf`・`github.com/go-jose/go-jose` を含み、本リポジトリの `go.mod` およびローカルモジュールキャッシュにも未導入である。
   - さらに Nayutar が要求する厳格な正準形拒否（大文字スキーム／トラストドメインの正規化禁止）・ハードな 2048 バイト長制限（`spiffe/go-spiffe` でも後から追加修正された領域）・固定パス形 `/tenant/<tenant>/unit/<unit>`・`keyspace.ValidateTenant`/`ValidateName` によるセグメント検証は、`spiffeid.FromString` を呼ぶ場合でもすべて Nayutar 側で上乗せ実装する必要がある。
   - `SPIFFE-ID.md` §2.1〜§2.3 の構文自体は純粋な ASCII バイト規則約 50 行で完結するため、`core/store/keyspace`（[[0022]]）と同じく標準ライブラリ＋`keyspace` のみの自前純粋パーサとし、`go.mod` への外部依存追加・`go-jose` 等のモジュールグラフ拡大・`govulncheck`／Dependabot 露出を抑える。標準への適合は決定 7 の `SPIFFE-ID.md` 境界表テスト・ファズ試験・独立 Lean 4 モデル＋DRT で担保する。G1 認証 ADR で SPIRE／Workload API／SVID 検証に `go-spiffe/v2` を採用する判断を妨げない。
3. **公開定数・型・関数・エラー識別子（`core/identity`）**：
   - 定数：
     - `Scheme = "spiffe"`
     - `MaxIDLen = 2048`、`MaxTrustDomainLen = 255`、`MinUnitIDLen = 26`、`MaxUnitIDLen = 594`
     - `PrincipalTypeUnit = "Nayutar::Unit"`、`EntityTypeTenant = "Nayutar::Tenant"`
   - 番兵エラー（すべて `fmt.Errorf("%w: ...", sentinel)` で包み `errors.Is` で判別可能にする）：
     - `ErrInvalidTrustDomain`
     - `ErrInvalidSyntax`
     - `ErrForeignTrustDomain`
     - `ErrUnknownKind`
     - `ErrInvalidTenant`
     - `ErrInvalidUnit`
     - `ErrInvalidPrincipal`
     - `ErrTenantMismatch`
   - 型と関数：
     - `type TrustDomain struct { raw string }`：`ParseTrustDomain(raw string) (TrustDomain, error)`、`String() string`、`IsZero() bool`
     - `type Kind uint8`：`KindUnknown Kind = 0`、`KindUnit Kind = 1`、`String() string`（`KindUnit` は `"unit"`）
     - `type Principal struct { Type string; ID string }`（`refs.Principal` を置き換える唯一の定義。別名公開はしない）
     - `type ID struct { td TrustDomain; kind Kind; tenant string; unit string }`（非公開欄により不正値の直接構築を防ぐ）：
       - `NewUnit(td TrustDomain, tenant, unit string) (ID, error)`
       - `Parse(raw string, expectedTD TrustDomain) (ID, error)`
       - `FromPrincipal(p Principal, expectedTD TrustDomain) (ID, error)`
       - メソッド：`IsZero() bool`、`TrustDomain() TrustDomain`、`Kind() Kind`、`Tenant() string`、`Unit() string`、`Path() string`、`String() string`、`ActorID() string`、`Principal() Principal`、`IsTenantScoped() bool`、`CheckTenant(targetTenant string) error`
4. **決定的な検査順序（エラー優先順位）**：
   - `NewUnit(td, tenant, unit)`：(1) `td` 妥当かつ非ゼロ → `ErrInvalidTrustDomain` → (2) `keyspace.ValidateTenant(tenant)` → `ErrInvalidTenant` → (3) `keyspace.ValidateName(unit)` → `ErrInvalidUnit` → (4) 全体長 `<= MaxIDLen`（防御的確認）。
   - `Parse(raw, expectedTD)`：(1) `expectedTD` 妥当かつ非ゼロ → `ErrInvalidTrustDomain` → (2) SPIFFE 構文・正準形検査（`len(raw) <= 2048`、小文字 `"spiffe://"`、トラストドメイン 1〜255 バイト `[a-z0-9._-]`、パスがあれば先頭 `/`・末尾 `/` 不可・空セグメント不可・`.`/`..` 不可・全セグメントバイト `[a-zA-Z0-9._-]`）→ `ErrInvalidSyntax` → (3) トラストドメイン完全一致 → `ErrForeignTrustDomain` → (4) パス形がちょうど 4 セグメント `["tenant", s1, "unit", s3]` → `ErrUnknownKind` → (5) `keyspace.ValidateTenant(s1)` → `ErrInvalidTenant` → (6) `keyspace.ValidateName(s3)` → `ErrInvalidUnit`。
   - `FromPrincipal(p, expectedTD)`：(1) `expectedTD` 妥当かつ非ゼロ → `ErrInvalidTrustDomain` → (2) `p.Type == "" || p.ID == ""` → `ErrInvalidPrincipal` → (3) `p.Type != PrincipalTypeUnit` → `ErrUnknownKind` → (4) `Parse(p.ID, expectedTD)`。
   - `id.CheckTenant(targetTenant)`：(1) `id.IsZero()` → `ErrInvalidPrincipal` → (2) `keyspace.ValidateTenant(targetTenant)` → `ErrInvalidTenant` → (3) `id.IsTenantScoped() && id.tenant != targetTenant` → `ErrTenantMismatch`。

### 7. 検証オラクル・Lean 4 モデル＋DRT 方針・合格条件（D6）

1. **Go 単体表テスト（`core/identity/identity_test.go`）**：
   - `SPIFFE-ID.md` §2.1〜§2.4 の全境界値と否定例：長さ `0`, `1`, `26`, `59`, `63`, `64`, `253`, `254`, `255`, `256`, `594`, `2048`, `2049` バイト；大文字スキーム（`SPIFFE://`）・大文字トラストドメイン・大文字パス（`/Tenant/...`・`/tenant/Acme/unit/web`）；パーセント符号化（`%61`・`%2f`・`%2F`・`%2e`）；`.`・`..` セグメント；末尾 `/`；空セグメント `//`；`userinfo@`・`:port`・`?query`・`#fragment`；空白・制御文字・NUL・非 ASCII UTF-8。
   - 誤り優先順位の固定テスト（例：他トラストドメインかつ不正構文は `ErrInvalidSyntax`、他トラストドメインかつ未知種別／空パスは `ErrForeignTrustDomain`、同一トラストドメインかつ予約種別 `/controller/workload`・`/node/n1`・`/user/alice`・`/tenant/acme/controller/x`・`/tenant/acme/unit/u/extra`・空パス `spiffe://td` は `ErrUnknownKind`）。
   - `MaxUnitIDLen == 594`・`MinUnitIDLen == 26` が `NewUnit` の最長／最短入力と一致すること、および [[0071]] の 59 バイト workload から導出される 63 バイト子 `unit` 名がすべて受理されること。
2. **Go ファズ往復試験（`core/identity/fuzz_test.go`）**：
   - `FuzzParse`・`FuzzNewUnitRoundTrip`・`FuzzPrincipalRoundTrip`・`FuzzParseTrustDomain` で任意バイト列（不正 UTF-8 を含む）を投入し、(a) パニックしない、(b) 受理されたすべての `s` で `id.String() == s` かつ `Parse(id.String(), td) == id`、(c) `FromPrincipal(id.Principal(), td) == id`、(d) `ownership.ValidateActorID(ownership.ActorID(id.ActorID())) == nil` を不変条件として検証する。
3. **3 境界の否定セキュリティ試験**：
   - `core/resource/refcedar/refcedar_test.go`：`permit(principal, action == Nayutar::Action::"Reference", resource);` の全許可ポリシー下でもテナント A の `Nayutar::Unit` がテナント B の要求で拒否されること；他トラストドメイン・非正準表記・未検証 `EntityType` の拒否；`principal in Nayutar::Tenant::"acme"` と `principal.tenant == resource.tenant` ポリシーの許可／拒否；静的 `entities` に偽の `Nayutar::Tenant` 親や偽属性・不正 `Nayutar::Unit` を混ぜた `refcedar.New` が構築時に拒否されること。
   - `core/resource/objects_ownership_test.go`・`objects_refs_test.go`：`Ref` 無しの書き込みを含め、テナント A の `Nayutar::Unit` によるテナント B の `Objects` 操作が `K401`（`ownership.ErrPolicyDenied`）で拒否されること；`TrustDomain` 未設定時の fail-closed 拒否；`ScopeResolver == nil` で `Nayutar::Unit` が書いたオブジェクトの `/own/` `actors[0]` が正準 SPIFFE URI そのものになること。
   - `core/wire/wire_test.go`：テナント A の `Nayutar::Unit` が `/t/b/o/...` の `GET`・`List`・`Watch`・`Explain`・`POST`・`PUT`・`PATCH`・`DELETE`・`/status`・`/apply`・`/prune`・`/adopt`・`/release` を呼ぶとすべて HTTP `403 Forbidden`（`KindForbidden`）で拒否されること。
4. **Lean 4 実行可能モデルと DRT（`spec/Nayutar/Identity.lean`＋`nayutar-drt identity`）**：
   - [[0003]] 決定 2（パス写像・コーデック変換の実行可能 Lean 4 モデル＋DRT）および [[0022]] 決定 6（`Keyspace.lean`）の前例に従い、**`spec/Nayutar/Identity.lean` と DRT スイート `identity`（`spec/Nayutar/Drt/Identity.lean`・`spec/Nayutar/Drt.lean`・`core/drt/identity_drt_test.go`）を作成する**。自前パーサ（決定 6）を採用した本 ADR では、独立した Lean 4 モデルとの DRT（PR 1,000 件／main 10,000 件のランダム＋敵対的ケース）が、エラー分類・優先順位・往復性の独立オラクルとして特に有効である。
   - ただし [[0022]] 決定 6 と同じく**保護対象の Lean 定理は置かない**（`spec/Nayutar/Statements/` と `spec/comparator.json` には触れない）。また [[0042]] により `spec/Nayutar/Keyspace.lean` は `Statements/Refs.lean` の推移的 import 閉包に含まれる保護モデルであるため、`spec/Nayutar/Identity.lean` は `Keyspace.lean` を変更せず独立した純粋関数として RFC 1123 ラベルと DNS サブドメインを定義し、Go 側 `core/identity`（`keyspace.ValidateTenant`/`ValidateName` を呼ぶ）との一致を DRT で機械照合する。DRT は JSON 経由の妥当 UTF-8 のみを扱うため、不正 UTF-8 バイト列は Go ファズ試験が補完する。
5. **ゲート実行コマンド**：
   - `test -z "$(gofmt -l .)"`、`go vet ./...`、`go test ./...`（`core/boundaries_test.go` を含む）、`go test -race ./...`、`go test -tags drt ./core/drt`、`(cd spec && lake build)`、`python3 scripts/agent-harness/harness_selfcheck.py`、`govulncheck -test ./...`。
6. **G1 認証 ADR まで未検証として残る範囲**：
   - 実 X.509-SVID / JWT-SVID の発行・署名検証・ローテーション、mTLS ハンドシェイクからの SPIFFE ID 抽出、本番 `wire.Config.Authenticate`、`DefaultPrincipal` と `system:anonymous` の撤去、非 `unit` 種別（`controller`・`node`・`user`）の認証と `InScope` サーバ側強制（[[0051]] 決定 2(a)〜(d)）、およびクラスタ LKAL 設定からの `TrustDomain` 読み込みは、本 ADR の完了をもって検証済みとは扱わない。

## 根拠（調査結果・出典）

1. **内部不変条件と現行コードの根拠**：
   - [[0006]]・[[0022]]：テナントはキー空間の最上位 `/t/<tenant>/`（`keyspace.ValidateTenant`：1〜63 バイト `[a-z0-9]([a-z0-9-]*[a-z0-9])?`、`core/store/keyspace/validate.go:40-45, 66-68`）、オブジェクト名は DNS サブドメイン（`keyspace.ValidateName`：1〜253 バイト、`validate.go:47-63, 91-94`）。この文字集合は SPIFFE パスセグメント `[a-zA-Z0-9._-]` の真部分集合であり、`.`・`..`・`/`・`%` を含まないため無損失・エスケープ無しで SPIFFE パスへ埋め込める。
   - [[0071]]・[[0088]]：`core/work/workload.schema.lkal:103-110` の 59 バイト制限と `core/work/bridge.go:18, 45-50`・`core/node/node.schema.lkal:136-142` の 63 バイト制限はノード実行層の制約であり、ストア `unit` 名の上限 253 バイトの部分集合である。
   - [[0026]]・`cedar-go` v1.9.3（`go.mod:8`）：`core/resource/refs/refs.go:559-562` は `Principal{Type, ID}`、`core/resource/refcedar/refcedar.go:131` は未検証の型変換、`refcedar.go:143-174` は `resource` のみ動的注入。`cedar-go@v1.9.3` の `types/entity_uid.go:24-59, 72-74`・`types/string.go:11, 25-27`・`types/entity.go:15-20`・`internal/scanner/path.go:10-17`・`internal/scanner/ident.go:5-25` により、`Nayutar::Unit` と `Nayutar::Tenant` は妥当な `EntityType` であり、`EntityUID.ID` に正準 SPIFFE URI 全体をそのまま格納しても文字列長上限やエスケープ衝突を生じない。また `authorize.go:18-62` は評価エラーのあるポリシーを `diag.Errors` へ送ってスキップするため、既存の `len(diag.Errors) == 0` 条件を維持しつつテナント一致を `cedar.Authorize` 呼び出し前に遮断することが最も安全である。
   - [[0013]]・[[0030]]：`core/resource/ownership/types.go:261-278` の `ValidateActorID` と `core/resource/ownership/ownership.schema.lkal:32-40` は制御文字を含まない非空 UTF-8 文字列を `actors` 辞書に 1 度だけ保存する。正準 SPIFFE URI（`unit` で 26〜594 バイト、最大 2048 バイト）はこれをそのまま満たし、`core/resource/objects.go:95-128` の暫定結合 `Type + ":" + ID` より簡潔かつ単一表現を保てる。
   - [[0029]]・[[0051]]：`core/wire/handler.go:265-322` は `Get`/`List`/`Watch`/`Delete`/`UpdateStatus`/`PatchStatus`/`Explain` へ `principal` を渡していないため、`ServeHTTP` の振り分け前（`handler.go:274` 付近）で `Nayutar::Unit` のテナント一致を検査することで、G1 認証 ADR の到着前であっても全 HTTP ルートでテナント越境を閉じられる。
   - [[0003]]・[[0017]]・[[0022]]・[[0042]]：`core/store/keyspace` ↔ `spec/Nayutar/Keyspace.lean`（定理なし DRT）の前例と、`Keyspace.lean` が `Statements/Refs.lean` から推移的に保護されている事実から、`spec/Nayutar/Identity.lean` を独立ファイルとして追加する構成が整合する。
2. **一次情報（SPIFFE 標準および `go-spiffe`）**：
   - SPIFFE ID 仕様（`spiffe/spiffe` リポジトリ、`standards/SPIFFE-ID.md` §2.1 Trust Domain・§2.2 Path・§2.3 Maximum SPIFFE ID Length・§2.4 SPIFFE ID Parsing）：
     - トラストドメインは URI authority の host 部であり、非空・小文字・`[a-z0-9._-]` のみ・最大 255 バイト（RFC 3986 host 上限）・パーセント符号化禁止・`userinfo` と `port` は空必須。
     - パスは大文字小文字を区別し、パーセント符号化禁止、空セグメント・相対パス修飾子（`.`・`..`）・末尾 `/` を禁止、各セグメントは `[a-zA-Z0-9._-]` のみ。
     - URI 全体は `query` と `fragment` を禁止し、実装は最大 2048 バイトの SPIFFE URI をサポート MUST・2048 バイト超を生成 SHOULD NOT（スキーム・`://`・トラストドメイン・パスすべてを含む）。
     - URL：<https://github.com/spiffe/spiffe/blob/main/standards/SPIFFE-ID.md>
   - SPIFFE 公式ドキュメント（`spiffe.io`）：2048 バイト上限・255 バイトのトラストドメイン上限・パスでのパーセント符号化禁止・`.`/`..`/空セグメント/末尾 `/` 禁止を確認。
     - URL：<https://spiffe.io/docs/latest/spiffe-about/spiffe-concepts/>
   - `spiffe/go-spiffe`（`github.com/spiffe/go-spiffe`）：Apache License 2.0 であり、`github.com/spiffe/go-spiffe/v2` の `go.mod` には Workload API／JWT-SVID 向けの `google.golang.org/grpc`・`google.golang.org/protobuf`・`github.com/go-jose/go-jose` が含まれ、また `spiffeid` パッケージでの 2048 バイト長検証強制は後から追加対応された経緯がある。
     - URL：<https://github.com/spiffe/go-spiffe>
     - URL：<https://github.com/spiffe/go-spiffe/blob/main/LICENSE>
     - URL：<https://github.com/spiffe/go-spiffe/blob/main/v2/go.mod>

## 検討した代替案

1. **すべてを G1 の認証 ADR まで先送りする**
   - 却下理由：発行基盤（SPIRE か組み込みか）や mTLS 配線と、主体表現・Cedar 写像・テナント詐称防止の不変条件は独立している。先送りすると `core/resource`・`core/resource/refcedar`・`core/wire` に自由形式の `Principal` と未検査のテナント結合が積み上がり、G1 認証 ADR が巨大な変更になる。純粋関数と 3 境界ガードを先に固定することで、認証 ADR は検証済み SPIFFE ID を流し込むことに専念できる。
2. **`github.com/spiffe/go-spiffe/v2/spiffeid` を今 `go.mod` に追加してパーサを委譲する**
   - 却下理由：標準実装を境界で使う原則には利点があるものの、`go-spiffe/v2` は単一モジュールに gRPC・Protobuf・`go-jose` を抱えており、SPIRE か組み込み発行器かが未決の段階（決定 1）で `go.mod`/`go.sum` と `govulncheck`/Dependabot 対象を増やすことになる。しかも厳格な正準形拒否（大文字正規化禁止）・2048 バイト上限・固定パス形・`keyspace` セグメント検証はどちらにせよ Nayutar 側で実装する必要がある。約 50 行の ASCII 構文を自前で書き、独立した Lean 4 モデル＋DRT と `SPIFFE-ID.md` 表テストで検証する方が小さく透明である。
3. **Cedar の `EntityUID.ID` を `"<tenant>/<unit>"` とし、トラストドメインを含めない**
   - 却下理由：トラストドメインが欠落するため SPIFFE ID との 1 対 1 逆写像が文脈外の状態なしに成り立たず、SVID／L4 mTLS の SPIFFE URI と Cedar ポリシーの表記が分裂する。将来フェデレーションを追加した際に別トラストドメインの同名テナント・unit が衝突する。
4. **単一の汎用型 `Nayutar::Principal::"<spiffe-id>"` を使い、種別ごとの `EntityType` を設けない**
   - 却下理由：Cedar の型判定（`principal is Nayutar::Unit` 等）が効かなくなり、ポリシー側で `like "spiffe://*/tenant/*/unit/*"` のような壊れやすい文字列パターンに頼ることになる。
5. **親エンティティ `Nayutar::Tenant` を設けず、属性 `principal.tenant` のみにする**
   - 却下理由：Cedar の強みである階層包含（`principal in Nayutar::Tenant::"acme"`）が使えなくなる。`Nayutar::Tenant` 親と属性の双方を要求時に合成し、静的 `entities` からの偽親注入を構築時に禁止すれば、利便性と安全性を両立できる。
6. **大文字スキームや大文字トラストドメインを小文字へ正規化して受理する**
   - 却下理由：`Format(Parse(s)) == s` の正準形不変条件が破れ、同一主体に複数の文字列表記が生じる。ログ・キャッシュキー・Cedar ポリシー・所有権 `ActorID` の間で大文字小文字の不整合によるバイパスや重複が発生する温床となる。
7. **`<unit>` をノード実行層の上限 63 バイト（[[0071]]）に縛る、または `<trust-domain>` を DNS サブドメインに狭める**
   - 却下理由：`<unit>` を 63 バイトに縛るとストア上の妥当な `work.nayutar/unit` 名（最大 253 バイト）の一部がアイデンティティを持てなくなり、ノード実装の詳細がアイデンティティ仕様へ漏れる。`<trust-domain>` を DNS サブドメインに狭めると `SPIFFE-ID.md` §2.1 が許す `_` を含む正当な SPIFFE トラストドメインとの相互運用を失う。
8. **所有権 `ActorID` を既存の `principal.Type + ":" + principal.ID`（`Nayutar::Unit:spiffe://...`）のままにする**
   - 却下理由：`/tenant/.../unit/...` と種別情報が重複し、API・Cedar・L4 mTLS・所有権の間で主体文字列が 2 通りに分かれる。正準 SPIFFE URI を直接 `ActorID` にすれば全層で同一の文字列を共有できる。
9. **テナント詐称検査を `core/wire` のみ、または Cedar ポリシー記述者の責任に委ねる**
   - 却下理由：`Objects` や `refcedar.Authorizer` を直接呼ぶ経路（コントローラ・シミュレータ・単体試験・将来の別トランスポート）は `core/wire` を通らない。また Cedar ポリシーの書き誤り（例：`permit(principal, action, resource);`）1 つでテナント越境が成立してはならない。3 境界すべてで `cedar.Authorize` / `ScopeResolver` / ルート処理の前に遮断する必要がある。
10. **非 `unit` 種別の名前空間を予約せず、任意のパスまたは `unit` 以外の判定を先送りする**
    - 却下理由：将来コントローラ・ノード・人間主体を追加した際にパス規則が衝突する余地を残す。第 1 セグメント（`tenant`・`controller`・`node`・`user`）と `/tenant/<tenant>/<subkind>` の構造を今予約し、未知・未実装を `ErrUnknownKind` で fail-closed に落とすコストは極めて小さい。
11. **`core/identity` に Lean モデル＋DRT を置かない、または保護定理まで今追加する**
    - 却下理由：自前パーサを選んだ以上、独立した実行可能仕様（`spec/Nayutar/Identity.lean`）との DRT は [[0003]]・[[0022]] の方針に合致し、実装コストも小さい。一方、保護定理を `Statements/` と `comparator.json` に足すとユーザー所有ファイルの変更とレビューが必要になり、純粋な文字列コーデック（[[0022]] の `Keyspace.lean` と同格）に対して過大である。

## 影響とトレードオフ

- **得るもの**：
  - ワークロード（`unit`）の SPIFFE ID、Cedar 主体、所有権 `ActorID` が単一の正準文字列と全単射な純粋関数で結ばれ、後続の G1 認証 ADR と G2 L4 mTLS 設計が共有する不変の土台ができる。
  - テナント A の `unit` がテナント B として評価・操作される経路を、`refcedar`・`Objects`・`wire` の 3 境界すべてで構造的に閉じる。
  - 外部依存を増やさず、`core/identity` を標準ライブラリ＋`keyspace` のみの純粋パッケージ＋Lean 4 DRT として保てる。
- **失うもの・引き受ける書き換えコスト**：
  - `refcedar.New` のシグネチャに `trustDomain identity.TrustDomain` を追加するため、既存のテスト呼び出し箇所（`core/resource/refcedar/refcedar_test.go`・`core/resource/objects_refs_test.go`・`core/wire/wire_test.go` の計 6 箇所）の更新が必要になる。
  - `resource.Config` と `wire.Config` に `TrustDomain` 欄が追加され、新規領域 `core/identity` の `AGENTS.md`・`CLAUDE.md`・ルート `AGENTS.md` 表更新、および `spec/Nayutar/Identity.lean`・`Drt/Identity.lean`・`core/drt/identity_drt_test.go` の保守義務が増える。
  - `go-spiffe/v2/spiffeid` を使わないため、将来 `SPIFFE-ID.md` の改定に追従する際は `core/identity` と `spec/Nayutar/Identity.lean` の双方を手動確認する必要がある（G1 認証 ADR で `go-spiffe/v2` を導入する場合、同ライブラリとの差分試験を追加する余地がある）。
- **引き受けるリスクと今後の検証ゲート**：
  - 本 ADR だけでは認証本体がまだ無いため、`wire.Config.Authenticate` が未設定・偽装可能な環境では主体文字列自体の真正性は保証されない。真正性の保証は G1 認証 ADR（[[0051]] 決定 2(a)〜(d) を含む）の完了をもって初めて成立する。
  - `unit` 以外の主体（コントローラ・`lk-node`・運用者）の SPIFFE ID 形式と全ルート認可は G1 認証 ADR で確定する。

## 関連ADR

- [[0080]]：G2 ネットワーク比較方針および決定 3 のワークロード SPIFFE ID・Cedar 主体統合（本 ADR の直接の前提）
- [[0026]]：参照検査と `core/resource/refcedar` の Cedar 認可（`Nayutar::Action`・`Nayutar::Object`・`refs.Principal`；決定 9 の置き換えは G1 認証 ADR へ残す）
- [[0010]]：書き込み時 `Ref` のテナント内閉じ込めと Cedar 認可
- [[0051]]：コントローラ SDK のクライアント境界 `InScope` と決定 2(a)〜(d) が G1 認証 ADR に課す要件
- [[0006]]・[[0022]]：テナント最上位キー空間・`<tenant>`/`<name>` の厳格なセグメント文法・`Keyspace.lean` の定理なし DRT 前例
- [[0071]]・[[0088]]：`workload` 59 バイト・ノード `unit` ID 63 バイト上限とストア `unit` 名 253 バイト上限の関係
- [[0013]]・[[0030]]：葉パス所有権 `/own/` の `actors` 辞書と `ownership.ActorID`・`K401`
- [[0029]]：HTTP/2 ワイヤ層（`core/wire`）のルーティングとエラー応答（`403 Forbidden`）
- [[0003]]・[[0017]]・[[0042]]：Lean 4 実行可能モデル＋DRT の枠組み、および `Statements/` の推移的 import 閉包保護（`Keyspace.lean` 非変更の根拠）
