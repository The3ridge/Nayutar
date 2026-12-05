---
title: ESR 仕様が空虚でない証拠を、機械閉包の形の検査と、実 CAS 競合を含む非 stutter の証人の両方とする
status: accepted
date: 2026-11-30
depends-on: ["0017", "0039", "0042", "0046", "0053", "0067", "0072"]
---

# 0057: ESR 仕様が空虚でない証拠を、機械閉包の形の検査と、実 CAS 競合を含む非 stutter の証人の両方とする

## コンテキスト

[[0039]] 決定 3 は、`spec_is_realizable : ∃ tr, Spec tr` を保護定理に入れ、空虚な真を排除すると述べた。[[0046]] 根拠 3 は、この定理の証人が定数の実行列 `fun _ => initState cfg` であることを示した。レプリカ 0・故障停止済みで、すべての段が stutter であり、7 つの弱公平性はどれも「手が無効」で満たしている（`spec/Nayutar/Proofs/Esr.lean:3690-3731`）。仮定どうしが矛盾しないことは言えるが、仕事のある目標で ESR が空虚でないことは言えない。[[0046]] 決定 2(c) は、強い主張を名乗る最低条件として、レプリカ 1 以上・ストアを変えるコントローラの手が 1 回以上・`□ workloadDesiredStable cfg d` の成立を挙げた。

[[0046]] 決定 2(a) の強化は `Spec` に仮定を足す。再試行の進捗に要る公平性、環境の干渉の予算（[[0056]]）、キャッシュの条件（[[0053]]）、要求の規律（[[0072]]）である。仮定が増えるほど、「実行列が 1 本ある」という確認は弱くなる。1 本の証人は、足した仮定が「到達できる有限の振る舞い」の一部を黙って禁じていないことを示せない。もう 1 つの穴は、証人が conflict や retry の遷移を一度も通らなくてもよいことである。しかも、これを塞ぐつもりで書いた条件（競合のあとの再読込にもとづく再試行の成功）は、今のモデルでもすでに満たせた（根拠 2）。さらに、競合がコントローラ 1 つの自分の書き込みどうしの衝突でも満たせる形では、コントローラ間の競合を通ったことの証拠にならない（[[0072]] が 1 つのパスの中の自己競合を無くす前の形。根拠 2）。したがって、この穴は条件の書き方で初めて塞がる。

制約は次のとおり。[[0039]]・[[0046]] の既存の行は書き換えない。[[0046]] は proposed だが、本 ADR は [[0046]] を編集せず、食い違う点を決定 4 に書く。モデルと主張はユーザーの所有であり（`spec/AGENTS.md`、[[0042]]）、エージェントは証明・DRT・Go だけを書く。Go の実装は証明しない（[[0003]]）ので、実装の存在を非空虚性の論拠にできない。公理は `propext`・`Quot.sound`・`Classical.choice` の 3 つに限り、Mathlib は使わない（`spec/lakefile.toml` の外部依存は `kisage` のみ）。

## 決定

**ESR 仕様の非空虚性の基準を、(i) 仕様が機械閉包であることの証明（形の検査）と、(ii) 強化したモデルで、仕事のある目標について実 CAS 競合を通り収束する非 stutter の証人 1 本の存在の、両方が揃うことと定める。`∃ tr, Spec tr` だけでは基準を満たさない。**

以下の 1〜6 は、この 1 つの決定の仕組み・条件・境界である。

1. **基準は書かれたとおりの仕様に適用する。** `Spec` の書き換えは要らない。閉じた `Spec` と開いた 2 つの仕様（`OpenWorkloadSpec`・`OpenPlacementSpec`）は、現在の形のまま対象とする。
   - 機械閉包の補題が扱う形は `Init ∧ □Next ∧`（`Next` の部分アクションへの弱公平性の有限個の連言）である。独立した時相式（現行の `eventually (always (liftState (fun s => s.faultsStopped = true)))`、`Esr.lean:1500,1510,1520`）がこの形の外にあるときは、補題の形の式と同じ実行列の集合を表すことを示す。同値性は決定 2 の補題で与える。
   - 故障停止の手 `stopFaults`（`Esr.lean:1235`、`faultStep` の 1 構成子）は、`faultStep`・`Next` を変えずに、別の関係 `stopFaultsStep` として定義する。その後続状態は、`Next` の `stopFaults` が作る後続と**ちょうど同じ**にする：`stopFaultsStep s s' := s.faultsStopped = false ∧ s' = { s with faultsStopped := true, lastActor := some .external, lastRequest := none }`（`Esr.lean:1235-1236` は 3 項目を書く）。`faultsStopped` だけを書く短い形は、`Next` の部分アクションにならない（根拠 2 の実行結果）。「`stopFaultsStep s s' → Next cfg s s'`」は、Lean で証明する義務であり、定義の読みで済ませない。部分アクションは `Next` の選言項である必要がなく、その手が成り立てば `Next` が成り立てばよい（Lamport の脚注 8、根拠 1）。構成子を `Next` の選言へ切り出す案は採らない。`rcases … (hStut | hFault | hDel)` の 9 か所と `cases hFault` の 9 か所が壊れる（根拠 2）。
