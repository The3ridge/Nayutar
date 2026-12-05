---
title: Kubernetes 側のノード故障を、テストが書く taint や Lease の失効ではなく、KWOK が保持する Ready 条件で駆動する
status: accepted
date: 2026-11-30
depends-on: ["0018", "0041", "0048"]
---

# 0060: Kubernetes 側のノード故障を、テストが書く taint や Lease の失効ではなく、KWOK が保持する Ready 条件で駆動する

## コンテキスト

[[0041]] 決定 4 は、死活退避を短い明示 `tolerationSeconds` で検証し、その契機を次のように書く。

> KWOK の Lease 更新停止／条件遷移で `node.kubernetes.io/not-ready:NoExecute`・`unreachable:NoExecute` による退避を決定論的に検証する

[[0041]] は `accepted` である。

実装（S31・S32）はこれと違う。テストが偽ノードの `Ready=False` と `node.kubernetes.io/not-ready:NoExecute` の taint を merge patch で直接書いている（`core/k8sdiff/k8sclient_k8sdiff.go:710-758` の `SetKWOKNodeStatus`、呼び出しは `core/k8sdiff/scenarios_k8sdiff_test.go:3283` と `:3454`）。[[0048]] 既知の欠陥 3 はこれを挙げ、予測として「固定した `stage-fast.yaml` の `node-initialize` が条件を書き直す」と書いた（[[0048]] は、取得した `stage-fast.yaml` の selector と遅延を読んでいる。Kubernetes のコントローラと KWOK のコードは開いていない）。決定 2 (b) は、[[0041]] が名指しした方法（「KWOK での退避の駆動」）を別の方法に変えるなら [[0041]] に依存する ADR を起票せよと求める。本 ADR がそれである。

2026-11-30 に Kubernetes v1.37.0 と KWOK v0.8.0 のソースを読んだ。分かったことは次のとおりである（出典は根拠節）。

- テストが書く方式は、KWOK とコントローラの両方に打ち消される見込みである。
- 「Lease 更新を 1 台だけ止める」文書化された手段は KWOK に見つからなかった。
- 検出の連鎖は `Ready=False`（猶予なし）と `Ready=Unknown`（既定 50 秒の猶予）で別物である。
- Kubernetes の admission `TaintNodesByCondition` は、作られるすべての Node に `not-ready:NoSchedule` を付ける。故障の待ちは、これと区別できなければならない。

決める範囲は、Kubernetes 側でノード故障をどう起こすか、だけである。両系の何を比べるか、Nayutar 側がどの経路を通るかは [[0061]] が決める。

## 決定

**Kubernetes 側のノード故障は、KWOK 自身に偽ノード 1 台の `Ready` 条件を `True` 以外に保持させ、taint は kube-controller-manager に付けさせる。テストは組み込み taint も Node の条件も書かず、Lease の失効も使わない。**

1. **契機。** シナリオは偽ノード 1 台にラベルを付ける。専用の Stage がそのラベルを選び、kubelet 役の KWOK が `Ready=False` を書き続ける。node-lifecycle-controller が `not-ready:NoSchedule` と `not-ready:NoExecute` を付け、taint-eviction-controller が明示した短い `tolerationSeconds` の満了で Pod を削除する。これは [[0041]] 決定 4 の「条件遷移」の枝である。
2. **Stage の供給。** Stage は KWOK v0.8.0 の `kustomize/stage/node/chaos/node-not-ready.yaml` をそのまま使う。`stage-fast.yaml` には入っていない。ワークフローが取得し、SHA-256 `ec9d5a1b97e99536e836b6c2df9409403ea43c49430bc0347329893d033f8977` を検査してから、`stage-fast.yaml` の後に `kubectl apply` する。ラベルは上流の `node-not-ready.stage.kwok.x-k8s.io=true` である。
   - 取得 URL は、タグではなくコミットで固定する。`https://raw.githubusercontent.com/kubernetes-sigs/kwok/156033d7df7ea0e09cea82b715fe566ea68aeeb4/kustomize/stage/node/chaos/node-not-ready.yaml`（`156033d7…` は v0.8.0 のコミットで、SHA-256 はタグ版と同じである）。
   - 手書きの YAML は作らない。取得ファイルはリポジトリに入れず、ルート `AGENTS.md` の YAML 規則に触れない（取得物であり、`kube-network-policies` の `install.yaml` と同じ扱いである）。
   - 優先順位は設定を足さずに得る。`node-initialize` は weight が未指定（0）で、この Stage の weight は 10000 である（根拠 (b)）。weight を変える必要が実走で出たら、そのとき別の ADR で扱う。
