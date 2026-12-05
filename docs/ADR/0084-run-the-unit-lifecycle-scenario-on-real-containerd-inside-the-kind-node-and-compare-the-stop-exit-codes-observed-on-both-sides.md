---
title: unit のライフサイクルのシナリオ（S30）は、kind ノードの中の実 containerd で lk-node を動かし、停止時に両側で観測した終了コードを比べる
status: accepted
date: 2026-12-05
depends-on: ["0031", "0041", "0047", "0048"]
---

# 0084: unit のライフサイクルのシナリオ（S30）は、kind ノードの中の実 containerd で lk-node を動かし、停止時に両側で観測した終了コードを比べる

## コンテキスト

[[0048]] は差分オラクル（`core/k8sdiff`）の既知の欠陥 5 として、S30 について次を挙げた。Nayutar 側の終了コードは、テストが模擬の実行系 `nodesim` に注入した値である。Nayutar の `unit` の spec にはコマンドが無い。シナリオ名にある「停止」は、どちらの側でも試していない。[[0048]] 決定 2 は、欠陥の解消と、比較が製品経路を通ることを求めるが、S30 の Nayutar 側を何で動かすかは決めていない。

選択肢は 2 つあった。模擬の実行系のまま、注入をやめて spec から終了コードを導く形にするか、[[0031]] の実行系（`cmd/lk-node` と containerd v2.3 のアダプタ）を実際に動かすかである。所有者は 2026-12-04 に後者を選んだ。本 ADR は、その実現の形と、停止の比較の作り方を記録する。

停止の比較には、もう 1 つ決めることがあった。最初の実装は、Kubernetes 側では Pod が消えたことを、Nayutar 側では終了コードが 0・143・137 のどれかであることを確かめて、両側に同じ定数（`stopped`）を入れていた。差分レビュー（2026-12-04）は、猶予つきの停止を即 `SIGKILL` に置き換える製品の変異が、この比較を通ることを示した。

## 決定

**S30 の Nayutar 側は、kind のノードコンテナの中の実 containerd で `cmd/lk-node` を動かす。停止を含む 4 つの場合のすべてで、両側がそれぞれ観測した終了コードを比べる。**

1. **Nayutar 側の実行系。**
   - `cmd/lk-node` を静的リンク（`CGO_ENABLED=0`、`linux/amd64`）でビルドし、kind のノードコンテナ（`NAYUTAR_K8S_NODE_CONTAINER`）の `/var/tmp/` の下へ、`docker exec -i` の標準入力で送る。`docker cp` は使わない（根拠 (c)）。
   - ノードコンテナの containerd（`/run/containerd/containerd.sock`）を、シナリオごとに別の containerd の名前空間で使う。
   - CNI プラグインは、ワークフローが v1.9.0 を SHA-256 で検証して `/opt/nayutar-cni/bin`（`NAYUTAR_K8S_CNI_BIN_DIR`）に置く。kind のノードの `/opt/cni/bin` には `bridge` が無いからである。
   - unit はテナントに属させず、[[0033]] のポリシーも置かない。kind 自身の Pod の通信を、Nayutar の転送の既定拒否で止めないためである。
   - unit の定義は、`work.ToNodeUnit` が `unit` の spec から作った値を LKAL のノード設定にして `lk-node -config` に渡す。終了コードは `lk-node` が標準出力に出す状態の行（`unit=… phase=… restarts=… exited=… exitCode=…`）から読む。テストは値を注入しない。
   - 必要な環境変数（`NAYUTAR_K8S_LK_NODE_BIN`・`NAYUTAR_K8S_NODE_CONTAINER`・`NAYUTAR_K8S_CNI_BIN_DIR`）が無いときは、スキップせず失敗させる。
2. **比べる場合は 4 つ。** どの場合も、両側の値は観測した終了コードである。期待値の定数は、どちらの側にも書かない。
   - `zero`：`sh -c "exit 0"`。
   - `nonzero`：`sh -c "exit 7"`。
   - `stop`：`trap 'exit 0' TERM` を置いて待つコマンドを、猶予 2 秒で止める。
   - `stopUntrapped`：`TERM` を捕まえずに待つコマンドを、猶予 2 秒で止める。PID 1 のシェルは `TERM` を無視するので、両側とも猶予のあとの `KILL` に進む。
3. **Kubernetes 側の停止の観測。** 停止させる Pod に finalizer（`k8sdiff.nayutar.test/observe-exit`）を付けて作る。`gracePeriodSeconds=2` で DELETE し、Pod の `status.containerStatuses[0].state.terminated` が現れるまで条件待ちをして、サーバのオブジェクトから終了コードを読む。そのあと finalizer を外し、404 になるまで待つ。terminated が現れなければ失敗とする。
4. **Kubernetes 側の終了コードは `k8smap` を通す。** サーバの Pod を `k8smap.FromKRM`（[[0047]] 決定 5 の投影）と `work.DecodeUnitStatus` に通して `lastExitCode` を得る。同じ値を `containerStatuses` から直接読んだ値と突き合わせ、食い違えば失敗とする。
5. **後始末を確かめる。** シナリオの終わりに、タスク・コンテナ・イメージ（`ctr images rm --sync`）・containerd の名前空間・netns・ブリッジ・送ったバイナリを消す。消したあとで containerd の名前空間の一覧を取り、シナリオの名前空間が残っていれば試験のエラーにする。

**本 ADR が決めないこと。** 再起動とバックオフの比較。CSI や複数コンテナの unit。`lk-node` を Kubernetes の外の専用ノードで動かす構成。

## 根拠（調査結果・出典）

