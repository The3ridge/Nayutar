---
title: ノードエージェント lk-node が非重複スコープと配置フェンス付き PatchStatus で unit の status/containers ほかノード実行状態を書き込む方式を定める
status: accepted
date: 2026-12-07
depends-on: ["0031", "0037", "0051", "0089"]
---

# 0098: ノードエージェント lk-node が非重複スコープと配置フェンス付き PatchStatus で unit の status/containers ほかノード実行状態を書き込む方式を定める

## コンテキスト

[[0037]] と [[0089]] は `work.nayutar/unit` の `status` にノード実行状態（`phase`・`assignedNode`・`restartCount`・`lastExitCode`・`containers`・`condition/Ready`）と純粋射影関数 `work.ProjectLifecyclePhase`（`core/work/bridge.go:492-519`）・`work.ProjectContainerStatuses`（`core/work/bridge.go:523-542`）およびスキーマ `core/work/unit.schema.lkal:383-391, 503-529`（Go 型 `core/work/schemas.go:414-429`）を定めた。しかし現状で `ProjectContainerStatuses` を呼び出しているのは単体試験（`core/work/work_test.go:1705-1895`・`core/node/runner_test.go:967`）のみであり、ノードからストア上の `work.nayutar/unit` へ `status/containers` を書き戻す本番経路は存在しない。

この空白を埋めるには、既存の前提と不変条件をすべて同時に満たす設計を 1 つに固定する必要がある。

1. **実行観測の所在と境界**：対等な `1..32` 個のコンテナの `lifecycle.State`（`TaskRunning`・`HasExited`・`LastExitCode`・`RestartCount`・`Failed`）を直接観測できるのは、containerd を直接駆動するノード実行基盤（`core/node.Runner`・`cmd/lk-node`、[[0031]]・[[0089]]）だけである。一方、現行の `cmd/lk-node`（`cmd/lk-node/main.go:90-247`）は `-config <file.lkal>` で単一ユニットを実行して標準出力へ終了報告するスタンドアロン CLI であり、制御面 API クライアントを持たない。
2. **同一 `status` レコードへの複数書き手の非衝突**：`work.nayutar/unit` の `status` は葉パス所有権 `/own/` の対象外であり（[[0030]] 決定 1）、制御面側の `unit-placement` コントローラが既に `PatchStatus` で `status/condition/Scheduled` と `status/condition/Evicted` を書いている（`core/controller/placement.go:18-20, 189-212`、`core/controller/scope.go:596-601`）。一方、`workload` コントローラは子 `unit` の `status/phase == .running` を読んで `readyUnits` を集計する（`core/controller/workload.go:108-110`）。ノード側の書き込みは `unit-placement` の条件を破壊してはならず、[[0051]] の `ScopesDisjoint` を満たさねばならない。
3. **アイデンティティ境界と G1 認証への接続**：[[0093]] はワークロード（`unit`）の SPIFFE ID `spiffe://<trust-domain>/tenant/<tenant>/unit/<unit>`（`Nayutar::Unit`）のみを受理し、ノード主体 `/node/...` は第 1 セグメントを予約したうえで現行パーサでは `ErrUnknownKind` で拒否している（`core/identity/identity.go:31-36, 178-180`）。また現行の `core/wire` の `handlePatchStatus`（`core/wire/handler.go:331, 1130-1134`）は [[0026]] に従い主体を取らず、サーバ境界での `ControllerScope` 強制は [[0051]] 決定 2(a)〜(d) により G1 認証 ADR に委ねられている。
4. **配置喪失・ネットワーク分断時の古い書き込み（stale write）遮断**：ノードがネットワーク分断やプロセス停止の後に遅れて復帰したとき、既に `unit-placement` によって別ノードへ再配置（`epoch` 進行）または未配置化（`spec/placement` の `Prune` 除去、`core/controller/placement.go:94-123`）された `unit` の `status` を旧ノードが上書きしてはならない。
5. **書き込み増幅の抑止**：1 ユニットあたり最大 32 コンテナ（`core/node/lifecycle/lifecycle.go:12`）の起動・停止・再起動では `Runner.Run` の `OnTransition`（`core/node/runner.go:29, 141-146`）が 1 サイクルで 100 回超発火しうる。内部遷移のたびに etcd へ書き込むと [[0008]] の「確定した状態遷移だけをストアに書く」原則と単一 etcd クラスタの書き込み予算に反する。

