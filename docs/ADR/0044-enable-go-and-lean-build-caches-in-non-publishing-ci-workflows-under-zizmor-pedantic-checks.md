---
title: 非公開テスト専用 CI ワークフローで zizmor --pedantic に適合する Go と Lean のビルドキャッシュを有効化する
status: accepted
date: 2026-11-28
depends-on: ["0017", "0021", "0035", "0043"]
---

# 0044: 非公開テスト専用 CI ワークフローで zizmor --pedantic に適合する Go と Lean のビルドキャッシュを有効化する

## コンテキスト

現在 `.github/workflows/ci.yml`・`lean.yml`・`drt.yml` の全 9 箇所の `actions/setup-go` ステップはすべて `cache: false` に固定されており、さらに `lean.yml` と `drt.yml` は毎回 Elan と Lean `v4.35.0` をダウンロードし、`kisage v0.1.2` と `Nayutar` 全体（`Proofs/Ownership.lean` 単独で 3,933 行）をゼロから再ビルドしている。`decisions`・`lkal`・`vulncheck` ジョブも毎回 `docdag@v0.6.0`・`lkal@v0.2.0`・`govulncheck@v1.10.0` をソースから再コンパイルしている。[[0035]] 決定 1 は当時 `cache: false` の慣例を維持したが、[[0043]] の重複テスト排除と並んで、毎回のコールドダウンロード・再コンパイルの解消が private リポジトリの CI 時間・利用枠削減に不可欠である。

一方で本リポジトリには 3 つの厳格な制約がある。

1. **サプライチェーン静的解析**：`ci.yml` の `workflow-security` ジョブは `zizmor v1.31.1 --pedantic --strict-collection --offline .` を必須実行しており、`cache-poisoning` や `artipacked` を含む警告 1 件でも CI が失敗する。
2. **YAML `if:` 禁止**：[[0021]] 決定 4 と `core/ci_test.go`（`yamlIfKey`）は、`ci.yml`・`lean.yml`・`drt.yml` におけるジョブ／ステップ単位の YAML `if:` を一切禁じている。そのためキャッシュヒット時にステップを飛ばす一般的な `if: steps.cache.outputs.cache-hit != 'true'` 記法はそのまま使えない。
3. **リポジトリ 10 GB キャッシュ枠の LRU 追い出し**：GitHub Actions の既定キャッシュ容量はリポジトリ全体で 10 GB であり、巨大ファイル（1〜1.5 GB 級のコンテナイメージ等）を不用意にキャッシュへ入れると、Go や Lean のビルドキャッシュが LRU 追い出しされて逆効果になる。

本 ADR は、[[0043]]（重複テスト排除）および [[0045]]（新規 `k8s-diff.yml` の起動方針）とは独立に、既存 3 ワークフロー（および後続テストワークフロー共通の原則）における Go・Lean ビルドキャッシュの有効化方式と `zizmor --pedantic` 適合境界のみを定める。なお `[[0035]]` 決定 1 の `cache: false` 部分を、[[0021]] の前例に従い `depends-on` 接続と本文明示により改定する。

## 決定

1. **キャッシュ有効化の対象を「非公開・読み取り専用テストワークフロー」に限定する。**
   - キャッシュを有効化するのは、トップレベル `permissions: {}`・ジョブ権限 `contents: read` のみでリリース・署名・パッケージ公開・デプロイを一切行わないテストワークフロー（`ci.yml`・`lean.yml`・`drt.yml` および [[0045]] の `k8s-diff.yml`）に限る。
   - 将来リリース・公開・署名ワークフローを新設する場合は、GitHub Actions の `cache-mode: none` をワークフローまたはジョブ単位で明示し、テスト由来の共有キャッシュを一切復元しない境界を強制する。

2. **Go モジュール・ビルドキャッシュを `actions/setup-go` の `cache: true` で有効化する（[[0035]] 決定 1 の `cache: false` を改定）。**
   - `ci.yml`・`lean.yml`・`drt.yml` のすべての `actions/setup-go` ステップを `cache: true` へ変更する（40 桁コミット SHA 固定は維持）。これにより Go モジュール・コンパイルキャッシュ（`-race` 計測済み標準ライブラリを含む）・`go install` ツール群の再取得と再コンパイル時間を削減する。

