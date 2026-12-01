---
title: ノード故障シナリオの EQUIV 比較を、退避と再配置の結果だけに限り、故障検出は Kubernetes との比較の外に置く
status: proposed
date: 2026-11-30
depends-on: ["0024", "0041", "0048", "0060"]
---

# 0061: ノード故障シナリオの EQUIV 比較を、退避と再配置の結果だけに限り、故障検出は Kubernetes との比較の外に置く

## コンテキスト

[[0041]] 決定 5 の領域 6 は、「KWOK 偽ノードのハートビート停止→`NotReady`/`Unreachable`→退避と再配置（[[0024]]）」を `EQUIV` として挙げている（`docs/ADR/0041-*.md:60`）。実装では S31（配置）と S32（退避と再配置）がこれに当たる。

「このノードのワークロードを動かさなければならない」という結論に至る連鎖は、二つの系で別物である。

- Kubernetes：Lease の更新停止、または kubelet の報告で node condition が変わり、node-lifecycle-controller が taint を付け（レート制限つき、ゾーン判定つき）、Pod の `tolerationSeconds` が満ちると taint-eviction-controller が Pod を削除し、ReplicaSet が作り直し、スケジューラが置く。
- Nayutar（[[0024]]）：心拍は集約器のメモリにだけ置く soft state で、整数の φ 検出器が判定し、ノード登録簿の `NotReady` への遷移として CAS で書き、レート制限つきの退避許可（記録の `evictable`）が出て、`unit-placement` コントローラが `unit` を移す。

[[0048]] 決定 2 (c) は、`EQUIV` のシナリオが製品の経路を通り、両側で同じ量を比べることを求める。今日の S32 の Nayutar 側は、検出器にも集約器にも触れず、テストが登録簿の `SetNotReady` と `GrantEviction` を直接呼ぶ（下の根拠）。Kubernetes 側は、テストが `Ready=False` を直接書く（[[0048]] の既知の欠陥 3。kwok が書き換えるかどうかは [[0048]] では予測であり、本 ADR はそれを理由にしない）。つまり故障検出はどちらの側でも走っておらず、走らせたとしても二つの検出は設計が違う（[[0024]] の φ と、Kubernetes の 50 秒の猶予）ので、時間も条件の語彙も等価にならない。

本 ADR は、`EQUIV` で何を比べるかを決める。Kubernetes 側をどう駆動するかは兄弟の [[0060]] が決める。

## 決定

**ノード故障シナリオ（S31・S32）の `EQUIV` 比較は、「制御面がそのノードを使えないと見なした」時点を各系の出発点とし、そこから先の退避と再配置の結果だけを、ノードの名前ではなく役割（失敗・健全）に射影して比べる。故障検出（各系がその見方に至る方法と時機）は、Kubernetes との比較の外に置く。**

1. **出発点は両系で同じ状態ではない。** 設計上の対応づけであり、等価の証明ではない。
   - 通知の段：Kubernetes の node の `Ready` condition が `False`（[[0060]] が駆動する）。Nayutar はノード登録簿の記録が `notready`。本 ADR は `Ready=Unknown` を決めない。出発点は「node が `Ready=True` でない」であり、`Unknown` の経路は後続の ADR（未起票）に委ねる。
   - 許可の段：Kubernetes の `NoExecute` taint の `tolerationSeconds` の満了に当たるのが、Nayutar の `evictable` が真であること。Kubernetes は許可を自分で出す（レート制限つきの taint、続いて `tolerationSeconds`）。Nayutar の許可は**注入する**。許可を出すのは検出器だけで、窓がそのノードを疑っている間にしか提案しないからである（`core/liveness/detector/detector.go:602-604` の条件に `tr.window.Suspect(now)` があり、その条件が成り立つと `ActProposeEvictable` を返す。`:606`）。
   - 帰結。(i) 許可の規則（`NotReady` でも許可が無い間は配置済み。`core/work/bridge.go:185-195`）は、この比較からは見えない。変異「許可を無視する」（M1）の出力は無変異と同じだった（下の根拠）。この規則の持ち主は `core/work/work_test.go:877` の `TestSelectPlacementNodeAndEviction`（`:920-922` が許可前の退避を拒む）であり、M1 を当てるとこの試験が落ちる。本 ADR の比較は M1 を捕まえず、捕まえるとも主張しない。(ii) 許可の注入は S32 だけで行い、S31 では行わない。S31 に注入すると、状態を見ずに `!Evictable` だけを見る選択器が通ってしまう。S31 は `notready` で許可なしの状態を出発点とする。

