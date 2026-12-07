---
title: G1 フルスケジューラのモデル検査器に Quint を選定し、バックエンド使い分け・非空虚性規則・ITF 差分検証契約を定める
status: proposed
date: 2026-12-06
depends-on: ["0002", "0003", "0021", "0032", "0044", "0078"]
---

# 0090: G1 フルスケジューラのモデル検査器に Quint を選定し、バックエンド使い分け・非空虚性規則・ITF 差分検証契約を定める

## コンテキスト

[[0002]] 決定 4 は、Nayutar のスケジューラ設計をモデル検査で検証する方針を定めたうえで、ツール選定（TLA+ または Quint）をスケジューラ実装着手前の別 ADR へ送った。続いて [[0078]] 決定 5 は、G1 フルスケジューラ（Gang / `PlacementGroup` の全数配置・階層トポロジ・LKAL 原生構造化デバイス要求・一括プリエンプション・テナント間公平キューイング）の実装着手前にツール選定 ADR を起票すること、およびモデル検査で少なくとも次の 3 性質を検証することを要求している。

- **(a)** Gang 配置における部分割当デッドロックの不在
- **(b)** プリエンプションと再配置の優先度単調性
- **(c)** キュー待機グループの飢餓不在（弱公平性下での進捗）

また、本決定は次の既存不変条件と運用規則に整合しなければならない。

- **オラクル中心・純粋核分離（[[0001]] 前提 6、[[0003]]、[[0078]] 決定 5）**：Go 実装コード自体は形式証明せず、外部作用を持たない純粋なスケジューリング核と `core/sim` 経由の実行外殻に分離し、モデル検査を「仕様文書だけの飾り」に終わらせず Go 純粋核と機械的に接続する必要がある。
- **Lean 4 パッケージの独立性（[[0002]] 決定 2、[[0021]]）**：`spec/` は独立した Lean 4 Lake パッケージであり、保護された定理主張と推移的 import 閉包（[[0042]]）の信頼の根を構成する。モデル検査のソースや Node.js / JVM ツールチェーンを `spec/` に混在させてはならない。
- **CI の常時実行と完全固定（[[0021]] 決定 4、[[0044]]）**：検証ゲートを担うワークフローは `paths:`・`if:`・`types:` フィルタを持たず全変更で走り、ダウンロード成果物は版と SHA-256 で固定され、`zizmor --pedantic` と `actionlint` を通過しなければならない。
- **未実行の検証を完了扱いしない（[[0048]]）**：本 ADR はツール選定と検証契約を定める段階にとどめ、Quint 仕様・CI ワークフロー・Go 実装はいずれも作成しない。

## 決定

G1 フルスケジューラのモデル検査器に **Quint**（Apache-2.0）を選定し、ツール版の固定・バックエンド使い分け・リポジトリ配置・ADR 0078 決定 5 の検査契約と非空虚性規則・Lean 4 および Go 純粋核との接続・将来の CI 要件・見直し条件を次のとおり定める。

### 1. ツール版の固定と再現可能な導入、バックエンドごとの役割境界

1. **採用ツールと初期固定版**：
   - 仕様言語・CLI として **Quint `v0.33.1`**（`github.com/quint-co/quint`、旧 `github.com/informalsystems/quint`、Apache-2.0）を初期基準版とする。あわせて記号バックエンドに **Apalache `v0.62.4`**（Apache-2.0、`v0.33.1` の既定版）、明示的状態バックエンドおよび直接実行経路に **TLA+ Tools (`tla2tools.jar`) `v1.8.0`**（MIT）を固定する（`v0.35.0` への先行引き上げ可否は本節末尾の未決事項としてユーザー判断を仰ぐ）。
   - CI および再現実行では浮動の `npm i @informalsystems/quint -g` や `quint verify` による無検証の自動ダウンロードを使わない。Node.js と JDK の版を固定したうえで、Quint は専用ツール設定の厳密な lockfile（整合性ハッシュ付き）または SHA-256 検証済みアーカイブから導入し、Apalache 配布物および `tla2tools.jar` は事前にダウンロードして `sha256sum --check` で検証したローカル配布物を使用する（具体的な SHA-256 値は CI ワークフロー導入時に確定・記録する）。

2. **バックエンドの能力境界と使い分け**：各バックエンドが「検証できること」と「検証できないこと」を次のように厳密に線引きする。