2. **機械閉包の補題を一般の形で 1 回証明し、3 つの仕様に具体化する。** `Temporal.lean` の語彙（`enabled`・`weakFairness`・`always`）だけで述べるので、`Temporal.lean` の変更は要らない。主張は `Statements/Esr.lean` に、証明は `Proofs/Esr.lean` に置く。
   - 一般の補題：`Next` が反射的で、公平な手 `A i`（`i < k`）がすべて `Next` の部分アクションのとき、`Init` から始まる `Next` の有限の経路はすべて、`□Next` と各 `A i` への弱公平性を満たす無限の実行列へ延ばせる。`k = 0` では公平な手が無く、stutter で延ばせる。
   - 証明の方針：延長の部分を、手のラウンドロビンの走査で作る。`m` 番目の段で `A (m % k)`（`m % k < k` をガードに持つ）が有効なら、`Classical.choose` で選んだ後続へ進み、無効なら stutter する。
   - 閉じた `Spec` の具体化は、公平な手を 8 つ（現行の 7 つの弱公平性に `stopFaultsStep` を足したもの）とし、`◇□ faultsStopped` と `WF(stopFaultsStep)` が `□Next` のもとで同じ実行列の集合を表すこと（`spec_iff_specWF`）を示す。これには、`Next` の各手が `faultsStopped = true` を保つ補題が要る。開いた 2 つの仕様にも同じ同値の補題が要る（`open_workload_spec_iff`・`open_placement_spec_iff`）。開いた仕様も独立した `◇□ faultsStopped` を持ち（`Esr.lean:1500,1510`）、`stopFaults` は `commonStep` 経由で `OpenNext` に入り、環境の手 `wlPeerEnvStep`・`plPeerEnvStep` は停止後に `faultsStopped` を保つ（`Esr.lean:1365-1371,1374-1380`）ので、閉じた版と同じ論法で示せる見込みである（予測。Lean では確かめていない）。
   - 開いた 2 つの仕様の具体化は、ESR の実際の前提である `OpenWorkloadSpec ∧ □WorkloadRely`（`OpenPlacementSpec ∧ □PlacementRely`。`Statements/Esr.lean:43-44,57-58` のとおり Rely は仕様と別の仮定）を対象にする。形は今の開いた仕様のままの `Init ∧ □(OpenNext ∧ RelyStep) ∧ WF…` で、必要な条件は 1 つだけである：公平な手のそれぞれが `OpenNext ∧ RelyStep` に含まれること（公平な手が `RelyStep` を破るなら、前提が機械閉包でなくなる）。`RelyStep`（`workloadRelyStep`・`placementRelyStep`、`Esr.lean:1412-1420`）の書き換え、特に `inFlight = []` を前提に持つ部分（[[0072]] が袋を無くすので成り立たなくなる。置き換え先は、保持するスナップショットの外から書かれる入力がその書き込みの時点のストアに等しい、というスナップショットへの前提の候補であり、推論で未証明）は [[0072]] の持ち分であり、本 ADR は書き換えない。
   - [[0056]] は、環境の予算を、環境の手だけに付くガードとして状態に持つ決定を取る。相手コントローラの手は公平ではない。本 ADR が要る条件は上の包含だけである。この包含を、予算を持つ形でも抽象系で機械閉包になることを確かめた（根拠 2）。