2. **役割の割り当て。** 失敗役は、各系で出発点の時点に複製を載せているノードである。Nayutar 側は構成を固定し、失敗役のノードが候補の中で辞書順の最小になるようにする（選択器は辞書順最小を選ぶ。`core/work/bridge.go:197-215`）。ノード名は役割から付け、Kubernetes 側が先に選んだノードの名前を借りない。
   - Nayutar 側は純粋で安いので、失敗役のノードが辞書順で先の構成と後の構成の **2 通りを両方走らせる**。変異「状態を無視して最小を選ぶ」（M2）は先の構成でだけ、「状態を無視して最大を選ぶ」（M4）は後の構成でだけ捕まる（下の根拠の表）。どちらか一方の構成だけでは、片方の変異が通る。
   - Kubernetes 側は 1 通り（失敗役は、その時点で複製を載せているノード）でよい。比べる量は役割に射影済みなので、Nayutar 側の 2 通りはどちらも同じ Kubernetes 側の結果と比べる。

3. **比べる量。** 時間を含めず、役割に射影した真偽値と数にする。
   - (a) 失敗役のノード上に、生きている複製が無い。
   - (b) 健全役のノード上の、生きている複製の数。
   - (d) 置き換えの回数。出発点から読み終わりまでに、置き換えが何回起きたか（整数）。系ごとに数える区間と対象が違う（5 で定める）。Nayutar：出発点から K 回の確認の調整までに、配置の epoch が変わった回数。Kubernetes：出発点（node を `Ready` でなくした時点）から静止窓の**始まり**までの生の Watch に、新しく現れた Pod の同一性（UID のエイリアス）の数。期待は両系で等しく、S32 で 1、S31 で 0 である。過剰に退避を繰り返す制御器は、より大きな数になる。数える区間の終わりは待ちの条件が決めるものではなく、待ちが通れば数が期待に一致するものでもない（[[0048]] 決定 2 (c) の「Kubernetes 側の値が、待機の条件によって期待値に強制されていてもいけない」に従う）。(a)(b) の読み直しではない。
   - (e) 退避の証跡が履歴にある（4 で定義する）。
   - S31 も (d)(e) を比べる。S31 では退避は起きないので、期待は (d) が 0、(e) が偽（退避の証跡が無い）である。S32 の期待は (d) が 1、(e) が真である。
   - 「生きている複製」は系ごとに定義し、非対称であることを認める。Kubernetes：`deletionTimestamp` が無く `status.phase` が `Running` の Pod。Nayutar：配置（`spec/placement`）がそのノードを指す `unit`。`Phase` は Nayutar 側の比較に入れない。`k8sdiff` のハーネスに S31・S32 用のノード実行系が無く（`nodesim` は S30 にだけある。`scenarios_k8sdiff_test.go:3220-3235`）、`phase` は注入するしかなく、[[0048]] 決定 2 (c) が禁じるからである。
   - 旧案の「複製数が望む数に戻る」は採らない。Nayutar の `unit` は置き換えでなく付け替えなので、退避をしない変異でも個数は 1 のままだった（下の根拠）。個数は (b) の中で、健全役にいくつあるかとして読む。
   - 射影は既存の `CanonicalResult` の欄に収める。(a)(d)(e) は `Flags`、(b) は `Counts`。`Objects` の `AssignedNode` は使わない（ノード名の比較になるため）。新しい欄は足さない。S31 も同じ形に書き直す。S31 が主張するのは、出発点（失敗役が `Ready` でない）のあとで作った複製が、失敗役ではなく健全役に置かれる、である（Kubernetes は `not-ready:NoSchedule` による。Nayutar は `IsPlacementEligible`）。

4. **(e) は履歴で定義し、生の Watch を義務にする。** 出発点から収束までの生の Watch の履歴に、退避の事象がある。
   - Kubernetes：古い Pod の `DELETED` より前に、`DisruptionTarget=True`（reason `DeletionByTaintManager`）を持つ `MODIFIED` がある。`DELETED` の前に無ければ偽である。PodGC など別の経路が削除したときも偽になりうる。この真偽値は待ちの条件ではなく、待ちのあとで履歴から読む値である（5）。taint-eviction-controller は状態の PATCH のあとで Delete を呼ぶ（v1.37.0 `pkg/controller/tainteviction/taint_eviction.go:129-147`）。
   - Nayutar：ストアの履歴に、配置の変更が退避として印を付けられた記録（`Evicted` の `state` が `true`、reason `ReassignedAfterEviction`）がある。`Evicted` は直近の調整の判定で、次の調整で `false`・`Healthy` に戻る（`core/controller/placement.go:77,94`）ので、List では観測できない。
   - 履歴は出発点より前に張った Watch で読む（[[0041]] 決定 4 の生 Watch。`K8sClient.WatchRaw`）。両側を一つの真偽値「退避の証跡がある」に正規化する。

