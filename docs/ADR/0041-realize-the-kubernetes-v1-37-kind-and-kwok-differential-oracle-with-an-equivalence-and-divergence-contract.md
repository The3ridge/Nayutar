---
title: Kubernetes v1.37（kind と kwok）による外部差分オラクルを、等価契約と意図的乖離契約の二分類ハーネスで実現する
status: accepted
date: 2026-11-28
depends-on: ["0001", "0003", "0007", "0008", "0009", "0011", "0013", "0014", "0016", "0017", "0018", "0023", "0024", "0025", "0028", "0029", "0030", "0031", "0033", "0034", "0037", "0038", "0040"]
---

# 0041: Kubernetes v1.37（kind と kwok）による外部差分オラクルを、等価契約と意図的乖離契約の二分類ハーネスで実現する

## コンテキスト

[[0003]] 決定 4 は Kubernetes v1.37 系（`kind` および `kwok`）を外部の差分オラクルとして用いると定め、[[0018]] 決定 1 は G0 合格条件として「`kind` 上の Kubernetes v1.37 に対する差分が 30 シナリオ以上、偽陽性 0 件で通る」ことを課している。[[0017]] 決定 7 はこの差分ハーネスを、自作系に比較対象が揃った段階で専用 ADR として起票すると定めた。現在、ストア・watch キャッシュ（[[0007]]・[[0023]]）、ノード死活監視（[[0008]]・[[0024]]）、リソース封筒（[[0009]]・[[0025]]）、順序付きレコード集合（[[0011]]・[[0028]]）、HTTP/2 LKAL-JSON ワイヤ層と Patch（[[0029]]）、葉パス所有権（[[0013]]・[[0030]]）、containerd v2.3 直接駆動（[[0014]]・[[0031]]）、既定拒否 `nftables` ネットワークポリシー（[[0016]]・[[0033]]・[[0034]]）が実装済みであり、さらに G0 最小リソース種別・コントローラ SDK・パス写像変換核（[[0037]]・[[0038]]・[[0040]]）が揃う見込みである。

しかし Kubernetes v1.37 をオラクルとして「偽陽性 0 件」を達成するには、一次資料調査と先行研究（Sieve・Acto）から明らかになった次の 4 つの構造的障壁を設計段階で解決する必要がある。

- **意図的乖離と等価仕様の混同**：Nayutar は Certified Kubernetes を目指さず（[[0001]] 前提 5）、既定拒否 vs 既定許可（[[0016]]）、厳格単一所有・`force` 禁止・`apply`/`prune` 分離 vs Server-Side Apply（SSA）の共有所有・`force`・省略削除（[[0013]]・[[0030]]）、サーバ専用欄の厳格拒否 vs 黙殺（[[0025]]）といった意図的差異を持つ。単純な全フィールド一致比較は必然的に偽陽性を生む。
- **`kind` の CNI と `kwok` の v1.37 互換性**：`kind` 既定の `kindnet` は Kubernetes `NetworkPolicy` を一切強制しない。また `kwok` の最新安定版 `v0.8.0` のプリビルド済み `kwokctl` クラスタイメージは Kubernetes v1.36（`v0.8.0-k8s.v1.36.1`）までしか提供しておらず、無指定の `kwokctl` では基準オラクル版 v1.37 と食い違う。
- **非決定メタデータ・Admission 既定値・Watch コアレッシング**：Kubernetes は `uid`・`creationTimestamp`・`resourceVersion`・`lastTransitionTime`・`podIP`・自動生成名を非決定に付与し、Admission が `tolerationSeconds: 300` や `terminationGracePeriodSeconds` 等を自動注入する。さらに `client-go` の `DeltaFIFO` は高速な連続更新を畳み込む（coalesce）ため、そのまま Watch 差分試験に使うと欠落の誤検知が起きる。
- **結果整合性とデータプレーン同期レース**：固定の `time.Sleep` はランナー性能揺らぎで必ずフレークし、また `kube-network-policies` には Pod 起動直後の約 1 秒間 `@podips-v4` 同期前のパケットが `NFQUEUE` を素通りする既知のレースがある。