3. **証人の定理 `esr_spec_witness` を 1 本保護する。** 強化したモデルで、`∃ d ns tr`、`Spec cfg tr` と、次のすべてを満たす。前提に `□ nodesStable ns` を含む（`placementMatched` は `ns` を取る。合成 ESR の前提は `□(workloadDesiredStable ∧ nodesStable ns)`、`Statements/Esr.lean:72-74`）。
   - (a) [[0046]] 決定 2(c) の 3 条件：`1 ≤ d.spec.replicas`、ストアを変えるコントローラの手が 1 回以上、`□ workloadDesiredStable cfg d` と `□ nodesStable ns` の成立。
   - (b) 実 CAS 競合のあとの再試行。次のすべてを満たす。
     - 負けた書き込みの要求は、`faultsStopped = true` の状態で、コントローラが**キャッシュ**を読んで（読み取り）計算した出力の一部であること。
     - その読み取りの時点で、そのキャッシュの位置が、ストアの `rev` より**小さい**こと（古いキャッシュからの要求であること。[[0053]] の遅れを通る遷移を検査するため）。
     - 競合は、**他方のコントローラ**の成功した書き込みが版を進めたために、書き込みの実行が版の不一致で拒否されることをいう。同じコントローラの自分の書き込みどうしの衝突は数えない。[[0072]] は、成功した書き込みのあとの同じオブジェクトへの次の操作を、書き込みが返したオブジェクトから計算し直す（Go の外殻と同じ。`roc.go:867,893-895,916-918`）ので、1 つのパスの中では自己競合は起きない。しかしパスをまたぐと起きる。遅れたキャッシュから始まるパスは、自分の前のパスの書き込みより古い版を持ち、自分の書き込みと競合するからである。したがって「他方のコントローラ」の条件は、なくなった形への備えではなく、証人の要件として効いている。この文言が無いと、旧版の [[0072]] では、コントローラ 1 つの自己競合だけで (b) が満たせた（根拠 2）。
     - そのあとに成功する再試行は、負けたコントローラが対象オブジェクトをストアから読み直す手（読み取り）と、**別の段**の書き込みの実行（成功）からなること。[[0072]] は、競合のあとに対象だけを読み直し、同じ種類の操作を計算し直して書く。
     - 手の名前は、強化後のモデルの 開始・読み取り・書き込みの実行・呼び出しの失敗 を使う。要求だけを出す手も、要求の袋も、配送の手も、そのモデルには無い。
   - 証人が区別するものと区別しないもの。機械閉包の補題と、停止後に前提が不変であることがあれば、`esr_spec_witness` は「前提を保つ有限の経路が 1 本ある」ことに帰着する（(c) は合成 ESR から出る）。したがって、証人が検査するのは**安全性の部分**（遷移と前提）だけで、公平性の部分（7 つないし 8 つの弱公平性が足す禁止）は検査しない。公平性の部分の空虚は、機械閉包の補題（形の検査）が受け持つ。
   - (c) `◇□(workloadMatched cfg d ∧ placementMatched ns)`。初めは不一致なので `□` ではなく `◇□` である。(a) と合成 ESR（`two_layer_composed_core_esr`）から導けるので、証人の独立な負担ではなく、(a)(b) の証人が合成 ESR の前提を満たすことの確認として働く。
   - 述語（負けた要求の由来、キャッシュの位置、読み取りの手、書き込みの実行、競合）は、[[0053]]・[[0067]]・[[0072]] を適用した強化後のモデルで定義する。**証人は、そのモデルができるまで述べられない。** 強化の前に述べると (b) は空洞化する（根拠 2）。
4. **`spec_is_realizable` は現行の形のまま残し、`esr_spec_witness` を別の定理として足す。** `spec_is_realizable` は無矛盾性の事実としては有効で、機械閉包は `Init` が充足できないと空虚に成り立つので、`Init` の充足を示すこの定理を残す理由はさらに強い。[[0046]] の次の 2 行を狭める。:68「レプリカ 1 以上の初期状態を、非空性の証拠として定義する。」は、本 ADR では初期状態ではなく `∃ d ns tr` の証人になる。:72「`spec_is_realizable` を、(c) の 3 条件を結論に含む形に強める。」とは、`spec_is_realizable` を現行の形のまま残す点で異なる。狭め方は、[[0046]] が受理済みの [[0039]] を `depends-on` で訂正した前例に従う。ルートの `AGENTS.md` は `supersedes`・`retracts` を定めており、どちらの形が正しいかはオーナーが決める。したがって、**[[0046]] は受理される前に修正すべきである**（決定 3 のその項を、本 ADR の `esr_spec_witness` に合わせる。[[0046]] は proposed で編集できるが、本 ADR は編集しない。受理後は不変なので、順序を誤ると [[0046]] の文面が本 ADR と矛盾したまま残る）。
5. **強公平性は範囲外とする。** 補題は弱公平性だけを扱う。強公平性を採る場合は、本 ADR を `supersedes` する新しい ADR が補題と証人を決め直す。ラウンドロビンの走査は強公平性を与えない（根拠 2 の `round_robin_not_sf`）。[[0055]] は強公平性の代替を持たない。
6. **作業の順序と適用の分担。**
   1. 今すぐ足せるもの：`stopFaultsStep` の定義（`Esr.lean`）、一般の補題と 3 つの具体化と `spec_iff_specWF` の主張（`Statements/Esr.lean`）、`comparator.json` への登録を、ユーザーが適用する。エージェントは `Proofs/Esr.lean` に証明を書く。今の `Spec` は書き換えなしで機械閉包である（根拠 2）。
   2. 強化後：オーナーが [[0053]]・[[0067]]・[[0072]] のモデル変更を適用したあと、機械閉包の具体化を新しい `Next` と公平な手の一覧（[[0053]] の同期 4 つ、[[0072]] の開始、`RelyStep` の書き換え後の包含）に合わせて再証明する（部分アクションであることの個別の証明が主で、一般の補題は変わらない）。
   3. 強化後：証人 `esr_spec_witness` の主張をユーザーが加え、エージェントが証人の実行列を構成する。

   主張の形（名前は仮）：`temporal_machine_closure`（一般の補題。`hRefl : ∀ s, Next s s`、`hSub : ∀ i, i < k → ∀ s s', A i s s' → Next s s'`、有限の経路 `p`、`Init (p 0)`、`hPath : ∀ j, j < n → Next (p j) (p (j+1))` から、`p` を接頭辞とし `Init (tr 0) ∧ □Next ∧ ∀ i < k, WF (A i)` を満たす `tr` の存在）、`spec_machine_closed`・`open_workload_spec_machine_closed`・`open_placement_spec_machine_closed`、`spec_iff_specWF`、開いた 2 つの仕様の同値の補題 `open_workload_spec_iff`・`open_placement_spec_iff`、`stopFaultsStep` が `Next` の部分アクションであることの補題、`esr_spec_witness`。
