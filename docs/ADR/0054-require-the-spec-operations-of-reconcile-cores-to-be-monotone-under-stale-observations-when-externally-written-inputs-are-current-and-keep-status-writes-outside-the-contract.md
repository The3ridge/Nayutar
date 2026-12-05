---
title: 調整核の spec 操作に、外から書かれる入力が現在と内容で一致するとき、古い観測から計算しても spec rank を増やさない単調性を課し、status の書き込みは契約の外に置く
status: accepted
date: 2026-11-30
depends-on: ["0037", "0039", "0046", "0051", "0052", "0053", "0067", "0072"]
---

# 0054: 調整核の spec 操作に、外から書かれる入力が現在と内容で一致するとき、古い観測から計算しても spec rank を増やさない単調性を課し、status の書き込みは契約の外に置く

## コンテキスト

[[0046]] は、強めた ESR モデルが故障停止後も古いキャッシュからの計算と本物の CAS 競合を残すことを要求する。CAS が守るのは書き込む対象 1 件の版だけである。ほかのオブジェクトについての古い情報から計算した書き込みも、対象の版が一致すれば成功する。成功した書き込みが進捗を巻き戻すなら、収束の測度は単調に減らない。

この ADR の最初の草稿は、「どの操作も（status を含む）、どの古い snapshot から計算しても、rank を増やさない」という契約を置いていた。レビューが Go の核・Lean のモデル・外殻を実行し、この契約を撤回すべきだとした。撤回の根拠は次の 3 つである（出力は根拠 (a)）。

1. 成功した status 書き込みは、同じ出力の spec 書き込みが rank を 0 にした直後でも、古い unit 一覧から rank を 0 から 1 に増やせる。一方、成功した spec 書き込みで rank を増やしたものは、総当たりで 0 件だった。
2. unit の `phase` はノード側が書く。同じ snapshot から出る操作が `updateStatus` 1 個だけでも、ストア A では rank が 1 から 0 に減り、ストア B では 0 から 1 に増える。どの核も、status を含む契約を満たせない。
3. キャッシュを持たない `ExecuteWorkloadReconcile`（製品の呼び出し元は、まだ無い）が、すでに契約を破る。status は自分の spec 書き込みより前の unit 一覧から計算されるので、spec 書き込みで rank が 3 から 0 になった直後に、古い status の書き込みが 0 から 1 に戻す。

したがって、契約は spec の操作に狭める。status は別に扱い、収束は [[0055]] が示す。

語彙（兄弟 ADR と共通。この ADR が定義の唯一の置き場である）。
- **外から書かれる入力**: コントローラの spec 操作が読み、閉じた系の 2 つのコントローラがどちらも調整の一部として書かない入力。核ごとに次の 2 つだけである。workload の核では、workload の spec と generation（ユーザーが書く）。placement の核では、node の一覧（死活監視側が書く）。unit の `status.phase` は含めない（ノード側が書く unit の status の欄である。workload の核は `phase` を読むが、読むのは status の計算（`readyCount`、`core/controller/workload.go:109`）だけで、spec の操作は読まない。根拠 (b)）。
- **現在と内容で一致する**: snapshot の外から書かれる入力が、ストアの現在値と内容で等しい（版が同じ、ではない）。
- **自分たちの出力の観測**: unit の一覧、unit の配置、status。これらが古いことは、契約の前提を崩さない。
- **spec rank**: workload の spec rank は `workloadSpecRank d units := 2 * (badDesiredCount d units + retiredDesiredCount d units + surplusCount d units)`（status の項 `wlStatusBad` を除いた単一の正準 rank。`retiredDesiredCount` は所望添字のうち不一致かつ `hasRetiredUnitOwnedFields (desiredUnitSpecOf d) u.spec = true` である unit の個数、`spec/Nayutar/Esr.lean:1423-1456`）。[[0030]] の kisage モード表（`core/resource/ownership/plan.go`）のもとで、`Apply`（`ModeApply`）は退役葉を削除せず、`Prune`（`ModePrune`）は退役葉のみを削除して変更葉を先送りするため、退役葉と変更葉を併せ持つ unit は `Prune` と `Apply` の 2 回の spec 書き込みを要する（重み 4 → `Prune` で 2 → `Apply` で 0、退役葉のみの `Prune` は 4 → 0）。不在・退役葉なし不一致・余剰 unit は各 1 回（重み 2）である。placement は `placementSpecRank nodes units := 2 * |{u | unitPlacementSpecBad nodes u}|`（`nodes` は `placementMatched` の `s.nodes = nodes` の `nodes`、`spec/Nayutar/Esr.lean:1470-1493`）。どちらもオブジェクトごとの項の和であり、すべての状態変更 spec 書き込みが 2 以上減らす。

