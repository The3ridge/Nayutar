---
title: Statements から推移的に import される製品 Lean モデルを機械的に保護し ADR 0021 見直し条件 4 を閉じる
status: accepted
date: 2026-11-28
depends-on: ["0017", "0021"]
---

# 0042: Statements から推移的に import される製品 Lean モデルを機械的に保護し ADR 0021 見直し条件 4 を閉じる

## コンテキスト

[[0017]] は、保護対象の定理主張（`spec/Nayutar/Statements.lean`・`spec/Nayutar/Statements/`）と証明（`spec/Nayutar/Proofs/`）を分離して `lake comparator` で一致を判定する仕組みを導入した一方、「主張が import するモデル定義を書き換えて主張の意味を変える」すり抜けは `lake comparator` が検出できないことを実測で確認した。

これを受けて [[0021]] は、当時 `Statements/` が import していた極小モデル（`spec/Nayutar/Fixture/`・`spec/Nayutar/Fixture.lean`）と Lean ビルド設定（`spec/lakefile.toml`・`spec/lakefile.lean`・`spec/lake-manifest.json`・`spec/lean-toolchain`）をローカルのエージェントハーネス（`scripts/agent-harness/guard_protected_paths.py`、`guard_push_commands.py`、`.claude/settings.json` の `permissions.deny`）の保護対象に加え、`.github/CODEOWNERS` に `/spec/ @Kaikei-e` を置いた。同時に [[0021]] は見直し条件 (4) として「主張が極小モデル以外のモデルを import するようになったとき」を掲げていた。

現時点（2026-11-28）でリポジトリを監査したところ、[[0021]] の見直し条件 (4) はすでに大幅に超過している。`spec/Nayutar/Statements.lean` は 10 個の主張サブモジュールを import し、その推移的 import 閉包には `Fixture/Register.lean` 以外に **11 個の製品 Lean モデル**が含まれている。

- `Statements/*.lean` から直接 import される 9 ファイル：`WatchCache.lean`・`Liveness.lean`・`Envelope.lean`・`Refs.lean`・`OrderedSet.lean`・`Patch.lean`・`Ownership.lean`・`Node.lean`・`Netpol.lean`。
- それらから推移的に import される 2 ファイル：`Store.lean`（`WatchCache.lean` と `Ownership.lean` が import）・`Keyspace.lean`（`Envelope.lean` と `Refs.lean` が import）。
- さらに今後は [[0039]] の `Temporal.lean`・`Esr.lean` や [[0040]] のパス写像モデルが同じ推移的閉包へ加わる。

しかし、`guard_protected_paths.py`・`guard_push_commands.py`・`.claude/settings.json` の保護リストはいまなお `Fixture` とビルド設定 4 ファイルに固定されたままであり、`core/theoremguard.go`（`cmd/check-protected-theorems`）も `Statements.*` 内の定理宣言の有無だけを検査し、推移的 import 閉包に属する製品モデルが保護設定へ漏れなく登録されているかは一切検査していない。このため、エージェントが `Store.lean` や `Ownership.lean` の定義を書き換えて保護定理の意味を弱体化しても、ローカルハーネスも CI の事前検査も `lake comparator` も止められない穴が残っている。

本 ADR は、`Statements` から推移的に import されるすべてのローカル Lean モデルを機械的に保護対象へ取り込み、ローカルハーネス・`.claude/settings.json`・`.github/CODEOWNERS` の同期を CI で強制する決定を定める。

## 決定

