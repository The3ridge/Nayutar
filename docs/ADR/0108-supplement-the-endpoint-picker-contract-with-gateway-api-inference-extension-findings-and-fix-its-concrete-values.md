---
title: Gateway API Inference Extension の調査結果で ADR 0099 の Endpoint Picker 契約を補完し、G2 向けの具体値・アダプタ写像・差分オラクル・LKAL スキーマ草案を確定する
status: proposed
date: 2026-12-08
depends-on: ["0032", "0041", "0080", "0093", "0095", "0099"]
---

# 0108: Gateway API Inference Extension の調査結果で ADR 0099 の Endpoint Picker 契約を補完し、G2 向けの具体値・アダプタ写像・差分オラクル・LKAL スキーマ草案を確定する

## コンテキスト

[[0099]]（`proposed`）は、G2 の L7 ゲートウェイにおけるプラガブルな Endpoint Picker 拡張点の契約境界を 6 点で定めた一方、フォールバック候補リストの上限 `K`、1 呼び出しあたりの判定タイムアウト、LKAL スキーマ、Go パッケージ配置、ならびに外部仕様原文に依存する細部の確定を後続 ADR へ委ねていた。

その後、2026-12-08 時点で Kubernetes Gateway API Inference Extension（GAIE、`kubernetes-sigs/gateway-api-inference-extension`）および Envoy（`ext_proc`・`override_host`）の一次資料を再調査した結果、以下の事実が確認された。

- **上流版と API 範囲の変化**：GAIE の最新確認リリースは **`v1.6.2`**（2026-09-17 公開、**`v1.6.0`** 以降で `InferencePool` の `spec.endpointPickerRef` が任意化）である。他方、GAIE 本流からの移管先は `llm-d` エコシステム内の 2 リポジトリに分離されている。`InferenceObjective` および `InferenceModelRewrite`（旧 `InferenceModel` 系統を含む上位推論ポリシー API）と本格的な EPP スコアラー群（プール内 Pod 選定）は **`llm-d/llm-d-router`**（旧 `llm-d-inference-scheduler`、`llm-d.ai` API グループ、Apache-2.0）へ、Body-Based Routing（BBR）およびリクエスト／レスポンスのペイロード処理（`x-gateway-model-name` 抽出等）は **`llm-d/llm-d-inference-payload-processor`**（IPP、Apache-2.0）へ移管された。GAIE 本流が保持するのは `InferencePool` API（正準 API グループ **`inference.networking.k8s.io/v1`**、旧 `inference.networking.x-k8s.io/v1alpha2` から昇格・改名）、コンフォーマンス用軽量実装 `lwepp`、および `conformance/` スイートである。
- **プロトコル未規定事項と Envoy 実装との差異**：GAIE Endpoint Picker Protocol は、リスト長の上限 `K`、1 呼び出しあたりのタイムアウト、`429` 応答の `Retry-After` をいずれも規定していない。また、Envoy `override_host` はリスト長の上限を持たず、有効な一致ホストが得られない場合に `fallback_policy`（Round Robin 等）へ縮退する。さらに Envoy `ext_proc` の `failure_mode_allow: false` は、応答ヘッダ送信前の既定ローカル応答として **`message_timeout` 超過のタイムアウト時に HTTP `504 Gateway Timeout`**（Envoy v1.31.0 以降）、ストリーム確立失敗・途中切断・不正応答メッセージなどそれ以外の障害時に **HTTP `500 Internal Server Error`** を返し（応答ヘッダ送信後はストリームリセット）、Envoy **v1.36.0** 以降は `status_on_error` によりこの返却ステータスを変更できる。また **`message_timeout` は観測モードおよびボディ送信モード `FULL_DUPLEX_STREAMED`（および `GRPC`）では適用されない**。`failure_mode_allow: true` では不正応答メッセージもバイパスする。これらは [[0099]] が定めた「候補外 ID・プロトコル違反の常時 fail-closed（`503`）」および「`.failClosed` の `503` 応答」と食い違う。
- **位置づけと G0〜G1 非実装の維持**：本 ADR は [[0099]] の主要な未確定パラメータと写像規約の値を固定することに限定する。L7 ゲートウェイおよび Endpoint Picker の実現自体は後続の eBPF/L7 データプレーン系統（[[0080]]）に属し、**G0〜G1 では関連コード・スキーマファイル・依存関係を一切実装しない**。

## 決定

> **ステータス注記**：本 ADR は [[0099]] を補完して設計値・写像規約・差分オラクル方針のみを確定するものであり、実装を伴わない。L7 ゲートウェイおよび Endpoint Picker の実現は後続の eBPF/L7 作業（[[0080]] 系統）に属し、G0〜G1 ではコード・スキーマ・依存を追加しない。

[[0099]] を調査結果で補完し、後続の [[0080]] 系統（G2 実装）の前提となる具体値・写像規約・差分オラクル方針・LKAL v0.3 スキーマ草案および Go パッケージ配置を、以下の 8 点で定める。

### 1. ADR 0099 の条項別整理（維持・拡張・置換）

[[0099]] は `proposed` 状態のため、本 ADR は `supersedes` ではなく `depends-on` により [[0099]] を部分改定・補完する（[[0091]] の流儀に倣う）。各決定条項の扱いを次の表のとおり確定する。

