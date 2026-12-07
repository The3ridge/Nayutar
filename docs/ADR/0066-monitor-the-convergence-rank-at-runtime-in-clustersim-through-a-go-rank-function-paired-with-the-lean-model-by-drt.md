---
title: clustersim の回復フェーズで、Lean モデルと DRT で対にした Go の spec rank 関数を使い、成功した spec 書き込みごとに収束の rank を実行時に監視する
status: accepted
date: 2026-11-30
depends-on: ["0003", "0017", "0053", "0054", "0055", "0062", "0064", "0069", "0073"]
---

# 0066: clustersim の回復フェーズで、Lean モデルと DRT で対にした Go の spec rank 関数を使い、成功した spec 書き込みごとに収束の rank を実行時に監視する

## コンテキスト

[[0054]] は、調整核の spec 操作に契約を課す。外から書かれる入力が「書き込みの時点で、内容として現在」のとき、古い観測から計算した成功した spec 書き込みは spec rank を増やさず、ストアを変える書き込みは spec rank を厳密に減らす。外から書かれる入力は核ごとに [[0054]] が定義する（workload の核では workload の spec と generation、placement の核では node の一覧。unit の `status.phase` は含まない）。status の書き込みは契約の外である。[[0055]] はこの契約から閉じた系の収束を段階的に証明する計画を置き、その段階 (S2) は、成功した spec 書き込みが spec rank で数えられることに依る。

Nayutar は Go の実装を証明しない（[[0003]]）。実装と証明の橋は、Lean モデルと Go の対と DRT である（[[0017]]）。ところが `esr` DRT は、1 回の reconcile 呼び出しの入出力を比べる純関数の試験で、Go と Lean の核が同じ出力を出すこと（一致）しか見ない。契約そのものが破れていても、両方の核が同じ出力を出せば通る。実行の途中、割り込みを挟んだストアの状態の列の上で rank が上がることは、1 回の呼び出しの比較からは見えない。割り込みを作る基盤は [[0062]]、読みの答え方は [[0073]]、回復フェーズの区切りと収束の Go の述語は [[0064]] が決める。

本 ADR は、その実行の上で何を測り、測る量を Lean の定義とどう結ぶかを決める。実装を伴わない方針決定であり、ここに書く監視はまだ存在せず、一度も動いていない。動かすために要る [[0062]] のハーネスも実装されていない。このクラスタのすべての関門と同じく、監視は [[0062]]・[[0069]]・[[0073]] がすべて実装されたときにだけ有効にする。それより前のハーネスは自分自身の決定論と仕組みの試験にだけ使い、監視は何も判定しない。

## 決定

**controller の clustersim 試験は、回復フェーズで成功した controller の spec 書き込みごとに、ストアの状態から計算した spec rank を書き込みの前後で比べ、[[0054]] の契約が当てはまる書き込み（外から書かれる入力が書き込みの時点で内容として現在のもの）について、spec rank が増えたとき、およびストアを変えたのに厳密に減らなかったときに実行を失敗させる。spec rank を計算する Go 関数と、収束述語 `workloadMatched`・`placementMatched` を射影した Go 関数は、Lean モデルの対応する定義と `nayutar-drt` の DRT で対にする。** 次の 7 つは、この 1 つの決定の手順・条件・境界である。

