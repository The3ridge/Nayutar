---
title: G2 L7 ゲートウェイのプラガブルな Endpoint Picker 拡張点の契約を定める
status: proposed
date: 2026-12-07
depends-on: ["0080"]
---

# 0099: G2 L7 ゲートウェイのプラガブルな Endpoint Picker 拡張点の契約を定める

## コンテキスト

[[0080]] の決定 4 は、G2 の L7 ゲートウェイ層においてステートレスなラウンドロビンや重み付けのみに閉じた固定ルーティングを排し、バックエンドのリアルタイム状態（リクエストキュー長、大規模モデル推論の KV-cache プレフィックス局所性、読み込み済みアダプタ配置など）を参照して転送先エンドポイントを動的に選定する **Endpoint Picker 拡張点** を最初から分離すると定めた。同 ADR の影響節は、この拡張点の具体的な契約を別 ADR へ委ねている。

契約を G2 実装前に固定する理由は、L7 ゲートウェイのデータプレーン設計・プロセス隔離・テナント境界・シミュレーション決定論・外部差分オラクルがすべてこの境界の形に依存するからである。具体的には、Nayutar の動かさない前提（[[0001]]）と既存の内部不変条件から次の制約が課される。

- **テナント最上位隔離と越境参照の禁止**：Nayutar はテナントをキー空間の最上位 `/t/<tenant>/` に置き（[[0006]]・[[0022]]）、`Ref` の越境を書き込み時に拒否し（[[0010]]）、ネットワーク層で既定拒否（[[0033]]）を、主体層で `CheckTenant` による fail-closed 検査（[[0093]]）を強制する。L7 拡張点が他テナントのエンドポイントやメトリクスを閲覧・指定できてしまえば、これら全層の隔離が 1 点で破綻する。
- **効果境界と決定論シミュレーション**：中核コードはすべての外界作用（時刻・ネットワーク・ディスク・乱数）を `core/sim` の 4 インターフェース経由に隔離し（[[0015]]・[[0032]]）、整数ミリ秒・浮動小数点なしの決定論的イベントキュー上で単一シード再現性を保つ。Endpoint Picker の呼び出し、タイムアウト、プロセス外通信もこの境界を破ってはならない。
- **既存資産の非結合な活用とオラクル中心検証**：[[0001]] の前提 5・6 のとおり、Nayutar は Envoy 固有 API や Kubernetes KRM に中核を結合させない一方、Kubernetes エコシステムの挙動（Gateway API Inference Extension）を外部の機械判定オラクル（[[0003]]・[[0041]]）として検証に用いる。
- **G0〜G1 では未実装**：本 ADR は G2 向けの契約境界を定めるものであり、**G0〜G1 においては L7 ゲートウェイおよび Endpoint Picker のコード・スキーマ・依存関係は一切実装しない**。

## 決定

G2 L7 ゲートウェイのプラガブルな Endpoint Picker 拡張点の契約を、以下の 6 点からなる単一の境界仕様として定める（G0〜G1 では実装せず、G2 の実現 ADR で具体的な LKAL スキーマ・パッケージ・数値上限を確定する）。

1. **プロセス境界はインプロセス Go インターフェースを正準契約とし、プロセス外 Picker は `sim.Net` 上の標準アダプタで接続する。**
   - ゲートウェイ中核が直接依存する契約は、Go の単一インターフェース `EndpointPicker`（例：`Pick(ctx context.Context, req RequestContext, candidates []CandidateEndpoint) (PickDecision, error)`）とする。これにより組み込み Picker および Go ネイティブ Picker は直列化コストなしで動作し、`core/sim` と Lean DRT の下で決定論的に検証できる。
   - 独立プロセス・異言語（Python/C++ 等）・障害隔離が必要な外部 Picker 向けには、同じ `EndpointPicker` インターフェースを実装する **プロセス外アダプタ** を用意する。標準トランスポートは `sim.Net`（[[0032]]）上の HTTP/2（Unix ドメインソケットまたは mTLS TCP）とし、ワイヤ表現は [[0012]] に沿った LKAL-JSON（G2 で LKAL-CBOR を追加可能）とする。
   - Envoy の `ext_proc` gRPC プロトコルはゲートウェイ中核の必須依存にしない。既存の Kubernetes Gateway API Inference Extension 互換 Picker や差分オラクル試験向けに、`EndpointPicker` を実装する任意の `ext_proc` 変換アダプタを G2 で外部境界に置くことのみ許容する。