| [[0099]] の条項 | 扱い | 本 ADR での確定内容 |
| --- | --- | --- |
| 決定 1（プロセス境界：インプロセス正準＋`sim.Net` 標準アダプタ＋任意 `ext_proc` 外側アダプタ） | **維持＋拡張** | 正準契約と中核非依存を維持し、任意 `ext_proc` アダプタの厳密なヘッダ／`dynamic_metadata` 写像規約を決定 5 で確定する。 |
| 決定 2（入力：単一テナント限定・整数／固定小数点スナップショット・ボディ既定無効） | **維持＋拡張** | 単一テナント限定・整数メトリクス・許可リスト・ボディ既定無効を維持した上で（[[0099]] 自体に `InferenceModel` / `InferenceObjective` への依存はない）、GAIE 側の移管を踏まえて `RequestContext` をコア属性と任意推論ヒント `Hints` の 2 層へ構造分離する（決定 7）。許可リストの禁止ヘッダ検査は G2 の `SpecValidator` で強制する（決定 8）。 |
| 決定 3（戻り値：`Select` / `Reject(503/429)` 直和型・プロトコル違反分類） | **維持＋拡張** | 直和型とプロトコル違反分類を維持し、フォールバックリスト上限 `K`（決定 2）および `RetryAfterMs` の意味論・有無区別・上限（決定 4）を確定する。 |
| 決定 4（`sim.Clock` 駆動タイムアウト・`.failClosed` 既定・例外なき fail-closed） | **維持＋拡張** | タイムアウト既定値・許容範囲を決定 3 で確定する。 |
| 決定 5（3 重のテナント隔離防壁） | **維持** | 入力限定・SPIFFE ID `CheckTenant`（[[0093]]、`accepted` として確定済み）・出力ホワイトリスト検証をそのまま維持する。 |
| 決定 6（3 層検証：GAIE 差分オラクル・`core/sim`・Lean DRT） | **置換＋拡張** | `FailClose` 時の HTTP ステータス照合をストリーム障害（Envoy `500` 対 Nayutar `503`）とタイムアウト（Envoy v1.31.0+ `504` 対 Nayutar `503`）へ分離し、未知ホスト処理（Envoy スキップ対 Nayutar 常時 `503`）と併せて `DIVERGE-SPEC` へ明示分類する。また `FailOpen` 下の不正応答バイパス差（Envoy バイパス対 Nayutar `503`）を明記し、上流 `v1.6.2` の `lwepp` コンフォーマンス再利用と負荷スコアラー検証の分離を決定 5・6 で確定する。 |

### 2. フォールバック候補リスト上限 `K`

- 戻り値 `Select` の候補 ID リスト `[primary, fallback_1, ...]` の長さ上限 `K`（一次候補を含む総件数）について、GAIE・Envoy のいずれも数値上限を規定していないため、**Nayutar 独自の設計値**としてプール／ルート設定の **既定値を `K = 2`**（一次 1 件＋フォールバック 1 件）、**許容範囲を `1 <= K <= 4`** と定める。
- `K = 2` を既定とする理由は、一次候補の接続瞬断時に Picker へ再問い合わせせず 1 段だけ縮退できる最小値だからである（**Nayutar 独自の設計根拠**；`x-gateway-destination-endpoint-fallback` は GAIE `v0.3.0` 時代の旧キーであり後続版では `x-gateway-destination-endpoint` のカンマ区切りリスト形式へ置換されたため、`K = 2` の根拠にはしない）。
- 上界を `4` に制限する理由は、ゲートウェイ側の重複検査・ホワイトリスト照合・接続再試行の最悪コストを小さな定数に閉じ込め、長大なリストによるテールレイテンシ増幅と再試行嵐を防ぐためである（**Nayutar 独自の設計上界**；Envoy `override_host` 自体はカンマ区切り複数ホスト形式 `IP:Port,IP:Port,...` にリスト長の上限を設けていない）。
- Picker が設定値 `K` を超える長さのリスト、空リスト、または重複 ID を返した場合、先頭 `K` 件への切り詰めは一切行わず、[[0099]] 決定 3 に従い **プロトコル違反（常時 fail-closed、`503`）** として拒否する。

### 3. 1 呼び出しあたり Picker 判定タイムアウト（`sim.Clock` 駆動）

- ゲートウェイがすべての Picker 呼び出しへ `sim.WithTimeout(ctx, clock, timeout)`（[[0032]] の整数ミリ秒 `sim.Clock`）で課す判定タイムアウト `timeoutMs` は、**既定値 `200` ms**、**許容範囲 `10 <= timeoutMs <= 5000`（整数ミリ秒）** と定める。
- 既定値 `200` ms は Envoy `ext_proc` の `message_timeout` 既定値（`200ms`）に揃え、G2 の差分オラクルおよび性能計測における基準線を一致させる。なお Envoy `ext_proc` の `message_timeout` は観測モードおよびボディ送信モード `FULL_DUPLEX_STREAMED`（および `GRPC`）では適用されないが、Nayutar の `timeoutMs` はすべての Picker 呼び出しへ無条件に適用する（**Nayutar 独自の契約**）。
- 下限 `10` ms・上限 `5000` ms は **Nayutar 独自の境界値**であり、下限は誤設定による `0` ms 即時タイムアウトや微細ジッタでの誤発火を防ぎ、上限はハングした外部 Picker が接続スロットと推論 TTFT（Time To First Token）予算を無制限に占有する事態を防ぐ。
- リクエストボディからの構造化ヒント抽出（オプトイン）を有効化した場合も、Picker 判定自体のタイムアウトは同じ `10..5000` ms の範囲内に収め、ボディ読み込みの待機・バイト数上限とは分離して管理する。

### 4. `Reject(Shed)`（HTTP `429`）における `RetryAfterMs` の意味論

- GAIE Endpoint Picker Protocol は `Retry-After` ヘッダを規定していないため、`Reject(Shed)` の `RetryAfterMs`（`int64` ミリ秒）および上限 `300000` ms（300 秒）は **Nayutar 固有の任意拡張・設計値** として位置づける。
- ヘッダ未付与（不在）と明示的な `Retry-After: 0` を単一の `0` へ混同しないため、契約型は指定の有無を明示的に分離する（Go では `HasRetryAfter bool` と `RetryAfterMs int64` の組または `*int64` の任意型、Lean モデルでは `Option` 型）。指定時の契約値域は **`0 <= RetryAfterMs <= 300000`**（最大 300 秒）とし、次の規則で HTTP 応答へ写像する。
  - **未指定**（`HasRetryAfter == false` / `nil`）：HTTP `429 Too Many Requests` を返し、**`Retry-After` ヘッダを付与しない**（GAIE の素の `429` と同一）。なお `HasRetryAfter == false` かつ `RetryAfterMs != 0` の不整合表現はプロトコル違反（常時 fail-closed、`503`）とする。
  - **明示指定 `RetryAfterMs == 0`**（`HasRetryAfter == true`）：HTTP `429 Too Many Requests` に加え、RFC 9110 §10.2.3 の妥当な `delay-seconds` として **`Retry-After: 0`** を付与し、未指定と区別する。
  - **明示指定 `1 <= RetryAfterMs <= 300000`**（`HasRetryAfter == true`）：HTTP `429 Too Many Requests` に加え、RFC 9110 §10.2.3 の非負整数秒（`delay-seconds`、`1*DIGIT`）へ切り上げた **`Retry-After: <(RetryAfterMs + 999) / 1000>`**（最小 `1`、最大 `300`）を付与する。
  - **範囲外**（`RetryAfterMs < 0` または `RetryAfterMs > 300000`）：黙ってクランプせず、契約逸脱として **プロトコル違反（常時 fail-closed、`503`）** として扱う。
