---
title: 閉じた 2 層 ESR モデルの収束を、RoC の終了も CAS 成功への公平性も仮定せず、弱公平性だけから leadsTo の段の連鎖で証明する
status: proposed
date: 2026-11-30
depends-on: ["0039", "0046", "0053", "0054", "0057", "0067", "0072"]
---

# 0055: 閉じた 2 層 ESR モデルの収束を、RoC の終了も CAS 成功への公平性も仮定せず、弱公平性だけから leadsTo の段の連鎖で証明する

## コンテキスト

[[0046]]（proposed）決定 2(a) は、強い ESR の主張に、故障停止後も古いキャッシュからの書き込みと本物の CAS 競合が有効なままの遷移関係の上での収束を求め、進捗に要る公平性は `Spec` に明示せよと書く。[[0046]] の引き受けるリスクは「互いの版を無効にし続ける実行を除くには、公平性か競合回数の有界性の仮定が要る」と書く。[[0051]] 決定 6 は、Go 側の進捗を「再投入を含む試行の列のどれかが終わる」という仮定として置き、Lean での置き方を残した。本 ADR はその置き方を、閉じた系（`workload` と `unit-placement` の 2 コントローラだけがいて、故障が止んだあとは他の書き手がいない系）について決める。開いた個別仕様は [[0056]] の範囲である。

強化したモデルの語彙は [[0053]]・[[0067]]・[[0072]] が定める。状態は `rev`、オブジェクト（版は最後に変えたステップの `rev`）、種別ごとの履歴、4 つのキャッシュ（位置と、その位置の内容）、コントローラごとのプログラムカウンタ（待機・読み取り中・書き込み中）、`crashed` 2 つ、`faultsStopped` である。ステップは、同期 4 本、開始、1 種別の読み取り、書き込みの実行（成功なら残りへ、CAS 競合なら [[0072]] の規則）、呼び出しの失敗、クラッシュ、再起動、`mutateDesired`、`stopFaults` である。要求だけを出すステップも、要求の袋も、配送のステップも無い。

このコンテキストの前の版の本 ADR は、状態の関数 `B` が成功した書き込みの総数を抑えることを公平性なしの安全性として証明し、6 成分の辞書式 rank で活性を出し、詰まれば CAS 成功への強公平性に退く案だった。Opus のレビューでその 3 つがどれも成り立たないことが分かった。本 ADR はその残骸を決定から外し、何が落ちたかを代替案の節に証拠つきで残す。

- **`B` は偽である。** 収束済みで故障停止の状態から、workload 種別のキャッシュだけが古い spec のまま、unit 種別のキャッシュは新しい、という状況で次を k 回繰り返す。古い spec から `apply` を出して成功し、同じキャッシュからの同じ書き込みは CAS で失敗し、ストアから読み直した `apply` が成功して所望の spec に戻り、unit 種別だけを同期する。本物の `reconcileWorkload`・`applyWorkloadAction`・`workloadRank` で実行した結果は、`k=100 ok=200 fail=100 rankNow=0 maxRankSeen=2 u0.rev=(some 205) specStable=true wlViewStillStale=true` である（根拠 (a) 3）。同じ状態から成功した書き込みが 2k 回起こるので、状態の関数では抑えられない。列を有限で終わらせるのは workload 種別の同期の弱公平性だけである。
- **どの並べ方の辞書式 rank も、状態の成分の組では単調にならない。** 古い spec からの書き込みは spec の成分を上げ、値の変わらない status の書き込みはキャッシュの遅れを上げる。成功した書き込みの回数を状態で抑えることをやめ、段ごとの `leadsTo` で述べる必要がある。
- **CAS 成功への強公平性は、負け続けを排除しない。** 今のモデルの配送は要求の袋の先頭から取る。その形で、全ての手への弱公平性と workload の成功の手への強公平性を満たし、それでも workload が一度も勝たない実行列を Lean で与えた（`'SfFifo.result' depends on axioms: [propext, Classical.choice, Quot.sound]`）。[[0072]] の下では袋が無いのでこの問題自体が消えるが、そのとき強公平性は要らなくなる。
- **status の書き込みは、[[0054]] の契約の外で往復する。** [[0054]] のレビューは、古い unit 一覧から出た status の書き込みが `rank 0 -> 1` で成功し、読み直した次の試行で `-> 0` に戻る往復を 3 周（成功 6 回）示した。これは spec の rank を上げない書き込みである。段のどこに置き、なぜ有限かは S4 に書く。

## 決定

**閉じた 2 層 ESR モデル（[[0053]]・[[0067]]・[[0072]] で強めたもの）の収束を、RoC ループの終了の仮定も CAS 成功への公平性も置かず、各ステップへの弱公平性だけから、次の 5 段の `leadsTo` の連鎖として証明する。** 各段の進捗は、有効であり続けるステップの弱公平性か、数えられる成功した書き込みから来る。これは [[0046]] の主張 `two_layer_composed_core_esr`（強化後）の証明方針の決定であり、証明そのものではない。何も証明していない（根拠 (c)）。