7. **本 ADR が決めないこと。** キャッシュの不変条件（[[0053]]）、古い入力に対する調整核の単調性（[[0054]]）、閉じた系の収束の証明（[[0055]]）、開いた仕様の干渉の予算（[[0056]]）、ストア全体の版（[[0067]]）、要求の規律（[[0072]]）。`clustersim` 側の「ときどき起きる」競合の網羅は後続の ADR に残す。

## 根拠（調査結果・出典）

### 1. 一次資料

- Lamport, *Specifying Systems*, §8.9.2 Machine Closure（`https://research.microsoft.com/users/lamport/tla/book-21-07-04.pdf`、2026-11-30 に取得して全文検索した）。
  - 定義：「If S is a safety property, then we define the pair of formulas S, L to be machine closed iff every finite behavior that satisfies S can be extended to an infinite behavior that satisfies S ∧ L.」有限の振る舞いは、末尾に無限個の stutter を足したものが S を満たすものと定義されている。決定 2 の補題の `Next` の反射性（`hRefl`）に対応する。
  - 十分条件：「Specification (8.39) is guaranteed to be machine closed if Liveness is the conjunction of weak and/or strong fairness properties for subactions of Next.」脚注 8 は、有限または可算無限個の `WF`・`SF` の連言で、各手が `Next` の部分アクションのときだと限定する。
  - 反例：式 (8.40) は「(x > 99) ∧ (x′ = x − 1) is not a subaction」なので機械閉包でない。
- Hawblitzel ほか, *IronFleet*, SOSP '15, §4.2（`https://www.microsoft.com/en-us/research/wp-content/uploads/2015/10/ironfleet.pdf`、同日に取得）。「Our approach deviates from Lamport's standard fairness formulas, which means it can admit specifications that are not machine closed. … machine closure is no concern in IronFleet: the existence of an implementation that meets a fairness property is itself proof that the property does not prevent implementation!」IronFleet は、機械閉包の懸念を実装の存在で退ける。
- Sun ほか, *Anvil*, OSDI '24（`https://www.usenix.org/system/files/osdi24-sun-xudong.pdf`、同日に取得した全文）。故障停止の仮定：「we add a “disable-fault” action for each type of fault to the compound state machine. We then add the weak fairness assumption to disable-fault actions.」決定 1 の `WF(stopFaultsStep)` は、この disable-fault の手への弱公平性と同じ形である。Anvil が書いているのは故障の種類ごとの disable-fault の手であり、本 ADR の `stopFaultsStep` は故障全体を止める 1 つの手である点は Nayutar 側の選択である。ほかのコントローラの更新についても、Anvil は「we add to our model an action (with weak fairness) that disables the built-in StatefulSet controller’s updates」と書く。Anvil が機械閉包に言及しているかは、全文検索で見つけていない。
- Cai ほか, *Welder*, SOSP '26（`https://cathy-cai.page/pubs/welder26.pdf`、同日に取得した全文）。RoC の終了は部分アクションへの公平性ではなく、ループの終了そのものへの仮定である：「Our fairness assumption states that the RoC loop terminates, which enables liveness verification in version-based systems.」また PodMonkey は「the PodMonkey action can happen an arbitrary number of times but eventually stops」である。したがって、Lamport の十分条件（部分アクションへの WF）に当てはまるのは Anvil の disable-fault の手であり、Welder の RoC の終了は当てはまらない（Welder の仮定の TLA+ での形は、論文の文面から確定できていない）。
- Abadi と Lamport による機械閉包の原典は開いていない（未確認）。LeanLTL・Lentil・Leslie に実現可能性の証人があるかは、README と論文の要約の範囲で見つからなかっただけである（網羅は保証しない）。