本 ADR は、Kubernetes v1.37 外部差分オラクルのクラスタ構成、CNI／KWOK の選定、30 シナリオ以上の二分類検証契約（`EQUIV` と `DIVERGE-SPEC`）、および偽陽性 0 件を担保するハーネス構造を定める。CI ワークフローの起動頻度・ランナー設定・7 日間合格証跡の運用規則は [[0045]] に分離する。

## 決定

1. **ピン留めした単一ノード `kind` v1.37.0 クラスタに `kwok v0.8.0` コントローラを同居させ、全シナリオで 1 クラスタを共有する。**
   - `kind v0.33.0` と公式ダイジェスト固定ノードイメージ `kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5` を基準オラクルとする。
   - スタンドアロン `kwokctl` の既定プリビルドイメージ（v1.36 まで）は使わず、同一の `kind` v1.37.0 クラスタ内へ `kwok v0.8.0` コントローラ（`registry.k8s.io/kwok/kwok:v0.8.0`、イメージダイジェスト固定）と `Stage` CRD を配備し、`kwok.x-k8s.io/node=fake:NoSchedule` taint を付けた偽ノードを生成する。これにより、1 つの v1.37 制御面（`kube-apiserver`・`kube-controller-manager`・`kube-scheduler`）の上で実コンテナ／実ネットワーク試験（実ノード側）と多ノード配置・死活退避試験（偽ノード側）を低メモリで両立する。
   - 1 回の試験実行でクラスタをシナリオごとに再作成せず、単一クラスタ上で **各シナリオを独立した Kubernetes Namespace ↔ 独立した Nayutar テナント** へ隔離し、終了時に後始末する。

2. **`kind` 上の `NetworkPolicy` 強制に `kindnet` + `kubernetes-sigs/kube-network-policies` を採用し、起動同期レースを陽性対照バリアで塞ぐ。**
   - 既定の `kindnet` を維持したまま、SIG Network 公式の `kubernetes-sigs/kube-network-policies`（`nftables` + `NFQUEUE` による先頭パケット検査＋判定キャッシュ、版とマニフェスト SHA-256 を固定）を `kube-system` へ DaemonSet 配備する。
   - Pod 起動直後の `@podips-v4` 同期レース（最大約 1 秒）による偽陽性を根絶するため、すべてのネットワーク疎通シナリオは **(a) Pod の `Ready` 条件到達、(b) 非空の `status.podIP` 確認、(c) 許可された対照経路（または自 NS 内の既知許可経路）の疎通成功** を必須バリアとして通過した後にのみ、拒否／許可の疎通マトリクスを判定する。
   - 撤退基準：[[0045]] の 7 日連続運用において `kube-network-policies` のデータプレーン同期レースに起因する偽陽性が 1 件でも残存した場合は、`disableDefaultCNI: true` + Calico へ切り替える後続 ADR を起票する。

3. **全シナリオを `EQUIV`（正規化等価）と `DIVERGE-SPEC`（意図的乖離契約）に厳格分類し、共通正規化射影器で比較する。**
   - 各シナリオは抽象操作列を定義し、[[0040]] の `core/k8smap` を通じて Kubernetes v1.37 と Nayutar の双方へ投入する。両系の観測結果は共通の正規化ドメインモデル `CanonicalResult` へ射影する：
     - UID・自動生成識別子は出現順の記号エイリアスへ正規化する。
     - 時刻（`since` / `lastTransitionTime`）は絶対時刻ではなく「前回値から変化したか否か」の論理述語へ還元する。
     - `resourceVersion` / `meta/revision` は生値一致を求めず、同一ストリーム内の狭義単調性・因果順序関係のみを検証する。
     - Kubernetes Admission が自動注入する未射影欄（`dnsPolicy`・`serviceAccountName` 等）は比較射影から除外し、挙動に影響する既定値（`tolerationSeconds`・`terminationGracePeriodSeconds`・`automountServiceAccountToken: false`）は変換器側で明示固定する。
   - **`EQUIV` シナリオ**：`Project(K8sResult) == Project(NayutarResult)` を要求する。`NetworkPolicy` の `EQUIV` シナリオでは、Kubernetes 側の各テスト Namespace へ事前に `default-deny-all`（`podSelector: {}`、`policyTypes: [Ingress, Egress]`）を投入して Nayutar の既定拒否と基準線を揃えたうえで、許可ルール群の疎通マトリクス `(src, dst, proto, port) -> allow | deny` を 1 対 1 比較する。
   - **`DIVERGE-SPEC` シナリオ**：両系を並列実行し、`Project(K8sResult) == ExpectedK8s` かつ `Project(NayutarResult) == ExpectedNayutar` を個別に機械検証する。意図的乖離を「テスト除外」にせず、Kubernetes 側と Nayutar 側の双方の仕様を回帰監視する。

