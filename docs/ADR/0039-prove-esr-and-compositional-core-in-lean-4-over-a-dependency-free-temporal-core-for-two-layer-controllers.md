---
title: 外部依存のない Lean 4 時相核の上で 2 層コントローラの ESR と合成 CORE を証明する
status: accepted
date: 2026-11-28
depends-on: ["0002", "0003", "0017", "0018", "0021", "0032", "0037", "0038", "0042"]
---

# 0039: 外部依存のない Lean 4 時相核の上で 2 層コントローラの ESR と合成 CORE を証明する

## コンテキスト

[[0003]] 決定 3 は「ESR（Eventually Stable Reconciliation）は Lean 4 上の抽象状態機械で証明し、Go コード上では証明しない」と定め、[[0018]] 決定 6 はこれを G0 の合格条件に含めている。[[0017]] 決定 7 は、ESR の抽象状態機械と証明を対象コントローラの設計と合わせて起票するとして後続に送っていた。現在までに `spec/comparator.json` に登録された 88 個の保護定理はすべて安全性・決定性・往復一致の性質であり、無限実行列上の活性（liveness）および複数コントローラの合成収束（CORE）は未証明である。

[[0037]] で G0 の 2 層リソース種別（`work.nayutar/workload` と `work.nayutar/unit`）が、[[0038]] で Welder の 2 原則（要求中心 rely-guarantee と CAS 限定 RoC 抽象）を備えたコントローラ SDK 契約が定まった。この上で Lean 4 の ESR 証明を設計するにあたり、次の 4 つの制約と落とし穴を正面から解決する必要がある。

- **Lean 4.35.0・Mathlib 不使用・`lake comparator` との適合**：`spec/lean-toolchain` は `leanprover/lean4:v4.35.0`、`spec/lakefile.toml` の外部依存は `kisage v0.1.2` のみで Mathlib を含まず、`spec/comparator.json` の許容公理は `propext`・`Quot.sound`・`Classical.choice` の 3 つに限定されている。重い外部依存（Mathlib 依存ライブラリ等）を入れると、`spec/lakefile.toml` の保守負荷と CI のビルド・`lake comparator` のサンドボックス実行時間が跳ね上がる。
- **有限収束と無限実行列 ESR の差**：依存先の `kisage v0.1.2`（`spec/.lake/packages/kisage/Kisage/Convergence.lean`）が証明しているのは独立葉に対する 1 段・2 段の有限実行収束と順位関数の候補定義までであり、障害・遅延・古い watch 観測・並行競合・弱公平性を含む無限実行列上の ESR ではない（`kisage` ADR 0005 も Phase 5 に残している）。
- **証明モデルと Go 実装の乖離防止**：Go コード自体は証明しない（[[0003]] 決定 1）ため、ESR の抽象状態機械が Go コントローラと無関係な別物になると、証明が実装の品質保証に効かない。
- **活性定理特有の「空虚な充足（Vacuous Spec）」リスク**：時相論理の ESR 定理は `∀ tr, Spec tr → ...` の含意形をとる。遷移関係・故障鎮静・弱公平性・`Rely` の仮定同士が矛盾して `Spec tr` を満たす実行列が存在しない場合、ESR 定理は空虚に証明できてしまい、`lake comparator` でも検出できない。

本 ADR は、外部依存ゼロの Lean 4 時相核の設計、計算可能 `reconcile` 核と非同期環境を分離する 2 層モデル構成、保護対象とする ESR・合成 CORE・非空性定理の範囲を定める。保護対象モデルの推移的 import 保護の強化は [[0042]] で独立に定める。

## 決定