3. **Lean のツールチェーン（`~/.elan`）とビルド成果物（`spec/.lake`）を `actions/cache` でキャッシュし、YAML `if:` を使わずシェル内で導入有無を判定する。**
   - `lean.yml` と `drt.yml` に 40 桁コミット SHA 固定の `actions/cache` ステップを置き、`~/.elan` と `spec/.lake` をキャッシュ対象とする。
   - キャッシュキーは `lean-${{ runner.os }}-${{ hashFiles('spec/lean-toolchain', 'spec/lake-manifest.json', 'spec/lakefile.toml') }}-${{ hashFiles('spec/**/*.lean') }}`、`restore-keys` は `lean-${{ runner.os }}-${{ hashFiles('spec/lean-toolchain', 'spec/lake-manifest.json', 'spec/lakefile.toml') }}-` とし、ツールチェーン変更時は完全再構築、ルート `spec/Nayutar.lean` を含む `.lean` 編集時は増分 `.olean` ビルドが効く形にする。
   - [[0021]] 決定 4 と `core/ci_test.go` の YAML `if:` 禁止を守るため、Elan 導入ステップには YAML `if:` を付けず、`run:` スクリプト内の `if [ ! -x "${HOME}/.elan/bin/lake" ]; then ... fi` で未導入時のみ SHA-256 検証付きダウンロード・展開を行う（キャッシュヒット時も `elan --version` と `lake --version` を毎回実行し、`sha256sum --check` は未導入時のコード経路に残す）。

4. **10 GB キャッシュ枠の規律と `zizmor --pedantic` ゼロ検出ゲートを固定する。**
   - `actions/cache` 対象は Go と Lean（Mathlib 不使用で小型）に限定し、1〜1.5 GB 級のコンテナイメージ（`kindest/node` 等、[[0041]]・[[0045]]）は原則キャッシュ対象から除外する。
   - すべてのワークフロー変更は `zizmor --pedantic --strict-collection --offline .`（CI の `v1.31.1`）で検出 0 件を通過することを必須とする。`zizmor` のルール無効化（`disable: true`）による回避は行わず、仮に `v1.31.1` で `workflow_dispatch` 等に起因する `cache-poisoning` が発火した場合は、GitHub Actions の `cache-mode: read`（PR 用）の併用またはワークフロー構造調整で正攻法に解消する。

## 根拠（調査結果・出典）

- **`zizmor` の `cache-poisoning` 仕様と `cache-mode` 対応（2026-11-28 確認）**：
  - `zizmor` 公式監査仕様・設定文書・ソース（https://docs.zizmor.sh/audits/ 、https://docs.zizmor.sh/configuration/ 、https://github.com/zizmorcore/zizmor/blob/main/crates/zizmor/src/audit/cache_poisoning.rs ）：`cache-poisoning` は (1) リリース／公開系シンクでのキャッシュ読取、(2) 危険トリガー（`pull_request_target`・`workflow_run` 等）での `cache-mode: write` / `write-only` の 2 プリミティブを検出する。`actions/setup-go` は `cache` 既定 `true` の対象として登録されており、`v1.31.0`（`#2418`・`#2426`）以降は GitHub Actions の `cache-mode: none` を認識して抑止する。
- **GitHub Actions キャッシュ境界・容量・`cache-mode` 公式仕様（2026-11-28 確認）**：
  - GitHub Actions Dependency Caching（https://docs.github.com/en/actions/writing-workflows/choosing-what-your-workflow-does/caching-dependencies-to-speed-up-workflows ）および GitHub Changelog（https://github.blog/changelog/ 、2026 年 9 月 `cache-mode` 全プラン GA）：キャッシュはリポジトリ既定 10 GB・LRU 追い出し・7 日未使用削除で運用される。`pull_request` はデフォルトブランチのキャッシュを読取のみで参照し、PR 側が保存したキャッシュは PR ブランチスコープに隔離され `main` のキャッシュを上書きできない。また `cache-mode: read | write | write-only | none` によりジョブ単位で最小権限を指定できる。
- **Lean 4 の CI 増分ビルド慣行（2026-11-28 確認）**：
  - `leanprover/lean-action`（https://github.com/leanprover/lean-action ）：`~/.elan` と `.lake` を `actions/cache` で永続化することで、変更のないモジュールの `.olean` を再利用し `lake build` を大幅に短縮する標準手順を確認した。Nayutar は `spec/lakefile.toml` で `kisage v0.1.2` のみに依存し Mathlib を持たないため、`spec/.lake` のキャッシュ容量は小さい。
