---
title: containerd タスク削除を一過性失敗に耐える追跡・有界再試行・起動時照合で確実にする
status: accepted
date: 2026-12-07
depends-on: ["0031", "0089"]
---

# 0097: containerd タスク削除を一過性失敗に耐える追跡・有界再試行・起動時照合で確実にする

## コンテキスト

[[0031]] と [[0089]] は、CRI を介さず `containerd v2.3.7`（LTS）の Go クライアントを直接駆動し、厳密な LIFO 順序（`TermTask` → `KillTask` → `DeleteTask` → `DeleteContainer` → `DelCNI` → `RemoveNetns`）ですべての資源を解放する 3 層構成を定めている。しかし現行実装には、`DeleteTask` の一過性失敗（shim の停止遷移中による `FailedPrecondition`、一時的な ttrpc/gRPC 断、クリーンアップ期限超過など）でタスクがリークし、後続の解放と再起動が連鎖破綻する 4 つの欠陥がある。

1. **削除成功前の追跡破棄**: `core/node/containerd/adapter.go:448-454` の `lookupTask(ctx, containerID, true)` は、`task.Delete` の呼び出し前に `a.tasks` から対象を削除する。`DeleteTask`（`adapter.go:494-509`）はリトライせず 1 回だけ `task.Delete(cctx, client.WithProcessKill)` を呼ぶため、一過性失敗の時点でアダプタ内部の追跡が失われる。
2. **`StartTask` 部分失敗時のエラー破棄**: `core/node/containerd/adapter.go:405-427` は `ctr.NewTask` 成功後に `task.Wait` または `task.Start` が失敗すると `cleanupTask`（`adapter.go:412-417`）を呼ぶが、`_, _ = task.Delete(cctx, client.WithProcessKill)` のエラーを捨て `a.tasks` にも残さない。呼び出し側の `Runner` は `EvTaskStartFailed`（`core/node/runner.go:308-311`）を発行し、`lifecycle.ApplyEvent`（`core/node/lifecycle/lifecycle.go:663-670`）は `TaskCreated = false` のまま `PhaseRollingBack` へ遷移するため、`DeleteTask` を飛ばして即 `DeleteContainer` へ進む。
3. **ライフサイクル核の失敗無視と強行進行**: `core/node/runner.go:343-352` は `DeleteTask` 失敗時も `EvTaskDeleted{OK: false}` を 1 回だけ発行し、`core/node/lifecycle/lifecycle.go:778-794`（および `spec/Nayutar/Node.lean:583-592`）は `OK == false` でも無条件に `TaskCreated = false` へ書き換えて `CleanupErrors` を増やすだけで続行する。結果として、実 containerd にタスクが残った状態で `DeleteContainer` が呼ばれ `FailedPrecondition` で失敗し、さらに `PhaseBackoff` の再起動経路（`lifecycle.go:371-387`）では同一の決定論的 `ContainerID(unitID, containerName)`（`core/node/interfaces.go:47-62`）で `CreateContainer` を試みて衝突する。なお `core/node/nodesim/sim.go:565-570` でも `World.DeleteTask` がエラー注入前に `delete(w.tasks, containerID)` を実行していたため、既存の `nodesim` 試験（`core/node/nodesim/nodesim_test.go:242-277`）はこのリークを検出できていなかった。
4. **起動時リコンサイルの欠如**: `Adapter.New` / `NewWithClient`（`core/node/containerd/adapter.go:128-165`）および `cmd/lk-node/main.go:73-83` は起動時に名前空間内の残留タスクを確認しない。`lk-node` の異常終了や削除再試行の上限超過で残ったタスク・コンテナは、再起動後も回収されない。

満たすべき不変条件は 4 つである。（a）タスクが存在する間は `DeleteContainer`・`DelCNI`・`RemoveNetns` および再作成 `CreateContainer` を発行しない（`spec/Nayutar/Statements/Node.lean:12-54`）、（b）クリーン終了状態 `PhaseStopped` は全資源の実際の解放のみを意味し、リークを隠して `PhaseStopped` を名乗らない（`Statements/Node.lean:56-61`）、（c）すべての待機と再試行は `sim.Clock` 上の有界な整数ミリ秒で行い、永続障害でハングしない（[[0015]]・[[0032]]）、（d）共有名前空間上の他ユニットの稼働中タスクを誤殺しない。