### 2. リポジトリの事実（2026-11-30 に確認した）

- `spec/Nayutar/Temporal.lean` は 411 行で、`Trace := Nat → S`（`:4`）、`enabled a s := ∃ s', a s s'`（`:22-23`）、`weakFairness a := □◇¬enabled ∨ □◇a`（`:42-45`）を定める。強公平性の定義と、実行列を延ばす補題は無い（`grep -c "strong\|Strong"` が `Temporal.lean` と `Esr.lean` で 0）。`Classical.byContradiction` はすでに使われている（`:48,155,307`）。Mathlib は使っていない。
- `Spec`（`Esr.lean:1517-1527`）の連言は、Init、`□Next`、`eventually (always (liftState (fun s => s.faultsStopped = true)))`（`:1520`、独立した時相式）、7 つの弱公平性（`deliverReqStep`・`wlRestartStep`・`plRestartStep`・`wlWatchSyncStep`・`plWatchSyncStep`・`wlRoCStep`・`plRoCStep`）である。`OpenWorkloadSpec`（`:1497-1504`）・`OpenPlacementSpec`（`:1507-1514`）も同じ形で `◇□ faultsStopped` を持つ。公平な 7 つの手は、すべて `Next` の部分アクションである。`Next` は 3 つの選言（`:1349-1363`）で、`stutterStep s s' := s' = s`（`:1206`）が `commonStep` に含まれるので `Next cfg s s` が成り立つ。
- 故障（クラッシュ・要求の落とし・重複・並べ替え・目標の変更 `mutateDesired`）はどれも前提に `faultsStopped = false` を持つ（`:1211-1236`）。ESR の前提 `□ workloadDesiredStable cfg d` は `Spec` の連言ではなく、定理の主張の中の `leadsTo` の前件である（`Statements/Esr.lean:45` と、合成 ESR の `:72-74`）。
- `◇□ faultsStopped` を `Spec` の仮定として使う証明は、`Proofs/Esr.lean:3142,3374,3651` の `hFaultsEv` の 3 か所である。
- `spec_is_realizable` の主張は `Statements/Esr.lean:80-82`、証明は `Proofs/Esr.lean:3679-3731`、登録は `spec/comparator.json:101`（9 定理の登録は `:93-101`）である。
- 構成子を `Next` の選言へ切り出した場合の影響の数え方：`Proofs/Esr.lean` で `grep -c "rcases.*hStut"` は 9（`rcases hNext/hN with (hStut | hFault | hDel) | …`）、`grep -c "cases hFault"` は 11 だった。11 のうち 2 は `cases hFaults.symm.trans …`（`:1783,1790`。別の手の場合分けで、`hFault` ではない）で、`cases hFault <;> …` の場合分けは 9 か所である。構造に触れる箇所は 9 + 9 である。
- **現行モデルの CAS 競合と、(b) が空洞になる事実。** 現行モデルの `wlCASConflictStep`・`plCASConflictStep` は回数を数えるだけで、再読込も再試行の手も無い（[[0046]] 根拠 1）。ところが、`wlRoCStep`（`Esr.lean:1329-1336`）は、故障停止後（`faultsStopped = true`）に、ストアを読み直して `reconcileWorkload` を再評価し、出力の先頭のアクションをその場で適用する 1 手である。これを使うと、現行モデルで次の列が成り立つ。replicas 1・余剰の `web-1`・目標不変の状態で、(1) placement が `apply web-1 @1`、workload が `delete web-1 @1` を送信中の袋に積み、(2) `stopFaults` のあと、配送で placement の書き込みが成功し（`some [("web-0", 1, false), ("web-1", 2, true)]`）、(3) workload の delete の配送が版の不一致で拒否され（競合を示す値 `true`）、(4) `wlRoCStep` が読み直して `delete web-1 @2` を出し、成功する（`some (true, some ["web-0"])`）。実行：リポジトリの外の scratch の Lean ファイルを `cd spec && lake env lean <ファイル>` で検査した（`sorry` 無し、終了コード 0）。今日の出力の抜粋：

  ```
  some [("web-0", 1, false), ("web-1", 2, true)]
  some "[... delete web-1 @2, ... updateStatus web @1]"
  some (true, some ["web-0"])
  ```

  つまり、競合とそのあとの再読込にもとづく再試行は、強化の前でも述べられた（現行の語彙では 袋・配送 を使う。強化後のモデルには無い）。決定 3(b) は、負けた要求の由来と、読み直しと書き込みが別の手であることを要求して、これを塞ぐ。