### (a) 実行した検証（手元の kind v1.37.0 クラスタ。[[0048]] 決定 2 の根拠には使わない）

- `go test -count=1 -tags k8sdiff -run TestK8sDiff_S30_ -v ./core/k8sdiff/...`：`--- PASS: TestK8sDiff_S30_UnitLifecycleRunExitCodeAndStop (19.45s)`。実行のあと、ノードコンテナの `ctr namespaces ls -q` に、この実行の名前空間は残っていなかった。
- 製品の変異を入れた `lk-node` を `go build -overlay` で作り、同じ試験を流した（作業ツリーは変えていない）。
  - `core/node/runner.go` の `ActionTermTask` が送るシグナルを `SIGKILL` に変える：`[S30 EQUIV] k8s != nayutar: objects[1].exitCode: 0 != 137` で失敗。
  - `ActionKillTask` が送るシグナルを `SIGTERM` に変える（`KILL` へ進まない）：`stopUntrapped` の unit が止まらず、試験は 150 秒後に失敗。
- 陰性対照：何もしない偽の `lk-node` を渡すと失敗する。環境変数が無いと、スキップではなく失敗する。

### (b) リポジトリの事実

- [[0048]] の根拠節の既知の欠陥 5 が、注入された終了コードと、試されていない停止を記録している。
- `k8smap.FromKRM` は、`status.phase` が `Succeeded` か `Failed` のとき、`containerStatuses[0].state.terminated.exitCode` を `status.lastExitCode` に写す（`core/k8smap/codec_krm.go:1643-1683`）。

### (c) 手元で確かめたノードコンテナの事実（kind v0.33.0、ノードイメージ v1.37.0）

- containerd は v2.3.4 で、ソケットは `/run/containerd/containerd.sock` にある。
- `/tmp` と `/run` は tmpfs である。`docker cp` でここへ送ったファイルは見えなかった（`Could not find the file /tmp/nayutar-s30-…`）。
- `/opt/cni/bin` に `bridge` プラグインが無い。

### (d) 外部の資料（2026-12-04 の調査。検索結果が引用した公式ページの記述であり、ページ本文は開いていない）

- Pod の削除では、kubelet が `TERM` を送り、猶予のあと `KILL` を送る。削除された Pod は、API から消える前に終了の状態と終了コードを `containerStatuses` に持つ。finalizer は、外されるまで API からの削除を遅らせる（<https://kubernetes.io/docs/concepts/workloads/pods/pod-lifecycle/#termination-of-pods>）。「finalizer を使えば終了の状態を確実に読める」は、この 2 つからの推論であり、そう書いた一次資料は見つけていない。
- `DeleteOptions.gracePeriodSeconds` は Pod の `terminationGracePeriodSeconds` を上書きする。
- `docker cp` は tmpfs の中身を扱えない（Docker の `docker container cp` のリファレンス）。
- containerd では、シグナルで終わったタスクの終了コードは `128 + シグナル番号` である（`SIGKILL` なら 137）。`ctr images rm --sync` は、イメージと関連する資源を同期的に消す。
- containerd の名前空間を消す前に何を空にする必要があるかは、一次資料で確かめられなかった。決定 5 が、消したあとに一覧で確かめる形にしているのは、このためである。

## 検討した代替案

- **模擬の実行系 `nodesim` のまま、注入をやめる**：クラスタの準備が要らず速い。しかし、終了コードを決めるのは模擬のコードであり、[[0031]] の実行系は通らない。所有者はこれを選ばなかった。
- **停止を「止まったこと」だけで比べる**：最初の実装の形である。両側が同じ定数になり、即 `SIGKILL` の変異を通す（差分レビューで実測）。採らない。
- **Nayutar 側の停止の終了コードを 0・143・137 のどれでも受け入れる**：実行系の差を吸収できる。しかし、受け入れる集合が、区別したい誤り（`TERM` を送らない）を含んでしまう。採らない。
- **Kubernetes 側で、finalizer を使わずに watch で終了の状態を拾う**：Pod の形を変えずに済む。しかし、終了の状態の更新と削除のあいだの時間は短く、読めることを保証する資料を見つけていない。finalizer は、読めるまでオブジェクトを残す。採らない。
- **`stopUntrapped` を置かない**：実行時間が数秒短くなる。しかし、`KILL` へ進まない変異は、`TERM` を捕まえる場合だけでは見つからない（その場合は `TERM` で止まる）。採らない。

## 影響とトレードオフ

- 差分オラクルのワークフロー（[[0045]]）に、`lk-node` のビルド、CNI プラグインの取得と検証、3 つの環境変数が増える。スイートは kind のノードコンテナへの `docker exec` に依存する。
- S30 は手元で 19 秒ほどかかる。CI での所要時間は測っていない。
- unit をテナントに属させないので、S30 はテナント別ブリッジとポリシーを通らない。これらは S23〜S28・S33 と [[0033]] の試験が受け持つ。
- finalizer を外す前に試験が落ちると、Namespace の削除が止まる。後始末で finalizer を外す予備を置いているが、試験のプロセスが強制終了された場合は残る。
- (a) の結果は手元のクラスタのものである。[[0048]] 決定 2 が求める CI の実クラスタでの合格と記録は、まだ無い。

## 関連ADR

- [[0031]]：`cmd/lk-node` と containerd v2.3 の直接駆動。
- [[0041]]：シナリオの領域配分と `EQUIV` の比較。
- [[0047]]：`k8smap` による status の投影。
- [[0048]]：既知の欠陥 5 と、実装済みの扱いに戻す条件。
- [[0033]]：テナント別ブリッジとポリシー（S30 は通らない）。
- [[0045]]：ワークフロー。
