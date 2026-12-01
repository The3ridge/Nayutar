---
title: ADR 0039 の ESR と CORE の主張を実際に証明したモデルの範囲へ訂正し、強い主張を名乗る条件を定める
status: accepted
date: 2026-11-28
depends-on: ["0017", "0018", "0038", "0039", "0042"]
---

# 0046: ADR 0039 の ESR と CORE の主張を実際に証明したモデルの範囲へ訂正し、強い主張を名乗る条件を定める

## コンテキスト

[[0039]] は accepted であり、ルートの `AGENTS.md:31` は実装済みの一覧に挙げている。保護定理 9 本（`spec/comparator.json:93-101`、主張は `spec/Nayutar/Statements/Esr.lean:9-82`）は形式上そろっている。2026-11-28 に次を実行して確かめた。

- `(cd spec && lake comparator)` は `Your solution is okay!` を出し、終了コード 0 で終わった。
- `cmd/check-protected-theorems` をビルドして実行し、終了コード 0 だった。
- 9 定理の `#print axioms` は、すべて `[propext, Classical.choice, Quot.sound]` だった。
- `spec/Nayutar/Temporal.lean`・`Esr.lean`・`Proofs/Esr.lean`・`Drt/Esr.lean` に `sorry`・`native_decide`・`axiom`・`implemented_by`・`unsafe` は無い（grep で 0 件）。

ところが、主張と、主張が import するモデル `spec/Nayutar/Esr.lean` を読むと、9 定理が示す内容は [[0039]] の文面より弱い。[[0039]] 決定 3 は次の 3 つを掲げた。同じ `unit` の `o/` キー上で CAS 版競合と RoC を伴う合成系の ESR。発行要求がすべて `InScope` を満たす安全性。非空性定理による空虚な真の排除。実際は次のとおりである（行番号と実行記録は根拠の節にある）。

1. 収束は、故障が止んだあとに原子的な逐次モデルへ切り替わる系で証明されている。古いキャッシュからの発行は故障停止後に無効になる。CAS 競合の手は回数を数えるだけである。
2. Guarantee 定理は、遷移の前提（ガード）に `inScope` を置いた結果として成り立つ。調整核が何を発行するかには依存しない。
3. 非空性の証拠は、レプリカ 0・故障停止済みの不動点に止まる定数の実行列である。コントローラの手は一度も働かない。
4. `esr` DRT は発行要求の一部だけを比べる。生成器の範囲の外では Go と Lean が食い違う入力がある。
5. DRT で照合している Go の `DecideRetry` は試験からしか呼ばれない。本番の経路は `ClassifyWriteError` を使う。
6. 細部として、`temporal_core_composition` はスコープ非交と非巡回を前提に取らず、`two_layer_composed_core_esr` の `scopesDisjoint` は独立の計算である。`Temporal.lean` は 411 行で、[[0039]] の見積り（約 150〜250 行）と違う。`core/sim/clustersim` の試験は本物の並行競合を作らない。

[[0039]] は「引き受けるリスク」に「RoC の進捗仮定が過大で実環境と乖離する」を挙げていた。このリスクが、仮定ではなくモデルの形として現れている。証明に誤りは無い。ただ、証明した対象が ADR の文面が指す系とは別のものである。このままでは、[[0018]] 決定 6 の判定や、ESR を前提にする後続の設計が、証明されていない「CAS 版競合と古いキャッシュの下での ESR」に寄りかかる。

制約は 3 つある。

- [[0039]] は accepted なので、既存行を書き換えない（`AGENTS.md` の DocDag の規則）。
- 主張（`spec/Nayutar/Statements/`・`spec/comparator.json`）と、主張が import するモデル（`spec/Nayutar/Esr.lean`・`spec/Nayutar/Temporal.lean`）はユーザーの所有である。モデルは [[0042]] で保護され、`.claude/settings.json:46-47` に deny 規則がある。エージェントが書けるのは、証明（`spec/Nayutar/Proofs/`）、DRT の Lean 側の入口（`spec/Nayutar/Drt/`）、Go のコードと試験だけである。
- `lake comparator` はモデル定義の意味の変化を検出しない（`spec/AGENTS.md`）。強い主張に要る変更はどれもモデルか主張の変更であり、ユーザーのレビューを経る。

## 決定

[[0039]] は置き換えない。決定 1（外部依存のない時相核）・決定 2（DRT と共有する 2 層モデル）・決定 4（配置・公理・保護）はそのまま有効とする。決定 3 の 9 定理が確立したとみなす内容を次の 1 に限る。強い主張を名乗る条件と、それまでの扱いを 2〜4 で定める。