1. **外部依存を追加せず、Lean 4.35.0 標準ライブラリのみで最小の時相論理核 `spec/Nayutar/Temporal.lean` を定義する。**
   - `spec/lakefile.toml` に Mathlib・`LeanLTL`・`Veil`・`Lentil` などの外部依存を追加しない。
   - `spec/Nayutar/Temporal.lean`（約 150〜250 行、クリーンルーム実装）に、TLA 式の無限トレース意味論と最小限の再利用可能規則を定義する。
     - 型と演算子：`Trace (S : Type) := Nat → S`、`TempPred (S : Type) := Trace S → Prop`、`suffix tr k := fun n => tr (n + k)`、`always P`（$\square P$）、`eventually P`（$\Diamond P$）、`leadsTo P Q`（$P \rightsquigarrow Q \equiv \square(P \to \Diamond Q)$）、`liftState p`、`liftAction a`、`enabled a s := ∃ s', a s s'`、`weakFairness a`（$\square\Diamond\neg\text{enabled}(a) \lor \square\Diamond a$）。
     - 証明規則（すべて `propext`・`Quot.sound`・`Classical.choice` のみ、`sorry`・`native_decide` 不使用）：Lamport の弱公平性規則 `wf1`、`leadsTo` の反射律・推移律・選言律・含意弱化・`always` 結合則（`leadsTo_combine_always`：`P ↝ □Q1` と `P ↝ □Q2` から `P ↝ □(Q1 ∧ Q2)`）、`Nat` 順位関数による整礎帰納法 `leadsTo_nat_rank`、安定化規則 `stable_leadsTo_always`（`P ↝ Q` と安全保存から `P ↝ □Q`）。
     - 汎用 **CORE 合成メタ定理（`core_composition`）**：コントローラ集合 $S_1, S_2$ が互いに非交な要求スコープを持ち、一方の `Guarantee`（発行要求がすべて自スコープ内）が他方の `Rely`（外部から自スコープへの干渉要求なし）を放電し、活性依存が非巡回であるとき、個別の CORE 証明から合成系 $S_1 \cup S_2$ の CORE を導く定理。

2. **ESR モデルを「DRT 対象の計算可能 `reconcile` 核」と「非同期環境遷移関係」の 2 層で `spec/Nayutar/Esr.lean` に構成する。**
   - **第 1 層（計算可能・決定論的ステップ核）**：[[0037]]・[[0038]] の 2 層コントローラ（`workload` コントローラと `unit-placement` コントローラ）の純粋な調整関数（観測スナップショットから発行すべき要求列を計算し、RoC 判定と kisage 非再試行判定を行う計算可能関数）および `InScope` 検査関数を定義する。
   - **DRT 結合（`nayutar-drt esr`）**：第 1 層の計算可能関数をそのまま `spec/Nayutar/Drt/Esr.lean` 経由で `nayutar-drt` に公開し、Go 実装（`core/controller` の純粋調整核）と PR 1,000 ケース・`main` 10,000 ケースおよび変異検出試験で 1 対 1 照合する。証明モデルと DRT モデルを同一の Lean 定義に統一し、転記乖離を構造的に防ぐ。
   - **第 2 層（非同期環境と時相仕様 `Next` / `Spec`）**：第 1 層と同一の計算可能関数を、次の要素を持つ非同期状態機械 `Next : ClusterState → ClusterState → Prop` に組み込む。
     - 単一オブジェクト CAS `ModRev` を持つ線形化可能ストア（`workload`・`unit`・`/sys/nodes/*`、同一 `unit` の `o/` キーを `spec/template`・`spec/placement`・`status` が共有する構造を忠実に表す）。
     - 遅延・古いリビジョンを返しうる watch / スナップショットキャッシュ。
     - 欠落・遅延・重複・順序逆転を許すインフライト要求バッグ。
     - コントローラのクラッシュ再起動、および [[0038]] の CAS 競合限定 RoC 抽象（一過性 `ModRev` 競合のみ再読込・再評価・再試行し、kisage 意味的衝突時は非再試行）。
     - 仮定（`Spec`）：(i) 目標状態（`workload` 宣言および健全ノード集合）の最終的安定 $\square\,\text{desiredStable}(d)$、(ii) 故障の最終的鎮静（任意有限回のクラッシュ・欠落の後に故障が止む）、(iii) ネットワーク配送・watch 再同期・コントローラ行動・RoC 進捗の弱公平性 $\text{WF}$、(iv) 対象外コントローラに対する `Rely` 安全不変条件。

