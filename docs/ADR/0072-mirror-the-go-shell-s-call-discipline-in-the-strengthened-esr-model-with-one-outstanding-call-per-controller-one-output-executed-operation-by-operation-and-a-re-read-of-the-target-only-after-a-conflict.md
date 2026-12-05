---
title: 強化した ESR モデルを Go 外殻の呼び出しの規律に合わせ、コントローラごとに未処理の呼び出しを 1 つ、1 回の出力を 1 操作ずつ実行し、CAS 競合のあとは対象だけをストアから読み直す形にする
status: accepted
date: 2026-11-30
depends-on: ["0039", "0046", "0051", "0052", "0053", "0067"]
---

# 0072: 強化した ESR モデルを Go 外殻の呼び出しの規律に合わせ、コントローラごとに未処理の呼び出しを 1 つ、1 回の出力を 1 操作ずつ実行し、CAS 競合のあとは対象だけをストアから読み直す形にする

## コンテキスト

[[0046]] は、強い ESR の主張を名乗る条件として、故障停止後も古いキャッシュからの書き込みと CAS 競合を有効に残したモデルを求めた（決定 2 (a)）。ところが、今の Lean のモデル（`spec/Nayutar/Esr.lean`）と Go 外殻（`core/controller/roc.go`）は、呼び出しの規律が 3 点で違う。

1. **1 回の出力の扱い。** Lean の `wlRoCStep`（`Esr.lean:1329-1336`）と `plRoCStep`（`1340-1347`）は、調整核の出力の先頭の 1 操作だけを書き、次の手でまたストア全体から核を回し直す。`wlEnqueueStep`・`plEnqueueStep`（`1284-1306`）も `act :: rest` の `rest` を使わない。外殻は、最初の出力の全操作を順に実行する（`roc.go:753` と `:868` の `for _, act := range actions`）。
2. **未処理の呼び出しの数。** モデルの送信中の袋 `inFlight`（`Esr.lean:915`）は、複数の要求を持ち、先頭から配り（`1241`）、欠落・重複・順序逆転の手 `dropReq`・`dupReq`・`reorderReq`（`1215-1222`）を持つ。外殻は同期のストア呼び出しを 1 回ずつ行う。`Controller` のワーカーは 1 つである（`runner.go:236-240`）。
3. **競合後の読み直しの範囲。** モデルの側には、競合後の規則を決めた ADR が無い。

今の外殻（本番の呼び出し元は 0 件で、`ExecuteWorkloadReconcile`・`ExecutePlacementReconcile` は `roc.go:707`・`:839` にあり、試験だけが呼ぶ）を、キャッシュを使わずに実行すると、`ExecuteWorkloadReconcile` は `Apply w-0` で workload の順位を 3 から 0 に下げたあと、`UpdateStatus currentUnits=0` で 0 から 1 に上げた（根拠の節 3）。自分の spec の書き込みより前に計算した status を、あとで書く経路である。モデルにこの経路は無く、`esr` DRT は核の出力だけを比べるので見えない。

制約は 3 つある。[[0039]] は accepted なので既存行を書き換えない。`Esr.lean` と `Statements/` はユーザー所有で、強化したモデルはまだ存在しない。本 ADR のモデルについての主張は、すべて設計の主張であり、証明していない。[[0062]] の clustersim は、外殻のストア呼び出しを 1 回ずつ別のイベントにするので、モデルの 1 手とこのイベントを比べられる粒度が要る。

## 決定

**強化した ESR モデルは、今の Go 外殻の呼び出しの規律を写す。すなわち、コントローラごとに未処理の呼び出しは高々 1 つ、1 回の出力は 1 操作ずつ順に実行して成功のたびに残りへ進み、CAS 競合のあとは対象だけをストアから読み直して同じ種類の操作を計算し直し、元の出力の残りを続ける。**

以下は、この 1 つの決定の機構と境界である。強化した ESR モデルは、1 コントローラあたり高々 1 呼び出し・対象のみ読み直し・パス単位打ち切りの規律を固定しつつ、版つき不在 `Apply`/`Prune` の扱いには実装済みの [[0052]] 決定 2 を採る（決定 6）。一方、現在の Go 外殻（`core/controller/roc.go`・`runner.go`）は [[0051]] 決定 3・4（依存入力の再読込・対象単位の fail-closed 継続実行・定期再同期）まで実装済みであり、モデルとの意図的な差分は根拠の節 5 A に記録する。