- **旧版の [[0072]] のもとで自己競合だけで (b) が満たせたこと。** 旧版の [[0072]] は、成功した書き込みのあとの同じオブジェクトへの次の操作を、読み直しも計算し直しもせずに書いたので、placement の `[apply, patchStatus]` は毎回、自分の最初の書き込みと競合した。リポジトリの外の scratch の Lean ファイルを今日 `lake env lean` で実行すると、2 操作の出力の 154 件すべてで 2 つ目が自分の 1 つ目のあとに失敗し（`two-action outputs: 2nd ok=0 2nd fails after own 1st=154`）、別の scratch ファイルの出力は `[(apply, 5, true), (patchStatus, 5, false)]`で、各要素の 3 番目の値は書き込みが成功したかを示し、1 つ目（apply）は成功、同じ版 5 を期待する 2 つ目（patchStatus）は失敗した。Go の外殻は書き込みが返したオブジェクトを引き継ぐ（`roc.go:867,893-895,916-918`、計算し直しは `:879,902,925`）ので自己競合は 0 件である。[[0072]] がこの引き継ぎをモデルに取り入れる（これは [[0072]] の決定であり、本 ADR の (b) はそれを前提に書いた）。本 ADR は、その決定が無い場合に備えて、(b) の競合の相手を「他方のコントローラ」と明示した。
- **`stopFaultsStep` の形の検査。** 例示した短い形は `Next` の部分アクションでない。リポジトリの外の scratch の Lean ファイルで、`next_stop_label`（`faultsStopped` を false から true に変える `Next` の手は、後続の `lastActor` が必ず `some .external` になる）と `stopForm0057_not_subaction`（`s.faultsStopped = false ∧ s' = { s with faultsStopped := true }` を満たすが `Next cfg0 s s'` でない対 `s s'` が存在する。`Init` は `lastActor = none` を要求するので、停止前から始まるすべての実行列の初期状態で、この短い形は外れる）を証明した。今日の実行：`cd spec && lake env lean <stopform.lean>` は終了コード 0、出力は `'Review2_0057.stopForm0057_not_subaction' depends on axioms: [propext, Classical.choice, Quot.sound]`。
- **機械閉包の補題が構成上真であることの確認**（`lake env lean` による。いずれも `sorry` 無し、`#print axioms` は `[propext, Classical.choice, Quot.sound]` だけ）：
  - 今日、これらの scratch ファイル（`mc_full`・`model`・`combined`・`scenario`）を `cd spec && lake env lean` で再実行した。すべて終了コード 0 で、`#print axioms` は 3 公理だけだった（`'Review0057.temporal_machine_closure'`・`'Review0057.round_robin_not_sf'`・`'Review0057.round_robin_wf_B0'`・`'Review0057M.next_keeps_faultsStopped'`・`'Review0057M.spec_iff_specWF'`・`'Review0057C.current_spec_machine_closed'` のそれぞれが `[propext, Classical.choice, Quot.sound]`）。
  - 一般の補題 `temporal_machine_closure`：決定 6 の形どおり（有限の接頭辞つき、`hSub` は `i < k` に限る、ガード `m % k < k` で `k = 0` を含む）に証明できた。同じファイルの `example` で、一度も有効にならない「競合」の手を持つ系でも補題の前提を満たし、閉包が成り立つ。
  - 現行の `Spec` の機械閉包 `current_spec_machine_closed`：`Spec` を書き換えず、8 つの公平な手の部分アクション性（`Next cfg s s'`）から示せた。
  - `next_keeps_faultsStopped`（`Next` の各手が `faultsStopped = true` を保つ）と `spec_iff_specWF`（`□Next` のもとで `◇□ faultsStopped` と `WF(stopFaultsStep)` が同じ実行列の集合）：どちらも証明できた。部品は `Proofs/Esr.lean:1938,1990,2031` の private の補題で、scratch ではそれらの写しを使った。
  - `round_robin_not_sf` と `round_robin_wf_B0`：3 つの手のラウンドロビンで、`A0` は無限回有効なのに一度も起きず、強公平性が偽、弱公平性は真である。ラウンドロビンの走査は強公平性を与えない。
