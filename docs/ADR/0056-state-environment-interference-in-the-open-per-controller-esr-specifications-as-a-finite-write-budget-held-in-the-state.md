---
title: 開いたコントローラ別 ESR 仕様では、故障停止後に `rev` を進める環境の手をすべて、相手コントローラの書き込みも含めて、状態に持つ有限の予算で数える
status: accepted
date: 2026-11-30
depends-on: ["0039", "0046", "0053", "0055", "0057", "0067", "0072"]
---

# 0056: 開いたコントローラ別 ESR 仕様では、故障停止後に `rev` を進める環境の手をすべて、相手コントローラの書き込みも含めて、状態に持つ有限の予算で数える

## コンテキスト

[[0039]] 決定 3 は、コントローラ別の CORE 定理 `workload_core_esr`・`placement_core_esr`（開いた仕様 `OpenWorkloadSpec`・`OpenPlacementSpec` の上）を保護した。[[0046]] 決定 2(a) は、RoC の進捗に要る公平性や競合回数の有界性を `Spec`・`OpenWorkloadSpec`・`OpenPlacementSpec` の仮定として明示することを、強い主張を名乗る条件とした。閉じた 2 層系の進捗は [[0055]] が弱公平性だけで直接証明する。開いた個別仕様は任意の環境を相手にするので、環境が同じオブジェクトを書き続ければ、そのコントローラの CAS は負け続けうる。環境についての仮定の形が本 ADR の決定である。

数える対象の定義には 2 回の見直しがあった。第 1 版は予算を `Rely` の連言に置き、閉じた `stopFaults` が予算を相手の順位に定めた。第 2 版は、環境の直接の書き込みと相手の要求の発行を数え、相手の公平な書き込み（配送）を数えなかった。第 2 版は [[0072]] の下で成り立たない。[[0072]] は発行だけの手も要求の袋も無くし、コントローラの手は「開始・読み取り・書き込みの実行・呼び出しの失敗」になる。相手の書き込みは、ストアを変える手として 1 つだけ残る。それを数えない数え方は、相手が無限回書く実行列を許し、予算が何も抑えない（根拠 (a) の 5。抽象系で実行して確かめた）。

制約は 3 つある。`spec/Nayutar/Esr.lean`・`Temporal.lean`・`Statements/Esr.lean` はユーザーの所有で、エージェントは書かない（[[0042]]、`AGENTS.md`）。本 ADR は方針決定であり、何も実装しない。モデルの版・要求の規律は [[0067]]・[[0072]]・[[0053]] が決める（想定と違えば本 ADR を改める）。

## 決定

**開いたコントローラ別仕様では、故障停止後に `rev` を進める環境の手を、すべて自由な手として、状態に持つ有限の予算 `envBudget` で数える。相手コントローラの書き込みも数え、開いた仕様は相手の手に公平性を課さない。** 次は、この決定の仕組みと境界である。