1. **手と状態。** モデルの 1 手は、外殻の 1 回のバックエンド呼び出しに対応する。モデルの手は、開始・読み取り・書き込みの実行・呼び出しの失敗・クラッシュ・再起動である（キャッシュの同期は [[0053]]、`mutateDesired` と `stopFaults` は今のままである）。要求だけを出す手も、要求の袋も、配送の手も無い。各コントローラはプログラムカウンタ（pc）に当たる局所状態を持つ。空き、読み取りの途中（読み終えた種別とその結果）、書き込みの 3 つである。書き込みの pc は次を持つ。(a) 最初の読み取りで作ったスナップショット、(b) 出力の残りの列、(c) 対象ごとに、最後に書いた、または読み直したオブジェクト、(d) 次の操作の基点となるオブジェクト、(e) いまの操作の再試行の回数。未処理の呼び出しは、書き込みの先頭か、次の読み取りである。「実行された」は、CAS が通って書き込みがストアを変えた場合に限る。
2. **開始。** 空き → 読み取りの手である。有効になる条件は、コントローラがクラッシュしておらず、空きであり、かつ、自分のキャッシュから計算した出力が空でないことである。placement では、開始は unit ごとに有効であり、その unit のキャッシュからの出力が空でない**任意の** unit に有効である（今の `plEnqueueStep` の `reconcilePlacement … = .ok (act :: rest)` と `firstPlacementAction`、`Esr.lean:1296-1306, 1320-1347`）。unit の選び方は固定しない（`Runner` のキューの任意の順序を残す）。開始への弱公平性を、公平性の連言に加える。ガードが要る理由は、開始が空の出力を許すと、公平な実行列が何も要らない unit の上で開始を繰り返し続け、仕事を進めない実行が公平性に違反しないからである。
3. **読み取り。** 1 つの種別ごとに 1 手である。順序は外殻に固定する（workload は `Get` のあと `List`、placement は `Get` のあと `ListNodes`。`roc.go:709, 718, 841, 845`）。最初の読み取りは種別ごとのキャッシュから答える（[[0053]]）。スナップショットは 1 つのストア位置のものとは限らない。読み取りの呼び出しの失敗は、パスを終える（`return err`）。
4. **書き込みの実行（成功）。** 成功したら、出力の残りの先頭が次の未処理の呼び出しになる。残りの操作は、最初の出力のまま進める。**同じ出力の同じオブジェクトへの後続の操作は、成功した書き込みが返したオブジェクトを基点にして計算し直す**（Go は書き込みが適用されたとき、すなわち `out.Applied`・`out.Updated` のときだけ基点を引き継ぐ。`roc.go:893`、`:916`、`:939`。更新が要らず何も書かなかった操作のあとは、次の操作は最初に読んだ版から始まる）。これが無いと、placement の `[Apply, PatchStatus]` の 2 つ目は、自分の 1 つ目の書き込みのせいで必ず競合する（根拠の節 3）。
5. **書き込みの実行（CAS 競合）。** コントローラは、対象のオブジェクトだけをストアから読み直し（1 回の読み取りの手）、その新しい対象と、このパスの最初の読み取りの結果のままの他の入力から、同じ対象への同じ種類の操作を計算し直して書く。計算し直しは外殻の閉包の種別ごとの規則に従う（placement は核を新しい unit と最初のノード一覧で回し直す。workload の Apply・Prune は最初に読んだ workload から作った unit の spec とライブ対象を比べ、[[0030]] の `ModeApply`/`ModePrune` に従って操作種別が一致する場合だけ再発行する（ライブ対象に退役葉があるときの `.apply` 再計算、および退役葉が無いときの `.prune` 再計算はいずれも `none` としてこの操作を終え、次のパスで適切な種別を発行する）。UpdateStatus は世代と status の一致を見る。どれも操作の種類は変えない。`roc.go:760-790, 815-828, 879, 902, 925`）。更新が要らなければ成功で終わる。そのうえで元の出力の残りに進む。対象が読み直しで無かったときは、Apply は作成になり（Go の `compute(nil)`、`roc.go:761-763`）、計算し直した出力にもう無い Prune・status の操作は捨てられて、パスは続く。**再試行の上限は外殻と同じ 5 であり（`roc.go:27`）、モデルの一部である。** 1 操作あたりの実行は 6 回以下になり、キャッシュが追いつく前に始まったパスの古い入力からの書き込みの尾が有限になる（[[0055]] の S1b がこれに依る）。上限が尽きたら残りを捨てて空きに戻る。
6. **不在のオブジェクトへの書き込みの呼び出し。** 本決定は、書き込みの呼び出しそのものについてだけである（決定 5 の読み直しで対象が無かった場合は、そこに書いたとおり計算し直す）。
   - **Delete**: 対象を見つけられなければ、済んだものとしてパスを続ける（`roc.go`・`wlWriteStep`）。
   - **版つき `Apply`（`expectedRev ≥ 1`）および `Prune`**: [[0052]] 決定 2（`core/resource/objects.go:1093-1099, 1157-1163`）に従い、対象不在を `casConflict`（`meta/revision` の版競合）として返し、決定 5 の再試行・再読込経路（`wlWriteStep` / `plWriteStep`、上限 5 回）へ回す。再読込で不在を確認したとき、workload の `.apply` は `expectedRev = 0` の作成へ切り替わり、`.prune` は操作を捨てて残りへ進む（placement の `.apply`/`.prune` は空き `.idle` へ戻る）。なお `expectedRev = 0` の作成専用 `Apply` が既存対象に当たった場合も、[[0052]] 決定 3 に従い `casConflict` として同じ経路へ回す。
   - **status の書き込み（`PatchStatus` / `UpdateStatus`）**: [[0052]] 決定 2 のとおり対象不在は `ErrNotFound`（fail-closed）となり、パスを終える（空きに戻り残りを捨てる）。パスの再開は開始の弱公平性が表す（根拠の節 5 A 1）。