3. **保護対象定理（`spec/Nayutar/Statements/Esr.lean` と `spec/comparator.json`）に、単体 ESR・2 層合成 CORE・非空性の 4 類を固定する。**
   - **時相核・合成メタ定理**：`wf1`・`leadsTo_nat_rank`・`core_composition` の健全性定理。
   - **単体 CORE 定理と `Guarantee` 安全不変条件**：
     - `workload` コントローラ：発行要求がすべて `InScope(workload, req)` を満たす安全性（`workload_guarantee`）、および `Rely` 下で目標 `workload` 仕様が安定すれば最終的に対応 `unit` 群の作成・テンプレート一致・余剰削除と `workload/status` 一致に到達し安定保持すること（`workload_core_esr`：$\forall d.\; \square\,\text{desired}(d) \rightsquigarrow \square\,\text{matched}(d)$）。
     - `unit-placement` コントローラ：発行要求がすべて `InScope(unitPlacement, req)` を満たす安全性（`placement_guarantee`）、および `Rely` 下で `unit` 集合と `/sys/nodes/*` の `ready`/`evictable` 状態が安定すれば最終的に全 `unit` が非退避の `ready` ノードへ配置され `evictable = true` ノード上の配置が解消して安定保持すること（`placement_core_esr`）。
   - **2 層合成 CORE 定理（`two_layer_composed_core_esr`）**：`workload` コントローラと `unit-placement` コントローラが同一 `unit` の `o/` キー上で並行実行し CAS 版競合と RoC を伴う合成系において、互いの `Guarantee` で `Rely` を放電し、合成系全体の ESR（目標 `workload` が全 `unit` の健全ノード配置と整合状態へ収束し安定保持）を満たすこと。
   - **非空性（Non-vacuity / Realizability）定理（`spec_is_realizable`）**：`∃ tr : Trace ClusterState, Spec tr`（遷移関係・弱公平性・故障鎮静・Rely・初期条件をすべて満たす具体的な無限実行列の存在）を保護定理に必ず含め、仮定の矛盾による空虚な真を排除する。

4. **証明の配置・公理制約・モデル保護の境界を既存の定理保護機構に統合する。**
   - 主張はユーザー所有の `spec/Nayutar/Statements/Esr.lean`（および `spec/Nayutar/Statements.lean` からの import と `spec/comparator.json` への登録）、証明本体はエージェントが記述可能な `spec/Nayutar/Proofs/Esr.lean` に置く（[[0017]] 決定 6）。
   - すべての証明は `sorry` なし・`native_decide` なし・許容 3 公理（`propext`・`Quot.sound`・`Classical.choice`）のみで通し、`cmd/check-protected-theorems` と `lake comparator`（bubblewrap サンドボックス有効）で検証する。
   - `Statements/Esr.lean` が import する `spec/Nayutar/Temporal.lean` と `spec/Nayutar/Esr.lean` は、[[0042]] の推移的 import 閉包保護の対象に含める。

## 根拠（調査結果・出典）

- **Anvil（OSDI '24）の ESR 定義と仮定**：
  - Xudong Sun et al., *"Anvil: Verifying Liveness of Cluster Management Controllers"*（USENIX OSDI '24, https://www.usenix.org/system/files/osdi24-sun-xudong.pdf , 発表ページ https://www.usenix.org/conference/osdi24/presentation/sun-xudong , リポジトリ https://github.com/anvil-verifier/anvil `osdi24` ブランチおよび抽出時相ライブラリ https://github.com/anvil-verifier/verus-tla , いずれも MIT）：ESR を $\text{model} \models \forall d.\; \square\,\text{desire}(d) \rightsquigarrow \square\,\text{match}(d)$ と定式化し、目標状態の最終的安定・任意有限回故障後の最終的鎮静（クラッシュ、メッセージ欠落/遅延/重複、stale 読み取り）・コントローラ行動の弱公平性（`WF1` と順位関数規則）の下で ZooKeeper・RabbitMQ・FluentBit の 3 オペレータの活性を証明している。Nayutar は Verus 依存を入れず（[[0002]] 決定 6）、この定式化思想を Lean 4 の標準論理上へクリーンルーム実装する。