1. **カウンタ。** `ClusterState` に `envBudget : Nat` を 1 つ足す。`Init` は値を制約しない（開いた仕様では任意の値を取れる。予言の値である）。`initState` の値は 0 とする。閉じた `Next` の手はこの欄を読まず、書かない。
2. **自由な手の定義。** 故障停止後（`faultsStopped = true`）に、検証対象のコントローラ自身の手でない手で、`rev`（[[0067]] のストア全体の版）を進めるものは、すべて自由な手である。数えるのはこの 1 つの性質だけで、書き手の種類で場合分けしない。相手コントローラの書き込みの手、環境の直接の書き込み（オブジェクトの作成・更新・削除、`/sys/nodes/` の変更、`unit` の status の書き込み）が入る。数えないものは、検証対象のコントローラ自身の手、ストアを変えない手（相手の開始・読み取り、書き込みが実行されなかった相手の呼び出しの失敗）、watch 同期、再起動、停止前の手である。検証対象のコントローラの呼び出しの失敗は、そのコントローラ自身の手であり、書き込みが実行された側ではストアを変える（[[0067]] の補題 (ii)）が、環境の手ではなく、予算に数えない。相手の呼び出しの失敗は、書き込みが実行された側では `rev` を進める相手の書き込みなので、他の相手の書き込みと同じく数える。この数え方が漏れなく働く前提は、[[0067]] の frame 条件 (b)（環境がオブジェクトを変えるなら `rev` は進む）である。`Rely` が今すでに停止後の環境に禁じている変更（`Esr.lean:1168-1173`・`1195-1198`）を、数える対象の列挙に含めない。数える対象は `rev` の性質で決まり、`Rely` が残す手のうち `rev` を進めるものがすべて数えられる。
3. **記帳とガード。** 故障停止後、自由な手は `envBudget > 0` のときだけ有効で、成り立つと `envBudget` をちょうど 1 減らす。自由でない手は、停止の前後を問わず `envBudget` を保存する。したがって、どの手も `envBudget` を増やさず、`Init` の値が停止の時点の予算である。0 では自由な手がすべて無効になる。ガードは `wlPeerEnvStep`・`plPeerEnvStep`（開いた `Next` の環境の枝）の有効性に置く。`Rely` の連言には置かない。`Rely` と `Guarantee` の `inFlight = []` の前提の書き換えは [[0072]] が持つ（本 ADR が足すのは予算のガードだけである。[[0072]] の候補は、保持したスナップショットの外から書かれる入力がその書き込みの時点のストアと等しい、という前提で、未証明である）。
4. **公平性と枠条件。** 開いた仕様は、相手の手のどれにも弱公平性を課さない。弱公平性を課すのは、検証対象のコントローラ自身の手（その 2 つの同期と再起動を含む。今の `wlOwnStep`（`Esr.lean:1352-1354`）も自分の手にしか公平性を付けない）だけである。機械閉包（[[0057]]）に要る条件は、公平な手がそれぞれ `OpenNext ∧ RelyStep` に含まれることだけで、ガードはそれを損なわない。故障停止後、環境の手はそのコントローラの私有の欄（キャッシュ・クラッシュ状態・プログラムカウンタ・再試行カウンタ）を変えない。環境の枝は、故障の停止の前にも、[[0071]] が広げる `StoreWellFormed`（`replicas ≤ 1000` を含む）を保たなければならない。今の `Rely` は停止の前には何も縛らない。この義務は環境の枝に属し、ここに記録する（実行した理由は [[0071]] が持つ）。
5. **閉じた系には何も足さない。** 閉じた `Spec`・`Next`・`Init` は変えない。保護された Guarantee 定理（`workload_guarantee`・`placement_guarantee`）に「有界な書き込み」の連言を足さない。
6. **帰結（これは第 2 の決定ではなく、この決定の帰結である）。** 予算は、閉じた系の上の数え上げの補題で、非巡回の順序で放電できる見込みである（推論、未証明）。placement の書き込みは、workload の核の入力も、その spec rank も変えない。workload の核が読むのは owner・template・refs・phase で（`Esr.lean:725-801`）、placement の `Guarantee` がそれらを保つ（`:1168-1173`、`:1404-1408`）。[[0055]] も同じことを述べる（placement の書き込みは `W` を変えない）。したがって「故障停止後の workload コントローラの成功した書き込みは有限」は、placement に何も依らない数え上げの補題になる。現在の入力からの成功した書き込みは、workload の spec rank を厳密に減らす（[[0054]]、[[0067]] の補題 (v)）。古い入力からの書き込みは、[[0072]] の再試行の上限により有限である。status の書き込みは [[0054]] の契約の外にあるので、その有限性も補題が数える範囲に含める必要がある（[[0055]] の段で示す形を使う見込みである）。この補題は活性を使わない（成功が 0 回でも成り立つ）。順序は次のとおりである。この補題が placement の予算を放電し、placement の ESR が placement の書き込みを有限にし、それが workload の予算を放電する。依存は非巡回である。これは、Welder が循環する活性の依存について述べる "reason about non-waiting actions first and then chain them with their dependent actions"（§8）の形である。
   - 補題が閉じるなら、活性は合成で得られ、accepted の [[0039]]:47 と proposed の [[0046]]:52 の文面は狭めない。閉じた 2 層の定理（`two_layer_composed_core_esr`）を合成で導くか、[[0055]] の段の連鎖で直接導くかは、証明の組み方の選択で、本 ADR は決めない。[[0046]]:53・:69 が「`Spec` の仮定として明示する」と述べる点は、予算が開いた仕様にだけ在り `Spec` には無いので、狭まったままである（影響の節に引用する）。
   - 補題が閉じないなら、所有者が次から選ぶ。(A) 安全性の合成と、環境の干渉が有限だと仮定した下での各コントローラの ESR。予算が仮定のまま残り、[[0039]]:47 と [[0046]]:52 を狭める。(B) 閉じた定理だけにする。開いた定理（`workload_core_esr`・`placement_core_esr`）を落とし、環境の予算を持たない。どちらを選ぶかは、補題が閉じるかを見て決める。
