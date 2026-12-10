---
title: 組み込み CA による X.509-SVID の発行・ワンタイム参加トークン・無停止ローテーションと SVID・ActorID・リーダロール対応を定める
status: accepted
date: 2026-12-08
depends-on: ["0001", "0003", "0006", "0008", "0015", "0022", "0024", "0029", "0032", "0042", "0091", "0092", "0093", "0104", "0109", "0110"]
---

# 0111: 組み込み CA による X.509-SVID の発行・ワンタイム参加トークン・無停止ローテーションと SVID・ActorID・リーダロール対応を定める

## コンテキスト

[[0093]] はワークロード（`unit`）の SPIFFE ID 形式 `spiffe://<trust-domain>/tenant/<tenant>/unit/<unit>` と Cedar 主体・所有権 `ActorID` への 1 対 1 写像、および非 `unit` 種別用のパス第 1 セグメント予約を固定した。一方で、SVID の発行基盤（CA の配置・鍵保管・証明書プロファイル）、非 `unit` 主体の詳細文法、SVID と所有権 `ActorID`・リーダ選出ロールの対応、ノード初回参加のブートストラップ、SVID・CA の無停止ローテーション、およびクラスタ初期化時の資格情報発行は後続の認証 ADR へ残していた。

また、制御面を `lk-gate`・`lk-reconciler`・`lk-scheduler`・`lk-live` とノードデーモン `lk-node`・CLI `lk` の独立プロセスへ分離する構成（[[0109]]・[[0110]]）では、全プロセス間通信を TLS 1.3 mTLS（[[0112]]）で認証するために、外部 CA や SPIRE Server を必須前提としない組み込み PKI 基盤が不可欠である。同時に以下 5 つの不変条件を満たさなければならない。

1. **宣言とデータの正準性（[[0001]]・[[0022]]）**：人間が書く設定はバイナリ別 LKAL 設定ファイル（`gate.lkal`・`reconciler.lkal`・`scheduler.lkal`・`live.lkal`・`node.lkal`、および `lk` の `config.lkal`）とし、新規の `/sys/` ストア記録および HTTP/2 ワイヤペイロードはすべて埋め込み LKAL v0.3 スキーマで検証する LKAL-JSON とする。YAML は使わない。
2. **認証主体（SVID）と所有権 `ActorID` の分離・全単射性（[[0093]]・[[0104]]）**：クラスタあたり単一のトラストドメインを明示設定し、7 主体種別の SPIFFE ID 名前空間を構文上互いに素に保つ。同時に、`core/resource/objects.go:41, 163, 183` が定める「`spiffe://` 接頭辞の `ActorID` は検証済み `unit` 主体専用」という規則を堅持し、非 `unit` 主体では SVID と葉パス所有権 `ActorID` を明確に分離する。
3. **秘密情報の保存時保護と非漏洩（[[0118]] との協調）**：CA 秘密鍵（`/sys/ca/signers/*`）は [[0118]] の単一 `EncryptedStore`（`NYTRENC1`）で値全体を暗号化して etcd に保存し、ノード参加トークン秘密はソルト付きハッシュのみ保存して HTTP API や監査ログへ一切露出させない。
4. **短命資格情報・常時 TLS 1.3 mTLS・無停止運用**：プロダクト全体から平文 HTTP/2（`h2c`）を排し、CRL/OCSP への依存を持たず、短命 SVID の期限前自動更新と重複トラストバンドルによる無停止 CA ローテーションを実現する。
5. **決定論的検証（[[0003]]・[[0015]]・[[0032]]）**：証明書生成・検証・トークン検査・ローテーション計画の純粋核を `sim.Clock`・`sim.Rand` 境界の内側に閉じ、実時間待ちなしで単体・ファズ・Lean DRT・3 メンバー etcd 結合試験で検証できること。

ワークロード（コンテナ内の `Nayutar::Unit`）への X.509-SVID 配布（`lk-node` 上の SPIFFE Workload API）は本 ADR の対象外とし、後続 ADR に分離する。

## 決定

> 本決定は設計（`proposed`）であり、以下に示す `core/ca`・`core/identity` 拡張・`lk-gate` 組み込み CA／ブートストラップ経路・試験は未実装である。

### 1. SPIFFE ID 名前空間・SVID →（`ActorID`, リーダロール）単一対応表と [[0093]] の部分改訂

[[0093]] 決定 3・5・6 を次の条項レベルで改訂・拡張し、クラスタ全体で扱う **7 種別の SVID パス・Cedar 主体型・所有権 `ActorID`・リーダ選出ロール（[[0110]]）** の単一真実源を本 ADR で固定する。`KindUnit` の文法・テナント隔離規則・`ActorID = 正準 SPIFFE URI` 規則は [[0093]] のまま変更しない。

#### 1.1 SVID パス →（Cedar 主体型・所有権 `ActorID`・リーダロール）対応表

| `identity.Kind` | SVID パス（`spiffe://<td >` に続く） | パラメータ文法 | Cedar `Principal.Type` | 所有権 `ActorID`（`lk-gate` `ScopeResolver`） | リーダ選出ロール（[[0110]]） | 最大 URI 長（B） |
| --- | --- | --- | --- | --- | --- | --- |
| `KindGate` | `/gate/<instance>` | `<instance>`: RFC 1123 ラベル (1–63B) | `Nayutar::Gate` | なし（`lk-gate` は `/sys` 初期化と `compactor` ロールでのみ自身として動作し、テナントオブジェクトの所有権アクタにならない） | `compactor` | 333 |
| `KindController` | `/controller/<name>` | `<name>`: RFC 1123 ラベル (1–63B；予約名 **`unit-placement`・`live`** は禁止) | `Nayutar::Controller` | `controller:<name>` | `reconciler` | 339 |
| `KindScheduler` | `/scheduler/default`（一般形 `/scheduler/<name>`） | `<name>`: RFC 1123 ラベル (1–63B) | `Nayutar::Scheduler` | `controller:unit-placement`（[[0104]] 不変） | `scheduler` | 338 |
| `KindLive` | `/live/<instance>` | `<instance>`: RFC 1123 ラベル (1–63B) | `Nayutar::Live` | **なし**（所有権アクタにならない；`Nayutar::Live` 主体として `/sys/nodes/{node}/transition` CAS のみ実行） | なし（[[0024]] 決定 3 の設定集合 rendezvous） | 333 |
| `KindNode` | `/node/<node>` | `<node>`: RFC 1123 ラベル (1–63B) | `Nayutar::Node` | `node:<node>` | — | 333 |
| `KindUser` | `/user/<user>` | `<user>`: `ValidateName` (1–253B DNS サブドメイン) | `Nayutar::User` | `user:<user>` または `user:<user>/<fieldManager>`（[[0112]]・[[0113]]） | — | 523 |
| `KindUnit`（既存） | `/tenant/<tenant>/unit/<unit>` | `<tenant>`: `ValidateTenant` (1–63B), `<unit>`: `ValidateName` (1–253B) | `Nayutar::Unit` | 正準 SPIFFE URI（`spiffe://<td >/tenant/<tenant>/unit/<unit>`、[[0093]] 不変） | — | 594 |

- **認証主体（SVID）と所有権 `ActorID` の明確な分離**：
  - SVID は TLS 1.3 mTLS ピア証明書が証明する認証アイデンティティであり、`ActorID` は葉パス所有権（[[0013]]・[[0030]]）の所有者識別子である。両者は同一ではない。
  - `core/resource/objects.go:41, 163, 183` が強制するとおり、**`spiffe://` で始まる `ActorID` は検証済み `KindUnit` 主体のみ**に許される（[[0093]] 決定 5.3 不変）。非 `unit` 主体に対して `spiffe://` 接頭辞の `ActorID` を返すことは禁止する。
  - **SPIFFE ID および `ActorID` に URI フラグメント（`#`）を含めることを厳禁**とする（`SPIFFE-ID.md` §2.2 準拠）。人間の `fieldManager` 分離は [[0112]]・[[0113]] が定めるとおり `lk-gate` の `ScopeResolver` が `user:<user>/<fieldManager>` として解決する。
  - 制御面全体を一括する包括主体型は設けず、各プロセスを必ず `Nayutar::Gate`・`Nayutar::Controller`・`Nayutar::Scheduler`・`Nayutar::Live` の 4 種別へ分離する。
