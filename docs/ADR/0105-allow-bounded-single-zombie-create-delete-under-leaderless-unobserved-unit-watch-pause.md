---
title: リーダ不在の複数 workload コントローラ下で unobserved 摂動が unit watch を停止した揺らぎなし実行に限り、desired から undesired へ遷移する unit へ作成・削除 +1/+1 の余裕を許す
status: accepted
date: 2026-12-07
depends-on: ["0063", "0073", "0074", "0094"]
---

# 0105: リーダ不在の複数 workload コントローラ下で unobserved 摂動が unit watch を停止した揺らぎなし実行に限り、desired から undesired へ遷移する unit へ作成・削除 +1/+1 の余裕を許す

## コンテキスト

[[0074]] は、`clustersim` の摂動計画と参照実行の揺らぎのない実行について、シナリオの管理者書き込み列（台本）から導いた `(group, kind, name)` ごとの上限 `ObjectOpBound{MaxCreates, MaxDeletes}` で成功した作成と削除の回数を判定する。同 ADR の「影響とトレードオフ」の撤退条件は、**予定の上限を超える正当な操作（正しい核が超過する場面）が見つかった場合、「望まれる」の定義を直すか、判定の対象・上限を新しい ADR で狭め直す**ことを明記している。

[[0094]] により `ReconcileWorkload` が既存 `unit` の更新と退役葉削除を 1 ステップの `ApplyExact` に統合した結果、`multi-workload-contention` シナリオ（テナント `alpha` にリーダ不在の active-active な `RoleWorkload` コントローラ `wl-a`・`wl-b` の 2 本と `unit-placement` を配置；台本は `t=5ms` に `web` を `replicas=3` で作成、`t=45ms` に `replicas=2` へ縮小、`t=95ms` に `replicas=1` へ縮小、静止点 `QuiescenceMs=97`）の揺らぎなし参照実行で `wl-a` が `create(web-1)`（`t=12ms`）と `delete(web-1)`（`t=108ms`）の両方に勝つようになった。これにより [[0063]] の `GeneratePerturbationPlans` は、`wl-b` 自身の書き込みで除外されない新しい `PerturbationUnobserved` 計画 `unobserved/wl-b/work.nayutar/unit/web-1/create-delete/f319ed86b882` を生成する。

この計画の揺らぎなし実行（シード `90001`）では、参照実行および他の 44/45 計画は [[0074]] の厳密上限を満たし、本計画自身も正常収束（`outcome=CONVERGED`、[[0066]] の `specRank` 違反 0 件）するにもかかわらず、`work.nayutar/unit/web-2` だけが `creates=2 (max 1), deletes=2 (max 1)` を記録する。実測トレースは次のとおりである。

1. `t=13ms`: `f319ed86b882` が発火し、`wl-b` の `(alpha, work.nayutar, unit)` スナップショット（[[0073]]）を静止点 `t=97ms` まで凍結する（`workload` の watch は停止しない）。
2. `t=44ms`: `wl-b`（`seq=2`）が最新の `web`（`rev=14, replicas=3`）と凍結された `unit` スナップショット（`[web-0]`）を読み、`specActions = [Apply(web-1, CreateOnly), Apply(web-2, CreateOnly)]` を計画する。
3. `t=45ms`: 管理者が `web` を `replicas=2`（`v2Tpl`）へ更新し、`web-2` が `desired -> undesired` へ遷移する。
4. `t=46ms`: `wl-b` が `Apply(web-1, CreateOnly)` を発行し、既存のため競合する。
5. `t=49..51ms`: `wl-a`（`seq=8`）が `applyExact(web-0)`・`applyExact(web-1)`・`delete(web-2)` を実行する（`deletes(web-2) = 1`）。
6. `t=52ms`: `wl-b` がバックオフ後に `recomputeForUnit(web-1)` を実行し、`web`（`rev=25, replicas=2`）を観測して `web-1` を中止する（`ok=false`）。
7. `t=54..55ms`: `wl-b` は `specActions[1] = Apply(web-2, CreateOnly)` へ進み、同一パス `seq=2` の初回入力 `rev=14`（`replicas=3`）と凍結 `unit` スナップショット（`web-2` 不在）を使って発行する。`wl-a` が `t=51ms` に `web-2` を削除済みのため `CreateOnly` が成功し、`creates(web-2) = 2` となる（ゾンビ再作成）。
8. `t=58ms`: `wl-a` が再作成された `web-2` を削除し（`deletes(web-2) = 2`）、最終的に正しい状態へ収束する。