7. **本 ADR が決めないこと。** 閉じた系の収束の証明（[[0055]]）。キャッシュの形（[[0053]]）。調整核の単調性。非空性の基準（[[0057]]）。モデルのストアの版と要求の規律（[[0067]]・[[0072]]）。node 側の status の書き手の欄の所有。

### ユーザーが適用する変更（エージェントは書かない）

- `spec/Nayutar/Esr.lean`：`ClusterState`（`907`）に `envBudget : Nat` を足す。`initState`（`1460`）に `envBudget := 0` を足す。`Init`（`1490`）は変えない。`wlPeerEnvStep`（`1365`）・`plPeerEnvStep`（`1375`）を、決定 2〜4 の形に書き換える。ほかの手は `{ s with … }` で更新するので欄を保存する（全ての手の保存は、適用後のビルドで確かめる）。
- `spec/Nayutar/Statements/Esr.lean`：文面は変えない。`workload_core_esr`・`placement_core_esr` の意味は、`OpenWorkloadSpec`・`OpenPlacementSpec`（`1497`・`1507`）が使う環境の枝を通して変わる。
- `spec/comparator.json`：定理を足すか名前を変えるときだけ登録する。
- エージェントが書くもの：`spec/Nayutar/Proofs/Esr.lean` の再証明（検証ゲートの節）。

## 根拠（調査結果・出典）

### (a) リポジトリの事実（2026-11-30 に各行を開いて確認。行番号は `spec/Nayutar/` 以下）

