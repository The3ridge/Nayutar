---
title: スケールのシナリオ（S29）は、観測済みの世代が追いついて収束したあとの replicas と currentUnits を比べ、収束の途中は比べない
status: proposed
date: 2026-12-05
depends-on: ["0041", "0047", "0048"]
---

# 0085: スケールのシナリオ（S29）は、観測済みの世代が追いついて収束したあとの replicas と currentUnits を比べ、収束の途中は比べない

## コンテキスト

[[0048]] は差分オラクル（`core/k8sdiff`）の既知の欠陥 6 として、S29（`TestK8sDiff_S29_WorkloadScaleUpAndDownConvergence`）について 2 つを挙げた。Kubernetes 側の値は、`readyReplicas` が期待値に一致するまで待つ関数の戻り値なので、待ちが成功すれば必ず期待値になる。しかも比べているのは Kubernetes の `readyReplicas` と Nayutar の `status.currentUnits` で、別の量である。

[[0048]] 決定 2 は欠陥の解消を求めるが、S29 が何を待ち、どの量どうしを比べるかは決めていない。候補は、`readyReplicas` のまま待ち方だけを直す、`replicas`（存在する Pod の数）と `currentUnits` を比べる、の 2 つだった。所有者は 2026-12-04 に後者を選んだ。本 ADR はその内容と、この比較では見つけられないものを記録する。

## 決定

**S29 は、Kubernetes の ReplicaSet の `status.replicas` と、Nayutar の workload の `status.currentUnits` を比べる。どちらも、コントローラが最新の spec を処理し終えて値が落ち着いたあとの観測値である。**

1. **比べる量。** Kubernetes 側は `status.replicas`、Nayutar 側は `status.currentUnits`。どちらも「いま存在する複製の数」であり、準備完了（ready）の数ではない。`readyReplicas` は比べない。
2. **Kubernetes 側の待ち方。** 期待する数を待ちの条件に入れない。次の 2 つが成り立つまで条件待ちをする。
   - `status.observedGeneration == metadata.generation`（コントローラが最新の spec を処理した）。
   - `status.replicas` が、その ReplicaSet の削除中でない Pod の数と一致し、連続する 3 回の読み取りで変わらない。
   
   待ちが返すのは、そのとき読んだ `status.replicas` である。期待値の定数ではない。
3. **比べる時点。** 3 へ増やしたあとと、1 へ減らしたあとの 2 点で比べる。増減の途中の値は比べない。
4. **Kubernetes 側のオブジェクトは `k8smap` で作る。** ReplicaSet は Nayutar の workload から `k8smap.ToKRM` で作り、スケールは `spec.replicas` の merge patch で行う。

**本 ADR が決めないこと。** 準備完了の数（`readyReplicas`・`availableReplicas`）に対応する Nayutar の量の比較。スケールダウンでどの複製を消すかの順序。ローリング更新。

## 根拠（調査結果・出典）

### (a) リポジトリの事実（2026-12-05 に確認）

- S29 の待ちは `Eventually`（25 秒、200 ミリ秒間隔）で、`observedGeneration`・削除中でない Pod の数・`status.replicas` の一致と、3 回連続の安定を見る（`core/k8sdiff/scenarios_k8sdiff_test.go` の S29 本体）。待ちの条件に 3 や 1 は現れない。
- [[0048]] の根拠節の既知の欠陥 6 が、元の実装の問題を記録している。

### (b) 実行した検証（手元の kind v1.37.0 クラスタ。[[0048]] 決定 2 の根拠には使わない）

- S29 を含むスイートは、ワークフローのスイートのステップを抜き出して流し、2 回とも全件合格した（2026-12-04、当時 32 本）。
- 差分レビュー（2026-12-04）は、Nayutar 側で `currentUnits` に目標の数（`desiredUnits`）をそのまま書く製品の変異が、この比較を通ることを示した。収束した時点では、正しい実装でも 2 つの値は等しいからである。

### (c) 外部の資料（2026-12-04 の調査。検索結果が引用した公式ページの記述であり、ページ本文は開いていない）

- `ReplicaSetStatus` の `replicas` は削除中でない Pod を数える。`readyReplicas` は Ready の Pod、`availableReplicas` は `minReadySeconds` 以上 Ready の Pod を数える。`terminatingReplicas` は `deletionTimestamp` を持つ Pod を数え、機能ゲート `DeploymentReplicaSetTerminatingReplicas` は v1.35〜v1.37 でベータ（既定で有効）である（<https://kubernetes.io/docs/concepts/workloads/controllers/replicaset/>、API リファレンスの `ReplicaSetStatus`、機能ゲートの一覧）。
- `metadata.generation` は spec の変更で増え、`status.observedGeneration` はコントローラが処理した最新の世代である。`observedGeneration == generation` が Pod の存在や Ready を保証しない、と明記した一次資料は見つけていない（これは上の 2 つの定義からの推論である）。決定 2 が `observedGeneration` だけで待たず、Pod の数との一致と安定も見るのは、このためである。
- コントローラは非同期で、状態は最終的に目標へ収束する（<https://kubernetes.io/docs/concepts/architecture/controller/>）。スケールの途中に、決まった順で現れる status の遷移を定めた一次資料は見つけていない。決定 3 が途中を比べないのは、このためである。
- スケールダウンで消す Pod の順序は best-effort である（未スケジュール、Pending、Not Ready、`controller.kubernetes.io/pod-deletion-cost`、新しい Pod の順）。`PodDeletionCost` は v1.22 からベータのままで、GA ではない。

## 検討した代替案

- **`readyReplicas` のまま、待ち方だけを直す**：Kubernetes の利用者がふつう見る量である。しかし、Nayutar の `currentUnits` は準備完了の数ではないので、別の量を比べる欠陥が残る。KWOK の偽ノードの上の Pod が Ready になるかは KWOK のステージで決まり、製品の挙動ではない。所有者はこれを選ばなかった。
- **`observedGeneration == generation` だけで待つ**：条件が 1 つで済む。しかし、これはコントローラが spec を処理したことしか言わない。Pod の作成や削除が API に現れきる前に読むと、値が揺れる。採らない。
- **増減の途中の値も比べる**：`currentUnits` に目標の数を書くだけの実装を見つけられる可能性がある。しかし、途中の値は両側とも競合で決まり、同じ列になる保証が無い。比べれば偽陽性が出て、[[0018]] 決定 1 の「偽陽性 0 件」を満たせない。採らない。
- **`terminatingReplicas` も比べる**：削除中の数まで見られる。しかし、ベータの機能ゲートに依存し、Nayutar に対応する量が無い。採らない。

## 影響とトレードオフ

- 欠陥 6 の 2 点（待ちの条件が値を決めてしまうこと、別の量の比較であること）は無くなる。
- **この比較では、`currentUnits` を実際の unit の数からではなく目標の数から書く誤りを見つけられない**（根拠 (b)）。これは収束後の値だけを比べることの帰結であり、直すには途中の観測が要る。その誤りは、Nayutar 側の試験（コントローラの単体試験と `clustersim`）で見つけるものとし、差分オラクルには求めない。
- 3 回連続の安定を待つので、S29 は少なくとも 400 ミリ秒ぶん長くなる。
- (b) の合格は手元のクラスタのものである。[[0048]] 決定 2 が求める CI の実クラスタでの合格と記録は、まだ無い。

## 関連ADR

- [[0041]]：シナリオの領域配分と `EQUIV` の比較。
- [[0047]]：`k8smap` による写像。
- [[0048]]：既知の欠陥 6 と、実装済みの扱いに戻す条件。
- [[0018]]：偽陽性 0 件の合格条件。