## 決定

containerd のタスク削除を、**削除完了まで追跡を保持する冪等なアダプタ**、**純粋ライフサイクル核が `sim.Clock` 上で駆動する有界バックオフ再試行と fail-closed な終了相**、および**アダプタ起動時のスコープ限定リコンサイル**の 3 点で確実にする。

1. **アダプタの追跡保持・冪等削除・`StartTask` 失敗時のリーク通知（`core/node/containerd`）**
   - `lookupTask` から削除副作用（`remove bool`）を廃し、`a.tasks[containerID]` は `task.Delete(cctx, client.WithProcessKill)` が `nil` または `errdefs.IsNotFound(err)` を返したとき（または `LoadContainer` / `ctr.Task` が `NotFound` のとき）にのみ削除する。それ以外のエラーでは `a.tasks[containerID]` を保持し（フォールバック取得したタスクも記録し）、エラーを呼び出し元へ返す。
   - `DeleteTask` は `LoadContainer`・`ctr.Task`・`task.Delete` のいずれで `errdefs.IsNotFound(err)` を受けても追跡を消去して `nil` を返す冪等契約とする。
   - `StartTask` で `ctr.NewTask` 成功後に `task.Wait` または `task.Start` が失敗した場合、`cleanupTask` は `task.Delete(cctx, client.WithProcessKill)` の戻り値を検査する。`nil` または `NotFound` 以外のエラーなら `a.tasks[containerID] = task` を保持したままセンチネル `node.ErrTaskNotDeleted` をラップして返し、`Runner` がロールバック時に必ず `ActionDeleteTask` を経由できるようにする。

2. **純粋ライフサイクル核への失敗伝播と `sim.Clock` 上の有界再試行（`core/node/lifecycle`・`spec/Nayutar/Node.lean`・`core/node/runner.go`）**
   - `lifecycle.Spec` に整数ミリ秒の再試行上限・バックオフ設定（既定: `DeleteTaskMaxRetries = 4`（初回を含め最大 5 回）、`DeleteTaskBackoffBaseMs = 100`、`DeleteTaskBackoffMaxMs = 1600`）を追加し、既存の飽和整数関数 `BackoffMs`（`lifecycle.go:88-103`）を再利用する。
   - `ContainerSlot` に `TaskDeleteAttempts` と `TaskDeleteRetryAtMs` を追加する。`EvTaskDeleted{OK: false}` を受けたとき、`TaskDeleteAttempts <= DeleteTaskMaxRetries` の間は **`TaskCreated = true` を維持** し、`TaskDeleteRetryAtMs = NowMs + BackoffMs(base, max, attempt-1)` を設定して `CleanupErrors++` を記録する。`NextStep` は `nowMs < TaskDeleteRetryAtMs` の間 `ActionWait{WaitUntilMs: TaskDeleteRetryAtMs}` を返し（`Runner` は `sim.Clock` で待機）、到達後に同じスロットへ `ActionDeleteTask` を再発行する。
   - 再試行上限超過（`TaskDeleteAttempts > DeleteTaskMaxRetries`）時は、`TaskCreated = true` を偽へ書き換えずに `Failed = true`・`DesiredRunning = false` とし、新規の終端失敗相 `PhaseTeardownFailed` へ遷移する（`PhaseBackoff` での再起動もここで中断し、衝突する `CreateContainer` へ進まない）。`PhaseTeardownFailed` では `NextStep` が `ActionNone` を返し、`Runner.Run` は有限時間で非 `nil` エラーと残留フラグ付き `State` を返却し、`cmd/lk-node` は終了コード `1`（`cmd/lk-node/main.go:234-239`）で終了する。
   - `Runner` は `StartTask` 失敗エラーが `errors.Is(err, node.ErrTaskNotDeleted)` を満たす場合、`EvTaskStartFailed` に `TaskCreated = true` を載せて核へ伝え、`PhaseRollingBack` で `ActionDeleteTask`（再試行付き）を `ActionDeleteContainer` より先に実行する。
   - `spec/Nayutar/Node.lean` は `core/node/lifecycle` と 1 対 1 に更新し、`spec/Nayutar/Statements/Node.lean` への反映は [[0042]] の保護手順に従ってユーザー承認を経る。