1. **今の環境の枝は、故障停止後に何を許すか。** `wlPeerEnvStep`（`Esr.lean:1365-1372`）は、`lastActor = placement`（このとき `workload`・`units`・`nodes`・キャッシュ・クラッシュ状態・再試行カウンタ・`lastRequest` は自由に変えてよい）か、`workload`・`units`・`nodes` が不変であるかのどちらかを許す。故障停止後に残る制限は `tenant`・`faultsStopped`・`inFlight`・`wlCrashed` の保存だけである。`plPeerEnvStep`（`1375-1382`）は対称である。したがって、予算の欄が無ければ、停止後の環境は無制限に書ける。
2. **`Rely` と `Guarantee` が今すでに禁じる変更。** `workloadRelyStep`（`1412-1414`）は、停止後・`inFlight = []`・`lastActor = placement` の手に `workloadPreserved`（`1195-1198`。`workload`・`nodes` の不変と `UnitsWorkloadSame`＝`1168-1173` の `unitWorkloadSame`）を課す。`placementRelyStep`（`1418-1420`）と `workloadGuaranteeStep`（`1395-1400`）も `s.inFlight = []` を前提にする（`1399`・`1413`・`1419`）。これらの書き換えは [[0072]] が持つ。
3. **今の証明の活性の部分は、閉じた実行列を開いた仕様へ写して得ている。** `two_layer_composed_core_esr`（`Proofs/Esr.lean:3638-3677`）は、閉じた `Next` を `next_imp_openWorkloadNext`・`next_imp_openPlacementNext` で開いた `Next` へ写し（`3652-3655`）、閉じた系の上で `workload_guarantee`・`placement_guarantee` を証明し（`3656-3657`）、`core_composition`（`Temporal.lean:373-388`）に渡す。`hStepG` には `(fun k _ => hWlGuar k)`・`(fun k _ => hPlGuar k)` を渡す（`3661-3662`）。つまり安全性の部分は、閉じた系の上の直接証明で、`Rely` の前提を捨てている。活性の部分は `hCore1`・`hCore2` が `workload_core_esr`・`placement_core_esr` を呼ぶ形（`3665-3674`）で、合成が実際に効くのはここ 1 か所である。その後 `leadsTo_acyclic_compose_with_env`（`Temporal.lean:399`）が 2 つの目標をつなぐ（`3676`）。
4. **故障停止済みで始まる実行列は、`Init` が許す。** `initState` は `faultsStopped := true`（`Esr.lean:1485`）で、`Init`（`1490-1494`）は `faultsStopped` を制約しない。`faultStep` はすべて `faultsStopped = false` を前提とするので、`initState` からの `faultStep` は存在しない。予算を `stopFaults` で定める設計は、この実行列で成り立たない。
5. **実行した確認。** どちらも `cd spec && lake env lean <ファイル>` で、リポジトリの外の scratch ファイルを通した（終了コード 0）。
   - **旧モデルの実モデルでの再現。** テナント `t1`・workload 名 `web` の下で、故障停止済みで placement の apply 要求が 1 件送信中の状態 `s0` と、その配送後の状態 `s1` を作る。`Init`・`deliverReqStep`・`OpenWorkloadNext` が成り立ち、`s1.lastActor = some placement` であり、`s1.units ≠ s0.units` であることを通した。この配送は今の `commonStep` の一部で、今の `Spec` が弱公平性を課す。今のモデルでの出力は次のとおりである。1 行目は要求が版 1 を前提にした apply であること、2 行目は `inScope` が真であること、3 行目は配送が成功し unit の版が 1 から 2 へ進んで `lastActor` が placement になることを示す。この配送は [[0072]] が無くす。第 1 版（予算を `Rely` の連言に置く）が、公平な配送を禁じて延ばせる実行列を失うことの再現であり、今のモデルの観察にとどまる。

     ```
     (Nayutar.Esr.ActionKind.apply, 1, some { node := "node-a", epoch := 1 })
     true
     some (some (Nayutar.Esr.Actor.placement), [(2, some { node := "node-a", epoch := 1 })], 0)
     'del01' depends on axioms: [propext, Classical.choice, Quot.sound]
     ```

   - **抽象系 V1・V2（実モデルではない）。** 1 つのコントローラ（読み取り→書き込み、書き込みは読んだ版がストアの版と同じときだけ成功）と 1 つの相手（読み取り→書き込み）、版 `ver`、予算 `budget` からなる系を、`temporal_machine_closure`（[[0057]] 決定 5 の形）の上に組んだ。発行だけの手は無い（[[0072]]）。V1 は旧い数え方（相手の公平な書き込みを数えず、環境の直接の書き込みだけ数える）、V2 は本 ADR の数え方（ストアを変える環境の手をすべて、相手の書き込みも含めて数える）である。`cd spec && lake env lean <ファイル>` を 2026-11-30 に再実行した（終了コード 0。非推奨の名前の警告だけが出る）。公理の行は、出力のとおり名前空間つきで次のとおりである。最初の行の `choice` は出力のとおりの綴りである。

     ```
     'Review2_0056.v2_peerfair_machine_closed' depends on axioms: [propext, choice, Quot.sound]
     'Review2_0056.v1_counterexample' depends on axioms: [propext, Classical.choice, Quot.sound]
     'Review2_0056.v2_excludes_cx' depends on axioms: [propext, Quot.sound]
     'Review2_0056.v2_bounded' depends on axioms: [propext, Classical.choice, Quot.sound]
     'Review2_0056.v1_machine_closed' depends on axioms: [propext, Classical.choice, Quot.sound]
     'Review2_0056.v2_rely_machine_closed' depends on axioms: [propext, Classical.choice, Quot.sound]
     ```

     各定理の主張は次のとおり。`v1_counterexample`：V1 の仕様（自分の読み・書き、相手の書き込みへの弱公平性）を満たす周期 4 の実行列（自分が読む、相手が書く、自分の書き込みが版の不一致で負ける、相手が読む）が在り、相手は無限回書き、予算はずっと一定で、自分は一度も成功しない。V1 の予算は何も抑えない。`v2_excludes_cx`：同じ実行列は V2 の `Next` を満たさない（相手の書き込みが予算を 1 減らす手になり、予算が減らないこの列は成り立たない）。`v2_bounded`：V2 の任意の実行列で、ここまでに起きた自由な手の数と今の予算の和は初期の予算以下である（予算を隠すと、自由な手は初期の予算の回数以下になる）。`v1_machine_closed`：V1 は機械閉包である。`v2_rely_machine_closed`：V2 に、`done` を自分以外の手が戻さないという `Rely` の連言を足した形も機械閉包である。`v2_peerfair_machine_closed`：V2 に、自分の読み・書き、相手の読み、ガードつきで予算を数える相手の書き込みの 4 つへの弱公平性を足した形も機械閉包である（任意の有限の接頭辞に、`Next` を満たし 4 つの弱公平性を満たす実行列が延びる）。予算 0 ではガードつきの書き込みが無効になるので、その弱公平性は空に成り立つ。機械閉包は、どちらの数え方も区別しない。したがって、数え方の選択を決めるのは、機械閉包ではなく `v1_counterexample`・`v2_excludes_cx` である。