7. **呼び出しの失敗。** 故障の期間だけ有効な手である。書き込みについては、「その時点で実行されたか否か」を非決定にし、そのあとの経過も非決定にする。再試行の類なら、決定 5 と同じに対象を読み直し、再試行の回数に数える（`roc.go:673`）。fail-closed の類なら、パスを終える（`roc.go:668-671`）。どちらの類になるかは、`ClassifyWriteError`（`roc.go:40-51`）が決める。モデルは両方の枝を持つ。実行された枝は、ストアを変える手である。etcd を背にした `Txn` が期限切れを返したあとに提案が遅れて適用されうるかは、[[0052]] の 1（`0052:20`）が述べる「呼び出し側が知る手段が無い」ことからの推論であり、`0052:20` が書いていることではない。この遅延適用は表さない。「メモリのストアには無く、etcd では起こりうる」と記録する。ESR への害は、版 v ≥ 1 なら [[0067]] の補題 (v) により有限と読むが、推論であり証明していない。
8. **クラッシュ。** pc と局所のスナップショットを捨てて空きに戻す。実行された書き込みは取り消されない。未実行の呼び出しは、再起動のあとにも実行されない（同期の `ObjectsBackend` に、クラッシュのあとに残る要求は無い。`core/wire` のクライアントをつなぐときの扱いは、その ADR が決める）。
9. **取り除くもの。** 袋、`deliverReqStep`、`dropReq`・`dupReq`・`reorderReq`。遅延は、読み取りと書き込みの間の他の手として残る。要求の重複は、外殻が盲目の再送をしないので外す。
10. **`inFlight` に触れる前提の書き換え（本 ADR が持つ）。** 次の表のとおり、`inFlight` に触れる箇所はすべて本 ADR が書き換える。`Esr.lean` の行は 2026-11-30 に開いた。

    | 場所 | 今 | 書き換え後 |
    | --- | --- | --- |
    | `Esr.lean:1371`・`:1381`（相手の手の枠条件） | 故障停止後、相手の手は `inFlight` を保つ | 相手の手は、この側の pc を保つ。強さは同じである |
    | `:1331`・`:1342`（`wlRoCStep`・`plRoCStep` の `inFlight = []`） | 送信中の要求が無い | 手ごと取り除く |
    | `:1393`（注釈）、`:1399`（`workloadGuaranteeStep`）、`:1413`（`workloadRelyStep`）、`:1419`（`placementRelyStep`） | `faultsStopped = true → inFlight = [] → …` | 下の「結果」の候補形。**未証明で、確定していない** |
    | `:1480`（`initState`）、`:1490`（`Init`） | `initState` は袋を空にし、`Init` は袋を縛らない | `Init` が両コントローラを空きに縛る。これは `Init` を強める |
    | `Spec`・`OpenWorkloadSpec`・`OpenPlacementSpec` の公平性 | `deliverReqStep` と RoC への弱公平性 | 各コントローラの、開始・読み取り・書き込みの実行への弱公平性。呼び出しの失敗は公平な手ではなく、故障のあいだだけの手である |

    順位の「送信中の要求の個数」の成分（`Proofs/Esr.lean:3183-3222`）は、コントローラごとの残りの呼び出しの数に置き換わる。

    **結果。`Rely`・`Guarantee` の前提の書き換え。** 上の表の `:1399`・`:1413`・`:1419` の `inFlight = []` は、故障停止のあとの手がストアを原子的に読むので、古さが停止後に残らないことを表していた。強化したモデルでは、古さがキャッシュを通って停止後も残る。置き換えの候補（推論、未証明）は、pc が持つスナップショットについての前提である。「そのスナップショットの、外から書かれる入力（[[0054]] の定義）が、書き込みの時点のストアと等しい」。この前提のもとで、`Guarantee` は、現在の入力から計算した書き込みだけを縛る。古いスナップショットからの書き込みは、有限の尾であり、環境の干渉として、開いた仕様では [[0056]] の予算に数える側に回る（数え方は [[0056]] が決める）。候補形の Lean での正確な形は、モデルを書くときに定める。それは保護された主張の変更であり、所有者のレビューが要る。

    **却下する形（反例あり）。** 「パスの開始時に `faultsStopped` が真だったことを pc の印に記録し、書き込みの手の前提を『その印が真』とする」は、`inFlight = []` の代わりにならない。反例は根拠の節 3 に貼る。故障中のクラッシュで workload 種別のキャッシュが generation 1・replicas 1 に巻き戻り、ストアは所望（generation 2・replicas 2）に一致している。故障停止のあとに始まったパスは、印が真のまま、一致したストアに対して unit `w-1` の Delete を実行する。`Guarantee` が偽になる。