| バックエンド / 実行経路 | 検証できる性質クラス | 検証できないこと・使用上の制約 |
| --- | --- | --- |
| **内蔵シミュレータ（`quint run` / `quint test`、Rust バックエンド）** | ランダム有限トレース上の状態不変条件探索、具体例ユニットテスト（`quint test`）、到達可能性証人の高速確認、MBT 用 ITF トレース出力（`--mbt --out-itf`） | 網羅的状態探索・非有界安全性・時相論理および公平性（`quint run` は時相式を評価しない）。**(c) の合格根拠には使えない。** |
| **Apalache（`quint verify --backend=apalache`、SMT/Z3）** | ステップ上限 $k$ までの有界モデル検査（BMC）による状態・アクション不変条件検査、および `--inductive-invariant`＋`TypeOK` を用いた **非有界長に対する帰納的不変条件（安全性）の証明** | BMC は上限 $k$ を超える反例を見逃す。Apalache の時相・活性検査は有界 lasso 探索かつ実験的・部分的対応にとどまるため、**性質 (c)（弱公平性下の飢餓不在）の合格オラクルとして使用してはならない。** |
| **TLC（`quint verify --backend=tlc`）および `quint compile --target tlaplus`＋直接 TLC** | 有限インスタンスの全到達状態に対する網羅的安全性検査、アクション性質（`always(P.orKeep(vars))`）、および **`weakFair` を含む時相・活性性質の厳密検査（性質 (c) の唯一の合格オラクル）** | 状態空間爆発により小さい有限パラメータに制限される。また `quint verify --backend=tlc` には次の実装制約がある。(1) 内部の `tlc.ts` が固定引数 `-deadlock`（TLC の組み込みデッドロック検査を**無効化**するフラグ）を渡すため、デッドロック不在を TLC の既定検査で確かめるには `quint compile --target tlaplus` で生成した `.tla` に対し `-deadlock` なしで `java -jar tla2tools.jar` を直接実行する。(2) `--invariant=A,B` の複数同時指定は単一述語 `q_inv` に統合されて失敗性質名が失われる（Issue #2081）ため、**不変条件・時相性質は必ず 1 本ずつ個別のコマンドで実行する**。(3) `--tlc-config` は `maxHeap`・`stackSize`・`workers` のみを受け付けるため、`CONSTRAINT`・`ACTION_CONSTRAINT`・`SYMMETRY`・`-deadlock` 解除が必要な場合は `quint compile --target tlaplus`＋レビュー済み `.cfg` による直接 TLC 実行を正式経路とする。(4) **健全性規則として、`SYMMETRY` は安全性・デッドロック検査のみに許可し、活性・時相検査（性質 (c)）では絶対に有効化しない。** 活性検査で `CONSTRAINT` を使う場合も、進捗に必要な脱出経路やサイクルを刈り込まないことをレビューで確認する。 |

### 2. リポジトリ配置・命名規約・人間レビュー境界

1. **配置（`spec/` からの完全分離）**：
   - Lean 4 Lake パッケージである `spec/` には Quint ファイルを一切置かない。スケジューラのモデル検査仕様はリポジトリ直下に独立ディレクトリ **`model/scheduler/`** を設けて格納する（他領域の `core/`・`spec/`・`config/`・`cmd/` と同じ単数形トップレベル規約に揃える）。
   - 初期ファイル構成は次の命名規約とする（いずれもスケジューラモデル着手時の後続 ADR/PR で作成する）。
     - `model/scheduler/scheduler.qnt`：スケジューラの抽象状態機械（`vars`、`Init`、`Next`、`TypeOK`、Gang 配置・プリエンプション・公平キュー遷移）
     - `model/scheduler/properties.qnt`：[[0078]] 決定 5 (a)(b)(c) の安全性不変条件・アクション性質・時相性質・帰納的不変条件・非空虚性証人述語
     - `model/scheduler/instances/<name>.qnt`：検査対象の有限定数（ノード数・グループ数・優先度数・容量）を束縛する実行インスタンス定義
     - `model/scheduler/mutants/<prop>_broken.qnt`：各性質の意図的破壊モデル（反例検出テスト用）
     - `model/scheduler/tlc/*.cfg`：`quint compile --target tlaplus`＋直接 TLC 実行時に用いる設定ファイル
     - `model/scheduler/AGENTS.md` および `model/scheduler/CLAUDE.md`：最初の `.qnt` ファイル作成時にルート `AGENTS.md` の領域表へ同時登録する領域別指示書
2. **人間レビュー仕様としての扱い**：
   - `model/scheduler/` 配下の仕様・性質・`.cfg` はスケジューラの検証オラクルそのものであり、性質の弱化や状態空間の過度な縮小は「偽の緑」を生む。そのため、作成時に `.github/CODEOWNERS` でリポジトリ所有者を割り当て、全変更を人間レビュー対象とする。
   - **ローカルのエージェントハーネス保護対象（`scripts/agent-harness/` および `.claude/settings.json` `permissions.deny`）へ `model/scheduler/properties.qnt`（または `model/scheduler/*.qnt` 全体）を組み込むかどうかは本 ADR では暗黙決定せず、「影響とトレードオフ」節の未決事項としてユーザーの裁定を仰ぐ。**

### 3. [[0078]] 決定 5 (a)(b)(c) の検査契約と非空虚性規則