3. **テストは組み込み taint も Node の条件も書かない。** 故障の契機だけでなく、これらの偽ノードについて `SetKWOKNodeStatus` を一切呼ばない。この関数は `Ready` を書き、`spec.taints` を merge patch で置き換える（`k8sclient_k8sdiff.go:706`・`:724-728`）。つまり `CreateKWOKNode` の末尾の呼び出し（`:706`）も外す。偽ノードの初期状態は KWOK の `node-initialize` に任せる。`CreateKWOKNode` は共有の関数なので、外すと S29 にも効く（S29 は `newKWOKNode` で偽ノードを作る：`scenarios_k8sdiff_test.go:3039`）。ただし S29 は Pod の `nodeName` を直接指定する（`:3055`）ので、`Ready` を書く呼び出しが無くなっても配置の経路は変わらず、効果は小さい見込みである（ソースの読み）。偽ノードの `allocatable` は、固定した `stage-fast.yaml` の `node-initialize` が、未設定なら `cpu: 1k`・`memory: 1Ti`・`pods: 1M` と `phase: Running` を書く（ソースの読み、根拠 (b)）。これに伴い、次はしない。
   - `node.kubernetes.io/not-ready`・`unreachable` の taint を書く。`Ready=True` のノードからは、コントローラが監視のたびに剥がす（根拠 (b)）。
   - `--node-monitor-grace-period` を縮める。実 kind ノードにも効くので、そのノードが一時的に NotReady になりうる。
   - Lease を止める。
4. **小クラスタの衛生と待ち。**
   - シナリオは逐次に走り（`t.Parallel` は 0 件）、同時に NotReady にする偽ノードは 1 台までとする。
   - 故障シナリオは自分専用の偽ノードを作り、終了時に削除する（現在の `newKWOKNode` の `t.Cleanup`、`scenarios_k8sdiff_test.go:3018-3032`）。
   - 待ちは上限付きの `Eventually` とし、実走で測るまで上限は現行値のままとする（S31 の Pod 待ち 25 秒 `:3310`、S32 の初期 Pod 25 秒 `:3433`・置換 35 秒 `:3458`・全体 60 秒 `:3390`）。
   - S31・S32 は、ラベルを付ける**前**に、2 台の偽ノードがどちらも `Ready=True` で `node.kubernetes.io/not-ready` の taint が無いことを待つ。Kubernetes の admission `TaintNodesByCondition` が新しい Node ごとに `not-ready:NoSchedule` を付け、コントローラが `Ready=True` を見て剥がすので（根拠 (b)）、この待ちが無いと、後の待ちが作成時の taint で成立しうる。
   - ラベルを付けた**後**の待ちは、S31 と S32 で順序が違う。S31 は、対象ノード（nodeA）が `Ready=False` で、reason が Stage の既定 `nodeFailed` であり、かつ `not-ready:NoSchedule` を持つことを待ってから Pod を作る（S31 は故障を先に起こし、その後で Pod を作る）。S32 は、ラベルを付ける前に ReplicaSet を作り（`:3405-3454`）、初期 Pod が `Running` になった後で、その Pod の載った偽ノードにラベルを付ける。したがって S32 で上の「待ってから Pod を作る」は成り立たず、S32 はラベルの後、Pod の削除と置換を待つ。どちらも、この待ちは作成時の taint では成立しない（reason が `nodeFailed` にならない）ので、故障の駆動と区別できる。
   - **静止窓。** [[0061]] は、比べる量をこの窓の後に読む。窓は Pod の watch が無音であり続ける時間で、初期値は 5 秒とする（意見。現行の全体の上限の内側に収まる値というだけで、根拠は無い）。最初の `main` 実行で測った値に置き換える。窓と待ちの上限の両方を本 ADR が持ち、[[0061]] はそれを読むだけである。
