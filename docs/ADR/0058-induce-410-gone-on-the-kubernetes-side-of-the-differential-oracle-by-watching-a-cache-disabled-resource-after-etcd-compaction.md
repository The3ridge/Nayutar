---
title: Kubernetes 側の 410 Gone は、watch キャッシュを無効にした Secret を etcd コンパクション後に古い resourceVersion から watch して誘発する
status: proposed
date: 2026-11-30
depends-on: ["0018", "0041", "0045", "0048"]
---

# 0058: Kubernetes 側の 410 Gone は、watch キャッシュを無効にした Secret を etcd コンパクション後に古い resourceVersion から watch して誘発する

## コンテキスト

[[0041]] 決定 4 は、差分オラクルの `410 Gone` を決定論的に誘発する方法として、`kind` の `kubeadmConfigPatches` で `kube-apiserver` に短い `--etcd-compaction-interval` と「適切な watch cache 上限」を設定するか、対象 Namespace への既定回数の更新で保持窓を溢れさせる、と書いた（`docs/ADR/0041-*.md:47`、原文は「対象 Namespace への既定回数更新によって保持窓溢れを決定論的に発生させる」）。[[0041]] は `accepted` である。

[[0048]] 既知の欠陥 2 は、S05 がこの 2 つのどちらも実現していないことを挙げた。`k8s-diff.yml` の設定は `etcd-compaction-interval: "5s"` だけで、S05 は ConfigMap に 5 回更新を入れて 25 秒待つだけである。[[0048]] 決定 3 は、S05 が 25 秒以内に `410` を返さないという見込みをレビューの予測として扱い、最初の実クラスタ実行で判定するとした。[[0048]] 決定 2 (b) は、[[0041]] が方法を名指しした箇所を別の方法に変えるなら [[0041]] に依存する ADR を起票することを求め、「Kubernetes 側で決定論的に再現できない、というだけでは理由にならない」としている。ただし [[0048]] 自身は Kubernetes の一次資料を開いていない。

2026-11-30 に Kubernetes v1.37.0 のソースを読んだ（根拠節）。結果は、[[0041]] 決定 4 の 2 つの手段がどちらも v1.37.0 では成り立たず、S05 の現在の構成では ConfigMap の watch に `410` が返らない見込みが強い、というものである。本 ADR は、Kubernetes 側で期限切れを誘発して観測する方法を 1 つ決める。両系統に流す操作列と比較する値は別の決定であり、[[0068]] が決める。実クラスタでは何も流していない。以下の Kubernetes の挙動はすべて「ソースを読んだ結果」であり、観測した事実ではない。

## 決定

**S05 の Kubernetes 側は、watch キャッシュを無効にした専用リソース（Secret）を、`kube-apiserver` の etcd コンパクションが記録済みのリビジョンを越えたあとに、古い `resourceVersion` から watch することで `410 Gone` を誘発し、観測する。** 以下は、この 1 つの決定の仕組みと範囲である。

1. **リソースとフラグ。**
   - S05 の Kubernetes 側は Secret を使う。選ぶ理由は、`core/k8sdiff/` のどのシナリオも Secret を使っておらず、Namespace に Secret を自動で作る部品も無い（`kube-root-ca.crt` は ConfigMap である）ので、キャッシュを無効にしても他のシナリオの経路に触れないことだけである。「新しい Namespace に Secret を自動で作る部品は無い」は【予測】である。Kubernetes v1.37.0 のスパースチェックアウトには `pkg/controller/serviceaccount` などコントローラ側のソースが無く、開いて確かめていない。[[0068]] の操作列は、作成直後の Namespace に Secret が無いことに頼るので、[[0068]] 手順 1 の最初の List で確かめる。
   - `.github/workflows/k8s-diff.yml` の `kube-apiserver` の `extraArgs`（kubeadm v1beta4 の `name` / `value` のリスト）に `name: "watch-cache-sizes"`、`value: "secrets#0"` を足す。既存の `etcd-compaction-interval: "5s"` は残す。
   - S01〜S04 が使う ConfigMap の watch は、これまでどおり watch キャッシュを通る。ConfigMap のキャッシュは無効にしない。