- 任意 `ext_proc` アダプタが外部 EPP から `ImmediateResponse(429)` を受け取った場合、`Retry-After` ヘッダが存在しなければ未指定（`HasRetryAfter = false`）とし、非負整数秒（`0..300`、`1*DIGIT`）が 1 件だけ指定されていれば `HasRetryAfter = true`・`RetryAfterMs = seconds * 1000` へ変換する（`Retry-After: 0` は `HasRetryAfter = true, RetryAfterMs = 0` として保持する）。ヘッダ重複・空値・負数・`300` 超・非整数形式（HTTP-date 等）はプロトコル違反とする。

### 5. 任意 `ext_proc` 変換アダプタの写像規約と意図的乖離（`DIVERGE-SPEC`）

G2 で任意の外側境界として置く `ext_proc` 変換アダプタは、次の厳密な変換規則を強制する。

1. **ゲートウェイ → 外部 EPP（`ProcessingRequest`）**
   - 対象テナント `T` の `candidates` が空のときは外部 EPP を呼ばず、即座に `Reject(NoHealthyEndpoint)`（`503`）を返す。
   - 非空の `candidates` をエンドポイント ID 昇順の `IP:Port` 文字列列へ変換し、`ProcessingRequest.metadata_context.filter_metadata` の名前空間 **`envoy.lb.subset_hint`**（GAIE `pkg/epp/metadata` の `SubsetFilterNamespace`）、キー **`x-gateway-destination-endpoint-subset`**（`SubsetFilterKey`）に **文字列配列（`ListValue` of strings）** として **常に明示送出する**（全プール暗黙公開を行わない）。
   - `RequestContext` の許可リスト通過済みヘッダのみを `RequestHeaders` へ転写し、推論ヒントにモデル名がある場合は `x-gateway-model-name` ヘッダとして渡す。
2. **外部 EPP → ゲートウェイ（`ProcessingResponse`）**
   - 宛先選定応答では、HTTP ヘッダ `x-gateway-destination-endpoint` と `dynamic_metadata` の `envoy.lb` 名前空間キー `x-gateway-destination-endpoint` の **いずれか一方が存在すればその値を受理し、双方とも欠落している場合、または双方が存在して文字列として不一致の場合に限りプロトコル違反（常時 fail-closed、`503`）として拒否する**。
     - **帰属の明示**：GAIE の Implementer Guide（`site-src/guides/implementers.md`）は EPP に対してヘッダと `dynamic_metadata` の双方送出と一致を要求しているが、プロキシ側が「片方のみの送出を受理し、双方存在時の不一致のみ拒否する」規則自体は一次資料では確認されなかった。したがって、この受理規則は **GAIE の仕様事実ではなく Nayutar 独自のアダプタ設計決定** として採用する（Envoy `override_host` の `override_host_sources` 互換の単一ソース EPP を受け入れつつ、矛盾応答に対しては fail-closed を保つため）。
   - **Nayutar 独自のアダプタ規則（展開・検証・後方互換）**：一次宛先値がカンマ区切りリスト（`IP:Port,IP:Port,...`）であれば順に展開し、さらに `envoy.lb` 内に GAIE `v0.3.0` 互換の旧キー `x-gateway-destination-endpoint-fallback` が存在すれば末尾へ連結する。展開後の全要素について、構文妥当性・重複なし・長さ `1..K`・当該呼び出しの `candidates`（テナント `T` 限定集合）との完全一致を検証し、1 件でも候補外ホストが含まれれば **即座にプロトコル違反（常時 fail-closed、`503`）** として拒否し監査ログへ記録する。
   - `ImmediateResponse` は `503` を `Reject(NoHealthyEndpoint)`、`429` を `Reject(Shed)` に写像し、その他のステータスコードはプロトコル違反とする。
3. **意図的乖離（[[0041]] `DIVERGE-SPEC` シナリオ 4 件として機械検証）**
   - **未知・候補外ホスト返却**：Envoy `override_host` は未知・無効・候補外ホストをスキップして `fallback_policy`（Round Robin 等）へフォールバックするが、Nayutar は `failureMode = .failOpen` を含め **常に `503` で fail-closed 拒否する**。これを `DIVERGE-SPEC` シナリオとして両系の期待値を独立検証する。なお、Envoy `ext_proc` の `failure_mode_allow: true` はストリーム障害だけでなく不正応答メッセージもバイパスするが、Nayutar の `.failOpen` はプロトコル違反に対して常に `503` を維持する（G2 ではこの不正応答バイパス差も併せて検証する）。
   - **`FailClose`（ストリーム障害）時の HTTP ステータス**：ストリーム確立失敗・途中切断・不正応答メッセージ時（応答ヘッダ送信前）の fail-closed 応答は、Envoy `ext_proc`（`failure_mode_allow: false`、`status_on_error` 未上書きの既定値）が **`500 Internal Server Error`**、Nayutar（`.failClosed`）が **`503 Service Unavailable`** である（応答ヘッダ送信後は Envoy もストリームリセット。Envoy v1.36.0 以降は `status_on_error` で既定コードを変更できるため、差分オラクルでは `status_on_error` 未指定の既定設定で固定する）。
   - **`FailClose`（タイムアウト）時の HTTP ステータス**：`message_timeout` 超過時（応答ヘッダ送信前、かつ `message_timeout` が有効な非 `FULL_DUPLEX_STREAMED` モード・`status_on_error` 未上書きの既定設定）の fail-closed 応答は、Envoy **v1.31.0** 以降（`ext_proc.cc` `onMessageTimeout` / `envoy.reloadable_features.ext_proc_timeout_error`）が **`504 Gateway Timeout`**、Nayutar（`.failClosed`）が **`503 Service Unavailable`** である（Envoy は `FULL_DUPLEX_STREAMED` モードで `message_timeout` を適用しないが、Nayutar は全モードで `timeoutMs` を強制する）。上記 2 件の `FailClose` 差異をいずれも `DIVERGE-SPEC` へ分離分類し、[[0099]] 決定 6 の `EQUIV` 分類を改定する。
   - **越境バックエンド参照**：[[0099]] 決定 6 と同じく、Kubernetes `ReferenceGrant` による Namespace 越境参照の許可と Nayutar の常時拒否を `DIVERGE-SPEC` として維持する。

### 6. G2 外部差分オラクルにおける上流コンフォーマンス（`lwepp`）の再利用と版固定