**主張の範囲。** 競合の回数も成功した書き込みの回数も、どの公平な実行列でも有限である。S1 より前の回数は、S1 より前の状態の関数では抑えられない（上の `B` の反例）。有界とは主張しない。キャッシュからの 1 回目の失敗と status の書き込みは、公平性だけで有限になる。定理はモデルについてのものである。モデルと `Execute*Reconcile` の差は [[0072]] が一覧にする。それが埋まるまで、この定理を製品の外殻についての定理と読まない。

**弱公平性の連言（[[0046]] 決定 2(a) が求める公平性の明示）。** キャッシュの同期 4 本（workload コントローラ × {workload, unit}、placement コントローラ × {unit, node}。[[0053]]）、各コントローラの開始・読み取り・書き込みの実行（[[0072]]）、再起動 2 本、`stopFaults`（[[0057]]）。開始は、コントローラが待機中でクラッシュしておらず、キャッシュから計算した出力が空でないときだけ有効である（[[0072]]。placement では、キャッシュでの出力が空でない unit に限る）。呼び出しの失敗・クラッシュ・`mutateDesired` に公平性は置かない。`Spec` に足さないもの：RoC の終了、もう一方のコントローラがいずれ止まること、競合回数の上界、CAS 成功への公平性、強公平性。

1. **S0：故障が止む。** `stopFaults` への弱公平性から、`◇□ faultsStopped` が出る（[[0057]] 決定 1）。以降、キャッシュは巻き戻らず（[[0053]]）、再起動は故障ではない。

2. **S1：外から書かれる入力が、内容で現在になる。** 外から書かれる入力の定義（内容で現在）は [[0054]] だけに置く。workload の核では workload の spec と generation、placement の核ではノード一覧である。`status.phase` は含まない（unit の `status` はコントローラ自身の出力のオブジェクトの欄で、閉じたモデルに `phase` を書く手は無い。製品でも `core/node` と `cmd/lk-node` に書く経路は無い。根拠 (a) 8）。したがって `phase` の安定を前提に足す必要は無く、足すと保護された主張を変える。前 2 つの安定は ESR の前提（`workloadDesiredStable`・`nodesStable`）が与える。最後の変更は固定のストア位置 `p`（[[0067]] のストア全体の版）にある。
   - leadsTo：任意の固定の `p` について、キャッシュの位置が `p` 未満なら、いずれ `p` 以上になりそこに留まる。進捗：同期のステップは、位置が遅れている間ずっと有効で、`p` 以下の任意の位置へ動けるので、`p` へ届く（[[0053]]。`p` は `rev` がいずれ届く位置でなければならない）。弱公平性だけで足りる。ストアが動き続けても、固定の位置には届く。動くストアの現在位置には届かない（`ChildName` の追跡の反例：厳密に進む同期の弱公平性は、目標が動き続けるとき追いつきを与えない）。
   - S1 は、さらに「S1 の時点で進行中の出力の尾が終わる」までを含む（S1b）。進行中とは、書き込み中のコントローラと、読み取りの途中のコントローラの両方である。後者は S1 のあとにも、古い spec を読み終えた入力から出力を計算しうる。コントローラごとの未処理の呼び出しは高々 1 つ、出力は有限個の操作なので、そうした出力は有限回の書き込みの実行で終わるか、失敗して対象の読み直しに入る。対象だけを読み直す規則では、再試行は古い入力のまま続くが、[[0072]] 決定 5 の再試行の上限 5 により、1 操作あたりの実行は 6 回以下で、尾は有限である。この間の成功した書き込みは有限で、spec の rank を上げうるが有限である。成功経路にもこの形がある（競合を注入せず最初の Apply の直後に image を変えると、同じ出力の残りが古い image を書く。[[0072]] のレビューのプローブ）ので、これは競合の有無によらない有限の尾である。コントローラの見え方は、故障停止後も有限回は戻りうる（ストアから読み直し、次の読み取りはキャッシュから）。キャッシュは戻らない。
   - 供給元：[[0053]]（固定位置への追いつき）、[[0067]]（位置はストア全体の版）、[[0072]]（出力と対象の読み直しの形）。
   - 上の `B` の反例は、すべて S1 より前にある。S1 に着くまでの成功した書き込みの数は、実行列ごとに有限で、状態では抑えられない。