1. **現在の 9 定理が確立した内容を次の表に限る。**

   | 定理 | 確立している | 確立していない |
   | --- | --- | --- |
   | `temporal_wf1`・`temporal_leadsTo_nat_rank` | 一般の時相規則として主張どおり | （制限なし） |
   | `temporal_core_composition` | 2 つの `CoreSpec` の rely-guarantee を前置帰納法で放電し、両方の goal を得る | スコープ非交と活性依存の非巡回を前提とする合成定理（[[0039]] 決定 1 の文面） |
   | `workload_guarantee`・`placement_guarantee` | モデルの遷移が記録した最後の要求が、そのコントローラのスコープ内にある | 調整核（`reconcileWorkload`・`reconcilePlacement`）が発行する要求がすべてスコープ内にあること |
   | `workload_core_esr`・`placement_core_esr`・`two_layer_composed_core_esr` | 故障が止み、送信中の要求が配送で尽きたあと、ストアを直接読んで原子的に 1 手ずつ書く 2 つのコントローラが、他の書き手のいない系で収束して安定する | 故障停止後も続く古いキャッシュからの発行・CAS 版競合・再試行の下での収束。対象外の書き手がいる系での Rely。非退避の **ready** ノードへの配置（NotReady でも退避許可が無ければ配置済みとみなす） |
   | `spec_is_realizable` | `Spec` の仮定どうしが矛盾しない | 仕事のある目標（レプリカ 1 以上）で ESR の前提が成り立ち、コントローラが動く実行列の存在 |

   ADR・`AGENTS.md`・ゲートの判定記録・後続の設計は、2 の条件が揃うまで、表の右の列を前提にしない。

2. **強い主張は (a)〜(e) がすべて成り立つときに限り名乗る。** 強い主張とは、[[0039]] 決定 3 の文面どおりの「CAS 版競合・古い watch キャッシュ・RoC を伴う 2 層合成系の ESR と CORE」である。
   - (a) 故障停止後も、古いキャッシュからの発行（または開始・読み取り）と CAS 競合が遷移として有効なままであり、収束をその遷移関係の上で証明する。CAS 競合の遷移は、書き込み要求の版がストアの版と実際に食い違うときだけ有効にし、失敗した書き込みを再読込・再評価・再試行へつなぐ。RoC の進捗に要る公平性（および開いた仕様で環境干渉を制限する有界性の仮定など、追加の仮定を置く場合）は、該当する仕様（`Spec`・`OpenWorkloadSpec`・`OpenPlacementSpec`）の仮定として明示する（閉じた `Spec` を弱公平性のみで閉じる [[0055]] や、開いた仕様にのみ環境予算を置く [[0056]] の形を含む）。
   - (b) Guarantee 定理は、調整核が返す要求の全体について述べる。前提にしてよいのは、キャッシュが実際に満たすことを別に証明した不変条件だけである。遷移のガードに `inScope` を置いて得る形を Guarantee と呼ばない。
   - (c) 非空性の証拠となる実行列は、次の 3 つを満たす。レプリカ 1 以上の目標を持つ。ストアを変えるコントローラの手が少なくとも 1 回働く。その実行列の上で ESR の前提（`□ workloadDesiredStable cfg d`）が成り立つ。この要件は、`spec_is_realizable` 自体を書き換えて強める方法のほか、`spec_is_realizable` は仮定の無矛盾性の定理として現行のまま残し、レプリカ 1 以上・ストアを変える手・実 CAS 競合を含む非 stutter の証人と機械閉包の検査を専用の保護定理として追加する方法（後続の [[0057]]）のどちらで満たしてもよい。
   - (d) `esr` DRT は発行要求の全体を比べる。unit spec のテンプレートの全欄と `refs`、葉パスと status パスの列、placement、workload status、status 操作である。生成器は、不正なテンプレート（空の image・未知の restart・source が空の mount）、不正な葉パスのセグメント（空文字・`$x`）、不正な mount 鍵・env 鍵（`"$mnt"`・`"$SECRET"`）、不正な `RefProof.source`（`source.name = "BAD_SOURCE"` およびカスタムスコープ上の不正な `source.group` / `source.kind`）、名前の不正なユニットを含む古いキャッシュを生成する。根拠の節 4 の 5 件の食い違い（2026-11-28 の 2 件と 2026-11-30 の追加 3 件）をすべて解消する。葉パスは Lean の `inScope` を Go の `ValidatePath` に合わせるとともに、`desiredUnitLeafPaths` が `mounts`・`command`・`args`・`workingDir`・`restart`・`stopGraceMs`・`backoff*` を含むテンプレート全欄を射影するよう修正し（`inScope` だけの修正では `"$mnt"` の食い違いが残る）、`inScope` の `RefProof` 検査に `isGroup pf.source.group && isLabel pf.source.kind && isSubdomain pf.source.name` を加える。テンプレートは、Lean の調整核がエラーを返すか、ESR の前提にテンプレートの妥当性を含めるかのどちらかにする。
   - (e) モデルが推論する再試行判定は、本番が実行する判定と同じにする。本番の書き込み失敗の処理が DRT で照合した判定関数を通るか、DRT が本番の `ClassifyWriteError` を具体的なエラー値で照合する。Lean 側では、書き込みの失敗を本番が区別する類（CAS 版競合、`K502`、kisage の意味的衝突 `K201` や `resource.ErrExists` などの fail-closed）に分け、失敗後の遷移を `decideRetry` の結果で決める。`rfl` で真になる連言を判定の代わりにしない。なお、既存オブジェクトへの作成（`applyWorkloadAction` が `none` を返す場合）を fail-closed とするか作成専用前提による CAS 版競合とするかの分類は本 ADR で先取りして固定せず、後続のコントローラ／ストア契約 ADR（[[0052]]・[[0067]] など）が定めた分類に Go と Lean の双方を一致させる。