11. **意味が変わる保護定理（ユーザーが適用し、所有者が確かめる）。** `spec/AGENTS.md` により、モデルの変更は主張の変更であり、所有者のレビューが要る。定理ごとに、前提が変わるのか結論が変わるのかを書く。
    - `workload_guarantee`（`Statements/Esr.lean:39`）：**結論** `WorkloadGuarantee` が変わる。仮定の `Init` も強まる。
    - `workload_core_esr`（`:44`）・`placement_core_esr`（`:58`）：**前提** `hRely`（`WorkloadRely`・`PlacementRely`）が変わる。仮定の開いた仕様の公平性も変わる。
    - `placement_guarantee`：結論 `PlacementGuarantee` は、今の定義が `inFlight` に触れないので、変わるかどうかは候補形を確かめるまで分からない。`Init` を仮定するので、`Init` の強化は受ける。
    - `two_layer_composed_core_esr`（`:69` の `always (WorkloadGuarantee cfg)` の連言ほか）：**結論**の連言 `WorkloadGuarantee` が変わる。仮定の `Spec` も変わる。
    - `spec_is_realizable`：仮定の `Spec`・`Init` が変わる。
    - 時相の一般定理 `temporal_wf1`・`temporal_leadsTo_nat_rank`・`temporal_core_composition` は変わらない。
12. **本 ADR が決めないこと。** キャッシュのモデル（[[0053]]）、版の表し方（[[0067]]）、核の契約（[[0054]]）、収束の証明（[[0055]]）、開いた仕様の予算の数え方（[[0056]]）、再投入の方針（[[0051]]、[[0069]]）、結果不明以外の誤りの類（[[0046]] 決定 2 (e)、[[0052]]）、外殻の変更そのもの。

## 根拠（調査結果・出典）

### 1. リポジトリの事実（2026-11-30 にファイルを開いて確かめた）

