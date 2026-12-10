---
title: 全 API 呼び出しに SPIFFE mTLS 認証とサーバ側 Cedar 認可およびノード制限を強制する
status: proposed
date: 2026-12-08
depends-on: ["0001", "0003", "0006", "0008", "0010", "0013", "0015", "0022", "0024", "0026", "0029", "0030", "0032", "0042", "0051", "0052", "0069", "0091", "0092", "0093", "0094", "0098", "0104", "0109", "0110", "0111", "0123"]
---

# 0112: 全 API 呼び出しに SPIFFE mTLS 認証とサーバ側 Cedar 認可およびノード制限を強制する

## コンテキスト

現行の HTTP/2 ワイヤ層（`core/wire/handler.go`）とオブジェクトストア層（`core/resource`）には、G0 段階の暫定状態として次の重大な未完成点が残っている。

1. **認証未接続と無認証フォールバック**：`wire.Config.Authenticate` が `nil` の場合に `DefaultPrincipal`（および `system:anonymous`）へフォールバックし、本番の TLS 1.3 mTLS クライアント認証とピア証明書からの主体抽出が存在しない（`core/wire/handler.go:45-46, 339-353`）。
2. **全ルート認可の不在**：現行の Cedar 認可（`core/resource/refcedar`、[[0026]]）は `spec` 書き込み時の `Ref` 追加に対する `Reference` アクションのみを評価する。`Get`・`List`・`Watch`・`Explain`・`GetLogs`・`Create`・`Update`・`Patch`・`Apply`・`ApplyExact`・`Prune`・`Delete`・`UpdateStatus`・`PatchStatus`・`Adopt`・`Release`、および `/sys/` ルート全体を守るサーバ側認可器がまだ存在しない。また [[0026]] 決定 9 により `UpdateStatus` と `Delete` は主体を受け取らない設計のままになっている。
3. **コントローラ `InScope` のクライアント境界限定**：[[0051]] 決定 2 が定める `ControllerScope`（テナント境界・書き込み許可表・葉パス所有権・status 接頭辞・`/sys/` 読取専用制限・参照先読取境界）は `ScopedClient` の協調的クライアント検査に留まり、[[0051]] 決定 2(a)〜(d) が要求するサーバ側強制が未完である。
4. **ノード制限と死活遷移境界の不在**：`lk-node` が自ノード配置 `unit` の実行状態書き込み（[[0098]]）や参照 `secret` / `configmap` / `volume`・テナント網情報読み取り、初回登録、`/sys/node-health/<node>`・`/sys/node-inventory/<node>` 更新を行う際、侵害された 1 台のノードが他ノードの `secret` を窃取したり、管理者が設定した `cordon`（[[0092]]）を自力で解除したり、`/sys/nodes/<node>` の死活状態や他ノードの `unit` 状態を改ざんしたりする経路をサーバ側で構造的に遮断しなければならない。同時に、死活集約器 `lk-live`（[[0008]]・[[0024]]）は確定した状態遷移のみを書き込める最小権限へ閉じ込める必要がある。

本 ADR は、[[0111]] が発行する SPIFFE X.509-SVID と 7 主体クラスを前提に、`lk-gate`・`lk-live`・`lk-node` の全 API 呼び出しへ TLS 1.3 mTLS 認証・Cedar 既定拒否認可・`ScopeResolver` による `ActorID` 解決・サーバ側 `ControllerScope` 強制・`/sys/` ファミリー別ルート／書き手／Cedar アクション表・ノード制限・`lk-live` 遷移専用規則・監査ログ・ワイヤエラー契約を一貫して定める。

## 決定

> 本決定は設計（`proposed`）であり、以下に示す `core/authz`・`lk-gate` 認可層・`ScopeRegistry`・`Authz.lean`・試験は未実装である。

### 1. Cedar エンティティモデル・アクション語彙・ポリシー保管のデータ形状

[[0026]]・[[0093]]・[[0111]] の `Nayutar::` 名前空間を拡張し、全 API 認可で共有する Cedar スキーマとストアキーを次のとおり固定する。

1. **Principal エンティティ型（7 種＋グループ親、制御面一括の包括主体型は設けない）**：
   - `Nayutar::Gate::"<spiffe-uri>"`（`/gate/<instance>`）：親は静的 `Nayutar::Group` のみ；予約属性 `trustDomain`, `instance`, `spiffeID`。
   - `Nayutar::Controller::"<spiffe-uri>"`（`/controller/<name>`）：親は静的 `Nayutar::Group` のみ；予約属性 `trustDomain`, `controller`, `spiffeID`。
   - `Nayutar::Scheduler::"<spiffe-uri>"`（`/scheduler/<name>`）：親は静的 `Nayutar::Group` のみ；予約属性 `trustDomain`, `scheduler`, `spiffeID`。
   - `Nayutar::Live::"<spiffe-uri>"`（`/live/<instance>`）：親は静的 `Nayutar::Group` のみ；予約属性 `trustDomain`, `instance`, `spiffeID`。
   - `Nayutar::Node::"<spiffe-uri>"`（`/node/<node>`）：親は静的 `Nayutar::Group` のみ；予約属性 `trustDomain`, `node`, `spiffeID`。
   - `Nayutar::User::"<spiffe-uri>"`（`/user/<user>`）：親は静的 `Nayutar::Group`（例：`Nayutar::Group::"cluster-admin"`、`Nayutar::Group::"tenant-admin:<tenant>"`）；予約属性 `trustDomain`, `user`, `spiffeID`。
   - `Nayutar::Unit::"<spiffe-uri>"`（`/tenant/<tenant>/unit/<unit>`）：親 `Nayutar::Tenant::"<tenant>"`（必須）＋静的 `Nayutar::Group`（任意）；予約属性 `trustDomain`, `tenant`, `unit`, `spiffeID`（[[0093]] 決定 5 と同一）。
   - **静的エンティティ不変条件**：[[0093]] 決定 5.5 を全 7 主体型へ拡張し、静的エンティティ定義に `Nayutar::Object`・`Nayutar::Collection`・`Nayutar::System` を含めること、予約主体型を他エンティティの親にすること、予約属性を上書きすること、および `Nayutar::Unit` に異テナントの `Nayutar::Tenant` 祖先を直接・推移的に持たせることをロード時にすべて拒否する。
2. **Action エンティティ（`Nayutar::Action`、全 32 種）**：
   - **テナントオブジェクト操作（20 種）**：
     - 読み取り・監視・ログ：`Get`, `List`, `Watch`, `Explain`, **`GetLogs`**（コンテナログ取得サブリソース [[0113]]・[[0114]]；新サブリソースは明示アクション追加まで既定拒否）
     - `spec` 書き込み：`Create`, `Update`, `Patch`, `Apply`, `ApplyExact`, `Prune`, `Delete`
     - `status` 書き込み：`UpdateStatus`, `PatchStatus`
     - 所有権解決：`Adopt`, `Release`
     - 参照書き込み（[[0026]] 統合）：`Reference`
     - ホストポート・緊急回復・ブレイクグラス：**`BindHostPort`**（`unit`/`workload`/`job` の `hostPort` 宣言・変更時の必須アドミッション認可、[[0116]]）、**`ForceReleaseVolume`**（バインド先ノード恒久喪失時の `storage.nayutar/volume` 管理者強制解放、[[0117]]）、**`BreakGlassWrite`**（コントローラ所有 kind 上のコントローラ所有スコープ内への非コントローラ主体による記録付き管理者ブレイクグラス書込、[[0051]] 決定 6・[[0107]]）
   - **`/sys/` クラスタ資源操作（12 種）**：`SysGet`, `SysList`, `SysWatch`, `SysPut`, `SysPatch`, `SysDelete`, `SysApprove`, `SysDeny`, `SysCreateToken`, `SysLeader`, `SysTransition`, **`RevokeNode`**（`POST /sys/node-identities/{node}/revoke` によるノードアイデンティティ失効、[[0111]]）。
3. **Resource エンティティ型（3 種）**：
   - **テナント単一オブジェクト**：`Nayutar::Object::"<tenant>/<qualified-kind>/<name>"`（[[0026]] 決定 5 と同一 UID 形式）。親は `Nayutar::Tenant::"<tenant>"`。属性は `tenant`, `group`, `kind`, `qualifiedKind`, `name`（常時設定）、`labels`（既存オブジェクトまたは `Create` 候補のラベル集合）、および `work.nayutar/unit` で配置済みの場合のみ `assignedNode`（`spec/placement/node` の文字列値）。
   - **テナント種別コレクション（`List` / `Watch` 対象）**：`Nayutar::Collection::"<tenant>/<qualified-kind>"`。親は `Nayutar::Tenant::"<tenant>"`。属性は `tenant`, `group`, `kind`, `qualifiedKind`。
   - **クラスタ `/sys/` 資源**：`Nayutar::System::"<canonical-sys-key>"`（コレクション一覧／監視時は `"/sys/nodes/"` 等の正規接頭辞）。属性は `family`（`"tenants"`・`"nodes"`・`"node-identities"`・`"liveness-evictions"`・`"node-health"`・`"node-inventory"`・`"leaders"`・`"gate-replicas"`・`"ca-bundle"`・`"csr"`・`"join-tokens"`・`"policies"`・`"policy-entities"`・`"tenant-networks"`・`"subnet-leases"`・`"cidr-quarantine"`・`"host-ports"`・`"schemas"`）、`key`、および該当時のみ `node`・`tenant`・`role`・`instance`。
4. **Context 属性**：
   - 共通：`entrance`（`"none"` | `"spec"` | `"status"`）、`subresource`（`""` | `"status"` | `"apply"` | `"apply-exact"` | `"prune"` | `"explain"` | `"adopt"` | `"release"` | `"logs"` | `"force-release"` | `"revoke"` | `"ref"`）。
   - テナントルート：`tenant`、`qualifiedKind`。
   - `Reference` 時：`sourceKind`, `sourceName`, `sourcePath`（[[0026]] 決定 5 完全互換）。
   - `BindHostPort` 時：`hostIP`（実効正準 IP、既定 `"127.0.0.1"` 含む）、`hostPort`（`Long`、`1..65535`）、`protocol`（`"tcp"` | `"udp"`）、`isLoopback`（`bool`）、`isWildcard`（`bool`）、`isPrivileged`（`bool`、`hostPort < 1024`）。
   - `BreakGlassWrite` / `ForceReleaseVolume` 時：`controllerOwner`（対象コントローラ所有スコープ名、`BreakGlassWrite` 時）、`breakGlassReason`（必須運用理由文字列）。
   - 細粒度書き込み時：`leafPaths`（`Set<String>`）、`statusPaths`（`Set<String>`）、`testPaths`（`Set<String>`）、`healthSections`（`/sys/node-health/` 更新時：`Set<String>`、要素は `"cordon"` | `"devices"` | `"links"` | `"network"`）。
   - ノード制限評価時：`nodeAssignedMatch`（`bool`；`unit` の `spec/placement/node == N` または `volume` の `spec/binding/node == N`）・`nodeRefProofValid`（`bool`）・`nodeHasTenantUnit`（`bool`）（すべて `lk-gate` がストア状態から計算して注入する読み取り専用真偽値。クライアント申告は一切使わない）。
5. **ポリシー・静的エンティティのストアキーと変更権限（テナント委任ポリシーは対象外）**：
   - `/sys/policies/<name>`（`<name>` は RFC 1123 ラベル、スキーマ `nayutar:sys/policy/0.1`）：クラスタ Cedar ポリシー文書（`cedar` テキスト文字列、`description`）を保持する。書き込み・削除は **`Nayutar::Group::"cluster-admin"` のみ**許可する。
   - `/sys/policy-entities/<name>`（スキーマ `nayutar:sys/policy-entity/0.1`）：`Nayutar::Group` 所属などの静的エンティティを保持する。書き込み・削除は **`Nayutar::Group::"cluster-admin"` のみ**許可する。
   - **テナント委任ポリシー（`auth.nayutar/policy`）は本 ADR の対象外（deferred）**とする。G1 ではクラスタ管理者が `/sys/policies/` と `/sys/policy-entities/` でポリシーを一元管理し、テナント内オブジェクトとしてのポリシー委任は設けない。
   - すべてのポリシー・エンティティ書き込みは、保存前の単一検証段で `cedar-go` 構文解析・Cedar スキーマ検証・静的エンティティ不変条件検査を通し、不正なら **`422 Unprocessable Entity`** で拒否して保存しない。`lk-gate` は etcd watch で検証済みスナップショットを `atomic.Pointer` へ無停止反映する（起動時に破損・読取不能なら fail-closed で起動を中止する）。

### 2. 全リスナーの TLS 1.3 mTLS 必須化・ピア SVID →（主体, `ActorID`）解決・ログ中継境界