1. **`core/theoremguard.go` と `cmd/check-protected-theorems` に、`challenge_module` からの推移的ローカル import 閉包の算出と保護同期検査を追加する。**
   - `spec/comparator.json` の `challenge_module`（`Nayutar.Statements`）を起点に、既存の Lean 4 トークナイザ（`tokenizeLean`）および import 解析器（`leanImports`：`prelude`・`public`・`meta`・`import all` 対応）を用いて、`Statements` 自身を含むすべての到達可能なローカルモジュール（`spec/<ModulePath>.lean` が存在する `Nayutar.*`）を再帰的に走査し、推移的 import 閉包のローカルモデル集合 $M$（`Statements.lean` と `Statements/*.lean` を除いた全ローカル `.lean` ファイル）を算出する。
   - 解決先の扱い：
     - `Nayutar` または `Nayutar.*` を指すのに `spec/` 配下にファイルが存在しない import は欠損として fail-closed で拒否する。
     - 外部パッケージ（`Kisage` 等）および Lean 標準ライブラリ（`Init`・`Std`・`Lean`）は、すでに保護されている `spec/lakefile.toml`・`spec/lake-manifest.json`・`spec/lean-toolchain` によって解決先と版が固定されているため、既知の外部ルート集合（`lakefile.toml` の `[[require]]` 名および標準ライブラリ接頭辞）に一致するものだけを許可し、未知のローカル外 import はエラーとする。
   - `cmd/check-protected-theorems`（`lean.yml` および `core/theoremguard_test.go` から実行）は、算出したモデル集合 $M$（現行は `Fixture/Register.lean` 1 件＋製品モデル 11 件の計 12 ファイル）のすべてのファイルが次の 3 か所すべてで漏れなく保護されていることを検証し、1 件でも欠落があれば終了コード 1 で具体的な欠落パスを報告して失敗させる。
     1. `scripts/agent-harness/guard_protected_paths.py` および `scripts/agent-harness/guard_push_commands.py`（`$VAR` 含有トークン分岐およびインラインスクリプト／ヒアドキュメント検査 `_text_mentions_protected_path` を含む全経路）が該当パスを保護対象として拒否すること。
     2. `.claude/settings.json` の `permissions.deny` に該当パスを覆う `Edit(...)` 規則が存在すること（完全パス一致に加えて `Edit(spec/Nayutar/Fixture/**)` のような `**` グロブ包含も判定する）。
     3. `.github/CODEOWNERS` に該当パスを覆う所有者規則（現行の `/spec/ @Kaikei-e` または個別パス）が存在すること。

2. **ローカルのエージェントハーネスは、静的基盤リストに加えて `Statements` からの動的推移 import 閉包を保護対象とする。**
   - `scripts/agent-harness/guard_protected_paths.py` は、既存の保護対象（`spec/comparator.json`、`Statements.lean`、`Statements/`、`Fixture.lean`、`Fixture/`、Lean ビルド設定 4 ファイル）に加え、リポジトリ内の `spec/Nayutar/Statements.lean` から推移的に import される全ローカルモデルファイル集合 $M$ を動的に算出して保護対象に含める。あわせて `scripts/agent-harness/guard_push_commands.py` 内で `Statements`/`Fixture` 正規表現を直書きしている `$` 変数分岐および `_text_mentions_protected_path` も動的閉包 $M$ を参照するよう統合する。
   - 解析に失敗した場合（`Statements.lean` の読み込み不能や不正な import 構造など）は fail-closed に倒し、安全側として `spec/Nayutar/*.lean`（`Proofs/` と `Drt/` を除く）の編集を拒否する。
   - Claude Code の `permissions.deny`（`.claude/settings.json`）は静的パス規則しか記述できないため、閉包 $M$ に属する各モデルのうち既存グロブ `Edit(spec/Nayutar/Fixture/**)` で覆われていない製品モデル（現行 11 ファイル：`Store.lean`・`Keyspace.lean`・`WatchCache.lean`・`Liveness.lean`・`Envelope.lean`・`Refs.lean`・`OrderedSet.lean`・`Patch.lean`・`Ownership.lean`・`Node.lean`・`Netpol.lean`、および今後 [[0039]]・[[0040]] で `Statements/` に組み込まれるモデル）を `Edit(spec/Nayutar/<Model>.lean)` として明示列挙する。この静的列挙（グロブ包含含む）と動的閉包 $M$ の一致は決定 1 の `cmd/check-protected-theorems` および `scripts/agent-harness/harness_selfcheck.py` で毎回検査する。