- 再試行は `CheckThen*` の `attempt` のループである。1 回目は呼び出し元の `initial`、2 回目からは対象を `Get` で読む（`roc.go:399-409`、`:455`、`:508`、`:562`、`:627`）。`initial` が空の `Apply` は 1 回目から `Get` する。再試行の上限は 5（`roc.go:27`）。上限に達すると `ErrConflictBudgetExhausted`（`handleWriteError`、`roc.go:673`）。呼び出しの失敗も、再試行の類ならこの回数に数える。
- 再試行は、対象だけを読み直し、核の入力のうち対象以外は、パスの最初の読み取りのまま使う。workload の `Apply`・`Prune` は、パス開始時の workload から作った `desiredUnitSpec` と比べる（`roc.go:743-748` 付近）。`Apply`・`Prune` の閉包は操作の種類を変えない（`:760-790`）。`Apply` の閉包は、対象が無ければ作成を返す（`:761-763`）。workload の `UpdateStatus` の閉包は核を回し直さず、世代の一致と status の一致だけを見る（`:815-828`）。placement は、ノード一覧 `candidates`（`:849-851`、パスの開始時に 1 回読む）を使って核を回し直す（`:879`、`:902`、`:925`）。
- placement のパスは、書き込みが適用されたときだけ基点を引き継ぐ（`:893`、`:916`、`:939`）。
- 外殻の `Runner` が再投入するのは `ErrConflictBudgetExhausted` のときだけである（`runner.go:262-272`、「Requeue on CAS budget exhaustion; fail-closed semantic errors do not spin.」）。
- 版つきの `Apply` で対象が無いときは `ErrForbidden`（`core/resource/envelope/envelope.go:114-115`、`cannot set revision on create`）（その後 [[0052]] 決定 2 の実装により `core/resource/objects.go:1093-1099, 1157-1163` で `envelope.ErrConflict` へ更新済み）。書き込みの呼び出しが不在を返したときは、`ClassifyWriteError` が fail-closed とし（`roc.go:40-51`）、パスは誤りで終わる。Delete だけが不在を済んだものとして扱う（`roc.go:659-661`）。再読込で対象が無いとき、`CheckThenPrune`・`CheckThenUpdateStatus` は更新なしの成功を返す（`roc.go:456-470`、`:508-525` 付近）。
- workload の `Delete` の閉包は、所有者の一致だけを確かめる（`roc.go:794-808`）。
- `Esr.lean`：`inFlight` に触れる箇所は、`:915`、`:1215-1222`、`:1240-1263`、`:1284-1306`、`:1309-1317`、`:1329-1347`、`:1371`、`:1381`、`:1399`、`:1413`、`:1419`、`:1480`。`Init` は `:1490`、`Spec` は `:1517-1527` 付近。placement の核は、同じ unit に 2 つの操作を出す（`plan.1 ++ statusActs`、`:862-873`）。

### 2. 先行研究（一次資料。ローカルに取得した論文の本文で確かめた）

- Anvil（OSDI '24、https://www.usenix.org/system/files/osdi24-sun-xudong.pdf ）。§2：「Note that the API enforces no more than one external request per step(), making the state-machine transition atomic with respect to cluster-state changes.」§4.3：「All the steps are atomic regarding how the cluster state advances (e.g., the API server only handles one request to update the cluster state in each step).」§4.3.1：Anvil は「an asynchronous network that delivers messages among components with no ordering guarantees」をモデルにする。§4.3.2：「After a crash, the controller loses its internal (in-memory) state and has to start over from the beginning of its reconciliation procedure.」と「request failures: any request sent by the controller can fail at any point due to network timeouts or the API server being busy.」§5.1.1：「any controller request for any previous version of the desired state will eventually leave the network.」
- Welder（SOSP '26、https://cathy-cai.page/pubs/welder26.pdf ）§4.2：「Our fairness assumption states that the RoC loop terminates, which enables liveness verification in version-based systems.」
- 採るもの：Anvil の、1 手に呼び出し 1 つで、応答を受けて次を計算する形。クラッシュで局所状態を捨てること。要求の失敗を故障とすること。Nayutar 独自の部分：外殻の複数操作の出力と、競合後は対象だけを読み直す規則に合わせること。キャッシュからの最初の読み取りとストアからの読み直しを分けること（Anvil も Welder も本文にキャッシュを持たないので、先行例は確認していない）。
- Anvil はネットワークの順序を保証しないものとして扱う（§4.3.1）。本 ADR はその振る舞いを外すので、環境の振る舞いが減り、ESR の主張は [[0039]] が約束したモデルの上の主張より弱くなる。これは語の言い換えではなく、内容の変更である。

### 3. 実行記録（印の反例は 2026-11-30 に本 ADR の側で再実行した。他の 3 件はレビューの scratch の記録で、本 ADR の側では再実行していない）