3. **S2：unit の仕事が終わる。** S1 以降、ストアの unit 種別の変更は、次の「unit の仕事の測度」を、成功した書き込み 1 回ごとに厳密に減らす。測度は辞書式の 3 つ組 `(W, Ps, Pt)` である。`W` は [[0054]] の workload の spec rank（今の `workloadRank`（`Esr.lean:1122-1123`）から status 項 `wlStatusBad` を除いたもの）、`Ps` は placement の spec rank（今の `placementRank` の `unitPlacementSpecBad` の項（`Esr.lean:1143-1145`）で、ノード集合は所望状態から取る）、`Pt` は unit の `Scheduled`/`Evicted` 条件が合っていない unit の数（`unitPlacementStatusBad`）である。
   - leadsTo：測度が `m` なら、いずれ測度が `m` より小さくなるか、測度が 0 で unit は二度と変わらない。結論：unit の変更が有限回で止まる（`◇□` unit 不変）。
   - 厳密な減少の根拠。「増やさない」は外から書かれる入力が内容で現在であること（[[0054]]）だけで足りる。「ストアを変える書き込みが厳密に減らす」は [[0067]] の補題 (v)（版 `v ≥ 1` を前提にした CAS が成功したなら、読んだ時点の位置から書き込みまでその対象に書き込みが無い）が要る。両方の核について同じである。作成（`v = 0`）は別の議論が要る。(i) workload の spec の書き込みは `W` を厳密に減らす（[[0054]]）。`Ps`・`Pt` は増えてよい（辞書式で下位）。(ii) placement の spec の書き込みは `W` を変えず（`applyPlacementAction_preserves_workload`、`Proofs/Esr.lean:1402-1403`、既存の補題）、`Ps` を厳密に減らす（[[0054]]）。(iii) placement の status の書き込みは `Ps`・`W` を変えず `Pt` を減らす。(iii) は兄弟 ADR が供給しない。[[0067]] の補題 (v) により、成功した status の書き込みは、書き込みの時点で変わっていない unit について計算されたものであり、ノード集合が現行なので正しい条件を書く。この補題は本 ADR の証明の義務であり、まだ無い。有限の有界な例では成り立った（根拠 (c) の実行記録）が、証明ではない。
   - 進捗の源。測度が `m` の区間では unit の書き込みが 1 回も無い（あれば測度が減る）ので、unit 種別とノード種別の内容は固定で、その最後の変更位置 `p'` が決まる。S1 と同じ論法で、各コントローラの unit キャッシュは `p'` 以上に届く。届いたあと、キャッシュの内容はストアに等しいので、核の出力はストアに対する出力と同じで、測度が正なら一方のコントローラの出力に unit の操作がある（`workload` なら `W > 0`、`placement` なら `W = 0` で `Ps` か `Pt` が正）。そのコントローラの開始は、キャッシュでの出力が空でない間ずっと有効であり続けるので、弱公平性で発火する。**この進捗は [[0072]] の開始の規則に依る。** 開始の対象を自由に選べると、公平なのに収束しない実行列がある。S3 のあと u1 は配置済みで条件も合い、u2 は未配置で適格なノードがあるとする。placement が「開始(u1)、読み取り、出力が空、待機」を無限に繰り返し、workload も空の出力を繰り返すと、同期は無効で、開始は無限回発火するので全ステップへの弱公平性は満たされるが、`Ps = 1` のまま止まらない。今のモデルは `plEnqueueStep` が「キャッシュでの出力が空でない `u`」を選び、`plRoCStep` が `firstPlacementAction` で選ぶ（`Esr.lean:1296-1306,1320-1347`）のでこの穴が無い。開始のあと、読み取りと書き込みの実行は有効であり続けるので、それぞれ弱公平性で進む。区間が静かなので前提の版は一致し、成功して測度が減る。
   - **ロックフリーの一歩。** 区間の途中で CAS が失敗するなら、(a) キャッシュからの 1 回目の失敗は上の同期の弱公平性で終わる（`p'` へ届けば古さが消える）。(b) 競合のあと、コントローラは対象オブジェクトだけをストアから読み直し、同じ種類の操作をそのスナップショットから計算し直して書く（[[0072]]）。その書き込みが失敗するなら、読み直しから書き込みまでに同じオブジェクトへ別の成功した書き込みがあった（[[0067]] の (iv)(v)。作成の前提「不在」では、その間に作成があった）。その書き込みは unit の書き込みなので測度を減らし、区間はそこで終わる。一歩の前提は 4 つで、全入力の再読み取りは要らない：(1) 競合のあとの再試行が対象をストアから読む（[[0072]]）、(2) コントローラごとに未処理の呼び出しが高々 1 つで、同じ出力の同じオブジェクトへの 2 つ目以降の操作は、直前の成功が返したオブジェクトから計算される（[[0072]]）ので、コントローラは自分の成功で自分を失敗させない。1 つの成功した書き込みが失敗させうるのは、もう一方のコントローラのその時点の 1 呼び出しだけで、失敗は高々 1 である、(3) ストアの版が再利用されない（[[0067]]）、(4) 故障停止後で、書き手が 2 コントローラだけである（S0）。再試行は外殻と同じく回数に上限（5。[[0072]] 決定 5）があり、尽きたらそのコントローラの出力は終わって待機に戻る（開始が再び有効になる）。workload オブジェクトの書き手は workload コントローラだけなので、対象を読み直したあとの workload オブジェクトへの書き込みは、他の書き手が無く失敗しない。
   - **不在のオブジェクトへの書き込み。** `Delete` は対象が無ければ済んだものとして出力を続ける。`Apply` の更新・`Prune`・status の書き込みは、対象が無ければ出力を終えて待機に戻り、残りは捨てる（[[0072]]、`roc.go:659-661`）。これらは書き込みではないので測度を動かさない。
   - **status の書き込みが S2 を開き直さないこと。** S2 の競合の原因になりうる status の書き込みは、unit オブジェクトへの placement の status の書き込みだけである。それは測度の `Pt` に入れてあるので、成功するたびに測度が減る。(iii) が成り立つなら、これは循環ではない（測度は 3 つ組で、減少の補題がそれぞれ独立に述べられる）。workload オブジェクトの status の書き込み（[[0054]] のレビューが見せた `0 -> 1` と `-> 0` の往復はこれ）は、unit を変えず、placement はその欄を読まない。したがって unit の書き込みの競合の原因にならず、`W` の入力（workload の spec）も変えない。この往復は S4 に属し、有限である理由は S4 に書く。
   - **Welder との関係。** Welder の合成規則 Compose-Dep は、"Compose-Dep requires 𝐸𝑆𝑅𝑆1 ⇒ 𝐷𝑆2 , which resolves 𝑆 2 's liveness dependency, so the composition 𝑆 1 ∪𝑆 2 has no liveness dependency."（§4.4 CORE Composition、式 (6)）と述べ、結論の `M_{S1∪S2} ⊨ ESR_{S1} ⇒ D_{S2}` は規則の前提、つまり証明の義務である。議論の節は "Welder's composition rule Compose-Dep (eq. (6)) focuses on acyclic liveness dependencies." と書く。本 ADR の系では `W → Ps` の方向の依存（workload の unit の作成が placement の仕事を作る）があり、逆方向は無い（placement の書き込みは `W` を変えない）。依存は非巡回なので、合成で示す道は閉じていない（[[0056]] は、開いた仕様の予算を数え上げの補題で非巡回に放電できる見込みを、未証明として書く）。本 ADR はその道に依らず、閉じた系に 1 つの辞書式の測度を置いて直接示す。合成で導くか直接導くかは証明の進め方の選択であり、本 ADR が決めるのは直接の証明の構成である。Welder との差は、規則の前提を仮定するかでなく、コントローラごとの CORE と RoC の終了の仮定からの合成をやめ、閉じた系で 1 つの測度に置き換える点である。

