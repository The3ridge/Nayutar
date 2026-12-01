---
title: 必須チェック名と検証強度を保ったまま、既存 CI の重複テスト実行を解消し etcd DRT を並列化する
status: accepted
date: 2026-11-28
depends-on: ["0017", "0018", "0020", "0021", "0024", "0031", "0032", "0033", "0035"]
---

# 0043: 必須チェック名と検証強度を保ったまま、既存 CI の重複テスト実行を解消し etcd DRT を並列化する

## コンテキスト

本リポジトリは private であり（[[0021]]）、すべての PR と `main` push が 3 ワークフロー 12 ジョブ（`.github/workflows/ci.yml` 10 ジョブ・`drt.yml` 1 ジョブ・`lean.yml` 1 ジョブ）を毎回起動して GitHub Actions の利用枠を消費する。機能の積み上げに伴い CI の総所要時間とランナー利用分が増大し、[[0021]] の見直し条件（2）「常時起動による CI の所要時間や利用枠が運用の妨げになったとき」に該当する水準へ達している。

既存ワークフローとテスト実装を精査した結果、検証強度・必須ステータスチェック名・常時起動契約を一切損なわずに削減できる 5 つの純粋な重複・直列ボトルネックが確認された。

1. **`drt.yml` の 12 スイート二重実行と `etcd` DRT の単一ゴルーチン直列実行**：`drt.yml` は第 1 ステップで `go test -count=1 -tags drt ./core/drt/...`（全 12 件の純粋 DRT スイート）を実行した直後、第 2 ステップで `-run` なしの `go test -count=1 -tags "drt etcd" ./core/drt/...` を実行している。12 件の純粋 DRT ファイルはいずれも `//go:build drt` を持つため、第 2 ステップが `TestEtcdStoreMatchesLeanModel` 1 件のために全 12 スイート（PR 12,000 件／`main` push 120,000 件）を丸ごと再実行している。さらに `core/drt/store_etcd_drt_test.go` は 1 つの 3 メンバー etcd クラスタ上で全ケースを 1 ゴルーチン直列に流している。
2. **`Go core` マトリクスの 4 重実行**：`ci.yml` の `go` ジョブは `go-version` マトリクス（`"1.27.3"` と `"1.27"`）の双方で `go test ./...` と `go test -race ./...` を直列実行している（[[0035]] 決定 1）。しかしリポジトリ全体で `//go:build !race` を持つファイルは `core/liveness/livesim/seeds_norace_test.go` の 1 件のみであり、その他の全アサーションは `go test -race ./...` 内で重複実行されている。
3. **実環境結合ジョブ 3 本の非 `-race` / `-race` 二重実行と範囲過剰**：`store-etcd`・`node-containerd`・`netpol-nftables` は対象パッケージに `//go:build !race` ファイルが存在しないにもかかわらず、いずれも通常 `go test` と `go test -race` を連続 2 回走らせている。さらに `node-containerd` は `./core/node/...` 指定のため `//go:build linux && containerd` を持たない `core/node/nodesim`（100 回決定性＋120 シード）まで `sudo` 下で 2 回再実行しており、`netpol-nftables` は `lean.yml` の `bwrap` 導入と異なり毎回無条件に `sudo apt-get update && sudo apt-get install` を実行している。
4. **`vulncheck` の 3 回直列実行**：`ci.yml` の `vulncheck` ジョブは `govulncheck -test ./...`・`-tags drt,etcd ./...`・`-tags drt,etcd,containerd,nftables ./...` を 3 回直列実行している。リポジトリに `!drt`・`!etcd`・`!containerd`・`!nftables` の否定ビルドタグを持つファイルは 0 件であるため、3 回目の実行は 1・2 回目の厳密な上位集合である。
5. **`test-comparator-rejections.sh` による全 88 定理 `lake comparator` の 3 回再実行**：`lean.yml` は `spec/` 全体の `lake comparator` を通した後、`scripts/tests/test-comparator-rejections.sh` が `spec/Nayutar/Proofs/Register.lean` を直接書き換えて全 88 定理を含む `Nayutar.Statements`/`Nayutar.Proofs` 全体に対し `lake comparator` をさらに 3 回（`weakened`・`sorry`・`axiom`）実行している。