3. **アダプタ起動時の残留タスクリコンサイル（`core/node/containerd`・`cmd/lk-node`）**
   - `CreateContainer` は全ランタイム共通でコンテナラベル `nayutar.io/managed-by = "nayutar-node"` および `nayutar.io/unit-id = spec.UnitID` を付与する（既存の `runc` 専用 `io.containerd.runc.v2.group` に依存しない）。
   - `Adapter` に起動時照合メソッド `ReconcileUnit(ctx, unitID, containerIDs)` を設ける（将来のノード常駐デーモン向けには名前空間全体を照合する専用入口を分離する）。`a.client.TaskService().List(cctx, &tasks.ListTasksRequest{})` で名前空間内のタスクを列挙し、対象ユニットの決定論的 `containerIDs` または `nayutar.io/unit-id == unitID` ラベルに一致する残留タスクだけを抽出する。
   - 抽出した残留タスクは `a.cfg.Clock` 上の有界再試行付きで冪等に `DeleteTask`（`WithProcessKill`、`NotFound` は成功）し、続けて当該 ID の残留コンテナも `DeleteContainer`（`WithSnapshotCleanup`、`NotFound` は成功）で回収する。一覧取得または削除が上限超過で失敗した場合は fail-closed にエラーを返し、ユニット起動へ進まない。`cmd/lk-node` は `ctrd.New` 直後かつ `Runner.Run` 前に `ReconcileUnit` を呼ぶ。

4. **検証方式**
   - **`nodesim` 障害注入（`testing/synctest`）**: `nodesim.World.DeleteTask`（`core/node/nodesim/sim.go:565-570`）を修正し、エラー注入時は `w.tasks` を削除しないようにする。一過性失敗回数指定（`FailDeleteTaskTransientCount` 等）と `StartTask` リーク失敗注入を追加し、（i）上限内の再試行成功で `DeleteContainer` が先行せず `AssertClean()`・`TraceHash` 決定論性を満たすこと、（ii）`PhaseBackoff` 中の一過性失敗が回復後に正常再起動すること、（iii）上限超過時に `PhaseTeardownFailed` へ遷移し `DeleteContainer`/`DelCNI`/`RemoveNetns` 違反ゼロかつハングせず終了すること、（iv）`StartTask` リーク時に `DeleteTask` → `DeleteContainer` 順で回収されること、および複数シード探索 `RunSeed` を検証する。
   - **Lean 4 / DRT**: `spec/Nayutar/Node.lean`・`Proofs/Node.lean`・`Drt/Node.lean` を更新し、既存 12 定理の維持に加え、再試行中の `TaskCreated` 保持・`PhaseTeardownFailed` での LIFO 非違反を証明し、`nayutar-drt node` と `lake comparator` を通す。
   - **アダプタ単体試験と実 `containerd` 結合試験**: `core/node/containerd/adapter_test.go` で追跡保持・`NotFound` 冪等性・`StartTask` リーク伝播・スコープ限定リコンサイルを検証する。さらに `core/node/containerd_linux_test.go`（`//go:build linux && containerd`、CI `node-containerd` ジョブ）で、（i）実 `Adapter` を包む障害注入ラッパによる一過性 `DeleteTask` 失敗からの再試行回復と `assertFullHostCleanup`、（ii）二重 `DeleteTask` の `NotFound` 冪等性、（iii）事前作成・起動した残留タスク＋コンテナを `ReconcileUnit` で回収しつつ同一名前空間の別ユニット稼働中タスクに影響しないことを検証する。

## 根拠（調査結果・出典）

### 内部不変条件とコード上の事実