- [[0046]] 根拠 3 の `#eval`：`replicas := 2`・退避可能なノード 1 つの状態から RoC を貪欲に回すと、7 手で workload と placement の順位が 0 になり、どちらの RoC も無効な不動点に着いた。現行モデルに仕事のある収束する実行が存在することの非形式な参考である。証明ではなく、強化後のモデルでの結果でもない。
- **予算つきの開いた仕様の機械閉包。** 開いた仕様の機械閉包は、環境の予算を持つ抽象系で、各公平な手が `OpenNext ∧ RelyStep` に含まれることだけを条件に確かめた（`v2_rely_machine_closed`、抽象系だけ。今日、リポジトリの外の scratch ファイルを `lake env lean` で再実行し、終了コード 0、公理は `[propext, Classical.choice, Quot.sound]`）。実際の `Esr.lean` の開いた仕様では確かめていない。
- 上の補題は、リポジトリの外の scratch ファイルで試した。リポジトリの保護された `Esr.lean`・`Proofs/Esr.lean` は読むだけで、変えていない。

### 3. 予測・意見・規模

- 機械閉包は形の検査であり、それだけでは何も区別しない（意見、根拠 2 の実測に基づく）。`Init ∧ □Next ∧ WF(部分アクション)` は、公平な手が一度も有効にならなくても構成上閉じる。仮定を「ガード」の形で足せば、有限の振る舞いは定義上禁じられる。機械閉包が防ぐのは、活性の連言が安全性を黙って足すことだけである。区別に効く証拠は証人であり、証人は強化後のモデルでしか述べられない。ただし、証人が区別するのは安全性の部分（遷移と前提）だけで、公平性の部分は区別しない（決定 3）。
- 補題の全体の規模は、中核の約 65 行の試作を超える。有限の接頭辞の継ぎ足し、`Init` の保存、3 つの仕様への具体化、`spec_iff_specWF` を含めると、数百行になる見込み（意見）。主な危険は、継ぎ足した実行列の `suffix`（`Temporal.lean:10-11`）の添字の計算と、`Classical.choose` を含む `dite` の書き換えである。
- 強化後のモデルの公平な手の一覧は [[0053]]（4 つの同期の手）・[[0072]]（コントローラごとの開始の手と、読み取り・書き込みの実行・呼び出しの失敗の手。呼び出しの失敗はコントローラ自身の故障に似た手で、公平な手ではない）で変わる。補題は一般の形なので、再証明は各手が `Next` の部分アクションであることの確認が主である（予測）。

### 確かめていない範囲

- 決定 3 の証人が強化後のモデルで作れること。強化後のモデルは存在しない。証人を有限の経路と機械閉包から作る道（競合と再試行と収束までを有限の経路で組み、機械閉包で無限に延ばす）は考えられるが、延長部分が `□ workloadDesiredStable cfg d` と `□ nodesStable ns` を保つことの証明が要る（予測）。
- 実際の `Esr.lean` の開いた 2 つの仕様の機械閉包と同値の補題（`RelyStep` を含む形）。スクラッチでは閉じた `Spec` と、予算つきの抽象系だけで確かめた。
- [[0056]] の予算つきの開いた仕様が、決定 2 の条件（公平な手が `OpenNext ∧ RelyStep` に含まれる）を満たすこと。[[0072]] による `RelyStep` の書き換え後の形で。
- 決定 3(b) の述語が、[[0072]] 適用後のモデルで自己競合を排除できること（[[0072]] の引き継ぎの規則が実際にモデルへ入ること）。
- Abadi–Lamport 原典、および LeanLTL・Lentil・Leslie の本文。Anvil の論文が機械閉包に言及しないことは、全文検索の範囲の話である。
- 一次資料は 2026-11-30 に取得して読んだが、ページ番号は照合していない（節番号で引用した）。

## 検討した代替案