本 ADR は、キャッシュの有効化（[[0044]]）や新規差分オラクルワークフローの起動方針（[[0045]]）とは明確に分離し、既存 3 ワークフローにおける重複実行の排除と並列化のみを定める。なお `docdag.yaml` は `depends-on` の接続先が `supersedes` されていない葉であることを要求し、[[0031]]・[[0035]] には受理済み後続 ADR からの依存辺があるため、[[0021]] の前例に従い `depends-on` で接続したうえで本 ADR が改定する条項（[[0031]] 決定 5 および [[0035]] 決定 1 の一部）を本文に明記する。

## 決定

1. **既存ワークフローの必須チェック名・常時起動・検証強度の不変条件をすべて維持する。**
   - `ci.yml`・`lean.yml`・`drt.yml` のジョブ名（`Go core (1.27.3)`・`Go core (1.27)` を含む）は一切変更せず、[[0021]] の `main` ルールセット設定変更を不要にする。
   - 3 ワークフローの `push` / `pull_request`（`branches: [main]`）常時起動、および `paths:`・`paths-ignore:`・`types:`・YAML `if:` 禁止（[[0021]] 決定 4）を維持する。
   - [[0018]] 決定 2・3・7 の DRT ケース数（PR `1,000`、`main` push `10,000`）、[[0024]] 決定 12 の `livesim` 非 `-race` 既定 30 シード＋全 `regressionSeeds`、および [[0015]]・[[0032]]・[[0035]] の同一シード 100 回 `TraceHash` 一致検証は一切削減しない。

2. **`drt.yml` の純粋 DRT 二重実行をサブパッケージ分離で解消し、3 メンバー `etcd` DRT を独立クラスタ並列化する。**
   - 決定 5 の否定ビルドタグ禁止（`!etcd` を使わず `vulncheck` 上位集合性を保つ規則）と整合させるため、排他ビルドタグではなく **サブパッケージ分離** を採る。すなわち `TestEtcdStoreMatchesLeanModel`（`//go:build drt && etcd`）を専用サブパッケージ `core/drt/etcddrt` へ移し、`drt.yml` では第 1 ステップを `go test -count=1 -tags drt ./core/drt`、第 2 ステップを `go test -count=1 -tags "drt etcd" ./core/drt/etcddrt` とする。これにより 12 件の純粋 DRT スイート二重実行を完全に解消しつつ、`core/ci_test.go` の `-run` 禁止規則と否定ビルドタグゼロ契約の双方を守る。
   - `TestEtcdStoreMatchesLeanModel` はケース列を $K$ 個（既定 4、環境に応じて上限設定）の独立シャードへ分割し、各ワーカーが独立した `etcdtest.Start()` 3 メンバークラスタ（[[0020]] のファイルロック付きポートブロックを利用）上で `storetest.Scope` のリビジョン単調性を保ったまま並列実行する。