2. **Picker への入力は、ゲートウェイが単一テナントへ絞り込んだ正規化リクエスト属性と、有界な整数／固定小数点メトリクス付き候補スナップショットに限定する。**
   - **リクエスト属性（`RequestContext`）**：対象ルートが属するテナント識別子、ルート識別子、HTTP メソッド・権限（authority）・パス、ルート設定で明示的に許可列挙（allowlist）されたヘッダのみ、および推論向けヒント（モデル名、アダプタ識別子、優先度・重要度クラス、プロンプトプレフィックスのハッシュ列など）とする。認証トークンや許可リスト外のヘッダは渡さず、リクエストボディの取り込みは既定無効（明示設定かつバイト数上限付きの構造化ヒント抽出のみ許可）とする。
   - **候補エンドポイント集合（`[]CandidateEndpoint`）**：ゲートウェイが対象テナントのバックエンドプールから生成し、不変かつ決定論的な順序（エンドポイント ID 昇順）で渡すスナップショットとする。各要素は、テナント内で一意な不透明エンドポイント ID、健全性・準備完了状態、および浮動小数点を含まない整数／固定小数点の負荷メタデータ（処理中リクエスト数、待機キュー長、KV-cache 使用率の千分率、読み込み済みアダプタ ID 集合、プレフィックス一致ヒント、`sim.Clock` 基準の観測時刻ミリ秒、メトリクス鮮度切れフラグ）を持つ。

3. **Picker の戻り値は「順序付き候補リスト」または「明示的な拒否（503 / 429）」の直和型とする。**
   - **`Select`**：1 件以上の重複のないエンドポイント ID の順序付きリスト `[primary, fallback_1, ...]`（長さはルート／ゲートウェイ既定の有界上限 `K` 以下、`K` の具体値は G2 実現 ADR で確定）と、許可リスト内の任意の上流ルーティングヒントを返す。ゲートウェイは先頭から順に転送を試み、一次候補の接続失敗・即時リセット時のみ残りのフォールバック候補へ再試行する。
   - **`Reject`**：有効な選定不能の明示応答として次の 2 種を区別する。
     - `NoHealthyEndpoint`：利用可能な候補が存在しない（HTTP `503 Service Unavailable` に写像）。
     - `Shed`：過負荷・優先度に基づく意図的な負荷制限（HTTP `429 Too Many Requests` に写像、任意の整数ミリ秒 `RetryAfterMs` を伴う）。
   - 候補スナップショットに含まれない ID、重複 ID、空リスト、上限 `K` 超過、`Select` と `Reject` の未設定／同時設定はすべて **プロトコル違反** として扱う。

4. **全呼び出しに `sim.Clock` 駆動の有界タイムアウトを課し、既定を `failClosed`、オプトインの `failOpen` は可用性障害のみに限定する。**
   - ゲートウェイはすべての Picker 呼び出し（インプロセス・プロセス外を問わず）に、`sim.WithTimeout(ctx, clock, timeout)` による有界な 1 リクエストあたり判定タイムアウトを設定する（`time.After` や `context.WithTimeout` の直接呼び出しは禁止）。
   - LKAL のプール／ルート宣言に `failureMode`（`.failClosed` | `.failOpen`）を持たせ、**既定値を `.failClosed`** とする。
   - **`.failClosed`**：タイムアウト、プロセス外通信エラー、インプロセス Picker の panic 回復、またはプロトコル違反が発生した場合、ゲートウェイはリクエストを即座に `503 Service Unavailable` で拒否し、バックエンドへ転送しない。
   - **`.failOpen`**：明示指定された場合に限り、**タイムアウトまたは Picker の可用性・内部障害** のときのみゲートウェイ組み込みの決定論的フォールバックバランサ（同一のテナント限定候補スナップショット上の健全エンドポイント選択）へ縮退する。
   - **例外なき fail-closed 不変条件**：(a) Picker が明示的に返した `Reject(NoHealthyEndpoint)`（`503`）および `Reject(Shed)`（`429`）は正常な判定結果であり、`.failOpen` でも上書きしない。(b) 候補外 ID の返却や認証・テナント不一致などの **契約・セキュリティ違反は `failureMode` の設定にかかわらず常に fail-closed（`503`）** とする。