4. **S3：unit のキャッシュが、静かになったストアに届く。** S2 の結論から、unit 種別の最後の変更位置は固定である。2 つのコントローラの unit キャッシュは、S1 と同じ論法で、その位置以上に届き留まる。これにより、キャッシュの unit の内容がストアに等しくなる（「キャッシュ = ストア」は S2 の結論のあとの結論であり、S1・S2 の前提には使わない）。

5. **S4：status が収束する。** S3 以降、workload の status の書き込みは、現行の workload の spec と等しい unit 一覧から計算される。成功した書き込みの 1 つ目でストアの status が正しくなり、核の出力は status を含まなくなる。S3 より前に古い unit キャッシュから計算され、S3 のあとに実行される status の書き込みは、前提の版が合えば成功しうる。そのあとに正しい書き込みが続くので、S3 以降の status の成功した書き込みは有限回である（調べた形では 2 回）。S3 より前の往復は、unit のキャッシュが古い間に起こり、S2〜S3 の有限性から有限であり、状態の関数で抑えられない。
   - [[0054]] のレビューの往復（`0 -> 1` のあと `-> 0`、3 周）はここに属する。S3 より前なので、unit のキャッシュの古さが原因である。S3 に着けば止まる。
   - 「status は最後に収束する」の持ち主は本 ADR である（[[0054]] は参照する）。
   - 製品の外殻は、出力の残りを自分の書き込みのあとにも実行する（[[0051]] 決定 3・4）。そのため、古い status が自分の spec の書き込みのあとに書かれる。次の調整が直す。この挙動は [[0072]] が定めるモデルに入り、S4 の範囲である。

**本 ADR が決めないこと。** キャッシュの不変条件と同期の形（[[0053]]）、核の spec 操作の単調性の契約と、同じ出力の 2 番目以降の操作の扱い（[[0054]]）、ストア全体の版（[[0067]]）、要求の規律と開始の規則と `inFlight` を含む前提の書き換え（[[0072]]）、非空虚性の基準（[[0057]]）、開いた個別仕様の環境の干渉（[[0056]]）、`Spec` の書き換えの適用（ユーザーが行う）。

**後退の条件。** 後退を起こすのは、段の補題のどれかへの反例（実行して確かめたもの）か、ユーザーの判断である。期限は置かない。起きたときは、本 ADR を supersede する新しい ADR で後退先を決める。候補は名前を挙げるだけで選ばない：Anvil 型の「干渉がいずれ止まる」仮定（代替案 D が退けた形に戻ることになる）。後退を判断する対象の定理は、強化後の `two_layer_composed_core_esr`（`spec/Nayutar/Statements/Esr.lean:65-78` の形）である。証明は、ユーザーが [[0053]]・[[0067]]・[[0072]] のモデルの変更を適用するまで始められない。規模の見積りは無い。今の原子的なモデルの証明が 3,733 行であることしか言えない。