5. **実装の要件。**
   - S31・S32 は失敗したとき、対象 Node の conditions と taints、Pod の `DisruptionTarget` 条件を出力する。現状の失敗の出力は `k8s wait eviction & replacement away from ...`（`:3477`）だけで、Node の状態を含まない。
   - 偽ノードの削除は、先にラベルを外してから行うか、削除のエラーでシナリオを失敗させる。現在は `_ = k8s.DeleteNode`（`:3029`）がエラーを捨てるので、ラベル付きのまま残ったノードを chaos Stage が NotReady に保ち続け、「1 台まで」の規則が黙って破れる。
   - ワークフローへの取得と検査の追加、`core/ci_test.go` の `TestK8sDiffWorkflowMatchesADR0045` の追従、ラベルの付与。`.claude/rules/ci-workflows.md` に従う。
6. **[[0041]] との関係。** 本 ADR が置き換えるのは、[[0041]] 決定 4 が名指しする駆動の方法である。「Lease 更新停止／条件遷移」のうち、条件遷移の枝だけを、KWOK が条件を保持する形で実現する。Lease 更新停止の枝は v1.37・KWOK v0.8.0 では駆動しない。領域 6 の文言（「ハートビート停止→`NotReady`/`Unreachable`」）の扱いは [[0061]] が決めるので、ここでは繰り返さない。狭める [[0041]] 決定 4 の文は、そのままの引用で次のとおりである。

> **短縮猶予での KWOK 死活退避**：Kubernetes が通常 Pod へ既定注入する `tolerationSeconds: 300` を待たずに済むよう、死活退避シナリオでは試験 Pod に明示的な短縮値（例：`tolerationSeconds: 2`）を設定し、KWOK の Lease 更新停止／条件遷移で `node.kubernetes.io/not-ready:NoExecute`・`unreachable:NoExecute` による退避を決定論的に検証する。

このうち、Lease 更新停止の枝と、`unreachable:NoExecute` の枝は、本 ADR では駆動しない（検討した代替案 E と影響節）。accepted ADR の文を `depends-on` の ADR で狭めるのは [[0048]] 決定 2 (b)・決定 4 の前例に従う。ルート `AGENTS.md` の文面（`supersedes` か `retracts`）に合わせるほうがよいと所有者が判断するなら、`supersedes` か `retracts` に改める。それを本 ADR は決めない。

**本 ADR が決めないこと。** 何を `EQUIV` の量にするか、Nayutar 側の経路、故障の検出を比較の外に置くか：[[0061]]。Watch のシナリオ：[[0058]]・[[0059]]。

## 根拠（調査結果・出典）

### (a) リポジトリの事実（2026-11-30 に確認）