- **基準版の固定（2026-12-08 調査時点）**：G2 差分オラクルが対象とする上流版を **`kubernetes-sigs/gateway-api-inference-extension` `v1.6.2`**、参照軽量 EPP イメージを **`registry.k8s.io/gateway-api-inference-extension/lwepp:v1.6.2`** に固定する（G2 でオラクルハーネスを構築する際、[[0041]]・[[0086]] と同様にマニフェスト SHA-256 とイメージダイジェストを固定する）。
- **上流コンフォーマンススイートの再利用**：上流 `conformance/`・`conformance/tests/` が用いる `lwepp` と決定論ステアリングヘッダ **`test-epp-endpoint-selection`**（カンマ区切り対象エンドポイント列；`"IP"`・`"IP:port"` および IPv6 の括弧なし `fd00::1`／括弧付き `[fd00::1]:3002` を受理）を [[0041]] の `core/k8sdiff` 二分類ハーネスへ取り込む。なお **`x-conformance-request-id` は `v1.6.2` には存在せず、`x-gateway-model-name` も `v1.6.2/conformance/` には含まれない**ため、これらを `v1.6.2` コンフォーマンス前提には置かない。また `lwepp` は一致する Pod が存在しない場合にラウンドロビンへフォールバックするため、「未知／候補外ホスト返却」や不正応答を検証する `DIVERGE-SPEC` シナリオは素の `lwepp` 単体では再現できず、モック／障害注入 EPP を併用する。
  - **`EQUIV` シナリオ**：(a) `test-epp-endpoint-selection` による決定論的単一ホスト選択、(b) `x-gateway-destination-endpoint-subset` による部分集合限定、(c) `primary + fallback`（`K = 2`）の一次接続失敗時再試行、(d) 準備完了エンドポイント不在時の `503`、(e) 負荷制限時の `429`（`Retry-After` は Nayutar 任意拡張として別検証）、(f) `FailOpen`（EPP 不通時の健全バックエンド縮退、`EppUnAvailableFailOpen` 相当；ただし Envoy v1.35.0 以降では `FULL_DUPLEX_STREAMED` 下の `FailOpen` 制約により上流 CI で `-skip-tests EppUnAvailableFailOpen` として除外される事例があるため、G2 実行時は Envoy 版と `ProcessingMode` の前提を固定し、不正応答バイパスは `EQUIV` から除外する）。
  - **`DIVERGE-SPEC` シナリオ**：決定 5 の 4 件（未知／候補外ホスト返却［モック／障害注入 EPP を使用］、`FailClose` ストリーム障害の `500` 対 `503`、`FailClose` タイムアウトの `504` 対 `503`、越境参照拒否）。なお `FailOpen` 下の不正応答バイパス差（Envoy バイパス対 Nayutar `503`）もモック／障害注入 EPP で併せて検証する。
- **動的スコアラー検証の分離**：GAIE `v1.6.2` 本流は `lwepp` のみを同梱し、KV-cache・キュー長・LoRA スコアラーは `llm-d/llm-d-router` へ移管された。したがって動的負荷偏り・KV-cache 局所性の正しさは G2 の `core/sim` 決定論シミュレータと Lean DRT を主オラクルとし、`llm-d/llm-d-router` との外部差分試験を追加する場合は G2 で版を別途固定する後続 ADR を起票する。

### 7. `InferenceObjective` / `InferenceModelRewrite` 移管に伴うリクエスト属性契約の分離

- GAIE 本流から `InferenceObjective` / `InferenceModelRewrite`（旧 `InferenceModel` 系統を含む）が `llm-d/llm-d-router` へ移管された事実を受け、[[0099]] 決定 2 の `RequestContext` を次の 2 層へ分離し、上位 CRD の再編からゲートウェイ中核契約を独立させる。
  - **コア属性（必須・安定）**：`Tenant`（テナント識別子）、`Route`（ルート識別子）、`Method`、`Authority`、`Path`、および許可リスト通過済み `Headers`（キー小文字正規化・昇順）。
  - **推論向け任意ヒント（`Hints`、オプショナル・非結合）**：`Model`（文字列、`x-gateway-model-name` 相当）、`Adapter`（文字列）、`Criticality`（Nayutar 独自の有界整数ランク `0..100`）、`PrefixHashes`（固定長整数ハッシュ列 `[]uint64`、件数上限は G2 実現 ADR で確定）。
- ゲートウェイ中核は `InferenceObjective` や `InferenceModelRewrite` に相当する専用 CRD／リソース種別を前提にせず、`Hints` はルート設定で明示されたヘッダ抽出またはオプトインの有界ボディヒント抽出から生成される単なる値構造として扱う。

### 8. LKAL v0.3 スキーマ草案と Go パッケージ配置（いずれも G2 で実現）

- **G2 の Go パッケージ構成**（G0〜G1 では作成しない）：
  - `core/gateway/picker`：外界作用を持たない純粋契約核（`EndpointPicker` インターフェース、`RequestContext`、`CandidateEndpoint`、`PickDecision`、候補構築・応答検証・失敗分類・`RetryAfterMs` 変換の純粋関数、埋め込み LKAL v0.3 スキーマ）。`core/boundaries_test.go` の純粋規則を満たし、G2 で追加する Lean 4 モデル `spec/Nayutar/EndpointPicker.lean` と DRT で照合する。
  - `core/gateway/picker/lkalrpc`：`sim.Net`・`sim.Clock`（`sim.WithTimeout`）・`core/identity.CheckTenant`（[[0093]]）を用いる標準プロセス外 HTTP/2（LKAL-JSON / G2 CBOR）アダプタ。
  - `core/gateway/picker/extproc`：任意の Envoy `ext_proc` 変換アダプタ（外部互換・差分オラクル専用の最外殻とし、`core/gateway/picker` から逆依存させない）。
- **プール／ルート側 Picker 設定の LKAL v0.3 スキーマ草案（[[0095]] 準拠、G2 で資源スキーマへ組み込む）**：