6. **`ClusterState` の利用範囲は狭い。** `grep -rl "ClusterState\|initState\|ClusterConfig" spec/Nayutar` は `Esr.lean`・`Statements/Esr.lean`・`Proofs/Esr.lean` の 3 つを返す。`Drt/Esr.lean` は `ClusterState` を参照しない。`Esr.lean` で `ClusterState` を一から組むのは `initState`（`1460` 以降）だけである。
7. **node 側の status の書き手は、製品コードに無い。** `grep -rn "PatchStatus\|UpdateStatus" --include=*.go core/node cmd/lk-node` の非テストの件数は 0 である。呼び出しがあるのは `core/wire`・`core/resource`・`core/controller`・`core/sim/clustersim` である。[[0051]] も、node 側の status の書き手を未実装に挙げる。
8. **決定 6 の読み（2026-11-30 に各行を開いて確認。実行はしていない）。** `wlUnitActs`・`wlDeleteActs`・`wlReadyCount`・`wlDesiredStatus`（`Esr.lean:725-801`）は、workload の spec（template・refs・replicas）と、unit の name・owner・template・refs・status の phase だけを読む。`unitWorkloadSame`（`1168-1173`）は、この 5 つの欄が同じであることを言い、`placementGuaranteeStep`（`1404-1408`）は placement の手に `workloadPreserved` を課す。`wlOwnStep`（`1352-1354`）は検証対象の自分の手だけを並べ、開いた仕様の弱公平性（`1501-1504`）も自分の手にしか付かない。`placementRelyStep`（`1418-1420`）は、停止後・`inFlight = []`・`lastActor = workload` の手にだけ `placementPreserved` を課す。[[0055]] は、placement の書き込みが `W` を変えないと述べる。

### (b) 一次資料

ローカルに取得した論文の本文（信頼しないダウンロード、読むだけ）で、節と文を確かめた。

- Anvil（OSDI '24）§4.3.3、<https://www.usenix.org/system/files/osdi24-sun-xudong.pdf>。"Anvil assumes that the StatefulSet controller eventually stops updating the stateful set until the target controller updates the stateful set again. Similar to the fault assumption, we add to our model an action (with weak fairness) that disables the built-in StatefulSet controller's updates on a stateful set; the target controller's successful update to this stateful set will enable the StatefulSet controller again." §5.1 は、環境が安定するとは "the controller does not conflict with the other controllers" 等であると述べ、§5.1.1 は "proving that the controller eventually stops conflicting with the other controllers still requires certain controller-specific reasoning" と述べる。
- Welder（SOSP '26）§4.2、<https://cathy-cai.page/pubs/welder26.pdf>。Anvil の仮定について、"This assumption is unrealistic when other controllers need to periodically update the object and is not compositional because it favors one controller by blocking other controllers' progress. Anvil's assumption also complicates the liveness proof because developers need to consider two cases in the proof"。外部の Pod の書き手について、"Welder has a liveness assumption that the PodMonkey action can happen an arbitrary number of times but eventually stops."
- Welder §4.4（CORE Composition）。"Welder also provides Compose-Dep to compose S1 and S2 when S2 depends on S1's liveness (eq. (6)). Compose-Dep requires ESR_S1 ⇒ D_S2, which resolves S2's liveness dependency, so the composition S1 ∪ S2 has no liveness dependency."（原文は数式の記号付き。記号を ASCII に直した。）
- Welder §8（Related Work）。"Welder's composition rule Compose-Dep (eq. (6)) focuses on acyclic liveness dependencies. This rule suffices in practice because controllers typically form an acyclic liveness dependency hierarchy. For circular liveness dependencies, developers need to reason about non-waiting actions first and then chain them with their dependent actions."
- Anvil のソースコードは読んでいない（論文だけ）。

### (c) 強さの比較・予測・意見（実行していないもの）

