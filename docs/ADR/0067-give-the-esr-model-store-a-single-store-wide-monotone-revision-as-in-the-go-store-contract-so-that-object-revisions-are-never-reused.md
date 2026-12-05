---
title: ESR モデルのストアに、Go のストア契約と同じ、ストア全体で単調な版を 1 つ置き、オブジェクトの版を再利用しない
status: accepted
date: 2026-11-30
depends-on: ["0004", "0008", "0025", "0039", "0046"]
---

# 0067: ESR モデルのストアに、Go のストア契約と同じ、ストア全体で単調な版を 1 つ置き、オブジェクトの版を再利用しない

## コンテキスト

[[0046]]（proposed）は、強い ESR のモデルで CAS 競合を本物にすること、つまり書き込みが運ぶ版がストアの版と違えば拒否されることを求める。[[0055]]（proposed）と [[0054]]（proposed）は、その上で「古い読み取りに基づく書き込みが成功したなら、読んでから対象は変わっていない」という一歩に頼る。現行のモデルでは、この一歩が成り立たない。版がオブジェクトごとの数で、作成のたびに 1 へ戻るからである。削除して同じ名前で作り直すと、古い版が再び現れる（ABA）。

壊れるのは「失敗 ⇒ あいだに書き込みがあった」ではない。こちらは今のモデルでも成り立つ。対象の（存在, 版）が変わるのは、ストアを書き換える成功した遷移の中だけだからである。壊れるのは逆向きの **偽の成功**、つまり「成功 ⇒ 読んでから対象は変わっていない」である。古い化身に対して計算した書き込みが、版が偶然一致した新しい化身に対して成功する。

**今のモデルの** 閉じた系 `Next` で到達できる具体例がある（根拠 (a) の 3）。17 手の軌跡で、故障の停止（`stopFaults`）のあとに所望状態が一定のまま、送信中の古い更新（化身 A に対して、古い所望状態 v2 から計算した）が、再作成された化身 B（所望の状態 v3）に対して成功し、`workloadRank` が 1 から 3 に上がる。この軌跡は、袋の中の要求の並べ替え（`reorderReq`）と袋からの配送を使う。[[0072]]（proposed）は袋と配送の手を消すので、強化後のモデルではこの軌跡そのものには到達しない。

動機は強化後も残る。次の経路は、故障の停止のあとに巻き戻りなしで ABA を起こす。【推論。強化後のモデルは存在せず、実行していない】(1) 書き込みの競合のあと、コントローラが対象をストアから読み直し、その時点で存在する化身 B（版 1）を見る。(2) 次のパスの開始は、遅れたキャッシュ（化身 A が版 1、古い所望状態 v2）から出力を計算する。(3) 版 1 を前提にした更新の実行が、版 1 の化身 B に対して成功する。版が数 1 に戻る限り、(3) を排除するものがモデルに無い。

製品にはこの再利用が無い。`store.Rev` はストア全体の版で、変化を起こすトランザクションごとにちょうど 1 進む（製品の版は、モデルにない変更でも進む。決定 4 (e)）。オブジェクトの `meta/revision` は保存せず、読むときにキーの mod revision から入れ、1 回の `Txn` の中で比べる。[[0053]]（proposed）は、モデルにストア全体の版が無いために、「閉じた版 `r`」を種別ごとの幽霊の履歴の位置へ言い換えた。兄弟のどれも、モデルの版の概念そのものを決めていない。本 ADR がそれを決める。

## 決定

**ESR モデルの `ClusterState` に、Go のストア契約（`core/store/store.go` の `Rev`）と同じ性質（ストア全体で単調で、変更ごとに進み、オブジェクトの版は再利用されない）を持つ版を 1 つ持たせ、オブジェクトの版を「そのオブジェクトを最後に変えたときのストアの版」と定める。オブジェクトごとの、作成で 1 に戻る数は廃止する。** 数としての一致ではない。製品の版はモデルにない変更でも進む（決定 4 (e)）。次の 5 つは、この決定の仕組みと境界である。