## 根拠（調査結果・出典）

### (a) リポジトリの事実（2026-11-30 に実行して確かめた）

1. **今の `Spec` の弱公平性は 7 つである。** `spec/Nayutar/Esr.lean:1517-1527`：`deliverReqStep`・`wlRestartStep`・`plRestartStep`・`wlWatchSyncStep`・`plWatchSyncStep`・`wlRoCStep`・`plRoCStep`。故障停止は `eventually (always (liftState (fun s => s.faultsStopped = true)))`（`:1520`）で、弱公平性の連言ではない（[[0057]] が置き換える）。今のモデルの要求の追加（`wlEnqueueStep`・`plEnqueueStep`、`:1284-1306`）と CAS 競合には公平性が無い。強化後は決定の連言になる。
2. **今のモデルの配送は袋の先頭から取る。** `deliverReqStep`（`Esr.lean:1240-1262`）は `s.inFlight = r :: rest` から始める。競合のとき `wlRocRetries`／`plRocRetries` を数えるだけで、再読み取りは無い。RoC の手（`wlRoCStep`・`plRoCStep`、`:1329-1347`）は故障停止後に原子的に読んで適用するため、競合を起こさない。`inFlight` を含む前提の書き換えは [[0072]] が持つ。
3. **`B` の反例と SF の反例を、2026-11-30 に再実行した。** `cd spec && lake env lean <反例ファイル>`（リポジトリの外の scratch ファイル）。1 つ目の実験は、本物の `reconcileWorkload`・`applyWorkloadAction`・`workloadRank` の上で、キャッシュの遅れを手で作って上の列を繰り返す。出力の決定的な行は次のとおり。
   ```
   k=1 ok=2 fail=1 rankNow=0 maxRankSeen=2 u0.rev=(some 7) specStable=true wlViewStillStale=true
   k=100 ok=200 fail=100 rankNow=0 maxRankSeen=2 u0.rev=(some 205) specStable=true wlViewStillStale=true
   ```
   2 つ目の実験は、袋の先頭から配送する遷移系で、全ての手への弱公平性と workload の成功の手への強公平性を満たし、workload が一度も勝たない実行列を構成する。出力：`'SfFifo.result' depends on axioms: [propext, Classical.choice, Quot.sound]`。どちらも強めたモデルの上ではなく、今のモデルの核と手の上で手を作った実験である。
4. **版と書き込み。** 版はオブジェクトごとで、作成は `revision := 1`（`Esr.lean:962`）。placement の書き込みは unit の版を進め（`:1027,1038,1049`）、`patchStatus` は `conditions` を書き換える（`:1045-1056`）。placement の書き込みは workload の rank を変えない（`applyPlacementAction_preserves_workload`、`Proofs/Esr.lean:1402-1403`）。逆に、workload が unit を作ると `placementRank` が増えうる（`Esr.lean:1133-1146`）。
5. **rank の式。** `workloadRank d s = 2 * (badDesiredCount + surplusCount) + wlStatusBad`（`Esr.lean:1122-1123`）、`placementRank nodes units = 2 * |{unitPlacementSpecBad}| + |{unitPlacementStatusBad}|`（`:1143-1145`）。本 ADR の `W`・`Ps`・`Pt` はこの式を分けたものである。
6. **時相核。** `leadsTo`（`Temporal.lean:38`）、`leadsTo_trans`（`:181`）、`leadsTo_nat_rank`（`:292`）、`wf1`（`:332`）。辞書式の規則は無い。S2 の測度は 3 つ組なので、`Nat` の規則を入れ子で使うか、`Nat` に符号化する補題を `Proofs/` に足す。
7. **証明の規模。** `wc -l`：`Proofs/Esr.lean` 3,733 行、`Esr.lean` 1,550 行、`Temporal.lean` 411 行。収束の証明（`Proofs/Esr.lean:3137-3365`）は原子的な RoC の手の形に依存するので、書き直しになる。
8. **ノードは unit の status を書かない。** `grep -rn "PatchStatus\|UpdateStatus" core/node cmd/lk-node`（試験を除く）は 0 件。したがって、製品の `phase` を通る placement → ノード → workload の status という辺は、今の製品コードには無い（予測：将来の実装で現れる）。コントローラの調整が読む unit 一覧は、新しい `client.List` の結果である（`core/controller/roc.go:718` 付近）。キャッシュ読みを使う本番の呼び出し元は、まだ無い。
9. **Go 側の定数。** `DefaultMaxImmediateRetries = 5`（`core/controller/roc.go:27`）、`ErrConflictBudgetExhausted`（`:36`）。再投入は `runner.go:262-272`。これらは 1 つのキーが作業者を占有することを防ぐ手段であり、版競合で負け続ける実行を排除する証明ではない。
10. **外殻は同じオブジェクトの次の操作を、返ってきたオブジェクトから計算する。** `currentDoc` を引き継ぎ（`roc.go:867, 893-895, 916-918`）、各操作を計算し直す（`:879, 902, 925`）。競合後の再試行は、2 回目から対象を `c.Get` でストアから読む（`roc.go:399-409, 455, 508, 562, 627`）。[[0051]] 決定 3 の再評価の範囲は、対象と、書く値が依存する対象以外の入力を取り直して核を回し直し、同じ対象への同じ種類の操作を書き、「元の列の残りの操作は、最初の出力のまま進める」と書く（0051 の 116-118 行）。