- **各制御面主体の割当規則**：
  - **`/gate/<instance>`**：`lk-gate` の各レプリカが保持する。`compactor` リーダ選出ロール（[[0110]]）および `lk-node` ログ取得エンドポイントへのプロキシ認証（[[0112]]）に使用する。
  - **`/controller/<name>`**：`lk-reconciler`（[[0109]]）がホストする各コントローラ（`workload`・`job`［[[0119]]］・`endpoints`［[[0115]]］・`volume`［[[0117]]］・`subnet-ipam`［[[0124]]］）ごとに 1 つの `/controller/<name>` SVID を発行する。同一コントローラ名は `lk-reconciler` レプリカ間で共有し、すべてのホスト対象コントローラは単一のリーダ選出ロール `reconciler`（[[0110]]）に束縛される。コントローラ名 **`unit-placement`** および **`live`** は予約名として `core/identity`（`NewController`・`Parse`）および CA の CSR 検証・発行段で常に拒否する（`ErrInvalidController`）。これにより `/controller/unit-placement` が `lk-scheduler` の `controller:unit-placement` `ActorID` を奪う経路や、`/controller/live` が `lk-live` と混同される経路を構文レベルで遮断する。
  - **`/scheduler/default`**：`lk-scheduler` が保持し、`spec/placement/**` の唯一の書き手として [[0104]] の単一 `ActorID`（`controller:unit-placement`）とリーダ選出ロール `scheduler` へ写像される。他プロセス（`lk-reconciler` 等）が `unit-placement` を代行・代替実行する経路は一切持たない。
  - **`/live/<instance>`**：[[0008]]・[[0024]] の死活集約器 `lk-live` の各レプリカが保持する。`lk-live` はテナントオブジェクトの葉パス所有権に参加せず、**所有権 `ActorID` を一切持たない（`id.ActorID() == ""`）**。`lk-live` の書き込みは `Nayutar::Live` 主体（`spiffe://<td >/live/<instance>`）として [[0112]] の遷移専用規則の下で `/sys/nodes/{node}/transition` CAS のみを行い、監査ログには認証主体 `principal` を記録する。リーダ選出は行わず、設定で与えた集約器集合上の rendezvous hashing（[[0024]] 決定 3）で担当ノードを分担する。
  - **`/user/<user>`**：管理者も専用名前空間を設けず `KindUser`（初期管理者は `spiffe://<td >/user/admin`）で表し、特権の付与・剥奪は [[0112]] の Cedar グループ `Nayutar::Group::"cluster-admin"` 所属で制御する。
- **ノード名の 63 バイト RFC 1123 ラベル制約と強制層**：
  - クラスタのノード名 `<node>` は **RFC 1123 ラベル（`[a-z0-9]([a-z0-9-]*[a-z0-9])?`、1〜63 バイト）** とする。これは既存の `keyspace.ValidateNode`（`core/store/keyspace/validate.go:96-100`、1〜253 バイトの DNS サブドメイン）より厳格である。
  - 既存キー空間契約の破壊を避けるため `keyspace.ValidateNode` 自体は 1〜253 バイトのまま維持し、1〜63 バイトの RFC 1123 ラベル上限は次の 3 層で一貫強制する：(1) `POST /sys/join-tokens` の `boundNode` 検証、(2) `core/identity.NewNode` / `Parse` および `POST /sys/bootstrap/node` の `KindNode` SVID 発行・検証、(3) `lk-gate` のノード登録ルート **`PUT /sys/nodes/{node}`**（**create-only**［`ModRev(/sys/nodes/<node>) == 0`］かつ **`ModRev(/sys/node-identities/<node>)` 比較付き単一 `Txn`**、自ノード `Nayutar::Node` のみ、かつ決定 2.5・決定 8.3 の `/sys/node-identities/<node>` 現行世代シリアル束縛が必須；既存時は `liveness.Registry.Register`［`core/liveness/registry.go:65-95`］が **`liveness.ErrExists`**［`409 Conflict`］を返し、管理者はノード登録を行わず Join Token のみを発行する。再起動時の `lk-node` は先に `GET /sys/nodes/{node}` で登録済みレコードを取得して `topology` をローカル照合し、`404` のときのみ `PUT` を呼ぶ、[[0109]]・[[0112]]・[[0114]]）。
- **名前空間の非衝突性と `core/identity` 拡張（[[0093]] 決定 3・5・6 の改訂）**：
  - 7 種別は第 1 セグメント（`gate`・`controller`・`scheduler`・`live`・`node`・`user`・`tenant`）とセグメント数（`unit` は 4、他 6 種は厳密に 2）により構文上完全に互いに素である。これら以外のパス形・空パス・余剰セグメント・`#` フラグメントは引き続き `ErrUnknownKind` または `ErrInvalidSyntax` で fail-closed 拒否する。
  - `IsTenantScoped()` は `KindUnit` のみ `true`、他 6 種はすべて `false` とする。
  - `identity.IsReservedPrincipalType`（`core/identity/identity.go:31-36`）は上記 7 種別の `Nayutar::*` 型のみを許可し、それ以外の `Nayutar::*`（`Nayutar::Tenant`・`Nayutar::Group`・`Nayutar::Object`・`Nayutar::Collection`・`Nayutar::System`・`Nayutar::Action` 等の未登録・包括型すべて）を拒否する。[[0093]] 決定 5.4 が暫定維持していた `Nayutar::User:<id>` と `system:anonymous` は [[0112]] と合わせて廃止する。**原子的適用要件**：`IsReservedPrincipalType` の許可拡張を単独先行させると、非 `Unit` の `Nayutar::*` 主体が `core/wire/handler.go:356-365`（`authorizePrincipal`）および `core/resource/objects.go:150-203`（`checkPrincipal` / `resolveOwnership`、`RootScope` 付与）を素通りするため、両呼び出し元の更新と [[0112]] の必須 `Authorizer`・`ScopeResolver` 配線は**必ず同一変更（原子的）で適用する**。
  - `core/identity`（`core/identity/identity.go:13-310`）に構築関数 `NewGate`・`NewController`・`NewScheduler`・`NewLive`・`NewNode`・`NewUser`、アクセサ `Instance()`（`KindGate`/`KindLive`）・`Controller()`・`Scheduler()`・`Node()`・`User()`、および番兵エラー `ErrInvalidGate`・`ErrInvalidController`・`ErrInvalidScheduler`・`ErrInvalidLive`・`ErrInvalidNode`・`ErrInvalidUser` を追加する。
  - `id.ActorID()` は `KindUnit` で正準 SPIFFE URI、非 `unit` で上表の `ActorID`（`KindGate`・`KindLive` は `""`、`KindUser` は基本形 `"user:" + id.user`）を返す。
  - `Parse(raw, expectedTD)` のエラー優先順位（[[0093]] 決定 6.4）は維持する：(1) `expectedTD` 妥当性 → (2) SPIFFE 構文・正準形（`ErrInvalidSyntax`）→ (3) トラストドメイン一致（`ErrForeignTrustDomain`）→ (4) 第 1 セグメントとセグメント数による種別判定（`ErrUnknownKind`）→ (5) 種別固有セグメント文法検査。
  - `FromPrincipal(p, expectedTD)` は `p.Type` が 7 種別のいずれかであることを検査したうえで `Parse(p.ID, expectedTD)` を呼び、`parsed.Principal() == p`（型とパスの整合）を検証する。

### 2. CA・ブートストラップ `/sys/` 記録の LKAL スキーマ（データ形状）

`/sys/` キーファミリーの全体カタログおよび `core/store/keyspace`・`spec/Nayutar/Keyspace.lean` の改訂は [[0109]] が、全 `/sys/` ファミリーのルート・書き手主体・Cedar アクション表は [[0112]] が所有する。本 ADR は、CA・CSR・参加トークン・ノードアイデンティティ台帳が用いる 5 記録の LKAL v0.3 スキーマとデータ契約を次のとおり固定する（いずれも [[0009]] のリソース封筒には入れず、空白なし LKAL-JSON とする）。

1. **`/sys/ca/bundle`（単一キー）**：
   - スキーマ ID `nayutar:sys/ca-bundle/0.1`。閉じたレコードで `trustDomain`（`string`）・`generation`（単調増加 `int >= 1`）・`roots`（順序付きレコード集合、`1..4` 件。各要素は `order`, `id`［RFC 1123 ラベル］, `certPEM`, `spkiSHA256`［64 文字小文字 hex］, `notBefore`, `notAfter`, `state` = `.verifying` | `.active` | `.retiring`）・**`activeIntermediates`**（順序付きレコード集合、`1..4` 件。各要素は `order`, `id`［RFC 1123 ラベル］, `spkiSHA256`［64 文字小文字 hex］, `notBefore`, `notAfter`, `state` = `.verifying` | `.active` | `.retiring`）を保持する。秘密鍵は一切含まない。
   - **`activeIntermediates` SPKI 許可リスト**：[[0112]] の `tls.Config.VerifyConnection` は、Root 鎖検証に加えて、証明書鎖に含まれる中間発行 CA の SPKI SHA-256 が `activeIntermediates` に含まれることを必須検査する。これにより、中間 CA 秘密鍵侵害時に Root CA をローテーションせず `activeIntermediates` から旧 SPKI を除去するだけで即時失効できる。