5. **待ちと確認。**
   - Kubernetes 側の待ちは、比べる量の (e) を強制しない二つの条件にする。(i) 古い Pod の `DELETED`（または `deletionTimestamp` の付与）を生の Watch で見ること。(ii) Pod の Watch が [[0060]] の静止窓のあいだ無音であること。静止窓の長さと待ちの上限は [[0060]] が持つ（初期値は同 ADR の意見であり、最初の `main` の実行のあとで実測に置き換える）。ReplicaSet の `status` が追いつくのを待つことはしない。そこから (b) が導かれてしまうからである。(a)(b)(e) は静止窓が明けてから読む。今日の待ち（`:3470` の `n != initialNode` かつ `Running`）は (a)(b) そのものなので、待ちが成功すれば比べる量が必ず真になる欠陥があり、本 ADR はそれを繰り返さない。
   - Kubernetes 側の (d) は、出発点から静止窓の始まりまでに生の Watch へ新しく現れた Pod の同一性の数である。Pod の同一性は生の Watch の事象の `metadata.uid` から取る。`K8sWatchEvent` の `Object` は `map[string]any` で（`core/k8sdiff/k8sclient_k8sdiff.go:446-449`）、UID を取り出せる。記号エイリアスへの還元は `UIDNormalizer`（`core/k8sdiff/canonical.go:26-63`）がすでに持つ。静止窓の内側には事象が無い（無音が待ちの条件である）ので、窓の内側で数える量にはしない。置き換えが過剰に繰り返されれば、窓が始まる前に数が増えるか、窓が始まらず待ちの上限切れになる。後者は比べる値ではなく、系ごとの失敗として報告する。
   - Nayutar 側の (d) は壁時計の `Consistently` にしない。ハーネスは `ExecutePlacementReconcile`（`core/controller/roc.go:839`）を明示的に呼んで進め、`/sys/nodes` の変化から配置コントローラを起こす配線は無い（`core/controller/runner.go:130-136` の `WatchSource` はテナントの kind だけを束ねる）ので、窓の間に Nayutar の状態は変わらない。したがって (d) は、出発点から数えて、さらに K = 3 回の調整を行うあいだに `Placement` の `Epoch` が変わった回数である。epoch は置き換えのたびに `cur.Epoch + 1` で増える（`core/controller/placement.go:64`。最初の配置は `Epoch: 1`、`:41`）。K は本 ADR で固定する。
   - 置き換えの回数としての (d) は、比較として実行していない。実行したのは、下の根拠の変異表の `Churn` 欄である（第二回レビューの試験を、本 ADR の最終修正で今日再実行した）。`Churn` は Nayutar 側で、確認の K = 3 回の調整のあいだに `Placement`（`Node` と `Epoch`）が何回変わったかを数える。(d) の Nayutar 側の値は、出発点の調整（S32 では epoch 1 から 2 への 1 回）と、この `Churn` の和になる。調整のたびに配置が変わる変異（M6、M2 の失敗役が先の構成、M4 の失敗役が後の構成）では `Churn:3` なので、(d) は S32 で 4、S31 で 3 になり、期待の 1 と 0 に食い違うはずである。この和を (d) として組んで走らせてはいない。Kubernetes 側の数も走らせていない（ソースの読みによる設計である）。

6. **[[0041]] 決定 5 の領域 6 を狭める。** 領域 6 の文言は、`docs/ADR/0041-*.md:60` の次の文である（原文のまま）。

   > 6. **実コンテナ実行・2 層コントローラ収束・KWOK 死活退避**（4 シナリオ以上、`EQUIV`）：`workload`→`unit`（[[0037]]・[[0038]]）のスケール上下と収束、`unit` 実コンテナ起動・終了コード報告・停止（[[0031]]）、KWOK 偽ノードの taint/toleration 配置、KWOK 偽ノードのハートビート停止→`NotReady`/`Unreachable`→退避と再配置（[[0024]]）。

   S31・S32 が主張するのは、「node が `Ready=True` でないとされた（Nayutar では `notready`、S32 では許可つき）出発点から先の、退避と再配置の結果」だけである。ハートビートの停止、`Unreachable`、検出の時機は主張しない。[[0041]] は `accepted` なので書き換えない。受理済みの決定の変更はルートの `AGENTS.md` では `supersedes` か `retracts` で行うとされる一方、提案中の [[0048]] は決定 2 (b) と 4 で、`depends-on` による狭め方の先例を作っている。どちらの形が正しいかは所有者が決めることで、本 ADR は決めない。駆動の方法（[[0041]] 決定 4 の文言の扱い）は [[0060]] が決める。`Unknown`（`unreachable`）の経路は、本 ADR も [[0060]] も受け持たない。後続の ADR（未起票）が要る。

   作業の順序は [[0048]] 決定 3 に従う。最初の実クラスタ実行は、S31・S32 を書き換える前のシナリオで行い、本 ADR による書き換えは、その実行を引用する PR にまとめて入れる。コードの事実から分かっている欠陥の修正は、実行の結果にかかわらず行ってよい。