- **印の反例。** `cd spec && lake env lean MarkCx.lean`（リポジトリの外の scratch ファイル。終了コード 0）。構築する状態は次である。unit `w-0`・`w-1` がある。ストアの workload は generation 2・replicas 2 で、status は generation 2 に整えてあり、所望 `d`（generation 2・replicas 2）に一致している。故障は停止している（`faultsStopped = true`）。workload 種別のキャッシュは、故障中に generation 1・replicas 1 まで巻き戻っている（[[0053]] の同期が許す位置）。unit のキャッシュは最新である。このキャッシュから、故障停止のあとに始まったパスが読み、核を回す。出力：
  - `#eval (workloadRank dM sM, sM.workload.spec == dM.spec, sM.workload.generation == dM.generation)` → `(0, true, true)`（ストアは所望に一致している）
  - `#eval actsM.map (fun a => (reprStr a.kind, a.object.name, a.expectedRev))` → `[("Nayutar.Esr.ActionKind.delete", "w-1", 8), ("Nayutar.Esr.ActionKind.updateStatus", "w", 3)]`
  - `#eval sM'.map (fun s => (s.units.map (·.name), reprStr s.lastActor, s.faultsStopped))` → `some (["w-0"], "some (Nayutar.Esr.Actor.workload)", true)`
  - 定理 `store_matched : workloadMatched cfgM dM sM` が通った。ストアが所望に一致していることを述べる。
  - 定理 `mark_cx` が通った。述べることは、同じ状態で書き込みが成功し、`lastActor = some .workload`、`faultsStopped = true`、`workloadRank dM sM = 0` であり、`¬placementPreserved sM s'` である。
  - `#print axioms`：どちらも `propext`・`Classical.choice`・`Quot.sound` に加えて `native_decide` の公理を使う。`native_decide` はコンパイラを信頼する証明であり、通常の `decide` より信頼が弱い。実行した事実としては、この状態での反例の存在までである。
  - 決定 10 の却下の根拠はこれである。「停止後に始まったパスだから古さは無い」は、キャッシュが巻き戻りうるので成り立たない。
- `cd spec && lake env lean SelfConflict.lean`（リポジトリの外の scratch ファイル。placement の核が出す 2 操作を、元の版の前提のまま発行したときの比較）。終了コード 0、出力：`[("Nayutar.Esr.ActionKind.apply", 5), ("Nayutar.Esr.ActionKind.patchStatus", 5)]` と `[("Nayutar.Esr.ActionKind.apply", 5, true), ("Nayutar.Esr.ActionKind.patchStatus", 5, false)]`。1 つ目の `apply` は成功し、同じ版 5 を前提にした `patchStatus` は失敗する。これが決定 4 の連鎖の理由である。
- リポジトリの外の scratch の Go モジュールで `GOFLAGS=-mod=mod GOPROXY=off go test -count=1 -v -run TestReview ./...`。成功経路の試験（競合を一切注入せず、最初の `Apply` が成功した直後に workload の image を `v1` から `v2` に変えた）：`pass 1 err=<nil> images=map[w-0:v1 w-1:v1]`、次のパスで `pass 2 err=<nil> images=map[w-0:v2 w-1:v2]`。競合経路の試験（unit の `Apply` に競合を注入）：`pass 1 err=<nil> images=map[w-0:v1]`、`pass 2 err=<nil> images=map[w-0:v2]`。どちらのパスでも、古いテンプレートの書き込みは次のパスで直る。古い入力から書く形は、競合の経路だけでなく成功の経路にも在り、故障停止のあとに進行中だった出力の有限の尾である。
- 別のレビューの scratch の再実行：`lake env lean SfFifo.lean` は終了コード 0、`'SfFifo.result' depends on axioms: [propext, Classical.choice, Quot.sound]`。袋を先頭から配る系では、公平性を足しても workload が一度も勝たない実行列が残る（代替案 1）。
- 今の外殻を、キャッシュを使わずに実行した別のレビューの記録（今回は再実行していない）：`write Apply w-0 … rank 3 -> 0`、`write UpdateStatus currentUnits=0 … rank 0 -> 1`。

### 4. 全読み直しが要らない理由（コードを読んでの推論。未証明）

- 競合した CAS が別の成功した書き込みを意味することは、対象をストアから読み直したあとの失敗について成り立つ（[[0067]] の版の補題）。外殻は 2 回目から必ず対象を読む（上、1）。
- 古い入力から書く形（成功の経路にも在る）の尾は、再試行の上限 5 により有限である（1 操作あたり 6 回以下の実行）。外から書かれる入力のうち、キャッシュが追いついたあとに始まるパスで読むものは最新である（[[0053]]・[[0055]]）。上限が無ければ、収束の測度がこの尾を含む必要があり、[[0055]] の S1b の論法が循環する。
- spec の操作はオブジェクトごとに決まる（workload は対象と spec、placement は unit とノード）。このため、対象だけを読み直しても、最初の入力が現在のものである限り、回し直した操作は現在の入力から計算した操作になる。外殻どおりのモデルで ESR が偽になる実行列は、作れなかった。作れなかったことは、偽にならない証明ではない。
- 決定 6 でパスを終えても、開始の弱公平性でパスは再開する。続けた操作は、現在の入力から計算した操作か、有限の尾のどちらかである。

### 5. 差の一覧（この一覧が現在のものである）

**A. モデルと現在の Go 外殻の差。**