- `core/k8sdiff/k8sclient_k8sdiff.go:706`：`CreateKWOKNode` の末尾は `SetKWOKNodeStatus(ctx, name, "True", false)` を呼ぶ。`:710-758`：`SetKWOKNodeStatus` は `spec.taints` を merge patch で置き換え（`:722-728`）、`/status` に `Ready` 条件と `phase: Running` を書く。呼び出しは `scenarios_k8sdiff_test.go:3283`（S31）と `:3454`（S32）である（`grep -n SetKWOKNodeStatus`）。
- `scenarios_k8sdiff_test.go:3416-3420`：S32 の Pod の許容は、`kwok.x-k8s.io/node` の `NoSchedule` と、`not-ready`・`unreachable` の `NoExecute`（どちらも `tolerationSeconds: 2`）である。S31 の Pod が足すのは `NoSchedule` の許容だけである（`:3303-3305`）。
- 偽ノードを作るのは `newKWOKNode`（`:3018-3032`）で、名前はシナリオごとに一意、`t.Cleanup` で削除するが、`_ = k8s.DeleteNode`（`:3029`）はエラーを捨てる。S31 が 2 台（`:3273-3274`）、S32 が 2 台（`:3394-3395`）を作り、シナリオ間で偽ノードは共有しない。ラベルは `type=kwok` と `k8sdiff-pool=<ns>` である。`t.Parallel` は 0 件（`grep -c t.Parallel`）。
- 待ちの現行値：`Eventually` が `:3310`（25 秒）・`:3433`（25 秒）・`:3458`（35 秒）、S32 全体のタイムアウトが `:3390`（60 秒）。失敗の出力は `:3477` の `k8s wait eviction & replacement away from %s: %v`。
- `.github/workflows/k8s-diff.yml:80-113`：`kwok.yaml` と `stage-fast.yaml` を `releases/download/v0.8.0/` から取得し、SHA-256（`:88-90`）を検査して `kubectl apply` する（`:110-111`）。クラスタは実 kind ノード 1 台と偽ノードで、`kube-controller-manager` に追加の引数は無い（kubeadm の patch は `etcd-compaction-interval` のみ、`:67-75`）。このファイルは未追跡である（`git status --short`）。
- Stage のリリース資産に chaos Stage は無い。`curl -I https://github.com/kubernetes-sigs/kwok/releases/download/v0.8.0/stage-chaos.yaml` は 404 だった（レビューでの確認）。タグのファイルと `raw.githubusercontent.com` から取得したファイルは、同じ SHA-256 `ec9d5a1b…8977` である（`sha256sum` で一致）。

### (b) 一次資料（KWOK v0.8.0 = commit `156033d7`、Kubernetes v1.37.0 = commit `f54c212`。ソースを今日開いて確認した）