3. **主張とモデルの変更はユーザーが行う。エージェントは証明と DRT と Go だけを書く。** (a)〜(e) のうちモデルと主張にかかる変更を次に挙げる。ユーザーがこれを `spec/Nayutar/Esr.lean`・`spec/Nayutar/Statements/Esr.lean`・`spec/comparator.json` に適用する。エージェントは変更案を示し、`spec/Nayutar/Proofs/Esr.lean`・`spec/Nayutar/Drt/Esr.lean`・`core/controller/`・`core/drt/esr_drt_test.go` を書く。
   - `Esr.lean`（モデル）
     - `wlEnqueueStep`・`plEnqueueStep` のガードから `faultsStopped = false` と `inScope` を外して発行した要求をそのまま送信中の袋に積むか、あるいは送信中の袋（`inFlight`）と配送を廃してコントローラごとの呼び出し規律（開始・読み取り・書き込み実行・失敗のステップ、後続の [[0072]]）へ置き換える。いずれの形でも故障停止後にキャッシュ読み取りと実 CAS 競合を有効なまま保ち、遷移ガードの `inScope` による選別を行わない。
     - `wlRoCStep`・`plRoCStep` の「同じ状態のストアを読んで同じ手で適用する」形をやめ、読み取りと CAS つきの書き込みを別の手にする。
     - `wlCASConflictStep`・`plCASConflictStep` は、送信中の要求の版の不一致にもとづく手に置き換えるか、取り除く。
     - `deliverReqStep`（または強化後の書き込み実行遷移）の失敗を誤りの類に分け、失敗後の状態を `decideRetry` の結果から決める。既存オブジェクトへの作成で `applyWorkloadAction` が `none` を返す場合（`Esr.lean:956-957`）の分類（fail-closed とするか、作成専用前提による CAS 版競合とするか）は本 ADR で固定せず、後続のストア／コントローラ契約 ADR（[[0052]] 決定 3・[[0067]] 決定 4(b) など）が定めた分類に Go と Lean を一致させる。
     - `inScope` の葉パス検査に Go の `ValidatePath` と同じセグメント検査を加える。あわせて、`desiredUnitLeafPaths`（`Esr.lean:668-676`）に `mounts`・`command`・`args`・`workingDir`・`restart`・`stopGraceMs`・`backoff*` を含むテンプレート全欄を射影させ、`inScope` の `RefProof` 検査（`Esr.lean:293-299`）に `isGroup pf.source.group && isLabel pf.source.kind && isSubdomain pf.source.name` を加える。
     - 不正なテンプレートに対する `reconcileWorkload` の結果を Go に合わせる。合わせない場合は、下の ESR 主張の前提でテンプレートの妥当性を要求する。
     - `Init` にキャッシュの不変条件を足す。今の `Init`（`Esr.lean:1490-1494`）はキャッシュを制約しない。
     - レプリカ 1 以上の初期状態、または非空性の証人定理で用いる仕事のある目標・遷移述語を定義する（[[0057]] のとおり `spec_is_realizable` を残して別の証人定理を足す形でもよい）。
     - 以上の変更で RoC の進捗に要る公平性の仮定（および環境干渉の有界性などの仮定が必要な仕様についてはその仮定）を、`Spec`・`OpenWorkloadSpec`・`OpenPlacementSpec` のうち該当する仕様に明示する（閉じた `Spec` を弱公平性のみで閉じる [[0055]]・開いた仕様にのみ環境予算を置く [[0056]] の形を含む）。
   - `Statements/Esr.lean`（主張）
     - `workload_guarantee`・`placement_guarantee` を調整核の出力について述べる形にするか、そうした定理を足す。形の例は、キャッシュの不変条件のもとでの `reconcileWorkload snap = .ok acts → ∀ act ∈ acts, inScope (workloadControllerScope [cfg.tenant]) act.toRequest = true` である。
     - `spec_is_realizable` を (c) の 3 条件を結論に含む形に強めるか、あるいは `spec_is_realizable` は仮定の無矛盾性として現行のまま残し、(c) の 3 条件に加えて実 CAS 競合を含む非 stutter の証人と機械閉包の検査を専用の保護定理として足す（後続の [[0057]] は後者を採る）。
     - `two_layer_composed_core_esr` の `scopesDisjoint` の連言は、外すか、非干渉の導出に使う前提に移す。
   - `comparator.json`：定理を足すか名前を変えたら、その名前を登録する。