- **予算は、論文の 2 つの仮定のどちらよりも弱くない。** 予算の欄を隠すと、仮定は「故障停止後に `rev` を進める環境の手が有限回」になる。これは `v2_bounded` の抽象系での形で、実モデルでは確かめていない。Anvil の仮定は、対象コントローラの成功した更新のたびに他のコントローラが再び書けるようになるので、他者が無限回書く実行列を許す。予算はそれを許さない。**予算は Anvil の仮定より真に強い。** Welder の PodMonkey の仮定は「何回でも起きるが、いずれ止まる」で、予算と同じ形だが、Welder はそれを外部の Pod の書き手だけに置き、コントローラどうしの競合には RoC の終了の仮定を置く。
- **予算を採る理由は、他より弱いことではない。** ガードが環境の手の有効性に置け（[[0057]] の機械閉包の形と両立する）、予算が開いた証明の順位の最上位の成分として減る量になることである。
- **機械閉包の見込み（予測）。** 予算のガードは環境の手の有効性だけを変え、弱公平性を課す手の有効性を変えない。抽象系では `v2_rely_machine_closed` が成り立つ。実モデルは未証明である。
- **予算が尽きたあとの進捗の見込み（予測）。** 予算が 0 のあとは `rev` を進める環境の手が無いので、自分の CAS の負けは、自分の書き込み後の反映遅れ（[[0053]]）からしか来ない。証明は決定の外の仕事である。
- **閉じた実行列を開いた仕様へ写すには、予算の初期値を予言で選ぶ（推論）。** 閉じた系の相手の書き込みは、予算のガードを通らない（閉じた `Next` は欄を読まない）。写すときは、`Init` が値を制約しないことを使い、予算を、閉じた実行列の停止後の自由な手の数に選ぶ。その数が有限であることが、決定 6 の数え上げの補題である。補題が閉じなければ、この写しは取れない。[[0055]] の同じ段落の「循環」の記述は、本 ADR の旧い版に依っており、本 ADR は取らない。
- **node 側の status の書き手は、予算を満たさない可能性が高い（予測）。** 書き手は未実装（(a)7）なので、実装されたものについての事実ではない。クラッシュを繰り返すコンテナの `restartCount`（`core/work/schemas.go:287`）を書く書き手は、止まらない書き込みを生みうる。`unit` の status は spec と `o/` キーを共有する（[[0030]]）ので、その書き込みは `rev` を進める。実装された時点で、予算は偽になりうる。

### (d) 確かめていない範囲

- 決定 2〜4 の形が実モデルで機械閉包であること（Lean で証明していない。抽象系 V1・V2 だけ）。
- 開いた定理が予算の下で閉じること。
- 全ての手が `envBudget` を保存すること（`{ s with … }` の読み。ビルドで確かめる）。
- [[0072]] の決定が本 ADR の想定（開始・読み取り・書き込みの実行・呼び出しの失敗の手、発行だけの手が無いこと）どおりに決まること。
- 決定 6 の数え上げの補題が閉じること（workload の成功した書き込みが有限であること。status の書き込みと、古い入力からの書き込みを含む）。強化したモデルが無いので、証明も実行もしていない。
- placement の書き込みが workload の核の入力と spec rank を変えないという読み（(a)8）が、強化したモデルでも成り立つこと。
- Anvil の §4.3.3・§5.1・§5.1.1 と Welder の §4.2・§4.4・§8 の引用以外の節。ソースコードは読んでいない。
- 抽象系 V1・V2 の ESR（いずれ `done`）が V2 で成り立つこと（証明していない）。

## 検討した代替案