本 ADR は実装を伴わない方針決定である。ここで言う「核」はモデル（[[0072]]）の核と、Go の `ReconcileWorkload` / `ReconcilePlacement` の両方を指す。

## 決定

**調整核の spec 操作（`ReconcileWorkload` と `ReconcilePlacement` および Lean の `reconcileWorkload` と `reconcilePlacement` が出す、unit の spec を変える `Apply`・`Prune`・`Delete`）は、自分たちの出力についてどれだけ古い観測から計算しても、同じ出力の先行する操作のあとであっても、外から書かれる入力が現在と内容で一致するかぎり、成功した書き込みが spec rank を増やさず、ストアを変える書き込みは spec rank を厳密に減らす、という単調性を満たさなければならない。status の書き込みはこの契約の外に置く。** 次は、この 1 つの決定の条件と境界である。

1. **spec 書き込みの範囲。** workload の核では、`Apply`・`Prune`・`Delete`（`core/controller/workload.go:82-91`、`:100-110`、`:119-126`）。placement の核では、配置を書く `Apply`（`core/controller/placement.go:46-52`、`:69-75`）と `Prune`（`:81-87`）。`UpdateStatus`（`workload.go:155-163`）と `PatchStatus`（`placement.go:114-121`）は status 書き込みである。契約は、出力の 2 番目以降の操作にも課す。[[0072]] のモデルでは、成功のあとも出力の残りが続くからである（根拠 (a) の順次の総当たり）。
2. **前提は 2 つの半分で違う。**
   - 「spec rank を増やさない」の前提は、**外から書かれる入力が内容で現在であること**だけである。workload の核では、snapshot の workload の spec と generation がストアのものと等しいこと。placement の核では、snapshot の node の一覧がストアの node 記録と等しいこと。版の再利用は、この半分には効かない（根拠 (a)）。
   - 「ストアを変える書き込みは spec rank を厳密に減らす」の前提は、**両方の核で [[0067]] の補題 (v)**（`v ≥ 1` の CAS が成功したなら、snapshot の位置から書き込みまでのあいだ、対象への成功した書き込みは無い）である。版が再利用されると、同じ版の別の内容に書き込みが成功し、rank が変わらない書き込みが出る。実 `Objects`（[[0030]] の `ModeApply` / `ModePrune`）の下で、workload の核および再計算は退役葉がある既存 unit には `Prune` のみ、退役葉が無い既存 unit には `Apply` のみを発行するため、[[0067]] の補題 (v) により `Apply` は重み 2 → 0、`Prune` は重み 4 → 2（変更葉残存時）または 4 → 0（退役葉のみ時）へ厳密に減る。なお、この実 `Objects` での厳密減少は、snapshot の `workload` が `workload.schema.lkal` の既定値補完済みであること（`Objects` に保存された `workload` では `Complete` により常に成立）を前提とする。`spec/placement` は必須 2 葉（`node`・`epoch`）のみで退役葉と変更葉が混在しないため、placement 側の `Apply` / `Prune` はいずれも 2 → 0 へ厳密に減る。
   - 作成（`v = 0`）は (v) の外にある。作成は [[0052]] 決定 3 の作成専用（`CreateOnly`）により対象がストアに無いときだけ成功し、現在の所望状態の unit を作るのでその unit の項は 2 → 0 へ厳密に減る。なお実 `ModeApply` の下では、`CreateOnly` なしの upsert が退役葉と変更葉を併せ持つ既存 unit に当たると、退役葉を残したまま変更葉だけを更新するため、非増加（4 → 4、前半）は満たすが厳密減少（後半）は満たさない。したがって後半の厳密減少は作成専用の前提（[[0052]] 決定 3）に拠る。古い作成が作成後に不要になる場合（所望の replicas が減った）は、外から書かれる入力が現在でない場合であり、決定 3 に入る。