2. **`/sys/ca/signers/<id>`（`<id>` は RFC 1123 ラベル）**：
   - スキーマ ID `nayutar:sys/ca-signer/0.1`。`role`（`.root` | `.intermediate`）・`state`（`.verifying` | `.active` | `.retiring`）・`certPEM`・`chainPEM`（中間 CA のときは Root までの鎖）・`keyPEM`（PKCS #8 PEM 秘密鍵）・`notBefore`・`notAfter` を保持する。
   - **保存時暗号化（単一 `EncryptedStore` 統一）**：本 ADR 独自の `encryptedKey` 欄や専用 AAD 方式は設けず、`/sys/ca/keys/` のような別キー族も作らない。`/sys/ca/signers/<id>` の**値全体**を [[0118]] が定める単一の `EncryptedStore`（`NYTRENC1` エンベロープ暗号化、ストアキーを AEAD AAD に束縛）を通して etcd に暗号化保存する。
   - **HTTP 非公開不変条件**：`/sys/ca/signers/*` は `lk-gate` 内部の CA 署名器のみが `EncryptedStore` 経由で読み書きし、いかなる HTTP ルートにも公開しない（[[0112]]）。
3. **`/sys/csr/<id>`（`<id>` は RFC 1123 ラベル、自動生成時は 32 文字小文字 hex）**：
   - スキーマ ID `nayutar:sys/csr/0.1`。`requester`（正準 SPIFFE URI または `"bootstrap:<tokenId>"`）・`requestedSpiffeID`・`csrPEM`（PKCS #10 PEM）・`ttlSeconds`（`int`、`60..86400`）・`state`（`.pending` | `.approved` | `.issued` | `.denied` | `.expired`）・`certChainPEM`（`.issued` 時のみ）・`serialHex`（`.issued` 時のみ）・`decidedBy`（承認／却下主体、任意）・`createdAt`・`expiresAt`（RFC 3339 UTC）を保持する。
4. **`/sys/join-tokens/<tokenId>`（`<tokenId>` は `[a-z0-9]{6}`）**：
   - スキーマ ID `nayutar:sys/join-token/0.1`。`boundNode`（**必須**、1〜63 バイトの RFC 1123 ラベル）・`saltHex`（32 文字小文字 hex＝16 バイト暗号乱数）・`secretHashHex`（64 文字小文字 hex）・`replaceExisting`（`bool`、既定 `false`）・`createdBy`（正準 SPIFFE URI）・`createdAt`・`expiresAt`・`used`（`bool`）・`consumedAt`（任意）・`consumedSerialHex`（任意）を保持する。平文トークン秘密は一切保存しない。
5. **`/sys/node-identities/<node>`（`<node>` は 1〜63 バイトの RFC 1123 ラベル）**：
   - スキーマ ID `nayutar:sys/node-identity/0.1`。ノードのブートストラップ系譜と削除失効トゥームストーンを追跡する閉じたレコードであり、`generation`（単調増加 `int >= 1`）・`bootstrapSerialHex`（Join Token 消費時に発行された SVID のシリアル hex＝`join-token.consumedSerialHex`）・`activeSerialHex`（現行有効 SVID のシリアル hex；初回ブートストラップ時は `bootstrapSerialHex` と同値、自己更新時に新シリアルへ原子更新）・`previousSerialHex`（任意：直前自己更新の切替窓で許容する直前シリアル、新世代ブートストラップ時は空）・`revoked`（`bool`）・`updatedAt`（RFC 3339 UTC）を保持する。
   - **ノード失効の fail-closed 保証（専用 `RevokeNode` ルート・`DELETE` 連動・全リクエストシリアル検査・全ノード書込 `ModRev` 比較・オープンストリーム切断・初期同期前拒否；詳細・不変ガードは [[0112]] 所有）**：
     - **専用管理者ルート `POST /sys/node-identities/{node}/revoke`（Cedar アクション `RevokeNode`、[[0112]]）**：`/sys/node-identities/<node>` が存在する限り、**`/sys/nodes/<node>` の有無を問わず**（ブートストラップ直後・初回登録前の失効も含む）、単一の etcd `Txn` 内で `/sys/node-identities/<node>` へ **`revoked = true`** のトゥームストーンを書き込み（キー自体は削除しない）、同時に `/sys/nodes/<node>`（存在時）・`/sys/node-inventory/<node>`・`/sys/node-health/<node>` を削除する（アイデンティティ不在時は `404`）。
     - **`DELETE /sys/nodes/{node}` の失効連動**：`DELETE /sys/nodes/{node}` は `cluster-admin` 専用を維持し、**常に失効を含意（implies revoke）**する。同一 `Txn` 内で `/sys/nodes/<node>`・`/sys/node-inventory/<node>`・`/sys/node-health/<node>` を削除し、`/sys/node-identities/<node>` が存在すれば必ず `revoked = true` のトゥームストーンを書き込む。
     - **全 `Nayutar::Node` リクエストでのシリアル検査・初期同期前拒否・オープンストリーム切断**：`Nayutar::Node` 主体からの**すべてのリクエスト**は、対象 `/sys/node-identities/<node>` が存在し `revoked == false` かつピア証明書シリアルが `{activeSerialHex, previousSerialHex}`（空でない `previousSerialHex` のみ有効）に含まれる場合に限って受理する。この検査は **(i) `lk-gate` の全ルート**（`lk-gate` の `/sys/node-identities` watch cache を参照）、**(ii) `lk-live` の心拍リスナー**（`lk-live` へ `/sys/node-identities` 読取権限を付与し watch 追従）、および **(iii) `lk-node` の死活リスナー**（ノード間中継 `ping`/`ack`、`/sys/node-identities` の公開メタデータを watch 追従）の 3 境界すべてに適用し、**3 境界はいずれも自プロセスの `/sys/node-identities` watch cache が初期同期を完了するまで全 `Nayutar::Node` トラフィックを fail-closed で拒否する**。さらに `lk-gate` は、開いているすべての `Nayutar::Node` watch／ストリームについて、対象ノードが `revoked == true` へ遷移したか当該ストリームの証明書シリアルが `{activeSerialHex, previousSerialHex}` から外れた時点で即座に切断する（[[0112]]）。
     - **全ノード書込 `Txn` での `ModRev` 比較（失効 TOCTOU 遮断）**：`PUT /sys/nodes/{node}` および自己更新 `POST /sys/csr` に限らず、**`Nayutar::Node` 主体のために実行されるすべての書き込み `Txn`**（`PUT /sys/node-inventory/{node}`・`PATCH /sys/node-health/{node}`・`unit` および `volume` の `PatchStatus` を含む）は、シリアル検査で参照したリビジョンと一致する **`ModRev(/sys/node-identities/<node>)`** を CAS 比較条件に含めることで、アイデンティティ検査とストア更新の間に失効が割り込む競合（TOCTOU）を遮断する（[[0112]]）。
     - 再参加には管理者が新しい Join Token を発行して `generation + 1` をブートストラップしなければならない。また [[0124]] のリース回収は `revoked == true` のノードアイデンティティを常に「不在」として扱い、再登録可能とはみなさない。

### 3. CA の配置・2 層階層（Root + 中間発行 CA）・保存時暗号化

1. **CA の配置**：組み込み CA 署名器は **`lk-gate`（[[0109]]）内に配置**し、複数レプリカの `lk-gate` が共有 etcd の `/sys/ca/bundle`・`/sys/ca/signers/*` を `EncryptedStore` 上の CAS `Txn` で協調参照する。独立した CA デーモン（`lk-ca` や SPIRE Server 等）を設けないことで、`lk-gate` の「唯一の etcd クライアント」不変条件（[[0109]]）と単一 KEK 境界（[[0118]]）を維持する。
2. **2 層 PKI 階層（Root CA + 中間発行 CA）**：
   - **Root CA**：自己署名 X.509 v3 CA 証明書。鍵アルゴリズムは **ECDSA P-384 / SHA-384**、TTL **10 年**、`IsCA = true`、`MaxPathLen = 1`（孫 CA を許さず直下の中間 CA のみ許可）。
   - **中間発行 CA（Issuing CA）**：Root CA が署名する X.509 v3 CA 証明書。鍵アルゴリズムは **ECDSA P-256 / SHA-256**、TTL **90 日**、`IsCA = true`、`MaxPathLen = 0`（`MaxPathLenZero = true`、リーフ SVID のみ署名可能）。オンライン CSR 署名には常に中間発行 CA のみを用いる。
   - **Root 秘密鍵モード**：`gate.lkal` の `ca/rootKeyMode` で `.managed`（既定：Root 秘密鍵も `/sys/ca/signers/` へ `NYTRENC1` で暗号化保存し、中間 CA を残存 30 日で自動更新）または `.offline`（Root 秘密鍵を etcd に一切保存せず初期化出力先へ `0600` 出力し、中間 CA 更新時は運用者がオフライン署名済み中間 CA を投入）を選択できる。
3. **保存時暗号化（[[0118]] `NYTRENC1` `EncryptedStore` との統一）**：
   - `/sys/ca/signers/*` の etcd 値全体は [[0118]] の `EncryptedStore`（`NYTRENC1`）で暗号化・復号する。KEK の供給・KMS 連携・KEK ローテーション（`lk-gate re-encrypt`）は [[0118]] に一元化し、CA 専用の別暗号フォーマットや別 AAD 規約を持たない。