- **削除前追跡破棄と無再試行**: `core/node/containerd/adapter.go:448-454`（`lookupTask` が `delete(a.tasks, containerID)` を先行実行）、`core/node/containerd/adapter.go:494-509`（`DeleteTask` が 1 回限り実行）。
- **`StartTask` 部分失敗のエラー破棄**: `core/node/containerd/adapter.go:405-427`（特に `:412-417` の `_, _ = task.Delete(...)`）、`core/node/runner.go:308-311`、`core/node/lifecycle/lifecycle.go:663-670`。
- **ライフサイクル核の失敗無視**: `core/node/runner.go:343-352`、`core/node/lifecycle/lifecycle.go:778-794`、`spec/Nayutar/Node.lean:583-592`。
- **`nodesim` でのリーク隠蔽**: `core/node/nodesim/sim.go:565-570`（エラー返却前に `w.tasks` を消去）、`core/node/nodesim/sim.go:280-285,356-361,579-581`（本来は残存タスクに対する `DeleteContainer`/`DelCNI`/`RemoveNetns` を違反検出する設計）。
- **決定論的コンテナ ID による再起動時衝突**: `core/node/interfaces.go:47-62`（`ContainerID(unitID, containerName)`）、`core/node/lifecycle/lifecycle.go:371-387`（`PhaseBackoff` からの再作成）。
- **既存保護定理との整合**: `spec/Nayutar/Statements/Node.lean:12-61` の `delete_container_requires_task_stopped`・`del_cni_reverse_and_safe`・`remove_netns_requires_clean_stack`・`stopped_has_no_leaks` は、`TaskCreated = true` のまま下位解放へ進まないこと、および `PhaseStopped` が真に無リークであることを要求する。`TaskCreated = true` を維持して再試行し、上限超過時は `PhaseStopped` ではなく `PhaseTeardownFailed` で停止することで、これらの形式性質を空洞化せずに保てる。飽和バックオフの有界性・単調性は既存の `backoff_bounded_and_monotone`（`Statements/Node.lean:124-128`）をそのまま流用できる。
- **シミュレーション時計への隔離**: `core/node/runner.go:221-241` と `core/sim/clock.go` の `sim.Clock` 契約（[[0015]]・[[0032]]）により、待機を `ActionWait` として核から返すことで `testing/synctest` 上の決定論性を維持できる。

### 一次情報（依存ソース `containerd v2.3.7` / `errdefs v1.0.0` および `search_web` による確認）

- **containerd の `Task.Delete`・`WithProcessKill`・`FailedPrecondition`・`NotFound` 契約**: containerd はタスク削除前に停止状態を要求し（未停止時は `FailedPrecondition`）、`WithProcessKill` は削除前にプロセス群を強制終了する。既に削除済み・shim 終了済みの場合は `NotFound` を返すため、`errdefs.IsNotFound(err)` を成功扱いにするのが冪等削除の前提である。
  - query: `containerd client Task Delete WithProcessKill NotFound FailedPrecondition error` / domain: `github.com/containerd` / source:
    - `https://github.com/containerd/containerd/blob/v2.3.7/client/task.go#L372-L441`（`Task.Delete`: `NotFound` 返却 `L383-L386`、未停止時 `ErrFailedPrecondition` `L393-L408`、`TaskService().Delete` `L423-L428`）
    - `https://github.com/containerd/containerd/blob/v2.3.7/plugins/services/tasks/local.go#L318-L343`（`local.Delete`: タスク不在時 `codes.NotFound`）
    - `https://github.com/containerd/errdefs/blob/v1.0.0/errors.go#L133-L136`（`errdefs.IsNotFound`）
  - query: `"WithProcessKill" "task.Delete" "IsNotFound" containerd/containerd client/task.go` / domain: `github.com/containerd` / source:
    - `https://github.com/containerd/containerd/blob/v2.3.7/client/task_opts.go#L147-L182`（`WithProcessKill`: `SIGKILL` + `WithKillAll`、`IsNotFound`/`IsFailedPrecondition` 処理と終了待機）
    - `https://github.com/containerd/containerd/blob/v2.3.7/docs/getting-started.md#L480-L485`（`task.Delete(ctx)` の終了ステータス取得）
  - query: `site:containerd.io "task.Delete" OR "WithProcessKill" OR "getting-started"` / domain: `containerd.io` / citation: Getting Started with containerd（`containerd.io`、正規 URL 未確認 — `search_web` がリダイレクトのみ返却）