1. **プロダクト全体で `h2c` 禁止・常時 TLS 1.3 mTLS**：
   - **`lk-gate` 通常 API リスナー**：**TLS 1.3＋HTTP/2＋クライアント証明書必須**を強制する（`MinVersion: tls.VersionTLS13`, `NextProtos: []string{"h2"}`, `ClientAuth: tls.RequireAndVerifyClientCert`）。
   - `wire.ConfigureServer`（`core/wire/http2.go:18`）の `allowH2C = true` は本番バイナリ（`lk-gate`・`lk-reconciler`・`lk-scheduler`・`lk-live`・`lk-node`・`lk`）から完全に禁止し、`core/wire` 内部テスト専用ヘルパに封じ込める。
   - `tls.Config.GetConfigForClient` は [[0111]] の最新トラストバンドルから構築した `ClientCAs` を返す。
   - **`tls.Config.VerifyConnection`**（セッション再開を含む全接続で必ず実行される；全 mTLS リスナーおよびクライアント共通）で、(i) `cs.Version == tls.VersionTLS13`、(ii) `len(cs.VerifiedChains) > 0`、(iii) リーフ証明書 `cs.VerifiedChains[0][0]` が [[0111]] の X.509-SVID 検証（`IsCA == false`, `KeyUsageDigitalSignature`, `ExtKeyUsageClientAuth`［クライアント側は `ExtKeyUsageServerAuth`］, 厳密 1 件の URI SAN）に合格、(iv) `identity.Parse(uri, trustDomain)` に合格（予約コントローラ名 `unit-placement`・`live` は拒否）、**(v) 検証済み鎖 `cs.VerifiedChains[0]` に中間発行 CA 証明書（`len(chain) >= 2` の `chain[1]`）が存在し、その SPKI SHA-256 が現在メモリに反映されている `/sys/ca/bundle` の `activeIntermediates` 許可リストに含まれること**、を検証し、1 つでも失敗すればハンドシェイク段階で切断する（`activeIntermediates` 検査により、中間 CA 侵害時は Root ローテーションなしで即時失効できる、[[0111]]）。
   - 未参加ノード向けの `POST /sys/bootstrap/node`（および未参加時の `GET /sys/ca/bundle`）は `gate.lkal` の専用 **`bootstrapListen`** リスナーに分離し、通常 API リスナーの `RequireAndVerifyClientCert` 不変条件を一切緩めない（[[0111]]）。
2. **`lk-live` 心拍リスナー・`lk-node` 死活リスナー・`lk-node` ログ取得リスナーの TLS 1.3 mTLS とノードシリアル検査**：
   - **`lk-live` 心拍 HTTP/2 リスナー（[[0008]]・[[0024]]・[[0109]]）**：TLS 1.3 + HTTP/2 mTLS（`RequireAndVerifyClientCert`＋`VerifyConnection`、h2c 禁止）を強制し、心拍送信元として **`Nayutar::Node`**（ピア SVID の `<node>` と心拍メッセージのノード名が完全一致）および間接確認のピア `Nayutar::Live` のみを受理する。さらに `lk-live` は `lk-gate` の watch cache 経由で `/sys/node-identities` を読取・監視し（決定 5・決定 7）、**自身の `/sys/node-identities` watch cache の初期同期が完了するまではすべての `Nayutar::Node` トラフィックを fail-closed で拒否**し、同期完了後も **`Nayutar::Node` からのすべての心拍リクエストについて、`/sys/node-identities/<node>` が存在し `revoked == false` かつピア証明書シリアルが `{activeSerialHex, previousSerialHex}`（非空の `previousSerialHex` のみ有効）に含まれる場合に限って受理する**（失効済みまたは旧世代シリアルの心拍は拒否する、[[0111]]）。
   - **`lk-node` 死活監視（SWIM 間接確認）HTTP/2 リスナー（`node.lkal` の `liveness.listenAddr`、[[0024]] 決定 4・[[0114]]）**：ログ取得リスナーとは別の専用リスナーとして TLS 1.3 + HTTP/2 mTLS（`RequireAndVerifyClientCert`＋`VerifyConnection`、h2c 禁止）を強制し、受理するピア主体を **`Nayutar::Live`**（直接 `ping`・間接確認依頼 `ping-req`）および **`Nayutar::Node`**（ノード間の中継 `ping`・`ack`）の 2 種別のみに限定する（利用者・コントローラ・スケジューラ・`Nayutar::Gate`・`Nayutar::Unit` はすべて拒否）。さらに `lk-node` は `lk-gate` の watch cache 経由で `/sys/node-identities` を読取専用で監視し（公開シリアル／世代メタデータのみ、秘密を含まない）、**自身の `/sys/node-identities` watch cache の初期同期が完了するまではすべての `Nayutar::Node` トラフィックを fail-closed で拒否**し、同期完了後も **ピア `Nayutar::Node` からのすべての中継 `ping`・`ack` について、`/sys/node-identities/<peerNode>` が存在し `revoked == false` かつピア証明書シリアルが `{activeSerialHex, previousSerialHex}` に含まれる場合に限って受理する**（失効済み・旧世代ノードの中継 `ping` を拒否する、[[0111]]）。ワイヤ上のメッセージ集合は HTTP/2 mTLS 上の **`ping`・`ping-req`・`ack`** の 3 種のみとし、他の操作を一切公開しない。
   - **`lk-node` ログ取得 HTTP/2 リスナー（`node.lkal` の `logs.listenAddr`、[[0113]]・[[0114]]）**：死活リスナーとは分離された TLS 1.3 + HTTP/2 mTLS（`RequireAndVerifyClientCert`＋`VerifyConnection`、h2c 禁止）を強制し、呼び出し元として **`Nayutar::Gate`（`spiffe://<td >/gate/<instance>`）の SVID のみ**を受理する。利用者・コントローラ・スケジューラ・`Nayutar::Live`・他ノード・`unit` からの直接接続はすべて拒否する。
   - **コンテナログ中継（`GetLogs`）**：利用者は常に `lk-gate` の `GET /t/{tenant}/o/work.nayutar/unit/{name}/logs` のみを呼ぶ（`core/wire/handler.go:263,288` の `application/vnd.nayutar.lkal+json` `Accept` 検査と既定クエリ検査を明示バイパスし、ホワイトリストの `container`［省略時 `spec/containers` が 1 件なら自動選択、2 件以上は `400`、`spec/initContainers` 名は明示指定で受理］・`follow`・`tailLines`・`sinceTime`・`previous`・`limitBytes` のみ許可）。`lk-gate` は認証後に Cedar アクション **`GetLogs`** を評価し、許可された場合にのみ `unit` の `spec/placement/node` から配置先ノードを確定し、`/sys/node-inventory/<node>` の `address`（非ワイルドカード `host:port` のログエンドポイント；ルーティング用アンダーレイ情報とは分離、[[0114]]・[[0124]]）の `GET /v1/t/{tenant}/units/{unit}/containers/{container}/logs` へ自らの `/gate/<instance>` SVID を提示して **`application/x-ndjson`**（`{timestamp, stream, partialFlag, message}`）を透過プロキシする（[[0109]]・[[0113]]）。
3. **ピア証明書 → `identity.Principal` および `ScopeResolver` による `ActorID` 写像**：
   - `wire.Config.DefaultPrincipal` 欄、`authenticate == nil` 時の無認証フォールバック（`core/wire/handler.go:45-46, 339-353`）、および `system:anonymous` を**完全削除**する。`wire.New` は `Authenticate == nil`・`TrustDomain.IsZero()`・`Authorizer == nil` のいずれでも起動時エラーを返す（fail-closed）。
   - 本番の `Authenticate(*http.Request)` は `r.TLS.VerifiedChains[0][0]` の単一 URI SAN から `identity.Parse(uri, trustDomain)` → `id.Principal()` のみを行い、HTTP ヘッダやクエリ文字列から認証主体やグループを読み取ることを厳禁とする（[[0051]] 決定 2(a) の充足）。
   - **`ScopeResolver`（`core/resource/objects.go:46`）による SVID → `(ActorID, Scope)` 写像**：認証主体（SVID）と葉パス所有権 `ActorID` を分離し、[[0111]] の対応表どおり次を解決する（`core/resource/objects.go:41, 163, 183` が強制する「`spiffe://` `ActorID` は検証済み `Nayutar::Unit` 専用」を堅持し、URI フラグメント `#` は一切使用しない）：
     - `Nayutar::Controller`（`/controller/<name>`；予約名 `unit-placement`・`live` は [[0111]] で禁止）→ `controller:<name>` と `ScopeRegistry` の `ownership.Scope`
     - `Nayutar::Scheduler`（`/scheduler/default`）→ `controller:unit-placement`（[[0104]]）と `work.PlacementUnitScope()`
     - `Nayutar::Node`（`/node/<node>`）→ `node:<node>`（`EntranceSpec` 書き込み不可、`EntranceStatus` のみ）
     - `Nayutar::User`（`/user/<user>`）→ 既定は **`user:<user>`**；HTTP ヘッダ `Nayutar-Field-Manager` に有効な RFC 1123 ラベル（1〜63 バイト）が指定された場合は **`user:<user>/<fieldManager>`**（不正な文字・長さは `400 Bad Request` で拒否）
     - `Nayutar::Unit`（`/tenant/<tenant>/unit/<unit>`）→ 正準 SPIFFE URI そのもの（[[0093]] 不変）
     - `Nayutar::Gate`・`Nayutar::Live` → **`ActorID` を持たず（`""`）**、テナントオブジェクトの所有権アクタにはならない（`EntranceSpec` 書込は常に `403`）

### 3. 全動詞のサーバ側 Cedar 認可と [[0026]] 決定 9 の部分改訂

1. **既定拒否・明示拒否優先・エラー時 fail-closed**：
   - 全ルート・全 32 アクションに対し `cedar-go` v1.9.3（`go.mod:8`）の `cedar.Authorize` を評価する。
   - **`decision == cedar.Allow && len(diag.Errors) == 0`** のときだけ許可する（[[0026]] 決定 5・`core/resource/refcedar/refcedar.go:312-314` の不変条件を全 API へ拡張）。評価エラーが 1 件でもあれば `Allow` であっても拒否する。
2. **[[0026]] 決定 9 および [[0093]] 決定 5.3 の条項レベル改訂（[[0051]] 決定 2(c) の充足）**：
   - [[0026]] 決定 9 の「`UpdateStatus` と `Delete` は principal を引数に取らない」を廃止し、`core/resource.Objects` の **`UpdateStatus`・`PatchStatus`・`Delete` もすべて `identity.Principal` を必須引数に取る**ように改める。
   - `core/resource/refcedar` の参照認可（`Action::"Reference"`）は本 ADR の統合認可エンジン（`core/authz`）と同じポリシー集合・エンティティ・トラストドメイン・7 主体モデルを共有する。
3. **組み込み不変ガードと Cedar 評価の直列合成（AND 条件）**：
   - ポリシー誤設定（例：広範な `permit(principal, action, resource);`）でシステム隔離が崩れないよう、最終認可決定は常に次の **AND 条件**とする：
     - (A) **主体種別ごとの組み込み不変ガード**：
       - `Nayutar::Unit`：`id.CheckTenant(route.tenant) == nil`（[[0093]] 多層強制）および `/sys/` 全拒否（`/sys/ca/bundle` と自己更新 `POST /sys/csr` を除く）。
       - `Nayutar::Controller` / `Nayutar::Scheduler`：決定 4 のサーバ側 `ControllerScope` 強制およびリーダロール束縛（[[0110]]）に合格すること。
       - `Nayutar::Live`：決定 7 の `lk-live` 遷移専用規則に合格すること。
       - `Nayutar::Node`：**(i) 初期同期前 fail-closed 拒否**（`lk-gate` は自身の `/sys/node-identities` watch cache が etcd から初期同期を完了するまで全 `Nayutar::Node` リクエストを `503 Service Unavailable` で拒否し、`lk-live` および `lk-node` 死活リスナーも自プロセスの `/sys/node-identities` watch 初期同期完了まで全 `Nayutar::Node` トラフィックを fail-closed で拒否する；`lk-gate` は etcd から直接初期同期するため起動循環は生じない）、**(ii) 全ルート共通の証明書シリアル・未失効検査と全ノード書込 `Txn` の `ModRev` 比較**（`lk-gate` の `/sys/node-identities` watch cache を参照し、`/sys/node-identities/<N>` が存在し `revoked == false` かつピア証明書シリアルが `{activeSerialHex, previousSerialHex}` に含まれることを検証する；同一ノード名の世代 $g$ と再参加後の世代 $g+1$ は同一 SPIFFE ID を共有するため、**Cedar `forbid` 単体では世代を区別できず、本シリアル検査こそが世代を区別する fail-closed 失効境界である**、[[0111]]。さらに失効 TOCTOU を遮断するため、**`Nayutar::Node` 主体のすべての書き込み `Txn`**——`PUT /sys/nodes/{node}`・自己更新 `POST /sys/csr` に加え、`PUT /sys/node-inventory/{node}`・`PATCH /sys/node-health/{node}`・`work.nayutar/unit` および `storage.nayutar/volume` の `PatchStatus` をすべて含む——に、シリアル検査で参照したリビジョンと一致する **`ModRev(/sys/node-identities/<N>)` CAS 比較条件**を含める；不一致時は `/sys/node-identities/<N>` を再確認し、失効またはシリアル外なら `403` `nodeIdentityRevoked`、並行自己更新等で有効なら `409` `casConflict` を返す）、**(iii) オープン watch／ストリームの即時切断**（`lk-gate` は開いているすべての `Nayutar::Node` watch／ストリームを `(node, certSerial)` で追跡し、`/sys/node-identities/<N>` が `revoked == true` へ遷移したか当該ストリームのシリアルが `{activeSerialHex, previousSerialHex}` から外れた時点で、`ref/` 消失時 watch 切断と同一機構により即座に切断する）、および **(iv) 決定 6 のノード制限表**のすべてに合格すること。
       - `Nayutar::Gate`：決定 5 の `/sys/` 表に定める内部・`compactor` 役割のみ（`/sys/gate-replicas/<instance>` は外部 HTTP 書込ルートを持たず `lk-gate` 内部ストア経路で管理；テナントオブジェクト直接書込不可）。
       - 非コントローラ主体（`Nayutar::User`・`Nayutar::Unit`・`Nayutar::Node`・`Nayutar::Gate`・`Nayutar::Live`）：決定 4.3 の「コントローラ所有スコープ保護規則」に合格すること（`cluster-admin` による記録付き `BreakGlassWrite` 例外を除く）。
     - (B) **Cedar ポリシー評価**：`decision == cedar.Allow && len(diag.Errors) == 0`（および該当時の追加アドミッションアクション `BindHostPort`・`ForceReleaseVolume`・`BreakGlassWrite`）。
     - (C) **書き込み時オブジェクト層強制**：葉パス所有権（[[0030]]、`K401`）・追加 `Ref` 認可（[[0026]]）・リーダ term フェンス（[[0110]]）。