- **Welder（SOSP '26）の CORE 合成仕様**：
  - Zhizhen Cathy Cai et al., *"Welder: Compositional Liveness Verification of Cluster Control Planes"*（SOSP '26, https://cathy-cai.page/pubs/welder26.pdf , DOI `10.1145/3830418.3843868`, https://github.com/anvil-verifier/anvil `sosp26` ブランチ, MIT）：TLA と要求中心 rely-guarantee を組み合わせた開仕様 CORE により、スコープ非交かつ非巡回依存なコントローラ集合（Deployment・ReplicaSet・StatefulSet・RabbitMQ）を個別に検証して合成できることを示した（検索要約による一次文献確認であり、論文内の厳密な式番号や個別補題名の直接引用は PDF 原文未開覧のため行わない）。
- **既存 Lean 4 時相論理ライブラリの評価（依存関係とライセンス）**：
  - `UCSCFormalMethods/LeanLTL`（ITP 2025, https://arxiv.org/abs/2507.01780 , https://github.com/UCSCFormalMethods/LeanLTL , BSD-3-Clause）：有限・無限トレースを統合した汎用 LTL フレームワークだが、Mathlib に依存するため、Mathlib なしの軽量 `spec/`（`lake comparator` 約 3 秒、[[0017]]）と両立しない。
  - `verse-lab/veil`（https://github.com/verse-lab/veil , Apache-2.0）および `verse-lab/Lentil`（https://github.com/verse-lab/Lentil , Apache-2.0）：`Lentil` は `coq-tla`/Iris 着想の LTL/TLA 証明基盤（`Lentil/Rules/LeadsTo.lean`）を備え、`Veil` は Lasso モデル検査・Lean-SMT と連携する。しかし外部パッケージへの依存追加と固定ツールチェーン `v4.35.0` への追従コストが大きく、`Lentil` 単体の Mathlib 依存有無も直接確認していない。必要な時相演算子と規則は ~150〜250 行で完結するため、外部依存なしの自前 `Temporal.lean` が信頼の根を最小に保てる。
- **内部不変条件（`kisage` との差分と `lake comparator` 公理互換性）**：
  - `spec/.lake/packages/kisage/Kisage/Convergence.lean`（Apache-2.0、手元確認）は `pathRank`（`0`/`1`/`2`）と単一葉の 2 段収束を証明しているが無限トレース・故障・公平性を持たない。本 ADR の `leadsTo_nat_rank` はこの順位関数アプローチを無限トレース上の弱公平性付き ESR へ自然に拡張する。
  - `spec/comparator.json` は `Classical.choice` を既に許可しているため、$\neg\square P \leftrightarrow \Diamond\neg P$ や `wf1` の背理法ステップに追加公理は要らない。一方 `native_decide` は `Lean.ofReduceBool` 等を導入して `lake comparator` に拒否されるため禁止する。
  - Cedar（https://arxiv.org/abs/2407.01688 ）および本リポジトリの既存 10 モデル（`WatchCache`〜`Netpol`）の実績どおり、計算可能モデルを DRT で Go 実装と照合する 2 層構成は追加の FFI や Go プログラム論理を要さず [[0003]] と完全整合する。

## 検討した代替案

- **`LeanLTL` または `Veil` / `Lentil` を `spec/lakefile.toml` に追加する**：既存の LTL タクティクや証明モードを利用できる。しかし Mathlib 導入や外部ツールチェーン追従により `lake build`・`lake comparator` のサンドボックス実行時間と信頼の根が大幅に肥大化し、`v4.35.0` との互換保守も増えるため採らない。
- **無限実行列の時相論理を使わず、`Kisage/Convergence.lean` のような有限ステップ収束だけで済ませる**：証明は大幅に短くなる。しかし故障・古い watch 観測・並行 CAS 競合・弱公平性の下での「いつまでも停滞せず収束し、収束後も壊れない」という ESR 本来の定義（[[0003]]・Anvil・Welder）を満たさず、[[0018]] 決定 6 の意図を矮小化するため採らない。
- **ESR の抽象状態機械を Go の調整論理とは独立した簡略化モデルだけで書く**：証明の自由度が上がる。しかし Go コントローラと DRT で結べないモデルになり、実装のバグが抽象モデルの証明と無関係にすり抜けるため、計算可能 `reconcile` 核を共有して `nayutar-drt` に接続する 2 層構成を採る。
- **非空性定理 `∃ tr, Spec tr` を保護対象に含めない**：定理数が 1 つ減る。しかし仮定の誤記で `Spec` が充足不能になっても全 ESR 定理が自明に通り、`lake comparator` も異常を検出できないため、非空性定理を必須の保護定理とする。
- **単一コントローラのみの ESR で止め、2 層合成 CORE を省く**：証明量が減る。しかし [[0003]] 決定 6 の Welder 原則（コントローラ間 rely-guarantee と版競合吸収の合成性）が形式仕様側で未検証のまま残るため採らない。