### 4. X.509-SVID プロファイル（SPIFFE X.509-SVID 仕様準拠）

CA が発行するすべての証明書、および検証器（[[0112]]）が受理するすべての X.509-SVID は、`X509-SVID.md` および RFC 5280 に厳格準拠する。

| 項目 | リーフ X.509-SVID | 中間発行 CA | Root CA |
| --- | --- | --- | --- |
| X.509 版 | v3 | v3 | v3 |
| 署名・公開鍵 | ECDSA P-256（既定）または Ed25519（CSR 受理）；RSA 2048 未満・SHA-1 は拒否 | ECDSA P-256 / SHA-256 | ECDSA P-384 / SHA-384 |
| シリアル番号 | 128-bit 正の暗号乱数（`sim.Rand` 経由） | 同左 | 同左 |
| `Subject` | 空（`pkix.Name{}`） | `CN=nayutar-intermediate-<id>` | `CN=nayutar-root-<id>` |
| URI SAN | **必須・厳密に 1 件**（非空パスの正準 SPIFFE ID）；SAN 拡張は **`critical = true`**（RFC 5280 §4.1.2.6） | **必須・厳密に 1 件**（パスなし `spiffe://<td >`） | **必須・厳密に 1 件**（パスなし `spiffe://<td >`） |
| DNS / IP SAN | サーバ待受を行う SVID（`KindGate`・`KindLive`・`KindNode`）のみ CA 設定許可リストの DNS/IP を任意付与可。クライアント認証には一切使わない | 付与しない | 付与しない |
| `BasicConstraints` | `critical = true`, `cA = false`, `pathLenConstraint` 不在 | `critical = true`, `cA = true`, `pathLenConstraint = 0` | `critical = true`, `cA = true`, `pathLenConstraint = 1` |
| `KeyUsage` | `critical = true`, **`digitalSignature` のみ**（`keyCertSign`・`cRLSign` は厳禁） | `critical = true`, **`keyCertSign` のみ** | `critical = true`, **`keyCertSign` のみ** |
| `ExtKeyUsage` | **`id-kp-serverAuth` と `id-kp-clientAuth` の双方を必ず設定** | 付与しない | 付与しない |
| 有効期間 | `NotBefore = now - 30s`、`NotAfter = min(now + ttl, issuer.NotAfter)`、ハード上限 **`MaxLeafTTL = 24h`** | `NotBefore = now - 30s`、TTL 90 日 | `NotBefore = now - 30s`、TTL 10 年 |

- **CSR 拡張の無条件破棄**：署名器は PKCS #10 CSR（RFC 2986）から**公開鍵・自己署名（所持証明 PoP）・単一 URI SAN** のみを取り出し、CSR に含まれる `Subject`・`BasicConstraints`・`KeyUsage`・`ExtKeyUsage`・任意 DNS/IP SAN・その他拡張をすべて無視して CA 側プロファイルを強制適用する。

### 5. 主体クラス別 TTL・期限前自動ローテーション・失効戦略

1. **主体クラス別 SVID TTL**（すべての要求は `60s <= ttl <= classMaxTTL <= 24h` とし、範囲外は `400` で拒否する）：

| 主体クラス | `identity.Kind` | 既定 TTL | 最大 TTL |
| --- | --- | --- | --- |
| ゲート（`lk-gate`） | `KindGate` | 4 時間 | 12 時間 |
| コントローラ（`lk-reconciler`） | `KindController` | 4 時間 | 12 時間 |
| スケジューラ（`lk-scheduler`） | `KindScheduler` | 4 時間 | 12 時間 |
| 死活集約器（`lk-live`） | `KindLive` | 4 時間 | 12 時間 |
| ノード（`lk-node`） | `KindNode` | 12 時間 | 24 時間 |
| 利用者・管理者（`lk` CLI） | `KindUser` | 8 時間 | 24 時間 |
| ワークロード（将来 ADR 予約） | `KindUnit` | 1 時間 | 4 時間 |

2. **期限前自動ローテーション**：
   - 全常駐プロセス（`lk-gate`・`lk-reconciler`・`lk-scheduler`・`lk-live`・`lk-node`）は、現在の SVID 有効期間（`NotAfter - NotBefore`）の **50% 経過時点 ＋ 一様ジッタ ±5%**（`sim.Clock`・`sim.Rand` 経由）で新しい秘密鍵ペアと PKCS #10 CSR を生成し、既存 TLS 1.3 mTLS 接続越しに `POST /sys/csr` へ自己更新を要求する（`lk-gate` は内部 CA で自己更新し、`lk-reconciler` はホストする各 `/controller/<name>` SVID を個別に更新する）。
   - 更新失敗時は指数バックオフ（初期 5 秒・係数 2・上限 5 分＋ジッタ）で再試行し、残存期間が 20% を切った時点で警告メトリクス・イベントを発報する。
   - 取得した新証明書鎖と新秘密鍵は `atomic.Pointer[tls.Certificate]` へ無停止スワップし、`tls.Config.GetCertificate` / `GetClientCertificate` が以降のハンドシェイクへ即座に供給する。ディスク永続化を行うノード鍵は同一ディレクトリに `0600` 一時ファイル作成 → `fsync` → 原子的 `rename` で更新する。
3. **失効戦略（CRL / OCSP 非採用）**：
   - **CRL および OCSP は採用しない**。通常運用における資格情報露出窓は短命 TTL（1–12 時間）で有界化する。
   - **個別主体の緊急即時遮断とノード世代識別**：
     - **ノード主体（`Nayutar::Node`）の失効**：同一ノード名 `N` の世代 $g$ と再参加後の世代 $g+1$ はまったく同じ SPIFFE ID（`spiffe://<td >/node/<N>`）を共有するため、**Cedar `forbid` ポリシー単体ではノードの世代を区別できない**（SPIFFE ID を `forbid` すれば新世代 $g+1$ まで遮断され、`forbid` を外せば有効期限内の旧世代 $g$ SVID が再び通ってしまう）。**世代を区別して fail-closed 失効を担うのは、`/sys/node-identities/<N>`（`revoked == false` かつ `serial ∈ {activeSerialHex, previousSerialHex}`）に対する全リクエストごとの証明書シリアル検査、全ノード書込 `Txn` での `ModRev(/sys/node-identities/<N>)` CAS 比較、失効またはシリアル離脱時のオープン `Nayutar::Node` watch／ストリーム即時切断、および `/sys/node-identities` watch cache 初期同期完了前の fail-closed 拒否である**（`lk-gate` 全ルート・`lk-live` 心拍・`lk-node` 死活リスナーの中継 `ping` に適用、[[0112]] 所有）。管理者は専用ルート **`POST /sys/node-identities/{node}/revoke`**（`RevokeNode`、`/sys/nodes/<N>` 不在でもアイデンティティ存在時は常にトゥームストーン書込）または失効連動する **`DELETE /sys/nodes/{node}`** によって旧世代を即時失効させ、新 Join Token による `generation + 1` 再参加時に旧世代 SVID を全境界で継続遮断したまま新世代のみ受理できる。
     - **非ノード主体の緊急遮断**：`Nayutar::User`・`Nayutar::Unit` 等の個別主体は、[[0112]] の Cedar `forbid` ポリシーを `/sys/policies/` へ追加して全 `lk-gate` レプリカへ即時反映する（既存 SVID でもミリ秒単位で `403` 遮断）。
   - **CA 秘密鍵侵害時の緊急一括失効**は、決定 6 の CA ローテーションを短縮ドレインで実行し、侵害 CA を `/sys/ca/bundle` から即時除去する。**中間発行 CA のみの侵害時は Root CA をローテーションせず、`/sys/ca/bundle` の `activeIntermediates` から侵害中間 CA の SPKI SHA-256 を除去する**だけで、watch 伝搬後の全 `VerifyConnection` が旧中間 CA 署名の SVID を即時拒否する。

### 6. トラストバンドル配布と 4 フェーズ無停止 CA ローテーション

1. **配布経路**：
   - `GET /sys/ca/bundle` および `GET /sys/ca/bundle?watch=true`（[[0029]] の NDJSON watch 契約と同一）で `/sys/ca/bundle` を配布する。全コンポーネントは watch で最新バンドルを受信し、`tls.Config.GetConfigForClient`（サーバ側 `ClientCAs`）とクライアント側 `RootCAs` を無停止更新する。
   - 証明書鎖の送信：すべてのサーバおよびクライアントは、TLS 1.3 ハンドシェイク時に**リーフ SVID に加えて署名元の中間発行 CA 証明書を鎖として送信する**（Root CA 証明書自体は送信不要）。各ピアの `VerifyConnection`（[[0112]]）は、`roots` への鎖検証に加えて、送信された中間発行 CA 証明書の SPKI SHA-256 が `/sys/ca/bundle` の **`activeIntermediates`** 許可リストに含まれることを検証する。これにより中間 CA 侵害時も Root CA を変えずに `activeIntermediates` 更新だけで失効できる。