7. **検出の判定者。** Nayutar 側の故障検出は、Nayutar 自身のオラクルが受け持つ。決定論的な死活シミュレーション（`core/liveness/livesim/livesim_test.go` の `TestNoFalseNotReady`・`TestDetectsStoppedNodes`・`TestEvictionPermitsAreRateLimited` ほか）、DRT の `liveness` スイートと Lean の定理 9 つ（[[0024]] 決定 10・11）、登録簿と集約器の試験（`core/liveness/registry_test.go`・`core/liveness/aggregator_test.go`）である。ただし Lean の 9 定理が述べるのは検出の**安全性の規則**であり、[[0024]] 決定 11 は「止まったノードがいずれ `NotReady` になること」は述べないと明記している。それは `livesim` のシミュレーションが確かめる。したがって「Lean が検出を判定する」とは読まない。

本 ADR が決めないこと：Kubernetes 側の駆動の方法と待ちの上限（[[0060]]）、Watch の各シナリオ（[[0058]]・[[0059]]）、`unit-placement` の収束の証明（[[0053]]〜[[0057]]）、レート制限・taint の語彙・過半停止の扱いを `DIVERGE-SPEC` のシナリオにするか（後の ADR）。S31・S32 はこれらを比べない。

## 根拠（調査結果・出典）

### (a) リポジトリの事実（2026-11-30 に確認）

- S32 の Nayutar 側（`core/k8sdiff/scenarios_k8sdiff_test.go`）：
  - 失敗の入力はテストが書く。`SetNotReady(ctx, failedRec, 110)`（`:3515`）、続けて `GrantEviction(ctx, failedRec, 112, 2)`（`:3522`）。時刻 110・112 と総ノード数 2 は定数である。φ 検出器・集約器・猶予（5 分、[[0024]] 決定 8）は通らない。ただし遷移そのものは製品の登録簿のコードである。
  - コントローラは `controller.ExecutePlacementReconcile`（`:3500`・`:3526`）で、製品の経路を通る。
  - 初期配置の「失敗するノード」は、Kubernetes 側で先に決まった `initialNode` に合わせて登録順を選ぶ（`:3492-3509`）。つまり Nayutar 側の入力が Kubernetes 側の結果に依存している。
- S32 の比較（`:3549-3562`）は `Status`・`Flags["evictedFromFailed"]`・`Object.AssignedNode` を比べる。
  - Kubernetes 側の `evictedFromFailed` は `replacementNode != initialNode`（`:3552`）である。`replacementNode` は、待機の条件が `n != initialNode` を要求して得た値（`:3470`）なので、待機が成功すれば必ず真になる。退避が行われたことの観測にはなっていない。
  - Nayutar 側は `Evicted` が `true` かつ `Epoch == 2` かつ移動先が `initialNode` と違う（`:3557`）。同じ名前の真偽値だが、組み立ては別の量である。
  - 候補のノードが 2 台だけなので、`AssignedNode` は構成から一意に決まる（[[0048]] の「比べる値は両側で同じ量とし、定数を置かない」の観点で弱い）。
- S31 の Nayutar 側は、`SetNotReady` を直接呼ぶ（`:3349`）。`GrantEviction` は呼ばないので、`SelectPlacementNode` が選ぶ条件（`Ready` かつ `!Evictable`、`core/work/bridge.go:177-179`）による「新しい配置の回避」だけを見ている。これは量 (a)(b) に当たる。
- Nayutar が `unit` の退避を記録する場所：`work.ConditionEvicted = "Evicted"`（`core/work/schemas.go:40`）。`core/controller/placement.go` が、置き換えのとき `state=true`・reason `ReassignedAfterEviction`（`:77`）、置き換え先が無いとき `true`・`NodeEvicted`（`:89`）、健全なとき `false`・`Healthy`（`:54`・`:94`）と書く。
  - 注意：`Evicted` は退避の永続的な履歴ではなく、直近の調整の判定である。置き換え後の次の調整で、新しいノードが健全なら `false`・`Healthy` に戻る（`:94`）。量 (e) を読むのは、退避を行った調整の直後でなければならない。S32 は 1 回の調整の直後に読んでいる（`:3526-3547`）。