5. **テナント隔離はゲートウェイ側の入力限定・プロセス／主体隔離・出力検証の 3 重の防壁で強制し、Picker が他テナントのエンドポイントを見る経路を構造的に排除する。**
   - **入力限定**：ゲートウェイはルートの所属テナント `T` を解決し、`/t/<T>/` 配下の候補エンドポイントのみを `candidates` に詰める。他テナントのエンドポイント・メトリクス・リクエスト属性を一切渡さない。
   - **実行・接続の隔離**：プロセス外 Picker はテナント `T` 専属の接続・認証境界で運用し、SPIFFE ID（`spiffe://<trust-domain>/tenant/<T>/unit/<unit>`、[[0093]]）を `CheckTenant(T)` で検証する。複数テナントで状態を共有する単一のプロセス外 Picker インスタンスは既定で禁止する（組み込みインプロセス Picker もテナント横断の状態共有を禁止する）。
   - **出力のホワイトリスト検証**：Picker の応答は信頼されない助言として扱い、返された全エンドポイント ID が当該呼び出しで渡した `candidates`（すなわちテナント `T` の集合）に完全一致することをゲートウェイが検証する。一致しない ID が 1 件でも含まれれば即座に fail-closed で拒否し、監査ログへ記録する。

6. **検証は「Kubernetes Gateway API Inference Extension との差分オラクル」「`core/sim` 決定論シミュレーション」「純粋検証核の Lean DRT」の 3 層で G2 に行う。**
   - **外部差分オラクル（G2）**：[[0041]] の `EQUIV` / `DIVERGE-SPEC` 二分類ハーネスを拡張し、Kubernetes Gateway API Inference Extension（`InferencePool` + EPP）を参照オラクルとする。負荷偏り時の選択、サブセット限定、`primary + fallback`（`K=2` 相当）の再試行、`503` / `429` 応答、`FailClose` / `FailOpen` を `EQUIV` シナリオで照合し、クロステナント候補注入および `ReferenceGrant` 相当の越境参照（Kubernetes は `ReferenceGrant` で許可可能、Nayutar は常に拒否）とプロトコル違反時の常時 fail-closed を `DIVERGE-SPEC` シナリオで検証する。
   - **決定論シミュレーション（G2）**：ゲートウェイの Picker 呼び出し層、組み込み Picker、および `sim.MemNet` 経由のプロセス外 Picker アダプタを単一 `sim.Queue`・単一シード上で駆動し、遅延・タイムアウト・接続断・候補チャーン注入下で同一シード 100 回実行の `TraceHash()` 完全一致（[[0015]]・[[0032]]）を検証する。
   - **純粋核の DRT（G2）**：ゲートウェイ側の「候補スナップショット構築・応答検証・失敗分類・`failureMode` 適用」を外界作用のない純粋関数として切り出し、[[0003]] に従い Lean 4 モデルとの DRT でテナント越境・候補外 ID・`Shed` 上書き防止の不変条件を照合する。

## 根拠（調査結果・出典）

### 内部不変条件（コードベース根拠）

- **外界作用の `core/sim` 隔離と AST 強制**：`core/boundaries_test.go:1009-1039`（`TestCoreRoutesExternalEffectsThroughSimInterfaces`）は、`core/` 本番コードが認可済みアダプタ外で実時計・実ソケット・乱数を直接呼ぶことを CI で禁止している。`core/sim/interfaces.go:19-44` の `Clock` / `WithTimeout` と `core/sim/interfaces.go:201-205` の `Net`、および `core/sim/queue.go:64-66` の浮動小数点を用いない整数ミリ秒 `(atMs, seq)` イベントキューに合わせるため、Endpoint Picker のタイムアウトは `sim.WithTimeout`、プロセス外通信は `sim.Net`、負荷メトリクスは整数／固定小数点に統一する必要がある。
- **テナント最上位隔離と fail-closed 主体検証**：[[0006]]・[[0010]]・[[0022]] が定める `/t/<tenant>/` 境界および [[0033]]（`core/netpol/netpol.go:15-20` のテナント既定拒否）に加え、[[0093]] の `core/identity/identity.go:105-120` と `core/identity/identity.go:271-283` はワークロード SPIFFE ID に対し `CheckTenant` で異テナント主体を `ErrTenantMismatch` により fail-closed 拒否する。Picker の入力限定・接続主体検査・出力ホワイトリスト検証の 3 重防壁は、この多層防御を L7 ルーティング境界へそのまま延長したものである。
- **ワイヤ形式と検証オラクルの一貫性**：[[0012]] は HTTP/2 上の LKAL-JSON と G2 でのタグなし決定論的 LKAL-CBOR を標準ワイヤ形式と定め、[[0041]] は Kubernetes 参照実装との比較を `EQUIV` / `DIVERGE-SPEC` の二分類で機械判定する枠組みを確立している。