4. **必須アドミッションおよび管理者緊急救済アクション（`BindHostPort`・`ForceReleaseVolume`）**：
   - **`BindHostPort`（[[0116]] ホストポート宣言の必須アドミッション認可）**：
     - `work.nayutar/unit`・`work.nayutar/workload`・`work.nayutar/job` の `EntranceSpec` 書き込み（`Create`・`Update`・`Patch`・`Apply`・`ApplyExact`）で、候補文書が `hostPort` を新規宣言または変更（`Create` 時は全宣言エントリ）している場合、`lk-gate` は通常の書き込みアクションに加えて、**各 `(hostIP, hostPort, protocol)` エントリごとに `Nayutar::Action::"BindHostPort"` を必須評価する**（`hostIP` 省略時の実効既定 `"127.0.0.1"` を含め、`Context` に `hostIP`・`hostPort`・`protocol`・`isLoopback`・`isWildcard`・`isPrivileged` を注入）。
     - 1 件でも `decision == cedar.Allow && len(diag.Errors) == 0` を満たさないエントリがあれば書き込み全体を **`403 Forbidden`** で拒否する。なお **`lk-gate` は `unit`/`workload`/`job` アドミッション時にテナント層の Cedar `BindHostPort` のみを検査し、ノードごとの `hostPorts.allowedRanges` は検査しない**（配置先ノードはアドミッション時点で未確定であるため、ノード範囲フィルタは `lk-scheduler` の `F-hostPort` フィルタが `/sys/node-inventory/<N>` の `hostPorts.allowedRanges` を参照して `HostPortNotAllowed` で弾き［[[0121]]］、`lk-node` も多層防御として自ノード設定範囲外の `unit` をステータス理由付きで拒否する［[[0114]]・[[0116]]］）。`nat_output` DNAT によるホストローカルサービス（`127.0.0.1`）乗っ取りは予約ポート拒否リストのみでは防げないため、本 `BindHostPort` 必須認可・スケジューラ `F-hostPort`・`lk-node` 多層防御の三層で防御する。親オブジェクト（`workload`・`job`）から子 `unit` を生成する `controller:workload`・`controller:job` には既定ポリシーで `BindHostPort` を許可しつつ、親宣言時に利用者へ `BindHostPort` を必ず課す。
   - **`ForceReleaseVolume`（[[0117]] バインド先ノード恒久喪失時の管理者強制解放）**：
     - バインド先ノードが恒久故障して `.unstaged`/`.deleted` を報告できない `storage.nayutar/volume` を救済するため、管理者専用ルート **`POST /t/{tenant}/o/storage.nayutar/volume/{name}/force-release`**（Cedar アクション **`Nayutar::Action::"ForceReleaseVolume"`**、`Nayutar::Group::"cluster-admin"` のみ許可、他主体および `Nayutar::Node` は常に `403`）を定める。
     - 前提条件として `spec/releaseRequested == true`、受信 `ref/` 空（使用中 `unit` 0 件）、`meta/revision` CAS 一致、および非空の運用理由 `reason` を要求し、`status/node` を解放済みへ遷移させると同時に決定 8 の監査ログへ強制記録する（監査書込失敗時は fail-closed `503`）。
5. **テナント配下の特殊ルート（`?dryRun=true` および `GET /t/{tenant}/ref/...`）のアクション写像**：
   - **`PUT /t/{tenant}/o/{group}/{kind}/{name}/apply?dryRun=true` および `.../apply-exact?dryRun=true`（[[0109]]・[[0113]]）**：
     - ドライラン応答（予定結果文書・変更葉・所有権診断）が実際の書き込みで拒否される情報を一切漏洩させないよう、`?dryRun=true` は新規アクションを増やさず**実書き込みと同一の認可集合**を要求する：既存オブジェクト参照の **`Get`** ＋該当書込アクション（`apply?dryRun=true` は **`Apply`**、`apply-exact?dryRun=true` は **`ApplyExact`**）＋該当時の追加アクションすべて（`Ref` 追加時の **`Reference`**、`unit`/`workload`/`job` の `hostPort` 新規宣言・変更時の **`BindHostPort`**、コントローラ所有スコープ交差時に `cluster-admin` が `Nayutar-Break-Glass-Reason` ヘッダを付した場合の **`BreakGlassWrite`**）。
     - 決定 3.3(A) の組み込み不変ガード（テナント境界・`ControllerScope`・コントローラ所有スコープ保護・ノード制限）も実書き込みと同一に評価し、`Store.Txn` を発行せず結果を返す（`BreakGlassWrite` 該当時は監査ログへ `dryRun = true` を付して強制記録する）。このうち `apply-exact?dryRun=true` は、現行状態に対して CAS 前提条件（`expect`・`ownerRev`）を実書き込みと同一に事前検査したうえで、[[0107]] が定めるストア非依存の純粋計画関数 `core/resource.PlanApplyExactDocument`（`lk-gate` の実 `ApplyExact` と同一の関数であり、[[0123]] の非活性未所有空レコード除去・スキーマ補完・スキーマおよびセマンティック検証を含む）を呼び出して結果を計算し、`Store.Txn` は実行しない。
   - **`GET /t/{tenant}/ref/{targetQKind}/{targetName}/{sourceQKind}/{sourceName}`（`WireBackend.HasBackRef`、[[0109]] §5.4・`core/controller/roc.go:730`）**：
     - Cedar アクション **`Nayutar::Action::"Get"`** を参照元オブジェクト **`Nayutar::Object::"<tenant>/<sourceQKind>/<sourceName>"`**（`Context` に `subresource = "ref"`, `tenant`, `qualifiedKind = sourceQKind`）に対して評価する。`source` の `spec` を読める主体のみが `source → target` 逆参照の有無を照会でき、未認可主体への存在オラクルを遮断する。
     - 組み込み不変ガードとして、`Nayutar::Controller`・`Nayutar::Scheduler` は `tenant ∈ scope.Tenants` かつ `sourceQKind ∈ scope.RefSourceKinds` を必須とし、`Nayutar::Unit` は `CheckTenant(tenant) == nil` を必須とし、**`Nayutar::Node` および `Nayutar::Live` は常に `403 Forbidden`** とする（`lk-gate` はノード制限の `ref/` 検証をサーバ内部で行う）。決定 8.2 の順序に従い、認可を存在判定（`200 OK` / `404 Not Found`）より必ず先に評価する。

### 4. コントローラ・スケジューラ `InScope` のサーバ側強制（[[0051]] 決定 2(a)〜(d) 完結）

1. **単一ソースからのスコープ導出（[[0051]] 決定 2(b)）**：
   - `lk-gate` は、`core/controller` が定義する正準スコープ関数から **`ScopeRegistry`** を構築し、サーバ側 `InScope` 検査と `resource.Config.ScopeResolver` の双方をこの単一宣言から導出する。`ControllerScope.Tenants`（`core/controller/scope.go:610,635`）自体は静的スライスであるため、`ScopeRegistry` は `tenant.Registry`（`/sys/tenants` の watch）から得た**現行 `.active` テナント集合を動的に束縛**して評価する。
     - `Nayutar::Controller`（`lk-reconciler` ホスト対象；予約名 `unit-placement`・`live` は [[0111]] で禁止され登録不可）：`WorkloadControllerScope`（`core/controller/scope.go:605`）および実装時に追加する `job`（[[0119]]）・`endpoints`（[[0115]]）・`volume`（[[0117]]）・`subnet-ipam`（[[0124]]；`ReadOnlySys` に `/sys/tenants/`・`/sys/nodes/`・`/sys/node-health/`［`SysNodeHealth`、`network.appliedRev` フェンス確認用］・`/sys/node-inventory/`・`/sys/node-identities/`・`/sys/tenant-networks/` およびノード別配置 `unit` 投影ルート `GET /sys/nodes/{node}/units?watch=true` を含み、`/sys/subnet-leases/`・`/sys/cidr-quarantine/` を読み書きする）の各正準スコープ関数（動的テナント監視のため **`SysTenants`**［`/sys/tenants` の `Get`/`List`/`Watch`］を全ホスト対象コントローラの `ReadOnlySys` に含む）。
     - `Nayutar::Scheduler`（`/scheduler/default`）：既存の **`UnitPlacementControllerScope`**（`core/controller/scope.go:631`、`ActorID = controller:unit-placement`、[[0104]]・[[0121]]；`/sys/nodes/`・`/sys/node-health/` に加え **`SysTenants`**［`/sys/tenants`、[[0109]] §5.3］・`/sys/node-inventory/`・`/sys/host-ports/`・**`SysSubnetLeases`**［`/sys/subnet-leases`、[[0124]]］を読取専用 `ReadOnlySys` に含むよう拡張）。
   - 未知のコントローラ名／スケジューラ名および予約名（`unit-placement`・`live`）の `/controller/<name>` 主体は `ScopeRegistry` 未登録として fail-closed（`403`）で拒否する。
2. **サーバ側リクエスト再構築と強制**：
   - `lk-gate` は認証済み `Nayutar::Controller` / `Nayutar::Scheduler` の各 HTTP リクエストから、クライアント申告に頼らず `controller.Request` を組み立てて `controller.InScope(scope, req)` を評価する。
   - **非主担当 kind の読み取り（`Get`）**：対象が `PrimaryKinds` に含まれない場合、`List`/`Watch` は即 `403` とし、`Get` は**サーバ自身がストアの `/t/<tenant>/ref/<targetQKind>/<targetName>/...` 逆参照索引を走査し、`RefSourceKinds` に属する参照元オブジェクト本体の `spec` に当該 `Ref` が実在することを検証して `RefProof` を組み立てる**（[[0010]] 決定 7・[[0026]] 決定 8・[[0051]] 決定 2.4）。証跡が 1 件も成立しなければ `403` で拒否する。
   - **書き込み（`Apply`・`ApplyExact`・`Prune`・`Delete`・`UpdateStatus`・`PatchStatus`）**：
     - `EntranceSpec` は `InScope` で `(group, kind, entrance, verb)` と葉パス集合を検証し、`ScopeResolver` が返した同一の `ownership.Scope` を `core/resource/ownership` が CAS `Txn` 内で強制する（違反時は `K401` / `403`）。
     - **`WritePerm.OwnerKindFilter` の CAS 束縛検証（[[0119]]）**：`VerbDelete`（`DELETE /t/{tenant}/o/work.nayutar/unit/{name}?rev=<rev>`、`core/wire/client.go:336`、リクエスト本文なし）または既存 `unit` への `Apply` / `ApplyExact` に `OwnerKindFilter` が設定されている場合、`lk-gate` はリクエスト本文だけに頼らず**ストア保存済みの `spec/owner/kind` を読み取り、期待する `meta/revision` の CAS 前提条件／`Store.Txn` に束縛して検証する**（`spec/owner/kind` 不一致または `spec/owner` 欠落は **`403 Forbidden`**、並行更新による版不一致は **`409 Conflict`**［`casConflict`］；新規作成 `Apply`/`ApplyExact` では宣言本文の `spec/owner/kind` を検証して不在 CAS に束縛する）。
     - `EntranceStatus` の `PatchStatus` は復号した `[]patch.Op` から変異パス（`.set`/`.del`）を `StatusPaths`、`.test` パスを `TestPaths` として抽出し、`InScope` で `StatusPrefixes` 違反を `403` 遮断する。
   - **`/sys/` 境界・PKI 例外・リーダ term フェンス**：コントローラ・スケジューラに許される `/sys/` 読み取りは `ReadOnlySys` 宣言（`SysTenants`・`SysNodes`・`SysNodeHealth`・`SysNodeInventory`・`SysNodeIdentities`・`SysSubnetLeases`・`controller:subnet-ipam` の `GET /sys/nodes/{node}/units?watch=true` および `/sys/cidr-quarantine/*` 等）および自担当ロールの `/sys/leaders/<自ロール>`（`SysGet`・`SysWatch`、ウォームスタンバイ監視 [[0110]]）に限定する。ただし**全認証済み常駐主体の SVID 自動更新・信頼バンドル追従（[[0111]]）のため、`/sys/ca/bundle`（`SysGet`・`SysWatch`）および自己更新 `POST /sys/csr`（URI SAN == 呼び出し元 SPIFFE ID、および自身の `GET /sys/csr/{ownId}`）は `ReadOnlySys` 制限の対象外（明示許可）**とする（`Nayutar::Live`・`Nayutar::Node` も同様）。`/sys/` 書き込みは決定 5 の表が明示許可した自担当ファミリー（`reconciler`/`scheduler` の `/sys/leaders/<自ロール>/*`、自己更新 `POST /sys/csr`、および `controller:subnet-ipam` の `/sys/subnet-leases/*`・`/sys/cidr-quarantine/*`）のみとする。選出済み主体のすべての書き込み `Txn`（`/sys/` を含む）に [[0110]] の term フェンスを適用する。