- **第 1 版：`Rely` に連言として足し、`stopFaults` が予算を相手の順位に定める。** 退ける。(a)5 のとおり、公平な配送が環境の書き込みであるため機械閉包が壊れる。(a)4 のとおり、故障停止済みで始まる実行列で Guarantee が偽になる。相手の順位 `R` は [[0055]] が状態の関数として与えない。
- **第 2 版：直接の書き込みと相手の発行を数え、相手の公平な書き込みを数えない。** 退ける。(a)5 の `v1_counterexample` のとおり、[[0072]] の下では予算が相手の干渉を何も抑えない。
- **相手の書き込みを数え、その手に弱公平性を課す。** 退ける。延ばせる実行列が無くなるからではない。ガードつきの手は予算 0 では無効で、その弱公平性は空に成り立ち、抽象系では機械閉包である（(a)5 の `v2_peerfair_machine_closed`）。退ける理由は、公平性が要らない仮定を 1 つ足すことである。開いた仕様は相手の手に公平性を課さない（決定 4）。
- **「いずれ環境の干渉が止まる」を、独立した時相仮定（`◇□¬自由な手`）として置く。** 実行列の集合としては予算と同じ（(c)）。退ける理由は、[[0057]] の機械閉包の形（独立した `◇□` を置かない）と合わないことと、状態の量が無く、証明の順位の成分にできないことである。
- **Anvil 型の、対象コントローラの成功ごとの許可（「自分の連続する 2 回の書き込みの間の環境の書き込みが有限」の形を含む）。** 仮定として真に弱く、有効性のガードとして書ける。Welder が非合成的・非現実的と述べた（§4.2、(b)）。退ける理由は、開いた証明が 2 つの場合に分かれ、順位の最上位に環境の量を置けないことである。さらに、今の `placementRelyStep`（`Esr.lean:1418-1420`）の下では、この仮定を置いても placement の開いた ESR は偽になる（コードを読んだ推論で、実行していない）。この `Rely` は、workload が一致していないあいだ、環境に unit の作成と削除を許す。環境は余剰の unit を残して workload を不一致のままにし、別の unit の作成と削除を繰り返せる。placement は毎回成功するので仮定は満たされるが、`◇□placementMatched` は成り立たない。予算が node 側の status の書き手に偽になるなら、最初に検討する後続の選択肢である（ただし周期的に書く書き手は、これも満たさない）。
- **Welder の「RoC ループは終了する」を置く。** 論文と一致するが、結果をそのまま仮定する形で、[[0046]] が避けたい形に近い。
- **履歴カウンタ：閉じたモデルに停止後の書き込み回数を数える欄を置く。** 開いた仕様では「回数 ≤ `k`」の `k` が定理の引数になり、保護された 4 本の定理の文面が変わる。予算を状態に持つ形は、同じ仮定を `k` の予言の初期値として `Init` の中に入れ、文面を変えない。閉じた系の上界は [[0055]] が直接証明するので、閉じた系に履歴の欄は要らない。
- **選択肢 (B)：開いた活性定理を持たず、閉じた定理だけにする。** 数え上げの補題が閉じない場合の選択肢の 1 つである（決定 6）。仮定が最も少ない。失うものは、コントローラ 1 つを環境の仮定の下で単独に検証する CORE 定理（[[0039]] 決定 3 が保護する）と、コントローラを足すときに閉じた系全体を証明し直さなくて済む見込み（今も証明されていない。Guarantee は閉じた `Next` の上の不変条件で、第 3 の書き手が加わると崩れる）である。
- **固定の上限 `K`、割合の仮定。** `K` は環境が超えれば偽で、大きく取れば何も言わない。「自分の 2 回の試行の間に高々 `k` 回」は、`k ≥ 1` で試行ごとに 1 回ずつ割り込まれて負け続ける実行列が残り、`k = 0` なら静止の仮定と同じである。

## 影響とトレードオフ

- **得るもの**
  - 開いた仕様が環境について言う量が、`rev` を進める環境の手の数 1 つに決まり、コントローラは `k` を知らなくてよい。相手の書き込みを数えるので、予算が実際に干渉を抑える。
  - ガードが有効性にあり、相手の手に公平性が要らないので、機械閉包の形（[[0057]]）と両立する。停止済みで始まる実行列の問題も無い（予算は `Init` の値）。
  - 閉じた系の定理の文面と、`Statements/Esr.lean` の文面が変わらない。