## 決定

**ノードエージェント `cmd/lk-node` に「純粋な射影・パッチ生成・順序／合流計画核」と「HTTP/2 ワイヤ層（`core/wire.Client`）を介した実行外殻」の 2 層からなるノード側ステータス書込器を組み込み、ノード主体と `unit-placement` に互いに素な `StatusPrefixes` スコープの下で、`meta/revision`・`meta/uid`・`spec/placement/node`・`spec/placement/epoch` を原子的前提（`OpTest`）に含めた `PATCH .../status`（`PatchStatus`）によって `status/containers` を含むノード実行状態を一括更新する。**

本決定を構成する 5 つの契約を次のとおり固定する。

### 1. 書き込み主体と経路（`cmd/lk-node` → HTTP/2 ワイヤ層）

1. **主体**：`work.nayutar/unit` のノード実行状態を書き込む唯一の主体は、当該 `unit` の `core/node.Runner` を実行しているノード上の **`cmd/lk-node`** とする。制御面側の別コントローラによる中継・代理書き込み、および `lk-node` から `core/store`（etcd）への直接接続は行わない。
2. **2 層構成と決定論境界**：ノード側ステータス書込器は、次の 2 層に分ける。
   - **純粋核（`core/work` または `core/node` の純粋パッケージ）**：時計・乱数・ネットワーク・ディスク・ゴルーチン・`sync` を一切持たず（`core/boundaries_test.go` の検査を満たす）、`(unitMeta, placement, selfNode, lifecycle.State, orderedNames, latestDoc)` から射影値 `NodeStatusProjection`、差分パッチ `[]patch.Op`、および順序比較・合流判定を決定論的に算出する。`status/phase` は `work.ProjectLifecyclePhase`、`status/containers` は `work.ProjectContainerStatuses` と `encodeContainerStatuses` をそのまま呼び出し、変換規則を重複実装しない。
   - **実行外殻（`cmd/lk-node` の制御面接続モード）**：`node.RunnerConfig.OnTransition`（`core/node/runner.go:29`）から遷移を受け取り、`core/sim.Clock`・`core/sim.Rand` による合流・レート制限・CAS バックオフと `core/wire.Client.PatchStatus`（`PATCH /t/{tenant}/o/work.nayutar/unit/{name}/status`、`core/wire/client.go:300-302`）を駆動する。
3. **スタンドアロン動作の維持**：制御面エンドポイントを指定しない既存の `lk-node -config <file.lkal>` 起動（`cmd/lk-node/main.go:90-247`）ではステータス書込器を有効化せず、既存の CLI 契約を保つ。

### 2. アイデンティティと所有権スコープ（`unit-placement` との非重複）

1. **ノードアイデンティティ**：
   - ステータス書込器はワークロード主体 `Nayutar::Unit` を使わず、[[0093]] 決定 3 が予約した `/node/...` 名前空間に属するノード主体（論理形 `spiffe://<trust-domain>/node/<nodeName>`、`<nodeName>` は `core/work/unit.schema.lkal:120-126` と同一の小文字 RFC 1123 ラベル `1..63` バイト）として識別される。
   - `/node/...` の正式文法・Cedar 主体型（`Nayutar::Node`）・SVID 発行・mTLS 認証（`wire.Config.Authenticate`）およびサーバ側 `handlePatchStatus` での主体受け取り（[[0051]] 決定 2(a)〜(d) に基づく [[0026]] 決定 9 の置き換え）は G1 認証 ADR の責務に残す。本 ADR は、G1 認証 ADR が導入されたときに **サーバ側 `PATCH .../status` 認可が「認証済みノード主体の `<nodeName>` == 保存済み `spec/placement/node`」かつ「変更パス ⊆ ノード `StatusPrefixes`」を強制する** ことを必須要件として固定する。