3. **コントローラ所有スコープへの非コントローラ書き込み禁止規則と記録付き管理者ブレイクグラス（[[0051]] 決定 6 進捗仮定の強制）**：
   - **根拠**：`controller.ScopesDisjoint`（`core/controller/scope.go:523-557`）はコントローラ間のスコープ非重複のみを保証する。もし非コントローラ主体（一般利用者や通常権限の管理者）が、コントローラ所有 kind 上のコントローラ所有スコープ内（例：`spec/owner` を持つ `work.nayutar/unit` の `WorkloadUnitScope`、任意の `work.nayutar/unit` の `PlacementUnitScope`［`spec/placement/**`］、`storage.nayutar/volume` の `spec/binding/**`、`net.nayutar/endpoints` の `spec/**`、および各コントローラ所有 `StatusPrefixes`）に葉パスを書き込みまたは `Adopt` して所有権を保持すると、担当コントローラは葉所有権を奪えず再同期ごとに no-op `ApplyExact` を無限反復して進捗性質（$\Diamond \text{matched}$、[[0051]] 決定 6・[[0107]]）が破綻する。
   - **既定禁止規則**：`lk-gate` は、非コントローラ主体（`Nayutar::User`・`Nayutar::Unit`・`Nayutar::Node`・`Nayutar::Gate`・`Nayutar::Live`）の任意の書き込み・所有権獲得要求（`Create`・`Update`・`Patch`・`Apply`・`ApplyExact`・`Prune`・`Adopt`・`UpdateStatus`・`PatchStatus`）が、対象オブジェクトのコントローラ所有 kind における登録済みコントローラ所有スコープ（`ScopeRegistry` から導出）と交差するパス（`leafPaths` / `statusPaths`）を含む場合、通常の書き込みアクションが Cedar で許可されていても**無条件に `403 Forbidden`（監査理由 `controllerScopeProtected`）で拒否する**。なお `spec/owner` を持たない単独 `unit` の `spec/containers/**` 等は親コントローラ所有対象外であるため通常どおり編集できる一方、全 `unit` の `spec/placement/**` と `volume` の `spec/binding/**` は常にコントローラ専有として保護する。
   - **記録付き管理者ブレイクグラス（`BreakGlassWrite`）**：緊急障害復旧で管理者がコントローラ所有スコープ内へ書き込む／所有権介入する必要がある場合のみ、管理者は非空の理由ヘッダ **`Nayutar-Break-Glass-Reason`**（UTF-8 1〜256 バイト）を付与して要求する。`lk-gate` は、(i) 呼び出し元が **`Nayutar::Group::"cluster-admin"`** に属する `Nayutar::User` であること（`Nayutar::Node`・`Nayutar::Unit`・他コントローラは不可）、(ii) 通常アクションに加えて Cedar アクション **`Nayutar::Action::"BreakGlassWrite"`**（`Context` に `controllerOwner`・`leafPaths`・`breakGlassReason` を注入）が `decision == cedar.Allow && len(diag.Errors) == 0` で明示許可されること、(iii) 決定 8 の監査ログへ `breakGlass = true`・`breakGlassReason`・`controllerOwner`・対象パスを**強制記録**すること（監査書込失敗時は `auditFailClosed` 設定に関わらず fail-closed `503` で拒否）、の 3 条件をすべて満たす場合のみ許可する。これにより「静止後に所有コントローラ以外のアクタがコントローラ所有スコープ内の葉を保持しない」という進捗仮定を [[0051]] 決定 6 と並ぶサーバ側強制規則として固定する。

### 5. `/sys/` ファミリー → ルート・書き手主体・Cedar アクション単一対応表

`/sys/` キーファミリーの定義・キー空間文法・保護 `Keyspace.lean` 改訂は [[0109]] が所有し、本 ADR が**全 `/sys/` ファミリーのルート・書き手主体・Cedar アクションの単一真実源表**を所有する。他 ADR は本表を参照し再列挙しない。

| `/sys/` ファミリー（[[0109]]） | HTTP ルート | 書き手主体（制約） | 主な読み手主体（消費者と理由、[[0109]]–[[0124]] 監査済み） | Cedar アクション |
| --- | --- | --- | --- | --- |
| `/sys/tenants/<tenant>` | `GET /sys/tenants` (`?watch=true`), `POST /sys/tenants`, `GET/DELETE /sys/tenants/{tenant}` | `Nayutar::User`（`cluster-admin`） | `cluster-admin`、`Nayutar::Controller`（`lk-reconciler` 全ホストコントローラの動的テナント監視 `SysTenants`、[[0109]] §5.2）、`Nayutar::Scheduler`（`lk-scheduler` の動的テナント監視 `SysTenants`、[[0109]] §5.3・[[0121]]） | `SysGet`, `SysList`, `SysWatch`, `SysPut`, `SysDelete` |
| `/sys/nodes/<node>` | `GET /sys/nodes` (`?watch=true`), `GET/PUT/DELETE /sys/nodes/{node}`, `POST /sys/nodes/{node}/transition` | `PUT`（**create-only**［`ModRev(/sys/nodes/<N>) == 0`］かつ **`ModRev(/sys/node-identities/<N>)` CAS 比較付き単一 `Txn`** で登録と失効の競合を防止、ノード名 1–63B、`state`/`since`/`evictable` 禁止、`/sys/node-identities/{node}` が `revoked == false` かつシリアル ∈ `{activeSerialHex, previousSerialHex}` 必須；既存時は `409 Conflict`［`liveness.ErrExists`、`core/liveness/registry.go:91-92`］）：自ノード `Nayutar::Node` のみ（管理者は登録せず Join Token のみ発行）。<br>`POST .../transition`（確定状態遷移・退避許可 CAS のみ）：`Nayutar::Live`（決定 7）。<br>`DELETE`（**失効を含意**：`/sys/node-health`・`/sys/node-inventory` 削除、および `/sys/node-identities/<node>` が存在すれば常に `revoked = true` トゥームストーン書込を同一 `Txn` で原子実行）：`cluster-admin` | `Nayutar::Scheduler`（配置候補・退避判定 `SysNodes`、[[0121]]）、`Nayutar::Controller`（`controller:subnet-ipam`：割当時ノード存続確認・回収時不在確認 `SysNodes`、[[0124]]）、`Nayutar::Live`（死活監視・遷移元確認、[[0024]]・[[0109]]）、自ノード `Nayutar::Node`（再起動時 `GET` による登録有無・`topology` 確認、`{node} == N` のみ、[[0114]]）、`cluster-admin` | `SysGet`, `SysList`, `SysWatch`, `SysPut`, `SysTransition`, `SysDelete` |
| `/sys/node-identities/<node>`（[[0111]]） | `GET /sys/node-identities` (`?watch=true`), `GET /sys/node-identities/{node}`, **`POST /sys/node-identities/{node}/revoke`**（任意書込・`DELETE` 不可） | 作成・世代更新・自己更新シリアル更新：`lk-gate` 内部のみ（`POST /sys/bootstrap/node`・自己更新 `POST /sys/csr`）。<br>失効：`cluster-admin` のみ（`POST /sys/node-identities/{node}/revoke` は `/sys/node-identities/<N>` が存在すれば `/sys/nodes/<N>` の有無を問わず `revoked = true` トゥームストーンを書き込み、同一 `Txn` で `/sys/nodes/<N>`［存在時］・`/sys/node-inventory/<N>`・`/sys/node-health/<N>` を削除；`DELETE /sys/nodes/{node}` も失効を含意し同一 `Txn` でトゥームストーン書込） | `lk-gate` 内部（watch cache による全 `Nayutar::Node` リクエストシリアル検査・全ノード書込 `Txn` の `ModRev` CAS・オープン watch 即時切断・初期同期前 fail-closed 拒否）、**`Nayutar::Live`**（心拍リスナーでの `Nayutar::Node` シリアル・未失効検査および初期同期前 fail-closed 拒否、[[0111]]）、**`Nayutar::Node`**（読取専用 `SysGet`/`SysList`/`SysWatch`：死活リスナーでのピア `Nayutar::Node` 中継 `ping`/`ack` シリアル検査および初期同期前 fail-closed 拒否［[[0111]]］、ならびに失効ノードの WireGuard ピア即時排除［[[0124]]］、公開メタデータのみ）、`Nayutar::Controller`（`controller:subnet-ipam`：`revoked == true` を不在扱いにするリース回収判定 `SysNodeIdentities`、[[0124]]）、`cluster-admin` | `SysGet`, `SysList`, `SysWatch`, **`RevokeNode`** |
| `/sys/liveness/evictions` | `GET /sys/liveness/evictions`（外部単独書込ルートなし） | `Nayutar::Live` のみ（`POST /sys/nodes/{node}/transition` の退避許可と同一 `Txn` 内で `lk-gate` が原子更新） | `Nayutar::Live`（退避レート制限予算参照、[[0024]]）、`cluster-admin` | `SysGet`, `SysTransition` |
| `/sys/node-health/<node>` | `GET /sys/node-health` (`?watch=true`), `GET/PATCH/DELETE /sys/node-health/{node}` | `devices`/`links`/`network`（`network.appliedRev`、[[0114]]・[[0124]]）の `PATCH`（`ModRev(/sys/node-identities/<N>)` CAS 比較付き `Txn`）：自ノード `Nayutar::Node`（`cordon` 厳禁）。<br>`cordon` の `PATCH`・`DELETE`：`cluster-admin` | `Nayutar::Scheduler`（cordon・デバイス健全性フィルタ `SysNodeHealth`、[[0092]]・[[0121]]）、**`Nayutar::Controller`（`controller:subnet-ipam`：リース回収・移動時の `network.appliedRev` フェンス確認 `SysNodeHealth`、[[0124]]）**、自ノード `Nayutar::Node`（自ノード健全性確認、`{node} == N` のみ、[[0092]]・[[0114]]）、`cluster-admin` | `SysGet`, `SysList`, `SysWatch`, `SysPatch`, `SysDelete` |
| `/sys/node-inventory/<node>`（[[0114]]） | `GET /sys/node-inventory` (`?watch=true`), `GET/PUT /sys/node-inventory/{node}` | 自ノード `Nayutar::Node` のみ（ノード制限 `{node} == N`、`/sys/node-identities/<N>` 非失効・シリアル ∈ `{activeSerialHex, previousSerialHex}` 検査、および `ModRev(/sys/node-identities/<N>)` CAS 比較付き `Txn` の下でノード `N` 本人のみ書込可；データ形状は [[0114]] 所有：`allocatable`・`devices`・`csiDrivers`・`address`［ログエンドポイント］・`livenessAddress`・`underlay.{v4, v6, wgPublicKey, wgListenPort, peerStaleTimeoutMs}`［`underlay.peerStaleTimeoutMs` は自ノード設定の自己フェンス上限時間、[[0114]]・[[0124]]］・**`hostPorts.allowedRanges`**［任意の `.map`：キーは RFC 1123 ラベル ≤ 63B のレンジ名、値は `{min, max, protocols?}` レコード、`protocols` は `.tcp`/`.udp` の `.list` で省略時両方、不在時はホストポート一切不許可、[[0114]]・[[0116]]］） | `Nayutar::Scheduler`（容量・デバイス・CSI・アンダーレイ・**`hostPorts.allowedRanges`［`F-hostPort` フィルタ、[[0116]]・[[0121]]］** 判定 `SysNodeInventory`）、`Nayutar::Controller`（`controller:subnet-ipam`：`underlay.{v4, v6, wgPublicKey, wgListenPort}` 取得・アドレス族／鍵検証、および [[0124]] の回収フェンス (b) 判定用 `underlay.peerStaleTimeoutMs` 取得 `SysNodeInventory`、[[0124]]）、`Nayutar::Live`（`livenessAddress` による直接 `ping`・`ping-req` 送信先解決、[[0024]]・[[0114]]）、`Nayutar::Gate`（`address` によるログエンドポイント解決、[[0109]]・[[0113]]・[[0114]]）、`Nayutar::Node`（全ノード読取専用 `SysGet`/`SysList`/`SysWatch`：[[0124]] の WireGuard ピア構成用 `underlay.{v4, v6, wgPublicKey, wgListenPort}` 収集および [[0024]]・[[0114]] の `livenessAddress` による中継 `ping` 先解決）、`cluster-admin` | `SysGet`, `SysList`, `SysWatch`, `SysPut` |
| `/sys/leaders/<role>/{heartbeat,term}`（[[0110]]） | `GET /sys/leaders/{role}` (`?watch=true`), `POST /sys/leaders/{role}/{acquire,renew,resign}` | 各自ロール対応主体のみ（他ロールへの CAS は 403）：`reconciler` → `Nayutar::Controller`、`scheduler` → `Nayutar::Scheduler`、`compactor` → `Nayutar::Gate` | 該当ロール主体（ウォームスタンバイ監視、[[0110]]）、`cluster-admin` | `SysGet`, `SysWatch`, `SysLeader` |
| `/sys/gate-replicas/<instance>`（[[0109]]・[[0110]]） | `GET /sys/gate-replicas` (`?watch=true`), `GET /sys/gate-replicas/{instance}`（**外部 HTTP 書込・削除ルートなし**） | 外部書き手なし（各 `lk-gate` レプリカが自インスタンスのキーを `lk-gate` 内部ストア経路で書き込み、正常終了時に自キーを削除する。また選出中 `compactor` リーダが `replicaStaleTimeoutMs × 3` を超えて古いキーを内部ストア経路で削除する、[[0109]]・[[0110]]） | `cluster-admin`、`Nayutar::Gate`（`compactor` リーダによる全生存レプリカの最小閉じたリビジョン算出、[[0109]]・[[0110]]） | `SysGet`, `SysList`, `SysWatch` |
| `/sys/ca/bundle`（[[0111]]） | `GET /sys/ca/bundle` (`?watch=true`)（外部書込ルートなし） | `lk-gate` 内部 CA（`init`・CA ローテーション時のみ内部 `Txn` 書込；`roots` および `activeIntermediates` を保持） | 全認証済み主体（`Gate`・`Controller`・`Scheduler`・`Live`・`Node`・`User`・`Unit` の明示許可、および `bootstrapListen` 上のピン検証済み未参加ノード） | `SysGet`, `SysWatch` |
| `/sys/ca/signers/<id>`（[[0111]]・[[0118]]） | **なし（HTTP 非公開不変条件）** | `lk-gate` 内部 CA のみ（`NYTRENC1` `EncryptedStore` 経由の内部 `Txn`） | `lk-gate` 内部 CA のみ | なし（外部アクセス全面禁止） |
| `/sys/csr/<id>`（[[0111]]） | `POST /sys/csr`, `GET /sys/csr/{id}`, `POST /sys/csr/{id}/{approve,deny}` | `POST /sys/csr`：全認証済み主体（自己更新は同期自動署名、ノード自己更新は `/sys/node-identities/<N>` の未失効・シリアル ∈ `{activeSerialHex, previousSerialHex}` 検査および `ModRev(/sys/node-identities/<N>)` CAS 比較付き `Txn` が必須、他主体宛は `.pending`）。<br>`approve`/`deny`：`cluster-admin` のみ | 提出者自身または `cluster-admin` | `SysGet`, `SysPut`, `SysApprove`, `SysDeny` |
| `/sys/join-tokens/<tokenId>`（[[0111]]） | `POST/GET /sys/join-tokens`, `GET/DELETE /sys/join-tokens/{id}`；消費は `bootstrapListen` の `POST /sys/bootstrap/node` | 発行・破棄：`cluster-admin` のみ（`boundNode` 必須）。消費：未参加ノード（Join Token 認証、単一使用 CAS＋`/sys/node-identities/<boundNode>` 原子更新） | `cluster-admin`（メタデータのみ、秘密非返却） | `SysCreateToken`, `SysList`, `SysGet`, `SysDelete` |
| `/sys/policies/<name>` | `GET /sys/policies`, `GET/PUT/DELETE /sys/policies/{name}` | `Nayutar::User`（`cluster-admin`）のみ | `cluster-admin`、`lk-gate` 内部 watch | `SysGet`, `SysList`, `SysPut`, `SysDelete` |
| `/sys/policy-entities/<name>` | `GET /sys/policy-entities`, `GET/PUT/DELETE /sys/policy-entities/{name}` | `Nayutar::User`（`cluster-admin`）のみ | `cluster-admin`、`lk-gate` 内部 watch | `SysGet`, `SysList`, `SysPut`, `SysDelete` |
| `/sys/tenant-networks/<tenant>`（[[0124]]） | `GET /sys/tenant-networks` (`?watch=true`), `GET/PUT/DELETE /sys/tenant-networks/{tenant}` | 管理者 Cedar ポリシーを持つ `Nayutar::User`（`cluster-admin`）（テナント削除時は `lk-gate` がドレイン `Txn` で削除） | `Nayutar::Controller`（`controller:subnet-ipam`：CIDR プール・マスク長取得、[[0124]]）、`Nayutar::Node`（テナント `blackhole` 経路・`PolicyBundle` 組立、[[0124]]）、`cluster-admin` | `SysGet`, `SysList`, `SysWatch`, `SysPut`, `SysDelete` |
| `/sys/subnet-leases/<node>/<tenant>`（[[0124]]） | `GET /sys/subnet-leases` (`?watch=true`), `GET/PUT/DELETE /sys/subnet-leases/{node}/{tenant}` | `Nayutar::Controller`（`/controller/subnet-ipam`、`ActorID = controller:subnet-ipam`、`reconciler` term フェンス付き；ノード書込ルートなし、回収はクォランティン経路のみ；テナント削除時は `lk-gate` がドレイン `Txn` で削除） | `Nayutar::Controller`（`controller:subnet-ipam`：割当・回収管理、[[0124]]）、`Nayutar::Scheduler`（`F-subnetLease` の `.reclaiming` 除外 `SysSubnetLeases`、[[0121]]・[[0124]]）、`Nayutar::Node`（読取専用：自ノードリース待機・WireGuard ピア `AllowedIPs`・`dev <wgDev>` 経路・インターフェースガード構築、[[0124]]）、`cluster-admin` | `SysGet`, `SysList`, `SysWatch`, `SysPut`, `SysDelete` |
| `/sys/cidr-quarantine/<family>/<prefix-key>`（[[0124]]） | `GET /sys/cidr-quarantine` (`?watch=true`), `GET/PUT/DELETE /sys/cidr-quarantine/{family}/{prefixKey}`（`lk-gate` 内部書込には外部ルートなし） | **(1)** `Nayutar::Controller`（`/controller/subnet-ipam`、`ActorID = controller:subnet-ipam`、`reconciler` term フェンス付き；外部 `PUT`/`DELETE` による隔離記録・満了掃除）、および **(2)** `lk-gate` 内部書込（テナント削除ドレイン・2 段階 CIDR 縮小確定・`/sys/tenant-networks/<tenant>` 管理削除の同一 `Store.Txn` 内での原子書込；外部ルートなし）。キー符号化（`v4` 例 `10.20.0.0_16`、`v6` は完全展開小文字 16 進 32 桁＋`_`＋プレフィックス長［例 `fd000000000000000000000000000000_48`］）・値形状 `releasedAt`/`releasedBy`/`untilMs` は [[0109]]・[[0124]] 所有 | `Nayutar::Controller`（`controller:subnet-ipam`：再利用前の隔離期間経過判定・満了掃除、[[0124]]）、`lk-gate` 内部（`/sys/tenant-networks` 書込時の非重複・隔離検査）、`cluster-admin` | `SysGet`, `SysList`, `SysWatch`, `SysPut`, `SysDelete` |
| `/sys/host-ports/*`（[[0116]]） | `GET /sys/host-ports` (`?watch=true`)（**外部書込ルートなし**） | 外部書き手なし（`lk-gate` の `Objects` が `unit` の `spec/placement` 書き込み・変更・削除と同一 `Txn` で保守、テナント削除時はドレイン `Txn` で削除） | `Nayutar::Scheduler`（`F-hostPort` フィルタ `SysHostPorts`、[[0116]]・[[0121]]）、`cluster-admin`（`lk-node` は不要、[[0116]] §2.4） | `SysList`, `SysWatch` |