2. **Kubernetes 側の手順。**
   - 作成した Secret の `resourceVersion` X を記録する。
   - 同じ Secret に 1 回以上更新を書く。1 回で足りる理由は根拠節にある。「2 回以上」は余裕であり、実装は 2 回以上書いてよい。
   - 有界の `Eventually`（固定 `sleep` は使わない）で、`resourceVersion=X` の watch を繰り返し開き、watch が何らかのステータスで終わるまで待つ。通常の終了（ステータス無し）やタイムアウトは再試行する。ステータスが何であっても待ちは終わり、それが期限切れ（3 項）であるかは待ちのあとで **検査する**。待ちの条件に期限切れを入れない（比べる値を待ちで強制しない）。
   - 待ちの上限は **25 秒** とする。コンパクタは「直前の周期に記録したリビジョン」までを圧縮するので、最初の更新から圧縮まで最悪で 2 周期（`2 × 5 s = 10 s`）かかる。上限の起点は最初の更新でよい。25 秒は、これに処理時間と CI のゆらぎの余裕 15 秒を足した値である。
3. **Kubernetes 側で期限切れとして観測するもの。** 次のどちらも「期限切れ」という 1 つの観測結果に写す。
   - HTTP 200 の watch ストリームの中の `ERROR` イベントで、`Status{code: 410, reason: Expired}` を運ぶもの（watch の経路はこちらになる見込み）。
   - HTTP ステータス 410。
   - 上流の e2e も `apierrors.IsGone(err) || apierrors.IsResourceExpired(err)` の両方を許す。伝送の形（HTTP 410 か、ストリーム内の `ERROR` か）は、2 系統のあいだで比べない。Nayutar 側は、配信前の追い越しを HTTP `410 Gone`、配信開始後を終端の `type = .error`（`kind = .gone, status = 410`）で出す（`core/wire/AGENTS.md:9`）。
4. **忠実度の言明。** 本 ADR が Kubernetes 側で働かせるのは、「watch キャッシュを無効にした構成」の契約である。すなわち、etcd のコンパクションで履歴が消えた revision からの watch は期限切れとして拒否される。Nayutar 側の、保持の境界より古い revision からの watch が拒否される契約（`ErrTooOld`、`core/store/watchcache/AGENTS.md:9`）とは、部品が違う。
   - API Concepts は、Kubernetes が `410` を返すことを義務づけていない。「"410 Gone" responses」の節（https://kubernetes.io/docs/reference/using-api/api-concepts/#410-gone-responses）に "Servers are not required to serve all older resource versions and may return a HTTP `410 (Gone)` status code if a client requests a `resourceVersion` older than the server has retained." とあり、続けて "depending on whether a request is served from cache or not, the API server may reply with a `410 Gone` HTTP response." と書く。
   - watch キャッシュが有効な既定の構成では、etcd のコンパクションより古い watch は `410` にならない。`CacheDelegator.Watch` は常に cacher の `Watch` に委ね（`delegator.go:96-107`）、cacher 側のコンパクタは etcd のコンパクション済みリビジョンをキャッシュ内の索引に反映するだけで（`compactor.go:65-76`）、期限切れの判定には使わない。判定は履歴リングだけで決まる（`watch_cache_history.go:236-237`）。
   - 受理済みの [[0041]] 決定 5 の領域 1 は「履歴窓超過による `410 Gone`」と書く。本 ADR は、これを「Kubernetes 側では、watch キャッシュを無効にしたリソースについて、etcd の MVCC 履歴がコンパクションで消えたことによる `410 Gone`」と読む。これは Kubernetes 側が実際に働かせる範囲の明示的な狭め方である。Kubernetes の watch キャッシュの保持窓が働くこと（窓溢れ）は、この方法では確かめない。そう主張しない。[[0041]] は `accepted` なので、この読み替えと次の決定 5 の置き換えを depends-on で行うことは、proposed の [[0048]] 決定 2 (b)・4 の前例に従うものである。ルートの `AGENTS.md` は決定の変更を `supersedes` か `retracts` で行うと定めており、どちらの形が正しいかは所有者の選択であって、本 ADR は決めない。