これは `ApplyExact` や純粋調整核の欠陥ではなく、リーダ不在の複数 `RoleWorkload` 構成・種別単位の遅延スナップショット（[[0073]]）・`CreateOnly` による不在作成・初回入力と対象単位 RoC 再試行入力の分離（[[0051]]・`TestCtrlCoreInitialVsRetryInputsSeparation`）の組合せから正当に発生しうる現象である。よって [[0074]] の撤退条件を発動し、[[0074]] 本体の既存行は変更せず、本 ADR で最も狭い上界を定義する。

## 決定

[[0074]] の基本判定規則は維持し、`core/sim/clustersim` の揺らぎなし上限判定に純粋関数 `EffectiveJitterFreeBounds(base, script, controllers, defaultTenant, plan)` を導入する。`RunEvaluatedControllerSim` は `CheckJitterFreeBounds && cfg.JitterFree` のとき、`simRes.Perturbation.Triggered` が真の場合に限り `cfg.Plan` を渡し（未発火時は `nil`）、`EffectiveJitterFreeBounds` の結果に対して `CheckJitterFreeBounds` を実行する。

1. **余裕 0（[[0074]] の厳密上限そのまま）を維持する範囲**：
   - 参照実行（`plan == nil`）および未発火の摂動計画（`!simRes.Perturbation.Triggered`）。
   - 単一 `RoleWorkload` 構成（対象テナントに属する `RoleWorkload` コントローラ数 `K <= 1`）。
   - `PerturbationIntermediate` 計画（および `PerturbationNone`）。
   - 停止対象が `work.nayutar/unit` 以外の watch（例：`work.nayutar/workload`）である計画。
   - 停止対象コントローラが `RoleWorkload` 以外（例：`RolePlacement`）である計画、または `plan.Kind.Tenant` がそのコントローラのテナントと一致しない計画。
   - `work.nayutar/unit` 以外のオブジェクト。
   - 管理者台本中で一度も `desired -> undesired` 遷移を起こしていない `unit`（例：常に望まれる `web-0`、あるいは `AdminApplyUnit` で初期に余分作成されたあとに `desired` となり縮小されない `unit`）。

2. **+1 / +1 の余裕を許す唯一の条件と式**：
   次のすべてを満たすとき、かつそのときに限り、基本台本上限 `base[obj]` に `MaxCreates += 1`・`MaxDeletes += 1` を加える（元の `base` マップは変更しない）。
   - 摂動計画 `plan` が実際に発火済み（`Triggered == true`）かつ `plan.Family == PerturbationUnobserved`。
   - `plan.Kind.Group == "work.nayutar"` かつ `plan.Kind.Kind == "unit"`。
   - `plan.Controller` に一致する `RoleWorkload` コントローラがテナント `T`（非空）に存在し、`plan.Kind.Tenant` が非空なら `plan.Kind.Tenant == T`。
   - 同一テナント `T` に属する `RoleWorkload` コントローラ数 `K >= 2`。
   - `obj.Group == "work.nayutar"` かつ `obj.Kind == "unit"`。
   - `base[obj].MaxCreates >= 1 && base[obj].MaxDeletes >= 1` かつ、台本 `script` 上の `AdminWrite` 列（時刻安定ソート後）において `obj` が `desired == true` から `desired == false` へ少なくとも 1 回遷移している。