### (b) 一次資料（論文のみ。2026-11-30 に PDF の全文から確認）

- **Anvil**（OSDI '24、https://www.usenix.org/system/files/osdi24-sun-xudong.pdf）§4.3.3："faults can happen an arbitrary number of times but eventually stop happening, in the spirit of partial synchrony"。競合には "Anvil assumes that the StatefulSet controller eventually stops updating the stateful set until the target controller updates the stateful set again." を置く。§5.1.1："proving that the controller eventually stops conflicting with the other controllers still requires certain controller-specific reasoning"（GC の例）。モデルに読み取りキャッシュは無い（本文に "cache" は 0 件）。
- **Welder**（SOSP '26、https://cathy-cai.page/pubs/welder26.pdf）§4.2："Our fairness assumption states that the RoC loop terminates, which enables liveness verification in version-based systems." 弱公平性・強公平性が足りない理由：" The unfair competition is not caused by 𝐴 never happening—it is caused by 𝐴 always happening after the API server handles another update request."。Anvil の仮定は "unrealistic" で合成的でないと退ける。Compose-Dep：§5 The Welder Framework の式 (6) と、議論の節の "focuses on acyclic liveness dependencies"（上の S2 に引用）。同じ節は "For circular liveness dependencies, developers need to reason about non-waiting actions first and then chain them with their dependent actions." と書く。モデルに読み取りキャッシュは無い（本文に "cache" は 0 件）。
- **ロックフリー**の論法（失敗した CAS は別の操作の成功を意味する）は標準の議論で、Alistarh ら（https://arxiv.org/pdf/1311.3200）の冒頭が "Lock-free concurrent algorithms guarantee that some concurrent operation will always make progress in a finite number of steps." と述べる。この論文の本文は開いていない。

### (c) 予測・意見・未確認

- **何も証明していない。** 5 段の主張は Lean で通していない。レビューは見出しの主張（閉じた系が弱公平性だけで収束する）を壊せなかった。それは破る試みが失敗したということで、証明ではない。強めたモデルはまだ存在せず、以下の実験は今のモデルの核の上で手を作ったものか、有限の有界な例の総当たりであり、強めたモデルの上の結果ではない。
- **有限の scratch の例で実行した。どれも未証明である。**（2026-11-30 に再実行。）
  - (iii) の `Pt` の補題と、出力の 2 番目以降の操作。リポジトリの外の Lean の scratch ファイルを `cd spec && lake env lean` で実行した。列挙したのは、ノード一覧 12 通り（n1 を {無し・ready・notReady・notReady かつ退避可} の 4 つ、n2 を {無し・ready・退避可の notReady} の 3 つから選ぶ）と、unit 20 通り（配置を {無し・n1・n2・n3} の 4 つ、条件を 5 通り。版は 5 で、書き込みの前提の版は現在の版）の積、240 件である。出力：
    ```
    cases=240 statusOk=218 leavingPtNonZero=0 changingPsOrW=0 | two-action outputs: 2nd ok=0 2nd fails after own 1st=154
    ```
    成功した status の書き込み 218 件のどれも `Pt` を 0 以外に残さず、`Ps`・`W` を変えない。後半の `2nd fails after own 1st=154` は、2 番目の操作の前提の版を最初の出力のままに固定する古い規則（[[0072]] の旧版）の数字である。[[0072]] の新しい規則（同じオブジェクトへの次の操作は、書き込みが返したオブジェクトから計算する）はこの行を扱わない。新しい規則での自己競合は、下の Go の総当たりの `go-shell(chained)` で 0 件である。
  - `applyWorkloadAction` が unit の配置欄と条件欄を保つこと。同じ Lean の scratch の 2 つ目の評価で、unit 20 通り × {apply, prune} = 40 件：`workload apply/prune on existing unit: placement+conditions kept=40 lost=0`。Go でも、`go test -overlay <scratch の overlay> ./core/controller -run TestR2WorkloadWriteKeepsPlacement -v -count=1`（葉パス所有権を通した実際の `Objects`）の出力の決定的な行：
    ```
    after workload Apply (image)       rev=11 gen=3 image=busybox env=map[A:1] placement=node-a conds=map[Evicted:{false Healthy …} Scheduled:{true Placed …}]
    after workload Prune (env retired) rev=14 gen=4 image=busybox env=map[] placement=node-a conds=map[Evicted:{false Healthy …} Scheduled:{true Placed …}]
    ```
  - 古い unit の観測からの placement の書き込みの総当たり（リポジトリの外の scratch の Go モジュール、`TestSeqPlacement`）。決定的な行（`model(fixed rev)` は今のモデルの固定の前提、`go-shell(chained)` は外殻の連鎖）：
    ```
    nodes=current rev=storeWide exec=model(fixed rev) runs=28416 | spec ok=768 Ps-increase=0 store-changing w/o strict Ps decrease=0 | status ok=72 leaving Pt!=0=0 changing Ps/W=0 | later action failed (own/other write)=128
    nodes=current rev=storeWide exec=go-shell(chained) runs=28416 | spec ok=768 Ps-increase=0 store-changing w/o strict Ps decrease=0 | status ok=328 leaving Pt!=0=0 changing Ps/W=0 | later action failed (own/other write)=0
    nodes=current rev=perObject(reuse) exec=model(fixed rev) … | spec ok=21504 Ps-increase=0 store-changing w/o strict Ps decrease=7056 | status ok=6528 leaving Pt!=0=2192 …
    nodes=current rev=perObject(reuse) exec=go-shell(chained) … | spec ok=21504 Ps-increase=0 store-changing w/o strict Ps decrease=7056 | status ok=7872 leaving Pt!=0=1472 …
    nodes=stale rev=storeWide exec=model(fixed rev) … | spec ok=16680 Ps-increase=2880 …
    ```
    読み取れること：ノードが現行でストア全体の版なら、spec の書き込みは `Ps` を増やさず、ストアを変える書き込みは常に `Ps` を厳密に減らし、成功した status の書き込みは `Pt` を 0 に残す。版を再利用すると、減少しない書き込みが 7,056 件、`Pt` を 0 に残さない成功が 2,192 件と 1,472 件出る（[[0067]] が要る）。ノードが古いと `Ps` が増える（ノード一覧が内容で現在であることが要る。[[0054]]）。連鎖する規則では、自分の前の書き込みのせいで失敗する後続の操作は 0 件である。
  - 3 つとも、列挙した有限の範囲だけの結果で、一般の証明ではない。これらが偽になる例が出れば S2 は閉じない。