- **失うもの**
  - **文面の狭まり。** 狭まるのは [[0046]]:53・:69 の「`Spec` の仮定として明示する」の点だけである（予算は開いた仕様にだけ在り、`Spec` には無い）。決定 6 の数え上げの補題が閉じれば、[[0039]]:47 と [[0046]]:52 は狭まらない。閉じなければ、所有者が (A) を選ぶ場合に限り、この 2 つも狭まる（強化したモデルでの CORE は、安全性の合成と、有限の干渉を仮定した環境の下での各コントローラの ESR になる）。引用は次のとおりで、どれが残るかは補題の帰結で決まる。
    - [[0039]]:47（accepted。補題が閉じれば狭まらない）「互いの `Guarantee` で `Rely` を放電し、合成系全体の ESR（目標 `workload` が全 `unit` の健全ノード配置と整合状態へ収束し安定保持）を満たすこと」。
    - [[0046]]:52（補題が閉じれば狭まらない）「強い主張とは、[[0039]] 決定 3 の文面どおりの「CAS 版競合・古い watch キャッシュ・RoC を伴う 2 層合成系の ESR と CORE」である。」
    - [[0046]]:53（狭まったままである）「RoC の進捗に要る公平性や競合回数の有界性は、`Spec` の仮定として明示する。」（本 ADR は、開いた仕様の予算としてのみ満たし、`Spec` には置かない）
    - [[0046]]:69（狭まったままである）「以上の変更で RoC の進捗に要る公平性・有界性の仮定を、`Spec`・`OpenWorkloadSpec`・`OpenPlacementSpec` に足す。」（同上。`Spec` には足さない）
    - 通し方について。[[0046]] が accepted の [[0039]] を `depends-on` で訂正した前例に、本 ADR は倣う。ルートの `AGENTS.md` は `supersedes` / `retracts` を定める。どちらの形が正しいかは所有者が選ぶ。
  - `Esr.lean` に欄・環境の枝の書き換えが入る。`Proofs/Esr.lean`（3,733 行）の再証明が増える。見積りは無い。
  - `lake comparator` はモデルの定義の意味の変化を検出しない（[[0046]] が引く `spec/AGENTS.md`）。4 本の定理の文面は変わらず、意味だけが変わる。ユーザーのレビューが唯一の関門である。
- **引き受けるリスク**
  - 予算は Anvil の仮定より強い（(c)）。止まらない外部の書き手の下で、開いた定理は何も言わない。node 側の status の書き手は、クラッシュを繰り返すコンテナに対して書き込みを止めない予測（(c)）である。
  - 予算の後の進捗の証明と、決定 6 の数え上げの補題は、まだ誰も示していない。
  - 周期書き込み（resync・heartbeat）が実装されると、`rev` を進める限り自由な手に数えられる。
- **今後の検証ゲート**
  - ゲートの持ち主は、`workload_core_esr`・`placement_core_esr` を、強化したモデル（[[0053]]・[[0067]]・[[0072]] の変更と本 ADR の欄）の上で、本 ADR の仮定の下に再証明する作業である。[[0055]] の段の 1 コントローラ版を使い、予算を順位の最上位の成分にして示す。実モデルで `temporal_machine_closure` の形の機械閉包を確かめる。
  - ユーザーがモデルの変更を適用したあと、`(cd spec && lake build)`・`go build -o "${TMPDIR:-/tmp}/check-protected-theorems" ./cmd/check-protected-theorems && "${TMPDIR:-/tmp}/check-protected-theorems"`・`(cd spec && lake comparator)`（`sorry` 0、許容 3 公理のみ）を通す。`go test -tags drt ./core/drt/...` の `esr` スイートが落ちないこと（`Drt/Esr.lean` は `ClusterState` を使わない）。
  - 最初のゲートは、決定 6 の数え上げの補題（workload の成功した書き込みが、故障停止後に有限であること）を、強化したモデルの上で証明することである。撤退条件：補題が閉じない、または予算を順位の最上位に置いた開いた定理が閉じなければ、所有者が (A) と (B) から選び、新しい ADR で決める。node 側の書き手が実装されて予算が偽になる場合は、Anvil 型の許可を、その書き手の ADR で検討する。

## 関連ADR

- [[0039]]：コントローラ別 CORE 定理と合成の保護（accepted）。本 ADR は、開いた仕様の環境仮定の置き方を定める。決定 6 の補題が閉じなければ、決定 3 の合成の文面が狭まる（影響）。
- [[0046]]：強い主張を名乗る条件 (a)〜(e)（proposed）。本 ADR は (a) の「仮定の明示」を、開いた仕様の予算として満たし、:53・:69 を狭める。:52 は、決定 6 の補題が閉じなければ狭まる。
- [[0057]]：機械閉包と非空性の基準。本 ADR のガードの形は、その形と両立する。
- [[0067]]：ストア全体の版。自由な手を「`rev` を進める手」と定義する根拠。
- [[0072]]：要求の規律。発行だけの手が無いので、相手の書き込みを数える根拠。`inFlight` の前提の書き換えの持ち主。
- [[0055]]：閉じた系の収束。本 ADR は閉じた ESR を導かず、[[0055]] が直接証明する。
- [[0053]]：キャッシュの形。環境が保存する私有の欄。
- [[0051]]：node 側の status の書き手が未実装であること。
- [[0030]]：`unit` の spec と status が `o/` キーを共有すること。
- [[0042]]：`Esr.lean`・`Temporal.lean` の保護。変更をユーザーが適用する根拠。