1. **進め方。** ストアを変える遷移は、ストアの版をちょうど 1 進め、変えたオブジェクトの版をその新しい値にする。ストアを変えない遷移は進めない。強化後のモデルの手（[[0053]]・[[0072]] が決める。開始・読み取り・呼び出しの失敗・クラッシュ・再起動・4 つの同期・故障の停止）のうち、ストアを変える手は、書き込みの実行（CAS を通ったもの）、呼び出しの失敗のうち書き込みが実行された側、`mutateDesired`、開いた仕様の環境の書き込みだけである。呼び出しの失敗は、その時点で書き込みが実行されたかどうかを非決定にする手で、実行されなかった側はストアに何も起こさず、実行された側は成功した書き込みと同じ 1 回の `Txn` に当たる（戻り値がコントローラに届かないだけである）。etcd で結果不明のあとに書き込みが遅れて適用される場合は、モデルにない（[[0072]] の持ち物）。ストアを変える手は、ストアの 1 回の `Txn` に当たる（根拠 (a) の 1）。`mutateDesired` だけは workload とノードの集合を 1 手で変えるので、複数の鍵を 1 回の `Txn` で変える遷移として扱う（Go の契約は「all its changes carry that revision」である）。`NodeCandidate` は版の欄を持たないので、この 1 手が運ぶ版は workload のものだけで足りる。モデルの apply は、同値でも常に `rev` を進める（placement の `patchStatus` は条件を末尾に足し続けるので、同じ書き込みの繰り返しは別の状態になる。`Esr.lean:938`）。Go の `Objects` は、本体も所有権の記録も変わらない更新では `Txn` を呼ばない（`core/resource/objects.go:719-721`）ので、これは既知の差である（決定 4 (f)）。ストアの層では同値の `Put` も版を進める（根拠 (a) の 6）ので、「同値なら版が進まない」という規則は本 ADR では決めない。
2. **作成と前提。** 作成されたオブジェクトは、作成時の（進めた）ストアの版を持つ。したがって作り直されたオブジェクトは、以前の化身が持った版を持たない。CAS の前提はオブジェクトの現在の版との比較であり、「作成専用」は前提「不在」（Go では mod revision 0。`core/store/store.go:36`）である。不在でない対象への作成は失敗し、不在の対象への更新・削除は失敗する（モデルの現行どおり）。ノードの記録（`/sys/nodes/`）もストアの変更であり、ストアの版を進める（根拠 (a) の 4）。
3. **補題として証明するもの（仮定しない）。** 補題はすべて、閉じた `Next` の上で述べる。
   - (i) 生きているオブジェクトの版は `1 ≤ 版 ≤ rev` である。
   - (ii) `rev` はすべての遷移で非減少で、ストアを変える遷移（呼び出しの失敗の、書き込みが実行された側を含む）でちょうど 1 進む。
   - (iii) 成功した書き込み（呼び出しの失敗の、書き込みが実行された側を含む）が対象に与える版は、その手の前のどの状態の `rev` よりも大きい。
   - (iv) 版 `v` を前提にした CAS が対象に対して失敗するなら、対象の版が `v` と違う。
   - **(v)（主たる補題）** 版 `v ≥ 1` を前提にした CAS が成功したなら、`v` を読んだスナップショットの位置 `r`（ストアの版の位置。ストアからの直接の読み取りでは読んだ時点の `rev`、キャッシュでは [[0053]] のキャッシュの位置。スナップショットの中の対象の版は `v`、したがって `v ≤ r ≤ rev`）から書き込みの実行までのあいだに、対象への成功した書き込み（作成・更新・削除のどれか）は無い。証明の筋：成功した時点で対象の版は `v` である。対象の現在の版は、対象への最後の成功した書き込みが与えたものである。その書き込みが位置 `r` より後なら、(iii) により `r` より大きい版、したがって `v` より大きい版を与えているはずで、矛盾する。よって最後の書き込みは `r` 以前にあり、`r` から書き込みの実行までのあいだに書き込みは無い。
   - (iv) は (v) の裏ではなく、版の付け方によらず成り立つ。主たる補題は (v) である。単調性の契約（[[0054]]）の 2 つの半分のうち、(v) を要るのは「ストアを変える書き込みが spec rank を厳密に減らす」の半分だけである（`v ≥ 1`、2 つの核の両方）。「spec rank を増やさない」の半分は、外から書かれる入力が内容で現在であることだけを要し、(v) を使わない。作成（`v = 0`）は決定 4 (c) のとおり (v) の外で、別の議論による。[[0055]] の「成功は rank を減らす」の一歩も (v) を使う。
   - **frame 条件。** 開いた仕様（`OpenWorkloadSpec`・`OpenPlacementSpec`）の peer の手（`wlPeerEnvStep`・`plPeerEnvStep`）は、今は `rev` を縛らない。補題を開いた仕様の上で使うには、peer の手に 2 つを課す。履歴の維持（`rev` を進める全部の手が新しい内容を履歴に記録する）は [[0053]] の持ち物である。(a) `rev` は減らない。(b) peer の手が workload・units・nodes のどれかを変えるなら、`rev` は進み、変えたオブジェクトの新しい版は旧 `rev` より大きく新 `rev` 以下である。環境の書き込みは `rev` を進める、という意味である。