- 射影の語彙：`CanonicalResult` は `Status`・`HTTPStatus`・`Error`・`Object`・`Objects`・`Flags`・`Counts`・`Matrix`・`Notes` を持つ（`core/k8sdiff/canonical.go:222-232`）。`CanonicalObject` は `AssignedNode`・`Phase`・`Conditions`・`Replicas` を持つ。`CompareEquiv` は `diffResults` で全欄を比べる（`:386-439`）。[[0041]] 決定 3 は、時刻を「前回値から変化したか」の述語に、UID を記号エイリアスに還元する。本 ADR の射影はこれらの範囲に収まる。
- 出発点の Nayutar 側の入力：S31 は `Register`・`SetReady`・`SetNotReady` を呼ぶだけで `GrantEviction` を呼ばない（`:3349`）。S32 は `SetNotReady(…, 110)` のあと `GrantEviction(…, 112, 2)` を呼ぶ（`:3515,3522`）。許可を出す製品の経路は検出器の提案だけである（`core/liveness/detector/detector.go:602-604` の条件、`:606` の `ActProposeEvictable`）。
- Nayutar 側の進め方：k8sdiff に `Controller.Run` は無く、テストが `controller.ExecutePlacementReconcile` を呼ぶ（`:3359,3500,3526`）。`WatchSource` はテナントの kind だけを束ねる（`core/controller/runner.go:130-136`）。S31・S32 に `nodesim` は無い（`nodesim` は `:3220-3235` の S30 だけ）。生 Watch は `K8sClient.WatchRaw`（`core/k8sdiff/k8sclient_k8sdiff.go:462`）で、既に別のシナリオが使う（`:942` ほか）。
- 辞書順の選択：`SelectPlacementNode` は適格（`Ready` かつ `!Evictable`）な候補の辞書順最小を返す（`core/work/bridge.go:197-215`）。S31 のノード名は `s31a-…` と `s31b-…` で、NotReady にする nodeA が辞書順で先である。S32 は Kubernetes 側が最初に選んだ `initialNode` を Nayutar 側の失敗ノードにするので（`:3488-3509`）、辞書順は実行ごとに決まる。
- 変異の実行（2026-11-30 に、本 ADR の起草担当が再実行した出力。第二回レビューで使われた overlay と試験を、リポジトリのルートから `go test -count=1 -v -overlay <overlay> -run TestReview2_0061Quantities ./core/controller/` で流した。overlay は作業木を変えない。試験は `core/work/bridge.go` の選択器に変異を当て、純粋核 `ReconcilePlacement` を、出発点（S32：失敗ノードが `notready` かつ `evictable`、S31：`notready` で許可なし）から 1 回調整し、さらに K = 3 回調整する。失敗役が辞書順で先の構成と後の構成の両方を出す。M1・M4・M5・M6 は `core/work` の試験も同じ overlay で流した）。
  - 無変異（BASE）の出力：`S32 failed-first {A:true B:1 D:true E:true Churn:0} | S32 failed-last {A:true B:1 D:true E:true Churn:0} | S31 failed-first {A:true B:1 D:true E:false Churn:0} | S31 failed-last {A:true B:1 D:true E:false Churn:0}`。
  - 表の `D` 欄は、再定義の前に試験が測った「(a)(b) が K 回の調整のあとも同じ」であり、決定 3 の (d)（置き換えの回数）ではない。`Churn` 欄は K = 3 回の調整のあいだの配置の変更回数で、(d) の Nayutar 側の値は、これに出発点の調整での変更（S32 で 1、S31 で 0）を足したものになる。再定義した (d) での比較は走らせていない。
  - 表の「先」「後」は失敗役が辞書順で先か後か。値は、変異のもとでの S32 と S31 の `{A B D E Churn}` である（BASE は上のとおり、S32 が `{true 1 true true 0}`、S31 が `{true 1 true false 0}`）。