2. **`status` 部分木の所有権分離（`NodeUnitStatusScope`）**：
   - `work.nayutar/unit` の `status` は `/own/` の対象外であるため（[[0030]] 決定 1）、複数書き手の非衝突は `core/controller.ControllerScope` の `StatusPrefixes` と `ScopesDisjoint`（`core/controller/scope.go:474-508`）で保証する。
   - ノード側ステータス書込器のスコープ `NodeUnitStatusScope(nodeName, tenants...)` は次のみを許可する。
     - **読み取り／Watch**：主担当 `(work.nayutar, unit)` の `VerbGet`・`VerbList`・`VerbWatch`（`/sys/` への書き込みなし、`EntranceSpec` の書き込みおよび `VerbDelete` は一切禁止）。
     - **書き込み**：`(work.nayutar, unit, EntranceStatus, VerbPatchStatus)` **のみ**（`VerbUpdateStatus` は禁止）。
     - **`StatusPrefixes`**（変更対象 `OpSet` / `OpDel` を次の 7 接頭辞に閉じ込める）：
       1. `status/observedGeneration`
       2. `status/phase`
       3. `status/assignedNode`
       4. `status/restartCount`
       5. `status/lastExitCode`
       6. `status/containers`（配下 `status/containers/<name>` を含む）
       7. `status/condition/Ready`
   - これにより `unit-placement` の `StatusPrefixes`（`status/condition/Scheduled`・`status/condition/Evicted`、`core/controller/scope.go:596-601`）と全接頭辞が互いに素になり、`ScopesDisjoint(NodeUnitStatusScope(...), UnitPlacementControllerScope(...)) == true` および `ScopesDisjoint(NodeUnitStatusScope(...), WorkloadControllerScope(...)) == true` が成り立つ。
3. **`InScope` における `OpTest` 前提パスの扱い**：
   - 現行の `extractPatchOpPaths`（`core/controller/reconciler.go:333-348`）は `OpTest` のうち `"meta/revision"` のみを除外し、他の `OpTest` パスまで `StatusPaths` に含めて `InScope` へ渡している。この実装では `meta/uid` や `spec/placement/*` に対する読み取り専用の `OpTest` が `StatusPrefixes` 違反で拒否される。
   - したがって `InScope` / `extractPatchOpPaths` は、**変異操作（`OpSet`・`OpDel`）のパスだけを `StatusPrefixes` 検査対象（かつ変異操作 1 件以上を必須）とし、`OpTest` は読み取り専用前提（`meta/revision`・`meta/uid`・`spec/placement/node`・`spec/placement/epoch` 等、主担当オブジェクト上の妥当パス）として分離検査する**よう改める。

### 3. 書き込み入口・パッチ構成・順序保証・合流とレート制限

1. **入口は `PatchStatus`（`PATCH .../status`）に固定する**：
   - `UpdateStatus`（`PUT .../status`）は `status` 全体置換であり `unit-placement` の `Scheduled`/`Evicted` 条件と衝突・消失を起こすうえ、`spec/placement/*` の原子的 `OpTest` を載せられないため使わない。
2. **パッチ操作列の正準形**：
   - 各 `PatchStatus` 要求は、先頭に決定 4 の原子的 `OpTest` 前提列（`meta/revision`・`meta/uid`・`spec/placement/node`・`spec/placement/epoch`）を置き、その後に最新観測 `latest` との差分があるノード所有欄だけを変異操作として積む。
   - `status/observedGeneration` には、当該 `node.Runner` インスタンスを起動した `unit` の `meta/generation`（`runSpecGeneration`）を書く。`latest.status.observedGeneration > runSpecGeneration` のときは既に新しい世代の状態が記録済みであるため送信を破棄する（[[0025]] 決定 7 の非後退不変条件の遵守）。
   - `status/containers` は `ProjectContainerStatuses(st, orderedNames)` を `encodeContainerStatuses` で符号化したレコード全体を 1 つの `OpSet`（`path = "status/containers"`）で原子的に置換する。これにより、コンテナ集合が変わった世代遷移後の孤立キー残留や、再起動開始時にクリアされた `lastExitCode` の残留を防ぐ。
   - `status/lastExitCode` は `st.HasExited == true` のとき `OpSet`、再起動サイクル開始等で `!st.HasExited` かつ `latest` に `status/lastExitCode` が存在するときだけ `OpDel` を出す（不在欄への `OpDel` は `patch.NotFound` となるため、`core/resource/patch/patch.go:225-230`）。
   - `status/condition/Ready` は `state` と決定論的な `reason`（`phase == .running` なら `.true` / `"Running"`、それ以外は `.false` とライフサイクル遷移由来の定数理由）のみを `OpSet` し、`since` は指定せずサーバ側スタンプ（[[0025]] 決定 6）に委ねる。
   - `latest` のノード所有 7 欄が射影結果と完全に一致（`lkal.Equal`）する場合は送信を省略する（クライアント側無変更抑止；サーバ側でも [[0029]] 決定 4 が無変更 `Txn` を省略する）。