- **手元での予備検証と未確認の境界（2026-11-28 確認）**：
  - ローカルの `zizmor v1.29.0 --pedantic --strict-collection --offline` を、`actions/setup-go` へ `cache: true` を設定した `ci.yml` 複製および `actions/cache` を追加した `lean.yml` 複製に対して実行し、検出 0 件（一方、同じ複製へ `release:` トリガを加えると即座に `cache-poisoning` 7 件が発火すること）を確認した。
  - ただし CI が使用する `zizmor v1.31.1` は `v1.29.0` より新しく、`workflow_dispatch` を含む現行 3 ワークフローに対する実判定は未実行である（実装 PR の `workflow-security` ジョブ実行で最終確認する）。

## 検討した代替案

- **全ワークフローで `cache: false` のまま維持する**：キャッシュ不整合のリスクは完全にゼロになる。しかし private リポジトリで毎回の PR・`main` push ごとに Go 依存・`-race` 標準ライブラリ・Elan・Lean 全 88 定理を再取得・再コンパイルし続ける時間と利用枠の負担が過大であるため採らない。
- **`leanprover/lean-action` などのサードパーティ複合アクションをそのまま導入する**：設定行数が減る。しかし Elan バイナリの SHA-256 固定検証（`core/ci_test.go` L121）と内部の挙動制御が不透明になり、サプライチェーン監査対象も増えるため、既存の SHA-256 固定 Elan 導入スクリプト＋公式 `actions/cache`（40 桁 SHA 固定）の組み合わせを採る。
- **YAML の `if: steps.elan-cache.outputs.cache-hit != 'true'` で Elan 導入ステップを飛ばす**：GitHub Actions の一般的な書き方に沿う。しかし [[0021]] 決定 4 および `core/ci_test.go` の `yamlIfKey` 禁止（飛ばされたステップ／ジョブを許容しない契約）に反するため採らず、シェル内のファイル存在確認で代替する。
- **`kindest/node` コンテナイメージも `actions/cache`（`docker save`/`load`）へ入れる**：ヒット時の pull 短縮とレート制限回避が見込める。しかし 1〜1.5 GB の巨大エントリが 10 GB 枠を圧迫して Go・Lean キャッシュを LRU 追い出しし、ミス時は逆に遅くなるため初期導入しない。

## 影響とトレードオフ

- **得るもの**：`ci.yml`・`lean.yml`・`drt.yml` における Go モジュール取得・`-race` ビルド・`go install`・Elan 導入・`kisage` および未変更 Lean モジュールの再コンパイル時間を大幅に削減でき、[[0043]] の重複排除と合わせて CI 待ち時間と利用枠消費を抑えられる。
- **失うもの**：完全なクリーン環境での毎回ビルドではなくなり、キャッシュキー設計の誤りや壊れた中間成果物によるビルド失敗の可能性がわずかに生じる（ツールチェーンやマニフェストをキーに含めることで抑止する）。
- **引き受けるリスク**：
  - `zizmor v1.31.1` が手元の `v1.29.0` と異なり `workflow_dispatch` 等に対して `cache-poisoning` を報告する可能性がある。その場合は決定 4 に従い `cache-mode` やワークフロー構造で正攻法に解消し、`zizmor` ルール無効化には逃げない。
  - 将来テストワークフローへリリース・公開処理を誤って混入させるとキャッシュポイズニングの攻撃面が生じる。公開系は別ワークフロー＋`cache-mode: none` とする運用規律と `zizmor --pedantic` の自動検査で防ぐ。
  - 本 ADR は [[0035]] 決定 1 の `cache: false` 記載を部分改定する（DocDag グラフ上は `depends-on` で接続）。
- **今後の検証ゲート**：実装 PR において `workflow-security`（`zizmor v1.31.1 --pedantic --strict-collection --offline .`）・`core/ci_test.go`・`lean.yml`（キャッシュミス初回とキャッシュヒット 2 回目の双方での `lake build`・`lake comparator` 成功）・`drt.yml` を通過させ、キャッシュ使用量（10 GB 枠に対する比率）と所要時間削減を実測確認する。

## 関連ADR

- [[0017]]：`lean.yml`・`drt.yml` の検証手順とダウンロードバイナリの検証契約を定める。
- [[0021]]：3 ワークフローの常時起動・YAML `if:` 禁止・見直し条件（2）を定める。本 ADR は YAML `if:` 禁止を守ったままキャッシュを導入する。
- [[0035]]：本 ADR 決定 2 が決定 1 の `cache: false` 固定を改定する親 ADR。
- [[0041]]・[[0045]]：コンテナイメージ（`kindest/node`）を 10 GB キャッシュ枠保護のため除外する対象ワークフロー。
- [[0043]]：本 ADR と対になり、キャッシュとは独立に既存 CI の重複テスト実行を排除する ADR。