- **`node-initialize` の selector**（`kustomize/stage/node/fast/node-initialize.yaml:9-14`）：`.status.conditions.[] | select( .type == "Ready" ) | .status` が `NotIn ['True']`。`delay`・`weight` は無い。`statusTemplate` は `NodeConditions` で条件を書き直す。`NodeConditions` の `Ready` は `Status: True`・`Reason: KubeletReady`（`pkg/utils/gotpl/funcs.go:85-90`）。したがって `Ready=False` を KWOK が管理中のノードに書いても、`node-initialize` が戻す見込みである。
- **適用する `stage-fast.yaml` の中身**：`node-initialize` のほかに `node-heartbeat-with-lease` を含む（Ready が True かつ Running のとき、weight 0、遅延 600〜610 秒。レビューが取得物で確認）。ラベルを付けた時点で競合しうる相手はこれだが、`Ready=True` を選ぶ Stage なので `Ready=False` の保持には響かない。`Ready=True` を書く Stage はほかに無い。
- **上流の `node-not-ready` Stage**（`kustomize/stage/node/chaos/node-not-ready.yaml`）：selector はラベル `.metadata.labels["node-not-ready.stage.kwok.x-k8s.io"]` が `true` かつ `.status.phase` が `Running`。`delay.durationMilliseconds: 1000`、`jitterDurationMilliseconds: 1000`、`weight: 10000`。`statusTemplate` は `Ready` を `status: "False"`、reason の既定は `nodeFailed`（`$defaultReason`）にし、taint と phase は書かない。
- **遅延は常に 1000 ms**：`pkg/utils/lifecycle/lifecycle.go:449-451` は `jitterDuration <= duration` のとき `jitterDuration` を返す。duration と jitter がどちらも 1000 なので、遅延は 1000 ms である。
- **複数の Stage が一致したとき**（`lifecycle.go:126-191` の `Match`）：重みの合計が 0 でなければ `weights[i] <= 0` の Stage を飛ばして重みで選ぶ。`node-initialize` の weight は 0、`node-not-ready` は 10000 なので、ラベルの付いた Node では後者が選ばれる、というのがコードの読みである。一方、文書（`site/content/en/docs/user/stages-configuration.md:87`）は「`weight` は `resourceRef` と `selector` が同じ Stage の間でだけ効く」と書く。文書とコードに差がある。実走での確認が要る。
- **新しい Node に付く `not-ready:NoSchedule`**：v1.37.0 の `plugin/pkg/admission/nodetaint/admission.go:74-94` は、作成時に `TaintNodeNotReady`・`NoSchedule` を足す（コメントは "Taint node with NotReady taint at creation"）。`pkg/kubeapiserver/options/plugins.go:178` の `defaultOnPlugins` にこの plugin（`TaintNodesByCondition`）が入っている。node-lifecycle-controller の `doNoScheduleTaintingPass`（`:539`）は、`Ready=True` を見るとこれを剥がす（レビューの読み）。
- **Ready=False と Unknown**（`pkg/controller/nodelifecycle/node_lifecycle_controller.go`、v1.37.0 の行番号）：`processTaintBaseEviction`（`:795-`）は `Ready=False` で `markNodeForTainting(node, False)` を呼ぶ（`:807`）。`Unknown` は別の枝（`:817`）である。コントローラは Node の status にある `Ready` 条件をそのまま読む（`:862`、`GetNodeCondition(&node.Status, v1.NodeReady)`）ので、条件が `Unknown` であれば `markNodeForTainting(node, v1.ConditionUnknown)`（`:817`）で `unreachable:NoExecute` に至る。コントローラ**自身**が条件を `Unknown` に倒すのは、Ready 条件か Lease の変化を最後に観測してから `NodeMonitorGracePeriod` を超えたときだけで、既定は 50 秒、監視周期は 5 秒（`config/v1alpha1/defaults.go:36-52`）である。`Ready=False` に猶予は無い。KWOK の Stage は条件を任意に書けるので、`Unknown` を保持する Stage があれば、Lease を止めずに `unreachable` へ至る経路が成り立つ見込みである（ソースの読み。上流の chaos Stage は `False` に固定されている）。
- **`Ready=True` での taint の除去**：`markNodeAsReachable`（`:1310-1323`）は `unreachable` と `not-ready` の taint を剥がす。組み込みキーの taint を `Ready=True` のノードに書いても残らない。
- **`NoExecute` のレート制限**：`NodeEvictionPeriod = 100ms`、`EvictionRateLimiterBurst = 1`（`scheduler/rate_limited_queue.go:33-38`）。ゾーン別の `NewTokenBucketRateLimiter(evictionLimiterQPS, burst)`（`:1284-1285`）で、`--node-eviction-rate` の既定は 0.1（`cmd/kube-controller-manager/app/options/nodelifecyclecontroller.go`）。
- **ゾーンの計算**（`ComputeZoneState`、`:1334-1355`）：Ready が 0 で NotReady が 1 以上なら全停止（`:1345`）、`notReadyNodes > 2`（つまり 3 台以上）かつ割合が `unhealthyZoneThreshold`（既定 0.55）以上なら部分停止（`:1347`）。全ゾーンが全停止なら、全ノードの taint を剥がして退避を止める（`handleDisruption`、`:1049-1105`、剥がす処理は `:1089-1101`）。
- **Lease 回路遮断器**：`NodeControllerLeaseCircuitBreaker`（v1.37 で Beta）が有効なとき、`EnsureReady`（`:850-856`）はノードごとの処理の前に全ノードに効く。ただし `EnsureReady` が失敗しうるのは先に `WroteAt`（`:973`）が呼ばれた後で、これは Lease が失効して見えたときにだけ起きる。Lease を更新し続ける本方式では実質的に起きない、というのがコードの読みである。
- **read-only の Node の Pod**：KWOK は `readOnlyFunc = !Held`（`pkg/kwok/controllers/controller.go:289-290`）で、Lease を別の保持者が持つノードを read-only 扱いにする。`pod_controller.go:498-505` は、read-only のノードの Pod のイベントを「Skip pod / read only」として処理しない。したがって、そのノードで削除された Pod は KWOK に片付けられず Terminating のまま残る見込みである。
- **上流の試験**：`test/integration/node/lifecycle_test.go` の `TestTaintBasedEvictions`（`:207`、`exclude-disruption` のラベルは `:400`）は、Node を最初から `Ready=False`／`Unknown` の条件付きで作る。`test/e2e/node/taints.go:44-53` は、テストが taint を直書きするとき組み込みでない `kubernetes.io/e2e-evict-taint-key` を使う。組み込みキーの taint を `Ready=True` のノードに直書きする試験は、今回開いた範囲に無かった。
- **Lease 停止の手段**：調査報告（二次）によれば、KWOK の `node_lease_controller.go` の `tryAcquireOrRenew`（`:305-317`）は別の `holderIdentity` が有効な Lease を持てば更新をやめ、`Held` が偽のノードを read-only 扱いにする。メンテナの言明は kwok の issue #705（https://github.com/kubernetes-sigs/kwok/issues/705）にある。これを故障の契機に使う文書や上流の試験は見つかっていない。