2. **4 フェーズ無停止 CA ローテーション（Root CA・中間 CA 共通の状態機械）**：
   - **Phase 1（Prepare / `.verifying`）**：新 CA 鍵・証明書を生成し `/sys/ca/signers/<new>`（`.verifying`）へ保存する。同時に `/sys/ca/bundle` を更新し、Root ローテーション時は `roots` へ、中間 CA ローテーション時は **`activeIntermediates`** へ新 CA（`spkiSHA256`）を `.verifying` で追加して `generation` を 1 増やす。全コンポーネントへのバンドル伝搬待機（既定：伝搬窓 10 分、緊急失効時は短縮可）を完了する。
   - **Phase 2（Promote / `.active`）**：単一 CAS `Txn` で `/sys/ca/signers/*` および `/sys/ca/bundle`（`roots` または `activeIntermediates`）の双方において新 CA を `.active`、旧 CA を `.retiring` に切り替える。以降の新規・更新 SVID はすべて新 CA が署名する。重複バンドル（および重複 `activeIntermediates` 窓）により新旧双方の SVID が検証可能である。
   - **Phase 3（Drain）**：旧 CA で署名された最長リーフ有効期限（`maxIssuedNotAfter`、最大 `MaxLeafTTL = 24h`＋クロック余裕 5 分；侵害緊急失効時は短縮可）の経過を待ち、存続中の全 SVID が新 CA 側へ自動ローテーションし終えるのを待つ。
   - **Phase 4（Prune）**：旧 CA を `/sys/ca/signers/<old>` と `/sys/ca/bundle`（Root ローテーション時は `roots`、**中間 CA ローテーション時は `activeIntermediates`**）から削除し、`generation` を 1 増やす。以降は旧 Root 署名・旧中間 CA 署名のいずれであっても、`roots` 検証または `activeIntermediates` SPKI 許可リスト検査によりすべての TLS 検証（`VerifyConnection`）で確実に拒否される。

### 7. CSR・参加トークン・ブートストラップ経路の振る舞い

各ルートの書き手主体・Cedar アクションの正準表は [[0112]] が所有する。本 ADR は CA／トークン側のプロトコル動作を次のとおり固定する（ペイロードはすべて `application/vnd.nayutar.lkal+json`）。

- **`GET /sys/ca/bundle`（`?watch=true` 可）**：通常 mTLS リスナーでは全認証済み主体へ、専用 `bootstrapListen` では Root ピン検証後の未参加ノードへ最新トラストバンドルを返す。
- **`POST /sys/csr`**：自己更新 CSR（CSR の URI SAN == 呼び出し元 SPIFFE ID）は同期検証・自動署名し `201 Created` で証明書鎖を即時返却する。他主体向け CSR は `.pending` 記録を作成して `202 Accepted` を返す。
  - **ノード自己更新時のトゥームストーン・世代検査**：全 `Nayutar::Node` リクエスト共通の watch cache シリアル検査（決定 2.5）に加え、`KindNode` の自己更新 CSR では `/sys/node-identities/<node>` の `ModRev` を比較条件とする単一 CAS `Txn` で、(i) `/sys/node-identities/<node>` が存在し **`revoked == false`** であること、(ii) 呼び出し元 SVID のシリアル番号が現行世代の `{activeSerialHex, previousSerialHex}` に一致すること、(iii) `/sys/nodes/<node>` が存在すること、をすべて検証したうえで新 SVID を署名し、同一 `Txn` で `previousSerialHex = old.activeSerialHex`・`activeSerialHex = newSerialHex` へ更新する。`revoked == true` のトゥームストーン存在時またはシリアル不一致時は `403 Forbidden` で拒否し、削除・失効済みノードの自動延命を防ぐ。
- **`POST /sys/node-identities/{node}/revoke`（Cedar アクション `RevokeNode`、`cluster-admin` 専用、[[0112]]）**：`/sys/node-identities/<node>` が存在する限り（`/sys/nodes/<node>` の存在有無を問わず）、単一 `Txn` で `revoked = true` トゥームストーンを書き込み、同時に `/sys/nodes/<node>`（存在時）・`/sys/node-inventory/<node>`・`/sys/node-health/<node>` を削除する。アイデンティティが存在しない場合は `404` を返す。`DELETE /sys/nodes/{node}` も `cluster-admin` 専用であり、同一 `Txn` で失効トゥームストーンを書き込む（失効を含意する）。
- **`GET /sys/csr/{id}`・`POST /sys/csr/{id}/approve`・`POST /sys/csr/{id}/deny`**：状態取得と、管理者による `.pending` → `.issued`（署名発行）／`.denied` への CAS 遷移。
- **`POST /sys/join-tokens`**：必須の `boundNode`（1〜63 バイトの RFC 1123 ラベル）・`ttlSeconds`・`replaceExisting` を受け、平文トークンを**作成応答 1 回限り**返却し、ストアにはハッシュのみ保存する。
- **`GET /sys/join-tokens`（一覧ルート）・`GET /sys/join-tokens/{id}`・`DELETE /sys/join-tokens/{id}`**：未使用／消費済みトークンのメタデータ一覧・照会（秘密は一切返さない）および未使用トークンの即時破棄。
- **`POST /sys/bootstrap/node`（専用 `bootstrapListen` リスナー限定）**：`gate.lkal` の `bootstrapListen` 上で TLS 1.3（サーバ証明書検証必須、クライアント証明書不要、平文 `h2c` 禁止）により受理し、本文の Join Token を原子的 CAS で消費して `spiffe://<td >/node/<boundNode>` X.509-SVID を発行する。通常 API リスナーでは本ルートを提供せず、`tls.RequireAndVerifyClientCert` を一切緩めない。

### 8. ワンタイム・ノード参加トークン（Node Join Token）

1. **トークン形式**：`ntj1.<tokenId>.<secret>`
   - `ntj1`：固定フォーマット版接頭辞（ログ／リポジトリ誤混入時のシークレット検知を容易にする）。
   - `<tokenId>`：`[a-z0-9]{6}`（6 文字、約 31 bit、`/sys/join-tokens/<tokenId>` のキーかつ監査識別子）。
   - `<secret>`：`[a-z0-9]{32}`（32 文字、約 165 bit 暗号学的エントロピー、`sim.Rand` 経由の拒否サンプリングで一様生成）。
2. **保存時ハッシュと定数時間検証**：
   - ストアには 16 バイト暗号乱数 `salt` と **`SHA-256(salt || "nayutar-join-token-v1:" || secret)`** のみ保存する。検証時は `crypto/subtle.ConstantTimeCompare` を用いる。
3. **TTL・単一使用（原子的消費）・必須 `boundNode` 拘束**：
   - **TTL**：既定 **15 分**（900 秒）、最小 60 秒、最大 **24 時間**（86,400 秒）。期限切れトークンは `401 Unauthorized` で拒否し、期限切れ＋1 時間経過後に GC する。
   - **単一使用（CAS 消費）と `/sys/node-identities/<boundNode>` への原子束縛**：`POST /sys/bootstrap/node` は `/sys/join-tokens/<tokenId>` と `/sys/node-identities/<boundNode>` の双方の `ModRev` を比較条件とする単一 etcd `Txn` で、`used == false && expiresAt > now` を検証しつつ、(a) トークンを `used = true`・`consumedSerialHex = newSerialHex` へ原子更新し、(b) `/sys/node-identities/<boundNode>` を作成（不在時は `generation = 1`）または新世代へ更新（`revoked == true` または `replaceExisting == true` 時は `generation = old.generation + 1`、`previousSerialHex` 消去、`revoked = false`）して `bootstrapSerialHex = newSerialHex`・`activeSerialHex = newSerialHex` を書き込む。2 台のノードが同一トークンを同時に送信しても、線形化可能に厳密 1 台のみ成功し、他方は `401 Unauthorized` で拒否される。
   - **必須 `boundNode` 拘束と全ノード書込 `Txn` の `ModRev` シリアル束縛**：すべての参加トークンは生成時に **`boundNode`（1〜63 バイトの RFC 1123 ラベル）を必須指定**とし、**`spiffe://<td >/node/<boundNode>` ただ 1 つのみ**を発行できる。`boundNode` 未指定のトークン発行は `400` で拒否する。CSR の URI SAN が `spiffe://<td >/node/<boundNode>` と完全一致しない場合は、トークン消費前に `401`（詳細非漏洩）で拒否する。また `/sys/nodes/<boundNode>` または未失効（`revoked == false`）の `/sys/node-identities/<boundNode>` が既に存在し `replaceExisting == false` の場合はトークンを消費せず `409 Conflict` で拒否する。続く `PUT /sys/nodes/<boundNode>` は、`/sys/node-identities/<boundNode>` が `revoked == false` かつピア SVID シリアルが `{activeSerialHex, previousSerialHex}` に一致することを確認したうえで、**`ModRev(/sys/nodes/<boundNode>) == 0`（create-only）と `ModRev(/sys/node-identities/<boundNode>) == expectedIdentityModRev` の双方を比較条件とする単一 etcd `Txn`** で作成する。同様に、後続のすべての `Nayutar::Node` 書込 `Txn`（`PUT /sys/node-inventory`・`PATCH /sys/node-health`・`unit`/`volume` `PatchStatus`・自己更新 CSR）も `ModRev(/sys/node-identities/<boundNode>)` 比較を含めることで、アイデンティティ検査から書き込み完了までの隙間に `POST /sys/node-identities/<boundNode>/revoke` が割り込む TOCTOU 競合を原子的に防ぐ（[[0112]]）。なお `replaceExisting == true` または失効後に新トークンで `generation + 1` をブートストラップすると `activeSerialHex` が更新され `previousSerialHex` が消去されるため、旧世代の有効期限内 SVID も全境界のシリアル検査とオープンストリーム即時切断により即座に無効化される。