3. **実行世代と遷移番号による順序保証**：
   - `lk-node` は `node.Runner` 起動ごとに単調なローカル実行タプル **`(unitUID, placementEpoch, runSpecGeneration, runnerSeq)`** を採番し、その内部の `OnTransition` ごとに単調増加する **`transitionSeq`** を付与する。
   - 書込器はユニットごとに **高々 1 件の最新未送信スロット（overwrite-latest mailbox）** と **高々 1 件の送信中（in-flight）RPC** のみを持つ。到着した遷移のタプルが未送信スロットまたは最終確定済みタプルより辞書順で古い場合は即座に破棄する。これにより、古い遷移が新しい遷移を追い越してワイヤへ出ることはない。
4. **3 段の合流（coalescing）とレート制限**：
   - **第 1 段（射影同値による無変更破棄）**：`NodeStatusProjection` に変化を与えない内部遷移（`EvNetnsCreated`・`EvCNIAdded`・`EvImageReady`・`EvContainerCreated`・`EvTermSent`・`EvKillSent`・`EvTaskDeleted`・`EvContainerDeleted` 等）は API 書き込みを一切発火しない。
   - **第 2 段（時間窓合流と重要遷移の即時送出）**：通常遷移（例：複数コンテナ起動中に 1 個ずつ `.running` へ変わる途中経過）は `sim.Clock` 駆動の合流窓（初期値 `250ms`）で最新状態へ畳み込む。一方、重要・終端遷移（ユニット `phase` の `.running`・`.succeeded`・`.failed`・`.stopped` への変化、非 0 終了による再起動バックオフ入り）は合流窓を待たず即時送出対象とする。送信中に到着した遷移はすべて最新スロットを上書きし、完了後に差分が残っていれば次便を送る。
   - **第 3 段（ノード単位レート制限と RoC 再試行）**：ノード全体の `PatchStatus` 発行率を `sim.Clock` 駆動のトークンバケットで上限管理する（初期値は検証ゲートで調整）。失敗分類は [[0051]] 決定 3 と [[0052]] に完全整合させる。
     - `409 casConflict`（`wire.IsCasConflict`、`meta/revision` 不一致）：`GET` で最新 `unit` を再読込し、決定 4 の配置フェンスと最新ローカル未送信スロットを再評価したうえで、有界ジッタ付きバックオフ（`DefaultMaxImmediateRetries = 5`）で再試行し、上限超過時は `RunnerCore.DecideRequeue`（[[0069]]、`20ms`〜`5s`）相当の指数バックオフへ回す。
     - `503` + `code = K502`（結果不明）または送出後トランスポート断：盲目再送せず最新 `GET` で再読込し、フェンス確認のうえ未反映分のみを新 `meta/revision` で再送する。
     - `503`（`code` なし、読み取り失敗）：即時再試行せず指数バックオフ再投入する。
     - `409 conflict`（非 `meta/revision` の `OpTest` 不一致）・`403 forbidden`・`404 notFound`・`422 unprocessable`/`observed`：**0 回で即終了（fail-closed）**とする。

### 4. 配置を失ったノードからの古い書き込みの拒否（配置フェンス）