1. **何を測るか。** spec rank とは、`workloadRank` から status 項 `wlStatusBad` を除いたもの（`2 * (badDesiredCount + retiredDesiredCount + surplusCount)`）と、`placementRank` から status 項を除き node の集合を所望状態から取ったもの（`2 * |{u | unitPlacementSpecBad nodes u}|`）である。式は `spec/Nayutar/Esr.lean:1423-1493` の定義から取る。入力はストアの workload・unit・node の記録と、凍結した所望状態である。controller のキャッシュは使わない。rank の計算は試験側の読み取りで、スケジュールされたイベントではなく、[[0062]] のイベント列と `TraceHash` を乱さない。
2. **何を検査するか。** 窓は [[0064]] の静止点より後である。それより前は rank を記録するだけで、表明しない。窓の中の成功した spec 書き込みについて、次を検査する。
   - 書き込みの時点で、外から書かれる入力の観測がストアの現在値と内容で等しい（版ではなく内容で比べる）とき、書き込み直後の spec rank が直前より大きければ違反とする。
   - 同じ条件で、書き込みがストアの内容を変えたのに spec rank が厳密に減っていなければ違反とする。ストアを変えない書き込み（不在のオブジェクトへの Delete など）は、この検査の対象でない。
   - 外から書かれる入力は、[[0054]] の定義を核ごとに引く。workload の核は、書き込みを計算した workload の読みの spec と generation。placement の核は、書き込みを計算した node の一覧である。`status.phase` は含めない。「現在」の時点は読んだ時点ではなく書き込みの時点である。読んだ時点の意味にすると、キャッシュの無い製品では常に真で、検査の対象が空になる。
   - 読んだ時点では現在だったが書き込みの時点では現在でなかった入力（外の書き手が、読みと書きの間に入力を変えた場合）は、例外の内訳として別に数える。これは違反ではなく、[[0054]] が許す範囲である。
   - 入力が現在でない観測から計算した書き込みも違反にせず数える。有限であること（[[0055]]）を数で報告するのは [[0065]] の仕事である。
3. **狭義の減少を採る理由。** 以前の草稿は、狭義の減少の検査を [[0072]] が閉じるまで採らないとしていた。その理由は status を含む rank の誤検出だった。status 項を除いた spec rank では、ストア全体で単調な版（[[0067]]）の下で、ストアを変える spec 書き込みが厳密に減ることを、レビューの使い捨ての総当たりで測った（根拠 (a)）。非狭義は 0 件だった。したがって採る。ただし版を再利用するストアの下では非狭義が出る（placement で 7,056 件）。製品の `rev` はストア全体で単調な契約である（[[0067]]）。そうでなくなる変更が入れば、この検査が赤になるのは意図どおりである。作成（[[0054]] が別の論法を要するとした版 0 の場合）も総当たりでは非狭義が 0 件だったが、有限の範囲の実測であり、未証明である。
4. **status の書き込み。** 成功した status 書き込みは違反にならない。controller ごとに、書き込みの前後で spec rank が変わったか、status を含む `workloadRank` が上がったかを数え、報告する。status は観測だけから計算し、観測が現在のとき正しければよい（[[0054]]）。古い観測から計算した status が書かれうることは、契約が許す既知の挙動である。今の外殻は、同じ reconcile の中で自分の spec 書き込みのあとに、書き込み前の unit 一覧から計算した status を書く（根拠 (a)）。status の正しさは、収束時に [[0064]] の述語が判定する。
5. **読みと書きの対応。** 書き込みを計算した観測は、[[0062]] のハーネスの包みが reconcile ごとに持つ「核が計算に使った入力（種別とキー、または一覧）ごとの、最後に答えた内容」の写しである。包みは書き込みが発火するときにこの写しを監視へ渡す（[[0062]] が決める）。今の外殻での再試行のあと、写しは、読み直した対象で置き換わり、ほかの入力は最初の読みのままである（今の外殻は対象しか読み直さない。[[0051]] 決定 3 と [[0072]] が記録する）。監視は、渡された写しと書き込みの時点のストアの内容を、決定 2 の入力について比べる。
6. **見えること、見えないこと。** 古い観測だけが原因の違反は、監視には見えない。理由は次のとおりである。各 spec 操作は 1 つのオブジェクトだけを書き、spec rank はオブジェクトごとの項の和で、成功した書き込みの対象は、ストアと観測で内容が同じである（[[0067]] の補題 (v)）。したがって rank の変化は、観測そのものに同じ操作を当てたときの変化に等しく、古さによる違反は観測そのものの上の違反に還元される。レビューの総当たりでは、別のオブジェクトの状態で書き込みを決める変異核が、ストアで 1,700 件、観測をストアと見なしても 1,700 件、古い観測だけで起きるものは 0 件だった（根拠 (a)）。したがって、この監視が捕まえられるのは次の 3 つである。
   - 読んだ観測そのものの上ですでに契約を破っている核。1 回の呼び出しの性質試験でも捕まる。
   - 外殻の閉包とバックエンドの組み合わせの誤り（再試行の閉包が再計算に使う入力、`Objects` の書き込み規則）。これは割り込みを挟んだ実行でしか見えない。
   - Go と Lean の rank の食い違い。
   最初の 1 つは、[[0054]] が持つ性質試験（生成した（観測、ストア）の組の上で契約を検査する、総当たりそのものを恒久化したもの）のほうが、clustersim の到達できる割り込みの列より安く、小さい範囲では網羅的である。本 ADR の監視はその補完であり、代替ではない。placement の核は、窓の中で node の状態が凍結され（[[0064]]）、node の読みはストアから答えられる（[[0073]]）ため、書き込みの時点で入力が現在でないことは通常ない。ただし長く生きている実体は、静止点をまたいで処理中のパスを続けうるので、窓の中の書き込みが、静止点より前に読んだ node の一覧から計算されていることがある。そうした書き込みは「入力が現在でない」ものとして数え、検査しない。それ以外の placement の spec 書き込みは検査される。workload の核は、凍結より前の遅れた観測（[[0073]]）から書かれうるので、回復フェーズでも入力が現在でない書き込みが観測されうる。status の誤りは見えない（status 項を spec rank から除くので）。