4. **既知の差（モデルが Go と違う点）。** 補題はモデルについての主張であり、Go の `Objects` について言うのは (a) の範囲だけである。
   - (a) **所有権の鍵と参照先の比較を捨象している。** Go の `Txn` は、本体の鍵のほかに `own/` の鍵と、新しく参照した先の mod revision も比べる（`core/resource/objects.go:445-457`）。モデルは本体の版だけを比べる。この捨象が正しいのは、閉じた系で誰もそれらの鍵を書かないときだけである。外部の書き手は [[0056]] の領分である。
   - (b) **Go の版なし `Apply` は upsert である。** モデルの作成は作成専用で、既存の対象への作成は失敗する。Go の `CheckThenApply` は不在の対象に対して `meta/revision` を省いて `Apply` を呼び、`Apply` は読んだ時点では不在でも、書き込みの実行時に対象が存在すれば、版を比べずに上書きする。この差は [[0051]] 決定 3・[[0052]] 決定 3 の持ち物であり、本 ADR は決めない。なお、proposed の [[0046]] 決定 3（fail-closed）と proposed の [[0052]] 決定 3（revision conflict）は、この点で食い違っている。ここでは指摘にとどめる。
   - (c) **v = 0（不在）の再利用は残る。** 「不在」は不在の期間のたびに再び現れるので、作成 → 削除のあとに届いた古い作成は、モデルでも製品でも成功する。(v) は `v ≥ 1` に限る。古い作成が spec rank を上げないことは、[[0054]] の単調性（古い入力に対する調整核の spec 操作の性質）が扱う。
   - (d) **`mutateDesired` は workload とノードを 1 手で変える。** 製品では別々の `Txn`（別々の書き手）である。モデルはこれを 1 手にまとめるので、ノードだけが変わる手が無い。
   - (e) **製品の `rev` は、モデルにない変更でも進む。** 製品の `rev` はテナントをまたぐ 1 つの数で、テナントのビューは内側の `rev` をそのまま返す（`core/store/tenant/tenant.go:92-104`）。他のテナント・他の種別の書き込み、本体を変えず `own/` の鍵だけを変える `Txn`（`core/resource/objects.go:738-744`。このとき本体の版は進まない）、`ref/` の鍵や登録簿の書き込みでも進む。モデルの `rev` は、モデルにある変更でだけちょうど 1 進む。単調性・(i)〜(v) には影響しないが、「モデルの `rev` の値が製品の `rev` の値に等しい」とは言えない。
   - (f) **モデルの apply は同値でも `rev` を進める。** 決定 1 のとおり。製品は本体も所有権も変わらない更新で `Txn` を呼ばない。モデルに、この場合に遷移しない形を足すことは本 ADR では決めない（足すなら、`rev` を進めない同値の遷移を `Next` から外す変更になり、保護された定義の意味がさらに変わる）。
5. **本 ADR が決めないこと。** キャッシュの形と性質（[[0053]]）、古い入力に対する調整核の単調性（[[0054]]）、有界性・収束の証明の段取り（[[0055]]）、環境の干渉の予算（[[0056]]）、非空性の基準（[[0057]]）、書き込みの規律（開始・読み取り・書き込みの実行・競合後の読み直し。[[0072]]）、clustersim（[[0062]]〜[[0066]]）、実装の方法。ノードの記録の内容のモデル化の粒度は決めない（版の算術に入れることだけを決める）。

### モデルの変更（ユーザーが適用する）

`spec/Nayutar/Esr.lean` と `spec/Nayutar/Statements/Esr.lean` はユーザーの所有である。変更は、**版の算術の再宣言と、対応の補題** で行う。（`Store.lean` を再利用する形を採らず再宣言を勧める理由は、影響の「実現の勧め」にある。実現の方法そのものは本 ADR の決定ではない。）