3. **未 import の下書きモデル・証明・DRT の編集自由度は維持する。**
   - まだどの `Statements/*.lean` からも推移的に import されていない新規開発中のモデルファイル（例：新機能 ADR の実装フェーズで最初に起草し、DRT で突き合わせている途中のモデル）は閉包 $M$ に入らないため、エージェントがそのまま編集できる。
   - `spec/Nayutar/Proofs.lean`・`spec/Nayutar/Proofs/` および `spec/Nayutar/Drt.lean`・`spec/Nayutar/Drt/` は `Statements` から import されないため、従来どおりエージェントが自由に編集できる（もし誤って `Statements/` が `Proofs/` や `Drt/` を import した場合は循環・境界違反として決定 1 の検査が拒否する）。
   - ユーザーが `Statements/` へ新しい主張と import を確定し `.claude/settings.json` へ追記して保護を閉じた時点から、当該モデルとその推移的依存すべてが自動的にユーザー所有の信頼の根へ昇格する。保護済みモデルの正当な仕様改定が必要な場合は、エージェントが変更案を提示してユーザーが直接適用する（`spec/AGENTS.md` の既存 handoff 規約に従う）。

4. **[[0021]] の見直し条件 (4) を閉じ、保護追加の判断を個別 ADR 決議から機械規則へ統一する。**
   - [[0021]] 決定 3 の「主張が新しいモデルを import するようになるときは、そのモデルを保護対象に加えるかどうかを、その主張を導入する ADR で決める」を本決定で改め、**`Statements` から推移的に import されるすべてのローカル Lean モデルは例外なく保護対象とする**一律規則とする（DocDag 上は `depends-on: ["0017", "0021"]` で接続し、部分的変更であることを本文に明記する）。

## 根拠（調査結果・出典）

- **`leanprover/comparator` の信頼前提**：
  - `leanprover/comparator` 公式 README（https://github.com/leanprover/comparator ）は、検証保証の前提として challenge モジュールの**推移的な import 先**および `lakefile.toml`/`lakefile.lean` が利用者管理下（信頼境界内）にあることを明記しており、`lake comparator` 自体は共通 import モデルの改変を検出しない（[[0017]]・[[0021]] で既確認）。
- **リポジトリ実態の監査事実（2026-11-28 確認）**：
  - `spec/Nayutar/Statements.lean` の全 import を展開すると、`Fixture/Register.lean` のほかに直接 import 9 ファイル（`WatchCache`・`Liveness`・`Envelope`・`Refs`・`OrderedSet`・`Patch`・`Ownership`・`Node`・`Netpol`）と推移的 import 2 ファイル（`Store`・`Keyspace`）の計 11 個の製品モデルが到達可能である。
  - `scripts/agent-harness/guard_protected_paths.py`（`STATEMENT_TREES` / `STATEMENT_FILES` / `MODEL_OR_BUILD_PATHS`）および `.claude/settings.json`（`permissions.deny`）は現在 `Fixture` のみを保護しており、これら 11 個の製品モデルはローカルガードを素通りする状態にある。
  - `core/theoremguard.go` にはコメント・文字列・ギユメ識別子・`public`/`meta`/`import all` 構文に対応する Lean 4 トークナイザと `leanImports` が既に実装されており、推移的閉包算出へ最小差分で拡張できる。
  - `.github/CODEOWNERS` は `/spec/ @Kaikei-e` を既に持つためサーバ側レビュー依頼の網羅性は確保済みである（https://docs.github.com/en/repositories/managing-your-repositorys-settings-and-features/customizing-your-repository/about-code-owners ）。
- **内部不変条件（`Proofs`/`Drt` との分離と開発速度の両立）**：
  - 保護対象を「`spec/` 全体」ではなく「`Statements` からの推移的 import 閉包」に正確に一致させることで、証明作業（`Proofs/`）・DRT 実装（`Drt/`）・主張組み込み前のモデル起草の速度を落とさずに、`comparator` が前提とする信頼の根を 1 ファイルの漏れもなく閉じられる。

## 検討した代替案