```lkal
@lkal "0.1"

lkal-schema = "0.3"
id = "nayutar:net.nayutar/endpoint-picker-config/0.1"
version = "0.1.0"
doc = "Draft LKAL v0.3 schema fragment for G2 gateway pool/route endpoint picker settings."

def "body-hints" {
  type = .record
  field "enabled" {
    type = .bool
    default = false
  }
  field "maxBytes" {
    type = .int
    default = 65536
    min = 1024
    max = 1048576
  }
}

def "picker-config" {
  type = .record
  discriminator = "mode"
  field "mode" {
    type = .enum
    required = true
    values = [.builtin, .lkalrpc, .extproc]
  }
  field "failureMode" {
    type = .enum
    default = .failClosed
    values = [.failClosed, .failOpen]
  }
  field "maxCandidates" {
    type = .int
    default = 2
    min = 1
    max = 4
  }
  field "timeoutMs" {
    type = .int
    default = 200
    min = 10
    max = 5000
  }
  field "allowHeaders" {
    type = .list
    max-items = 32
    unique = true
    items {
      type = .string
      min-length = 1
      max-length = 64
      pattern = "[a-z0-9-]+"
    }
  }
  field "bodyHints" { use = &def/body-hints }
  variant "builtin" {
    field "policy" {
      type = .enum
      default = .leastQueue
      values = [.roundRobin, .leastQueue, .prefixAware]
    }
  }
  variant "lkalrpc" {
    field "unit" {
      type = .string
      required = true
      min-length = 1
      max-length = 63
      pattern = "[a-z0-9]([a-z0-9-]*[a-z0-9])?"
    }
    field "port" {
      type = .int
      required = true
      min = 1
      max = 65535
    }
  }
  variant "extproc" {
    field "unit" {
      type = .string
      required = true
      min-length = 1
      max-length = 63
      pattern = "[a-z0-9]([a-z0-9-]*[a-z0-9])?"
    }
    field "port" {
      type = .int
      required = true
      min = 1
      max = 65535
    }
  }
}
```

本スキーマ草案に関する設計注記および G2 実現時の制約は次のとおりである。

- **テナント内閉じ込め**：`lkalrpc` および `extproc` バリアントは参照先として同一テナント内の `unit` 名のみを受け付け、他テナント指定欄を持たないことで、スキーマ層でもテナント内閉じ込め（[[0006]]・[[0010]]・[[0093]]）を構造的に強制する。
- **`variant` 内 `.ref` の現行禁止（[[0095]]）**：現行の `CompileKindSchema`（`core/resource/schema.go:19,827`、`ErrVariantRefNotSupported`）は `variant` 内の `.ref` 宣言をコンパイル時に禁止しているため、上記 `variant "lkalrpc"`・`variant "extproc"` 内の `unit` 欄をそのまま `.ref` 型へ置き換えることはできない。G2 の完全な資源スキーマ確定時に `.ref` 参照検査を採用する場合は、`unit` 欄を `variant` 外へ持ち上げるか、[[0095]] を改定する後続 ADR を起票する。
- **`variant "lkalrpc"` のトランスポート範囲（[[0099]] 決定 1）**：本草案はまず同一テナント内 `unit`＋TCP `port`（`1..65535`）による mTLS TCP 接続を対象に固定した。[[0099]] 決定 1 が併せて許容する **Unix ドメインソケット** 接続は、G2 実現 ADR で別 `variant` または任意欄（ソケットパス指定等）として追加する。
- **`allowHeaders` の禁止ヘッダ検査と DoS 防止初期値**：`allowHeaders` のスキーマ制約は件数上限（`32`）・重複禁止・文字長（`1..64`）・文字種（`[a-z0-9-]+`）のみを検査し、`authorization`・`proxy-authorization`・`cookie`・`set-cookie` 等の秘匿ヘッダを除外しない。そのため G2 実装時は [[0099]] 決定 2（認証トークン等の非送出）に従い、`SpecValidator`（`(*KindSchema).WithSpecValidator`）で禁止ヘッダリストを必須強制する。また `allowHeaders` 上限および `bodyHints.maxBytes`（既定 `65536`、範囲 `1024..1048576`）は DoS 防止のための Nayutar 独自の初期値であり、[[0080]] 系統の実装時に実測値で確定する。

## 根拠（調査結果・出典）

### 内部不変条件

- **効果境界と整数ミリ秒決定論（[[0032]]）**：`core/sim` の `Clock` / `WithTimeout`・`Net`・`Queue` は浮動小数点を持たず整数ミリ秒で動作し、`core/boundaries_test.go` が認可外の実時計・実ソケット呼び出しを AST 検査で禁止している。このため `timeoutMs`（`10..5000` ms）と `RetryAfterMs`（`0..300000` ms）は整数ミリ秒で固定し、`sim.WithTimeout` へ直結させた。
- **テナント最上位隔離と fail-closed 主体検証（[[0006]]・[[0010]]・[[0093]]）**：`core/identity` の `CheckTenant` は異テナント・不正トラストドメインを fail-closed で拒否する。外部 Picker が候補外ホストを返した場合に Envoy のようにスキップして続行すると、テナント境界の異常や侵害兆候を黙殺することになるため、常時 fail-closed（`503`）と `DIVERGE-SPEC` への明示分離が必須である。
- **LKAL v0.3 スキーマによる宣言的制約強制（[[0095]]）**：`discriminator` / `variant`・数値範囲・列挙既定値・文字列パターンを LKAL v0.3 スキーマ側で強制することで、Go コード側の手書き重複検査を最小化できる。
- **外部差分オラクルの厳格な二分類（[[0041]]）**：仕様差をテスト除外で隠さず `DIVERGE-SPEC` として両系の期待結果を独立検証することで、Kubernetes/Envoy 側の挙動変化と Nayutar 側の回帰を同時に検知できる。

### 一次資料（2026-12-08 確認、クリーンルーム境界）

以下の一次資料は、先行仕様の正確な意味論を確認し、G2 差分オラクルと任意 `ext_proc` アダプタの基準を固定するために参照した。Nayutar の正準契約本体は上記内部不変条件からクリーンルームで設計しており、Kubernetes KRM や Envoy 実装へ中核を依存させない。

1. **Gateway API Inference Extension リリース（`v1.6.2`・`v1.6.1`・`v1.6.0` 確認）**
   - ライセンス：**Apache-2.0**（`kubernetes-sigs/gateway-api-inference-extension`）
   - 出典：`https://github.com/kubernetes-sigs/gateway-api-inference-extension/releases`
   - 確認事項：`v1.6.2`（**2026-09-17** 公開）で `conformance/resources/base.yaml` のイメージ参照を `registry.k8s.io/gateway-api-inference-extension/lwepp:v1.6.2` に修正（#3054）したこと、`lwepp` の `FULL_DUPLEX_STREAMED` 応答修正（#3028）と `ext_proc` のヘッダ先行応答／ストリーム順修正（#3033）が **`v1.6.1` 初出** として `v1.6.2` に包含されていること、ならびに **`v1.6.0` 以降** で `InferencePool`（正準 API グループ **`inference.networking.k8s.io/v1`**、旧 `inference.networking.x-k8s.io/v1alpha2` の `extensionRef` / `InferenceModel` から昇格・改名）の `spec.endpointPickerRef` が任意化されたこと。