- `ClusterState`（`Esr.lean:907`）に、ストアの版の欄 `rev : Nat` を足す。
- `initState`（`:1460`）：`rev := 2`、`workload.revision := 2`（`:1464`）。空のストアが版 1 で、最初の変更が版 2 になる Go に合わせる（`core/store/memstore/memstore.go:35-39`）。
- `applyWorkloadAction`（`:949`）：作成の `revision := 1`（`:962`）を `s.rev + 1` に、更新・status 更新の `revision + 1`（`:981`、`:1007`）を `s.rev + 1` に、それぞれ変え、成功した結果の `rev` を `s.rev + 1` にする。削除（`:989`）は、要素を消すと同時に `rev` を進める。
- `applyPlacementAction`（`:1015`）：`:1027`・`:1038`・`:1049` の `revision + 1` を `s.rev + 1` に変え、`rev` を進める。
- `faultStep.mutateDesired`（`:1223`〜）：`workload.revision := s.rev + 1` と `rev := s.rev + 1`。ほかの `faultStep` は `rev` に触れない。
- `StoreWellFormed`（`:1070-1078`）：既存の `revision ≥ 1` を `1 ≤ revision ∧ revision ≤ rev` にする（workload と各ユニット）。「互いに異なる」は足さない（補題 (i)〜(v) のどれも使わない）。`Init` は `StoreWellFormed` を含むので、初期状態がこれを満たす（`rev := 2`）ことを示す。
- `wlPeerEnvStep`・`plPeerEnvStep`（`:1365-1382`）：決定 3 の frame 条件 (a)(b) を足す。
- 対応の補題（どの保護定理も使わない。下の注）：ストアを変える ESR の遷移のそれぞれについて、その遷移の実効の書き込み（作成と更新は put、削除は存在する鍵の delete）の 1 つの `Store.txn`（`spec/Nayutar/Store.lean:120-135`）が、同じ版の算術（`rev` を `+1`、変えた鍵に新しい `rev`）を与えることを、補題として足す。実効の書き込みが空の遷移は `rev` を進めない。これは版の算術の対応であり、ストアの意味の全体（鍵・バイト列・`commits`）の精密化ではない。補題は `Proofs/` に置かれ、保護された主張のどれからも使われないので、消しても弱めても保護の検査（`lake comparator`）は落ちない。本 ADR は、検証ゲートで補題の存在を確かめることだけを決める。保護すること（主張に加えること）はユーザーの作業で、本 ADR は決めない。
- 保護された主張（`Statements/Esr.lean`）は、`revision` の語を 1 度も含まない。それでも、主張が使う定義の意味が変わるので、`spec/AGENTS.md` の規則により、主張の変更として扱いレビューを受ける。意味が変わる定理は次のとおり。
  - `workload_guarantee`・`placement_guarantee`：前提 `Init` が強くなる（`StoreWellFormed` を含む）。結論は `WorkloadGuarantee`・`PlacementGuarantee` で、版を使わない。
  - `workload_core_esr`：前提の `workloadDesiredStable`（`:1152`）が `StoreWellFormed` を含むので強くなる。結論の `workloadMatched`（`:1126`）も `StoreWellFormed` を含むので、結論も強くなり、開いた仕様では frame 条件 (a) がないと `revision ≤ rev` を保てず証明できない。`OpenWorkloadSpec` の `Init` も強くなる。
  - `placement_core_esr`：前提の `workloadMatched` が同じく強くなる。`OpenPlacementSpec` も同様。
  - `two_layer_composed_core_esr`：前提 `Spec`（`Init`）と、前提・結論の `workloadDesiredStable`・`workloadMatched` が強くなる。
  - `spec_is_realizable`：`Init` を満たす実在の軌跡を示す定理なので、`initState` が新しい `StoreWellFormed` を満たす必要がある。
  - `temporal_*` は型 `S` について一般で、影響を受けない。

DRT への影響（後続の実装作業）：`esr` スイートの Lean の実行ファイルは、調整核（スナップショットから行動を作る関数）だけを呼び、`applyWorkloadAction`・`applyPlacementAction`・`initState` を呼ばない（`grep` で 0 件）。ワイヤはオブジェクトごとの `revision` と行動の `expected_rev` だけを運ぶ（`spec/Nayutar/Drt/Esr.lean:241,265,375`、`core/drt/esr_drt_test.go:84,105,250`）。したがってストアの版を足してもワイヤは変えなくてよい。ストアの遷移を Go とつなぐ DRT を後で足すときは、ワイヤの状態にストアの版を足す。その設計は本 ADR では決めない。

## 根拠（調査結果・出典）

### (a) リポジトリの事実（2026-11-30 に確かめた）