（なお [[0109]] §3.2 のとおり、保存時暗号化用の KEK メタデータ `/sys/` キーファミリーは存在しないため本表に含めない。）

- **補助的な読取専用 `/sys/` ルート（独立キーファミリーを持たない投影・内省ルート）**：
  - `GET /sys/nodes/{node}/units`（`?watch=true` 可）：指定ノードに配置済みの `work.nayutar/unit` のテナント横断フィルタ付きビュー（書き手なし）。読み手は **(1) 自ノード `Nayutar::Node`（`{node} == N` のみ、決定 6）**、**(2) `Nayutar::Controller`（`/controller/subnet-ipam`、`ActorID = controller:subnet-ipam`：任意ノードの配置済み `unit` 0 件確認によるリース回収判定用、[[0124]]）**、および `cluster-admin` の `SysList`/`SysWatch` とする。
  - `GET /sys/nodes/{node}/volumes`（`?watch=true` 可）：決定 6 のノード制限で許可された自ノード束縛済み `storage.nayutar/volume`（`spec/binding/node == {node}`）のテナント横断フィルタ付きビュー（書き手なし、`Nayutar::Node` 自ノードのみ `SysList`/`SysWatch`；アクティブ `unit` が 0 件のテナントでも `lk-node` 再起動後に `.releasing` ボリュームを発見できるようにする）。
  - `GET /sys/schemas`・`GET /sys/schemas/{group}/{kind}`：登録済み LKAL v0.3 種別スキーマの内省ルート（書き手なし、全認証済み主体が `SysList`/`SysGet`）。

### 6. ノード制限（Node Restriction）完全表

主体が `Nayutar::Node::"spiffe://<td >/node/<N>"`（`N` は mTLS ピア証明書から確定した 1〜63 バイトの RFC 1123 ラベル）である全リクエストに対し、まず **全ルート共通の前提条件** として次を強制する：(1) `lk-gate`・`lk-live`・`lk-node` 死活リスナーはいずれも自身の `/sys/node-identities` watch cache の初期同期が完了するまで全 `Nayutar::Node` トラフィックを fail-closed で拒否する；(2) `lk-gate` の `/sys/node-identities` watch cache 上で `/sys/node-identities/<N>` が存在し **`revoked == false` かつピア証明書シリアル ∈ `{activeSerialHex, previousSerialHex}`** であることを検証する（同一ノード名の世代 $g$ と $g+1$ は同一 SPIFFE ID を共有するため Cedar `forbid` 単体では世代を区別できず、本シリアル検査が fail-closed に世代を区別する；同一検査を `lk-live` の心拍リスナーおよび `lk-node` の死活リスナー中継 `ping` でも強制する、[[0111]]）；(3) **`Nayutar::Node` 主体のすべての書き込み `Txn`**（`PUT /sys/nodes/{node}`・自己更新 `POST /sys/csr` に加え、`PUT /sys/node-inventory/{node}`・`PATCH /sys/node-health/{node}`・`unit` および `volume` の `PatchStatus` を含む）は、シリアル検査で参照したリビジョンと一致する **`ModRev(/sys/node-identities/<N>)` CAS 比較**を含めて失効 TOCTOU を遮断する；(4) `lk-gate` は開いているすべての `Nayutar::Node` watch／ストリームについて、`/sys/node-identities/<N>` が `revoked == true` になったか当該ストリームのシリアルが `{activeSerialHex, previousSerialHex}` から外れた時点で、`ref/` 消失時 watch 切断と同様に即時切断する。これらに合格したうえで、以下を `lk-gate` で無効化不能な不変ガードとして強制する（**下表に明示許可された操作以外はすべて `403 Forbidden`**）。