1. **原子的 `OpTest` フェンス鍵は `(meta/uid, spec/placement/node, spec/placement/epoch)` の 3 点組に固定する**：
   - すべてのノード `PatchStatus` 要求の先頭に、次の 4 つの `OpTest` をこの順で入れる。
     1. `test meta/revision = <latestModRev>`（同時編集 CAS）
     2. `test meta/uid = <unitUID>`（同名削除→再作成を跨ぐ書き込みの遮断）
     3. `test spec/placement/node = <selfNode>`（別ノードへの再配置または未配置化 `Prune` 後の書き込み遮断）
     4. `test spec/placement/epoch = <placementEpoch>`（同一ノードへの再配置を含む旧配置エポックからの書き込み遮断）
   - `patch.ApplyEntrance(EntranceStatus, ...)` は `OpTest` を `o/` 本体の CAS `Txn` 内で原子的に評価する（`core/resource/patch/patch.go:443-447`）。`meta/uid`・`spec/placement/node`・`spec/placement/epoch` のいずれかが不一致または不在なら `patch.Conflict`（`path != "meta/revision"`）を返し、ワイヤ層は `KindCasConflict` ではなく **`409 Conflict`（`Kind: KindConflict`）** として返す（`core/wire/errors.go:574-584`）。
   - ノード書込器は `KindConflict`（または `404 NotFound`）を受信した瞬間に **0 回再試行で書き込みを破棄し、当該 `(unitUID, placementEpoch)` のローカル `node.Runner` がまだ稼働中であれば即座に停止（厳密 LIFO ティアダウン）を起動する**。
2. **`spec/placement/devices/*/forNode` ではなく `spec/placement/node` + `spec/placement/epoch` を普遍フェンスにする理由**：
   - `forNode` はデバイス要求を持つ `unit` の `spec/placement/devices/<req>/forNode` にしか存在せず（`core/work/unit.schema.lkal:90-98, 132-142`）、デバイスを持たない大多数の `unit` には現れない。一方、`spec/placement/node` と `spec/placement/epoch` は配置済み全 `unit` で必須である（`core/work/unit.schema.lkal:118-131`）。
   - デバイス付き `unit` では `work.ToNodeUnitWithDevices` が起動前に `alloc.ForNode == spec/placement/node == selfNode` をすでに検証しており（`core/work/bridge.go:348-355, 370-387`）、`status` 側へ重複した `forNode` 欄を追加する必要はない（既存の `status/assignedNode` が実行ノード名を保持する）。
3. **2 段の強制（現行と G1 認証後）**：
   - G1 認証 ADR の実装前は、誠実な（分断・遅延・クラッシュする）ノードの古い書き込みを上記 `OpTest` によりストア CAS で 100% 原子的に拒否する。
   - G1 認証 ADR の実装後は、悪意ある／侵害されたノードが `OpTest` を省いても、サーバ側 `handlePatchStatus` が認証済みノード主体 `Nayutar::Node` の `<nodeName>` と保存済み `spec/placement/node` の一致および `StatusPrefixes` を検証して `403 Forbidden` で遮断する（多層防御）。

### 5. 本 ADR の対象外（後続 ADR に委ねる事項）

- `cmd/lk-node` がクラスタ内のどのテナント集合・配置済み `unit` を発見・Watch して複数 `node.Runner` を同時管理するかのエージェント実行ループ全体（ノード単位のマルチユニット監督器）。
- `/node/<nodeName>` の SPIFFE ID 正式文法、SVID 発行・更新、`wire.Config.Authenticate` の mTLS 実装、およびサーバ側全ルート認可強制（G1 認証 ADR、[[0051]] 決定 2(a)〜(d)・[[0093]] 決定 1）。
- `unit-placement` が `Prune` 後の再配置で `spec/placement/epoch` を `1` へ戻す挙動（`core/controller/placement.go:47, 114-120`）を変更するかどうか（別 ADR で扱う）。

## 根拠（調査結果・出典）

### 内部不変条件とコード上の根拠

1. **既存スキーマと射影関数の完結性**：
   - `core/work/unit.schema.lkal:383-391, 503-529` は `status/phase`・`status/assignedNode`・`status/restartCount`・`status/lastExitCode`・`status/containers/<name>/{state, lastExitCode}` をすでに定義し、`core/work/bridge.go:492-542` の `ProjectLifecyclePhase` / `ProjectContainerStatuses` と `core/work/schemas.go:1301-1345, 1407-1427` の `EncodeUnitStatus` / `encodeContainerStatuses` が決定論的符号化を提供している。スキーマ変更は不要である。
   - 一方で `work.ProjectContainerStatuses` の呼び出し元は `core/work/work_test.go:1705-1895` と `core/node/runner_test.go:967` のみ、`cmd/lk-node/main.go:90-247` はスタンドアロン実行のみで API 送信を持たない。