3. **`Go core` マトリクスを非対称構成へ改定し、延べ実行回数を 4 回から 2 回へ削減する（[[0035]] 決定 1 の直列二重実行を改定）。**
   - 必須チェック名（`Go core (1.27.3)`・`Go core (1.27)`）と YAML `if:` 禁止（決定 1）を保つため、マトリクス軸を増やさず単一 `go-version` マトリクス（`["1.27.3", "1.27"]`）のまま `run:` シェル内の `GO_VERSION="${{ matrix.go-version }}"` 分岐で役割を分ける。
   - `Go core (1.27.3)`（言語下限）は `go vet ./...` および非 `-race` の `go test ./...`（`livesim` 既定 30 シード＋全 `regressionSeeds`＋100 回決定性検証を含む）を実行する。
   - `Go core (1.27)`（最新 1.27 系列）は `go test -race ./...`（全アサーション＋TSan データ競合検出＋自動 `-d=checkptr`＋`livesim` `-race` 100 回並列検証）に加えて、リポジトリ唯一の `//go:build !race` ファイルが属する `./core/liveness/livesim` に対して非 `-race` 実行（`go test -count=1 ./core/liveness/livesim`）を行う。
   - `core/ci_test.go` に「`//go:build !race` を持つファイルが既知の許可リスト（現状 `core/liveness/livesim/seeds_norace_test.go` のみ）以外へ増えた場合は失敗する」契約検査を追加し、将来 `!race` テストを追加した際に最新系列で取りこぼす経路を塞ぐ。

4. **実環境結合ジョブ 3 本を `-race` 単一実行へ統合し、対象範囲と導入手順の無駄を除く（[[0031]] 決定 5 の通常＋`-race` 二重実行を改定）。**
   - `store-etcd`・`node-containerd`・`netpol-nftables` はいずれも `go vet` を維持したまま、テスト実行を `go test -race -count=1 ...` の単一実行に統一する（`-run` は引き続き禁止）。
   - `node-containerd` の対象を `./core/node/...` から `./core/node` へ絞り、`//go:build linux && containerd` を持たない `core/node/nodesim` が `sudo` 下で重複実行されないようにする。
   - `netpol-nftables` のパッケージ導入ステップに `if ! command -v nft >/dev/null 2>&1 || ! command -v ip >/dev/null 2>&1` ガードを置き、既に導入済みのランナーでは `apt-get update` / `install` を省く。

5. **`vulncheck` を単一の厳密上位集合実行へ統合する。**
   - `ci.yml` の `vulncheck` ジョブは `govulncheck -test -tags drt,etcd,containerd,nftables ./...` の 1 回のみを実行する。
   - `core/ci_test.go` に「リポジトリ内のすべての Go ソースに `!drt`・`!etcd`・`!containerd`・`!nftables` の否定ビルドタグが存在しないこと」を検査する回帰試験を追加し、上位集合性が崩れた時点で即座に検出する。将来新たな結合ビルドタグ（[[0041]] の `k8sdiff` 等）を追加する際は、`core/boundaries_test.go` の `integrationTags`、`vulncheck` の `-tags` 上位集合、および本否定ビルドタグ不在検査の 3 箇所を同期更新する。

6. **`scripts/tests/test-comparator-rejections.sh` の負例 `lake comparator` 検証を極小 3 定理一時複製で実行する。**
   - `lean.yml` で本体の `check-protected-theorems` と全定理 `lake comparator` が完了した後の負例検証（`weakened`・`sorry`・`axiom`）は、本番 `spec/` をその場書き換えせず、`mktemp -d` 下に `Fixture/Register.lean`・最小 `Statements`/`Proofs`・3 定理 `comparator.json` と、本番 `spec/.lake` からのハードリンク複製（`cp -al`、シンボリックリンクによる `bwrap` マウント境界外参照を避ける構成）を配置した一時 Lake プロジェクトに対して `lake comparator` を 3 回実行する（`delete` 負例は従来どおり `check-protected-theorems` に対して実行する）。

7. **`core/ci_test.go` のワークフロー契約試験を本決定に合わせて更新する。**
   - `go`・`store-etcd`・`node-containerd`・`netpol-nftables`・`vulncheck`・`drt.yml`（および `core/drt/etcddrt` へのパス移動）に関する固定文字列・タグ検査を本決定のコマンド列へ更新しつつ、失敗の握りつぶし禁止・`-run` 禁止・`paths:`/`if:` 禁止・DRT ケース数検査は一切緩めない。

## 根拠（調査結果・出典）