| 対象資源・ルート | 許可操作 | サーバ側強制条件・禁止事項 |
| --- | --- | --- |
| `GET /sys/nodes/{node}/units`（`?watch=true` 可） | `SysList` / `SysWatch` | `{node} == N` に厳格一致すること。テナント横断で `spec/placement/node == N` の `work.nayutar/unit` のみをサーバ側フィルタして配信する。他ノード指定は `403` |
| `GET /sys/nodes/{node}/volumes`（`?watch=true` 可、[[0117]]） | `SysList` / `SysWatch` | `{node} == N` に厳格一致すること。テナント横断で `spec/binding/node == N` の `storage.nayutar/volume` のみをサーバ側フィルタして配信する（`sendInitialEvents=true` 可、アクティブ `unit` の `ref/` は不要）。`lk-node` 再起動後に `unit` 0 件テナントの `.releasing` 回収を詰まらせないための対称投影ルート。他ノード指定は `403` |
| テナント内 `work.nayutar/unit`（単体読取） | `Get` | 当該 `unit` が存在し `spec/placement/node == N` のときのみ許可。未配置・他ノード配置・不在は一律 `403`（存在オラクル遮断）。直接のテナント別 `List`/`Watch` は `403` |
| テナント内 `work.nayutar/unit`（ステータス書込） | `PatchStatus`（`PATCH .../status`）のみ | `spec/placement/node == N` の `unit` に限る（書込 `Txn` に `ModRev(/sys/node-identities/{N})` 比較を必須とする）。変異パス（`StatusPaths`）はノード所有 **9 接頭辞**（`status/observedGeneration`・`status/phase`・`status/assignedNode`［値は `N` 一致必須］・`status/restartCount`・`status/lastExitCode`・`status/containers`・`status/condition/Ready`［以上 [[0098]] 既存 7 接頭辞］＋`status/ips`［[[0114]]］＋`status/initContainers`［[[0119]]］）に厳格限定。`status/condition/{Scheduled,Evicted}` および `spec` 書き込み（`Create`/`Update`/`Patch`/`Apply`/`ApplyExact`/`Prune`/`Delete`/`Adopt`/`Release`/`UpdateStatus`）はすべて `403` |
| `core/secret`・`core/configmap`（[[0118]]） | 名前指定の `Get`・`Watch`（`?name=<name>`）のみ | 同一テナントの `/t/<tenant>/ref/<targetQKind>/<targetName>/unit.work.nayutar/<unitName>` 逆参照索引に存在し、かつ参照元 `unit` の `spec/placement/node == N` かつ `spec` に当該 `Ref` が実在する間のみ許可。参照元配置 `unit` が `N` から消滅したら watch を即時終了する。コレクション `List`・無フィルタ `Watch`・未参照・不在はいずれも一律 `403` |
| `net.nayutar/endpoints`・`net.nayutar/service`・`net.nayutar/networkpolicy`（[[0033]]・[[0115]]） | `Get`・`Watch`（および初期同期のための `sendInitialEvents=true`） | 当該テナントに `spec/placement/node == N` の `work.nayutar/unit` が 1 件以上存在する間のみ許可。自ノード上に `unit` が 0 件のテナントへのアクセスは `403`。すべての書き込みは `403` |
| `work.nayutar/placementgroup`（[[0114]]・[[0121]]） | 名前指定の `Get`・単体 `Watch`（`?name=<name>`）のみ | 同一テナントに `spec/placement/node == N` の `work.nayutar/unit` が 1 件以上存在し、その `unit` から当該 `placementgroup` への `ref/` 逆参照索引（`/t/<tenant>/ref/placementgroup.work.nayutar/<pgName>/unit.work.nayutar/<unitName>`＋参照元 `unit` `spec` の実在確認）が成立する間のみ許可（Gang `G-3` 起動ゲート：`status/phase == .scheduled` 確認用）。参照元配置 `unit` が `N` から消滅したら watch を即時終了する。コレクション `List`・無フィルタ `Watch`・未参照・不在・すべての書込は一律 `403` |
| `storage.nayutar/volume`（[[0117]]） | `Get`・ノードスコープ `Watch`・`PatchStatus`（`status/node/**` のみ） | **`spec/binding/node == N`** を満たす `volume` であれば許可する（**アクティブな `unit` の `ref/` 逆参照は要求しない**）。テナント横断の初期発見・監視は `GET /sys/nodes/{node}/volumes`（`?watch=true`）、既知テナント配下の単体読取・`Watch`（`spec/binding/node == N` でサーバ側フィルタ、`sendInitialEvents=true` 可）・`PatchStatus`（書込 `Txn` に `ModRev(/sys/node-identities/{N})` 比較を必須とする）は `/t/{tenant}/o/storage.nayutar/volume/...` を使う。これにより `unit` 削除後（`ref/` 消去後）および `lk-node` 再起動後の `unstaged` 更新・`.releasing` 監視・`DeleteVolume`・`reclaimState` 報告（[[0117]]）が `403` やテナント未知で詰まらない。`PatchStatus` は `status/node/**` に限定し、`spec` 書き込み・`ForceReleaseVolume`・他ノード束縛・未束縛・不在・無フィルタ `List`/`Watch` は一律 `403` |
| `/sys/nodes/{node}` | `SysGet`・create-only 登録 `PUT` | `{node} == N` のみ。`PUT /sys/nodes/{node}` は **create-only（`ModRev(/sys/nodes/{N}) == 0`、`liveness.Registry.Register`）かつ `ModRev(/sys/node-identities/{N})` 比較付き単一 `Txn`** とし、`/sys/node-identities/{N}` が存在し **`revoked == false`** かつ呼び出し元 SVID シリアル ∈ `{activeSerialHex, previousSerialHex}` のときのみ登録を許可する（アイデンティティ検査とノード作成の間に失効が割り込む競合を遮断、[[0111]]）。既に `/sys/nodes/{N}` が存在する場合は **`409 Conflict`（`liveness.ErrExists`、`core/liveness/registry.go:91-92`）** を返す（再起動時の `lk-node` は先に `GET /sys/nodes/{N}` を確認して `topology` をローカル照合し、`404` 時のみ `PUT` を呼ぶ）。`revoked == true`・未束縛シリアル・**`state`・`since`・`evictable` の書込・他ノード（`{node} != N`）へのアクセス・`DELETE` はすべて `403`**（確定遷移は `lk-live` のみが書き、管理者は登録を行わず Join Token のみ発行する） |
| `/sys/node-health/{node}`（[[0092]]・[[0114]]・[[0124]]） | `SysGet`・`SysPatch`（`devices`・`links`・`network`［`network.appliedRev`］のみ） | `{node} == N` のみ、かつ書込 `Txn` に `ModRev(/sys/node-identities/{N})` 比較を必須とする。`network.appliedRev` は `lk-node` が WireGuard および `nft` 状態へ反映済みのストアリビジョンを報告する（[[0114]]・[[0124]]）。**`cordon` セクションの作成・変更・削除は `403` で厳禁**（管理者が設定した cordon の自己解除を防止）。他ノードおよび `DELETE` は `403` |
| `/sys/node-inventory/*`（[[0114]]・[[0124]]） | 読取：`SysGet`・`SysList`・`SysWatch`（全ノード）<br>書込：`SysPut`（`{node} == N` のみ） | 読取専用 `SysGet`/`SysList`/`SysWatch` は [[0124]] の WireGuard ピア構成用 `underlay.{v4, v6, wgPublicKey, wgListenPort}` 収集および [[0024]]・[[0114]] の `livenessAddress` によるノード間中継 `ping` 先アドレス解決のため全ノード分を許可（インベントリに秘密鍵や機密は含まれず［公開鍵 `wgPublicKey` のみ］、ログ取得リスナーは `Nayutar::Gate` 以外を、死活リスナーは `Nayutar::Live`/`Nayutar::Node` 以外を TLS 1.3 mTLS で拒否）。`SysPut`（`underlay.{v4, v6, wgPublicKey, wgListenPort, peerStaleTimeoutMs}`［`underlay.peerStaleTimeoutMs` を含む］・`hostPorts.allowedRanges`［任意の `.map`：キーは RFC 1123 ラベル ≤ 63B、値は `{min, max, protocols?}`、不在時はホストポート一切不許可、[[0114]]・[[0116]]］等；データ形状は [[0114]] 所有）は本ノード制限（`{node} == N`）、全ルート共通の `/sys/node-identities/<N>` 非失効・シリアル ∈ `{activeSerialHex, previousSerialHex}` 検査、および **`ModRev(/sys/node-identities/{N})` CAS 比較付き `Txn`** の下でノード `N` 本人のみに限定。他ノードへの `SysPut` および全 `DELETE` は `403` |
| `/sys/node-identities/*`（[[0111]]・[[0124]]） | 読取専用：`SysGet`・`SysList`・`SysWatch` | `lk-node` 死活リスナーがピア `Nayutar::Node` からの中継 `ping`/`ack` に対して `revoked == false` かつシリアル ∈ `{activeSerialHex, previousSerialHex}` を検証するため（[[0111]]）、および失効ノード（`revoked == true`）の WireGuard ピア・`dev <wgDev>` 経路を即時排除するため（[[0124]]）の読取専用アクセス（公開シリアル・世代メタデータのみで秘密を含まない）。`POST /sys/node-identities/{node}/revoke`（`RevokeNode`）およびすべての書込・削除は `403` |
| `/sys/tenant-networks/*`・`/sys/subnet-leases/*`（[[0124]]） | `SysGet`・`SysList`・`SysWatch` | 読み取り専用（`/sys/tenant-networks/*` はテナント `blackhole` 経路・`PolicyBundle` 組立、`/sys/subnet-leases/*` は自ノードリース待機・WireGuard ピア `AllowedIPs`・`dev <wgDev>` 経路・インターフェースガード構築のため；ノード書込ルートなし）。すべての書き込み・削除は `403` |
| `/sys/ca/bundle`・`/sys/csr`（[[0111]]） | `SysGet`/`SysWatch`（bundle）、自己更新 `POST /sys/csr`・`GET /sys/csr/{ownId}` | CSR の URI SAN は `spiffe://<td >/node/<N>` に完全一致し、`/sys/node-identities/{N}` が存在し `revoked == false`・シリアル ∈ `{activeSerialHex, previousSerialHex}` であり、かつ書込 `Txn` に **`ModRev(/sys/node-identities/{N})` CAS 比較**を必須とすること（失効トゥームストーン存在時は `403`） |
| **上記以外のすべての資源・操作** | **全面拒否（`403 Forbidden`）** | `workload`・`job`・未配置テナント資源・`/sys/policies/*`・`/sys/policy-entities/*`・`/sys/join-tokens/*`・`/sys/tenants/*`・`/sys/ca/signers/*`・`/sys/leaders/*`・`/sys/gate-replicas/*`・`/sys/node-identities/*/revoke`（`RevokeNode`）・`/sys/cidr-quarantine/*`・`/sys/liveness/evictions`・`/sys/host-ports/*` 等をすべて拒否 |

### 7. `lk-live` の遷移専用書き込み規則（Write-Only-Transitions Rule）

`Nayutar::Live`（`spiffe://<td >/live/<instance>`、[[0008]]・[[0024]]・[[0109]]・[[0111]]）に対し、`lk-gate` は次の不変規則を強制する。

1. **心拍のソフトステート隔離**：`lk-node` からの定期心拍は `lk-live` レプリカのメモリ上にのみ保持し、`lk-gate` / etcd へ書き込まない。
2. **唯一の書き込み入口**：`Nayutar::Live` に許可する書き込みルートは **`POST /sys/nodes/{node}/transition`**（Cedar アクション `SysTransition`）ただ 1 つとする。
3. **遷移専用・CAS・トポロジ不変の強制**：`lk-gate` は `POST /sys/nodes/{node}/transition` で以下を原子的に検証し、1 つでも欠ければ拒否する：
   - 呼び出し元が `Nayutar::Live` であること（`Nayutar::Node` を含む他主体は `403`）。
   - リクエストが対象 `/sys/nodes/<node>` の `expectedModRev` を含み、CAS 比較付き `Txn` で実行されること（無条件上書きを禁止）。
   - 遷移が実際に `state`（`.pending` → `.ready`、`.ready` → `.notready`、`.notready` → `.ready`）または `evictable`（`false` → `true`、回復時 `true` → `false`）を変化させること。状態変化のない心拍相当の書き込みは `400 Bad Request`（または `403`）で拒否し、心拍がストアへ漏れる経路を構造的に塞ぐ。
   - `topology` を一切変更せず保存値と一致すること（[[0091]]）。
   - `evictable = true` を設定する退避許可遷移は、同一 `Txn` 内で `/sys/liveness/evictions` のレート制限予算を CAS 検証・更新すること（[[0024]]）。
4. **他操作の全面禁止**：`Nayutar::Live` に許可する読み取りは `/sys/nodes/*`（`SysGet`/`SysList`/`SysWatch`）、`/sys/node-identities/*`（`SysGet`/`SysList`/`SysWatch`：心拍リスナーでの `Nayutar::Node` ピア証明書シリアル ∈ `{activeSerialHex, previousSerialHex}` および `revoked == false` 検証用、[[0111]]）、`/sys/node-inventory/*`（`SysGet`/`SysList`/`SysWatch`：ノード死活リスナー宛ての直接 `ping`・`ping-req` 送信先 `livenessAddress` 解決用、[[0024]]・[[0114]]）、`/sys/liveness/evictions`（`SysGet`）、`/sys/ca/bundle`（`SysGet`/`SysWatch`）および自己更新 `POST /sys/csr` のみとする。ノードの初回登録（`PUT /sys/nodes/{node}`）・削除（`DELETE /sys/nodes/{node}`）・失効（`POST /sys/node-identities/{node}/revoke`）、`/sys/node-health/*`・`/sys/node-inventory/*`・`/sys/leaders/*` への書き込み、およびすべてのテナント `/t/<tenant>/*` アクセスは `403 Forbidden` で拒否する。

### 8. 監査ログとワイヤ上のエラーコード（`401` / `403`）

1. **構造化監査ログ（LKAL-JSON NDJSON）**：
   - 全 API 呼び出し（認証失敗・認可拒否・許可完了・`/sys/` 操作・CSR 発行・Join Token 消費・ノード失効 `RevokeNode`・ログ中継・`ForceReleaseVolume`・`BreakGlassWrite`）に対し、埋め込みスキーマ `nayutar:sys/audit-event/0.1` に適合する 1 行 LKAL-JSON イベントを監査シンクへ出力する。
   - 必須フィールド：`timestamp`（`sim.Clock` 経由 RFC 3339 ナノ秒 UTC）、`requestID`（128-bit hex）、`stage`（`.authnFailed` | `.authzDenied` | `.completed`）、`principal`（認証済み時の `{type, id}`）、`actorID`（解決時の所有権 `ActorID`、`Nayutar::Gate`/`Nayutar::Live` は空）、`remoteAddr`、`tlsVersion`、`certSerial`、`method`、`path`、`action`、`resource`、`tenant`（該当時）、`decision`（`.allow` | `.deny`）、`reason`（マッチした Cedar ポリシー ID 列または組み込み拒否コード：`authnFailed`・`noMatchingPermit`・`forbidPolicy`・`evalError`・`tenantMismatch`・`scopeDenied`・`controllerScopeProtected`・`nodeRestrictionDenied`・`nodeIdentityRevoked`・`liveTransitionDenied`・`hostPortDenied`・`ownershipDenied`）、`status`、`latencyMs`、および該当時のみの `dryRun`（`bool`）・`breakGlass`（`bool`）・`breakGlassReason`（`string`）。
   - **秘密非記録原則とブレイクグラス強制記録**：リクエスト／レスポンス本文（特に `core/secret` の `spec/data`・`spec/binaryData`、Join Token、秘密鍵）を監査ログへ一切出力しない。通常リクエストでの監査出力失敗時はエラーメトリクスと標準エラー警告を出し、設定で `auditFailClosed = true` 指定時は書き込み系リクエストを `503` で停止できる。**`BreakGlassWrite` および `ForceReleaseVolume` は設定に関わらず監査記録を必須とし、監査シンク書込失敗時は fail-closed で `503` を返して操作を実行しない**。
2. **ワイヤ上のエラーコード（`core/wire/error.schema.lkal` 互換）**：
   - **処理順序の厳格固定**：`認証 (401)` → `ルート・クエリ構文検査 (400)` → `認可：組み込み不変ガード＋Cedar (403)` → `テナント・種別・オブジェクト存在解決 (404 / 409)`。認可前にオブジェクトやテナントの存在有無を漏洩させない。
   - **HTTP `401 Unauthorized`（`kind = .unauthorized`, `status = 401`, `message = "unauthorized"`）**：認証失敗のみ。RFC 9110 §15.5.2 に従い `WWW-Authenticate: Mutual realm="<trust-domain>"`（`bootstrapListen` のブートストラップ経路では `WWW-Authenticate: Nayutar-JoinToken realm="<trust-domain>"`）ヘッダを必ず付与する。詳細な失敗理由（トークン不在／期限切れ／使用済みの区別等）は応答に含めず監査ログのみに書く。
   - **HTTP `403 Forbidden`（`kind = .forbidden`, `status = 403`）**：認証成功後の全認可拒否（Cedar Deny・評価エラー・`ControllerScope` 違反・ノード制限違反・`lk-live` 遷移規則違反・`Unit` テナント不一致・所有権 `K401`［`code = "K401"` を維持］）。ノード制限の `Get`/`Watch` での不在・未配置・未参照は一律 `403`（`message = "forbidden"`）に統一して存在オラクルを遮断する。

### 9. 検証オラクル・Lean モデル・保護ファイル・ミューテーション検査と検証コマンド