2. **`PatchStatus` の `OpTest` による原子的配置フェンスとエラー分離（形式仕様で保証済み）**：
   - `core/resource/patch/patch.go:425-471`（および対応する Lean 4 モデル `spec/Nayutar/Patch.lean`・DRT `nayutar-drt patch`、[[0029]]）は、`EntranceStatus` において `OpSet`・`OpDel` を `status/...`（`status/condition/*/since` を除く）へ厳格に制限しつつ、`OpTest` には `meta/revision`・`meta/uid`・`spec/...` を含む文書内任意パスの値一致検査を許し、単一 CAS `Txn` 内で原子的に評価する。
   - `core/resource/cas_conflict.go:17-30` と `core/wire/errors.go:205-213, 574-584` により、`meta/revision` の `OpTest` 不一致だけが `KindCasConflict`（再試行可能）へ写像され、`meta/uid`・`spec/placement/node`・`spec/placement/epoch` の不一致は `KindConflict`（fail-closed、0 回再試行）へ自動分離される。
3. **`unit-placement` との非重複と `observedGeneration` 単調性**：
   - `core/controller/scope.go:474-508, 537-546, 581-604` は `UnitPlacementControllerScope` の `StatusPrefixes` を `status/condition/Scheduled` と `status/condition/Evicted` に限定しており、本決定の 7 接頭辞はこれと接頭辞レベルで完全に互いに素（`ScopesDisjoint == true`）である。`core/controller/placement.go:18-20` のコメント契約とも一致する。
   - `core/resource/envelope/envelope.go:246-255`（Lean 4 モデル `spec/Nayutar/Envelope.lean`、[[0025]]）は `status/observedGeneration` の超過・後退・削除を `ErrObserved`（422）で拒否し、旧世代ランナーによる逆行を封筒層でも防ぐ。
   - [[0054]] 決定 1・4 により `status` 書き込みは ESR の `spec` rank 単調性契約の外に置かれており、ノードが `EntranceStatus` だけを書く限り `workload`・`unit-placement` の `spec` 収束証明を壊さない。
4. **`spec/placement/node` と `spec/placement/epoch` の双方が必要な理由**：
   - `core/controller/placement.go:96` は直接再配置時に `Epoch: cur.Epoch + 1` とする一方、配置可能ノードが 0 台のときの退避では `spec/placement` を `Prune` で除去し（`core/controller/placement.go:112-123`）、後の新規配置で `Epoch: 1` から再開する（`core/controller/placement.go:47`）。そのため `epoch` 単独では「`node-a (epoch=1)` → `Prune` → `node-b (epoch=1)`」を区別できず、`node` 単独では「`node-a (epoch=1)` → `node-b (epoch=2)` → `node-a (epoch=3)`」を区別できない。`(meta/uid, spec/placement/node, spec/placement/epoch)` の 3 点組と `meta/revision` CAS の組合せで初めて両方を遮断できる。
5. **既存の `InScope` 実装のギャップ**：
   - `core/controller/reconciler.go:333-348` の `extractPatchOpPaths` は `OpTest` のうち `"meta/revision"` のみ除外するため、そのままでは配置フェンスの `OpTest` が `core/controller/scope.go:332-343` の `StatusPrefixes` 検査に引っかかる。本決定 2.3 でこの不整合を事前に解消する。
6. **ノード状態報告の先行設計（一次資料）**：
   - Kubernetes でも、ノードエージェント（kubelet）が API サーバ経由で自ノードに束縛された Pod の `pods/status` サブリソースのみを更新し、`Node` authorizer と `NodeRestriction` admission プラグインが「自ノードへ配置（bound）された Pod のみに限る」境界をサーバ側で強制している（query: `"kubernetes.io/docs/reference/access-authn-authz/node" NodeRestriction kubelet pods/status` / domain: `kubernetes.io` / citation URL: https://kubernetes.io/docs/reference/access-authn-authz/node/）。Nayutar はこの最小権限の原則を共有しつつ、JSON Merge/Strategic Merge Patch ではなく LKAL の原子的 `OpTest` + `OpSet` Patch と `StatusPrefixes` 非重複契約、および [[0093]] の SPIFFE 主体予約の上にクリーンルームで実現する。

## 検討した代替案