| 変異 | 内容 | S32 先 | S32 後 | S31 先 | S31 後 | 捕まえる量 |
| --- | --- | --- | --- | --- | --- | --- |
| M1 | 許可を無視する | BASE と同じ | BASE と同じ | BASE と同じ | BASE と同じ | なし。`core/work` の `TestSelectPlacementNodeAndEviction` が落ちる（`work_test.go:921`） |
| M2 | 状態を無視して最小を選ぶ | `{false 0 true true 3}` | BASE と同じ | `{false 0 true false 0}` | BASE と同じ | 先の構成の (a)(b)。(e) は真のままで捕まえない |
| M3 | 退避しない | `{false 0 true false 0}` | `{false 0 true false 0}` | BASE と同じ | BASE と同じ | S32 の (a)(b)(e) |
| M4 | 状態を無視して最大を選ぶ | BASE と同じ | `{false 0 true true 3}` | BASE と同じ | `{false 0 true false 0}` | 後の構成の (a)(b) |
| M5 | 1 台でも非 Ready なら選ばない | `{true 0 true false 0}`（先・後とも） | 同左 | `{true 0 true false 0}`（先・後とも） | 同左 | (b)。S32 では (e) も |
| M6 | 健全なノードでも常に退避する | `{true 1 true true 3}` | 同左 | `{true 1 true true 3}` | 同左 | S31 の (e)。置き換えの回数 (d) は S32 で 4、S31 で 3 になるはずだが、実行していない（`Churn:3` が見える） |

  - M2 は先の構成でだけ、M4 は後の構成でだけ捕まる。決定 2 が 2 通りを両方走らせる理由である。
  - M6 は S32 では (a)(b)(e) がどれも BASE と同じで、`Churn:3` だけが違う。S31 では (e) が真になるので、S31 が (e) を比べれば捕まる。置き換えの回数を (d) にすれば、S32 でも `Churn:3`（配置が毎回変わる）が回数に現れて当たるはずである（実行していない）。
  - M1 は比較では捕まらない。持ち主は `core/work` の単体試験である（M1・M4・M5・M6 の overlay を当てた `go test -count=1 -overlay <overlay> ./core/work/` は、いずれも `--- FAIL: TestSelectPlacementNodeAndEviction`。M1 では `work_test.go:921: notready but non-evictable node-0 must not be evicted before permit`）。
  - 無変異の `core/work` の試験は `ok` である。
- 検出の Nayutar 側の判定者：`core/liveness/AGENTS.md` と [[0024]] 決定 12 は、`livesim` のシナリオ（`go test ./core/liveness/livesim/`、シード数は `NAYUTAR_SIM_SEEDS`。既定は `-race` なしで 30、`-race` つきで 2。`core/liveness/livesim/seeds_norace_test.go`・`seeds_race_test.go`）と DRT・Lean の定理で検出と退避許可を確かめると定める。上の試験関数名は `grep -n "^func Test" core/liveness/livesim/livesim_test.go` の出力から引いた。
- 現状の `SetKWOKNodeStatus` は `Ready` と `not-ready:NoExecute` の taint を merge patch で直接書く（`core/k8sdiff/k8sclient_k8sdiff.go:710-722`）。これに替わる駆動は [[0060]] が決める。

### (b) 一次資料（調査担当が Kubernetes v1.37.0 のタグで読んだもの。本 ADR の執筆時に開き直していない）

- `DisruptionTarget`：`pkg/controller/tainteviction/taint_eviction.go:107-148`。taint-eviction-controller は Pod の status に `DisruptionTarget=True`（reason `DeletionByTaintManager`、message "Taint manager: deleting due to NoExecute taint"）を PATCH してから削除する。`tolerationSeconds <= 0` は即時、複数の taint があれば最小値（`:160-176`、`:451-495`）。
- 既定の許容：`plugin/pkg/admission/defaulttolerationseconds/admission.go:44-45`（既定 300 秒。Pod が `not-ready` / `unreachable` の `NoExecute` 許容を既に持てば足さない）。
- node-lifecycle の既定：`pkg/controller/nodelifecycle/config/v1alpha1/defaults.go:36-52`（猶予 50 秒、起動猶予 60 秒、監視周期 5 秒）、`cmd/kube-controller-manager/app/options/nodelifecyclecontroller.go:36-52`（`--node-eviction-rate 0.1`、`--secondary-node-eviction-rate 0.01`、`--large-cluster-size-threshold 50`、`--unhealthy-zone-threshold 0.55`）。
- `node_lifecycle_controller.go`：`Ready=False` は `not-ready`、`Ready=Unknown` は `unreachable`（`:795-842`）。猶予超過での `Unknown` への遷移は `tryUpdateNodeHealth`（`:844-1047`）。ゾーンの部分障害での退避停止は `:1214-1229`・`:1263-1275`・`:1334-1355`、Ready が 0 台のときの全 taint 除去は `:1049-1105`。
- スケジューラ：`pkg/scheduler/framework/plugins/helper/taint.go:21-28` の `DoNotScheduleTaintsFilterFunc` は `NoSchedule` と `NoExecute` の両方を見る。`not-ready:NoSchedule` は node-lifecycle-controller が `Ready=False` を見て付ける（`:539-592`）。Pod が通常許容するのは `NoExecute` だけなので、新しい配置を妨げる。
- 上流の試験の層：`test/e2e/node/taints.go` は taint から退避だけ（組み込みでない独自キーを使う）、`test/integration/node/lifecycle_test.go` の `TestTaintBasedEvictions` は condition から taint を経て退避まで。心拍の停止から検出までを試験する例は、調査担当が見つけられなかった。
- 文書（`kubernetes.io/docs/concepts/scheduling-eviction/taint-and-toleration/`、`.../architecture/nodes/`）は `main` ブランチ版を参照した。`release-1.37` 版は取得できていない。