- **実コード・ワークフロー監査の事実（2026-11-28 確認）**：
  - `.github/workflows/drt.yml`（L77–86）と `core/ci_test.go`（L693–730）：12 件の純粋 DRT ファイルはすべて `//go:build drt` であり、第 2 ステップ `-tags "drt etcd" ./core/drt/...` が全 12 スイートを再実行している。`core/drt/store_etcd_drt_test.go`（L18–58）は単一クラスタ上で全ケースを逐次実行しているが、`etcdtest.Start()` はファイルロック付きポートブロックで複数クラスタ並列起動に対応する（[[0020]]）。
  - `.github/workflows/ci.yml`（L166–203, L240–249, L341–348, L376–406, L433–439）：`Go core` の 2 脚が各々 7m13s〜10m 超を要し（[[0035]]）、リポジトリ全体の `//go:build` 走査で `!race` ファイルは `core/liveness/livesim/seeds_norace_test.go` の 1 件のみ、`!drt`・`!etcd`・`!containerd`・`!nftables` は 0 件、また `core/node` 配下で `containerd` タグを持つのは `core/node/containerd_linux_test.go` のみであることを確認した。
  - `scripts/tests/test-comparator-rejections.sh`（L12, L99–116）：`spec/Nayutar/Proofs/Register.lean` のみを改変しているにもかかわらず、`spec/` 全体（保護定理 88 件・`Proofs/Ownership.lean` 3,933 行を含む）に対して `lake comparator` を 3 回追加起動している。
- **Go `-race` 検出器・`checkptr`・`testing/synctest` の公式仕様（2026-11-28 確認）**：
  - Go Data Race Detector（https://go.dev/doc/articles/race_detector ）および Go 1.14 リリースノート（https://go.dev/doc/go1.14 ）：`go test -race` は `//go:build !race` で除外されない限り通常の `go test` と同一の全テスト・全アサーションを実行し、加えて ThreadSanitizer の動的データ競合検出と `-d=checkptr`（`unsafe.Pointer` のアラインメント・オブジェクト境界検査）を自動有効化する。CPU 負荷は 2〜20 倍・メモリは 5〜10 倍、同時生存ゴルーチン上限は 8,192 本、`CGO_ENABLED=1` を要する。
  - `testing/synctest` 公式文書（https://pkg.go.dev/testing/synctest ）：Go 1.25 で GA となった仮想時計バブルはデータ競合を排除しないため `-race` との併用が推奨され、仮想時計により `-race` の CPU 負荷下でもタイミング不安定を起こしにくい。
  - したがって、同一の結合スイートで非 `-race` と `-race` を二重実行する追加利得は極めて小さく、下限 Go 版（`1.27.3`）の非 `-race` 全件と最新 Go 版（`1.27`）の `-race` 全件＋`livesim` 非 `-race` に役割分担すれば、純粋 Go 非計測速度での試験と `-race` + `checkptr` の双方を重複なしで網羅できる。

## 検討した代替案

- **`ci.yml`・`lean.yml`・`drt.yml` に `paths-ignore:` や YAML `if:` による条件スキップを入れる**：文書のみ PR のランナー分を即座に 0 にできる。しかし [[0021]] 決定 4 が確認したとおり、`paths:` フィルタで未起動の必須チェックは Pending のままマージ不能になり、`if:` スキップは「走っていないのに緑」を生むため採らない。
- **`lean.yml` と `drt.yml` を 1 ワークフローへ統合する、または軽量リント 4 ジョブを統合する**：VM 起動回数をさらに減らせる。しかし [[0017]] 決定 3・[[0021]] 決定 5 によりワークフロー／ジョブ名変更はリポジトリ所有者の GitHub `main` ルールセット更新を伴うため、まずはルールセット変更不要な重複排除と [[0044]] のキャッシュ導入を先行させ、それでも利用枠が逼迫する場合にのみ別 ADR で検討する。
- **DRT のケース数を PR 1,000・`main` push 10,000 から引き下げる**：DRT の所要時間を直接減らせる。しかし [[0018]] 決定 2・3・7 の `supersedes` を要し検証強度も下がる。12 スイートの二重実行解消と `etcd` DRT の並列シャード化だけで大幅短縮できるため採らない。
- **`Go core (1.27.3)` と `Go core (1.27)` の両方で `-race` のみ実行し非 `-race` を完全に消す**：さらに短縮できる。しかし `core/liveness/livesim/seeds_norace_test.go`（30 シード）や非計測速度でのテスト実行が下限 Go 版で走らなくなるため、非対称マトリクスを採る。