1. **純粋認可決定核（`core/authz`）と Lean 4 モデル＋DRT**：
   - `cedar-go` の外部評価結果 `(cedarAllow, cedarEvalErrors)` とストア事実（配置ノード・逆参照証跡・対象テナント・変更パス集合・遷移前後状態）を入力とし、最終決定 `(allow, denyReason)` を返す純粋関数核 `core/authz/decide` を時計・乱数・ネットワーク・ストア非依存で実装する（`core/boundaries_test.go` 適合）。
   - [[0026]] 決定 11 と同様に、Cedar 評価器自体は Lean に再実装せず、この純粋決定核の独立した実行可能 Lean 4 モデル **`spec/Nayutar/Authz.lean`** と DRT スイート **`nayutar-drt authz`**（`spec/Nayutar/Drt/Authz.lean`・`core/drt/authz_drt_test.go`、PR 1,000 件／main 10,000 件）を作成し、Go 核と 1 対 1 照合する。
   - **ユーザー所有保護ファイルの明示（[[0042]]）**：エージェントは `spec/Nayutar/Statements.lean`（ルートモジュール到達性 `core/theoremguard.go:24-25`）・`spec/Nayutar/Statements/`・`spec/comparator.json`・`.claude/settings.json`・`spec/Nayutar/Keyspace.lean`・`spec/Nayutar/Esr.lean` を一切編集しない。変更はすべてユーザーがリポジトリ外パッチとして適用する。
     - ユーザーが同期・追加すべきファイル一式：(1) **`spec/Nayutar/Statements/Authz.lean`**、(2) ルート **`spec/Nayutar/Statements.lean`**（import 到達性検査 `core/theoremguard.go:24-25`）、(3) **`spec/comparator.json`**、(4) **`.claude/settings.json`** の `permissions.deny` 配列へ正確なルール文字列 **`"Edit(spec/Nayutar/Authz.lean)"`**（および `Authz.lean` が `Identity.lean` 等の他新規モデルを推移的に import する場合、未登録であれば **`"Edit(spec/Nayutar/Identity.lean)"`** 等の `"Edit(spec/Nayutar/<Model>.lean)"` 一式）を追加する（定理ガード `core/theoremguard.go:578-583, 713-760` の `CheckClaudeSettingsProtectionBytes` が `Edit(...)` 形式を必須検証する；なお `.github/CODEOWNERS` は `/spec/ @Kaikei-e` で包括済み、`guard_protected_paths.py` は動的閉包で保護）。追加すべき新規保護定理主張は次の 8 件とする：
       1. `authz_default_deny_without_cedar_allow`（`cedarAllow = false` なら常に `Deny`）
       2. `authz_fail_closed_on_eval_error`（`cedarEvalErrors = true` なら常に `Deny`）
       3. `authz_unit_cross_tenant_always_denied`（`Unit` の異テナント要求は任意の Cedar 判定でも常に `Deny`）
       4. `authz_controller_out_of_scope_always_denied`（`InScope = false` のコントローラ／スケジューラ要求は任意の Cedar 判定でも常に `Deny`）
       5. `authz_node_foreign_secret_always_denied`（自ノード配置 `unit` からの逆参照証跡がない `secret`/`configmap`/`placementgroup` の読取・監視、および `spec/binding/node != N` の `volume` 読取・監視・書込は常に `Deny`）
       6. `authz_node_cordon_and_foreign_sys_always_denied`（ノードによる `cordon` 更新・`/sys/nodes` の `state`/`since`/`evictable` 書込・失効または `serial ∉ {activeSerialHex, previousSerialHex}` の `/sys/node-identities` による全要求・`RevokeNode`・他ノード `/sys/nodes`・`/sys/node-health`・他ノード `/sys/node-inventory` の書込・他ノード `unit` status 書込・`/sys/tenant-networks`・`/sys/subnet-leases` 書込・`/sys/cidr-quarantine`・`/sys/gate-replicas` アクセスは常に `Deny`）
       7. `authz_live_non_transition_and_tenant_always_denied`（`Nayutar::Live` による状態不変書込・登録／削除／`RevokeNode`・テナント `/t/` アクセスは常に `Deny`）
       8. `authz_non_controller_in_controller_scope_requires_break_glass`（非コントローラ主体によるコントローラ所有スコープ内書込は、有効な `cluster-admin` の `BreakGlassWrite` 許可と理由がない限り常に `Deny`）
     - `/sys/policies/*`・`/sys/policy-entities/*`・`/sys/node-identities/*`・`/sys/gate-replicas/*`・`/sys/cidr-quarantine/*` 等を含む `spec/Nayutar/Keyspace.lean` の改訂（推移的 import 閉包 58 定理）は [[0109]] に、ノード所有 9 ステータスパスへの `NodeUnitStatusScope` 拡張に伴う `spec/Nayutar/Esr.lean` の改訂は [[0114]]・[[0119]] にそれぞれ列挙し、ユーザーが先に適用する。
2. **Cedar ポリシー単体試験（`core/authz/policy_test.go`）**：
   - 既定組み込みポリシーセット・全 32 アクション・`forbid` 上書き・評価エラー時 fail-closed・静的エンティティ汚染拒否を表テストで検証する。
3. **`etcd` タグ付きワイヤ結合試験（`go test -tags etcd ./core/wire/... ./core/authz/...`）**：
   - 3 メンバー実 etcd ＋ TLS 1.3 mTLS `wire.Handler`（`sim.MemNet` 経由）上で、全 7 主体クラス（`Nayutar::Gate`・`Nayutar::Controller`・`Nayutar::Scheduler`・`Nayutar::Live`・`Nayutar::Node`・`Nayutar::User`［`cluster-admin`／一般ユーザ＋`fieldManager`］・`Nayutar::Unit`）それぞれに対し、許可操作がすべて成功し（肯定）、以下を含む否定ケースがすべて `401` または `403` で拒否されることを証明する：
     - `ScopedClient` を迂回して直接 `core/wire` へ送信した範囲外コントローラ要求（[[0051]] 決定 2(d)）、および `OwnerKindFilter`（[[0119]]）違反の本文なし `DELETE ?rev=<rev>`／既存 `unit` `Apply`・`ApplyExact`（`403`；版競合時は `409`）。また `controller:subnet-ipam` のみが `GET /sys/nodes/{node}/units?watch=true` と外部ルート経由の `/sys/cidr-quarantine/*` 書込を許可され、`/sys/node-health/*`（`network.appliedRev`）の読取を許可され、他コントローラからの権限外アクセスは `403` 拒否されること（`lk-gate` 内部のテナント削除ドレイン・CIDR 縮小 `Txn` 書込には外部ルートが存在しないこと）、`/sys/gate-replicas/*` に外部書込ルートが存在しないこと、ならびに `GET /t/{tenant}/ref/...` が参照元 `Get` 認可およびコントローラ `RefSourceKinds` を強制し、未認可主体・`Nayutar::Node`・`Nayutar::Live` に対して存在判定前に `403` を返すこと。
     - 非コントローラ主体（一般ユーザおよび通常権限 `cluster-admin`）によるコントローラ所有スコープ内（`spec/placement/**`・親所有 `unit` の `WorkloadUnitScope`・`volume` の `spec/binding/**`）書込が `403`（`controllerScopeProtected`）で拒否され、`cluster-admin` が `BreakGlassWrite` 許可＋`Nayutar-Break-Glass-Reason` ヘッダを付けた場合のみ成功して `breakGlass = true` が監査記録されること（`Nayutar::Node`/`Nayutar::Unit` はブレイクグラス不可）。
     - `BindHostPort` 許可なしの `hostPort`（既定 `127.0.0.1` を含む）宣言が `403` で拒否され、`BindHostPort` 許可時のみ受理されること（`lk-gate` アドミッションはテナント層 `BindHostPort` のみを検査し、ノードごとの `hostPorts.allowedRanges` は検査しないことを確認）。また `PUT .../apply?dryRun=true` および `.../apply-exact?dryRun=true` が実書き込みと同一の認可集合（`Get`＋`Apply`/`ApplyExact`＋該当時の `Reference`・`BindHostPort`・`BreakGlassWrite`）を強制し、実書き込みが拒否される要求で情報を漏洩しないこと。
     - `ForceReleaseVolume` が `cluster-admin`＋前提条件充足時のみ成功して監査記録され、一般ユーザおよび `Nayutar::Node` からは `403` 拒否されること。
     - `POST /sys/node-identities/{node}/revoke`（`RevokeNode`）が `cluster-admin` のみ成功し（他主体・`Nayutar::Node`・`Nayutar::Live` は `403`）、`/sys/nodes/{N}` の存在有無に関わらず `/sys/node-identities/{N}` へ `revoked = true` トゥームストーンを書き `/sys/nodes/{N}`（存在時）・`/sys/node-inventory/{N}`・`/sys/node-health/{N}` を同一 `Txn` で削除すること、`DELETE /sys/nodes/{N}` が失効を含意すること、**全 `Nayutar::Node` 書込 `Txn`（`PUT /sys/nodes/{N}`・`PUT /sys/node-inventory/{N}`・`PATCH /sys/node-health/{N}`・`unit`/`volume` `PatchStatus`・自己更新 CSR）の `ModRev(/sys/node-identities/{N})` 比較により並行失効が割り込めないこと**、失効またはシリアル切替による `{activeSerialHex, previousSerialHex}` 離脱時に**開いているすべての `Nayutar::Node` watch／ストリームが即時切断されること**、`/sys/node-identities` watch cache の初期同期完了前は `lk-gate`・`lk-live`・`lk-node` 死活リスナーの 3 境界すべてが `Nayutar::Node` トラフィックを fail-closed で拒否すること、および失効後または `generation + 1` 再参加後に旧世代の有効期限内 SVID が（Cedar `forbid` なしでも）3 境界すべてで拒否されること。
     - ノードによる他ノード配置 `unit` の `Get`/`PatchStatus`、他ノードの `/sys/nodes/{M}/units`・`/sys/nodes/{M}/volumes`、未参照／他ノード参照 `secret`・`configmap`・`placementgroup` の `Get`/`Watch`（存在・不在ともに `403` 同一応答）、参照消失後の watch 切断、他ノード束縛／未束縛 `volume` の `Get`/`Watch`/`PatchStatus`（`403`；`spec/binding/node == N` なら `unit` 削除・`ref/` 消去後も `Watch` と `status/node/**` `PatchStatus` が成功することを確認）、配置 `unit` が無いテナントの `service`/`endpoints`/`networkpolicy` 読取、`GET /t/{tenant}/ref/...` アクセス、`cordon` 自己解除（`devices`・`links`・`network.appliedRev` の自ノード `PATCH` は許可）、他ノード `/sys/nodes/{M}` 登録や管理者による `PUT /sys/nodes/{N}`、既存 `/sys/nodes/{N}` への再 `PUT`（`409 Conflict` `liveness.ErrExists`）、`/sys/nodes/{N}` の `state`/`evictable` 書込、`/sys/tenant-networks`・`/sys/subnet-leases` への書込、`/sys/cidr-quarantine`・`/sys/gate-replicas` へのアクセス、`POST /sys/node-identities/{N}/revoke` 呼出、`status/condition/Scheduled` 改ざん。
     - `lk-live` による状態不変遷移書込・ノード登録／削除／`RevokeNode`・テナント資源アクセス（`/sys/node-inventory/*` と `/sys/node-identities/*` の読取は許可・書込は `403` を確認）。
     - `lk-node` ログ取得リスナーへの非 `Nayutar::Gate` SVID 直接接続、および `lk-node` 死活リスナー（`liveness.listenAddr`）への非 `Nayutar::Live`／非 `Nayutar::Node` SVID 直接接続および失効・旧世代シリアルの `Nayutar::Node` 接続（`Nayutar::User`・`Nayutar::Gate` 等および旧世代ノードは拒否、`Nayutar::Live` の `ping`/`ping-req` と現行世代 `Nayutar::Node` の中継 `ping`/`ack` のみ受理）。
     - 未認証接続・`h2c` 接続・期限切れ SVID・他トラストドメイン SVID・`activeIntermediates` から除去された旧中間 CA 署名の SVID（Root CA 不変のまま拒否）・予約名 `/controller/unit-placement` および `/controller/live`・`forbid` ポリシー即時遮断・`Nayutar-Field-Manager` の不正値や他主体 `ActorID` 詐称試行。
     - 監査ログに全試行が記録され、`secret` 本文や Join Token が 1 バイトも含まれないこと。
4. **ミューテーション検査（Mutation Checks）**：
   - 認可バイパス退行を機械検出するため、テスト専用の故障注入ミューテーション試験（`core/authz/mutation_test.go`）で、(a) `diag.Errors != 0` 検査の無効化、(b) `forbid` ポリシー無視、(c) `ControllerScope` サーバ強制および非コントローラ保護スキップ、(d) ノード制限の `ref/` 検証・全ルート共通 `/sys/node-identities` シリアル／トゥームストーン検査・全ノード書込 `Txn` の `ModRev(/sys/node-identities/{N})` 比較・オープン `Nayutar::Node` watch 切断・初期同期前 fail-closed 拒否のスキップ、(e) ノード `cordon` 保護・`/sys/nodes` 遷移禁止・`BindHostPort` 必須評価・`?dryRun=true` 同等認可・`GET /t/{tenant}/ref/...` 認可のスキップ、(f) `lk-live` 状態変化検査および心拍シリアル検査スキップ、(g) `VerifyConnection` の URI SAN / `activeIntermediates` SPKI 検査スキップ、の 7 変異それぞれに対してセキュリティ否定試験スイートが必ず失敗（kill 率 100%）することを検証する。
5. **検証コマンド**：
   ```sh
   test -z "$(gofmt -s -l .)" && go vet ./...
   go test ./... && go test -race ./...
   go test -tags drt ./core/drt/...
   go test -tags etcd ./core/wire/... ./core/authz/... ./core/resource/... ./core/controller/...
   (cd spec && lake build) && (cd spec && lake comparator)
   govulncheck -test ./... && govulncheck -test -tags drt,etcd ./...
   python3 scripts/agent-harness/harness_selfcheck.py
   ```

## 根拠（調査結果・出典）

1. **内部不変条件の整合**：
   - [[0051]] 決定 2(a)〜(d) は、認証 ADR に対して (a) ワイヤ層での暗号学的身元確定、(b) クライアント `InScope` と同一 `ControllerScope` からのサーバ `ScopeResolver` 導出、(c) 全入口への主体受け渡しと [[0026]] 決定 9 の改訂、(d) `ScopedClient` 迂回の直接ワイヤ否定試験、を明示要件として課している。本 ADR はこれら 4 要件すべてを 1 対 1 で閉じる。
   - `core/resource/objects.go:41, 163, 183` は `spiffe://` 接頭辞 `ActorID` を検証済み `Nayutar::Unit` に限定しており、`ScopeResolver` が `user:<user>` / `user:<user>/<fieldManager>`・`controller:<name>`・`controller:unit-placement`・`node:<node>` へ写像することで既存契約と [[0093]]・[[0104]] を完全に保つ。
   - [[0026]] の逆参照索引 `/t/<tenant>/ref/<tKind>/<tName>/<sKind>/<sName>` はオブジェクト本体と同一 CAS `Txn` で原子更新されるため、ノードの `secret`/`configmap`/`placementgroup` 読み取り・監視制限とコントローラの参照先読み取り制限の双方に線形化可能なグラフ証跡を提供できる（`storage.nayutar/volume` は `unit` 削除後のアンステージ・回収のため `spec/binding/node == N` で判定する）。
   - [[0098]] の `NodeUnitStatusScope`（`core/controller/scope.go:663`、現行 7 接頭辞＋[[0114]]・[[0119]] による 2 パス拡張の計 9 パス）は `UnitPlacementControllerScope`（`core/controller/scope.go:631`）と `ScopesDisjoint` を満たすため、サーバ側ノード制限にそのまま適用することで `lk-node` と `lk-scheduler` の書き込み非交性をサーバ境界でも保証できる。