3. **無制限緩和の禁止と陽性対照の維持**：
   - 余裕は停止された 1 体のレプリカに対する `+1 / +1` に固定する（例：`multi-workload-contention` の `web-2` は `{MaxCreates: 2, MaxDeletes: 2}` となり、`creates=3` または `deletes=3` は引き続き失敗、`web-0` は `{MaxCreates: 1, MaxDeletes: 0}` のまま）。
   - `ExtraDeleteCreateOnRestart` の陽性対照は、単一 `RoleWorkload` かつ `PerturbationIntermediate` であるため余裕 0 のまま失敗し続ける。
   - もし将来、リーダ不在の複数 `unit` 縮小サイクルや 3 本以上の同時停止で `+1 / +1` を超える正当な事象が現れた場合は、本 ADR を無断で緩めず改めて ADR を起票する。

## 根拠（調査結果・出典）

本決定はすべて Nayutar 内部の仕様不変条件と実測結果に基づく。

1. **種別単位スナップショット凍結の帰結（[[0073]]）**：`PerturbationUnobserved` が停止するのは単一 `unit` ではなく `(tenant, work.nayutar, unit)` 種別全体のスナップショットである。そのため `plan.Object` が `web-1` であっても、同一テナントの兄弟 `unit`（`web-2`）の不在像が凍結される。
2. **`CreateOnly` と `desired -> undesired` 遷移の必要条件**：ゾンビ再作成が成立するには、停止中コントローラ `c_paused` が「`obj` が望まれ、かつ不在である」像から `Apply(obj, CreateOnly)` を計画したのち、別レプリカ `c_peer`（`K >= 2` が必要）が `obj` を作成し、さらに台本の `desired -> undesired` 遷移を受けて `c_peer` が `obj` を削除して不在に戻す必要がある。`obj` が常に `desired` である場合、`c_peer` は正当には `obj` を削除せず、`CreateOnly` は `ErrExists` で拒否されるため超過は起きない。同様に `AdminApplyUnit` による初期余分 `unit` が後に `desired` になっただけのケース（`desired -> undesired` 遷移なし）でも `MaxCreates == 1 && MaxDeletes == 1` となりうるが、`desired -> undesired` 遷移の直接判定により余裕 0 に閉じられる。
3. **初回入力と再試行入力の分離（[[0051]]・`core/sim/clustersim/ctrl_core_unit_test.go:586-592`）**：`ExecuteWorkloadReconcile` の `recomputeForUnit` は競合した対象 `unit` の RoC 再試行内だけで親 `workload` を読み直し、後続の兄弟 `specActions` の初回書き込みには同パスの初回観測 `initialInputs` を保持する。`TestCtrlCoreInitialVsRetryInputsSeparation` がこの性質を直接固定している。
4. **[[0074]] の撤退条件との整合**：[[0074]] は正当な核が上限を超える場面が見つかった場合に新しい ADR で範囲または上界を絞り直すことを定めており、本決定は [[0074]] を置換（`supersedes`）せず、既存の参照実行・単一コントローラ・`PerturbationIntermediate` 判定を 1 ビットも緩めない。
5. **実測値**：`multi-workload-contention` において、`monotone-evict-k201`（34/34 計画）・`reverting-lifecycle`（37/37 計画）・`multi-workload-contention` 参照実行および他 44/45 計画は余裕 0 で合格し、ADR 0065 カバレッジ 9 指標は全合格、ADR 0066 `specRank` 監視は `preRecoveryRecorded=17308 violations=0` であった。

## 検討した代替案