3. **前提が崩れたとき。** 古い外から書かれる入力から計算した spec 書き込みは、spec rank を増やしてよい。そうした書き込みが有限であることは [[0055]] が示す（S1）。本 ADR は有限性を主張しない。
4. **status に求めること。** (i) status は snapshot だけから計算される。(ii) **書き込みの時点で**、snapshot の unit 一覧がストアと一致するとき、書かれる status は正しい。それ以上は求めない。unit の一覧が古い間は、間違った status が書かれうる。外殻では、同じ調整の中の自分の spec 書き込みのあとにも書かれる。これは契約が許す既知のふるまいである。status の収束は [[0055]] が示す（S4）。
5. **Lean の補題の形。** 各 spec 操作は 1 つのオブジェクトだけを書き、spec rank はオブジェクトごとの項の和なので、補題は「オブジェクトごとの補題」と [[0067]] の (v) で書く。成功した書き込みの対象は、(v) によりストアと snapshot で同じ内容なので、古さによる違反は、その snapshot そのものに同じ操作を当てたときの違反に還元される。核の違反は、snapshot だけを見て検出できる。作成（`v = 0`）は決定 2 の別の論法に拠る。計算可能な核について `spec/Nayutar/Proofs/` に置く補題は、ユーザーが適用する（本 ADR は spec/ を編集しない）。
6. **検査。** 補題のほか、Go の核に対する性質テストを持つ（影響の検証ゲート）。実行時の [[0066]] は補完する。現行の `esr` DRT は Go と Lean の核の出力の一致だけを比べる（`core/drt/esr_drt_test.go:207-231`）。ストアへの適用も rank の関数も持たず、両方の核が同じ誤った status 書き込みを出すので、緑のままである。
7. **違反の扱い。** 本契約の違反は核で直す。
8. **本 ADR が決めないこと。** どの snapshot が起こるか（[[0053]]）。ストア全体の版（[[0067]]）。1 件の出力を操作ごとに実行する粒度と、競合後の対象の読み直し（[[0072]]）。有限性と収束の証明（[[0055]]）。作成専用の前提（[[0051]]・[[0052]]）。

## 根拠（調査結果・出典）

### (a) 実行した事実（2026-11-30。有限の scratch の例の総当たりである。Lean の補題は無い）

リポジトリの外の scratch の Go モジュールで、リポジトリの `ReconcileWorkload` / `ReconcilePlacement` を呼ぶ総当たりを再実行した（`GOFLAGS=-mod=mod GOPROXY=off go test -count=1 -v -run 'TestSeqWorkload|TestSeqPlacement|TestMutatedCoreStaleOnly' ./...`、約 1 分、`PASS`）。rank は Lean の定義を手で写したもの（核が新しい状態に対して出す spec 操作の数）で、Lean の `workloadRank` そのものではない。次は証明ではなく、有限の例についての列挙である。