以下のパラメータ値（`NODES`・`GROUPS`・`PRIORITIES`・容量上限・BMC ステップ数）はいずれも初期値とし、モデル作成時の状態空間計測および CI 時間上限に応じて後続 ADR で調整する。

| 性質（[[0078]] 決定 5） | 形式と表現 | 使用バックエンド | 初期境界パラメータ | 合格条件 |
| --- | --- | --- | --- | --- |
| **(a) Gang 配置の部分割当デッドロック不在** | (a-1) 状態不変条件 `InvNoPartialAllocation`：任意の遷移後に、どの `PlacementGroup` も部分割当状態に残留しない（全構成 `unit` が制約を満たして配置済みか、全未配置で確保資源 0 のいずれか）。(a-2) デッドロック不在：配置可能な待機グループが存在する状態での進行可能性不変/時相式、または `quint compile --target tlaplus` 出力に対する `-deadlock` なしの TLC 検査。 | 1. `quint run`（スモーク＋証人）<br>2. `quint verify --backend=apalache`（BMC `--max-steps=20` および `--inductive-invariant=IndInvNoPartial --invariant=InvNoPartialAllocation`）<br>3. `quint verify --backend=tlc`（単一不変条件）＋直接 TLC（`-deadlock` なし、安全性検査のみ `SYMMETRY` 可） | `NODES = 3`（2 トポロジドメイン）、`GROUPS = 3`（要素数 2 の Gang 1 以上＋単体 `unit` 1 以上、総要求量がクラスタ容量を超過する構成）、`PRIORITIES = 3`、`MAX_CAPACITY_PER_NODE = 2` | Apalache（BMC＋帰納的不変条件）および TLC（網羅的不変条件＋`-deadlock` なし実行）のすべてで反例 0 件・終了コード 0。 |
| **(b) プリエンプションと再配置の優先度単調性** | アクション性質 `temporal PropPriorityMonotonicity = always(PreemptionIsStrictlyHigherPriority.orKeep(vars))`：ある待機グループ $g_n$ の配置のために配置済みグループ $g_v$ が追い出される遷移では、常に $\text{priority}(g_n) > \text{priority}(g_v)$ が成り立ち、追い出しは Gang 単位で原子的に行われ、同順位または低優先度グループによる高優先度グループの追い出しが起きないこと。 | 1. `quint run`（スモーク＋証人）<br>2. `quint verify --backend=tlc --temporal=PropPriorityMonotonicity`（単独指定）<br>3. `quint verify --backend=apalache`（履歴補助変数またはステップ不変条件による `--max-steps=20` BMC） | `NODES = 3`、`GROUPS = 3`（3 段階の優先度 `{0, 1, 2}` を跨ぐ競合が発生する構成）、`PRIORITIES = 3` | TLC の `--temporal` 網羅検査と Apalache BMC の双方で反例 0 件・終了コード 0。 |
| **(c) キュー待機グループの飢餓不在（弱公平性下での進捗）** | 弱公平性付き活性性質 `temporal PropNoStarvation = FairnessAssumptions implies always(forall g in GROUPS: EligibleQueued(g) implies eventually(Placed(g) or Withdrawn(g)))`。`FairnessAssumptions` はスケジューラ実行手と資源解放手に対する `weakFair(action, vars)` の連言とし、高優先度到着の有限性またはテナント間公平ターン上限などの環境仮定を明示する。 | **`quint verify --backend=tlc --temporal=PropNoStarvation`（または `.tla` 出力に対する直接 TLC）のみ。** `SYMMETRY` は無効。Apalache と `quint run` は合格根拠に使わない。 | `NODES = 2`、`GROUPS = 3`（競合する複数グループ＋待機グループ 1 以上）、`PRIORITIES = 2`（同優先度公平性と優先度差の双方を含む最小構成） | TLC の網羅的活性検査が `SYMMETRY` なしで lasso 反例 0 件・終了コード 0 で完了すること。 |

**非空虚性規則（Anti-Vacuity Rules）**：[[0057]] の ESR 非空虚性方針に倣い、性質が「何も起きないモデル」で自明に成立することを防ぐため、次の 3 規則を全性質の合格前提とする。

1. **到達可能性証人（Witness Run）の義務**：各性質について非自明状態への到達を示す証人検査（否定不変条件の反例探索または `quint test`）を備え、モデルが実際に以下へ到達できることを機械確認する。証人が見つからない場合は検査スイート全体を失敗とする。
   - (a) 用証人：要素数 2 以上の Gang が複数ノードへ実際に配置完了する状態、および部分的な空き容量しかなく Gang が配置を保留（ロールバック）する状態の双方に到達すること。
   - (b) 用証人：高優先度グループが低優先度配置済み Gang を実際に一括プリエンプションして再配置される遷移が発生すること。
   - (c) 用証人：あるグループが容量不足でキュー待機に入り、他グループの解放後に `Placed` へ遷移する実行が存在すること。