4. **条件が揃うまで、[[0039]] を実装済みとして挙げる文書に限定を付ける。**
   - 対象は次の 3 か所である。`AGENTS.md:31`（実装済みの一覧）、`core/drt/AGENTS.md:26`（`esr` スイートの範囲「RoC 判定」）、`core/controller/AGENTS.md:7`（「1 対 1 照合」）。
   - 限定の文面は「故障停止後の原子的な逐次モデルでの ESR。CAS 版競合と古いキャッシュの下での ESR は未証明（ADR 0046）」を基本とする。DRT の比較範囲と `DecideRetry` の位置づけも実態に合わせて書く。
   - [[0018]] 決定 6 の判定記録で [[0039]] を引くときも、同じ限定を付ける。限定つきの主張で G0 の決定 6 を満たすとみなすかは本 ADR では決めず、ゲートを判定するときにユーザーが決める。
   - (a)〜(e) を満たすモデルと主張の改定は、それ自体を後続の ADR として起票する。その ADR が全条件の充足を実行結果つきで示し、本 ADR を `supersedes` したときに限定を外す。

## 根拠（調査結果・出典）

### 1. 故障停止後は原子的な逐次モデルになる

- `wlEnqueueStep`（`spec/Nayutar/Esr.lean:1284-1293`）と `plEnqueueStep`（`Esr.lean:1296-1306`）は、ガードの最初の連言が `s.faultsStopped = false` である。キャッシュ（`wlCache`・`plCacheUnits`・`plCacheNodes`）を読む遷移はこの 2 つだけである（`Esr.lean:1287,1299-1300`。他の出現は watch 同期の `1268-1273` と初期状態の `1477-1479`）。したがって故障停止後は、キャッシュの中身がどの手にも影響しない。
- 故障停止後に働く書き込みは `wlRoCStep`（`Esr.lean:1329-1336`）と `plRoCStep`（`Esr.lean:1340-1347`）である。ガードは `faultsStopped = true ∧ inFlight = []` で、同じ状態 `s` のストアから `reconcileWorkload (storeWlSnap s)` を計算し、`applyWorkloadAction s act = some s'` でそのまま適用する。読みと書きの間に他の手が入らないので、この手では CAS 版の不一致が起こりえない。
- 故障を起こす手 `faultStep`（`Esr.lean:1210-1236`）は、すべて `faultsStopped = false` を前提とする。故障停止後は目標の変更もクラッシュも無い。`Actor.external` の要求は、配送で捨てられるだけである（`Esr.lean:1264-1265`）。[[0039]] 決定 2 の仮定 (iv)「対象外コントローラに対する Rely」は、「故障停止後に対象外の書き手はいない」という、より強い仮定に置き換わっている。
- 収束の証明は、送信中の要求の個数を順位にして袋を空にし（`spec/Nayutar/Proofs/Esr.lean:3183-3222`）、そのあと `inFlight = []` を保ったまま RoC の手だけを数える。発行の手の場合分けは、`faultsStopped` の矛盾で閉じている（`Proofs/Esr.lean:3191`）。
- 故障停止前に積まれた要求が配送時に CAS 版の不一致になると、モデルは要求を捨てて回数を 1 増やす（`Esr.lean:1246-1250,1256-1260`）。再読込・再評価・再試行の手順はモデルに無い。
- `wlCASConflictStep`（`Esr.lean:1309-1312`）と `plCASConflictStep`（`Esr.lean:1314-1317`）のガードは、クラッシュしていないことと `decideRetry .casConflict = .retryCAS` だけで、遷移は回数を増やすだけである。後者は `decideRetry` の定義（`Esr.lean:146-149`）から `rfl` で真になる閉じた命題である。送信中の要求が 1 つも無い `initState cfg` からこの手が成り立つことを、`example` で確かめた（実行記録）。
- `Spec`（`Esr.lean:1517-1527`）が弱公平性を課すのは、配送・再起動 2 つ・watch 同期 2 つ・RoC 2 つの 7 つである。発行と CAS 競合の手には課していない。

### 2. Guarantee 定理はガードで成り立つ