- 兄弟 ADR は全て proposed である。本 ADR は [[0053]]（固定位置への追いつき、4 つの同期）、[[0054]]（spec 操作の単調性、外から書かれる入力の定義、status は契約の外）、[[0067]]（補題 (v)）、[[0072]]（1 呼び出し・対象の読み直し・開始の規則）が、改訂後にこの形で決まることを前提にする。形が変われば本 ADR の 3 の前提が変わる。
- Welder・Anvil は、キャッシュを持つ閉じた系で RoC の終了を仮定せずに ESR を証明していない（両論文にキャッシュが無い）。調査は網羅を保証しない。
- 「状態の関数 `B` が S2 の入口の状態から決まる」ことは、辞書式の 3 つ組が整礎であることから出るが、`B` の閉じた式は無い。主張は有限性だけである。

### 確かめていない範囲

- Lean での証明、`lake build`・`lake comparator`（本 ADR のためには実行していない）。
- 辞書式の規則の証明の大きさ。
- 補題 (iii)・2 番目以降の操作の単調性・配置欄の保存は有限の例での実行にとどまる。強めたモデルの上の結果ではない。
- 競合のあとの再試行が、対象だけの読み直しで外殻と一致すること（コードを読んでの推論。[[0072]] の範囲）。
- etcd を相手にした競合の実測。Welder・Anvil のリポジトリのコード（クリーンルーム）。Herlihy の教科書。

## 検討した代替案

- **A. 状態の関数 `B` と 6 成分の辞書式 rank（前の版）。** 得るもの：公平性を使わず、安全性として一度に証明できる。負ける理由：偽である。収束済みの状態から成功した書き込みが 2k 回起こる実行（`k=100 ok=200`）があり、その状態の関数では抑えられない。成分の並べ方もどれも単調にならない。S2 の 3 つ組は、S1 の後の unit の書き込みだけを数えるので、この反例を避ける。
- **B. CAS 成功の部分アクションへの強公平性（前の版のフォールバック）。** 得るもの：負け続けを仮定で排除する。負ける理由：先頭取りの配送では、強公平性を課しても workload が一度も勝たない実行列がある（`SfFifo`）。[[0072]] の下では袋が無いので順序の問題は消えるが、そのとき強公平性は要らず、本 ADR の証明が使う。仮定した結果が閉じた定理の前提に入る点も A と同じである。強公平性は [[0057]] の機械閉包の補題の範囲に入らず、採るなら [[0057]] を置き換える ADR が要る。
- **C. RoC の終了を仮定する（Welder）。** 得るもの：論文と一致し、証明が最も軽い。負ける理由：結果を仮定するので、[[0046]] の問題が仮定の形で戻る。Welder の精密化の前提（RoC 内の `get` がその時点の状態を読む）は、キャッシュから読む 1 回目で崩れる。部分アクションへの公平性でない `◇` の式なので、機械閉包を別に示す必要がある（[[0057]]）。Welder から採るのは、版競合の扱いの考え方と、非巡回な活性依存の順序である。
- **D. 干渉がいずれ止まると仮定する（Anvil）。** 得るもの：「止める」手への弱公平性で、機械閉包が構成上成り立つ。負ける理由：閉じた 2 層の系では「他者」が placement であり、止まることこそ示すべきことである。Welder もこれを非現実的として退ける。外部の書き手には使える（[[0056]]）。
- **E. 閉じた系に書き込みの予算を置く。** 得るもの：予算を順位の最上位にでき、証明が短い。負ける理由：閉じた系の定理が予算という新しい仮定を持ち、有界性を仮定に移すだけである。予算の初期値の根拠が閉じた系の中に無い。開いた仕様の環境には、この形が適する（[[0056]]）。
- **F. 現在の原子的なモデルのまま ESR と呼ぶ。** 得るもの：証明が既にある。負ける理由：競合のもとでの ESR を示していない（[[0046]]）。
- **G. 閉じた系での証明をせず、Welder・Anvil の合成規則に任せる。** 負ける理由：両論文のモデルにキャッシュが無い。合成後も RoC の仮定が残る。Compose-Dep を使うには、コントローラごとの開いた ESR と、その環境の仮定の放電（[[0056]] の数え上げの補題。未証明）が先に要る。