2. **意図的破壊モデル（Mutant）の拒否義務**：Lean の `scripts/tests/test-comparator-rejections.sh`（[[0021]]）と同様に、性質 (a)(b)(c) ごとに意図的に壊したモデル変種を `model/scheduler/mutants/` に 1 本以上置く。
   - `partial_alloc_broken.qnt`（2 要素 Gang の 1 要素目だけ確保したまま残留しうる変種）→ (a) が Apalache・TLC 双方で必ず拒否（非 0 終了）すること。
   - `priority_inversion_broken.qnt`（同優先度または低優先度による追い出しを許す変種）→ (b) が TLC で必ず拒否すること。
   - `starvation_broken.qnt`（公平キュー更新を欠き固定 ID 優先で飢餓を起こす変種）→ (c) が TLC で必ず lasso 反例を出して拒否すること。
   - 破壊モデルが 1 件でも合格してしまった場合、検査ハーネス全体を失敗させる。
3. **公平性の機械閉包（Machine Closure）確認**：性質 (c) の `FairnessAssumptions` に与える `weakFair` はすべて `Next` の部分アクションのみを対象とし、有限プレフィックスを禁止する非機械閉包な時相仮定を持ち込まないことをレビュー項目とする。

### 4. Lean 4 仕様（[[0002]]）および Go 純粋スケジューラ核との接続

1. **Lean 4 との責務分担**：
   - `spec/` の Lean 4 は引き続き、決定論的データ・プロトコル変換の実行可能モデルと `lake comparator` で保護された非有界定理（ストア・watch・所有権 CAS・KRM 写像・2 層コントローラ ESR、[[0002]]・[[0003]]・[[0039]]・[[0042]]）を担う。
   - `model/scheduler/` の Quint は、スケジューラの非決定性・競合・プリエンプション・公平性を含む設計状態空間の自動モデル検査を担う。両ツールチェーンは独立を保ち、実験段階の Quint–Lean 変換橋渡しには依存しない。
2. **Go 純粋スケジューラ核との二層オラクル接続（仕様の飾り化防止）**：
   - **層 1：ITF トレース再生によるモデルベーステスト（MBT）**。スケジューラ仕様を Lean へ二重記述して仕様ドリフトを招く代わりに、Quint の Rust シミュレータが生成する **ITF（Informal Trace Format、ADR-015）JSON トレース**（`quint run --mbt --out-itf=...` により各ステップの `mbt::actionTaken`・`mbt::nondetPicks`・モデル状態を含む）をオラクルとして用いる。Go 側に ITF リプレイハーネスを設け、各ステップの抽象入力を [[0078]] 決定 5 の純粋な Go スケジューラ核へ投入し、返却された配置結果・追い出し集合・キュー状態・容量台帳が抽象化写像のもとで Quint モデルの状態および不変条件と一致（モデル側が非決定的な選択を許す箇所では事後条件と許容遷移集合に包含）することを検証する。通常の `go test ./...` は外部ツール非依存（ルート `AGENTS.md`）を保つため、ライブ生成を伴う ITF 差分試験はビルドタグ（例：`-tags quint`）で分離し、将来 CI の Quint ワークフローから実行する。
   - **層 2：`core/sim/clustersim` による系全体決定論シミュレーション（[[0032]]）**。純粋スケジューラ核と実行外殻を `memstore`・`watchcache`・`resource.Objects`（葉パス所有権 CAS）・`liveness`・`node/lifecycle` と単一シードの `sim.Queue` 上で結合駆動し、遅延・古いスナップショット・CAS 競合・ノード故障の下で (a)(b)(c) の実行時版を検証し、失敗シードは回帰シードとして固定する（[[0015]]・[[0032]]）。

### 5. 将来の CI ワークフロー要件（本 ADR ではワークフローを追加しない）

スケジューラモデルと同時または直後の PR で追加するモデル検査ワークフロー（例：`.github/workflows/quint.yml`）は、[[0021]]・[[0044]]・`.claude/rules/ci-workflows.md`・`core/ci_test.go` の既存 CI 規則に完全準拠しなければならない。