## 影響とトレードオフ

- **得るもの**：
  - 外部依存と追加公理を増やさずに、[[0018]] 決定 6 の Lean 4 ESR 証明と [[0003]] 決定 6 の Welder 合成原則（CORE）を `lake comparator` 保護下で機械検証できる。
  - 計算可能 `reconcile` 核を DRT と共有し、非空性定理を保護対象に含めることで、「実装と乖離したモデル」と「矛盾した仮定による空虚な証明」の両リスクを構造的に抑え込める。
- **失うもの**：
  - 非同期環境層（ネットワーク・クラッシュ・watch キャッシュ）と実 Go ランタイムの等価性自体は定理ではなく、`core/sim/clustersim`（[[0032]]）と Kubernetes 差分オラクル（[[0041]]）による経験的検証に依存する（[[0003]] の前提どおり）。
  - 自前 `Temporal.lean` には専用証明モード（Iris 風タクティク等）が無いため、証明は明示的な補題適用（`wf1`・`leadsTo_trans`・`leadsTo_nat_rank`）で記述する手間が残る。
- **引き受けるリスク**：
  - 共有 `o/` キー上の CAS 競合と RoC のモデル化において、弱公平性だけで進捗を閉じるための公平性仮定が強すぎると実環境との乖離を生む。モデル化した RoC の進捗仮定が過大でないことを、`clustersim` 上の敵対的競合注入（[[0038]]）で裏取りする。
  - 保護対象定理が追加されることで `lake build` と `lake comparator` の所要時間が若干増える（CI の最適化は [[0043]]・[[0044]] で扱う）。
- **今後の検証ゲート**：
  - 後続の実装で `(cd spec && lake build)`、`cmd/check-protected-theorems`、`(cd spec && lake comparator)`（`sorry` 0・許容 3 公理のみ）、`nayutar-drt esr`（PR 1,000 / `main` 10,000 ケース＋変異検出）、および `core/sim/clustersim` の 2 層コントローラ収束試験を通過させ、[[0018]] 決定 6 を満たす。

## 関連ADR

- [[0002]]：Go 中核・Lean 4 仕様および Verus/Anvil/Welder の非依存方針（決定 6）を定める。
- [[0003]]：ESR を Lean 4 の抽象状態機械で証明し、Go とは DRT で結び、Welder の 2 原則を取り込む方針を定める。
- [[0017]]：`Statements`/`Proofs` 分離、`lake comparator`、DRT 枠組みを定め、ESR 証明を後続へ送った ADR。
- [[0018]]：G0 合格条件の決定 6（Lean 4 上の抽象状態機械での ESR 証明）を定める。
- [[0021]]：定理主張の信頼の根と `main` ルールセット・常時起動 CI を定める。
- [[0032]]：非同期環境仮定を実 Go コード上で経験的に検証する `core/sim/clustersim` を定める。
- [[0037]]：本 ESR 証明の対象となる 2 層リソース種別 `workload`・`unit` を定める。
- [[0038]]：本 ESR/CORE モデルが形式化する `InScope` rely-guarantee と CAS 限定 RoC 契約を定める。
- [[0042]]：本 ADR で新設する `Temporal.lean`・`Esr.lean` を含む `Statements` の推移的 import 閉包を機械保護する ADR。