5. **[[0041]] 決定 4 のどの部分を置き換えるか。** v1.37 について、[[0041]] 決定 4 の次の文（`docs/ADR/0041-*.md:47`、原文のまま）のうち、「適切な watch cache 上限を設定するか、対象 Namespace への既定回数更新によって保持窓溢れを決定論的に発生させる」の部分を、本 ADR の方法で置き換える。
   > 既定 5 分の etcd コンパクションを待たず、`kind` クラスタの `kubeadmConfigPatches` で `kube-apiserver` に短い `--etcd-compaction-interval`（例：`5s`）と適切な watch cache 上限を設定するか、対象 Namespace への既定回数更新によって保持窓溢れを決定論的に発生させる。

   同じ決定 4 の「（例：5s）」は、本 ADR で固定値 `5s` になる。短い `--etcd-compaction-interval` は残す（本 ADR の方法がこれに依存する）。[[0041]] の既存の行は書き換えない。
6. **[[0048]] 決定 3 との順序と、最初の実行の扱い。** 最初の実クラスタ実行は、S05 を変更しないまま行い、予測（25 秒で `410` に届かない）を記録する。この修正は、[[0068]] の変更と一緒に、その実行を引用する PR で入れる。それまで本 ADR の方法は実クラスタで検証されていない。最初の実行で S05 が **通った** 場合も、本 ADR の方法は導入する。理由は、[[0048]] 既知の欠陥 2 が、実行の結果にかかわらず直してよいコードの事実（[[0048]] 決定 3）だからである。ここでの [[0048]] 決定 3 の「実行を待たずに」は、実行の結果を待たないという意味であり、最初の実行を飛ばすという意味ではない。ただし、通ったことは本 ADR のソースの読みに反する観測として記録し、読みを見直す契機とする（影響とトレードオフの撤退の条件）。見直しの理由であって、導入をやめる理由ではない。
7. **実装の要件。** `k8s-diff.yml` を検査する契約試験は、`etcd-compaction-interval` が `5s`、`watch-cache-sizes` が `secrets#0` であることを、名前と値の両方で固定しなければならない。今日の `core/ci_test.go:1523` は名前の文字列が現れることしか見ない。値を `5m` に変えたワークフローでも試験は通る（根拠節）。`secrets#0` 以外の値は、非ゼロなら黙って無視され、キャッシュは無効にならない。
8. **本 ADR が決めないこと。**
   - 両系統に流す共通の操作列、比べる値、定数での比較の除去は [[0068]] が決める。Nayutar 側の手順の扱いもそこで決まる。
   - S02〜S04・S06 での `kube-root-ca.crt` の扱いは [[0059]] が決める。
   - ノード障害のシナリオは [[0060]]・[[0061]] が決める。

## 根拠（調査結果・出典）

### (a) 一次資料（Kubernetes v1.37.0 のタグ、etcd v3.6.17）

2026-11-30 に kubernetes/kubernetes のタグ v1.37.0 のスパースチェックアウト（`staging/src/k8s.io/apiserver`・`test`・`cmd`・`pkg/controller/certificates` のみ）と、Go モジュールキャッシュの etcd `server/v3@v3.6.17` で、次の行を開いて確認した。下のパスと行番号は、いずれもタグ v1.37.0 のものである。チェックアウトに無い箇所は下の「確かめていない範囲」に挙げる。

- **watch キャッシュが 410 を返す条件は、コンパクションを見ない。**
  `staging/src/k8s.io/apiserver/pkg/storage/cacher/watch_cache_history.go` の `GetIntervalLocked` は `oldest` を「最後の List の RV + 1」か「リング内の最古イベントの RV」から決め、`if resourceVersion < oldest-1 { return nil, errors.NewResourceExpired(fmt.Sprintf("too old resource version: %d (%d)", resourceVersion, oldest-1)) }` で判定する（行 236-237）。引数に `compactRevision` は無い。`delegator.go:96-107` の `CacheDelegator.Watch` は常に `c.cacher.Watch` を呼び、`compactor.go:65-76` の `compactIfNeeded` は `c.wc.storage.Compact(uint64(rev))` でキャッシュ内の索引を縮めるだけである。