1. 今のモデルの版はオブジェクトごとである。`grep -n -i revision spec/Nayutar/Esr.lean`：欄は `WorkloadItem.revision`（`:478`）と `UnitItem.revision`（`:487`）。作成は `revision := 1`（`:962`）、更新は `u.revision + 1`（`:981`、`:1027`、`:1038`、`:1049`）、workload の status 更新は `s.workload.revision + 1`（`:1007`）、desired の変更は `:1228`、初期値は `:1464`。比較は `cur.revision != act.expectedRev`（`:976`、`:993`、`:1004`、`:1019`）。ストア全体の版の欄は `ClusterState`（`:907-923`）に無い。ストアを変える手でオブジェクトを書き換える代入（`units :=`・`workload :=`）は、この適用関数群と `mutateDesired` にしかない。`mutateDesired` は workload と nodes を 1 手で変える（`:1223-1233`）。
2. 削除して作り直すことはモデルで起こる。ユニット名は決定論的に `s!"{workloadName}-{index}"`（`:90-91`）で、replicas の増減で削除（`wlDeleteActs`、`:736`）と作成（`wlUnitAction` の不在の枝、`:709`）が同じ名前で起こる。
3. **今のモデルの `Next` で到達できる ABA の軌跡**（強化後のモデルでは [[0072]] が袋と配送の手を消すのでこの軌跡は使えない。コンテキストの推論の経路を参照。レビューで実行し、最終の修正の際にも再実行した。`cd spec && lake env lean <リポジトリ外の scratch ファイル>`）。`Init` を満たす状態から 17 手で、各手が `Next` の手であることを定理 `reach` として示している。内訳：化身 A を作成 → 所望を v2 にして更新 W を送信 → 所望を replicas 0 にして A の削除を送信 → 送信中の並べ替え（`reorderReq`）で削除を先に配送 → A 削除 → 所望を replicas 1・template v3 にして化身 B の作成を送信 → 並べ替え → `stopFaults` → B 作成 → 送信中の W（A の版を運ぶ）を配送。実行の出力の決定的な行：
   - ユニットの（名前, 版, image）の 4 時点（出力の先頭 2 行は `[(true, 1)]` と `[(apply, 0), (apply, 1)]`）：`[[("w-0",1,"v1")],[],[("w-0",1,"v3")],[("w-0",2,"v2")]]`。再作成された B の版は A と同じ 1 で、A の版 1 を運ぶ W が B に成功する。
   - 故障の停止後に所望状態が変わらないこと：`(true,true,true,true,true)`（`faultsStopped` が停止後の 3 時点で真、所望の `spec` と `generation` が停止時と最終で等しい）。
   - `(badDesiredCount, badDesiredCount, workloadRank, workloadRank) = (0,1,1,3)`：W の実行で、所望に反するユニットが 0 から 1 に、`workloadRank` が 1 から 3 に上がる。
   - 到達可能性（`reach`）は `native_decide` で確かめている。これは `Lean.ofReduceBool` 経由でコンパイラ（と評価の実装）を信頼する。`#print axioms reach` に `sorryAx` は無いが、`native_decide` の公理は出る。カーネルだけの検査ではない。