1. **常時実行・フィルタ禁止**：`push`（`branches: [main]`）と `pull_request`（`branches: [main]`）の全変更で起動する。`paths:`・`paths-ignore:`・`types:` フィルタ、およびジョブ単位・ステップ単位の YAML `if:` 条件を一切付けない。キャッシュ導入時の導入有無分岐は [[0044]] 決定 3 と同じく `run:` シェル内部で行う。
2. **完全固定と最小権限**：トップレベル `permissions: {}`、ジョブ権限 `contents: read` のみ、`actions/checkout` に `persist-credentials: false`、全 `uses:` の 40 桁コミット SHA 固定、ジョブごとの `timeout-minutes` 明示、ダウンロードする Quint / Apalache / `tla2tools.jar` の版と SHA-256 検証（`sha256sum --check`）を必須とし、`zizmor --pedantic --strict-collection --offline .` および `actionlint` を検出 0 件で通過させる。
3. **検査内容と失敗握りつぶし禁止**：終了コードを握りつぶさず（`|| true` 等禁止）、対象テスト・性質が 0 件なら失敗させる。ワークフローでは (i) `quint typecheck`・`quint test`、(ii) (a)(b)(c) の各性質の個別実行（TLC 1 性質 1 コマンド、Apalache BMC＋帰納的不変条件）、(iii) 到達可能性証人の存在確認、(iv) `mutants/` 破壊モデル全件の拒否確認、(v) Go 純粋核実装後は ITF トレース生成＋Go リプレイ試験を実行する。さらに `core/ci_test.go` のワークフロー形検査対象へ登録し、安定運用後に `main` ルールセットの必須チェックへ追加する。
4. **未実行主張の禁止**：モデル本体・破壊モデル・ITF リプレイハーネス・上記 CI ワークフローが実装され CI 上で緑になるまで、[[0078]] 決定 5 (a)(b)(c) のいずれも検証済みとは主張しない（[[0048]]）。

### 6. 見直し・撤回条件

次のいずれかが顕在化した場合は本決定を見直し、TLA+（TLC 直接利用）への移行または補助構成の変更を別 ADR で検討する。

1. **トランスパイル層・ラッパー制約の過負荷**：G1/G2 スケジューラの検証において、`-deadlock` 解除・`CONSTRAINT`・`ACTION_CONSTRAINT`・`VIEW`・診断出力のために `quint compile --target tlaplus` 後の `.tla` / `.cfg` を手で保守・デバッグする負荷が、Quint 記法の恩恵を上回る場合。
2. **`0.x` 系の破壊的変更や TLC 連携不具合**：Quint `0.x` の更新に伴う互換性破壊や、TLC バックエンド変換の健全性・反例報告不具合が継続的に CI や仕様保守を阻害する場合。
3. **ITF トレース再生の破綻**：Quint モデルと Go 純粋スケジューラ核の抽象度差が大きく、ITF リプレイハーネスの維持コストが過度になり、Quint を選んだ主利点（MBT 接続）が機能しない場合。
4. **活性検査の状態空間限界**：最小インスタンスでも (c) の TLC 活性検査が CI の `timeout-minutes` 内に完了せず、Quint 経由では表現困難な TLA+ 固有のチューニングが不可欠となった場合。

撤回する場合も、`quint compile --target tlaplus` により既存の Quint 仕様を TLA+ モジュールへ変換して単独の `.tla`＋`.cfg`＋`tla2tools.jar` 体制へ移行でき、設計資産と Go 側 `clustersim` 資産を失わずに切り替えられる。

## 根拠（調査結果・出典）

### 内部不変条件との整合

- **オラクル駆動と AI エージェントの反復品質（[[0001]] 前提 6、[[0002]]、[[0003]]）**：Nayutar の開発体制では、実装だけでなくモデル仕様自体も機械検査によって早期に誤りを弾けることが重要である。Quint は静的型検査とモード／エフェクト分離（純粋式・アクション・時相式の区別）、高速な Rust シミュレータ（`quint run`）・ユニットテスト（`quint test`）、および ITF JSON トレース出力（`--mbt --out-itf`）を単一ツールに備えており、仕様執筆から Go 純粋核への差分テスト接続までを一貫して自動化できる（`docs/internal/quint_tla_plus_comparison.md` の整理とも整合する）。
- **モデルと実装の二重保守回避（[[0003]]、[[0078]] 決定 5）**：スケジューラは他のデータ変換核と異なり、全数配置・プリエンプション・公平キューイングの状態空間検証が中心である。Quint の `--mbt --out-itf` を Go 純粋核のリプレイ試験へ直結させることで、Lean 側へスケジューラ仕様を二重記述せずに仕様と実装の乖離を機械検出できる。
- **検証の誠実さ（[[0021]]、[[0044]]、[[0048]]、[[0057]]）**：バックエンドの能力を超えた主張（Apalache による (c) の活性合格主張や、`SYMMETRY` 有効化状態での TLC 活性検査）、複数不変条件の統合による失敗原因隠蔽（Issue #2081）、`-deadlock` 固定による見かけのデッドロック不在、および空虚な仕様での偽の緑を、決定 1・3・5 の明示的禁止規則と証人＋破壊モデルで封じる。

### 一次情報で確認した事実