- **`∃ tr, Spec tr` のまま（現状）。** 得るもの：作業が要らない。退ける理由：証人が定数列で、強化で仮定が増えるほど意味が薄れる（コンテキスト）。無矛盾性の事実としては残す（決定 4）。
- **[[0046]] 決定 2(c) の証人だけで、機械閉包を示さない。** 得るもの：安い。退ける理由：1 本の証人は、足した仮定が到達できる有限の振る舞いを禁じていないことを示さない。形の検査（機械閉包）は、活性の連言が安全性を足すという 1 種類の誤りを機械的に排除する。
- **機械閉包だけで、証人を要求しない。** 得るもの：一般の補題 1 本で済む。退ける理由：機械閉包は構成上真で、一度も有効にならない競合の手でも成り立つ（根拠 2）。競合や再試行の遷移が一度でも有効になることは、証人でしか示せない。
- **証人の (b) を前稿のまま、現行モデルで述べる。** 得るもの：強化を待たずに証人が書ける。退ける理由：現行の `wlRoCStep` で満たせてしまい、強化後の手を一度も通らなくてもよい（根拠 2）。
- **`Spec` の `◇□ faultsStopped` を `WF(stopFaults)` に書き換える、構成子を `Next` の選言へ切り出す。** 得るもの：機械閉包の補題の形に直接合う。退ける理由：`□Next` のもとで同じ実行列の集合を表すので、書き換えは要らない（`spec_iff_specWF`）。切り出しは 9 + 9 か所を壊す。部分アクションは別の関係でよい。
- **有界のモデル検査や `decide` で小さい例を調べる。** 得るもの：証人を作る前の煙試験になる。退ける理由：モデルの上の証明ではなく、小さい例の観測である。基準には数えず、実装の途中で使うのは自由とする。
- **Go の実装と `clustersim` の存在を論拠にする（IronFleet の道）。** IronFleet は、実装が公平性を満たすことが、その公平性が実装を妨げない証拠だと言う（根拠 1）。退ける理由：Go は証明しない（[[0003]]）ので、実装の存在はモデルの性質の証拠にならない。`clustersim` は本物の並行競合を作らない（[[0046]] 根拠 6）。
- **巨人が行うこと。** Lamport は機械閉包の定義と十分条件を与えた。Anvil は故障停止を disable-fault の手への弱公平性で書く（根拠 1）。Welder の RoC 終了の仮定は、部分アクションへの公平性の形ではない。Anvil・Welder が機械閉包の証明や実現可能性の証人を書いているかは、読んだ範囲では見つかっていない。Nayutar が取るのは、Lamport の定義と十分条件、Anvil の disable-fault の形である。Nayutar 独自なのは、機械閉包を Lean の一般の補題として証明すること、機械閉包の限界を認めたうえで実 CAS 競合を含む証人を求めること、Mathlib 無しの 3 公理で示すことである。

## 影響とトレードオフ

- **得るもの。** 活性の仮定が部分アクションへの弱公平性の形から外れたとき（独立した `◇□`、ガードの無い手への公平性など）に、補題が前提を満たさなくなることで気づける。証人が、強化したモデルの conflict と retry の遷移の到達可能性を直接示す。非空虚性の基準が、読む人の判断に依らず、保護定理の有無になる。
- **失うもの。** 機械閉包は形の検査なので、これだけでは区別しない。区別に効く証人は、強化後のモデルができるまで書けず、強化は [[0053]]・[[0067]]・[[0072]] の適用を待つ。保護定理が 5〜6 本前後増え、`lake comparator` の対象が増える。`spec/Nayutar/Drt/Esr.lean` は `faultStep`・`stopFaults` を参照しない（`grep` で 0 件）ので、DRT への波及は見つかっていない。
- **引き受けるリスク。** (1) 強化後のモデルで決定 3(b) の述語（キャッシュの位置と、他方のコントローラへの競合）が書けないと、証人が立たない。その場合は [[0046]] 決定 2(a) の強化が先に要る。(2) 開いた仕様の機械閉包が `RelyStep` を含む形で閉じない場合、[[0056]] の予算の置き方を直す。(3) 強公平性の採用は、本 ADR を `supersedes` する ADR を要する。(4) 証人の延長部分が `□ workloadDesiredStable cfg d` を保つ証明が重ければ、有限の経路から作る道は使えず、実行列を手で組む必要が出る。(5) [[0046]] が本 ADR より先に受理されると、決定 3 の文面が本 ADR と矛盾したまま不変になる。
- **今後の検証ゲート。** `(cd spec && lake build)`、`go build -o "${TMPDIR:-/tmp}/check-protected-theorems" ./cmd/check-protected-theorems && "${TMPDIR:-/tmp}/check-protected-theorems"`、`(cd spec && lake comparator)` が、追加した登録を含めて通ること。`#print axioms` が 3 公理だけであること。後退の条件：補題が `Spec` の形で書けない仮定を要求することが分かったら、その仮定を部分アクションの公平性に直せるかを先に調べ、直せないときは本 ADR を `supersedes` する ADR を起票する。

## 関連ADR

- [[0003]]：Go は証明せず差分試験で担保する。実装の存在を論拠にしない理由。
- [[0017]]：定理の主張を守る仕組み。新しい保護定理は同じ仕組みで守る。
- [[0039]]：決定 3 の `spec_is_realizable` による空虚の排除を、本 ADR が機械閉包と証人に補う。
- [[0042]]：モデルの保護。`Esr.lean` の変更と主張の追加はユーザーが適用する。
- [[0046]]：決定 2(a)(c) と決定 3 の一部を本 ADR が受ける。決定 3 の `spec_is_realizable` を強める項は、`esr_spec_witness` の追加に直してから受理すべきである（決定 4）。
- [[0053]]・[[0067]]・[[0072]]：証人 (b) が述べられるようになる強化後のモデルの内容（キャッシュ、ストア全体の版、要求の規律）。
- [[0054]]・[[0055]]・[[0056]]：同じ強化の兄弟の決定。決定 7 のとおり、本 ADR は決めない。