4. Go のストア契約：`core/store/store.go:13-16`「Every transaction that changes at least one key advances the store revision by exactly one, and all its changes carry that revision. Revision 0 is never assigned to a change.」。`:36`「An absent key has mod revision 0, so {Key, CmpEqual, 0} means "Key is absent".」。`Txn` の注記（`:135-137`）は「Deleting an absent key changes nothing; a transaction that changes nothing, or whose comparisons fail, returns the unchanged store revision.」。インメモリ実装は「an empty store at revision 1, the revision of an empty etcd cluster」で始まり（`core/store/memstore/memstore.go:35-39`）、比較が通ったときだけ `next := s.rev + 1`（`:150`）。したがって最初の変更は版 2 である。Lean のストアモデルは `Store.txn` で、実効の書き込みが空なら `rev` を進めない（`spec/Nayutar/Store.lean:120-135`）。ノードの記録も同じストアにある。`core/liveness/registry.go:79-81` は root ストアに `Txn`（比較 `ModRev: 0`、`OpPut`）を送り、キーは `keyspace.NodesPrefix = "/sys/nodes/"`（`core/store/keyspace/keyspace.go:13`）。[[0008]] 決定 4 は確定した遷移を CAS で合意ストアに書くと述べ、accepted の [[0039]] 決定 2 は `/sys/nodes/*` をストアの対象に挙げている。
5. オブジェクトの版は mod revision である。`core/resource/AGENTS.md`（封筒の節）「`meta/revision` は保存せず、読むときに mod revision から入れる」。`DecodeObject` は `modRev < 1` を拒否し（`objects.go:186-199`）、`Create` は `Cmp{Key, CmpEqual, 0}`（`:546-547`）、`Update`・`UpdateStatus` は `CmpEqual` を読んだ mod revision で比べる（`:729-730`、`:791`）。`Txn` は本体のほか `own/` の鍵と、新しい参照先の mod revision も比べる（`buildWriteTxn`、`:432-457`）。[[0025]] 決定 は同じことを述べる。
6. **同値の書き込み。** `Update` は `!envChanged && !ownChanged` なら `Txn` を呼ばず、読んだ版のまま返す（`objects.go:719-721`）。`UpdateStatus` は `lkal.Equal(next, old)` で返し（`:782-785`）、`Patch` も同じ（`:878`）。本体が変わらず所有権の記録だけが変わるときは、ストアの版は進むが本体の mod revision は変わらず、返す版は読んだ版のままである（`:738-744`）。一方、ストアの層では同値の `Put` も版を進める。memstore に対する scratch の試験（`TestReviewSameValuePutAdvances`、リポジトリ外・overlay で実行）の出力：`put v -> rev 2; same put v again -> rev 3; modRev now 3; delete absent -> rev 3`。実効でないのは存在しない鍵の削除だけである。`Objects` が `Txn` を省くのは `Objects` の層の振る舞いである。
7. **Go の版なし `Apply` は upsert である。** `CheckThenApply` は不在を見ると `meta/revision` を省いて `Apply` を呼ぶ（`core/controller/roc.go:384-388`）。`Apply` は、読んで不在なら `applyCreate`、存在すれば `applyExisting` に入り、宣言に版が無ければ比べない（`objects.go:1019-1028`）。scratch の試験（`TestReviewRevisionlessApplyOnExistingObject`、リポジトリ外・overlay で `go test -overlay` により実行）の出力：`create A: created=true rev=4`、`create B: created=true rev=6`、`revision-less Apply on existing B: created=false rev=7 err=<nil>`、`stored image now: "v2-stale"`、`Apply with A's revision 4 on current: ... conflict: meta/revision: revision mismatch`。つまり、版を運ぶ書き込みは古い版で拒否され（製品の版はストア全体で再利用されない）、版なしの作成は存在する対象を上書きする。
8. **参照先の書き込みによる Go の競合。** 同じ overlay の別の試験（`TestReviewConflictWithoutBodyChange`）の出力：`concurrent write to the referenced secret: err=<nil>`、`unit Apply with its current revision 5: err=envelope: conflict: meta/revision: concurrent modification; classified=true; unit revision now 5`。本体の版が変わっていないのに、参照先の並行の書き込みで CAS が失敗する。モデルは参照先の比較を持たない（決定 4 (a)）。
9. **`Store.lean` は保護された閉包にすでに入っている。** 確かめ方は 2 つと、実行。(1) `core/theoremguard_test.go` の `ProtectedModelClosure()` の期待値の一覧（`:450-458` 付近）に `spec/Nayutar/Store.lean` が含まれる。(2) `python3 -I` で `scripts/agent-harness/guard_protected_paths.py` の `protected_model_closure` を呼ぶと、`Esr.lean`・`Store.lean`・`Temporal.lean` を含む集合が返る（`WatchCache.lean`・`Ownership.lean` が `import Nayutar.Store` している）。したがって、`Store.lean` を import しても保護の閉包は広がらない。再実行：`go test -count=1 -run Closure ./core/` は `ok  	github.com/Kaikei-e/Nayutar/core	0.752s`。閉包の走査は `core/theoremguard.go:120-143`（`Statements` から import の推移閉包を歩き、`Proofs`・`Drt` への import を境界違反とする）。再宣言の方式は、この規則と両立する。
10. ESR モデルは `Nayutar.Temporal` だけを import する（`Esr.lean:1`）ので、`Store.lean` を再利用していない。
11. 兄弟の現文面（再読）：[[0053]] は、キャッシュの位置 `r` と履歴の索引を、本 ADR が決めるストア全体の版 `rev` と定め（26・53 行）、履歴は種別ごとに内容を持つ。[[0054]] は、単調性の「厳密に減らす」の半分に本 ADR の (v) を使う。[[0055]] の S2 は本 ADR の (v) を指す。[[0056]] は、自由な書き込みを「`rev` が進む手」と定義する。[[0057]]・[[0072]] は、本 ADR を強化後のモデルの前提とする。

### (b) 一次情報