- `inScope` は、要求を記録する遷移のガードすべてにある。`deliverReqStep`（`Esr.lean:1245,1255`）、`wlEnqueueStep`（`1288`）、`plEnqueueStep`（`1301`）、`wlRoCStep`（`1335`）、`plRoCStep`（`1346`）である。`workload_guarantee`・`placement_guarantee` の証明（`Proofs/Esr.lean:3113-3135`）は、不変条件 `ReqsInScopeInv`（`Esr.lean:1081-1087`）を `reqsInScopeInv_preserved`（`Proofs/Esr.lean:1502`）で保存するだけで、調整核の出力に触れない。
- 調整核について意味のある補題 `reconcileWorkload_inScope`（`Proofs/Esr.lean:1212`）は `private` で、収束の証明の中でストアのスナップショットに対してだけ使われる（`Proofs/Esr.lean:2137-2140`）。この補題は、スナップショットの全ユニット名が DNS サブドメインであること（`hUnits`）を前提に取る。ストアについては `StoreWellFormed`（`Esr.lean:1070-1078`）がこれを与えるが、キャッシュについてはどこでも与えていない。`Init`（`Esr.lean:1490-1494`）はキャッシュを制約しない。
- この前提が崩れる入力では、調整核は範囲外の要求を出す。名前が `Bad_Unit` のユニットを含むスナップショットに `reconcileWorkload` を適用すると、`[(delete, Bad_Unit, in_scope=false), (updateStatus, web, in_scope=true)]` を返した（実行記録）。モデルでは、この delete は `wlEnqueueStep` のガードで弾かれて記録されないので、Guarantee 定理は成り立ったままになる。2026-11-30 の追加確認で、Go の `ReconcileWorkload` も余剰の `"Bad_Unit"`（`replicas=0`）および 252 バイトの workload 名（子ユニット名 254 バイト、`replicas=1`）に対して同じく `ok=true` で `in_scope=false` の要求を返すことを確かめた（Go 側も同じバグを持つ）。
- `workloadGuaranteeStep` の第 2 項（`Esr.lean:1399-1400`）も、ほぼ空振りしている。workload が収束済みで送信中の要求が無い状態では、RoC の調整核は空列を返し（`Proofs/Esr.lean:1785-1787`）、発行は故障停止で無効になる（`Proofs/Esr.lean:1783`）。この項の前提を満たす workload の手は残らず、残るのは stutter（`Proofs/Esr.lean:1778`）だけである。

### 3. 非空性の証拠が自明

- `spec_is_realizable`（`Proofs/Esr.lean:3679-3731`）の証拠は `fun _ => initState cfg` である。`initState`（`Esr.lean:1460-1488`）は `replicas := 0`・`units := []`・`faultsStopped := true` で、送信中の要求を持たない。各段は stutter で（`Proofs/Esr.lean:3686-3687`）、弱公平性はすべて「手が無効」で満たしている（`Proofs/Esr.lean:3690-3731`）。
- この実行列では、レプリカ 1 以上の目標 `d` について `□ workloadDesiredStable cfg d` が成り立たない。`workload_core_esr` 以下の含意は、前提が偽のまま真になる。仮定どうしの矛盾は排除できているが、仕事のある目標で ESR が空虚でないことは示していない。
- 計算による参考の確認として、`replicas := 2`・退避可能なノード 1 つの状態から RoC を貪欲に回した。7 手で workload と placement の順位がどちらも 0 になり、どちらの RoC も無効な不動点に着いた。これは `#eval` による確認であり、証明ではない。

### 4. DRT の比較範囲と、Go と Lean の食い違い

- 比較する欄は、`core/drt/esr_drt_test.go:244-258` の `esrActionWire`、`1914-1968` の `compareEsrAction`、Lean 側の `spec/Nayutar/Drt/Esr.lean:361-383` で決まる。unit spec のうち比べるのは `owner` と `image` だけで、command・args・env・mounts・workingDir・restart・stopGraceMs・backoff 系・refs は比べない。葉パスと status パスは、`in_scope` の真偽を通してだけ比べる。
- 生成器は妥当な入力しか作らない。image は 3 つの固定値（`esr_drt_test.go:291`）、restart は妥当な 4 値、mount の source は `/host/data` 固定である（`753-798`）。葉パスは 5 つの固定パスから選ぶ（`1290-1298`）。
- 生成器の外で、次の 5 種類の Go–Lean 食い違いを再現した（最初の 2 件は 2026-11-28、残る 3 件は 2026-11-30 にビルド済み `spec/.lake/build/bin/nayutar-drt esr` に対する実測で確認）。
  - 不正なテンプレート（空の image、restart `"sometimes"`、source が空の mount）：`nayutar-drt esr` は 3 件とも `apply` と `updateStatus` を返した。Go の `ReconcileWorkload` は 3 件ともエラーを返した（`core/controller/workload.go:50-53` から `core/work/schemas.go:305,349,325`）。スキーマが入力を拒否するので本番では届きにくい。それでも Lean の ESR は、Go が収束しない入力についても収束を主張している。
  - 葉パスのセグメント `["spec","placement",""]` と `["spec","placement","$x"]`：`nayutar-drt esr` の `in_scope` は 2 件とも `ok: true` だった。Go の `InScope` は 2 件とも範囲外とした（`core/resource/ownership/path.go:47-50` の `IsEntranceSpecPath` が `31-44` の `ValidatePath` を呼ぶ）。Lean の `isEntranceSpecPath`（`Esr.lean:238-241`）はセグメントを検査しない。対照の `["spec","placement","node"]` は両方とも範囲内だった。
  - `desiredUnitLeafPaths` の `mounts`（および他テンプレート欄）欠落（`Esr.lean:668-676`）：`mounts` に鍵 `"$mnt"`（`Source="/host/a"`, `Destination="/data"`）を含むテンプレートを与えると、Go の `ReconcileWorkload` は `Action.ToRequest()` → `core/controller/scope.go:272`（`ownership.ProjectDeclaration`）が `spec/template/mounts/$mnt/source` を射影して `in_scope=false` とするのに対し、Lean の `desiredUnitLeafPaths` は `owner`・`image`・`env`・`refs` のみを出して `mounts`（および `command`・`args`・`workingDir`・`restart`・`stopGraceMs`・`backoff*`）を落とすため `in_scope=true` を返した。したがって `inScope` のセグメント検査だけを直してもこの食い違いは残る。
  - `reconcileWorkload` における env 鍵 `"$SECRET"`（`Esr.lean:673,238`）：`env = {"$SECRET": "1"}` を与えると Go・Lean とも `ok=true` で要求を返すが、`action[0]` の `in_scope` が Lean では `true`、Go では `false` になった。
  - `inScope` の `RefProof` 検査における `pf.source` 同一性検査の欠落（`Esr.lean:293-299`）：Go の `checkRefProof`（`core/controller/scope.go:343`）は `envelope.Object(proof.SourceDoc)`（`core/resource/envelope/envelope.go:83-85`）を通じて `group`・`kind`・`name` の 3 つすべてを検査するのに対し、Lean の `inScope` はいずれも検査しない。非主担当種別 `core/configmap/app-cfg` の `get` に `RefProof{source.name = "BAD_SOURCE", backRefPresent = true, sourceRefsTarget = true}` を与えた場合、および `Preset: "custom"` のスコープで `primary_kinds` に不正な `group`/`kind`（`"BAD_GROUP"`/`"BAD_KIND"`）と妥当な `source.name = "valid-name"` を与えた場合の双方で、Lean は `ok=true`、Go は `ok=false` になった。したがって `isGroup pf.source.group && isLabel pf.source.kind && isSubdomain pf.source.name` のすべてが要る。