1. **Quint のライセンス・版・バックエンド・機能**：
   - リポジトリ（旧 `https://github.com/informalsystems/quint`、現行 `https://github.com/quint-co/quint`）は **Apache-2.0** ライセンスで公開されている（`https://github.com/quint-co/quint/releases`）。
   - **`v0.33.0`**（2026-09-28）で `orKeep`・`mustChange` の `next` 対応や時相定義内でのアクション引数・`if-else` 対応が入り、**`v0.33.1`**（2026-10-28）で既定 Apalache 版が `0.62.4` に引き上げられ、`quint run` / `quint test` の既定評価バックエンドが Rust となった（`https://github.com/quint-co/quint/releases`）。さらに最新タグとして **`v0.35.0`** が公開されており、Rust バックエンドでの集合遅延評価や、`quint test` で一致テスト 0 件のときに非 0 終了する修正が入っている（同 Releases）。
   - `quint verify` は既定の **Apalache** に加え **`--backend=tlc`** で TLC バックエンドを呼び出せる。また `quint compile <spec> --target tlaplus` で TLA+ へ変換できる（`https://www.quint-lang.org/docs/cli.html`、`https://www.quint-lang.org/docs/lang.html`）。
   - Quint の時相演算子 `orKeep(A, x)`（TLA+ の $[A]_x$ 相当）・`weakFair(A, e)`（$\text{WF}_e(A)$ 相当）・`strongFair(A, e)`（$\text{SF}_e(A)$ 相当）が言語仕様に定義されている（`https://www.quint-lang.org/docs/lang.html`）。
   - `quint verify --inductive-invariant <ind> --invariant <inv>` により、Apalache バックエンドで帰納的不変条件（基底・帰納ステップ・含意、`TypeOK` 必須）を検査できる（`https://quint-lang.org/docs/how-to-write-inductive-invariants`）。
   - `quint run --mbt --n-traces=<N> --out-itf='<path>'` により、ステップごとの実行アクション名（`mbt::actionTaken`）と非決定選択値（`mbt::nondetPicks`）を含む ITF JSON トレースを出力できる（`https://www.quint-lang.org/docs/cli.html`）。
   - `--backend=tlc` の既知制約として、(i) `--invariant=A,B` の複数同時指定が単一の `q_inv` にまとめられ失敗した不変条件名が表示されない問題が報告されている（`https://github.com/quint-co/quint/issues/2081`）、(ii) `quint/src/tlc.ts` が `-deadlock`・`-workers`・`-metadir` 等の固定引数で TLC を起動し、`--tlc-config` は `maxHeap`・`stackSize`・`workers` に限られ任意フラグ（`-dump dot` 等）の追加が制限される（`https://github.com/quint-co/quint/issues/2082`）。

2. **Apalache のライセンス・版・能力境界・ITF 仕様**：
   - リポジトリ（`https://github.com/apalache-mc/apalache`）は **Apache-2.0** ライセンス、確認した最新リリースは **`v0.62.4`** である。
   - Apalache は Z3 等の SMT ソルバを用いる記号的有界モデル検査器であり、上限 $k$ までの BMC は不完全である一方、帰納的不変条件（長さ 0 の基底と長さ 1 の帰納ステップ）で非有界長の安全性を検査できる（`https://apalache-mc.org/docs/apalache/running.html`、`https://apalache-mc.org/docs/apalache/principles/invariants.html`）。時相・活性検査は liveness-to-safety 変換による有界 lasso 探索として実験的に扱われているため、本 ADR では Apalache を (c) の合格根拠としない。
   - **ITF（Informal Trace Format）** は Apalache の **ADR-015**（`https://apalache-mc.org/docs/adr/015adr-trace.html`）で定義された JSON 形式であり、有限実行トレースおよび活性反例用 lasso 実行の双方を表現できる。

3. **TLA+ / TLC / PlusCal のライセンス・版・意味論**：
   - TLA+ ツール群（`https://github.com/tlaplus/tlaplus`）は **MIT** ライセンスで公開されており、`v1.8.0` の `tla2tools.jar` が GitHub Releases から配布されている（`https://github.com/tlaplus/tlaplus/releases`）。`v1.8.0` の `tla2tools.jar` は 2026-11-15 に再公開されて SHA-256 が更新された履歴があるため、CI では必ず版と SHA-256 を併せて固定する。
   - TLC は既定でデッドロック検査を有効とし、コマンドラインオプション **`-deadlock`** はデッドロック検査を**無効化**するフラグである（`https://github.com/tlaplus/tlaplus`）。したがって `quint verify --backend=tlc` が固定で `-deadlock` を渡す挙動のままでは TLC 組み込みのデッドロック検査は働かない。
   - TLC の公式資料（`https://lamport.azurewebsites.net/tla/tools.html` および `https://github.com/tlaplus/tlaplus`）において、**対称性削減（`SYMMETRY`）は活性・時相性質の検査と健全に併用できない**（状態圧縮がサイクル構造を歪め偽陽性・偽陰性を生む）ことが明記されている。状態制約（`CONSTRAINT`）も活性検査時は必要な遷移経路を刈り込まない注意が要る。
   - PlusCal は TLA+ へ変換して TLC で検査する手続き型フロントエンドである（`https://lamport.azurewebsites.net/tla/pluscal.html`）。

### 既存メモ・先行 ADR の記述のうち一次情報で未確認または訂正した点