4. **偽陽性 0 件を構造で担保する 4 つのハーネス規則を固定する。**
   - **固定スリープ禁止と静止バリア**：`time.Sleep` を一切使わず、`status.observedGeneration == meta.generation`・条件到達・上限付きポーリング `Eventually`・否定／不変性確認の安定窓 `Consistently` によって収束を待つ。
   - **生 Watch ストリーム直接消費**：Watch・WatchList・Bookmarks・`410 Gone` シナリオでは `client-go` の `DeltaFIFO` / Informer（イベント畳み込み）を介さず、生 HTTP Watch ストリームを直接消費する。比較はバイト一致ではなく不変条件オラクル（`WatchList` の `k8s.io/initial-events-end` ブックマーク以前の順不同初期集合一致、欠落なし・重複なし・キー別因果順保存・ブックマーク単調性・最終具体化状態と `List` の一致）で行う。
   - **決定論的 `410 Gone` 誘発**：既定 5 分の etcd コンパクションを待たず、`kind` クラスタの `kubeadmConfigPatches` で `kube-apiserver` に短い `--etcd-compaction-interval`（例：`5s`）と適切な watch cache 上限を設定するか、対象 Namespace への既定回数更新によって保持窓溢れを決定論的に発生させる。
   - **短縮猶予での KWOK 死活退避**：Kubernetes が通常 Pod へ既定注入する `tolerationSeconds: 300` を待たずに済むよう、死活退避シナリオでは試験 Pod に明示的な短縮値（例：`tolerationSeconds: 2`）を設定し、KWOK の Lease 更新停止／条件遷移で `node.kubernetes.io/not-ready:NoExecute`・`unreachable:NoExecute` による退避を決定論的に検証する。