4. **TOFU 禁止（サーバ検証ピン）**：
   - 未参加の `lk-node` は `node.lkal` の **`gate`** セクション（[[0109]]・[[0114]]）に、帯域外で受け取った **`caPin`（`sha256:<64hex>`、Root CA の SPKI SHA-256）**および／または初期 **`caBundleFile`**（初回ブートストラップ時はいずれか必須の `at-least-one` 制約）と参加トークンファイルパスを宣言する（常駐バイナリの CLI フラグは `-config` と `-version` のみに限定する）。
   - `lk-node` は `bootstrapListen` への TLS 1.3 ハンドシェイクで、`lk-gate` のサーバ SVID 鎖がピン留め Root に繋がりかつ URI SAN が `KindGate`（`spiffe://<td >/gate/<instance>`）であることを検証してからトークンを送信する。ピン未指定の未参加起動は fail-closed で拒否する。

### 9. クラスタ初期化時の管理者・制御面ブートストラップ資格情報発行（[[0109]] との境界）

プロセス分割と起動手順自体は [[0109]] が定める。本 ADR は暗号学的ブートストラップ契約を次のとおり固定する。

1. 1 回限りの運用サブコマンド **`lk-gate init -config gate.lkal`**（etcd 接続＋[[0118]] の KEK 設定を `gate.lkal` から読み込み実行；常駐フラグ規約に従い追加のアドホックフラグを持たず、出力ディレクトリ・初期インスタンス一覧・CA パラメータはすべて LKAL 設定ファイルから読む）が以下を原子的に初期化する（既に `/sys/ca/bundle` が存在する場合は上書きせず終了コード非ゼロで拒否）：
   - `gate.lkal` の `trustDomain`（`identity.ParseTrustDomain` 合格必須）を検証する。
   - Root CA と初代中間発行 CA を生成し、`/sys/ca/bundle` と `NYTRENC1` 暗号化済み `/sys/ca/signers/*` を etcd へ書き込む。
   - 制御面初期 SVID と初回管理者 SVID、および `ca-bundle.pem` と Root SPKI ピン文字列を、設定指定の出力先（パーミッション `0700`、各秘密鍵 `0600`）へ出力する：
     - `lk-gate` レプリカ用：`spiffe://<td >/gate/<instance>`
     - `lk-reconciler` ホスト対象コントローラ用：`spiffe://<td >/controller/workload`・`/controller/job`・`/controller/endpoints`・`/controller/volume`・`/controller/subnet-ipam`
     - `lk-scheduler` 用：`spiffe://<td >/scheduler/default`
     - `lk-live` レプリカ用：`spiffe://<td >/live/<instance>`
     - 初回管理者用：`spiffe://<td >/user/admin`（既定 TTL 8 時間）
2. これにより `lk-gate` の通常 API はクラスタ起動第 1 秒から完全 TLS 1.3 mTLS で稼働でき、無認証起動モードも `h2c` モードも一切持たない。
3. 管理者証明書の通常更新は有効期間内の `POST /sys/csr` 自己更新で行う。全管理者証明書が失効した緊急ブレイクグラス時は、etcd と KEK へのホスト権限を持つ運用者が運用サブコマンド **`lk-gate issue-admin -config <issue-admin.lkal>`**（対象 `user`・`ttl`・出力先を LKAL ファイルから読み込む）をローカル実行して短期管理者 SVID を再発行し、同時に監査イベントを出力する。

### 10. ワークロード SVID の後続分離と検証オラクル・保護 Lean モデルの扱い

1. **ワークロード SVID（`KindUnit`）のスコープ外**：コンテナ内ワークロード（`Nayutar::Unit`）に対する X.509-SVID 配布は、後続の Workload API ADR において `lk-node` がローカル Unix ドメインソケット上で SPIFFE Workload API（`SPIFFE_Workload_API.md`）を提供し、自ノードに配置された `unit` に限って CA へ委任 CSR を発行する設計とする。本 ADR の CA・プロファイル・`core/identity` はその接続点としてそのまま機能する。
2. **純粋核と単体・ファズ試験（`core/ca`・`core/identity`）**：
   - `core/ca` の証明書プロファイル生成・X.509-SVID 検証・PKCS #10 CSR 検証・Join Token 解析／ハッシュ照合・CA バンドル 4 フェーズ状態遷移を、直接の時計・乱数・ネットワーク・ディスク・ストア参照を持たない純粋核として実装し、`core/boundaries_test.go` の検査を通す。
   - 単体表テスト＋Go ファズ試験（`FuzzVerifyX509SVID`, `FuzzVerifyCSR`, `FuzzParseJoinToken`, `core/identity` 全 7 種別 `FuzzParse` / `FuzzPrincipalRoundTrip`）で、(a) URI SAN 0 件・2 件・非正準・`#` フラグメント・他トラストドメイン・64 バイト以上のノード名・予約コントローラ名 `/controller/unit-placement` および `/controller/live` の拒否（`ErrInvalidController`）・`KindLive` の `ActorID() == ""`、(b) `cA=true` リーフ・`keyCertSign` リーフ・片側 EKU 欠落・TTL 超過・`activeIntermediates` 外の中間 CA SPKI 拒否、(c) CSR 内への `IsCA=true` や別 SAN 注入がすべて無視／拒否されることを証明する。
3. **Lean 4 モデル・DRT とユーザー所有保護ファイルの扱い**：
   - `core/identity` の 6 非 `unit` 種別追加に合わせて **`spec/Nayutar/Identity.lean`**（現在 `Statements/` の推移的 import 閉包外）と DRT スイート **`nayutar-drt identity`**（`core/drt/identity_drt_test.go`）を拡張し、全 7 種別の構文・エラー優先順位・予約コントローラ名（`unit-placement`・`live`）拒否・正準往復性・Cedar 主体／`ActorID` 写像（`KindUnit` のみ `spiffe://`、`KindGate`/`KindLive` は `""`、他非 `unit` は非 URI `ActorID`）を PR 1,000 件／main 10,000 件で機械照合する。
   - **ユーザー所有保護ファイルに関する明示（[[0042]]）**：エージェントは `spec/Nayutar/Statements/`・`spec/comparator.json` および推移的保護モデル（`spec/Nayutar/Keyspace.lean`）を一切編集しない。変更はすべてユーザーがリポジトリ外パッチとして適用する。
     - **保護 `spec/Nayutar/Keyspace.lean` の変更**：`/sys/ca/bundle`・`/sys/ca/signers/<id>`・`/sys/csr/<id>`・`/sys/join-tokens/<tokenId>`・`/sys/node-identities/<node>` を含む `/sys/` ファミリー追加に伴う `Family`・`encode`・`parse`・`rel` の改訂は [[0109]] のカタログに一括列挙し、対応する Go/DRT 変更の前にユーザーが適用する。`spec/Nayutar/Keyspace.lean` の推移的 import 閉包に属する保護定理は、**`Statements/Envelope.lean`（10）・`Statements/Refs.lean`（8）・`Statements/K8sMap.lean`（5）・`Statements/OrderedSet.lean`（9）・`Statements/Ownership.lean`（16）・`Statements/Patch.lean`（10）の計 58 定理**である（`Envelope.lean`・`Refs.lean`・`K8sMap.lean` が直接 import し、`OrderedSet.lean`・`Ownership.lean`・`Patch.lean` が `Envelope.lean` 経由で推移的に import する）。
     - **新規保護定理主張の候補（ユーザー適用一式）**：アイデンティティ拡張を定理保護へ引き上げる場合、ユーザーがリポジトリ外パッチとして次の 4 箇所を同期更新する：(1) **`spec/Nayutar/Statements/Identity.lean`**、(2) ルート **`spec/Nayutar/Statements.lean`**（import 到達性検査 `core/theoremguard.go:24-25`）、(3) **`spec/comparator.json`**、(4) **`.claude/settings.json`** の `permissions.deny` 配列へ正確なルール文字列 **`"Edit(spec/Nayutar/Identity.lean)"`**（および `Statements/Identity.lean` が推移的に import する新規モデルがあればそのすべてに対する `"Edit(spec/Nayutar/<Model>.lean)"`）を追加する（定理ガード `core/theoremguard.go:578-583, 713-760` の `CheckClaudeSettingsProtectionBytes` が `Edit(...)` 形式を必須検証する；なお `.github/CODEOWNERS` は `/spec/ @Kaikei-e` で包括済み、`guard_protected_paths.py` は動的閉包で保護）。追加すべき主張は次の 5 件とする：`identity_parse_string_roundtrip`、`identity_principal_bijection`、`identity_kind_namespaces_disjoint`、`identity_foreign_trust_domain_rejected`、`identity_unit_tenant_isolation`。