1. **制御面コントローラがノードから状態を集約して `unit/status` を代理書き込みする案**
   - 不採用理由：ノード上の `containerd` 実行状態を制御面へ運ぶための別個の RPC・ストリーミングプロトコルと、その経路上の独自フェンス・バックプレッシャを新設する必要が生じ、既存の HTTP/2 ワイヤ層（[[0029]]）と `PatchStatus` CAS 契約（[[0052]]）を二重化する。単一ホップで `lk-node` → `core/wire` へ書く方が故障点も攻撃面も少ない。
2. **`cmd/lk-node` が `core/store`（etcd）へ直接接続して `resource.Objects.PatchStatus` を呼ぶ案**
   - 不採用理由：各ワーカーノードへ etcd 資格情報と全テナントキー空間への直接到達性を渡すことになり、[[0006]]・[[0051]]・[[0093]] が想定する HTTP/2 ワイヤ層でのクライアント認証・テナント境界検査・将来のサーバ側ノード認可を迂回する。
3. **`PUT .../status`（`UpdateStatus`）で `status` 全体を書く案、または `status` にも葉パス所有権 `/own/` を導入する案**
   - 不採用理由：`UpdateStatus` は `unit-placement` が書く `status/condition/Scheduled`・`Evicted` と毎回競合し、かつ `spec/placement/*` を同一トランザクションで検査する `OpTest` を持たない。また [[0030]] 決定 1 は `/own/` を `EntranceSpec` 専用と定めており、`status` へ `/own/` を広げると全ステータス更新で `/own/` 圧縮トライの読み書きが発生し書き込み増幅とモデル変更コストが過大になる。`status` の書き手は少数かつ接頭辞が静的に分離できるため、`StatusPrefixes` + `PatchStatus` で十分である。
4. **`status` に `forNode` や `placementEpoch` を追加し、古い書き込みを拒否せず読み手側で選別する案**
   - 不採用理由：スキーマ拡張を伴ううえ、古いノードが最新の `status/phase`・`status/containers` を破壊的に上書きしてしまう（`workload` コントローラの `readyUnits` 集計や `status/condition/Ready` の `since` タイムスタンプが誤反転する）。書き込み時に `OpTest` で原子的に弾く方が不変条件を壊さない。
5. **`RunnerConfig.OnTransition` の発火ごとに合流・レート制限なしで即時 `PatchStatus` を送る案**
   - 不採用理由：最大 32 コンテナのユニット起動・停止では内部ステップ（netns・CNI・image・create・start）だけで 100 回超の遷移がミリ秒単位で発生し、不要な etcd 書き込みと `unit-placement` との CAS 競合を誘発する。射影同値破棄と時間窓合流・単一未送信スロットが不可欠である。

## 影響とトレードオフ

- **得るもの**：`work.ProjectContainerStatuses` と `status/containers`・`status/phase`・`status/assignedNode`・`status/restartCount`・`status/lastExitCode`・`status/condition/Ready` が本番の `cmd/lk-node` → HTTP/2 ワイヤ経路と結び付き、`unit-placement` との非重複（`ScopesDisjoint`）および分断ノードの古い書き込みの原子的遮断（`OpTest` → `409 KindConflict`）を既存の `core/resource/patch`・`core/wire` 契約のまま達成できる。
- **失うもの**：合流窓（初期値 `250ms`）により、非終端の個別コンテナ起動途中経過が制御面へ反映されるまで最大 1 合流窓ぶんの観測遅延が生じる。また、クライアント側 `extractPatchOpPaths` の `OpTest` 分離改修が必要となる。
- **引き受けるリスク**：
  - G1 認証 ADR が実装されるまでの間、サーバ側 `handlePatchStatus` は認証済みノード主体を強制しないため、`OpTest` フェンスは「誠実だが遅延・分断するノード」に対する安全性を保証するにとどまり、悪意あるノードによる `OpTest` 省略の遮断は G1 認証 ADR の完了待ちとなる。
  - `unit-placement` が全ノード不可時の `Prune` 後に再配置すると `spec/placement/epoch` が `1` へ戻る（`core/controller/placement.go:47, 114-120`）。同一ノードへ `Prune` を挟んで `epoch = 1` で再配置された直後の遅延要求は `meta/revision` CAS 不一致で弾かれるが、RoC 再読込時に旧ランナーが新配置へ誤って追従しないよう、ローカル側で `meta/generation`（`runSpecGeneration`）と Watch の未配置イベント監視による旧ランナー停止を厳格に実装する必要がある。