2. **Gateway API Inference Extension Implementer Guide & Endpoint Picker Protocol**
   - ライセンス：**Apache-2.0**
   - 出典：`https://gateway-api-inference-extension.sigs.k8s.io/guides/implementers/`、`https://github.com/kubernetes-sigs/gateway-api-inference-extension`（`site-src/guides/implementers.md`）、および `https://pkg.go.dev/sigs.k8s.io/gateway-api-inference-extension`（`api/v1`・`pkg/lwepp`・`pkg/epp/metadata`）
   - 確認事項：EPP が Envoy `ext_proc` で接続し、プロキシから `ProcessingRequest.metadata_context.filter_metadata` の名前空間 **`envoy.lb.subset_hint`**・キー **`x-gateway-destination-endpoint-subset`** に文字列配列（`ListValue` of strings）で候補部分集合を渡せること、EPP が HTTP ヘッダ `x-gateway-destination-endpoint` と `dynamic_metadata`（`envoy.lb`）の双方で宛先を返すこと（`x-gateway-destination-endpoint-fallback` は `v0.3.0` 時代の旧キーであり後続版では `x-gateway-destination-endpoint` のカンマ区切りリスト形式へ移行）、準備未完了が `503`・負荷制限ドロップが `429` に写像されること、ならびにリスト長上限 `K`・1 呼び出しタイムアウト・`Retry-After` ヘッダがいずれも未規定であること（なお決定 5.2 の「ヘッダまたはメタデータの片方のみでも受理し、双方存在かつ不一致のみ拒否する」規則および `-fallback` 連結・`1..K` 検証規則はいずれも Nayutar 独自の設計決定として区別した）。
3. **Gateway API Inference Extension コンフォーマンススイートと `lwepp`・ヘッダ定数**
   - ライセンス：**Apache-2.0**
   - 出典：`https://github.com/kubernetes-sigs/gateway-api-inference-extension/tree/v1.6.2/conformance` および `https://pkg.go.dev/sigs.k8s.io/gateway-api-inference-extension/pkg/epp/scheduling/framework/plugins/test`
   - 確認事項：`conformance/`・`conformance/tests/` が `registry.k8s.io/gateway-api-inference-extension/lwepp:v1.6.2` を用い、`test-epp-endpoint-selection` リクエストヘッダによる決定論ステアリング（カンマ区切り列；`"IP"`・`"IP:port"` および IPv6 の `fd00::1` / `[fd00::1]:3002` を受理、一致 Pod 不在時はラウンドロビンへフォールバック）および `EppUnAvailableFailOpen` テストを含むこと。また **`x-conformance-request-id` は `v1.6.2` には存在せず、`x-gateway-model-name`（BBR/IPP 由来）も `v1.6.2/conformance/` には含まれない**こと。
4. **`InferenceObjective` / `InferenceModelRewrite`・EPP スコアラーおよびペイロード処理（BBR/IPP）の `llm-d` への移管**
   - ライセンス：いずれも **Apache-2.0**
   - 出典：
     - `https://github.com/llm-d/llm-d-router`（旧 `llm-d-inference-scheduler`、`llm-d.ai` API グループ、Apache-2.0）
     - `https://github.com/llm-d/llm-d-inference-payload-processor`（IPP、Apache-2.0）
   - 確認事項：`kubernetes-sigs/gateway-api-inference-extension` 本流からの移管先が 2 リポジトリに分かれており、`InferenceObjective`・`InferenceModelRewrite` および本格的な EPP スコアラー群（プール内 Pod 選定）は `llm-d/llm-d-router` へ、Body-Based Routing（BBR）およびリクエスト／レスポンスのペイロード処理（`x-gateway-model-name` 抽出等）は `llm-d/llm-d-inference-payload-processor` へ移管されたこと。
5. **Envoy `ExternalProcessor` (`ext_proc`) API リファレンス**
   - ライセンス：**Apache-2.0**（`envoyproxy/envoy`）
   - 出典：
     - HTTP フィルタ設定 proto（`envoy.extensions.filters.http.ext_proc.v3.ExternalProcessor`）：`https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/filters/http/ext_proc/v3/ext_proc.proto.html`
     - 双方向 gRPC サービス proto（`envoy.service.ext_proc.v3.ExternalProcessor`、`ProcessingRequest` / `ProcessingResponse` / `ImmediateResponse` を定義）：`https://www.envoyproxy.io/docs/envoy/latest/api-v3/service/ext_proc/v3/external_processor.proto.html`
     - 実装参照：`https://github.com/envoyproxy/envoy`（`source/extensions/filters/http/ext_proc/ext_proc.cc`、Envoy v1.31.0 リリース履歴）
   - 確認事項：`message_timeout` が同期 gRPC メッセージ 1 件ごとのタイムアウトで既定値 `200ms` であること（**ただし観測モードおよびボディ送信モード `FULL_DUPLEX_STREAMED`・`GRPC` ではタイムアウトが適用されない**）。`failure_mode_allow` の既定値 `false` では、応答ヘッダ送信前の既定ローカル応答として、Envoy **v1.31.0**（`envoy.reloadable_features.ext_proc_timeout_error`、`ext_proc.cc` `onMessageTimeout` → `"%s_per-message_timeout_exceeded"` → `Http::Code::GatewayTimeout`）以降、**`message_timeout` 超過が HTTP `504 Gateway Timeout`**、ストリーム確立失敗・途中切断・不正応答メッセージなどそれ以外の障害が **HTTP `500 Internal Server Error`** を返す（応答ヘッダ送信後はストリームリセット）。さらに Envoy **v1.36.0** 以降では **`status_on_error`**（`type.v3.HttpStatus`、`ext_proc.cc` の `status_on_error_`）により障害・タイムアウト時に返す HTTP ステータスを変更できる。`failure_mode_allow: true` では不正応答メッセージもバイパスすること、および Envoy v1.35.0 以降では `FULL_DUPLEX_STREAMED` 下の `FailOpen` 制約（`envoyproxy/envoy#39740`）により上流 CI で `-skip-tests EppUnAvailableFailOpen` とされる事例があること。また `ProcessingMode` によりヘッダ・ボディ・トレーラ各フェーズの処理方式（`NONE` / `BUFFERED` / `STREAMED` / `FULL_DUPLEX_STREAMED`）を指定でき、トレーラ送出および推論応答の SSE（Server-Sent Events）ストリーミングをバッファリングせず通すには応答ボディ `NONE` または `STREAMED` / `FULL_DUPLEX_STREAMED` の選択が必要であること（#3028・#3033 は `FULL_DUPLEX_STREAMED` 関連の修正）。