### (c) 予測・意見・未確認

- 【予測】ラベルを付けた偽ノードで、KWOK が `Ready=False` を保持し続け、`node-initialize` に負けない。コードの読みでは `node-not-ready` が選ばれるが、文書との差があり、書き直しが再評価のたびに続くかも実走では見ていない。
- 【予測】`Ready=False` のノードに、数秒以内に `not-ready:NoSchedule` と `not-ready:NoExecute` が付く。
- 【予測】偽ノード上で、削除された Pod を KWOK の `pod-delete` が片付け、ReplicaSet が置換 Pod を作り、スケジューラが健全な偽ノードへ置く。
- 【予測】待ちの所要時間（すべて未測定）。
  - KWOK の遅延 1000 ms
  - ＋ 監視周期 5 秒
  - ＋ 退避のレート制限による待ち。0.1/s・burst 1 なので、直前の 10 秒以内に別のノードへ `NoExecute` を付けていれば最大 10 秒
  - ＋ `tolerationSeconds` 2 秒
  - ＋ 置換 Pod の作成・配置・`Running`（偽ノード上では数秒）
  - 合計は、レート制限に当たらなければ 10〜15 秒程度、当たれば 25 秒程度である。現行の待ち（25・35・60 秒）が足りるかは、実走で測る。
- 【予測】S31 のラベル前の待ちが無いと、作成時の `not-ready:NoSchedule` で後の待ちが成立し、コントローラが剥がした後、Stage が `Ready=False` を書く（ラベルの 1 秒後以降）までの間、nodeA が配置の候補に戻りうる。この窓が CI で実際に開くかは測っていない。
- 【意見】Kubernetes の故障検出（Lease の失効から `Unknown` まで）は、Nayutar が Kubernetes と比べられている量ではない。比べる量の決定は [[0061]] にある。

### 確かめていない範囲

- `kind`・`kwok`・Docker・クラスタは起動していない。実行時の挙動はすべて未確認である。[[0048]] 決定 3 の「最初の実クラスタ実行」は、S31・S32 に手を入れる前のコードで行う。そのコードは `SetKWOKNodeStatus` で状態を書き、chaos Stage を通らないので、本 ADR の方式はその実行では判定できない（影響節）。
- 除外ラベルを付けた偽ノードを削除したときの `RateLimitedTimedQueue` の残り、ゾーンの全停止の判定が実走で働く条件。
- `CreateKWOKNode` の初期の `status` 書き込みを外した場合に、`node-initialize` が書いた `allocatable` で、スケジューラが実際に配置できるか（値の出所はソースの読みで確認したが、配置は実走していない）。
- 決定 3 の削除が S29 に影響しないこと（`nodeName` の直接指定による見込み）。
- raw URL のファイルが将来変わらないこと。コミットで固定し、SHA-256 の検査がこれを検出する。
- Kubernetes の文書は `release-1.37` ブランチが取れず、`main` 版を参照した調査報告に頼る。

## 検討した代替案

