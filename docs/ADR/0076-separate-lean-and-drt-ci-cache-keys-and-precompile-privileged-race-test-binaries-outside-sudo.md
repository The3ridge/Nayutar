---
title: lean と drt の CI キャッシュキーを分離し、特権 -race テストバイナリを sudo 外で事前コンパイルする
status: accepted
date: 2026-11-30
depends-on: ["0043", "0044"]
---

# 0076: lean と drt の CI キャッシュキーを分離し、特権 -race テストバイナリを sudo 外で事前コンパイルする

## コンテキスト

[[0043]] と [[0044]]（いずれも `accepted`）は、既存 3 ワークフロー（`.github/workflows/ci.yml`・`lean.yml`・`drt.yml`）の重複テスト排除および Go・Lean ビルドキャッシュ有効化を定めた。ところが 2026-11-30 の実装監査で、キャッシュの実効性を静かに損なう 2 つの落とし穴が見つかった。

1. **`lean.yml` と `drt.yml` の書き込み 1 回限り（write-once）キャッシュキー衝突**：[[0044]] 決定 3 は両ワークフローで同一のプライマリキー `lean-${{ runner.os }}-${{ hashFiles('spec/lean-toolchain', 'spec/lake-manifest.json', 'spec/lakefile.toml') }}-${{ hashFiles('spec/**/*.lean') }}` を指定した。しかし `lean.yml` は `lake build` で `Nayutar.Proofs` を含む全モジュールをビルドするのに対し、`drt.yml` は `lake build nayutar-drt` のみで `Nayutar.Proofs` をビルドしない（`spec/Nayutar/Drt.lean` は `Proofs/` を import しない）。GitHub Actions のキャッシュエントリは同一キーに対して先着 1 回のみ書き込まれるため、`.lean` 変更コミットで軽い `drt.yml` が先に完了すると、`Proofs/*.olean` を欠いた不完全な `spec/.lake` がそのキーを占有し、後続の `lean.yml` 実行で証明キャッシュが外れ続ける。
2. **特権結合ジョブ 2 本での `sudo` 下 `GOCACHE` 上書きによるビルドキャッシュ無効化**：`ci.yml` の `node-containerd` と `netpol-nftables` は [[0044]] 決定 2 により `actions/setup-go` の `cache: true` を有効にしているが、`~/.cache/go-build` へ root 所有ファイルが混入して保存ステップが失敗するのを避けるため、`sudo` 実行時に `GOCACHE="${RUNNER_TEMP}/go-build"` を上書きして `go test -race` を走らせていた。その結果、毎回空の `GOCACHE` から `-race` 計測済みの標準ライブラリと対象パッケージをコンパイルし直しており、Go ビルドキャッシュが効いていなかった。

満たすべき制約は次のとおりである。

- [[0043]]・[[0044]] は `accepted` のため既存行を書き換えない。DocDag の `leaf_of: supersedes` 制約により、[[0021]]・[[0043]]・[[0044]] の前例どおり `depends-on` で接続し、部分改定する条項（[[0044]] 決定 3 のキャッシュキー、[[0044]] 決定 1・2 および [[0043]] 決定 4 の特権テスト実行手順）を本文に明記する。
- [[0021]] の必須チェック名維持・YAML `if:` 禁止、および [[0044]] 決定 4 の `zizmor --pedantic --strict-collection --offline .` ゼロ検出を維持する。
- `go test -c` は単一パッケージのみを対象とするため、[[0043]] 決定 4 が `./core/netpol/...` と再帰指定していた `netpol-nftables` で将来サブパッケージのテストが静かに脱落しない保証を置く。

## 決定

**`lean.yml` と `drt.yml` の Lean キャッシュキーをターゲット別に分離し、`node-containerd` と `netpol-nftables` では `-race` テストバイナリを `sudo` 外で事前コンパイルして `actions/setup-go` のビルドキャッシュを再利用する。**