### 一次資料（先行事例の調査とクリーンルーム境界）

以下の一次資料は、L7 推論ルーティングにおける拡張点分離・障害モード・メタデータ契約の先行設計を確認し、G2 差分オラクルの基準を定めるために参照した。Nayutar の契約本体は上記内部不変条件からクリーンルームで設計しており、Kubernetes KRM や Envoy 固有実装へ中核を依存させない。

1. **Gateway API Inference Extension（`InferencePool`・EPP・`ext_proc`・`failureMode`）**
   - 確認事項：`InferencePool` が `HTTPRoute` のバックエンドとなり `selector`・`targetPorts`・`endpointPickerRef`（`failureMode`: `FailOpen` / `FailClose`）を定義すること、EPP が Envoy の双方向 gRPC ストリーム `ext_proc` 経由で通信し、プロキシから `x-gateway-destination-endpoint-subset` で候補部分集合を限定できること、EPP が `x-gateway-destination-endpoint` ヘッダおよび `dynamic_metadata` の一致ペアと任意の単一フォールバック `x-gateway-destination-endpoint-fallback` で宛先を返すこと、準備完了エンドポイント不在時に `503`・負荷制限時に `429` を返すこと。
   - 検索記録 1：query=`site:gateway-api-inference-extension.sigs.k8s.io InferencePool endpointPickerRef failureMode FailOpen FailClose` / domain=`gateway-api-inference-extension.sigs.k8s.io` / citation（正規 URL 未確認 — `search_web` がリダイレクトのみ返却）:
     - Gateway API Inference Extension — `InferencePool` API Specification / Architecture（`gateway-api-inference-extension.sigs.k8s.io`）
   - 検索記録 2：query=`site:gateway-api-inference-extension.sigs.k8s.io x-gateway-destination-endpoint dynamic_metadata fallback subset` / domain=`gateway-api-inference-extension.sigs.k8s.io` / citation（正規 URL 未確認 — `search_web` がリダイレクトのみ返却）:
     - Gateway API Inference Extension — Endpoint Picker Protocol Specification（`gateway-api-inference-extension.sigs.k8s.io`）
   - 検索記録 3：query=`site:github.com/kubernetes-sigs/gateway-api-inference-extension x-gateway-destination-endpoint-fallback 503 429` / domain=`github.com/kubernetes-sigs/gateway-api-inference-extension` / citation（正規 URL 未確認 — `search_web` がリダイレクトのみ返却）:
     - `kubernetes-sigs/gateway-api-inference-extension` — Endpoint Picker Protocol (Proposal 004) / Implementer Guides（`github.com/kubernetes-sigs/gateway-api-inference-extension`）

2. **Envoy External Processing（`ext_proc`）**
   - 確認事項：`envoy.extensions.filters.http.ext_proc.v3.ExternalProcessor` が双方向 gRPC ストリームで `ProcessingRequest` / `ProcessingResponse` を交換し、フェーズ別の `ProcessingMode`、メッセージ単位のタイムアウト `message_timeout`（`message_timeouts` 統計）、および障害時の `failure_mode_allow`（`true` で fail-open・`failure_mode_allowed` 統計、`false` で fail-closed）を持つこと。
   - 検索記録 4：query=`site:envoyproxy.io "message_timeouts" "failure_mode_allowed" External Processing ext_proc` / domain=`envoyproxy.io` / citation（正規 URL 未確認 — `search_web` がリダイレクトのみ返却）:
     - Envoy Proxy Documentation — External Processing (`ext_proc`) HTTP Filter & Statistics（`envoyproxy.io`）
   - 検索記録 5：query=`site:envoyproxy.io ExternalProcessor message_timeout failure_mode_allow dynamic_metadata ProcessingRequest` / domain=`envoyproxy.io` / citation（正規 URL 未確認 — `search_web` がリダイレクトのみ返却）:
     - Envoy Proxy API Reference — `envoy.extensions.filters.http.ext_proc.v3.ExternalProcessor`（`envoyproxy.io`）

3. **Kubernetes Gateway API（クロスネームスペース `backendRef` と `ReferenceGrant`）**
   - 確認事項：`HTTPRoute` から別 Namespace のバックエンドを参照するには対象 Namespace 側に `ReferenceGrant` が必要であること。Nayutar は namespace ではなくテナントを隔離単位とするため（[[0006]]）、越境エンドポイント選択を `DIVERGE-SPEC` として明示的に拒否する根拠となる。
   - 検索記録 6：query=`site:gateway-api.sigs.k8s.io HTTPRoute backendRef ReferenceGrant cross-namespace` / domain=`gateway-api.sigs.k8s.io` / citation（正規 URL 未確認 — `search_web` がリダイレクトのみ返却）:
     - Kubernetes Gateway API — `ReferenceGrant` & Cross-Namespace `HTTPRoute` `backendRef`（`gateway-api.sigs.k8s.io`）