7. **失敗の振り分けと DRT の対。** 表明が破れたとき、次の 4 つに分ける。
   - (i) 核が [[0054]] の契約を破っている。核を直すか、新しい ADR に記録する。監視を黙って緩めない。
   - (ii) Go と Lean の rank が食い違う。トレースを縮約し、訪れたストア状態の列を Lean で一括評価して見分ける（イベントごとではなく、失敗した実行 1 回につき 1 回）。
   - (iii) 外殻とモデルの粒度の違い。[[0072]] が外殻の要求の規律をモデルに写す。[[0072]] が残す差が、ここに出る。今の外殻は成功した書き込みのあと、その書き込みが返したオブジェクトから同じ出力の次の操作を計算し直す（`core/controller/roc.go:867, 893-895, 916-918` と再計算 `:879, 902, 925`）。強化したモデルが同じ連鎖を持てば、同じ出力の 2 つの操作が自分自身と競合することはなく、(iii) が最初に出るとは予想しない。(i) も、今の製品からは出ないと予想する。
   - (iv) 監視の誤り。
   DRT で対にするのは、spec rank と、収束述語 `workloadMatched`・`placementMatched` を所有 unit に射影したものである。後者の Go の関数は [[0064]] が持ち、その Lean との対にすることを本 ADR が決める。イベントごとに Lean のバイナリは呼ばない。ユーザーが適用する Lean 側の変更は、決定の下の「ユーザーが適用すること」に列挙する。

**ユーザーが適用すること。** `spec/Nayutar/Drt/Esr.lean` の `DrtOp`（`:23`）に、spec rank の評価と射影した matched 述語の評価の演算を足し、`evalOp`（`:385`）が JSON に直す。Lean 側の rank の定義は `Esr.lean` から読むだけで、`Esr.lean` は変えない。spec rank（status 項を除いたもの）は、`workloadSpecRank`（`badDesiredCount`・`retiredDesiredCount`・`surplusCount`）と `placementSpecRank`（`unitPlacementSpecBad`）を直接参照して DRT 側の定義として書ける。`workloadRank` は `ClusterState` を取るが、読むのは `s.units` と、status 項経由の `s.tenant`・`s.workload` だけである。Go 側（`core/drt/esr_drt_test.go` の `esrOp` と `esrOpNames`、生成器、`compareEsrResult`、変異検出）と `core/drt/AGENTS.md` の表の更新は、実装時に行う。

**本 ADR が決めないこと。** 契約の中身と例外の定義（[[0054]]）、証明と rank の最終形（[[0055]]）、イベントの粒度と読み書きの対応づけの機構（[[0062]]）、スケジュール（[[0063]]）、静止点・予算・収束の判定と Go の述語（[[0064]]）、書き込みと競合の計数と報告（[[0065]]）、外殻の要求の規律をモデルに写すこと（[[0072]]）、最初の読みが見るもの（[[0073]]）。

## 根拠（調査結果・出典）

### (a) リポジトリの事実と、再実行した総当たり

以下の総当たりは、レビューが使い捨てに作った Go モジュール（リポジトリの外）の試験で、リポジトリの試験ではない。2026-11-30 にコマンドを再実行して出力を貼る。核のコピーに対する有限の範囲の実測であり、証明ではない。