- etcd のデータモデル（https://etcd.io/docs/v3.6/learning/data_model/、開いた。要約ツール経由の取得）：「Revisions are monotonically increasing over the lifetime of a cluster.」、ストア全体の単調な版である。「Deleting a key generates a key tombstone, concluding the key's current generation by resetting its version to 0.」と「Creating a key increments the version of that key, starting at 1 if the key does not exist at the current revision.」。キーのバージョンは世代ごとに 1 から数え直されるが、ストアの版は数え直されない。このページは `mod_revision` と `create_revision` の語を含まなかったので、その定義は API リファレンス（https://etcd.io/docs/v3.6/learning/api/）にあるはずだが、本 ADR では開いていない。
- Kubernetes の API 概念（https://kubernetes.io/docs/reference/using-api/api-concepts/）は開いたが、取得結果が `resourceVersion` の節の手前で切れ、引用できなかった。引用は付けない。

### (c) 予測・意見・未確認

- 【意見】モデルが証明する対象は、製品のストアの性質のうち、CAS の前提と競合の意味に関わるものである。ABA のあるストアの上で証明した性質は、ABA の無い製品の性質を述べない。
- 【予測】Go の全入口が、1 つの `Txn` で 1 つのオブジェクトの本体の鍵だけを変える、という読みは、`Objects` の入口を読んだ範囲では成り立つが、全入口について確かめていない。
- 【予測】補題 (v) の証明の筋（決定 3）は、モデルの遷移の形から導いた読みであり、Lean では書いていない。強化後のモデルは存在しないので、強化後のモデルについての主張はすべて設計の主張であり、未証明である。
- ABA 問題の一次文献は、本 ADR では開いていない。主張は「同じ値の再出現が CAS を通す」という最小のものにとどめ、実行した軌跡（(a) の 3）で示した。
- 確かめていない範囲：補題 (i)〜(v) と各遷移の保存則は未証明である。ストアの版を足したあとの `Proofs/Esr.lean`（`revision` を含む行が 55 行、`:1421`〜`:3047`）が通るかどうかは未確認である。`lake build` と `lake comparator` は実行していない。コンテキストの強化後の ABA の経路は推論で、実行していない。「`Store.lean` の `Store.txn` の `rev` の算術が (i)〜(v) を満たすモデルの遷移と対応する」ことの Lean での検査もしていない。`ApplyOptions.Expect` が「不在を要求する」を表せるかは確かめていない。送信中の要求を排出したあとの閉じた系の活性が、非再利用なしでも閉じるかどうかは確かめていない。

## 検討した代替案

- **オブジェクトごとの数のまま、作成で 1 に戻す（現状）。** 変更が要らない。しかしモデルが ABA のある弱いストアを表し、偽の成功を排除できない（根拠 (a) の 3）。製品には再利用が無いので、モデルは製品について真のことを証明できない。採らない。
- **オブジェクトごとの数を戻さない（墓標が最後の版を覚える）。** ABA は消える。しかしオブジェクトごとの数は製品の版と別物のままで、[[0053]] の「版 `r` における複数オブジェクトのスナップショット」を直接には書けない（別々の数を横断した時点を表せない）。2 つの意味を持ち続けることにもなる。採らない。
- **CAS の前提に `uid`（化身）を足す。** 製品の封筒に `meta/uid` はある。しかし製品の CAS は uid ではなく mod revision だけを比べる（根拠 (a) の 5）ので、モデルが製品にない前提を持つことになる。採らない。
- **モデルで同名の再作成を禁じる。** ABA が消え、変更も小さい。しかし scale-down のあとの scale-up は製品で普通に起こる（根拠 (a) の 2）。禁じるのは、証明したいシナリオを主張の外に出すことになる。採らない。
- **Lean の `Store.lean`（`Store.txn`、`Store.modRev`）をそのまま ESR モデルの下に入れる。** 意味が最も製品に近く、ストアの意味が Lean に 1 つだけになる。保護の閉包を広げる、という懸念は誤りだった（`Store.lean` はすでに閉包に入っている。根拠 (a) の 9）。それでも採らない理由は別にある。ESR モデルは鍵・バイト列ではなく型付きのオブジェクト（`WorkloadItem`・`UnitItem`）と、それに対する行動の適用関数を持ち、`Store.lean` の `commits`（鍵ごとの履歴）の上に載せ替えると、`Proofs/Esr.lean` の 3,700 行規模の証明のうち版・単位の等式を扱うほぼ全部を書き直すことになる。本 ADR は版の算術だけを再宣言し、2 つの意味が食い違わないことを対応の補題で検査する。リスクは、対応の補題が算術にとどまることである（鍵・バイト列の意味は ESR モデルに無い）。
- **巨人の扱い。** Anvil・Welder は ESR の論文で、ストアの版を比べる CAS を、コントローラの読み取りから書き込みまでのあいだに状態が変わった（TOCTOU）場合を弾く仕組みとして使う。本 ADR はこの論文を開いていない（[[0046]] の確かめていない範囲と同じ）。Nayutar が取るのは「書き込みが対象の版で守られる」という使い方だけである。ストアの版を単調な 1 つの数としてモデルに置き、(v) を補題として証明することは、Nayutar の独自の決定である。