1. **`MultiWorkloadContentionScenario` の `AtMs: 45` やシードをずらす案（不採用）**：問題のリーダ不在ゾンビ再作成の性質を変えずに特定の競合窓だけを隠すものであり、将来のタイミング変化で再発する。オラクルを都合よく避けるべきではない。
2. **`ExecuteWorkloadReconcile` で `recomputeForUnit` の再読込結果を後続の兄弟 `specActions` へ伝播させる案（不採用）**：既存の `TestCtrlCoreInitialVsRetryInputsSeparation` に反し、[[0051]] の RoC 再試行境界を変える。しかも、`wl-b` が `web-1` で競合しない順序（例：`web-2` を先に書く順序や単独 `web-2` 作成パス）では `t=44ms` 読込 → `t=45ms` 縮小 → `t=51ms` 削除 → `t=54ms` `CreateOnly` で依然としてゾンビ再作成が起きるため、根本的にリーダ不在構成では消えない。
3. **`CheckJitterFreeBounds` 全体を `PerturbationUnobserved` または `multi-workload-contention` から外す案（不採用）**：`web-0`（常に望まれる `unit`）への破壊的削除・再作成や、`web-2` での 3 回以上の反復作成・削除（振動バグ）を見逃す。
4. **リーダ選出を導入して `K >= 2` の同時書き込みを禁止する案（本 ADR の範囲外）**：リーダ不在 active-active のまま収束と範囲分離を検証するのが `multi-workload-contention` の目的であり、運用時のリーダ選出設計は別 ADR の主題である。

## 影響とトレードオフ

- **得るもの**：
  - 参照実行・単一コントローラ・`PerturbationIntermediate`・未発火計画・常に望まれる `unit` に対する [[0074]] の厳密な 0 余裕判定を完全に維持しつつ、[[0094]] 導入後に露出した正当な 1 回のリーダ不在ゾンビ再作成を偽陽性なく許容できる。
  - `desired -> undesired` 遷移の判定を `ComputeScriptBounds` と同一の内部ヘルパ `computeScriptBoundsAndTransitions` で共有するため、望む集合の二重実装を増やさない。
- **失うもの・引き受けるリスク**：
  - 複数 `RoleWorkload` 構成で `unit` watch の `PerturbationUnobserved` 計画が実際に発火した実行に限り、`desired -> undesired` 遷移を持つ `unit` の 1 回だけの不要な作成＋削除（上限内）を検出できない。2 回目以降（`+2`）および常に望まれる `unit` への 1 回目の不要削除は引き続き即座に失敗する。
  - `ComputeScriptBounds` 単独ではなく `EffectiveJitterFreeBounds` が `controllers`・`defaultTenant`・`plan` を受け取るようになるが、純粋関数であり決定性は変わらない。
- **今後の検証ゲート**：
  - `core/sim/clustersim/ctrl_core_unit_test.go` のユニット試験で全条件行列（`plan == nil`、単一レプリカ、`PerturbationIntermediate`、非 `unit` watch、非 `RoleWorkload`、テナント不一致、非 `unit` オブジェクト、`AdminApplyUnit` 先行で `desired -> undesired` なしの `unit`、常時 `desired` な `web-0`、縮小される `web-2` の `+1/+1` 許容および `+2` 拒否、元 `base` マップ非破壊）を検証する。
  - `TestControllerClusterSimUnifiedGateSuite` の全シナリオ・全計画が合格し、`ADR0074_ExtraDeleteCreateOnRestartCaught` が引き続き失敗（変異検出）することを確認する。

## 関連ADR

- [[0051]]: コントローラ SDK 契約（クライアント境界の `InScope`、RoC 再試行、純粋核と外殻の分離）。
- [[0062]]: `Backend` ラッパ境界でのコルーチン実行と書き込み計測位置。
- [[0063]]: 揺らぎなし参照実行からの `intermediate` / `unobserved` 摂動計画の生成。
- [[0064]]: 回復フェーズでのイベント予算と静止による収束判定。
- [[0069]]: 製品 Runner と `clustersim` ハーネスで共有する `RunnerCore`。
- [[0073]]: コントローラ別・種別別の単調遅延スナップショットと watch 通知配信。
- [[0074]]: 台本由来のオブジェクト別作成・削除上限および本 ADR が発動した撤退条件。
- [[0094]]: `ApplyExact` 入口と `workload` コントローラの 1 ステップ収束。