- **容量は固定ではなく設定もできない。**
  同ファイルは `defaultLowerBoundCapacity = 100`、`defaultUpperBoundCapacity = 100 * 1024`（行 34・37）。`resizeCacheLocked`（行 120-135）は、満杯で最古イベントの記録時刻が `eventFreshDuration` 未満なら容量を 2 倍にする。`storagebackend/config.go` は `DefaultEventsHistoryWindow = 75 * time.Second`（行 40）。`server/options/etcd.go` は `--default-watch-cache-size` に `MarkDeprecated("Watch caches are sized automatically. This flag is no-op and it will be removed in a future version.")` を付け（行 154-155）、`--watch-cache-sizes` の説明は "The only meaningful size setting to supply here is zero, which means to disable watch caching for the associated resource; all non-zero values are equivalent and mean to not disable watch caching for that resource" である（行 163-165）。非ゼロ値は "Dropping watch-cache-size for %v - watchCache size is now dynamic" と警告して捨て、`size <= 0` のときだけ `generic.UndecoratedStorage`（キャッシュなし）にする（行 513-518）。
- **kube-apiserver のコンパクタは「前の周期に記録したリビジョン」までを圧縮する。**
  `staging/src/k8s.io/apiserver/pkg/storage/etcd3/compact.go` の `runCompactLoop` は `compactTime, rev, compactRev, err = Compact(ctx, c.client, compactTime, rev)` と、毎周期に前回の戻り値の `rev` を渡す（行 205）。`Compact` は `compactRevKey` への `OpPut` を含む Txn を打ち、その応答ヘッダのリビジョンを `currentRev` として返す（行 220-231）。つまり記録されるリビジョンは、コンパクタ自身の書き込みを含む。`rev == 0`（最初の周期）は圧縮せず（"We don't compact on bootstrap."）、そうでなければ `client.Compact(ctx, rev)` を呼ぶ（行 243-247）。周期 k で記録した `R_k` は周期 k + 1 で圧縮される。最後の書き込み時刻を w とすると、w の後の最初の周期 k は `w + T` 以内、その圧縮は `w + 2T` 以内である（`T = 5 s`、2 周期で 10 秒）。複数の apiserver があるとコンパクタは CAS で 1 つになるが、kind は 1 ノードである。
- **etcd の境界は厳密な不等号である。**
  etcd v3.6.17 の `storage/mvcc/watcher_group.go:251` は `if w.minRev < compactRev {` で、真なら `WatchResponse{CompactRevision: compactRev}` を送る。`etcd3/watcher.go:470` は `clientv3.WithRev(wc.initialRev + 1)` で watch を張るので、`minRev = X + 1` である。したがって `X + 1 < compactRev`、つまり `compactRev >= X + 2` のとき期限切れになる。X は作成時のリビジョンで、1 回目の更新が `X + 1`、そのあとのコンパクタ自身の Txn が `X + 2` 以上になる。更新の後の最初の周期の `R_k` は `X + 2` 以上なので、その次の周期の圧縮で境界を越える。更新 1 回で足り、「2 回以上」は余裕である。
- **キャッシュ無効のリソースの watch は etcd に行き、期限切れは 410 になる。**
  `etcd3/errors.go:33-34` は `etcdrpc.ErrCompacted` を `errors.NewResourceExpired("The resourceVersion for the provided watch is too old.")` に写す。HTTP 層は、ストリームの開始時にヘッダ `200 OK` を先に書いて flush する（`staging/src/k8s.io/apiserver/pkg/endpoints/handlers/watch.go:342`、`BeginStream` の `w.delegateRW.WriteHeader(http.StatusOK)`）。したがって期限切れは、ストリーム内の `ERROR` イベントとして届く見込みである（この接続は【予測】であり、`transformErrorToEvent` の行は開いていない）。上流の e2e `test/e2e/apimachinery/protocol.go:85-95` は、watch の最初のイベントが `watch.Error` のとき `apierrors.IsGone(err) || apierrors.IsResourceExpired(err)` の両方を許す。