2. **Cedar 認可仕様と `cedar-go` v1.9.3**：
   - Cedar は PARC（Principal, Action, Resource, Context）モデル上で「既定拒否（Default Deny）」「`forbid` がすべての `permit` に優先」「評価順序非依存」を公理として定め、スキーマによるポリシーの静的検証を提供する。
   - `cedar-go` v1.9.3（`go.mod:8`）の `cedar.Authorize(policies, entities, req)` は評価中にエラーを起こしたポリシーをスキップして `Diagnostic.Errors` に記録するため、`decision == cedar.Allow && len(diag.Errors) == 0` を必須とすることで `forbid` の誤記による黙殺を防ぐ（`core/resource/refcedar/refcedar.go:312-314` と同一）。
   - 出典：
     - Cedar Authorization Evaluation: https://docs.cedarpolicy.com/auth/authorization.html
     - Cedar Schema & Validation: https://docs.cedarpolicy.com/schema/schema.html
     - `cedar-go` v1.9.3 Package Documentation: https://pkg.go.dev/github.com/cedar-policy/cedar-go@v1.9.3
     - `cedar-go` Repository: https://github.com/cedar-policy/cedar-go
3. **Kubernetes Node Authorizer および NodeRestriction との比較検証**：
   - Kubernetes では `system:node:<nodeName>`（`system:nodes` グループ）に対し、(1) Node Authorizer が自ノード配置 Pod および参照 Secret/ConfigMap/Volume への読み取りグラフを認可し、(2) `NodeRestriction` admission plugin が自ノード以外への変更・Node 削除・`node-restriction.kubernetes.io/` や `node-role.kubernetes.io/` ラベルおよび taint の自己変更を禁止する。
   - Kubernetes でこれらが認可層と admission 層に分断された結果、運用設定での `NodeRestriction` 無効化やプラグイン順序誤りが権限昇格リスクを生んできた。Nayutar は読み取り・監視グラフ検査、書き込み欄制限（9 status パス・`cordon` 保護・`/sys/nodes` の状態遷移禁止と create-only ブートストラップシリアル束縛登録）、および `lk-live` 遷移専用規則を無効化不能なサーバ側ガードへ統合する。
   - 出典：
     - Kubernetes Using Node Authorization: https://kubernetes.io/docs/reference/access-authn-authz/node/
     - Kubernetes Admission Controllers (`NodeRestriction`): https://kubernetes.io/docs/reference/access-authn-authz/admission-controllers/
4. **TLS 1.3・HTTP 401/403・Go `crypto/tls` 仕様（Go 1.27.3）**：
   - Go `crypto/tls` の `VerifyConnection` はセッション再開（TLS 1.3 PSK resumption）を含むすべての接続で実行されるため、`VerifyPeerCertificate` のみを使う場合と異なり再開接続での証明書・SPIFFE ID・`activeIntermediates` SPKI 許可リスト検証漏れを防げる。
   - RFC 9110 §15.5.2 は `401 Unauthorized` を「有効な認証資格情報の欠如（未認証）」と定義し `WWW-Authenticate` ヘッダを必須とする。§15.5.4 は `403 Forbidden` を「認証済みだが権限不足による拒否」とし、存在秘匿のため未権限リソースへ `403` を返す運用を許容する。
   - 出典：
     - RFC 8446 (TLS 1.3): https://datatracker.ietf.org/doc/html/rfc8446
     - RFC 9110 (HTTP Semantics §15.5.2 / §15.5.4): https://datatracker.ietf.org/doc/html/rfc9110
     - Go `crypto/tls` (Go 1.27.3): https://pkg.go.dev/crypto/tls
     - SPIFFE X.509-SVID Specification: https://github.com/spiffe/spiffe/blob/main/standards/X509-SVID.md

## 検討した代替案

1. **ノード制限やコントローラ `InScope`、`lk-live` 遷移規則を純粋な Cedar ポリシーファイルのみで記述し、コード側ガードを置かない**
   - **却下理由**：(a) Cedar はステートレスなポリシー評価器であり、逆参照索引 `/t/<tenant>/ref/...` の走査や配置先 `spec/placement/node` の照合、葉パス所有権トライ判定、状態変化有無の検証をポリシー言語単体で完結できない；(b) 管理者がデバッグ目的で広範な `permit` ポリシーを 1 行書いただけで、異テナント `Unit`・暴走コントローラ・侵害ノード・心拍漏洩の隔離が一瞬で崩壊する。組み込み不変ガードと Cedar の AND 合成であれば、運用上の柔軟性を保ちつつ安全性不変条件を絶対に破れない。
2. **RBAC（ロール＋ロールバインディングの独自実装）を新設し、Cedar は `Ref` 認可に限定する**
   - **却下理由**：[[0010]]・[[0026]]・[[0080]]・[[0093]] がすでに Cedar（`cedar-go`）と SPIFFE 主体の 1 対 1 写像を基盤に据えている。API 認可に別個の RBAC エンジンを持ち込むと、主体・リソース・ポリシー管理が二重化し、`forbid`（緊急遮断や明示拒否）や属性・階層条件（`principal in Nayutar::Tenant::"acme"`、`resource.labels`）を統一的に表現できなくなる。
3. **テナント内オブジェクト `auth.nayutar/policy` によるテナント委任ポリシーを G1 同時に導入する**
   - **却下理由**：委任ポリシーの越境禁止を AST 検査で保証するには Cedar AST の完全な意味解析と拒否テスト体系が別途必要となり、G1 の認証・ノード制限の必須範囲を過度に広げる。G1 ではクラスタ管理者一元管理（`/sys/policies/`・`/sys/policy-entities/`）に集中し、テナント委任ポリシーは後続 ADR へ分離する。
4. **存在しないリソースへのノード `Get`/`Watch` に `404 Not Found` を返し、他ノード配置リソースに `403 Forbidden` を返す**
   - **却下理由**：侵害されたノードが任意の名前を列挙して `403` と `404` の差を観測するだけで、他ノード上で稼働中の `unit` 名や `secret` 名の存在有無を特定できる（存在確認オラクル）。[[0026]] 決定 6 が参照認可を存在確認より前に置いた設計原則と一貫させ、認証後の認可失敗は対象の存在有無に関わらず一律 `403` とする。
5. **TLS 終端を外部リバースプロキシに任せ、`lk-gate` は `X-Forwarded-Client-Cert` 等のヘッダを信頼する**
   - **却下理由**：ヘッダ信頼モデルはプロキシ迂回・ヘッダ偽装（request smuggling）・複数プロキシ間の解釈差異による認証バイパスを構造的に生みやすく、[[0051]] 決定 2(a) の「呼び出し側申告を信じない」原則に反する。`lk-gate`・`lk-live`・`lk-node` が自ら TLS 1.3 mTLS を終端し `r.TLS.VerifiedChains` から直接 SPIFFE ID を抽出する方が、信頼境界が最小かつ検証可能である。

## 影響とトレードオフ

- **得るもの**：
  - `lk-gate`・`lk-live`・`lk-node` の全 API が TLS 1.3 mTLS＋既定拒否 Cedar 認可で保護され、無認証フォールバック・`h2c`・`system:anonymous` が製品コードから完全に消滅する。
  - [[0051]] 決定 2(a)〜(d) がすべて閉じ、コントローラとスケジューラの書き込み・読み取り境界がクライアントの善意に依存せずサーバ境界で強制される。
  - 全 `/sys/` ファミリーのルート・書き手・Cedar アクション、ノード制限、および `lk-live` 遷移専用規則が単一の表と無効化不能ガードに集約され、侵害ノードの被害半径が厳格に封じ込められる。
- **引き受けるコスト・リスク**：
  - 既存テストのうち `DefaultPrincipal` や `h2c` に依存する箇所を、テスト用 mTLS ヘルパまたは明示的テスト認証器へ移行する作業が発生する。
  - ノードの `secret`/`configmap`/`placementgroup` の `Get`/`Watch` では逆参照索引と参照元 `unit` の確認（および参照消失時の watch 切断）が、`volume` では `spec/binding/node == N` のサーバ側フィルタが加わるため、`watchcache` 上のインデックスを用いて p99 遅延増を抑える必要がある。
  - `core/resource.Objects` の `UpdateStatus`・`PatchStatus`・`Delete` のシグネチャに `identity.Principal` を追加するため、`core/resource`・`core/controller`・`core/wire`・`clustersim` 呼び出し元の同時更新が必要になる。
- **未検証・後続に残る範囲**：
  - テナント委任ポリシー（`auth.nayutar/policy`）の設計と AST 越境検証（後続 ADR、本 ADR のスコープ外）。
  - 越境 `Export` / `Binding`（`/t/<tenant>/bind/<identityHash>`）を伴うクロス・テナント認可（Export/`Binding` ADR で `BindingChecker` と Cedar 規則を接続する）。
  - プリンシパル別レート制限・優先度公平性（APF 相当）と、G2 の eBPF L4 mTLS 境界への Cedar ポリシー連動（[[0080]]）。
  - 外部 IdP（OIDC 等）から短期 `Nayutar::User` X.509-SVID へのトークン交換ゲートウェイ（G2 以降）。

## 関連ADR

- [[0001]]：動かさない前提（LKAL 宣言・YAML 排除・オラクル先行）
- [[0003]]：Lean 4 実行可能モデル＋DRT による検証方針
- [[0006]]・[[0022]]：テナント最上位キー空間・`/sys/` 名前空間・セグメント文法
- [[0008]]・[[0024]]・[[0091]]・[[0092]]：`lk-live` 死活集約器、`/sys/nodes/<node>`（`evictable`/`topology`）・`/sys/liveness/evictions`・`/sys/node-health/<node>`（`cordon`/`devices`/`links`）とノード制限・遷移専用規則の根拠
- [[0010]]・[[0026]]：書き込み時 `Ref` 認可（`core/resource/refcedar`）と逆参照索引 `ref/`（本 ADR 決定 3 で [[0026]] 決定 9 を改訂し、`UpdateStatus`/`PatchStatus`/`Delete` へ主体引数を導入）
- [[0013]]・[[0030]]：葉パス所有権・`ownership.Scope`・`K401`
- [[0015]]・[[0032]]：`Clock`・`Net` シミュレーション境界（監査時刻と `sim.MemNet` mTLS 結合試験）
- [[0029]]・[[0052]]・[[0094]]：HTTP/2 ワイヤ層（`core/wire`）・エラー応答スキーマ・書き込み契約・`ApplyExact`
- [[0042]]：`Statements/` 推移的 import 閉包（`Keyspace.lean`・`Esr.lean`）の保護規則
- [[0051]]・[[0069]]：コントローラ SDK 契約と `ControllerScope`（本 ADR 決定 2〜4 で [[0051]] 決定 2(a)〜(d) をすべて充足）
- [[0080]]：G2 データプレーンにおける SPIFFE 主体・Cedar 認可統合方針（`proposed`）
- [[0093]]：ワークロード SPIFFE ID 形式・`core/identity`・3 境界テナント詐称遮断（本 ADR 決定 2〜3 で暫定 `DefaultPrincipal`・`system:anonymous` を廃止し全 7 主体へ拡張）
- [[0098]]：`NodeUnitStatusScope` の既存 7 接頭辞（本 ADR 決定 6 のノード status 書き込み制限 9 パスの基盤）
- [[0104]]：`lk-scheduler` の単一 `ActorID`（`controller:unit-placement`）契約
- [[0107]]：退避再配置 `ApplyExact`・意味論的 rank における非コントローラ葉混在時の進捗仮定（本 ADR 決定 4.3 の非コントローラ書込禁止・`BreakGlassWrite` 規則が強制する対象）、および `apply-exact?dryRun=true` が共有するストア非依存計画関数 `core/resource.PlanApplyExactDocument`（[[0107]] が本 ADR に依存するため `depends-on` 辺は張らない）
- [[0109]]・[[0110]]：制御面プロセス分離（`lk-gate`・`lk-reconciler`・`lk-scheduler`・`lk-live`）、`/sys/` ファミリー定義（`/sys/node-identities`・`/sys/gate-replicas` 含む）、およびリーダ選出・term フェンス書き込み
- [[0111]]：組み込み CA・X.509-SVID プロファイル・トラストバンドル・7 主体 SPIFFE ID と SVID →（`ActorID`, リーダロール）対応表（本 ADR の直接の前提）
- [[0113]]・[[0114]]・[[0115]]・[[0116]]・[[0117]]・[[0118]]・[[0119]]・[[0121]]・[[0124]]：`lk` CLI、`lk-node` デーモン（`/sys/node-inventory`・`status/ips`・ログ）、`service`/`endpoints`、ホストポート、`volume`、`secret`/`configmap`、`job`/`initContainers`、`lk-scheduler`、およびノード間テナント網（`/sys/tenant-networks`・`/sys/subnet-leases`・`/sys/cidr-quarantine`）における認証・認可・ノード制限の適用先
- [[0123]]：弁別子切替時の非活性未所有空レコード除去（`apply-exact?dryRun=true` が呼び出す `core/resource.PlanApplyExactDocument` に含まれる）