**何を列挙したか。**
- **workload（順次の総当たり）。** 3 つの unit の枠（不在、または image が v1 か v0 で、配置済みか未配置かの 5 通り）、replicas 0〜2、ストアの現在の状態 125 通り × 古い snapshot 125 通り × status の有無 2 通り（93,750 組）。核が snapshot から出す出力を、先頭から順に、前の操作が変えたストアに対して適用する。各操作の前に、placement 側が 1 つの unit に書く 1 回の書き込み（配置を置く、または条件を書く）を挟む実行と、挟まない実行を数える（934,845 通り）。CAS が失敗したら、その出力の残りを捨てる。[[0072]] は残りを続けるので、続きの経路は実行では確かめておらず、オブジェクトごとの還元による推論だけで覆っている（競合後の再計算も列挙していない）。
- **版の数え方 2 通り。** 「ストア全体」は、変更ごとに 1 進む 1 つの数で、再利用されない（[[0067]] の方式）。「オブジェクトごと（再利用）」は、現行の Lean の数え方で、消えて再作成された同名の unit が古い版と同じ版を持ちうる。
- **作成の扱い 2 通り。** 作成専用（既存への作成は失敗）と upsert（Go の `Apply` は版を指定しない既存への作成を upsert として扱う）。
- **placement（順次の総当たり）。** unit の観測（配置・image・条件）が古く、node は現在と内容で一致する場合と、node も古い場合。出力を (1) モデルのとおり固定の期待版で、(2) 外殻のとおり成功のあとに書き込み後の unit から次の操作を計算し直して（`core/controller/roc.go:867`、`:879`、`:893-895`）、順に適用する。出力の 1 操作の前に、workload 側が同じ unit の template を書き換える 1 回の書き込みを挟む実行も数える。

**結果（今日の出力）。**

| 核 | 版の数え方 | 成功した spec 書き込み | rank を増やした | ストアを変えたが厳密に減らなかった |
| --- | --- | --- | --- | --- |
| workload（作成専用） | ストア全体 | 193,601 | 0 | 0 |
| workload（upsert） | ストア全体 | 365,025 | 0 | 0 |
| workload（作成専用） | 再利用 | 976,013 | 0 | 127,652 |
| workload（upsert） | 再利用 | 1,253,469 | 0 | 135,780 |
| placement、node 現在、固定の期待版 | ストア全体 | 768 | 0 | 0 |
| placement、node 現在、外殻の引き継ぎ | ストア全体 | 768 | 0 | 0 |
| placement、node 現在 | 再利用 | 21,504 | 0 | 7,056 |
| placement、node が古い | ストア全体 | 16,680 | 2,880 | 5,988 |

- 再利用での「厳密に減らない」の例は `NONSTRICT replicas=1 cur=[{true v1 false}…] stale=[{true v0 false}…] apply w-0 expRev=1 specRank 0->0` である。再利用が許す同じ版の別の内容に、spec 書き込みが成功する。
- placement の node が古い場合の例は、現在の node が無く古い一覧に `n2` があるとき、`apply Ps 0->1` である。node の一覧が外から書かれる入力であることの証拠である。
- 同じ placement の総当たりで、成功した status 書き込みは「node 現在、ストア全体」の固定の期待版で 72 件、引き継ぎで 328 件あり、どれも配置の状態を変えず、条件の誤りを残さなかった（`leaving Pt!=0=0`）。再利用では 2,192 件（固定）と 1,472 件（引き継ぎ）の status 書き込みが誤りを残す。これは契約の外である。
- 出力の 2 番目の操作は、モデルの固定の期待版では、自分の 1 番目の書き込みで競合しうる（`later action failed` が 128 件）。外殻の引き継ぎでは 0 件である。この食い違いは [[0072]] が扱う。

**Lean の出力（`cd spec && lake env lean` で、リポジトリの外の scratch の Lean ファイルを検査）。**
- `updateStatus w expRev=5: ok, rank 0 -> 1` と `updateStatus w expRev=7: ok, rank 0 -> 1`。どちらも unit 一覧が古い形（現在の unit が古い一覧に無い、消えた unit が古い一覧に残る）で、成功した status 書き込みが rank を増やす。
- placement の 2 つの形は別の原因である。**P1 は古い node の一覧**（キャッシュでは n1 が Ready、ストアでは n1 が退避対象）で、`apply expRev=2: ok, placementRank 0 -> 3` と `patchStatus expRev=2: ok, placementRank 0 -> 1` を出す。**P2 は版の再利用**（古い版 2 の w-0 は n1 に配置済み、再作成された版 2 の w-0 は未配置、node は現在）で、成功する書き込みは `patchStatus expRev=2: ok, placementRank 0 -> 1` の 1 行だけである。これは本 ADR が契約の外に置く status 書き込みである。版の再利用は、placement の spec 書き込みが rank を増やす原因にはならなかった。