## 検討した代替案

1. **Envoy `ext_proc`（gRPC/protobuf 双方向ストリーム）を唯一の直接契約とする案**
   - **不採用理由**：ゲートウェイ中核へ Envoy 固有のフィルタ意味論（HTTP ヘッダと `dynamic_metadata` への二重書き込み、`envoy.lb` 名前空間、gRPC/protobuf ランタイム）を持ち込むことになり、[[0001]] 前提 5（既存実装の複雑さを引き受けない）および [[0012]]（HTTP/2 LKAL-JSON / CBOR）と衝突する。また単純な組み込み Picker まで常時 IPC 直列化を強いられ、`clustersim` 単一シード決定論の維持コストが跳ね上がる。
2. **インプロセス Go インターフェースのみとし、プロセス外プロトコルを一切設けない案**
   - **不採用理由**：GPU 推論サーバの KV-cache や LoRA 配置を追跡する高度な Picker は Python/C++ や独立デプロイの外部サービスとして進化する可能性が高く、ゲートウェイバイナリの再ビルドなしに差し替えられない。また外部ロジックのメモリ膨張・クラッシュからゲートウェイ本体をプロセス隔離できない。
3. **戻り値を単一エンドポイントのみ（フォールバック列なし）とする案**
   - **不採用理由**：一次候補の接続瞬断・リセットのたびに Picker へ再問い合わせが必要となり、遅延増幅とタイムアウト連鎖を招く。実際、Gateway API Inference Extension でも単一指定の制約を補うために `x-gateway-destination-endpoint-fallback` が追加されている。有界な順序付きリストに一般化すれば、単一指定（長さ 1）と `primary + fallback`（長さ 2）の双方を無理なく表現できる。
4. **Picker にクラスタ全体のエンドポイントや `ReferenceGrant` 相当のクロステナント候補を渡す案**
   - **不採用理由**：[[0006]]・[[0010]]・[[0033]]・[[0093]] が守るテナント最上位隔離を L7 で破る。Picker のバグや侵害が即座に他テナントのトポロジ漏洩・越境ルーティングにつながるため、テナント横断の公開経路は将来の Export / `Binding` 契約で明示的に扱うべきであり、Endpoint Picker には一切持ち込まない。
5. **障害時の既定挙動を `failOpen` とする案**
   - **不採用理由**：KV-cache 局所性・読み込み済みアダプタ・負荷制限に依存するワークロードでは、Picker 障害時の無条件フォールバックが未配置ノードへの誤転送やカスケード過負荷を引き起こす。安全側（`failClosed`）を既定とし、可用性優先のサービスだけが明示的に `failOpen` を選ぶ設計が妥当である。

## 影響とトレードオフ

- **得るもの**：G2 の L7 ゲートウェイ実装に着手する前に、インプロセス高速経路とプロセス外隔離経路の両立、テナント越境を構造的に不可能にする 3 重防壁、`503`/`429`/`failClosed`/`failOpen` の厳密な境界、および `core/sim` 決定論と Gateway API Inference Extension 差分オラクルによる機械検証経路を揃えられる。
- **失うもの**：単一プロトコル（`ext_proc` のみ、または Go インターフェースのみ）と比べて、インプロセス契約に加えて `sim.Net` 上のプロセス外アダプタおよび任意の `ext_proc` 変換アダプタを保守する設計・試験コストが増える。また、プロセス外 Picker にクラスタ横断の共有キャッシュを持たせる運用は既定でできなくなる。
- **引き受けるリスク**：プロセス外 Picker が外部から独自にバックエンドメトリクスを収集する構成を採る場合、ゲートウェイが渡す `candidates` スナップショットとの間に一時的な鮮度ずれ（stale view）が生じ得る。また、ゲートウェイがリクエストボディからプレフィックスハッシュ等を抽出する設定を有効化した場合、バッファリングによるメモリ負荷と TTFT（Time To First Token）悪化のリスクがある（G2 で上限バイト数と実測基準を定める）。
- **今後の検証ゲート**：
  - **G0〜G1**：本 ADR に関する実装・スキーマ追加・依存追加は一切行わない（現行の G0〜G1 スコープを変更しない）。
  - **G2**：(1) ゲートウェイ側の候補構築・応答検証・失敗分類を純粋核として実装し、Lean 4 モデルとの DRT でテナント越境・候補外 ID・`Shed` 上書きの拒否を証明／検査する。(2) `core/sim`（`sim.Clock`・`sim.MemNet`・`sim.Queue`）上で同一シード 100 回実行の `TraceHash()` 完全一致と、遅延・タイムアウト・接続断注入下の `failClosed` / `failOpen` 挙動を検証する。(3) Kubernetes Gateway API Inference Extension を用いた `EQUIV` / `DIVERGE-SPEC` 差分オラクルを実行する。(4) `ext_proc` 互換アダプタと標準 LKAL-JSON/CBOR アダプタの性能・保守負担を実測し、必要なら後続 ADR で契約を改定する。