### 5. `DecideRetry` は本番の経路に無い

- Go の `DecideRetry`（`core/controller/reconciler.go:125-135`）を呼ぶのは、`core/controller/controller_test.go:228-235` と `core/drt/esr_drt_test.go:1630` だけである（`grep -rn "DecideRetry(" --include=*.go`）。本番の `handleWriteError`（`core/controller/roc.go:669-670`、2026-11-28 時点は `:668-669`）は `ClassifyWriteError`（`roc.go:41-52`、同 `:40-51`）を使い、誤りを `ErrorClass` に分けずに直接 disposition を返す。
- Lean の `applyWorkloadAction` は、CAS 版の不一致のほかに、既存オブジェクトへの作成（`Esr.lean:956-957`）、対象が無いとき、spec や status が無いときにも `none` を返す。`deliverReqStep` はそのすべてを CAS 版競合として扱う（`Esr.lean:1246-1250`）。一方 `core/controller/AGENTS.md` は、`resource.ErrExists` を絶対に再試行しない類に挙げている。kisage の意味的衝突（`K201`）を生む遷移は、Lean のストアモデルに無い。
- `core/drt/AGENTS.md:26` は `esr` スイートの範囲を「RoC 判定」と書き、`core/controller/AGENTS.md:7` は「1 対 1 照合」と書く。実際に照合しているのは、本番から呼ばれない `DecideRetry` の表引きである。

### 6. 細部

- `temporal_core_composition`（`spec/Nayutar/Temporal.lean:373-388`、主張は `Statements/Esr.lean:24-34`）は、2 つの `CoreSpec` についての rely-guarantee の前置帰納法（`rely_guarantee_induction`、`Temporal.lean:342`）である。スコープ非交と活性依存の非巡回は前提に無い。非巡回な活性の合成は、保護されていない補題 `leadsTo_acyclic_compose_with_env`（`Temporal.lean:399-411`）が担う。
- `two_layer_composed_core_esr` の結論の `scopesDisjoint ... = true`（`Statements/Esr.lean:68`）は、`two_layer_scopes_disjoint`（`Proofs/Esr.lean:970-972`、`rfl`）で閉じる独立の計算であり、他の結論の導出に使われない。2 つのコントローラが互いの欄を壊さないことは、`applyPlacementAction`（`Esr.lean:1015-1058`）が葉パスを見ずに固定の欄だけを書き換える作りから来ている。
- `placementMatched`（`Esr.lean:1133-1136,1148-1149`）は、退避許可（`evictable`）の無いノード上の配置を、ノードが NotReady でも配置済みとみなす（`shouldEvictPlacement`、`Esr.lean:653-659`）。[[0039]] の「非退避の `ready` ノードへ配置」より弱い。Go の判定（`core/work/bridge.go:185-195` の `ShouldEvictPlacement`）とは一致している。NotReady のノード上のユニットで `placementRank` が 0 になる例を、`decide` で確かめた。
- `Temporal.lean` は 411 行で、[[0039]] の見積り（約 150〜250 行）を超える。正しさには影響しない。
- `core/sim/clustersim/controller_clustersim_test.go` の CAS 競合は、上限つきの乱数注入である（`107` で 8 回まで、`135` で 10 回まで）。reconcile のパスは、1 つのイベントの中で workload と placement を順に実行する（`356-393`）。2 つのコントローラの書き込みが本当に交錯する競合は作っていない。[[0039]] が過大な進捗仮定の裏取りに挙げた試験は、その役を果たしていない。