### (c) 予測・意見・未確認

- 【予測】Kubernetes 側の `DisruptionTarget` の `MODIFIED` は、生の Watch なら `DELETED` より前に届く（同じ Pod への PATCH のあとの Delete である）。List では kwok の `pod-delete` の速さ次第で読めないので、履歴で読む（決定 4）。実走で確かめていない。
- 【意見】小クラスタで、Kubernetes の「障害ゾーンでの退避停止」は、本 ADR の比較の外に置いても、シナリオの構成（NotReady にするノードを 1 台に限る）で踏まないようにできる。実走していない。
- 【未確認】`Ready=False` を kwok が維持し続けるか。これは [[0060]] の前提である。
- S31・S32 は時間・レート制限・taint の語彙・過半停止を比べない。これらを `DIVERGE-SPEC` のシナリオにするかは後の ADR が決める。
- 【未確認】静止窓が明けた時点で、置換の Pod が `Running` として Watch に現れているか。同点の偽ノード 2 台をスケジューラがどう選ぶか。いずれも実走していない。

### 確かめていない範囲

- kind・kwok・Docker は起動していない。Kubernetes 側の挙動は、すべてソースの読みである。
- 一次資料 (b) は、本 ADR の執筆時には開き直していない（調査担当の報告の引用）。
- `Aggregator.Run` を `core/k8sdiff` のハーネスから動かせるか（輸送と時計の用意）は調べていない。
- 実クラスタを使う `go test -tags k8sdiff` は走らせていない。変異の実行（上）は純粋な核の試験で、実クラスタに触れない。上の `path:line` は、今日ファイルを開いて確かめた行である。

## 検討した代替案

- **検出を `EQUIV` の真偽値として比べる（「心拍停止がやがて not-ready に至る」）。** 検出も覆える。しかし Kubernetes 側に Lease 失効を走らせる必要があり、[[0060]] はそれを採らない（既定で約 55 秒、kwok の内部実装への依存）。走らせても、意図して違う時間の設計（φ と 50 秒の猶予）を「同じ」と読ませる比較になり、緑が検出の等価性を意味してしまう。
- **各側の検出時間を固定する `DIVERGE-SPEC` を足す。** 時間の差を回帰として監視できる。しかし `DIVERGE-SPEC` は両側を走らせる契約で、Kubernetes 側が 55 秒以上かかり kwok の内部に依存する。Nayutar 側の検出時間は `livesim` がすでにシード 30 本（`-race` なしのとき）で確かめている（[[0024]] 決定 12）。重ねる利得が薄い。Kubernetes の検出時間は上流の仕様の再確認で、Nayutar の製品を守らない。
- **時間を許容幅つきで比べる。** 比較の枠は残る。しかしクラスタの負荷で揺れる時間を閾値で判定するのは、典型的に不安定なオラクルになる。[[0018]]・[[0041]] の「偽陽性 0 件」に反する。
- **最終的な複製数と配置先のノード名だけを比べる。** 最も堅い。しかし死んだノードに複製が残っていても通ってしまう。(a)(b)(d)(e) を落とすと、退避が行われなかった回帰を見逃す。
- **今日のシナリオを保つ（テストが遷移と許可を注入し、ノード名・個数・待ちの成功を比べる）。** 変更が要らない。しかし Kubernetes 側は `Ready=False` の直接書き込みが kwok に打ち消される（[[0048]] の予測）うえ、Nayutar 側は遷移の時刻と許可を定数で与えており、`EQUIV` はテストを自身と比べる形になる（[[0048]] 決定 2 (c)）。
- **上流が採る分割に倣う。** 上流は、taint から退避までと、condition から taint を経て退避までを別の試験で見て、心拍停止からの検出は試験していない。本 ADR はこの層の取り方を取り入れ、検出を比較の外に置く。比べる量の組み合わせ (a)(b)(d)(e)、役割への射影、履歴による (e)、Nayutar 側の出発点の注入は Nayutar 固有の定めである。