本 ADR の作成にあたり `docs/internal/quint_tla_plus_comparison.md` および [[0002]] の記述を一次情報と照合し、以下をそのまま既定事実として踏襲せず明示的に区別・訂正した。

- **[[0002]] 根拠の「v0.33.0 から TLC バックエンド」**：一次情報上、TLC バックエンド導入自体は `v0.31.0` 付近であり、`v0.33.0` は `orKeep`・`mustChange`・時相 `if-else` 等の拡充リリースであった。
- **`docs/internal/quint_tla_plus_comparison.md` の Issue #2082 引用**：同メモは `-deadlock` 固定付与の出典として Issue #2082 を挙げていたが、Issue #2082 自体の主題は `-dump dot` 状態グラフ出力の保持要望である。もっとも `tlc.ts` が `-deadlock` を固定付与する点と、TLC の `-deadlock` がデッドロック検査を無効化する点自体は一次情報で確認できたため、決定 1 のガードレールは維持した。
- **`docs/internal/quint_tla_plus_comparison.md` の Issue #1870 引用**：該当 Issue 番号の正確な一次 URL を一意に確認できなかったため出典から外し、Apalache の時相・活性検査の制約は `apalache-mc.org` と `quint-lang.org` の一次文書に基づく記述とした。
- **`docs/internal/quint_tla_plus_comparison.md` の「活性検査での `SYMMETRY` 併用」**：同メモは TLC で活性検査を完走させるために `SYMMETRY` がほぼ不可欠と述べていたが、TLA+ / TLC の一次資料上 **`SYMMETRY` と活性検査の併用は不健全**である。本 ADR はこの点を訂正し、`SYMMETRY` の使用を安全性・デッドロック検査のみに厳格制限した。
- **LLM TLA+ 生成ベンチマーク論文および Quint–Lean 連携記事**：同メモが参照していた外部論文および 2026-11 の Quint–Lean 連携ブログ記事は、本 ADR の一次検証対象ドメイン外または実験段階の記述であるため、決定の確定根拠には数えない。

## 検討した代替案

1. **TLA+（TLC 直接利用）**：
   - *利点*：MIT ライセンス・単一 JVM JAR（`tla2tools.jar`）でツールチェーンが極めて安定しており、`.cfg` で `CONSTRAINT`・`ACTION_CONSTRAINT`・`VIEW`・`-deadlock` 切替・`SYMMETRY`（安全性用）を変換層なしで直接制御できる。
   - *不採用理由*：無型集合論に基づくため `UNCHANGED` 漏れや型不整合を構文段階では弾けず、AI エージェントとの反復修正ループで静的フィードバックが弱い。また、高速なランダム探索・`quint test` による具体例試験・`--mbt --out-itf` による Go 純粋スケジューラ核へのトレース再生パイプラインを自前で組む必要がある。Quint を選んでも最終的な活性検証エンジンには同じ TLC を用い、必要時は `quint compile --target tlaplus` で直接 TLC へ降りられるため、Quint を主言語としつつ直接 TLC をエスケープハッチに置く構成の方が総合的に優れる。
2. **PlusCal（TLA+ トランスレータ）**：
   - *利点*：手続き型に近い構文で状態遷移を書きやすく、TLA+ へ変換して TLC で検査できる。
   - *不採用理由*：型・エフェクト検査を欠く点は TLA+ と同じであり、生成された TLA+ ブロックを同一ファイル内コメントに埋め込む形式は AI エージェントの差分編集やレビューと相性が悪い。ITF による MBT 接続も備えない。
3. **Apalache 単体（記号モデル検査のみ）**：
   - *利点*：SMT/Z3 による有界安全性検査と帰納的不変条件、および ITF 出力に強い。
   - *不採用理由*：BMC はステップ上限 $k$ に制限され、弱公平性下の活性性質（性質 (c)）を網羅的に放電するオラクルとして不足する。Quint のもとで Apalache を安全性・帰納的不変条件専用に使い、活性を TLC へ委ねる分業が適切である。
4. **Lean 4 単独（モデル検査器を導入しない）**：
   - *利点*：形式検証ツールチェーンを `spec/` 1 本に統一できる。
   - *不採用理由*：[[0002]] 決定 4 および [[0078]] 決定 5 に反する。Gang 配置・階層トポロジ・一括プリエンプション・公平キューイングの設計探索段階で、反例トレースを即座に返す自動モデル検査の利点を失う。
5. **P・Alloy などの他ツール**：
   - `docs/internal/quint_tla_plus_comparison.md` および [[0002]] 決定 4 は TLA 系時相論理（`WF` 弱公平性を含む、[[0039]] の Lean 時相核とも概念が揃う体系）を前提に TLA+ 対 Quint へ候補を絞っており、P や Alloy は本決定の詳細評価対象としていない。

## 影響とトレードオフ