- **API Concepts の文言。** Kubernetes の API Concepts の「"410 Gone" responses」の節（https://kubernetes.io/docs/reference/using-api/api-concepts/#410-gone-responses）の "Servers are not required to serve all older resource versions and may return a HTTP `410 (Gone)` status code if a client requests a `resourceVersion` older than the server has retained."）と、同じ節の次の段落（"depending on whether a request is served from cache or not, the API server may reply with a `410 Gone` HTTP response."）。いずれも「may」である。
- **上流の前例。** `test/integration/apiserver/apiserver_test.go:403-590` の `testListOptions` が `EnableWatchCache` を切り替えて、etcd 直のコンパクション後の LIST の挙動を確かめる。Watch は対象にしていない。上流が実クラスタの watch で `410` を決定論的に誘発するテストは、調査担当は見つけていない。

### (b) リポジトリの事実（2026-11-30 に確認）

- `core/k8sdiff/scenarios_k8sdiff_test.go:1216` に S05 の関数がある。Kubernetes 側は ConfigMap を作って `kOldRV` を `:1236` に記録し、5 回更新し、25 秒の `Eventually`（`:1245`）で `WatchRaw` を `timeoutSeconds=1` で繰り返す。`410` の検出は、`WatchRaw` が返す HTTP 410 か、ストリーム終端の `IsK8sGone(st.Err())` である。取れなければ `:1270-1272` で失敗にする。
- `IsK8sGone`（`core/k8sdiff/k8sclient_k8sdiff.go:213-219`）は `HTTPStatus == 410 || Status.Code == 410 || Status.Reason == "Expired"` である。200 のストリームの中の `ERROR` フレームは、`Next()` が `decodeK8sError` で終端の誤りにして `Err()` に記録する（`:511-518`）。つまり、本 ADR の 3 項の 2 つの形は、既存のコードがすでに両方扱っている。
- 現行の S05 の比較は、ほとんど情報を運んでいない。`CanonicalResult` の `Status` は両系統とも定数 `"recovered"`、`HTTPStatus` は両系統とも定数 `http.StatusGone`（`:1334`・`:1340`）、`Object.Name` は定数 `"c"`、`Flags["gone"]` は直前の `t.Fatalf`（`:1270-1272`、Nayutar 側は `nGone` の検査）が偽なら到達しないので常に真である。実際の伝送形も期限切れの観測値も、比較に入っていない。したがって「伝送の形は比べない」は、現行の比較が妥当であることを意味しない。比較の中身の修正は [[0068]] が持つ。
- Nayutar 側は、`nc.Get`（`:1327`）で取り直しており、List も再 watch も無い。5 回更新したあとに 4 回更新を足し（`:1286-1310`）、固定の `waitTick`（`:1297`、[[0048]] 欠陥 11）を使う。本 ADR はこの側を変えない。
- `.github/workflows/k8s-diff.yml:67-75` の `extraArgs` は `- name: "etcd-compaction-interval"` / `value: "5s"` の 1 件のみで、kubeadm v1beta4 のリスト形式である。
- 契約試験 `core/ci_test.go:1523` は、`"etcd-compaction-interval"` を含む必須文字列のリストの 1 要素で、`strings.Contains(job, needle)` で検査する（値は見ない）。レビューは、試験が読むワークフローの写しを値 `5m` に替え、`go test -overlay` でその写しに差し替えて `go test -count=1 -v -run TestK8sDiffWorkflowMatchesADR0045 ./core/` を流し、試験が通ることを示した。本 ADR の作成時にも同じ手順で流し、`--- PASS: TestK8sDiffWorkflowMatchesADR0045` を得た。この ADR は試験を変えない。
- `core/k8sdiff/` のコードに Secret を使うシナリオは無い（`grep -n -i secret core/k8sdiff/*.go` が 0 件）。S01〜S04 や他の領域のシナリオは、Secret の watch に頼っていない。
- [[0041]] 決定 4 の `410 Gone` 誘発の文は `docs/ADR/0041-*.md:47` にある。

### (c) 予測・意見・未確認

- 【予測】現行の S05 は、ConfigMap の watch を watch キャッシュが答えるので 25 秒待っても `410` が返らない。ソースの読み（(a) の第 1 項）が支持するが、実行していない。
- 【予測】`--watch-cache-sizes=secrets#0` を足すと、Secret の watch は etcd に行き、2 周期以内（約 10 秒）に `ERROR` イベントの `410` / `Expired` が届く。
- 【意見】Secret のキャッシュを切っても、kind の `kube-apiserver` や `kube-controller-manager` など、Secret を watch するシステム側の部品は etcd 直経路で動き、性能が少し変わるだけである。確かめていない。
- 【メモ（[[0068]] へ、本 ADR は決めない）】再 List で得た `resourceVersion` からの watch は、およそ 1 コンパクション周期のうちに開かないと、再び期限切れになりうる。