- **Runtime v2 shim の Task Service とスナップショット解放順序**: Runtime v2 では各コンテナ/サンドボックスを shim が駆動し、タスク削除・コンテナメタデータ削除を経て参照が切れたスナップショットが回収可能になる。
  - query: `containerd task delete lifecycle shim v2 container delete snapshot` / domain: `containerd.io` & `github.com/containerd` / source & citation:
    - `https://github.com/containerd/containerd/blob/v2.3.7/docs/runtime-v2.md#L1-L18` および `https://github.com/containerd/containerd/blob/v2.3.7/docs/runtime-v2.md#L477-L491`（Runtime v2 shim 構造と `TaskService.DeleteRequest` → `ShutdownRequest` → shim `delete` → バンドル削除の順序）
    - `https://github.com/containerd/containerd/blob/v2.3.7/client/container.go#L184-L204`（`container.Delete`: 稼働中タスク存在時は `ErrFailedPrecondition`、削除オプション実行後にコンテナメタデータ削除）
    - `https://github.com/containerd/containerd/blob/v2.3.7/client/container_opts.go#L223-L238`（`WithSnapshotCleanup`: コンテナの rootfs スナップショット削除）
    - `https://github.com/containerd/containerd/blob/v2.3.7/docs/garbage-collection.md#L85-L94`（コンテナからスナップショットへの自然参照と GC）
    - containerd Runtime v2 / Lifecycle Documentation（`containerd.io`、正規 URL 未確認 — `search_web` がリダイレクトのみ返却）
- **名前空間スコープでのタスク列挙と孤立タスク照合**: containerd API は `namespaces.WithNamespace` で名前空間に閉じ、異常停止後の孤立タスクは `TaskService().List` で列挙してコンテナ一覧と突き合わせ、明示的に `task.Delete(WithProcessKill)` で回収する。
  - query: `containerd client TaskService List tasks namespace orphan reconcile` / domain: `github.com/containerd` / source:
    - `https://github.com/containerd/containerd/blob/v2.3.7/pkg/namespaces/context.go#L37-L43` および `https://github.com/containerd/containerd/blob/v2.3.7/docs/namespaces.md#L12-L26`（`namespaces.WithNamespace` によるコンテキスト・gRPC/ttrpc 名前空間設定）
    - `https://github.com/containerd/containerd/blob/v2.3.7/client/client.go#L738-L746`（`Client.TaskService()`）
    - `https://github.com/containerd/containerd/blob/v2.3.7/plugins/services/tasks/local.go#L426-L434`（`local.List` → `v2Runtime.Tasks(ctx, false)`）
    - `https://github.com/containerd/containerd/blob/v2.3.7/core/runtime/v2/task_manager.go#L273-L288` および `https://github.com/containerd/containerd/blob/v2.3.7/core/runtime/nsmap.go#L66-L91`（`TaskManager.Tasks` → `NSMap.GetAll(ctx, false)` による呼び出し元名前空間限定列挙）

## 検討した代替案

1. **`core/node/containerd` アダプタ内部だけで再試行し、純粋核 `core/node/lifecycle` は現状維持とする案**
   - **不採用理由**: `nodesim.World` は `node.Runtime` を直接実装するため、再試行と待機が `nodesim`・Lean モデル・DRT の検証対象から外れる。さらに、アダプタ内の再試行上限を超えた場合に `lifecycle` が引き続き `TaskCreated = false` へ書き換えて `DeleteContainer` や `PhaseBackoff` 再作成へ進んでしまい、形式仕様上の `stopped_has_no_leaks` が実体と乖離する。
2. **`DeleteTask` が成功するまで無期限に再試行し続ける案**
   - **不採用理由**: containerd デーモンの永続停止やカーネル D-state により `Runner.Run` と `lk-node` が終了できなくなり、有限時間クリーンアップ契約（`core/node/runner.go:19,116-117`）と上位プロセス監視による回復を阻害する。
3. **起動時リコンサイルを行わず、インプロセス再試行のみで完結させる案**
   - **不採用理由**: `lk-node` 自体が `SIGKILL`/OOM で落ちた場合や `PhaseTeardownFailed` 終了後に containerd が復旧した場合に残留タスクとコンテナが消えず、決定論的 `ContainerID` の衝突により次回起動の `CreateContainer` が失敗し続ける。
4. **起動時リコンサイルで名前空間内の全タスクを無条件に削除する案**
   - **不採用理由**: 既定名前空間 `nayutar` を複数ユニット（複数 `lk-node` プロセスや結合試験）が共有する構成で、無関係な稼働中ユニットのタスクを誤って終了させる危険がある。ユニット単位の決定論的 `ContainerID` と `nayutar.io/unit-id` ラベルで照合範囲を絞る必要がある。