- **A：Lease を別の保持者で書いて止める（既定の猶予、または縮めた猶予）。** 検出まで覆える利点がある。採らない理由は、本 ADR 自身の根拠だけで次の 3 つである。(1) KWOK が文書化していない内部の挙動（`Held` による read-only 化）に依存し、KWOK を上げるたびに確かめ直しが要る。(2) 既定の猶予 50 秒では、1 本あたり 55〜60 秒かかる（予測）。(3) KWOK は read-only のノードの Pod を処理しない（`pod_controller.go:498-505`）ので、退避された Pod が Terminating のまま残り、置換の観測を妨げる。猶予を縮める変種は、実 kind ノードにも効いて NotReady になりうる点と、1 回の失敗で 7 日の記録を戻す [[0048]] 決定 5 のもとで環境に左右されやすい点が加わるが、これはその変種にだけ当たる理由である。
- **D：B に加えて、A の 1 本を足す。** 調査報告の推奨である。A の欠点（上の (1)〜(3)）をそのまま 1 本に持ち込み、33 本目のシナリオが 7 日の記録を左右する。いま足す理由が弱い。実走で本 ADR の方式が安定したあとなら、別の ADR で足せる。
- **C：テスト専用キーの `NoExecute` taint を書く（上流 e2e の方式）。** 打ち消されず決定的で、所要は toleration の 2 秒と置換だけである。しかし覆うのは taint から削除までで、Ready 条件から taint が付く連鎖を飛ばす。[[0041]] 決定 4 の「条件遷移」と、「Kubernetes の組み込みの taint に退避の入力として応じる」という対応を失う。撤退先として残す（影響節）。
- **E：`Ready=Unknown` を保持する Stage をテストが API から作り、`unreachable:NoExecute` も駆動する。** Stage をリポジトリに YAML として置かず、テストが JSON で `kubectl apply` 相当に作れば、ルート `AGENTS.md` の YAML 規則に触れない。コントローラは Node の条件をそのまま読む（`:862`・`:817`）ので、Lease を止めずに `unreachable:NoExecute` を駆動できる見込みである（ソースの読み）。いまは採らない。理由は 3 つである。(1) [[0061]] が比べる結果（退避と置換）は、`False` と `Unknown` を区別しない。Nayutar の側に「ready でない」の概念が 1 つしか無いので、`unreachable` を駆動しても比べる量が増えない。(2) テストが書く Stage は、KWOK の Stage API に追従し続ける成果物である。固定した上流の chaos Stage は、コミットと SHA-256 で固定されていて、この負担が無い。(3) 何も実走していない。採るなら別の ADR で決める（影響節）。
- **現状：組み込み taint と条件をテストが直書きする。** 最も単純だが、`Ready=True` に戻されると taint が剥がされ（`:1310-1323`）、条件も書き直される見込みである。契機の競合が時機を揺らす。採らない。
- **故障シナリオの偽ノードに `node.kubernetes.io/exclude-disruption` を付ける。** 上流の統合試験は全 Node に付ける（`:400`）。採らない。「同時に NotReady にするのは 1 台まで」の規則のもとでは、NotReady は 1 台で、部分停止の条件（3 台以上）に入らず、ラベルが結果を変えない。一方、健全な偽ノードにも付けると、実 kind ノードが一時的に NotReady になっただけで計算上の Ready が 0 台になり、全停止となって全 taint の除去と退避の停止が起きうる（`:1089-1101`）。付けなければ健全な偽ノードが Ready として数えられ、ゾーンは通常のままである。ラベルの有無は taint の付与には影響しない（`monitorNodeHealth` が条件を集計に足さないだけである）。
- **KWOK の annotation やラベルを外して管理から外す。** コードを読む限り、selector に合わない更新イベントは捨てられ、`ReleaseHold` は削除イベントでしか呼ばれない（調査報告、`pkg/utils/informer/informer.go`・`node_controller.go`）。文書の "will not manage" と一致する保証が無い。採らない。
- **kwok のコントローラを 0 にスケールする。** 全偽ノードが同時に止まり、ゾーンの全停止の判定に入りうる。採らない。
- **故障シナリオ専用の別クラスタを立てる。** 小クラスタの罠から切り離せるが、[[0041]] 決定 1 の 1 クラスタ共有と CI の負荷に反する。採らない。
- **上流が使う方法との対応。** Kubernetes の統合試験は、条件を `Ready=False` で作ってコントローラに taint を付けさせる。本 ADR はこの順序を取り入れる。違いは、条件の維持を kubelet 役の KWOK に任せ、実クラスタで行う点である。Stage の選び方（上流の chaos Stage をそのまま使う）は KWOK のもので、Nayutar の独自の工夫は無い。