### 確かめていない範囲

- 実クラスタで何も流していない。`kind`・`kwok`・Docker・etcd は起動していない。
- `kindest/node:v1.37.0` に入っている etcd のバージョンを確認していない。境界の読みは etcd v3.6.17 のソースである。
- Secret のキャッシュを無効にしたとき、kind のシステム側の部品（bootstrap token の処理、`kube-controller-manager` など）の起動や `--wait 120s` に影響が出るか。
- `transformErrorToEvent` と、そのイベントを HTTP 層が書く経路の行は開いていない。`pkg/controlplane` など `EventsHistoryWindow` を設定しうる他の場所は、grep していない。「watch キャッシュの容量が設定できない」はこの範囲の外では未確認である。
- 調査したのは v1.37.0 のタグだけで、v1.37.x のパッチでの変更は見ていない。

## 検討した代替案

- **B. 新しく確立した CRD の cacher を、その初期 List より古い RV で watch する。** `GetIntervalLocked` の第 1 分岐（`resourceVersion < oldest-1`）で即座に `410` が返る。待ちもフラグも要らない。窓溢れと同じ述語を使うので、キャッシュの `410` に A より近い。負ける理由は 3 つある。コードからの推論で、実機では未確認である。別のリソースから取った RV を使うので、RV は不透明という API の約束から外れる。CRD は `core/k8smap` の対象の外で、[[0048]] 決定 2 (c) の「写像がある kind は k8smap で入力を作る」と噛み合わない。A が実クラスタで失敗したときの退避先として残す。
- **C. 窓を本当に溢れさせる。** X を記録して 75 秒以上待ち、同じリソースに容量（初期 100）以上を書く。窓溢れそのものを検証でき、最も忠実である。しかし 75 秒以上の待ちと約 100 件の書き込みが要り、CI の時間予算（`timeout-minutes: 20`、[[0048]] 決定 4）を圧迫する。毎晩の専用ジョブなら成り立つが、本 ADR では採らない。容量が他の書き込みで増えている場合は、100 件では足りない。
- **D. `etcdctl compact` を直接実行する。** A の待ち時間を 1 秒未満にできる。ただしノード内の etcd の証明書のパスが要り、`docker exec` に頼る。調査担当もこれを確かめていない。キャッシュが有効なリソースには効かないので、A の補助にしかならない。採らない。
- **ConfigMap のキャッシュを無効にする。** Secret を増やさずに済む。しかし S01〜S04・S06 が使う ConfigMap の watch の経路が変わり、それらのシナリオが検証する Kubernetes の既定の経路から外れる。採らない。
- **LIST の `resourceVersionMatch=Exact` や期限切れの `continue` トークン。** `410` は本当に出る。しかし watch の履歴窓とは別の現象で、`ListFromCacheSnapshot`（beta、既定で有効）がスナップショットから答えるあいだは 200 を返すので、最悪 25 秒強かかる。S05 が比べる契約（watch の追い越し）と違うので採らない。
- **`kube-apiserver` を再起動する。** 再起動後の `listResourceVersion` は全体のリビジョンになるので、`410` は出る。しかし kind のシングルコントロールプレーンの再起動は遅く、`kube-controller-manager`・`kubelet`・KWOK の再接続でシナリオ全体を乱す。採らない。
- **`resourceVersion=1` など極小の値で組み込みリソースを watch する。** cacher の初期 List の RV が 1 以下なら `410` にならず、保証がない。採らない。
- **S05 を変えない。** 25 秒の `Eventually` が決して `410` に届かない見込みなので、赤になる。[[0018]] 決定 1 の判定を止める。採らない。
- **S05 を `DIVERGE-SPEC` に移す。** [[0048]] 決定 2 (b) が禁じている。Nayutar が意図して Kubernetes と違う設計を選んでいるのではなく、Kubernetes 側で再現する方法を変えるだけだからである。
- **上流が取っている方法。** 上流は、単体では容量を固定し、統合では apiserver 起動前に etcd へ直接コンパクションをかけ、`testListOptions` のように LIST の挙動をキャッシュの有無で切り替えて確かめ、e2e では既定のコンパクションを待つ。実クラスタの watch で窓溢れを短時間に誘発する方法は、調査担当は見つけていない。Nayutar が上流から取るのは、「`IsGone || IsResourceExpired` の両方を許す」判定と、「キャッシュの有無で経路を切り替えて etcd 直のコンパクション後の挙動を確かめる」という分け方である。キャッシュを無効にしたリソースを S05 の専用にし、他のシナリオを巻き込まない構成は Nayutar 自身の選択である。