5. **30 シナリオ以上の領域配分と `//go:build k8sdiff` パッケージ分離を定める。**
   - 差分ハーネスとシナリオ群は `core/k8sdiff` に置き、`//go:build k8sdiff` の下に分離する。素の `go test ./...` は Docker・`kind`・`kwok` を一切必要としない。
   - 実装時には、`core/boundaries_test.go` の `integrationTags`（`TestUntaggedTestsAvoidRealSocketsAndRealTime` の実ソケット／実時間境界除外一覧）および `.github/workflows/ci.yml` の `vulncheck` `-tags` 上位集合と否定ビルドタグ不在検査（[[0043]] 決定 5）へ `k8sdiff` を同期追加し、通常テストの境界検査と脆弱性スキャン網羅性の双方を保つ。
   - `core/ci_test.go` の `TestCorePackagesNeverSkipTests` に従い、`core/k8sdiff` 内でも `t.Skip` 系呼び出しを一切禁止し、クラスタ未起動・KWOK 未準備・CNI 未準備はいずれも即座に失敗させる。
   - G0 の 30 シナリオ以上（初期値、[[0018]] 決定 1）を次の 6 領域に配分する：
     1. **API 読み取り・Watch・WatchList・Bookmarks・`410 Gone`**（6 シナリオ以上、`EQUIV` 中心）：一貫読取（KEP-2340 相当）、`WatchList`（KEP-3157：`sendInitialEvents=true` + `resourceVersionMatch=NotOlderThan` → `initial-events-end` ブックマーク → 差分）、ブックマーク単調性、更新・削除の順序保存と重複なし、履歴窓超過による `410 Gone` と再取得回復、マルチテナント／マルチ Namespace 隔離。
     2. **リソース封筒・`generation`・`/status` サブリソース・Conditions**（5 シナリオ以上、`EQUIV` + `DIVERGE-SPEC`）：作成時 `generation = 1`・`spec` 変更時増分・`labels` / `/status` 変更時不変、`uid` 不変と楽観ロック競合、同値書き込みの版不変、`status/condition/<Type>/since` ↔ `lastTransitionTime` の状態反転連動、`DIVERGE-SPEC`（不正サーバ専用欄の K8s 黙殺 vs Nayutar 拒否）。
     3. **葉パス所有権 vs Server-Side Apply（SSA）**（6 シナリオ以上、`EQUIV` + `DIVERGE-SPEC`）：非重複葉への 2 Actor 協調更新（`EQUIV`）、他 Actor 所有葉への異値上書き拒否 `409 Conflict`（`EQUIV`）、`DIVERGE-SPEC`（同値重複の K8s 共有所有 `200` vs Nayutar `K201` `409`、省略フィールドの K8s `apply` 自動削除 vs Nayutar `apply`/`prune` 分離、`force=true` 奪取 vs `force` 禁止＋明示 `release`/`adopt`、所有メタデータの本体埋込 vs 独立 `/own/`）。
     4. **Patch・Diff・順序付きレコード集合**（4 シナリオ以上、`EQUIV`）：キー付き要素の追加・更新・削除と並び順保存、複数要素の順序入れ替え、条件付き更新の競合検出、空差分・冪等性。
     5. **NetworkPolicy 疎通マトリクスと既定挙動**（5 シナリオ以上、`EQUIV` + `DIVERGE-SPEC`）：基準線 `default-deny-all` 適用後の同一テナント疎通・双方向越境許可疎通・片側許可での越境遮断・L4 プロトコル／ポート範囲一致・確立済み戻り通信（`EQUIV`）、およびポリシー 0 件時の K8s 既定許可 vs Nayutar 既定拒否（`DIVERGE-SPEC`）。
     6. **実コンテナ実行・2 層コントローラ収束・KWOK 死活退避**（4 シナリオ以上、`EQUIV`）：`workload`→`unit`（[[0037]]・[[0038]]）のスケール上下と収束、`unit` 実コンテナ起動・終了コード報告・停止（[[0031]]）、KWOK 偽ノードの taint/toleration 配置、KWOK 偽ノードのハートビート停止→`NotReady`/`Unreachable`→退避と再配置（[[0024]]）。

## 根拠（調査結果・出典）

- **Kubernetes v1.37・`kind`・`kube-network-policies`・KWOK の一次資料（2026-11-28 確認）**：
  - Kubernetes Patch Releases（https://kubernetes.io/releases/patch-releases/ ）および v1.37 リリースブログ（https://kubernetes.io/blog/2026/09/08/kubernetes-v1-37-advancing-workload-aware-scheduling/ ）：v1.37 ("Garhwal") は 2026-08-26 に GA、Active Support 終了 2027-08-28、EOL 2027-10-28。パッチ版は v1.37.1（2026-09-15）・v1.37.2（2026-10-13）・v1.37.3（2026-11-25 予定／タグ確認）。
  - `kind v0.33.0` リリース（https://github.com/kubernetes-sigs/kind/releases/tag/v0.33.0 ）および `kind` 公式設定・既知問題（https://kind.sigs.k8s.io/docs/user/configuration/ 、https://kind.sigs.k8s.io/docs/user/known-issues/ ）：既定イメージが `kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5` であること、`@sha256` ダイジェスト固定が推奨されること、既定 `kindnet` が `NetworkPolicy` を強制しないこと、統一 cgroup v2 を要することを確認した。
  - `kubernetes-sigs/kube-network-policies`（https://github.com/kubernetes-sigs/kube-network-policies ）：SIG Network 公式の `nftables` + `NFQUEUE` ポリシー強制コントローラであり、既定 `kindnet` と併用できること、および既知イシューとして新規 Pod の `status.podIP` が `@podips-v4` に同期されるまでの最大約 1 秒間の素通りレースが報告されていることを確認した。陽性対照バリアと Calico 撤退基準はこの一次事実に基づく。
  - KWOK `v0.8.0` リリースと公式文書（https://github.com/kubernetes-sigs/kwok/releases/tag/v0.8.0 、https://kwok.sigs.k8s.io/docs/ ）：最新安定版 `v0.8.0` のプリビルド済み `kwokctl` イメージは v1.36（`v0.8.0-k8s.v1.36.1`）までであること、一方で `kwok` コントローラ自体は `kind` クラスタ内へ配備し `Stage` CRD・Node Lease Controller・`kwok.x-k8s.io/node=fake:NoSchedule` taint で実物の v1.37 制御面と連携できること、またイベント駆動停滞を防ぐ `immediateNextStage: true` や実 kubelet 不在ゆえの明示的退避駆動の必要性を確認した。