4. **`etcd` タグ付き結合試験（`go test -tags etcd ./core/ca/... ./core/wire/...`）**：
   - 3 メンバー実 etcd 上で、(a) 同一 Join Token に対する 2 並行 `POST /sys/bootstrap/node` のうち厳密に 1 件のみ成功・1 件が `401` 拒否され、成功した SVID シリアルが `/sys/node-identities/<node>` に原子記録されること、(b) `PUT /sys/nodes/{node}`（create-only）および後続の全 `Nayutar::Node` 書込 `Txn`（`node-inventory`・`node-health`・`unit`/`volume` `PatchStatus`・自己更新 CSR、[[0112]]）が `ModRev(/sys/node-identities/<node>)` 比較付き `Txn` で現行世代シリアルのみ受理し、`PUT /sys/nodes/{node}` の既存時に `409`（`liveness.ErrExists`）を返し、並行する `POST /sys/node-identities/{node}/revoke` と競合しても失効済みアイデンティティの書き込みが絶対に成立しないこと、(c) `POST /sys/node-identities/{node}/revoke` が `/sys/nodes/{node}` の有無を問わず `/sys/node-identities/<node>` へ `revoked = true` トゥームストーンを書き `/sys/nodes`・`/sys/node-inventory`・`/sys/node-health` を同一 `Txn` で削除すること、`DELETE /sys/nodes/{node}` が失効を含意すること、失効または `generation + 1` 再参加・シリアル切替に伴う旧シリアル離脱時に開いている `Nayutar::Node` watch／ストリームが即時切断されること、`/sys/node-identities` watch cache 初期同期完了前に 3 境界（`lk-gate`・`lk-live`・`lk-node` 死活リスナー）が全 `Nayutar::Node` トラフィックを fail-closed で拒否すること、および旧世代の有効期限内 SVID が 3 境界のすべてで（Cedar `forbid` なしでも）拒否されること、(d) `POST /sys/csr`（自己更新および `.pending` → `approve` → `GET`）と `GET /sys/join-tokens` 一覧の一貫フロー、(e) etcd の生 `Get` で `/sys/ca/signers/*` が `NYTRENC1` 暗号文（平文秘密鍵なし）であり、`/sys/join-tokens/*` に平文トークン秘密が一切含まれないこと、を検証する。
5. **`sim.Clock` 決定論的ローテーション試験（`testing/synctest`＋`sim.Clock`＋`sim.Rand`＋`sim.MemNet`）**：
   - 実時間待ちゼロで、(a) SVID 有効期間の 50% ± 5% での自動更新と無停止切替、(b) 一時的 CA 障害時の指数バックオフ回復、(c) Root CA および中間 CA の 4 フェーズローテーション全期間（`roots` および `activeIntermediates` の重複窓を含む）を通じて既存・新規 mTLS 接続が 1 回も失敗せず、Phase 4 完了後に旧 Root 署名および `activeIntermediates` から除去された旧中間 CA 署名の SVID が（Root CA 無変更のままでも）確実に `VerifyConnection` で拒否されることを検証する。
6. **検証コマンド**：
   ```sh
   test -z "$(gofmt -s -l .)" && go vet ./...
   go test ./... && go test -race ./...
   go test -tags drt ./core/drt/...
   go test -tags etcd ./core/ca/... ./core/wire/...
   (cd spec && lake build) && (cd spec && lake comparator)
   govulncheck -test ./... && govulncheck -test -tags drt,etcd ./...
   python3 scripts/agent-harness/harness_selfcheck.py
   ```

## 根拠（調査結果・出典）

1. **内部不変条件の整合**：
   - `core/identity/identity.go:13-310`（[[0093]]）は既に `MaxIDLen = 2048`・単一トラストドメイン・`keyspace.ValidateTenant`/`ValidateName` 埋め込み・`IsReservedPrincipalType` の枠組みを持つ。同時に `core/resource/objects.go:41, 163, 183` は `spiffe://` 接頭辞 `ActorID` を検証済み `KindUnit` のみに限定しており、[[0104]] はスケジューラの `ActorID` を `controller:unit-placement` に固定している。SVID と `ActorID` を明確に分離し本 ADR で単一対応表を定めることで、既存コード・[[0093]]・[[0104]] のいずれとも矛盾せずに 7 主体へ拡張できる。
   - `/sys/ca/signers/*` の保存時保護を [[0118]] の `NYTRENC1` `EncryptedStore` へ一本化することで、鍵管理・KEK ローテーション・AAD 束縛の二重実装を排除できる。
   - `core/liveness`・`core/nodehealth` の `/sys/` LKAL-JSON スキーマ運用（[[0024]]・[[0091]]・[[0092]]）を踏襲することで、CA バンドル・CSR・トークンにも既存の CAS `Txn`・watch・スキーマ検証をそのまま再利用できる。
2. **SPIFFE X.509-SVID および Trust Bundle 仕様**：
   - SPIFFE ID 仕様は URI フラグメント（`#`）やクエリ・パーセント符号化を禁止し、SPIFFE X.509-SVID 仕様は、リーフ SVID に厳密に 1 件の URI SAN（非空パス、`Subject` 省略時は SAN を critical）、`BasicConstraints` の `cA=false`・`pathLenConstraint` 不在、critical な `KeyUsage`（`digitalSignature` 必須、`keyCertSign`/`cRLSign` 禁止）、および EKU 付与時の `id-kp-serverAuth`＋`id-kp-clientAuth` 双方必須を規定する。また長寿命証明書＋CRL/OCSP ではなく短命 SVID＋自動ローテーションを基本原則とする。
   - 出典：
     - SPIFFE ID and Trust Domain Specification: https://github.com/spiffe/spiffe/blob/main/standards/SPIFFE-ID.md
     - SPIFFE X.509-SVID Specification: https://github.com/spiffe/spiffe/blob/main/standards/X509-SVID.md
     - SPIFFE Trust Domain and Bundle Specification: https://github.com/spiffe/spiffe/blob/main/standards/SPIFFE_Trust_Domain_and_Bundle.md
     - SPIFFE Workload API Specification: https://github.com/spiffe/spiffe/blob/main/standards/SPIFFE_Workload_API.md
3. **kubeadm ブートストラップトークンと SPIRE `join_token` の比較検証**：
   - Kubernetes `kubeadm` のブートストラップトークンは `[a-z0-9]{6}.[a-z0-9]{16}`（秘密部 16 文字 ≒ 82.7 bit）で、`kube-system` の Secret に**平文保管**され、既定 TTL 24 時間・**既定で複数ノード使い回し可能（multi-use）**かつ任意ノード名の CSR を提出できる（`system:bootstrappers` グループ）。
   - 一方 SPIRE の `join_token` ノードアテスタは**単一使用（single-use）**・短命 TTL で、1 回のノード参加完了と同時に失効する。
   - Nayutar は両者の長所を取りつつ弱点を除いた設計を採る：人間が扱える `<tokenId>.<secret>` 構造を保ちつつ、(a) 秘密部を 32 文字（約 165 bit）へ倍増、(b) ストア保存はソルト付き SHA-256 ハッシュのみ（平文非保存）、(c) etcd CAS `Txn` による厳密な単一使用、(d) 生成時に単一 `boundNode`（1〜63B RFC 1123 ラベル）へ必須拘束（任意ノード名ミント禁止）、(e) 既定 TTL 15 分、を標準とする。
   - 出典：
     - Kubernetes Authenticating with Bootstrap Tokens: https://kubernetes.io/docs/reference/access-authn-authz/bootstrap-tokens/
     - Kubernetes Kubelet TLS Bootstrapping: https://kubernetes.io/docs/reference/access-authn-authz/kubelet-tls-bootstrapping/
     - SPIRE Server NodeAttestor `join_token` Plugin: https://github.com/spiffe/spire/blob/main/doc/plugin_server_nodeattestor_jointoken.md