- **変異核の総当たり**（`go test -count=1 -v -run 'TestMutatedCoreStaleOnly|TestSeqPlacement' ./...`、同モジュールで）。
  - `today  successful spec writes=10893 raise on store=0 raise on snapshot-as-store=0 stale-only=0`
  - `mutated(cross-object delete)  successful spec writes=10327 raise on store=1700 raise on snapshot-as-store=1700 stale-only=0`
  - 今の核は成功した spec 書き込み 10,893 件で増加 0。別のオブジェクトの状態で書き込みを決める変異核は、成功 10,327 件のうち 1,700 件で spec rank を上げる。観測をストアと見なしても 1,700 件で、古い観測だけで起きるものは 0 件である（決定 6 の還元の根拠）。
- **placement の出力を順に適用した総当たり（ストア全体の版）。**
  - `nodes=current rev=storeWide exec=model(fixed rev) runs=28416 | spec ok=768 Ps-increase=0 store-changing w/o strict Ps decrease=0`
  - `nodes=current rev=storeWide exec=go-shell(chained) … spec ok=768 Ps-increase=0 store-changing w/o strict Ps decrease=0 … later action failed (own/other write)=0`
  - 版の再利用では、`nodes=current rev=perObject(reuse) … spec ok=21504 Ps-increase=0 store-changing w/o strict Ps decrease=7056`。node が古い場合は、`nodes=stale rev=storeWide … Ps-increase=2880`（入力が現在でない書き込みで増える。決定 2 が数えて違反にしない範囲である）。
  - 決定 3 の「ストア全体の版の下で非狭義 0」は、この 768 件の範囲の実測である。
- **workload の出力を順に適用した総当たり**（`TestSeqWorkload`、同モジュール、63 秒）。`rev=storeWide create=createOnly pairs=93750 runs=934845 | successful spec writes=193601, spec-rank increases=0, store-changing w/o strict decrease=0`、`create=upsert … successful spec writes=365025, spec-rank increases=0, store-changing w/o strict decrease=0`。同じ出力の先行する操作のあとの書き込みを含む。
- **Go に収束の rank 関数は無い。** `grep -rn "Rank\|Matched" core --include=*.go` の当たりは `hrw.Ranked` の呼び出し等で、収束の rank ではない。今日 `core/controller` と `core/sim/clustersim` に対して再実行した grep も、収束の rank・述語の定義を見つけなかった。
- **Lean の定義（読み取り専用）。** `badDesiredCount`（`Esr.lean:1102`）、`workloadRank`（`:1122`）は `2 * (badDesiredCount + surplusCount) + wlStatusBad`、`workloadMatched`（`:1126`）は `StoreWellFormed`・name・generation・spec・rank = 0 の連言、`unitPlacementSpecBad`（`:1133`）、`placementRank`（`:1143`）は `2 * |{unitPlacementSpecBad}| + |{unitPlacementStatusBad}|`、`placementMatched`（`:1148`）は `s.nodes = nodes` を含む。`wlStatusBad` は `workloadStatusSettled` 経由で調整核の出力（`wlStatusActs`）に依存する。このため status 項を含む rank は、status の計算の誤りを構成上見せず、古さによる 0 から 1 の切り替えだけを見せる。レビューの Lean 実行では、正しい status が古い観測から誤って上書されると 0 から 1、すでに誤っていた status が別の誤りで上書されると 1 から 1（黙る）、現在の読みからの status 書き込みは必ず 0 だった。status 項を spec rank から除く理由の 1 つである。
- **今の外殻の status 書き込み。** 第 1 回のレビューの探針（リポジトリの外の overlay の Go 試験。今回は再実行していない）を、`ExecuteWorkloadReconcile`（キャッシュ無し、`core/controller/roc.go:707`）に対して実行した。workload を replicas 3 で作って reconcile し、replicas 2 へ更新して status だけ先に 2 unit 分へ更新してから、unit が 3 つ残る状態で reconcile した。ストアから計算した status を含む rank の経過は `Delete web-2 ... 3(units=3,statusBit=1) -> 0(units=2,statusBit=0)`、`UpdateStatus(currentUnits=3) ... 0(units=2,statusBit=0) -> 1(units=2,statusBit=1)`。reconcile が書き込みの前に読んだ unit 一覧から `currentUnits=3` の status を計算し（`core/controller/workload.go:129-163`）、外殻が出力の全操作を順に実行し、status の閉包が世代と status の一致だけを見る（`core/controller/roc.go:809-829`）ために起きる。これは status の書き込みで、spec rank は 2 から 0 へ減って増えていない。補正は次の reconcile で、unit の変化の通知でキーが積まれる（`core/controller/runner.go:327,330`。読みであり、実行はしていない）。
- **`roc.go` の再試行の読み。** 作成の経路は `initial` が空で先に `Get` する（`core/controller/roc.go:399-409`）。placement の再試行は読み直した unit から作り直す（`:879`）。不在のオブジェクトへの Delete は NotFound を「済み」として続ける（`:659-661`）。
- `workloadRank` と `placementRank` は通常の `def` で `Nat` を返し、`noncomputable` ではない（第 1 回のレビューが `#eval` で確認、`#print axioms` は `propext`・`Classical.choice`・`Quot.sound`）。今回は再実行していない。
- node の射影は純関数である。`work.NodeCandidateFromRecord`（`core/work/bridge.go:29`）。
- `esr` DRT の現状。Lean の `DrtOp` は `spec/Nayutar/Drt/Esr.lean:23` に 5 演算（`reconcileWorkload`・`reconcilePlacement`・`inScope`・`scopesDisjoint`・`decideRetry`）で、`evalOp` は `:385`。Go 側は `core/drt/esr_drt_test.go` の `esrOpNames`（`:273`）、生成器 `genWorkloadOp`（`:811`）・`genPlacementOp`（`:1029`）、`compareEsrResult`（`:1970`）、変異検出 `TestEsrComparisonDetectsEveryFieldMutation`（`:2359`）と `TestEsrDRTCatchesBrokenImplementations`（`:2390`）。新しい対の演算の足し方は `core/drt/AGENTS.md` に従う。
- この DRT は、核の出力の一致だけを見る。単調性は、[[0054]] により Lean の補題で、実行の上では本 ADR の監視で検査され、現行の DRT は見ない。
- clustersim の変異は `clustersim.Mutations` を `Config.Mutations` に渡す形で書かれている（`core/sim/clustersim/clustersim_test.go:251-269`）。controller の核の変異は同じ形で足す。今の clustersim の controller の試験は、1 つのイベントの中で workload と placement を順に実行し、割り込みを作らない（`scheduleReconcilePass`）。
- 書き込みに結びつけた入力の写しを監視へ渡すことは、[[0062]] が決める。controller ごとの成功した書き込みと競合の数の報告は、[[0065]] が持つ。