- **`spec/` 全体をローカルハーネスで一律編集禁止にする**：閉包計算が不要になり実装が最も単純になる。しかし `spec/Nayutar/Proofs/` の証明記述と `spec/Nayutar/Drt/` の DRT 拡張、および主張確定前の新規モデル起草までエージェントができなくなり、[[0003]]・[[0017]] の「エージェントが証明と DRT を書く」分担が破綻するため採らない（[[0021]] の代替案判断を維持）。
- **保護対象モデルを `guard_protected_paths.py` に手書き列挙するだけにし、推移的 import 閉包の CI 検査を置かない**：実装が短い。しかし [[0021]] のあと 11 モデルが次々追加されても手書きリストが更新されなかった事実そのものが、手動同期が必ず陳腐化することを実証している。閉包の機械算出と CI での同期失敗を必須とする。
- **直接 import される 9 モデルだけ保護し、推移的 import（`Store.lean`・`Keyspace.lean`）は除外する**：浅い 1 段解析で済む。しかし `Store.lean` の型や記法を書き換えれば `WatchCache` と `Ownership` の保護定理の意味を変えられるため、1 段制限は信頼の根に明確な穴を残す。推移的閉包が必須である。
- **`spec/Nayutar/Statements/` 側の import 変化を検知したら自動で `.claude/settings.json` を書き換える**：手動更新が要らない。しかし `.claude/settings.json` 自体が [[0021]] 決定 1 の信頼の根（CODEOWNERS 保護対象）であり、エージェントによる自動書き換えを許すべきではない。CI と `harness_selfcheck.py` で不一致を即座に検出してユーザーが更新する方が安全である。

## 影響とトレードオフ

- **得るもの**：
  - 既存の 11 製品モデル（推移的依存の `Store.lean`・`Keyspace.lean` を含む）および今後 [[0039]]（`Temporal.lean`・`Esr.lean`）・[[0040]] で加わるモデルが、漏れなくローカルハーネス・`permissions.deny`・CI 検査・CODEOWNERS の多層防御に入る。
  - [[0021]] の見直し条件 (4) が恒久的な機械規則として閉じられ、新しい保護定理を追加するたびにモデル保護漏れが起きなくなる。
- **失うもの**：
  - すでに `Statements/` から保護されている製品モデルの仕様を後から拡張・修正する際、エージェントはモデルファイルを直接編集できず、ユーザーへ handoff して適用してもらう手順が増える。
  - `.claude/settings.json` の `permissions.deny` に保護モデル数ぶんの `Edit(...)` 行が増え、新規モデルを `Statements/` に組み込む PR でユーザーが合わせて 1 行追記する作業が要る。
- **引き受けるリスク**：
  - Python 側の動的閉包計算（`guard_protected_paths.py`）と Go 側の閉包計算（`core/theoremguard.go`）で Lean の `import` 構文解釈に差異が出ると、一方が保護して他方が漏らす恐れがある。対策として、両者の閉包計算が同一のモデル集合を返すことを `scripts/tests/test-agent-harness.py` と `core/theoremguard_test.go` の双方で実リポジトリおよび合成フィクスチャ（コメント内 `import`・`public import`・`import all`・多段推移）に対して交差検証する。
  - ローカルのシェル検査は引き続きヒューリスティックであり、最終的な防壁は [[0021]] の `CODEOWNERS` と `main` ルールセットおよび CI の `cmd/check-protected-theorems`・`lake comparator` である。
- **今後の検証ゲート**：
  - 後続の実装で `cmd/check-protected-theorems`、`go test ./core/...`（`core/theoremguard_test.go` に推移閉包漏れ・欠損モジュール・`Proofs/` 誤 import の否定試験を追加）、`python3 scripts/tests/test-agent-harness.py`（11 製品モデルの保護と未 import ドラフト・`Proofs/`・`Drt/` の編集許可を確認）、`python3 scripts/agent-harness/harness_selfcheck.py`、および `(cd spec && lake comparator)` をすべて通過させる。

## 関連ADR

- [[0017]]：定理主張の保護と `lake comparator`・事前検査 `cmd/check-protected-theorems` を導入し、モデル改変リスクを初めて特定した ADR。
- [[0021]]：信頼の根・CODEOWNERS・ローカルハーネス保護を定め、見直し条件 (4)（主張が極小モデル以外を import したとき）を置いた親 ADR。本 ADR はその見直し条件 (4) を閉じ、決定 3 の保護対象を推移的 import 閉包全体へ拡張する。
- [[0039]]：新たに保護閉包へ組み込まれる `spec/Nayutar/Temporal.lean` と `spec/Nayutar/Esr.lean` を定める ADR。
- [[0040]]：後続で `Statements/` から import され本保護規則の対象となるパス写像 Lean モデルを定める ADR。