4. **暗号・PKI・Go 標準ライブラリ仕様（Go 1.27.3）**：
   - RFC 5280（X.509 v3 プロファイル：シリアル番号・SAN critical 規則・BasicConstraints・KeyUsage・EKU）: https://datatracker.ietf.org/doc/html/rfc5280
   - RFC 2986（PKCS #10 CSR v1.7）: https://datatracker.ietf.org/doc/html/rfc2986
   - RFC 8446（TLS 1.3）: https://datatracker.ietf.org/doc/html/rfc8446
   - Go 標準ライブラリ `crypto/tls`・`crypto/x509`（Go 1.27.3、`GetCertificate`・`GetClientCertificate`・`GetConfigForClient`・`VerifyConnection`）: https://pkg.go.dev/crypto/tls , https://pkg.go.dev/crypto/x509

## 検討した代替案

1. **外部 SPIRE Server / Agent や独立 `lk-ca` プロセスを G1 の必須前提とする**
   - **却下理由**：外部 SPIRE や独立 `lk-ca` は `lk-gate` 以外の第 2 の etcd クライアントおよび別系統の KEK 管理を持ち込み、[[0109]] の「`lk-gate` が唯一のストア窓口」不変条件・LKAL 宣言一貫性・`sim.Clock` 決定論的シミュレーションと衝突する。標準仕様である SPIFFE ID / X.509-SVID / Trust Bundle 形式に厳格準拠した組み込み CA を `lk-gate` に置けば、将来外部 SPIRE や外部 Root CA と連携・フェデレーションする道を開いたまま、G1 で自己完結した堅牢な PKI を実現できる。
2. **全主体の `ActorID` を正準 SPIFFE URI（`spiffe://...`）に統一し、`user` の `fieldManager` を URI フラグメント `#` で表す**
   - **却下理由**：`core/resource/objects.go:183`（[[0093]]）は `spiffe://` 接頭辞 `ActorID` を `unit` 専用に予約しており、[[0104]] はスケジューラを `controller:unit-placement` に固定している。さらに `SPIFFE-ID.md` §2.2 は URI フラグメント `#` を明示禁止している。認証主体（SVID）と所有権 `ActorID` を分離し、`ScopeResolver` で `controller:<name>`・`node:<node>`・`user:<user>[/<fieldManager>]`・`unit` 正準 URI へ写像する方が既存契約・標準仕様の双方と完全に整合する。
3. **Root CA 1 層のみでリーフ SVID を直接署名する**
   - **却下理由**：Root 秘密鍵が常時オンラインの `lk-gate` メモリ上に置かれることになり、侵害時の影響範囲が最大化するとともに、オフライン Root CA や外部 KMS/HSM への移行時に PKI 階層を作り直す羽目になる。Root（10 年・`MaxPathLen=1`）＋中間発行 CA（90 日・`MaxPathLen=0`）の 2 層に `/sys/ca/bundle` の `activeIntermediates` SPKI 許可リストを組み合わせれば、Root 鍵をオンライン署名から分離したまま中間 CA 侵害を Root ローテーションなしで即時失効でき、`.offline` Root モードも最初から自然に収まる。
4. **`/sys/ca/signers/*` に独自の `encryptedKey`＋専用 AAD 暗号化層を設ける**
   - **却下理由**：[[0118]] の `NYTRENC1` `EncryptedStore` と暗号形式・KEK ローテーション手順が二重化し、実装・監査・`lk-gate re-encrypt` の複雑さが増す。`/sys/ca/signers/*` の値全体を `NYTRENC1` `EncryptedStore` で暗号化すれば、単一の暗号境界と鍵更新手順に収束する。
5. **kubeadm 型のマルチユース・非ノード拘束トークン（平文 Secret 保存）または長寿命証明書＋CRL/OCSP を採用する**
   - **却下理由**：平文保存・マルチユース・任意ノード名ミントはトークン 1 件の漏洩被害を無制限に広げる。また CRL は G2 規模（50,000 ノード）で肥大化し、OCSP はオンライン障害時に fail-open か全面停止の二択を強いる。単一使用 CAS＋ハッシュ保存＋必須 `boundNode` 拘束と、短命 SVID＋Cedar `forbid`＋重複バンドル CA ローテーションの方が分散システムとして健全である。
6. **`lk-gate`・`lk-scheduler`・`lk-live` を `/controller/...` や単一の包括制御面主体型へ押し込む**
   - **却下理由**：`lk-gate`・`lk-reconciler`・`lk-scheduler`・`lk-live` は権限・リーダロール・通信方向がすべて異なる（[[0109]]・[[0110]]・[[0112]]）。1 つの名前空間や主体型へ混在させると、Cedar ポリシー上で主体クラスごとの最小権限（例：`lk-node` ログ端点へ接続できるのは `Nayutar::Gate` のみ、`/sys/nodes/{node}/transition` を書けるのは `Nayutar::Live` のみ）を型レベルで表現できなくなる。

## 影響とトレードオフ

- **得るもの**：
  - 外部 PKI 依存ゼロで、クラスタ初期化の瞬間から全 7 主体クラスが SPIFFE 準拠の短命 X.509-SVID による TLS 1.3 mTLS で通信でき、SVID →（`ActorID`, リーダロール）の単一真実源が定まる。
  - 中間 CA の 90 日自動更新と重複バンドル 4 フェーズ Root ローテーションにより、クラスタ無停止で鍵更新・緊急失効を行える。
  - 単一使用・ハッシュ保存・必須 `boundNode`（63B 上限）拘束の Join Token と専用 `bootstrapListen`＋Root ピン検証により、ベアメタル／VM 環境でも TOFU やトークンリプレイなしにノード参加できる。
- **引き受けるコスト・リスク**：
  - 制御面およびノードで時刻同期（NTP/chrony 等、±30 秒以内）が必要になる。大幅な時計ずれは `NotBefore`/`NotAfter` 検証失敗を招くため、監視メトリクスで検知する。
  - 24 時間以上完全に制御面と分断されたノードは SVID が期限切れになり、自動回復できず再参加（新規 Join Token 発行）が必要になる。これは短命証明書の意図的なセキュリティ境界である。
  - `/sys/ca/signers/*` の保存時保護は [[0118]] の `NYTRENC1` `EncryptedStore` と KEK 運用に依存するため、[[0118]] の実装・検証と歩調を合わせて G1 ゲートを通過させる必要がある。
- **未検証・後続に残る範囲**：
  - `Nayutar::Unit` ワークロード SVID を配布する `lk-node` 上の SPIFFE Workload API（後続 ADR）。
  - 複数トラストドメイン間のフェデレーション（G2 以降のフェデレーション ADR）。
  - 外部 HSM / PKCS#11 への CA 秘密鍵オフロード（`rootKeyMode = .offline` と [[0118]] KMS 拡張点で将来接続可能）。

## 関連ADR

- [[0001]]：動かさない前提（LKAL 宣言・YAML 排除・既存標準活用・オラクル先行）
- [[0003]]：Lean 4 実行可能モデル＋DRT による検証方針
- [[0006]]・[[0022]]：テナント最上位キー空間・`/sys/` 名前空間・厳格セグメント文法（`ValidateNode` との層分離）
- [[0008]]・[[0024]]・[[0091]]・[[0092]]：`lk-live` 死活集約器（rendezvous 集合）、`/sys/nodes/<node>`・`/sys/node-health/<node>` の LKAL-JSON スキーマ運用と自己更新時のノード存在確認
- [[0015]]・[[0032]]：`Clock`・`Rand`・`Net` シミュレーション境界（決定論的ローテーション試験の基盤）
- [[0029]]：HTTP/2 LKAL-JSON ワイヤ層・エラー応答スキーマ・NDJSON watch 契約
- [[0042]]：`Statements/` 推移的 import 閉包（`Keyspace.lean`）の保護規則
- [[0080]]：G2 データプレーンにおける SPIFFE 主体統合方針（`proposed`）
- [[0093]]：ワークロード SPIFFE ID 文法・`core/identity`・`Identity.lean`（本 ADR 決定 1 で決定 3・5・6 を非 `unit` 6 種別へ拡張しつつ、`unit` 専用 `spiffe://` `ActorID` 規則を堅持）
- [[0104]]：`lk-scheduler` の単一 `ActorID`（`controller:unit-placement`）契約
- [[0109]]：制御面プロセス分離（`lk-gate`・`lk-reconciler`・`lk-scheduler`・`lk-live`）・`/sys/` キーファミリー一覧および保護 `Keyspace.lean` 改訂の所有者
- [[0110]]：リーダ選出ロール（`compactor`・`reconciler`・`scheduler`）と term フェンス書き込み
- [[0112]]：本 ADR が発行する X.509-SVID・トラストバンドル・7 主体クラスを用いる TLS 1.3 mTLS 認証、サーバ側 Cedar 認可、`/sys/` ルート／書き手表、およびノード制限
- [[0113]]・[[0114]]・[[0115]]・[[0117]]・[[0119]]・[[0121]]・[[0124]]：`lk` CLI、`lk-node` デーモン、各ホスト対象コントローラ、および `lk-scheduler` における SVID・自動ローテーション・Join Token の消費者
- [[0118]]：保存時エンベロープ暗号化（本 ADR の `/sys/ca/signers/*` 値全体を保護する単一 `NYTRENC1` `EncryptedStore`）