- **Kubernetes v1.37 API・コントローラ意味論の一次資料（2026-11-28 確認）**：
  - API Concepts（https://kubernetes.io/docs/reference/using-api/api-concepts/ ）、`kube-apiserver` リファレンス（https://kubernetes.io/docs/reference/command-line-tools-reference/kube-apiserver/ ）、KEP-2340・KEP-3157（https://github.com/kubernetes/enhancements/issues/3157 ）：v1.37 では `ConsistentListFromCache`（KEP-2340）が v1.34 以降 GA、`WatchList`（KEP-3157）がサーバ（v1.34 以降再有効化）・`client-go`（v1.35 以降 `WatchListClient` 有効）双方で既定有効の Beta であり、`sendInitialEvents=true` 時は `resourceVersionMatch=NotOlderThan` が必須で `k8s.io/initial-events-end: "true"` ブックマークが初期集合の境界を示すこと、`--etcd-compaction-interval` の既定が `5m0s` であることを確認した。
  - Server-Side Apply（https://kubernetes.io/docs/reference/using-api/server-side-apply/ ）：同値適用時の共有所有、省略フィールドの自動削除／既定値復元、`force=true` 奪取、`/status` 適用を確認し、[[0013]]・[[0030]] との `EQUIV` / `DIVERGE-SPEC` 境界を画定した。
  - Network Policies（https://kubernetes.io/docs/concepts/services-networking/network-policies/ ）、Taints and Tolerations（https://kubernetes.io/docs/concepts/scheduling-eviction/taint-and-toleration/ ）、Garbage Collection（https://kubernetes.io/docs/concepts/architecture/garbage-collection/ ）：既定非隔離、`default-deny-all` 記法、`node.kubernetes.io/not-ready:NoExecute` / `unreachable:NoExecute` と既定 `tolerationSeconds: 300`、Background/Foreground GC 契約を確認した。
- **差分オラクルの偽陽性排除に関する学術一次資料（2026-11-28 確認）**：
  - Sieve（OSDI '22、https://www.usenix.org/conference/osdi22/presentation/sun ）：Kubernetes コントローラの状態遷移差分オラクルでは過渡的な結果整合性ラグと Watch コアレッシングの扱いが偽陽性率を左右することを示した（摂動付きでも偽陽性率約 3.5%）。
  - Acto（SOSP '23、https://doi.org/10.1145/3600006.3613161 ）：Admission の既定値補完と結果整合性による誤検知を抑えるために、スキーマ射影と収束待ち整合性オラクルが有効であることを示した。

## 検討した代替案

- **スタンドアロンの `kwokctl create cluster` と `kind` の 2 クラスタを別々に立てる**：両ツールの構成を疎結合に保てる。しかし `kwok v0.8.0` のプリビルド済み `kwokctl` イメージは v1.36 までであり v1.37 との版乖離が生じるうえ、CI ランナー（private は 2 vCPU / 7–8 GB RAM）上で制御面を二重起動する負荷も増えるため採らない。
- **`kind` の CNI に最初から Cilium を導入する**：eBPF ベースの高度なポリシー強制ができる。しかし Cilium の operator・agent・eBPF コンパイルはランナーのメモリと起動時間を大きく消費し、[[0016]] も eBPF 比較を G2 へ送っているため G0 オラクルには過剰として採らない。
- **`kind` の CNI に最初から Calico を採用する**：`NFQUEUE` の起動同期レースが無い。しかし `disableDefaultCNI: true` と DaemonSet 展開の起動時間・メモリ消費が `kindnet` + `kube-network-policies` より重いため、まずは SIG Network 公式の軽量構成＋陽性対照バリアを採り、7 日連続運用で偽陽性が残った場合の明確な撤退先として Calico を位置づける。
- **意図的乖離のある項目を差分試験から除外し、等価項目だけで 30 シナリオを組む**：ハーネス実装が単純になる。しかし [[0001]] 前提 5 や [[0013]]・[[0016]]・[[0025]] が選んだ中核の設計差（既定拒否、単一所有、`force` 禁止、厳格拒否）が Kubernetes との対照から抜け落ち、将来の回帰で無意識に Kubernetes 側のつらさへ戻っても検知できないため採らない。
- **シナリオごとに `kind` クラスタを作り直す**：完全な環境初期化になる。しかし 30 シナリオ×30 秒で 15 分超を起動だけに費やし CI 利用時間を圧迫するため採らず、Namespace ↔ テナント分離と確実な後始末で単一クラスタを共有する。