### (b) 一次資料

- **実行時に検査できる変量の先例。**
  - GNAT の `pragma Loop_Variant`：「It allows the specification of quantities which must always decrease or increase in successive iterations of the loop.」、「The policy can be Check to enable the loop variant check」（https://gcc.gnu.org/onlinedocs/gcc-5.4.0/gnat_rm/Pragma-Loop_005fVariant.html を 2026-11-30 に開いた）。`Assertion_Policy` で検査を有効にできる。今回は開き直していない。
  - OpenJML の `LoopDecreases`：「A JML loop variant value must decrease from the beginning of a loop body to the end of the loop body」（https://jmlspecs.sourceforge.net/checks.shtml を同日に開いた）。ページは、この検査が実行時に行われるとは明記していない【未確認】。今回は開き直していない。
- **Coyote と P の活性監視。** hot と cold の状態、温度の閾値で活性違反の可能性を報告する。https://microsoft.github.io/coyote/how-to/liveness-checking/ 、https://p-org.github.io/P/manual/monitors/ 。調査報告の要約によるもので、逐語では確かめていない【未確認】。
- **Welder の Iter-ESR。** 自然数の測度の非増加を前提に強い帰納法で証明する（§4.1）。https://cathy-cai.page/pubs/welder26.pdf 。
- **トレース検証。** CCF（https://www.usenix.org/system/files/nsdi25-howard.pdf §6）、Cirstea ら（https://arxiv.org/pdf/2404.16075）、MongoDB（Davis ら、https://arxiv.org/pdf/2006.00915）。MongoDB の経験は、仕様と実装の原子性の粒度の不一致が典型の失敗であることを示す（423 件中 120 件が計装と合わず、最初の不一致が 4 ステップ目）。いずれも調査報告の要約による【未確認】。

### (c) 予測・意見・未確認