1. `Runner` の再投入と定期再同期（[[0051]] 決定 4 の `ResyncInterval` が `runner.go` に実装済み。モデルは開始の弱公平性で抽象化）。
2. `initial` が空の `Apply` は、書き込みの前に `Get` を 1 回出す。モデルは書き込みの手の中で版を比べる。
3. **依存入力の再読込（[[0051]] 決定 3）**: 現在の Go 外殻（`roc.go:1289-1328, 1473-1520, 1624-1643, 1700-1724`）は CAS/`K502` 再試行時に `freshWl`・`freshUnits`・`freshNodes` まで再読込して純粋核を回し直す。モデルは対象オブジェクトのみ再読込する（決定 5）。
4. **対象単位の fail-closed 継続実行と失敗理由の status 記録（[[0051]] 決定 4）**: 現在の Go 外殻（`roc.go:1338-1465, 1754-1827`）は 1 対象が fail-closed でも独立対象を継続実行し失敗理由を status へ記録する。モデルはパス全体を打ち切る。
5. **placement の `mutatedStatusOps` 引き継ぎ**: 現在の Go 外殻（`roc.go:1836`）は spec 変更時の status ops を引き継ぐが、モデルは純粋な `plRecomputeFrom` を用いる。
6. etcd の遅延適用はモデルに無い（決定 7）。版の算術は [[0067]] の既知の差を引き継ぐ。

**B. 解消済み項目（旧 §5 B の [[0052]] 項目）。**

1. [[0052]] 決定 2（版つき不在 `Apply`/`Prune` → `casConflict`）は Go 実装（`core/resource/objects.go:1093-1099, 1157-1163`）および本 ADR 決定 6 の双方で解消済み。
2. [[0052]] の結果不明 `K502` の全入口化も Go 実装済みであり、未実装差分リストから外す。

### 確かめていない範囲

- 強化したモデルは存在せず、証明も試験も無い。決定 10 の候補形で `Rely`・`Guarantee` が足りるか、候補形が反例を排除するかは、未証明である。
- 外殻どおりのモデルで ESR が成り立つこと（根拠の節 4）。
- etcd の挙動。etcd は起動していない。
- 上限の再試行と、再投入のあとの状態が、モデルの経路に含まれること。
- `ClassifyWriteError` が、どの誤りをどの類にするかの全体（モデルは両方の枝を持つので、依存しない）。

## 検討した代替案

- **袋を残して複数の未処理の要求を許し、配送に公平性を足す。** 最も一般的で、将来の並列なクライアントも覆う。しかし、外殻にこの形は無い。先頭から配る袋では、公平性を足しても負け続ける実行列が残る（根拠の節 3 の `SfFifo.lean`）。配送を任意の要素から選ぶ形は試していない。不採用。
- **CAS 競合のあとに、核の入力のすべてを読み直し、出力を捨てる（この ADR の最初の案）。** 外殻の閉包の差を気にしなくてよくなる。しかし、必要性が示せない（根拠の節 4）。今の外殻とも、[[0051]] 決定 3 の 2 つ目の箇条とも違う形をモデルにすることになる。不採用。
- **外殻を、1 操作ごとに読み直して計算し直す形に変える。** モデルの今の先頭のみの手と一致するが、読み取りの往復が増え、製品の振る舞いが変わる。[[0051]] の所有である。[[0051]] が将来この形を選ぶなら、本 ADR の残りを続ける規則は不要になり、その時点で本 ADR を置き換える。
- **モデルは先頭のみの発行のままで、残りの操作を定理の範囲の外と宣言する。** 変更が最小である。しかし、観測された順位が上がる経路を、定理が覆わない。範囲を狭めて見せる書き方になる。不採用。
- **`Rely`・`Guarantee` の `inFlight = []` を、「パスの開始時に `faultsStopped` が真だった」という pc の印に置き換える。** 変更が小さく、他のコントローラの未処理の書き込みが無いことの言い換えに見える。しかし、根拠の節 3 の反例（巻き戻ったキャッシュから、停止後に始まったパスが、一致したストアに Delete を実行する）で、`Guarantee` が偽になる。不採用。置き換えは、スナップショットの外から書かれる入力についての前提を候補とし、未証明のまま所有者に渡す。
- **応答まで含めた完全な非同期（Anvil の細かさ）。** 要求と応答を別の手にし、応答の欠落・遅れ・遅延適用を表せる。同期の `ObjectsBackend` と clustersim が作れない状態を足し、状態と証明が増える。`core/wire` を外殻につなぐときに、遅延適用の手を足す形で戻せる。今は採らない。Anvil の 1 手 1 呼び出しは採る。

## 影響とトレードオフ