- **得るもの**：
  - 静的型・モード検査と高速 Rust シミュレータにより、個人＋AI エージェント体制でのスケジューラ仕様反復速度と欠陥検出力が上がる。
  - 安全性（Apalache BMC＋帰納的不変条件＋TLC 網羅検査）・アクション性質（TLC）・弱公平性下の活性（TLC）・Go 純粋核との一致（ITF トレース再生＋`clustersim`）を単一仕様ソース（`model/scheduler/`）から一貫して検証できる。
  - `quint compile --target tlaplus` の脱出口と撤回条件を最初から明記することで、TLC 直接制御が必要になった際のリスクを限定できる。
- **失うもの・引き受けるリスク**：
  - CI と開発環境に Node.js（Quint CLI）＋JDK（Apalache / TLC）の依存が加わる（ただし `spec/` の Lean ビルドや通常の `go test ./...` からは切り離す）。
  - Quint が `0.x` 系であることによる追従コスト、およびトランスパイル層越しに TLC 反例を読むデバッグ負荷を引き受ける。
  - `v0.33.1` では `quint test` が一致テスト 0 件でも終了コード 0 を返すため、CI 導入時には 0 件検査のガードを明示するか `v0.35.0` を採用する必要がある。
- **未決事項（ユーザー裁定が必要な論点）**：
  1. **ローカルハーネスの書き込み保護範囲**：`model/scheduler/` を `.github/CODEOWNERS` の人間レビューのみにするか、Lean の `Statements/`（[[0021]]・[[0042]]）と同様に `scripts/agent-harness/` と `.claude/settings.json` の書き込み禁止対象へ含めるか。
     - 選択肢 A（推奨）：初期ドラフト作成中はエージェント編集を許し、ユーザー承認後に `model/scheduler/properties.qnt`（および `mutants/`）のみローカル保護対象へ昇格する（[[0042]] 決定 3 の未 import 下書きモデル規則と同型）。
     - 選択肢 B：作成当初から `model/scheduler/` 全体をローカル保護対象とする（保護は最も強いが、仕様の初期反復がすべてユーザー手作業になる）。
     - 選択肢 C：ローカルハーネスには入れず、`.github/CODEOWNERS` と `main` ルールセットのみで守る。
  2. **初期固定版を `v0.33.1` に留めるか `v0.35.0` へ引き上げるか**：
     - 選択肢 A（推奨）：本 ADR の初期基準を **`v0.33.1`**（Apalache `v0.62.4` との対応が一次情報で確認済み、[[0002]] とも一致）としつつ、CI 導入時に `v0.35.0` の対応 Apalache 版・SHA-256・`--backend=tlc` 動作を実機確認したうえで `v0.35.0`（Rust 遅延評価および `quint test` 0 件失敗修正を含む）へ昇格する。
     - 選択肢 B：CI 導入を待たず本 ADR の段階で `v0.35.0` を固定版に指定する（現時点では `v0.35.0` の既定 Apalache 版とリリース日時の一次確認が未完）。
- **今後の検証ゲート**：
  1. 本 ADR の `accepted` 後、G1 スケジューラモデル起票 ADR/PR で `model/scheduler/`（本体・性質・インスタンス・証人・破壊モデル・`AGENTS.md`）と `.github/workflows/quint.yml` を実装し、CI で (a)(b)(c) の全合格・証人到達・破壊モデル全件拒否を実証する。
  2. 続けて G1 スケジューラ実装 ADR/PR で Go 純粋スケジューラ核・ITF リプレイハーネス・`clustersim` 結合試験を実装し、モデルと実装の接続を閉じる。

## 関連ADR

- [[0001]]：前提 6（個人＋AI エージェント体制でのオラクル中心品質保証）に従う。
- [[0002]]：決定 4（スケジューラのモデル検査ツール選定）を本 ADR で具体化し、決定 2 の `spec/`（Lean 4 Lake パッケージ）から `model/scheduler/` を分離する。
- [[0003]]：Go 実装自体は形式証明せず外部モデルとの差分検証で正しさを担保する原則に従い、ITF トレース再生による Go 純粋核の接続を定める。
- [[0015]]・[[0032]]：失敗シード固定と `core/sim/clustersim` による系全体決定論シミュレーションを第 2 オラクル層として接続する。
- [[0021]]・[[0042]]・[[0044]]：信頼の根の保護境界、常時実行 CI（`paths:`・`if:`・`types:` 禁止）、および `zizmor --pedantic`・SHA-256 固定・シェル内キャッシュ判定の規則を将来の Quint ワークフローへ適用する。
- [[0048]]：CI で実際に通るまで未検証の性質を完了扱いしない規則を適用する。
- [[0057]]：ESR 仕様の非空虚性基準（機械閉包＋非自明証人）をスケジューラモデル検査の非空虚性規則へ展開する。
- [[0078]]：決定 5 が要求するツール選定 ADR であり、(a)(b)(c) の検証契約と純粋スケジューラ核の接続方法を確定する。