## 影響とトレードオフ

- **得るもの**: 一過性の `DeleteTask` 失敗や `StartTask` 部分失敗から決定論的バックオフ再試行で自動回復でき、タスク残存中の `DeleteContainer`/再起動衝突を純粋核レベルで防止できる。永続失敗時もリークを隠さず `PhaseTeardownFailed` で fail-closed に終了し、次回の起動時リコンサイルで残留タスクとコンテナを回収できる。
- **失うもの**: `core/node/lifecycle`・`spec/Nayutar/Node.lean`・`spec/Nayutar/Statements/Node.lean`・`core/node/nodesim` にわたる変更が必要となり、保護モデル変更のため [[0042]] に基づくユーザー承認と証明・DRT 更新コストが発生する。また永続障害時には最大約 1.5 秒（既定 `100+200+400+800` ms）＋各回 RPC タイムアウト分の停止遅延が増える。
- **引き受けるリスク**: `PhaseTeardownFailed` で停止した直後は下位のコンテナ・CNI IPAM・netns も保持されたままとなる（タスク残存中に下位を剥がす LIFO 違反を避けるため）。次回起動前の外部手動介入または同一ユニットの再起動リコンサイルに回収を委ねる構造であり、ノード常駐デーモンによる周期スイープ導入までは未起動ユニットの残留資源が残る可能性がある。また、`ReconcileUnit` のラベル付与前の旧バージョンが残したタスクは決定論的 `ContainerID` 一致でのみ拾える。
- **今後の検証ゲート**: （1）`go test ./...` で `core/node/lifecycle`・`core/node/runner_test.go`・`core/node/nodesim`（`TestSimCampaignZeroLeaks` 含む）・`core/node/containerd` の全試験が `t.Skip` ゼロで合格すること、（2）ユーザー承認後に `(cd spec && lake build && lake comparator)` と `go test -tags drt ./core/drt/...` が通ること、（3）CI の `node-containerd` ジョブ（`go test -tags containerd ./core/node/...`）で一過性削除失敗回復・`NotFound` 冪等性・`ReconcileUnit` の隔離回収が実 containerd v2.3.7 上で合格すること。
- **未確認事項**: （1）本 ADR 起票時点では実装・試験は未着手であり、Lean 保護モデル変更のコンパイル・証明・DRT・実 `containerd` 結合試験は未実行である。（2）`github.com/containerd/containerd/v2@v2.3.7` および `github.com/containerd/errdefs@v1.0.0` の依存ソースから `Task.Delete`・`WithProcessKill`・`FailedPrecondition`・`NotFound`・`Container.Delete`・`WithSnapshotCleanup`・`WithNamespace`・`TaskService().List` の名前空間スコープは確認済みだが、`containerd.io` サイト上のドキュメント（Getting Started / Runtime v2 関連ページ）の正規 URL は `search_web` がリダイレクトのみを返したため未確認である。また、異常停止後の孤立タスクをコンテナ一覧と突き合わせて回収する手順自体は containerd の既定挙動ではなく本 ADR 側のリコンサイル設計であり、`containerd v2.3.7` 実機における shim 固着時の正確な gRPC ステータスコードは実装時の実機結合試験で確認する。（3）`DeleteContainer`・`DelCNI`・`RemoveNetns` 側の一過性失敗再試行は本 ADR の範囲外とし、必要なら個別 ADR で検討する。

## 関連ADR

- [[0014]]: CRI を使わず containerd の Go クライアントをノードから直接駆動する大枠の決定。
- [[0015]]: 外部作用をシミュレーション用インターフェースへ隔離する前提（本 ADR の再試行待機を `sim.Clock` 経由とする根拠）。
- [[0031]]: 本 ADR が依存する 3 層 `core/node` 構成・厳密 LIFO 解放・`containerd v2.3.7` アダプタと `nodesim`・実機結合試験の実現方式。
- [[0032]]: `core/sim` の `Clock` と決定論的実行の実現方式。
- [[0042]]: `Statements` から推移的に import される `spec/Nayutar/Node.lean` の保護規則（本 ADR の実装時にユーザー承認を要する理由）。
- [[0089]]: 本 ADR が依存する対等複数コンテナ・決定論的 `ContainerID(unitID, containerName)`・逆順ティアダウンと `lk-node` 構成。