6. **Envoy `OverrideHost` Load Balancing Policy API リファレンス**
   - ライセンス：**Apache-2.0**（`envoyproxy/envoy`）
   - 出典：`https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/load_balancing_policies/override_host/v3/override_host.proto.html`
   - 確認事項：`override_host_sources` が `header`（`x-gateway-destination-endpoint`）および `metadata`（名前空間 `envoy.lb`）から単一 `IP:Port` またはカンマ区切りリスト `IP:Port,IP:Port,...` を優先順位付きで受け取り、有効・一致するホストが得られないときは `fallback_policy`（Round Robin 等）へフォールバックすること（リスト長上限の明示規定なし）。
7. **HTTP `Retry-After` ヘッダ構文（RFC 9110 §10.2.3）**
   - 仕様区分：**IETF 標準**（RFC 9110）
   - 出典：`https://datatracker.ietf.org/doc/html/rfc9110#section-10.2.3`
   - 確認事項：`Retry-After` の数値形式が非負整数秒 `delay-seconds = 1*DIGIT` であること（`RetryAfterMs` の上限 `300000` ms は Nayutar 独自の設計値）。

## 検討した代替案

1. **フォールバックリスト長 `K` を無制限にする案、または `K` 超過時に先頭 `K` 件へサイレント切り詰めする案**
   - **不採用理由**：無制限長は外部 Picker のバグや悪意ある応答でゲートウェイ側の検証・再試行ループを増幅させるため、有界性不変条件に反する。また `K` 超過時のサイレント切り詰めは「不正な応答を一部だけ採用する」ことになり、Picker の意図と乖離したまま契約違反を隠蔽するため設計上誤りである。`K = 2` 既定・`1..4` 許容・超過時プロトコル違反が最小かつ厳密である。
2. **未知・候補外ホスト返却時に Envoy `override_host` に合わせてスキップ＋フォールバックする案**
   - **不採用理由**：上流との `EQUIV` 範囲は広がるが、Nayutar のテナント最上位隔離（[[0006]]・[[0093]]）の下では、単一テナント候補スナップショットに含まれないホストを Picker が返す事象自体が深刻な異常（バグまたは越境誘導）である。スキップして正常応答に見せかける設計は防御線を弱めるため採用せず、`DIVERGE-SPEC` として常時 fail-closed（`503`）を維持する。
3. **`FailClose` 時の HTTP ステータスを Envoy `ext_proc` に合わせて `500` / `504` に変更する案**
   - **不採用理由**：外部 Picker の接続断・ストリーム障害（Envoy `500`）やタイムアウト（Envoy v1.31.0+ `504`）はゲートウェイ内部の未処理プログラム例外ではなく、上流選定依存先の一時利用不能である。HTTP 意味論上 `503 Service Unavailable` に統一する方が正確かつ簡潔であり、Envoy 固有フィルタの既定コード（`500` / `504`）に中核仕様を引っ張られるべきではない。ストリーム障害（`500` 対 `503`）とタイムアウト（`504` 対 `503`）の差異はそれぞれ `DIVERGE-SPEC` で機械検証すれば十分に管理できる。
4. **`RetryAfterMs` を完全削除する案、または範囲外値を上限クランプして `429` を返す案**
   - **不採用理由**：完全削除すると、高負荷推論クラスタで Picker がキュー排出見込み時間に応じたバックオフ秒数をクライアントへ伝えられない。逆に範囲外値（負数や極端な大値）を黙ってクランプすると、異常な Picker 出力を正常応答へ変換してしまい、[[0099]] のプロトコル違反一律拒否と矛盾する。未指定時はヘッダ無しの素の `429`、明示指定 `0` ms は `Retry-After: 0`、`1..300000` ms は切り上げ秒の `Retry-After`、範囲外はプロトコル違反とする設計（有無を `HasRetryAfter` または任意型で区別）が最も整合的である。
5. **`RequestContext` に旧 `InferenceModel` / `InferenceObjective` 相当の CRD 階層構造を直接組み込む案**
   - **不採用理由**：GAIE 本流ですら `InferencePool`（`inference.networking.k8s.io/v1`）から切り離された可変な推論ポリシー層をゲートウェイ中核インターフェースへ結合すると、上流の API 再編のたびに中核契約が破壊される。コア属性と任意の値ベース `Hints` へ分離する方が、長期的な契約安定性と多様な Picker（汎用 L7 から `llm-d` 級推論ルータまで）の収容力の双方で優れる。
6. **G2 差分オラクルで上流 `lwepp` を使わず自前モック EPP のみで検証する案**
   - **不採用理由**：自前モックのみではプロトコル解釈の誤りを自己循環的に見逃す恐れがある。上流 `v1.6.2` の `lwepp` と `test-epp-endpoint-selection` を直接組み込むことで独立オラクル性を確保し、一致 Pod 不在時にラウンドロビンへフォールバックする `lwepp` 単体では再現できない未知／候補外ホスト返却や不正応答の `DIVERGE-SPEC` に限ってモック／障害注入 EPP を併用し、動的スコアラー試験は `core/sim` / Lean DRT と別ピン留めへ分離する構成が合理的である。

## 影響とトレードオフ

- **得るもの**：[[0099]] で未確定だった主要パラメータおよび写像規約（`K`・`timeoutMs`・`RetryAfterMs` の値域と有無区別・`ext_proc` ヘッダ／メタデータ写像・`DIVERGE-SPEC` 4 件・上流 `v1.6.2` `lwepp` ピン留め・`RequestContext` 2 層分離・LKAL v0.3 スキーマ草案と 3 パッケージ構成）が G2 実装着手前に具体化され、設計の曖昧さが大きく縮小する（なお、[[0099]] 由来のメトリクス鮮度切れ閾値、`Select` の上流ルーティングヒント許可リスト、`Hints.PrefixHashes` 件数上限、`bodyHints.maxBytes` の実測検証、および `lkalrpc` の Unix ドメインソケット表現は G2 実現 ADR で確定する未確定項目として残る）。
- **失うもの**：Envoy `ext_proc` / `override_host` との挙動差（`FailClose` ストリーム障害の `500` 対 `503`・タイムアウトの `504` 対 `503`、未知ホストのスキップ対 fail-closed 拒否、`FailOpen` 下の不正応答バイパス対 `503` 拒否）を許容するため、既存の Envoy 前提テストの一部は `EQUIV` ではなく `DIVERGE-SPEC` の個別期待値として保守する必要がある。
- **引き受けるリスク**：
  - 上流 GAIE が G2 実装までに `v1.7.x` 以降へ進み、`lwepp` のマニフェストやメタデータ規約が更新される可能性がある。版固定（`v1.6.2`）により G2 立ち上げ時の不安定さは避けられるが、最新化時は更新 ADR でダイジェストと `DIVERGE-SPEC` を再照合する。
  - `bodyHints.maxBytes`（草案既定 `65536` バイト、範囲 `1024..1048576`）および `Hints.PrefixHashes` 件数上限は実推論トラフィックでの TTFT 実測前であり、G2 実装時の計測結果で調整が要る可能性がある。