## 影響とトレードオフ

- 得るもの：[[0054]]・[[0055]] が頼る偽の成功の排除が、補題 (v)（`v ≥ 1`）として証明できる。[[0053]] の閉じた版を、ストアの版 `rev` に対して述べられる。モデルが製品の版の算術（単調、作成で新しい値、不在 = 0、空のストアが 1）と揃う。
- 失うもの：モデルの全遷移と、版を比べる既存の証明（`Proofs/Esr.lean` の `revision` を含む 55 行）を直す。`ClusterState` に欄が増え、保護された主張の意味が変わる（決定の一覧）。Lean のストアの意味が 2 つ（`Store.lean` と ESR の再宣言）になり、その整合は対応の補題の範囲だけである。対応の補題はどの保護定理も使わないので、補題を消しても弱めても保護の検査は落ちない。保護するのはユーザーの作業である。
- 引き受けるリスク：(i) 証明が通らない場合の手戻り。(ii) 履歴は残る：ストアの版の数だけでは、版 `r` のあとに変わった・消えたオブジェクトの古い値が分からない。[[0053]] の版 `r` におけるスナップショットには、各版での内容の履歴が要る。本 ADR が変えるのは、その履歴の添字が種別ごとの位置からストアの版になることだけである。(iii) 既知の差（決定 4）。特に v = 0 の ABA は残り、版なし `Apply` の upsert は、モデルの「不在でない対象への作成は失敗」より弱く、製品の方が緩い。(iv) 1 つの遷移が複数のオブジェクトを変える将来の遷移では、(iii) の定式化を見直す。
- 今後の検証ゲート：ユーザーがモデルを直したあと、`(cd spec && lake build)` と `(cd spec && lake comparator)` が通り、補題 (i)〜(v) と対応の補題が `Proofs/` に `sorry` なしで存在すること（存在は検査で確かめる。保護されない限り、補題の削除は `lake comparator` では検出されない）、`go test -tags drt ./core/drt/...`（`esr` スイート）が引き続き通ること。(v) を [[0054]]・[[0055]] が使えない形でしか証明できないとき、または保護された定理のどれかが証明できなくなったときは、決定を撤回して「オブジェクトごとの数を戻さない」案へ退く。
- 実現の勧め（本 ADR の決定ではない）：ESR モデルは `Store.lean` を再利用せず、版の算術を再宣言し、対応の補題でつなぐ方を勧める。`Store.lean` に載せ替えると `Proofs/Esr.lean` の版・ユニットの等式の証明をほぼ書き直すことになる（代替案）。`Store.lean` を使う実現も、決定 1〜4 を満たすなら本 ADR に反しない。
- 兄弟への申し送り（編集はしない）：[[0053]]・[[0054]]・[[0055]] は、すでに本 ADR のストア全体の版と (v) を指している。(v) を要るのは「厳密に減らす」の半分だけで（決定 3）、[[0054]] の記述はそれに合わせる。`v = 0` の古い作成は (v) の外で、別の議論による。

## 関連ADR

- [[0004]]：ストア契約（`Rev`、`Cmp`、`Txn`）。本 ADR はこの版の算術をモデルに写す。
- [[0008]]：ノードの死活。確定した遷移は合意ストアに CAS で書かれるので、ノードの記録もストアの版を進める。
- [[0025]]：`meta/revision` が mod revision から入る封筒と、1 回の `Txn` での版の比較。
- [[0039]]：ESR のモデル。本 ADR は版の部分だけを変える。
- [[0046]]：強い ESR の条件。CAS 競合を本物にする要求の前提を満たす。
- [[0051]]、[[0052]]：版なし `Apply` の upsert と作成の意味を持つ（決定 4 (b)）。
- [[0053]]、[[0054]]、[[0055]]：補題 (v) を使う兄弟。[[0056]]、[[0057]]、[[0062]]〜[[0066]]、[[0072]] は本 ADR が決めない。