## 影響とトレードオフ

- **得るもの**：[[0003]] 決定 4 と [[0018]] 決定 1 が要求する Kubernetes v1.37 外部差分オラクル（`kind` + `kwok`）が、意図的乖離を明示契約に落とし込んだまま 30 シナリオ以上・偽陽性 0 件で自動検証できる形になる。また素の `go test ./...` の自己完結性も損なわれない。
- **失うもの**：Kubernetes の仕様変更やパッチ更新に対するオラクルの追従は、ダイジェストピン留めの手動更新となる。また G0 時点のワークロード比較対象は [[0037]] の最小 2 層コントローラにとどまり、Deployment のローリング更新や StatefulSet・本格的なクラスタスケジューラ比較は G1 へ残る。
- **引き受けるリスク**：
  - `kube-network-policies` の `@podips-v4` 同期レースが陽性対照バリアでも吸収しきれない場合、撤退基準に従い Calico への切替作業が生じる。
  - 単一クラスタ共有下では、あるシナリオの後始末漏れやクラスタスコープ資源（KWOK 偽ノード名など）の衝突が後続シナリオへ波及しうるため、シナリオ ID 付きの命名規約と `t.Cleanup` の厳格な後始末を必須とする。
- **今後の検証ゲート**：後続の実装で `core/k8sdiff`（30 シナリオ以上、`EQUIV` / `DIVERGE-SPEC` 分類、変異・破壊検証を含む）を実装し、[[0045]] のワークフロー上で 7 日連続毎晩全件緑・偽陽性 0 件を記録することで [[0018]] 決定 1 を満たす。

## 関連ADR

- [[0001]]：Certified Kubernetes 非互換（前提 5）と機械判定オラクル中心（前提 6）の固定前提を定める。
- [[0003]]：Kubernetes v1.37 系（`kind`・`kwok`）を外部差分オラクルとする方針と初期値（30 シナリオ以上・偽陽性 0 件）を定める。
- [[0007]]・[[0023]]：Watch・WatchList・一貫読取・Bookmarks・`410 Gone` の比較対象となる watch キャッシュ仕様を定める。
- [[0008]]・[[0024]]：ノード死活監視と退避許可の仕様を定める。
- [[0009]]・[[0025]]・[[0029]]：封筒構造・2 書き込み入口・HTTP/2 LKAL-JSON ワイヤ層と Patch 仕様を定める。
- [[0011]]・[[0028]]：順序付きレコード集合の仕様を定める。
- [[0013]]・[[0030]]：SSA と対照する葉パス所有権（単一所有・`force` 禁止・`apply`/`prune` 分離）を定める。
- [[0014]]・[[0031]]：実コンテナ実行の比較対象となる containerd v2.3 直接駆動を定める。
- [[0016]]・[[0033]]・[[0034]]：既定拒否ネットワークポリシーとデータプレーン補強を定める。
- [[0017]]：外部差分オラクルの実装を本 ADR へ送った枠組み ADR。
- [[0018]]：本 ADR が決定 1 の技術基盤を与える G0 合格条件 ADR。
- [[0037]]・[[0038]]：差分シナリオが検証する G0 最小 2 層リソース種別とコントローラ SDK を定める。
- [[0040]]：本 ADR のオラクルが用いる KRM ↔ LKAL 純粋変換核と DRT を定める。
- [[0045]]：本 ADR のハーネスを CI で `main` push と毎晩定期実行し 7 日間記録を残す運用方針を定める。