## 影響とトレードオフ

- **得るもの**：[[0021]] のルールセット設定や [[0018]] の検証強度を一切変えずに、`drt.yml` の純粋 DRT 実行量 50% 削減・`etcd` DRT の 3〜4 倍高速化、`Go core` のテスト延べ回数半減、`store-etcd`・`node-containerd`・`netpol-nftables` の各約 50% 削減、`vulncheck` の約 65% 削減、`lean.yml` 負例 `lake comparator` の大幅短縮を同時に得られる。
- **失うもの**：Go `1.27.3`（言語下限）では `-race` を実行せず、`1.27`（最新）でのみ `-race` を実行する（同マイナー系列間の差はパッチのみ）。また実環境結合ジョブ 3 本では非 `-race` 単独の実行を省く。
- **引き受けるリスク**：
  - 将来 `store-etcd`・`node-containerd`・`netpol-nftables` あるいは否定ビルドタグ（`!drt` 等）を伴うテストを追加した場合、単一実行や上位集合 `vulncheck` から漏れる恐れがある。本 ADR 決定 3・5 の `core/ci_test.go` 回帰検査で機械的に検出・遮断する。
  - `TestEtcdStoreMatchesLeanModel` の 4 クラスタ並列起動により `drt` ジョブのメモリ・ポート消費が一時的に増える（private ランナー 2 vCPU / 7–8 GB RAM での実測値を見てワーカー数 $K$ を調整する）。
  - 本 ADR は [[0031]] 決定 5 および [[0035]] 決定 1 の一部を改定するが、DocDag の `leaf_of: supersedes` 制約により `depends-on` で接続している（[[0021]] と同じ留意事項）。
- **今後の検証ゲート**：後続の実装で `core/ci_test.go`・`go test ./...`・`go test -race ./...`・`drt.yml`（PR 1,000・`main` push 10,000）・`lean.yml`（本体 `lake comparator` と 3 定理一時複製での負例全 4 種拒否）・`zizmor --pedantic --strict-collection --offline .` を通過させ、改善前後のランナー分と壁時計時間を実測比較する。

## 関連ADR

- [[0015]]・[[0032]]：同一シード 100 回 `TraceHash` 一致検証の不変条件を定める。
- [[0017]]：DRT 枠組みと `lake comparator` 負例検証の要件を定める。
- [[0018]]：DRT ケース数（1,000 / 10,000）を含む G0 合格条件を定める。本 ADR は件数を変えない。
- [[0020]]：並列シャード化が前提とするファイルロック付き 3 メンバー `etcdtest` を定める。
- [[0021]]：必須チェック名維持と `paths:`/`if:` 禁止、および見直し条件（2）を定める。
- [[0024]]：`livesim` の既定 30 シード検証強度を定める。
- [[0031]]：本 ADR 決定 4 が決定 5 の通常＋`-race` 二重実行を `-race` 単一実行へ改定する `node-containerd` ジョブの親 ADR。
- [[0033]]：`netpol-nftables` ジョブを定めた ADR。
- [[0035]]：本 ADR 決定 3 が決定 1 の `Go core` 直列二重実行を非対称マトリクスへ改定する親 ADR。
- [[0044]]：本 ADR の重複排除と対になり、非公開テストワークフローでの Go・Lean ビルドキャッシュ有効化を定める。
- [[0045]]：既存 3 ワークフローと分離した `k8s-diff.yml` の実行頻度を定める。