- 【意見】「独自」と言える範囲は、コントローラをまたぐ、ストア状態の rank を、決定論的なシミュレーションの上で監視することである。ループ変量の実行時検査そのものの先例は上のとおりある。網羅した調査ではない。
- 【予測】現行の核は、spec 書き込みについては契約を満たす（上の総当たりで違反 0）。監視を向けて最初に出る失敗は、(i) や (iii) ではなく、Go と Lean の rank の食い違い (ii) か監視の誤り (iv) だと予想する。
- 【予測】rank を両側で計算する費用は小さい。測っていない。
- 【未確認】書き込みの時点の「入力が現在」を内容比較で定義するときの、node の記録の比較の細部。

### 確かめていない範囲

- 監視自体の実行。[[0062]] のハーネスが未実装で、監視は一度も動いていない。上の実測は、核のコピーに対する使い捨ての総当たりと、`ExecuteWorkloadReconcile` に対する単発の探針であり、clustersim の実行ではない。
- Lean の `esr` スイートに演算を足したビルドと DRT の実行（足していない）。
- 狭義の減少の検査が、作成を含めて一般に成り立つこと（有限の範囲の実測のみ。未証明）。
- 「古い観測だけの違反は観測そのものの違反に還元される」ことの Lean の補題（書いていない。総当たりでの実測と、[[0067]] の補題 (v) からの推論である）。
- 再試行の閉包（`CheckThen*` の 2 回目以降）の総当たり（入れていない）。
- 総当たりの核のコピーと、製品の核の同一性の機械的な確認（総当たりは製品の `core/controller` のコピーに対するもの）。

## 検討した代替案

1. **完全なトレース検証（各ステップが Lean の `Next` の有効な遷移であることを検査する）。** 得るもの：最も強い橋で、全遷移との整合を見られる。採らない理由：本当の障害は粒度の対応である（外殻の 1 reconcile の操作列と、モデルの 1 ステップの対応づけ。[[0072]] が閉じるまで張れず、MongoDB の経験と同じ失敗になる）。`Next` が `Prop` であること自体は、遷移ごとの決定可能な検査器を別に書けるので、決定的な理由ではない。モデルの強化（[[0053]]・[[0067]]・[[0072]]）が済んだあとに、後続の ADR で再検討する。
2. **イベントごとに Lean のバイナリを呼ぶ。** 1 実行で数千回の呼び出しになり、通常の `go test ./...` が Lean を要さないという規則に反する。DRT で対にすれば、同じ一致が安く得られる。
3. **収束だけを監視する（[[0064]] だけ）。** 運で収束する実行は、契約を破っていても通る。進捗の巻き戻しは見えない。
4. **Coyote と P 型の hot 温度。** 書き込みごとの増加を見ない。[[0064]] の予算は実質これである。
5. **キャッシュから rank を計算する。** キャッシュの遅れの成分は単調でない。証明の rank はストアの状態の上の量である。
6. **status を含む `workloadRank` をそのまま監視する。** 今の外殻で、正しい reconcile が 0 から 1 を出す（根拠 (a)）。契約が許す status の挙動を、監視が毎回違反として報告することになる。status は [[0064]] の述語で判定する。
7. **Lean と対にしない Go の rank 関数。** Go の rank が Lean と食い違えば、監視は証明が語っていない量を見張る。[[0003]] の前提では、一致を試験で確かめることが監視の意味の根拠になる。
8. **この監視を置かず、[[0054]] の性質試験だけにする。** 得るもの：生成した（観測、ストア）の組の上で、clustersim より安く、小さい範囲では網羅的に契約を検査できる。採らない理由：外殻の閉包とバックエンドの組み合わせ（再試行、`Objects` の書き込み規則）は、性質試験が通す核の関数の外にある。割り込みを挟んだ実行でだけ見える。性質試験の側が安いので、先に実装することを勧める。両方を置く。

巨人から採るもの：Coyote と P から、監視を実行の外から付けること。GNAT と JML から、変量を実行時に検査する発想。Welder から、自然数の測度による論法。トレース検証の文献から、粒度合わせが先に要るという教訓。Nayutar 独自のもの：コントローラをまたぐストア状態の rank を、決定論的シミュレーションの上で、Lean と対にした関数で監視すること。

## 影響とトレードオフ