## 影響とトレードオフ

- **得るもの**
  - `EQUIV` が主張する範囲が、両側で同じ意味を持つ量だけになる。時間・レート制限・taint 語彙の差に引きずられた偽陽性の源が無くなる。
  - 緑が何を覆い、何を覆わないかが ADR に書かれる。検出は Nayutar 自身のオラクルが受け持つので、責任の置き場が明確になる。
- **失うもの**
  - 検出（心拍停止から `NotReady` まで）を Kubernetes と並べて見る機会。検出の回帰は `livesim`・DRT・Lean が見るので、外のオラクルによる独立の確認は得られない。
  - 「集約器が `evictable` を出し、`unit-placement` がそれを読んで退避する」つなぎ目を覆うオラクルは、今日どこにも無い。clustersim の許可の経路（`core/sim/clustersim/sim.go:1246-1257`）はノードのユニットを止めるだけで配置コントローラを走らせず、`core/sim/clustersim/controller_clustersim_test.go:443-460` と `core/controller/controller_test.go:133-150` は許可を登録簿へ直接注入する。本 ADR の S32 も許可を注入する。このつなぎ目は後の ADR の課題として残る。
  - 許可の規則（許可が無い間は配置済み）は、この比較では守られない。`core/work/work_test.go` の単体試験が守る。
  - [[0041]] 決定 5 の領域 6 の「ハートビート停止」の部分。これを比較の外に置く。領域 6 の下限（4 本以上）は保たれる。シナリオを消すのではなく、比べる量を絞る。
- **引き受けるリスク**
  - 出発点の対応（決定 1）は、設計上の同一視であり、機械的に証明された等価ではない。`Unknown`（Kubernetes の `unreachable`）に当たる経路は比べない。
  - 量 (e) は、出発点より前に張った生の Watch が履歴を取りこぼさないことに依存する。接続断やコンパクションで履歴が欠けると (e) は読めない。実走で確かめていない。
  - Nayutar 側の出発点を登録簿の API で作ると、検出器と集約器は通らない。これは決定 7 で受け入れる。
- **今後の検証ゲート**
  - シナリオを書き直したあとの [[0048]] 決定 2 (a) の実クラスタ実行（`NAYUTAR_K8S_KUBECONFIG=... go test -count=1 -v -tags k8sdiff ./core/k8sdiff/...`）。S31・S32 が (a)(b)(d)(e) について通ること（(d) は S32 で 1、S31 で 0）、Nayutar 側の比較値に注入が無いこと（注入するのは出発点の許可だけ）を、コードの確認で確かめる。加えて、根拠の変異表の M2〜M6 を当てた Nayutar 側が、書き直した S31・S32 で、表の「捕まえる量」の列のとおりに失敗することを確かめる（M2 と M4 は失敗役の辞書順 2 通りで）。M1 は本比較では捕まらず、`core/work` の試験の責務である。
  - Nayutar の検出の判定は `go test ./core/liveness/livesim/`・`go test -tags drt ./core/drt/...`・`(cd spec && lake comparator)`（[[0024]]）。
  - 撤退条件：出発点の同一視のせいで、実クラスタの実行記録（[[0048]] 決定 5）に偽陽性が出たとき、または検出を Kubernetes と比べる必要が [[0018]] の改定で生じたときは、本 ADR を `supersedes` する ADR を起票する。

## 関連ADR

- [[0024]]：ノードの死活監視。検出の判定者であり、退避許可の定義元。
- [[0041]]：差分オラクルの設計。領域 6 の文言をこのシナリオについて狭める。
- [[0048]]：決定 2 (c) の製品経路の要求を適用する。
- [[0060]]：Kubernetes 側の駆動（kwok が `Ready=False` を保持）、待ちの上限、静止窓の長さ。本 ADR の出発点の前提。駆動の方法は [[0060]]、領域 6 の「ハートビート停止」の狭め方は本 ADR が決める。
- [[0046]]：`ShouldEvictPlacement` の規則の根拠（NotReady でも許可が無ければ配置済み）。
- [[0058]]・[[0059]]：Watch のシナリオ（本 ADR の対象外）。
- [[0053]]〜[[0057]]：`unit-placement` の収束の証明（本 ADR の対象外）。