- **今後の検証ゲート**：
  1. 純粋核の単体試験・性質試験：`NodeUnitStatusScope` と `UnitPlacementControllerScope`・`WorkloadControllerScope` の `ScopesDisjoint == true`、`extractPatchOpPaths` の `OpTest` 分離（変異パスが 1 つでも `StatusPrefixes` 外なら `ErrOutOfScope`）、32 コンテナ起動時の内部遷移無変更破棄と合流、順序逆転破棄。
  2. `testing/synctest` + `sim.MemNet` + `nodesim` + `core/wire` 結合試験：`PatchStatus` で `status/containers`・`status/phase` が更新され `unit-placement` の `Scheduled`/`Evicted` が保全されること、`spec/placement/node` 変更・`spec/placement/epoch` 進行・`spec/placement` 除去（`Prune`）・`meta/uid` 置換の各シナリオで旧ノード書き込みが `409 KindConflict` で 0 回再試行のうえ即時拒否されること、`meta/revision` のみの競合と `K502` が正しく RoC 収束すること。
  3. 3 メンバー etcd 結合試験（`-tags etcd`）および `clustersim` シミュレーションでの同時書き込み・分断復帰試験。
  4. G1 認証 ADR 実装後の否定試験：侵害された `Nayutar::Node` 主体が `OpTest` なしで他ノード配置の `unit` や `status/condition/Scheduled` へ `PATCH .../status` したときにサーバが HTTP `403 Forbidden` で拒否すること。
- **未確認事項**：
  - 初期合流窓 `250ms` およびノード単位トークンバケットの具体的レート上限値は、`clustersim` や実 3 メンバー etcd 上での多ユニット同時起動負荷計測を行っておらず未検証である（検証ゲートで調整する初期値とする）。
  - `cmd/lk-node` が複数テナントにまたがる自ノード配置 `unit` をどのように Watch 購読するか（テナント別 Watch 接続か、ノード向け集約 Watch 経路か）は本 ADR の範囲外であり、エージェント監督器 ADR にて未確定である。
  - `unit-placement` の `Prune` 後 `epoch` リセット（`core/controller/placement.go:47`）を将来単調カウンタへ改める必要があるかは、ノード監督器と `clustersim` の分断再配置試験で評価する。

## 関連ADR

- [[0031]]：ノード実行基盤の 3 層構成（`core/node/lifecycle`・`core/node`・`cmd/lk-node`）と `Runner` 実行ループの前提。
- [[0037]]：`work.nayutar/unit` の `spec/placement`（`node`・`epoch`）と `status`（`phase`・`assignedNode`・`restartCount`・`lastExitCode`・条件）の定義。
- [[0051]]：コントローラ SDK の `ControllerScope`・`InScope`・`ScopesDisjoint`・3 類書き込み失敗分類と、G1 認証 ADR へのサーバ境界強制要件（決定 2(a)〜(d)）。
- [[0089]]：対等複数コンテナ集合 `spec/containers` と `status/containers` スキーマ・`work.ProjectContainerStatuses` の導入。
- [[0093]]：ワークロード SPIFFE ID 形式と `/node/...` 名前空間予約、および G1 認証 ADR とのスコープ境界。
- [[0025]]・[[0029]]・[[0030]]・[[0052]]：リソース封筒の 2 入口と `observedGeneration` 単調性（[[0025]]）、`EntranceStatus` での `OpTest` と HTTP/2 `PATCH .../status`（[[0029]]）、`/own/` が `EntranceSpec` 専用であること（[[0030]]）、全入口の `K502`・CAS 競合分類（[[0052]]）。
- [[0008]]・[[0026]]・[[0054]]・[[0069]]・[[0096]]：確定遷移のみをストアへ書く原則（[[0008]]）、`UpdateStatus`/`PatchStatus` が現行で主体を取らない境界（[[0026]]）、`status` が ESR `spec` rank 契約外であること（[[0054]]）、再投入バックオフ契約（[[0069]]）、およびデバイス配置の `forNode` と `spec/placement/node` の関係（[[0096]]）。