Nayutar が論文から採るのは、公平性を部分アクションへの弱公平性として置くこと（Anvil）、故障が止むことを先に補題にすること（Anvil）、依存の向きを順序として使うこと（Welder）、失敗した CAS は別の成功を意味する論法（ロックフリー）である。Nayutar 独自の部分は、キャッシュ読みと CAS 競合を含む閉じた系で、規則の前提を仮定するのでなく 1 つの辞書式の測度の順序として証明し、競合の有限性を公平性だけから段ごとに出す点である（それが閉じるなら。まだ閉じていない）。

## 影響とトレードオフ

- **得るもの**
  - 閉じた系の強い ESR が、故障停止・所望状態とノードの安定・弱公平性だけに依存する。進捗の仮定が定理の前提に現れない。
  - 偽だった `B` を主張から外すので、証明の方針が反例に対して整合する。
  - [[0046]] の「引き受けるリスク」の文（競合を除くには公平性か有界性の仮定が要る）を、閉じたモデルについて狭める（5 段が閉じるなら不要になる）。製品の外殻についてではない（上の主張の範囲）。決定 2(a) の「必要な公平性を明示する」は、上の連言の列挙で満たす。
- **失うもの**
  - 証明が大きく増える。今の `Proofs/Esr.lean` は 3,733 行で、収束の主要部が書き直しになる。見積りは無い。
  - 定理が、モデルの外殻との差（[[0072]] の一覧）の分だけ製品から離れる。
- **引き受けるリスク**
  - S2 の補題 (iii) や、出力の複数操作の単調性が偽なら、S2 が閉じない。その場合は後退する（決定の末尾）。
  - 兄弟 ADR のどれかが決定を変えると、前提が崩れる。
  - 閉じた系の外の書き手（ノードの `phase`、外部）は本 ADR の範囲外で、[[0056]] が扱う。
- **今後の検証ゲート**
  - 判定する対象：強化後の `two_layer_composed_core_esr` の leadsTo の連言を、本 ADR の 5 段で（結論の `always WorkloadGuarantee` の連言は [[0072]] による `Guarantee` の書き換えに依り、その候補の形は未証明なので、本 ADR の 5 段だけでは閉じない）、`Spec` に進捗の仮定を持たせずに `sorry` 0・許容 3 公理で証明できること。`(cd spec && lake build)`、`cmd/check-protected-theorems`、`(cd spec && lake comparator)`。`Spec` の連言を列挙して、上の連言だけであることを確かめる。
  - 非空虚性：[[0057]] の証人が、実際に競合が起きる実行列で、S2 の測度が成功した書き込みごとに減ることを確かめる。
  - 後退の条件：決定の末尾のとおり。
  - `docdag validate && docdag lint --strict`。

## 関連ADR

- [[0046]]：強い ESR の条件。決定 2(a) を、閉じたモデルについて本 ADR が公平性の列挙と証明で満たす。[[0046]] のリスクの文を、閉じたモデルについて狭める。
- [[0053]]：4 つのキャッシュと同期、固定位置への追いつき（S1・S3）。
- [[0054]]：spec 操作の単調性（S2 の (i)(ii)）と外から書かれる入力の定義。status は契約の外で、本 ADR が S2 と S4 に置く。
- [[0057]]：`stopFaults` への弱公平性（S0）、機械閉包、証人。
- [[0067]]：ストア全体の版と補題 (v)（ロックフリーの一歩）。
- [[0072]]：1 呼び出し・開始の規則・競合後の対象の読み直し（ロックフリーの一歩と S2 の進捗の前提）。
- [[0056]]：開いた個別仕様の予算（閉じた系の代替案 E の行き先）。
- [[0039]]：2 層のモデルと時相核を定める。