**得るもの**
- 外殻の閉包とバックエンドの組み合わせ、および核の契約違反が、割り込みを挟んだ実行の上で見つかる。1 回の呼び出しの DRT が見ない、実行の途中の rank の上昇を検出できる。
- 監視する量と収束述語が、Lean の定義と DRT の一致で結ばれる。
- status の挙動を契約の外に置くので、今の外殻の正常な挙動を違反として報告しない。status の書き込みは数えて見える形で報告する。

**失うもの**
- 監視が見られる範囲は狭い。古い観測だけが原因の違反は構成上見えない（決定 6）。status は見えない。入力が現在でない書き込みは検査の外である。
- Go の関数、`esr` スイートの演算とその生成器、変異検出の実装費用。ストア状態の生成器の範囲が狭ければ、rank の一致の保証も狭い。

**引き受けるリスク**
- 読みと書きの対応づけの精度（決定 5）が粗いと、本物の違反を見逃すか、入力が書き込みの時点で変わった書き込みを違反と取り違える。
- 最初に出る失敗が (iii) だと、失敗を理由に監視を緩めたくなる圧力が生じる。(iii) を別の類として数え、緩めない。
- `Esr.lean` の定義が変わったとき、対の追随が要る。
- 狭義の減少の検査は、有限の範囲の実測にだけ支えられる。作成を含む一般の場合で反例が出れば、本 ADR を置き換える ADR で扱う。

**今後の検証ゲート**
- `go test -tags drt ./core/drt/...` で、spec rank と射影した matched 述語が Go と Lean で一致すること。rank の定義を壊した Go の変種が検出されること。
- `go test ./core/sim/clustersim/...` で、回復フェーズの窓に (i) の違反が 0 件であること。実行条件は [[0062]]・[[0069]]・[[0073]] がすべて実装されたことである。
- 監視の感度の検査：Go 側だけの controller の核の変異で、入力が現在のまま spec rank を上げるもの（例：所望の unit を消す。形は `clustersim.Mutations`）を入れたとき、監視が赤になること。使い捨ての総当たりでは、同じ種類の変異核（別のオブジェクトの状態で書き込みを決める）で、成功 10,327 件のうち 1,700 件の書き込みがストアの spec rank を上げた。この実測は clustersim の実行ではない。もう 1 つ、ストアを変えるのに spec rank を厳密に減らさない変異で、狭義の検査が赤になること。古い node の見え方と版を再利用する書き込みを入れた変異は、ゲートに使わない。前者は入力が現在でないので検査の外であり、後者は spec rank を上げない（総当たりで増加 0）ため、どちらも赤にならない。
- status の書き込みの数が報告されること（計数と報告の場所は [[0065]]）。
- 撤退の条件：Go と Lean の rank が DRT の生成器の範囲の外で食い違い続けるとき。監視を警告に落とさず、rank の定義と生成器を直す。[[0055]] の最終形が本 ADR の spec rank と食い違うときは、[[0055]] に合わせる後続の ADR を出す。

## 関連ADR

- [[0003]]：Go を証明せず、Lean モデルと実装の対を比べる方針。
- [[0017]]：DRT と、定理の主張を守る仕組み。
- [[0053]]：キャッシュの位置と内容（書き込みを計算した観測の特定の前提）。
- [[0054]]：本 ADR が実行の上で監視する契約と、外から書かれる入力の定義、status の扱い、核の契約の性質試験。
- [[0055]]：閉じた系の証明と rank の最終形。
- [[0062]]：イベントの粒度と、読みの分類、書き込みに渡す入力の写しの担い手。
- [[0064]]：静止点と窓、収束の判定、収束述語の Go の関数の持ち主。本 ADR はそれを Lean と対にする。
- [[0069]]：Runner の同期部。監視を有効にする順序の前提。
- [[0073]]：最初の読みが見るもの。回復フェーズに遅れた観測が残る理由。
- [[0065]]：書き込みと競合の計数と報告。
- [[0072]]：外殻の要求の規律をモデルに写す。(iii) の残りを持つ。
- [[0046]]・[[0051]]：clustersim が本物の割り込みを作らないという指摘と、検証ゲート。
- [[0056]]・[[0063]]・[[0067]]：兄弟。環境の干渉、スケジュールの作り方、ストア全体の版。