**契約の外にした理由の出力。**
- unit 一覧が古い 3 unit の総当たり、phase が自由（140,625 組）: 成功した status 書き込み 79,579 件のうち rank を増やしたもの 32,704 件、spec は 0 件（ストアを変える spec 書き込みで厳密に減らなかったもの 0 件、upsert と作成専用の両方）。phase が一定の閉じた変種（6,561 組）: status 3,639 件中 1,452 件、spec 0 件。
- phase による不可能性: 同じ snapshot（workload の版 6、w-0 は pending）から出る操作は `updateStatus` 1 個だけで、`store A(fresh) rank 1 -> 0 ok=true`、`store B(stale) rank 0 -> 1 ok=true`。
- 外殻（キャッシュなし）: `write Apply w-0 err=<nil>  rank 3 -> 0` のあと `write UpdateStatus currentUnits=0 err=<nil>  rank 0 -> 1`。2 周目の `UpdateStatus currentUnits=1` が `rank 1 -> 0` に戻す。status の再試行は再計算しない（競合を 1 回注入すると、unit が 0 個のストアに `currentUnits=1` が書かれ、`rank 3 -> 3`）。
- 閉じた履歴（phase 一定、1,125 組）: 現行の核は status 書き込み 611 件のうち 236 件が rank を増やす。「spec の操作が残らないときだけ status を出す」核は 3 件で 0 件。ただし phase が自由だと、後者でも 1,675 件中 800 件が増やす。
- 古い replicas の往復（外から書かれる入力が古い場合）: `stale create w-1 ok=true rank 0 -> 3` のあと新しい読みの削除が戻す、が 3 周続く（ストアの版 11→13→15）。status でも `cached updateStatus ok=true rank 0->1` のあと新しい書き込みが戻す往復が 3 周続く。

**古さによる違反が snapshot 自体の違反に還元されること（決定 5）。** 今の核: 成功した spec 書き込み 10,893 件、ストアでの増加 0、snapshot を当てたときの増加 0、古い観測だけで起きる増加 0。別のオブジェクトの状態で書き込みを決める変異核（ほかの unit が未配置のとき名前の最小の unit を削除する）: ストアで 1,700、snapshot で 1,700、古い観測だけで起きるもの 0。変異核は違反するが、その違反は snapshot で見える。

- 総当たりの限界: 有限の例（unit 3 枠、replicas 0〜2、node 数は小さい）の列挙で、Lean の補題は無い。placement で workload 側の書き込みを挟んだのは template の書き換え 1 種類である。Go の再試行の閉包（`CheckThen*` の 2 回目以降）は、競合後の計算し直しとして列挙していない。

### (b) リポジトリの事実（今日、読んでコマンドで確かめた）

- `core/controller/workload.go:24-26`: `UnitName` は `workloadName + "-" + index`。削除の選択は所望の名前集合だけで決まり、古い一覧の内容に依存しない。`:109` の `existing.Status.Phase == work.PhaseRunning` が `Status.Phase` を読む唯一の行で、`readyCount` にだけ効く（status にしか効かない）。`core/controller/placement.go` に `Status.Phase` を読む行は無い。
- `core/controller/roc.go:753`（`ExecuteWorkloadReconcile` の `for _, act := range actions`）、`:809`（`ActionUpdateStatus`）: 出力の操作を順に実行し、status は最後。`ExecutePlacementReconcile` は `:867` で `currentDoc` を持ち、成功のあと `:894`・`:917`・`:940` で更新して、次の操作を `:879` などで計算し直す。
- `core/controller/roc.go:659-661`: `Delete` の NotFound は「済み」として続く。
- `core/controller/runner.go:262-273`: 時間による再投入は `ErrConflictBudgetExhausted` のときだけ。`:318-336` は、bookmark 以外の watch イベントごとに key を投入する。したがって、誤った status を直すのは次の調整であり、それを起こすのは次の watch イベントである。どの種別がどの key に結び付くかの配線は確かめていない。再同期は無い（[[0051]] コンテキスト 3）。
- `core/resource/objects.go:451-456`: `buildWriteTxn` は、参照先の mod revision の比較（`delta.Compare`）を本体の `Txn` に入れる。複数キーの比較の仕組みは、すでにある。
- `spec/Nayutar/Esr.lean:1095-1110`、`:1133-1136`: 両 rank は、オブジェクトごとの項（`unitMatchesDesired`、`isSurplusUnit`、`unitPlacementSpecBad`）の和である。
- `grep PatchStatus|UpdateStatus core/node cmd/lk-node` は、テスト以外で空である。ノード側が unit の status を書く製品のコードは、いま無い。