- **一次資料で確認済みの事項（旧未確認項目の回答）**：
  - `api/v1/inferencepool_types.go` の `EndpointPickerRef.namespace`：`inference.networking.k8s.io/v1` の `EndpointPickerRef` は任意の `namespace` 欄を持ち、省略時は `InferencePool` と同一 Namespace、異 Namespace 参照には `ReferenceGrant` を要する（`gateway-api-inference-extension.sigs.k8s.io`）。対して Nayutar の `picker-config` は異テナント参照欄を構造的に持たない（`DIVERGE-SPEC`「越境バックエンド参照」として検証する）。
  - `pkg/lwepp` のメタデータ定数：`pkg/lwepp` は `envoy.lb`（`x-gateway-destination-endpoint`）および `envoy.lb.subset_hint`（`x-gateway-destination-endpoint-subset`）を用いる。`x-gateway-destination-endpoint-fallback` は `v0.3.0` 時代の旧キーであり後続版では `x-gateway-destination-endpoint` のカンマ区切りリストへ置換されたため、決定 5.2 の `-fallback` 連結受理は Nayutar 独自の後方互換規則として位置づける。
  - `v1.6.2/conformance/` 内のヘッダと `test-epp-endpoint-selection` 構文：`x-conformance-request-id` は `v1.6.2` には存在せず、`x-gateway-model-name` も `v1.6.2/conformance/` には含まれない。`test-epp-endpoint-selection` は `"IP"`・`"IP:port"` および IPv6（括弧なし `fd00::1`・括弧付き `[fd00::1]:3002`）を受理する（`pkg.go.dev/sigs.k8s.io/gateway-api-inference-extension/pkg/epp/scheduling/framework/plugins/test`）。
  - `FailClose` 挙動と期待ステータス：`FailClose` は `EndpointPickerRef.FailureMode` の既定値であり EPP 不通時にリクエストを拒否する。返却 HTTP ステータスはプロキシ実装・設定に依存し、Envoy `ext_proc`（`failure_mode_allow: false`、`status_on_error` 未指定時）は `message_timeout` 超過（非 `FULL_DUPLEX_STREAMED`）で `504`・その他障害で `500` を返す（Envoy v1.36.0+ では `status_on_error` で変更可能）。G2 の `DIVERGE-SPEC` では `status_on_error` 未上書きの Envoy 既定（`500` / `504`）と Nayutar 固定の `503` をそれぞれ独立検証する。
- **今後の検証ゲート**：
  - **G0〜G1**：本 ADR は設計値の固定にとどまり、コード・スキーマ・依存の追加は一切行わない。
  - **G2（[[0080]] eBPF/L7 系統での実現時）**：(1) `core/gateway/picker` 純粋核と `spec/Nayutar/EndpointPicker.lean` の DRT で `1 <= K <= 4`・`RetryAfterMs` の有無区別（未指定対 `Retry-After: 0`）と `0 <= RetryAfterMs <= 300000`・候補外 ID 常時 `503`・`Reject` 非上書きを照合する。(2) `core/sim`（`FakeClock`・`MemNet`・`Queue`）上で `timeoutMs`（`10..5000` ms）境界と同一シード 100 回実行の `TraceHash()` 完全一致を検証する。(3) `core/k8sdiff` に GAIE `v1.6.2`（`lwepp:v1.6.2`、ダイジェスト固定、および未知ホスト・不正応答向けモック／障害注入 EPP）の `EQUIV` 6 件・`DIVERGE-SPEC` 4 件を追加し、実クラスタで全件 PASS を確認する。

## 関連ADR

- [[0099]]：G2 L7 ゲートウェイのプラガブルな Endpoint Picker 拡張点の基本契約（本 ADR が調査結果で補完・具体化し、決定 2 を構造分離で拡張・決定 6 を部分改定する直接の前提、`depends-on` 対象）。
- [[0080]]：G2 の `cilium/ebpf` 独自データプレーンおよび L7 拡張可能ルーティングの境界（本 ADR で確定した値・契約の実現はこの eBPF/L7 系統に属する、`depends-on` 対象）。
- [[0041]]：Kubernetes 外部差分オラクルの `EQUIV` / `DIVERGE-SPEC` 二分類ハーネス（本 ADR で GAIE `v1.6.2` `lwepp` と `DIVERGE-SPEC` 4 シナリオを位置づける基盤、`depends-on` 対象）。
- [[0032]]：`core/sim` の 4 インターフェース（`sim.Clock`・`sim.WithTimeout`・`sim.Net`・`sim.Queue`）と整数ミリ秒決定論シミュレーション（タイムアウト既定値・範囲とプロセス外アダプタの基盤、`depends-on` 対象）。
- [[0093]]：ワークロード SPIFFE ID 形式と `CheckTenant` による fail-closed テナント検証（`accepted` として確定済み、プロセス外 Picker 接続隔離と未知ホスト拒否の根拠、`depends-on` 対象）。
- [[0095]]：LKAL スキーマ言語 0.3 の採用（本 ADR の `picker-config` スキーマ草案の構文・`discriminator`/`variant` 基盤、`depends-on` 対象）。
- [[0001]]：動かさない前提（YAML を人間面に置かない、既存実装の複雑さに中核を結合しない、機械判定オラクルを中心に据える、検証ゲート単位で進める）。
- [[0006]]・[[0010]]：テナント最上位キー空間 `/t/<tenant>/` と `Ref` のテナント内閉じ込め。
- [[0012]]：HTTP/2 上の LKAL-JSON および G2 のタグなし決定論的 LKAL-CBOR ワイヤ形式。
- [[0086]]：差分オラクル用外部コンポーネントの版数・マニフェスト・イメージダイジェスト固定の先行例。
- [[0091]]：既存 ADR の部分改定を `depends-on` で表現する先行例。