1. **Lean キャッシュキーを `lean-spec-` と `lean-drt-` に分離する（[[0044]] 決定 3 のキャッシュキーを部分改定）。**
   - `.github/workflows/lean.yml` の `actions/cache` は `key: lean-spec-${{ runner.os }}-${{ hashFiles('spec/lean-toolchain', 'spec/lake-manifest.json', 'spec/lakefile.toml') }}-${{ hashFiles('spec/**/*.lean') }}`、`restore-keys: lean-spec-${{ runner.os }}-${{ hashFiles('spec/lean-toolchain', 'spec/lake-manifest.json', 'spec/lakefile.toml') }}-` とする。
   - `.github/workflows/drt.yml` の `actions/cache` は `key: lean-drt-${{ runner.os }}-${{ hashFiles('spec/lean-toolchain', 'spec/lake-manifest.json', 'spec/lakefile.toml') }}-${{ hashFiles('spec/**/*.lean') }}`、`restore-keys: lean-drt-${{ runner.os }}-${{ hashFiles('spec/lean-toolchain', 'spec/lake-manifest.json', 'spec/lakefile.toml') }}-` とする。
   - キャッシュ対象パス（`~/.elan`・`spec/.lake`）、40 桁 SHA 固定、YAML `if:` 不使用の Elan 導入判定は [[0044]] 決定 3 を維持する。
2. **特権結合ジョブ 2 本の `-race` テストバイナリを非 `sudo` で事前コンパイルする（[[0043]] 決定 4・[[0044]] 決定 1–2 を部分改定）。**
   - `ci.yml` の `node-containerd` は、非特権ユーザーのまま `go test -race -tags containerd -c -o "${RUNNER_TEMP}/node-containerd.test" ./core/node` でバイナリを事前コンパイルし、その後 `sudo env ... "${RUNNER_TEMP}/node-containerd.test" -test.v -test.count=1` で実行する。テスト本体が `sudo` 下で実行する補助の `go build`（`core/node/containerd_linux_test.go`）が `~/.cache/go-build` を root 所有にしないよう、`sudo` 環境の `GOCACHE="${RUNNER_TEMP}/go-build"` 隔離は実行側のみ維持する。
   - `ci.yml` の `netpol-nftables` は、非特権ユーザーのまま `go test -race -tags nftables -c -o "${RUNNER_TEMP}/netpol-nftables.test" ./core/netpol` でバイナリを事前コンパイルし、その後 `sudo env ... "${RUNNER_TEMP}/netpol-nftables.test" -test.v -test.count=1` で実行する。`go vet -tags nftables ./core/netpol/...` は再帰指定のまま維持する。
3. **`core/ci_test.go` にキャッシュキー分離と `core/netpol/` サブパッケージ脱落防止ガードを固定する。**
   - `core/ci_test.go` で `lean.yml` の `lean-spec-`、`drt.yml` の `lean-drt-`、および `ci.yml` の非 `sudo` `-c` 事前コンパイル＋`-test.count=1` 実行を契約検査する（`-run` 禁止は維持）。
   - `netpol-nftables` の対象を `./core/netpol/...` から `./core/netpol` へ絞ったことに伴う脱落リスクを防ぐため、`core/ci_test.go` に `filepath.WalkDir` 検査を置き、`core/netpol/` 配下のサブディレクトリに `*_test.go` が追加された場合は `ci.yml` へ組み込むまで CI を失敗させる。

## 根拠（調査結果・出典）

- **リポジトリの実コードとワークフロー構成（2026-11-30 確認）**：
  - `spec/Nayutar.lean:1-2`（`lean.yml` の `lake build` 対象）は `Nayutar.Proofs` を含む全体を構築するのに対し、`spec/Nayutar/Drt.lean:1-16`（`drt.yml` の `lake build nayutar-drt` 対象）は `Proofs/` を参照しない。
  - `.github/workflows/lean.yml:49-51`・`.github/workflows/drt.yml:46-48` でキーを `lean-spec-` / `lean-drt-` へ分離済みであり、`core/ci_test.go` が両キーの一致と分離を検査する。
  - `.github/workflows/ci.yml:328,355-361`（`node-containerd`）および `:382,407-414`（`netpol-nftables`）で、非 `sudo` の `go test -race -c` によりランナーユーザーの `~/.cache/go-build` を再利用しつつ、`sudo` 側のテスト実行で root 所有ファイルがキャッシュへ混入しない構造を確認した。
  - `core/netpol/` 配下には現時点でサブディレクトリが 0 件であることを確認した。