## 影響とトレードオフ

- **得るもの**：
  - 競合する書き手の無い、条件を起点にした故障の駆動である。taint を書くのはコントローラだけになる。
  - 手書きの YAML も、KWOK の内部に依存する手順も、猶予の変更も要らない。
  - 実 kind ノードの条件や猶予を変えない。
- **失うもの**：
  - Lease の失効から `unreachable` までを、このオラクルは駆動しない。[[0041]] 決定 4 の「Lease 更新停止」の枝は、v1.37・KWOK v0.8.0 では実現しない。
  - [[0041]] 決定 4 の文言のうち `unreachable:NoExecute` の半分は、この batch のどの ADR も受け持たない。[[0061]] は `Ready=False` だけを出発点にする。主張する（シナリオが `unreachable` の退避を覆うと言う）なら、後続の ADR（まだ起票していない）が要る。検討した代替案 E がその素材である。
  - ワークフローが取得物を 1 つ増やす。SHA-256 とコミットを持つ必要がある。
- **引き受けるリスク**：
  - `node-not-ready` が `node-initialize` に勝たない、または書き直しが続かない場合は、撤退条件になる。
  - 文書とコードの weight の差が、KWOK の更新で変わるおそれがある。
  - 退避のレート制限で、直前のシナリオの退避が次の待ちを延ばしうる。
  - 取り残したラベル付きの偽ノードは、「1 台まで」の規則を破る。決定 5 の削除の要件で抑える。
  - accepted の [[0041]] の文を `depends-on` で狭める流儀は、所有者が `supersedes` か `retracts` を選べば改める。
- **今後の検証ゲート**：
  - 判定に使う実行は、**本 ADR を実装した後の最初の `main` の `k8s-diff` 実行**である。[[0048]] 決定 3 の最初の実クラスタ実行は、S31・S32 に手を入れる前のコードで行い、`SetKWOKNodeStatus` で状態を書いて chaos Stage を通らないので、本 ADR の判定には使えない。
  - その実行で、決定 5 の失敗時の出力（Node の conditions と taints、Pod の `DisruptionTarget`）と、`Ready=False`（reason `nodeFailed`）の保持、`not-ready:NoSchedule` と `NoExecute` の付与、退避と置換が現行の待ち内（25・35・60 秒）に収まったかを見る。収まらなければ、測った値で上限を改める。
  - 撤退条件：その実行で、KWOK が `node-initialize` に対して `Ready=False` を保持できないと分かったときは、上流 e2e の方法（テスト専用キーの `NoExecute` taint、`kubernetes.io/e2e-evict-taint-key` に倣う）へ退く。そのとき、シナリオの主張は taint による退避に狭まる。その具体は新しい ADR で決める。

## 関連ADR

- [[0041]]：決定 4 の駆動の方法（「Lease 更新停止／条件遷移」）を、条件遷移の枝だけに置き換える。領域 6 の文言の扱いは [[0061]]。
- [[0048]]：既知の欠陥 3 と予測（S31・S32）に、一次資料を当てる。決定 2 (b) が求める、[[0041]] に依存する ADR である。最初の実クラスタ実行（決定 3）は本 ADR の判定に使えない。
- [[0018]]：決定 1 の「kind v1.37 差分 30 シナリオ以上」の領域 6 を、シナリオ数を減らさずに保つ。
- [[0024]]：Nayutar 側のノード死活監視と退避許可。比較の扱いは [[0061]]。
- [[0061]]：故障シナリオで何を比べるか。本 ADR は決めない。
- [[0058]]・[[0059]]：Watch のシナリオ。本 ADR の範囲外。