### 実行記録（2026-11-28）

- `(cd spec && lake comparator)`：終了コード 0、`Lean default kernel accepts the solution`、`Your solution is okay!`。
- `go build -o <一時ディレクトリ>/cpt ./cmd/check-protected-theorems` のあと実行：終了コード 0。
- リポジトリ外の一時ファイルを `(cd spec && lake env lean <一時ファイル>)` で読ませ、9 定理の `#print axioms` を出した。すべて `[propext, Classical.choice, Quot.sound]` だった。
- 同じ方法で、次の `example` と `#eval` を通した。故障停止後に `wlEnqueueStep`・`plEnqueueStep` が成り立たないこと。`initState` から `wlCASConflictStep` が成り立つこと。NotReady のノードで `placementRank` が 0 になること。`Bad_Unit` を含むスナップショットへの `reconcileWorkload`。`replicas := 2` からの RoC の貪欲な実行。
- `spec/.lake/build/bin/nayutar-drt esr` に、不正なテンプレート 3 件と葉パス 3 件の JSON を標準入力で与えた。
- リポジトリ外の一時 Go モジュール（`replace` でこのリポジトリを参照）で、同じ入力を `controller.ReconcileWorkload` と `controller.InScope` に与えた（`go test -run 'TestReconcileWorkloadInvalidTemplateDiverges|TestInScopeInvalidSegmentDiverges'`）。
- 2026-11-30 の追加確認：リポジトリ外の `go test -overlay` からビルド済み `spec/.lake/build/bin/nayutar-drt esr` を直接駆動し、上記 3 件の新規 Go–Lean 食い違い（`"$mnt"` mount 鍵、`"$SECRET"` env 鍵、`RefProof.source.name = "BAD_SOURCE"` およびカスタムスコープ上の不正な `RefProof.source.{group,kind}`）と、余剰 `"Bad_Unit"`・252 バイト workload 名に対する Go `ReconcileWorkload` の挙動（`ok=true`、`in_scope=false` の要求を出力）を実測した。

### 確かめていない範囲

- etcd を相手にする DRT と、全体の試験スイートは、本 ADR のためには実行していない。
- 故障停止前の段階を含む、自明でない実行列を Lean で形式的に構成してはいない。
- (a) で要る公平性・有界性の仮定が、Anvil・Welder の論文の仮定と比べてどうか。一次文献は本 ADR のために開いていないので、議論はリポジトリの事実だけにもとづく。

## 検討した代替案

- **[[0039]] を `supersedes` で丸ごと置き換える**：訂正が DocDag の辺として最も目立つ。しかし [[0039]] の決定 1・2・4 は正しく実装されている（`Temporal.lean` は import を持たず、モデルは DRT と共有され、保護と公理の制約も守られている）。置き換えると、これらを新しい ADR で言い直す必要がある。また、決定 3 の目標（CAS 版競合と古いキャッシュの下での ESR）そのものは取り下げない。誤っているのは「何が確立したか」の読み方であって、決定ではない。そのため置き換えではなく、訂正と条件を定める ADR にする。
- **ADR を書かずに、モデルと証明を直すことだけで済ませる**：手順が短い。しかし必要な変更の大半はユーザーが所有するモデルと主張にかかり、エージェントには書けない。ユーザーが直すまでの間、[[0039]] と `AGENTS.md:31` を読む人は過大な主張を前提にする。モデルの意味の変化は `lake comparator` が検出しないので、黙ってモデルを変えること自体が、レビューを経ない主張の変更になる。
- **条件を付けずに [[0039]] の読み方だけを弱める（新しい ADR、または [[0039]] の末尾への追記）**：末尾への追記は `--immutable-since` の検査も通る。しかし、いつ強い主張に戻してよいかの基準が残らない。たとえば発行の手だけを故障停止後にも有効にした小さな変更で、また「CAS 版競合の下での ESR」と書かれかねない。[[0039]] の末尾への追記は、別の時点の判断を accepted の記録に混ぜることにもなり、ユーザーが受け入れる単位としての status を持たない。
- **clustersim と DRT の経験的な結果を、強い主張の裏付けとみなす**：証明を足さずに済む。しかし clustersim の競合は上限つきの注入で、パスは逐次に走る。DRT は出力の一部しか比べず、食い違う入力もある。どちらも証明ではなく、[[0003]] 決定 3 と [[0018]] 決定 6 は Lean 上の証明を求めている。
- **9 定理は何も確立していないとみなし、[[0039]] を実装済みの一覧から外す**：誤読の余地が最も小さい。しかし訂正が行き過ぎる。証明は `lake comparator` を通っており、汎用の時相規則、原子的な逐次モデルでの ESR、`Spec` の無矛盾性は正しい事実である。強いモデルの証明を組むときの部品にもなる。