- **未確認事項**：
  - 本 ADR の一次資料確認は `search_web` の要約経由で行っており、`search_web` が正規 URL ではなくリダイレクトのみを返したため、ページ本体の直接取得・正規 URL 確定は行っていない。このため以下の外部仕様の細部はすべて G2 差分オラクル構築時に実マニフェスト／proto／一次仕様原文で再確認する。
    - Gateway API Inference Extension（`gateway-api-inference-extension.sigs.k8s.io`・`github.com/kubernetes-sigs/gateway-api-inference-extension`）：`InferencePool` CRD の厳密版数および `selector`・`targetPorts`・`endpointPickerRef.failureMode` 対 `endpointPickerFailureMode`（`FailOpen` / `FailClose`）のフィールド定義、ならびに Endpoint Picker Protocol の `x-gateway-destination-endpoint-subset`・`x-gateway-destination-endpoint`（HTTP ヘッダと `dynamic_metadata` の一致要件）・`x-gateway-destination-endpoint-fallback`・`503` / `429` 応答契約の原文。
    - Envoy External Processing（`envoyproxy.io`）：`envoy.extensions.filters.http.ext_proc.v3.ExternalProcessor` の `ProcessingRequest` / `ProcessingResponse`・`ProcessingMode`・`message_timeout`（`message_timeouts` 統計）・`failure_mode_allow`（`failure_mode_allowed` 統計）・`dynamic_metadata` 対 `typed_dynamic_metadata` の具体フィールド要件の原文。
    - Kubernetes Gateway API（`gateway-api.sigs.k8s.io`）：クロスネームスペース `HTTPRoute` `backendRef` に対する対象 Namespace 側 `ReferenceGrant` 要件の原文。
  - 1 リクエストあたりの Picker 判定タイムアウト既定値、フォールバック候補リストの上限 `K`、リクエストボディ抽出の最大バイト数、メトリクス鮮度切れ閾値、および L7 ゲートウェイ／エンドポイントプール資源の具体 LKAL スキーマは未計測・未定であり、G2 の実現 ADR で定める。
  - G0〜G1 時点では本契約に対応するコードおよびテストは未実装である。

## 関連ADR

- [[0080]]：G2 L7 ゲートウェイにプラガブルな Endpoint Picker 拡張点を分離する上位方針（本 ADR が契約を具体化する元決定、`depends-on` 対象）。
- [[0001]]：動かさない前提（YAML を人間面に置かない、既存実装のつらさを引き受けない、機械判定オラクルを中心に据える、検証ゲート単位で進める）。
- [[0003]]：純粋核を Lean 4 モデルとの DRT および Kubernetes 外部差分オラクルで検証する方針。
- [[0006]]・[[0022]]：テナント最上位キー空間 `/t/<tenant>/` と厳格なテナント識別子文法。
- [[0010]]：`Ref` のテナント内閉じ込めと越境参照拒否。
- [[0012]]：HTTP/2 上の LKAL-JSON と G2 からのタグなし決定論的 LKAL-CBOR ワイヤ形式。
- [[0015]]・[[0032]]：`core/sim` の 4 インターフェース（`Clock`・`Net`・`Disk`・`Rand`）と整数ミリ秒の決定論的イベントキュー `sim.Queue`。
- [[0033]]：テナント単位の既定拒否ネットワークポリシー。
- [[0041]]：Kubernetes 差分オラクルの `EQUIV` / `DIVERGE-SPEC` 二分類ハーネス。
- [[0093]]：ワークロード SPIFFE ID 形式と `CheckTenant` による fail-closed テナント照合（提案中）。