- **得るもの**
  - モデルの 1 手が外殻の 1 回のバックエンド呼び出しになり（Anvil の `step()` と同じ形）、clustersim のイベントと読み取り・書き込みで対応する。差は根拠の節 5 に挙げた。
  - 競合後の規則が、今の外殻に一致する。自己競合が無くなり、[[0057]] の証人は、他のコントローラの書き込みに負ける形に限られる。
  - 開始のガードと公平性が明示され、[[0055]] の進捗の論法が依る前提が、1 か所に置かれる。再試行の上限 5 が、古い入力からの書き込みの尾を有限にする前提として明示される。
- **失うもの**
  - 環境の振る舞いが減るので、[[0039]] が約束したモデルの上の ESR より弱い主張になる。accepted [[0039]] の 38 行「欠落・遅延・重複・順序逆転を許すインフライト要求バッグ。」と、40 行の仮定 (ii)「任意有限回のクラッシュ・欠落の後に故障が止む」の「欠落」と、(iii)「ネットワーク配送・watch 再同期・コントローラ行動・RoC 進捗の弱公平性」の配送を、本 ADR は狭める。proposed [[0046]] の 61 行「発行した要求をそのまま送信中の袋に積む」も狭める。`depends-on` で狭める形は、[[0046]] が [[0039]] を訂正した前例に従う。ルートの `AGENTS.md` は `supersedes` / `retracts` を定める。どちらが正しいかは所有者が決める。参考の事実：写しの上で `supersedes: ["0039"]` を足すと `docdag validate` は 7 つの文書で `stale_target` になった。
  - 手の数が増える。読み取りが種別ごとの手になり、証明の場合分けが増える。`Proofs/Esr.lean` の収束の骨格は書き直しになる。
  - `Guarantee` は現在の入力から計算した書き込みだけを縛る形になるので、古いスナップショットからの書き込みの有限の尾は、開いた仕様では環境の干渉として [[0056]] の予算に数える側に回る。
  - モデルは対象のみ読み直し・パス単位打ち切りに留め、[[0051]] 決定 3・4（依存入力の再読込・対象単位の fail-closed 継続実行）を実装した現在の Go 外殻とは意図的な差を持つ（根拠の節 5 A）。
- **引き受けるリスク**
  - 遅延適用を置かないことで、etcd を背にした外殻に特有の振る舞いが、モデルの外に出る。予測であり証明していない。戻す条件は、実ストアでの外殻の実行を検証する ADR が起票されたとき。
  - 決定 10 の候補形が、`Rely`・`Guarantee` を放電するのに足りない、または偽である可能性（最初の形は偽だった）。
  - 開始の弱公平性が今の `Runner` より強いので、モデルで成り立つ ESR が、再同期の無い今の外殻にはそのまま当てはまらない。
  - 種別ごとの読み取りを別の手にすると、複数のストア位置から作るスナップショットも証明の対象になる。
- **今後の検証ゲート**
  - 判定に使う基準（オラクル）：モデルの 1 手と外殻の 1 呼び出しの 1 対 1 の対応と、`go test ./core/sim/clustersim/...`（[[0062]] の対応表のあと）。ユーザーがモデルを書き換えたあとの `(cd spec && lake build)`、`lake comparator`、`go test -tags drt ./core/drt/...`。根拠の節 3 の `MarkCx.lean` と同じ状態が、書き換え後のモデルで `Guarantee` を破らないこと。
  - 撤退の条件：モデルが外殻の振る舞いを 1 つでも覆えないと反例で示されたとき。そのときは、「定理は外殻について何も言わない」と [[0046]] の表に書き足す ADR を起票する。

## 関連ADR

- [[0039]]：accepted。上記の 38 行・40 行の文を、本 ADR が内容として狭める。
- [[0046]]：proposed。決定 3 の「発行した要求をそのまま送信中の袋に積む」を狭め、決定 2 (a) を、競合後の規則を定めて満たす。
- [[0051]]：proposed。決定 3 の 2 つ目の箇条に従う。最初の文との差は記録した。
- [[0052]]：proposed。結果不明の入口の範囲と、不在の対象の扱い（根拠の節）。
- [[0053]]（キャッシュと最初の読み取り）、[[0067]]（版）：前提にする。
- [[0054]]（核の契約。外から書かれる入力の定義）、[[0055]]（収束の証明）、[[0056]]（開いた仕様の予算）、[[0057]]（非空性の証人）、[[0062]]（clustersim のイベントの粒度）、[[0066]]（ランクの監視）、[[0069]]（再投入）：本 ADR を前提にするか、関わる兄弟。