## 影響とトレードオフ

- **得るもの**
  - 後続の設計とゲートの判定が、証明済みの内容だけに寄りかかる。
  - 強い主張に戻す基準が (a)〜(e) として明示され、レビューで 1 つずつ確かめられる。
  - ユーザーが行う主張とモデルの変更が列挙され、エージェントとの分担がはっきりする。
- **失うもの**
  - [[0018]] 決定 6 の判定で「CAS 版競合と古いキャッシュの下での ESR」を引けない。G0 の判定が遅れる可能性がある。
  - 3 つの文書に限定を書き足す手間と、それを保つ手間が増える。
  - 強いモデルでは読みと書きの間に他の手が入るので、証明は大きく増える。今の `Proofs/Esr.lean` は 3,733 行であり、どれだけ増えるかは見積もっていない。
- **引き受けるリスク**
  - (a) の進捗は、一般には弱公平性だけでは閉じない。2 つのコントローラは同じ `unit` の版を共有し、placement の書き込みは版を進め（`Esr.lean:1027`）、workload の更新は版の一致を求める（`Esr.lean:976`）。互いの版を無効にし続ける実行を除くには、公平性か競合回数の有界性の仮定が要る。その仮定が強すぎれば、今回と同じ問題が仮定の形で戻ってくる。対策として、仮定を `Spec` に明示し、後続の ADR が Go の再試行の上限と再投入（`DefaultMaxImmediateRetries = 5`、`ErrConflictBudgetExhausted`）と突き合わせて正当化する。
  - (b) を進めると、到達可能なキャッシュの上で調整核が範囲外の要求を出すことがわかり、Go 側の修正も要る可能性がある（2026-11-30 の確認で、余剰の `"Bad_Unit"` と 252 バイトの workload 名について Go 側も `in_scope=false` の要求を出すことが判明した。workload 名の長さ上限は後続の [[0071]] で扱う）。
  - (d) でテンプレートの食い違いを ESR の前提で解消すると、主張の対象が妥当な入力に狭まる。その狭まりは主張の文面に書く。
  - 限定の文面が、条件を満たす前に文書から消されるおそれがある。限定を外すのは本 ADR を置き換える後続の ADR だけとすることで防ぐ。
- **今後の検証ゲート**（後続の ADR が条件の充足を示すときに通すもの）
  - `(cd spec && lake build)`、`cmd/check-protected-theorems`、`(cd spec && lake comparator)`（`sorry` 0・許容 3 公理のみ）。
  - `go test -tags drt ./core/drt` の `esr` スイート。件数は PR 1,000・`main` 10,000（`.github/workflows/drt.yml:94,99`）とし、比較する欄を広げ、変異検出もその欄に広げる。
  - `core/sim/clustersim` で、2 つのコントローラの書き込みが交錯する競合を作る試験。
  - `docdag validate && docdag lint --strict`。

## 関連ADR

- [[0039]]：訂正の対象。決定 1・2・4 は有効のまま、決定 3 の 9 定理が確立したとみなす内容を本 ADR で限る。
- [[0003]]：ESR を Lean 4 の抽象状態機械で証明し、Welder の 2 原則を取り込む方針を定める。
- [[0017]]：主張と証明の分離、`lake comparator`、DRT の枠組みを定める。エージェントが証明だけを書く分担の根拠である。
- [[0018]]：G0 の決定 6（Lean 4 上の ESR 証明）を定める。限定つきの主張でこれを満たすとみなすかは、判定時にユーザーが決める。
- [[0021]]：定理の主張の信頼の根と、サーバ側での保護を定める。
- [[0032]]：`core/sim/clustersim` を定める。並行競合を作る試験はこの基盤の上に置く。
- [[0038]]：`InScope` の rely-guarantee と CAS 限定 RoC の SDK 契約を定める。(e) の再試行判定の基準である。
- [[0042]]：`Esr.lean`・`Temporal.lean` を含む、主張の推移的 import 閉包の保護を定める。モデルの変更をユーザーが行う根拠である。
- [[0052]]・[[0067]]：既存オブジェクトへの作成に対する作成専用前提と CAS 版競合の分類、およびストア全体の単調な版を定める後続 ADR。決定 2(e)・決定 3 の分類はこれらの契約と一致させる。
- [[0055]]・[[0056]]・[[0072]]：閉じた 2 層モデルの弱公平性のみからの収束、開いた仕様の環境干渉予算、および `inFlight` 袋に代わるコントローラ単位の呼び出し規律を定める後続 ADR。決定 2(a)・決定 3 はこれらの実現形を許容する。
- [[0057]]：非空性について、`spec_is_realizable` を無矛盾性として残しつつ機械閉包の検査と実 CAS 競合を含む非 stutter の証人定理（`esr_spec_witness`）を追加する後続 ADR。
- [[0071]]：派生ユニット名が常に有効なオブジェクト名となるよう workload 名を 59 バイトに制限する後続 ADR。