## 影響とトレードオフ

- **得るもの。** 約 10 秒の待ちで、Kubernetes 側の `410` を決定論的に誘発できる見込みが立つ。変更は `kube-apiserver` のフラグ 1 つと、S05 の Kubernetes 側の対象 kind の置き換えに限られ、S01〜S04 の経路は変わらない。
- **失うもの。** Kubernetes の watch キャッシュの保持窓溢れは、このシナリオでは検証されない。差分オラクルが Kubernetes 側の `410` について保証するのは、「watch キャッシュを無効にした構成の契約」であり、「保持窓の実装」ではない。Kubernetes の watch キャッシュが `410` を返す経路は、v1.37 では 1 つも検証されないままになる。
- **引き受けるリスク。** Secret のキャッシュを切ったクラスタで、システム側の部品に影響が出る可能性が確かめられていない。方法そのものが実クラスタでは未検証で、最初の実行で外れる可能性が残る。`watch-cache-sizes` の値の書き間違い（`secrets#0` 以外）は、実装の契約試験が値を固定しない限り、黙って何も起こさない。
- **今後の検証ゲート。** 判定するのは、`k8s-diff.yml` の実クラスタ実行における S05 である。手元では `NAYUTAR_K8S_KUBECONFIG=... go test -count=1 -v -tags k8sdiff -run 'S05' ./core/k8sdiff/...` で確かめる。判定の順序は [[0048]] 決定 3 のとおり、まず変更前の S05 を流して予測を記録し、次に本 ADR の方法を [[0068]] の変更と一緒に入れて 25 秒以内の期限切れの観測を確かめる。
- **撤退の条件。** 次のいずれかで、本 ADR を取り下げる新しい ADR を起票する。Secret のキャッシュを切った kind が起動しない、またはシステム側の部品が失敗する。本 ADR の方法を入れても 25 秒以内に期限切れが観測されない。その場合の第一の候補は B、窓溢れそのものを要るなら C を毎晩の専用ジョブにする案である。また、変更前の S05 が最初の実行で通った場合は、本 ADR のソースの読み（ConfigMap の watch はコンパクションで `410` にならない）に反する観測として、読みの見直しを起票する。この場合も方法の導入はやめない（決定 6）。
- 実装は本 ADR の範囲外である。実装する者は、`k8s-diff.yml` と、`core/ci_test.go` の必須文字列の検査を同時に変え、2 つのフラグの名前と値を固定すること（決定 7）。

## 関連ADR

- [[0041]]：決定 4 の `410 Gone` の誘発方法のうち、watch cache の上限と更新回数の部分を v1.37 について置き換える。決定 5 領域 1 の「履歴窓超過」を、Kubernetes 側では etcd の履歴の消失と読む。短い `--etcd-compaction-interval` は引き継ぐ。
- [[0048]]：既知の欠陥 2 と決定 2 (b)・決定 3 の元になる。本 ADR はそれが求めた「[[0041]] に依存する ADR」である。
- [[0045]]：ワークフローのトリガと時間の予算。
- [[0018]]：G0 の合格条件。S05 が通らないままでは決定 1 の判定ができない。
- [[0068]]：兄弟。S05 の共通の操作列、比べる値、定数比較の除去を決める。本 ADR は決めない。
- [[0059]]：兄弟。S02〜S04・S06 の `kube-root-ca.crt` の扱いを決める。本 ADR は決めない。
- [[0060]]・[[0061]]：兄弟。ノード障害のシナリオを決める。本 ADR は決めない。