- **GitHub Actions キャッシュの一次仕様（2026-11-30 確認）**：
  - GitHub Actions Dependency Caching（https://docs.github.com/en/actions/writing-workflows/choosing-what-your-workflow-does/caching-dependencies-to-speed-up-workflows ）：キャッシュエントリはキー単位で不変（immutable / write-once）であり、同一キーで既にエントリが保存されると後発ジョブはそのキーを上書きできない。ビルド成果物の集合が異なる 2 ジョブ（`lake build` と `lake build nayutar-drt`）は別キーへ分ける必要がある。

## 検討した代替案

- **`drt.yml` でも `lake build`（全証明を含む）を実行して同一キャッシュキーを共有する**：キャッシュ容量を 1 系統に抑えられる。しかし `drt.yml` の役割は DRT 実行ファイル `nayutar-drt` の駆動であり、`Proofs/` の変更ごとに全証明ビルドを `drt` ジョブへ背負わせると [[0043]] の重複排除に逆行するため採らない。
- **`sudo` 実行後に `chown -R` で `~/.cache/go-build` の所有者を戻し、`sudo` 下で直接 `go test -race` を走らせる**：`./core/netpol/...` の再帰指定を保てる。しかし `sudo` 実行中の失敗や中断で root 所有ファイルが残りやすく、かつコンパイル自体を特権で走らせる必要がない（最小権限の原則にも反する）。非特権での `-c` 事前コンパイル＋`core/ci_test.go` のサブパッケージガードのほうが安全かつ明快である。
- **`node-containerd` と `netpol-nftables` の `actions/setup-go` だけ `cache: false` に戻す**：権限問題を避けられる。しかし `-race` 標準ライブラリ再コンパイルのコストが毎回発生し [[0044]] の目的に反するため採らない。

## 影響とトレードオフ

- **得るもの**：`lean.yml` と `drt.yml` の先着競争による `Proofs/*.olean` キャッシュ欠損が消え、`node-containerd` と `netpol-nftables` でも `actions/setup-go` の `-race` ビルドキャッシュが実際に効くようになる。テストのコンパイル工程も特権（`sudo`）の外へ出せる。
- **失うもの**：`spec/.lake` と `~/.elan` のキャッシュが `lean-spec-` と `lean-drt-` の 2 系統になるため、10 GB 枠に対する Lean キャッシュ使用量が約 2 倍になる（Mathlib 不使用のため小型で枠内に収まる見込みだが実測で確認する）。また将来 `core/netpol/` にサブパッケージのテストを足す際は `ci.yml` の明示更新が要る。
- **引き受けるリスク**：`core/netpol/` のサブパッケージ追加時に `ci.yml` の更新を忘れるリスクは、決定 3 の `core/ci_test.go` ガードで機械的に遮断する。
- **今後の検証ゲート**：`go test -count=1 ./core`、`zizmor --pedantic --strict-collection --offline .`、`docdag validate --immutable-since main && docdag lint --strict` の通過、および CI 上での `lean.yml`・`drt.yml`・`node-containerd`・`netpol-nftables` のキャッシュヒット確認。

## 関連ADR

- [[0043]]：決定 4 で `node-containerd`・`netpol-nftables` の `-race` 単一実行を定めた親 ADR。本 ADR は非 `sudo` での `-c` 事前コンパイルと `core/netpol/` サブパッケージガードを補足する。
- [[0044]]：決定 1〜3 で Go・Lean ビルドキャッシュと `zizmor --pedantic` 適合境界を定めた親 ADR。本 ADR は決定 3 のキャッシュキーを `lean-spec-` / `lean-drt-` に分離し、決定 2 の Go キャッシュが特権結合ジョブでも実効するよう改定する。
- [[0021]]：必須チェック名維持と YAML `if:` 禁止を定める。
- [[0031]]・[[0033]]：`node-containerd` および `netpol-nftables` ジョブの親 ADR。