### (c) 一次資料

- Sieve (OSDI '22) §2: "Controllers often operate on stale states, due to asynchrony and the extensive uses of caches ... a Kubernetes controller's view may 'time travel' to a state it observed in the past." https://www.usenix.org/system/files/osdi22-sun.pdf
- Anvil (OSDI '24) §4.3.1 p.655: "time-of-check to time-of-use (TOCTOU) issues can happen when the cluster state has changed since the last time the controller queried it, but the controller issues an update based on its stale view". https://www.usenix.org/system/files/osdi24-sun-xudong.pdf
- Welder (SOSP '26) §4.1 の Iter-ESR は、自然数の測度の単調な非増加を前提に強い帰納法で証明する。https://cathy-cai.page/pubs/welder26.pdf
- 調査報告は、Anvil と Welder の本文に "cache" の語が無いとする。両モデルは古さを読みと書きの間の TOCTOU に限る。

### (d) 予測・意見・未確認

- 【予測】クラッシュを繰り返すコンテナの phase は安定しない。status が収束しない原因になりうる（[[0055]] が扱う）。
- 【意見】status を spec rank から切り離すと、契約の真偽が兄弟の rank の定義に左右されなくなる。
- 【予測】作成（`v = 0`）が厳密に減らす、という決定 2 の主張は、Lean では書いていない。
- 確かめていない範囲: Lean の補題はどれも無い（本 ADR の主張はすべて有限の scratch の例の列挙と、コードを読んだ推論である）。clustersim と `go test -tags drt` は走らせていない。Sieve の Fig. 5 と KEP-5647 の本文は読んでいない。[[0051]] 決定 4 の、失敗理由を status に書く経路は未実装で、実行していない。placement の spec 書き込みに対する、phase が自由な総当たりは作っていない。etcd 上で結果不明の `Txn` が後から適用される場合（[[0052]]）は列挙していない。

## 検討した代替案

1. **草稿の契約（status を含むすべての操作）を、核に課す。** 上の 3 点で偽である。phase については、どの核も満たせない。
2. **spec の操作が残る出力では status を出さない核にする。** 閉じた総当たりで違反が 0 件になる（3 件の status 書き込みのみ）。しかし phase が自由だと 800 件の違反が残り、phase の不可能性は消えない。status の観測できる意味も変わる（調整の途中では `CurrentUnits` と `Progressing` が出ない）。これは独立した決定であり、本 ADR は選ばない。
3. **計算に使った版を status に刻む。** 古い status を見分けられる。しかし [[0037]] の status は閉じたレコードで、欄の追加は [[0037]] の形を変える（新しい ADR が要る）。刻んでも、書き込み自体は成功するので rank は戻る。rank の定義を変えて隠すことになる。
4. **status の書き込みだけに、複数キーの比較を付ける。** 仕組みは `Objects` にある（上の `objects.go:451-456`）。しかし、比較は読んだキーにしか付かない。一覧の後に作られた unit は、比較に入らない。一覧にある全 unit を比べると、phase の変化ごとに status 書き込みが競合する（予測）。[[0030]] の書き込みの入口も変わる。status の正しさは、次の調整で得られるので、必要としない。
5. **spec の書き込みにも複数キーの比較を付け、単調性を自明にする。** 古い入力に基づく spec 書き込みはすべて失敗する。しかし、競合の範囲が広がり、workload と placement が互いに競合を増やす。総当たりでは、spec は現在の核で増加 0 件なので、契約は核に求めるほうが狭い。
6. **何も置かず、公平性と RoC の終了の仮定に任せる（Welder 型）。** 読みが現在を返す前提に依存し、キャッシュ読みでは崩れる。古い書き込みが進捗を戻し続ける実行を、仮定の中に隠す。

巨人から採るもの: Sieve の stale-state の分類、Anvil の TOCTOU の整理、Welder の自然数測度による帰納。Nayutar 独自のもの: キャッシュを持つ系での、spec の単調性の契約（2 つの半分に分けた前提）と、status を契約の外に置く切り分け。

## 影響とトレードオフ

得るもの:
- [[0055]] が、spec rank の単調性を前提にできる。status は最後の段に回せる。
- 契約が、満たせるものに限られる。phase の不可能性を契約に含めない。
- 古さによる違反が snapshot 自体の違反に還元されるので、核の検査は snapshot だけで足りる。

失うもの:
- status の書き込みが、契約で守られない。誤った status が、次の調整まで残りうる。
- 前提（外から書かれる入力が現在と一致する）が崩れる間の spec 書き込みは、有限だが有界ではない。

引き受けるリスク:
- 「ストアを変える書き込みは厳密に減らす」の半分は、[[0067]] の (v) が採用されなければ偽になる（版の再利用で、rank が変わらない書き込みが出る）。「増やさない」の半分は [[0067]] に依存しない。
- 契約は有限の scratch の例の列挙に支えられ、Lean の補題が無い。

今後の検証ゲート:
- (i) 単調性の補題（オブジェクトごとの補題と [[0067]] の (v)）を `spec/Nayutar/Proofs/` に置き、`(cd spec && lake build)` が通る。
- (ii) Go の核に対する性質テスト。固定するのは 3 点である。ストアの意味論（実 `Objects` および [[0030]] の `ModeApply` / `ModePrune`＋`v = 0` の `CreateOnly`。前半の非増加のみ upsert と版再利用でも別検査し、実 `Objects` の試験では `workload.schema.lkal` で既定値補完された保存済み `workload` を使う）、rank の関数（[[0066]] が DRT で Lean と対にする単一の正準 `workloadSpecRank` / `placementSpecRank`。rank を 2 つ作らず、`ActionPrune` 例外も置かない）、「書き込みの時点で入力が内容として現在」という絞り込み。生成した（snapshot、ストア）の組と、出力の先行する操作・相手の書き込みの割り込みを入れ、成功した spec 書き込みの rank の増加 0 と、ストアを変える書き込みの厳密な減少を検査する。本 ADR の総当たりを恒久にしたもので、[[0066]] の実行時監視より安く、補完の関係にある。
- (iii) [[0066]] の実行時監視が、clustersim で本契約の違反を 0 件と報告する。
- 撤退の条件: 核の修正で閉じられない違反が見つかったとき。その場合は、新しい ADR で契約を書き直す。

## 関連ADR

- [[0037]]: `workload`・`unit` の種別と閉じた status の形。
- [[0039]]: ESR と CORE のモデル。
- [[0046]]: 古いキャッシュからの計算と CAS 競合を残す要求。作成の失敗の分類で本 ADR と食い違いがある（[[0046]] 決定 3 は既存への作成を fail-closed とし、[[0052]] 決定 3 は版の競合とする。本 ADR は、どちらにも決めない）。
- [[0051]]・[[0052]]: 外殻の契約、作成専用の前提。
- [[0053]]: 起こりうる snapshot。[[0067]]: ストア全体の版。[[0072]]: 出力を操作ごとに実行する粒度と競合後の読み直し。
- [[0055]]・[[0066]]: 兄弟。収束と有限性の証明、実行時の監視。
