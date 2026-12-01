---
title: Kubernetes v1.37 差分オラクルワークフローを main push と毎晩の定期実行で運用し、7 日連続偽陽性 0 件を G0 合格記録とする
status: accepted
date: 2026-11-28
depends-on: ["0018", "0021", "0041", "0043", "0044"]
---

# 0045: Kubernetes v1.37 差分オラクルワークフローを main push と毎晩の定期実行で運用し、7 日連続偽陽性 0 件を G0 合格記録とする

## コンテキスト

[[0018]] 決定 1 は G0 の合格条件として「`kind` 上の Kubernetes v1.37 に対する差分が 30 シナリオ以上、偽陽性 0 件で通る」ことを定めており、同 ADR の根拠節は初期値の基準として「毎晩完走し偽陽性が 1 週間 0 件であること」を挙げている。[[0041]] がこの差分オラクル（`core/k8sdiff`・単一ノード `kind v0.33.0` + `kwok v0.8.0` + `kube-network-policies`・`EQUIV` / `DIVERGE-SPEC` 30 シナリオ以上）の技術構造を定めた。

残る判断は、この新規ワークフローを CI 上でどのトリガ・ランナー固定・セキュリティ規律で運用し、いつをもって [[0018]] 決定 1 が達成されたと記録するかである。次の 3 つの運用制約を同時に満たす必要がある。

- **private リポジトリのランナー利用枠**：本リポジトリは private であり（[[0021]]）、標準 GitHub-hosted ランナーは 2 vCPU / 7–8 GB RAM / 14 GB SSD かつ実行分数課金となる。[[0043]]・[[0044]] で既存 CI の消費を削った直後に、頻繁な PR push ごとへ `kind` クラスタ起動ジョブを無条件追加すると再び利用枠を圧迫する。
- **`ubuntu-latest` の暗黙移行**：GitHub Actions の `ubuntu-latest` は 2026-10-19〜11-19 に `ubuntu-24.04` から `ubuntu-26.04` へ移行した。ランナー OS やカーネル・cgroup 環境の暗黙変化は、7 日連続の偽陽性 0 件判定に無関係な外乱を持ち込む。
- **既存必須 3 ワークフローとの責務分離**：[[0021]] 決定 4 は `ci.yml`・`lean.yml`・`drt.yml` の 3 ワークフローに対して `main` ルールセットの必須チェック化と `push`/`pull_request` 常時起動を課している。新規差分オラクルワークフローを最初から PR 必須チェックへ混ぜるか、独立ワークフローとして `main` push と毎晩実行で回すかを明示的に決める必要がある。

本 ADR は、`.github/workflows/k8s-diff.yml` の起動トリガ・ランナー環境固定・セキュリティおよび契約検査・7 日間 G0 合格記録の運用手順のみを定める。

## 決定

1. **既存必須 3 ワークフローから独立した `.github/workflows/k8s-diff.yml` を新設し、`main` push・毎晩の定期実行・手動起動の 3 トリガで運用する。**
   - 起動トリガは `push`（`branches: [main]`）、日次 `schedule`（毎日 UTC 固定時刻の cron 1 本）、および `workflow_dispatch` とする。
   - PR 毎のランナー利用分膨張を防ぐため、`pull_request` トリガは意図的に置かず、当面 [[0021]] の `main` ルールセット必須チェック対象にも含めない。差分ハーネスや変換核を触る PR では、`workflow_dispatch` またはローカル実行で事前確認し、`main` マージ直後の `push` 実行と毎晩の `schedule` 実行で継続監視する。
   - `concurrency` は `push`（`main`）および `schedule` 実行を途中キャンセルしない設定とし（`cancel-in-progress: false`）、毎晩の計測記録が途切れないようにする。

2. **ランナー環境・リソース設定・セキュリティ規律を既存 CI と統一する。**
   - `runs-on: ubuntu-24.04` を明示固定する（`ubuntu-latest` は使用しない）。
   - トップレベル `permissions: {}`、ジョブ `permissions: { contents: read }`、`actions/checkout` の 40 桁コミット SHA 固定＋`persist-credentials: false`、`timeout-minutes: 15`（単一共有クラスタ起動 20〜45 秒＋30 シナリオ以上 1〜2 分に対し十分な余裕）を設定する。
   - `kind` クラスタ起動前にホストの `inotify` 上限を引き上げる（`sudo sysctl -w fs.inotify.max_user_watches=524288 fs.inotify.max_user_instances=512`）。
   - `kind v0.33.0` バイナリ、`kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5`、`kwok v0.8.0` イメージ、`kube-network-policies` マニフェストはいずれも版と SHA-256（またはイメージダイジェスト）を固定検証する。
   - [[0044]] に従い `actions/setup-go` は `cache: true` とする一方、1〜1.5 GB 級の `kindest/node` イメージは 10 GB キャッシュ枠保護のため `actions/cache` に入れない。
   - テストは `go test -count=1 -v -tags k8sdiff ./core/k8sdiff/...` を実行し（`-run` による絞り込み、`|| true`、`continue-on-error`、およびテスト内 `t.Skip` を一切禁止）、`core/ci_test.go` の契約試験と `zizmor --pedantic --strict-collection --offline .` でこの形を機械検査する。

3. **「7 日連続の毎晩全件緑・偽陽性 0 件」を [[0018]] 決定 1 の運用上の合格証跡と定める。**
   - `k8s-diff.yml` の日次 `schedule` 実行が **7 日連続で全 30 シナリオ以上を成功し、かつ偽陽性（実装不具合ではない再試行・環境揺らぎによる失敗）が 0 件** となった時点で、該当 7 回のワークフロー実行 ID・対象コミット SHA・シナリオ総数を G0 合格記録として残し、[[0018]] 決定 1 の達成根拠とする。
   - 7 日間の計測中に偽陽性が 1 件でも発生した場合は、該当失敗を黙殺・単純リトライで通過させず、[[0041]] のハーネス側（収束バリア・正規化射影・`kube-network-policies` 同期対策等）を修正したうえで連続日数カウンタを 0 に戻す。なお `kube-network-policies` の同期レース起因の偽陽性を抑え切れない場合は [[0041]] 決定 2 の撤退基準に従い Calico へ切り替える。

## 根拠（調査結果・出典）

- **内部決定との整合**：
  - [[0018]] 決定 1 と根拠節は、G0 の仮説「Kubernetes をオラクルにした差分試験が自動で回る」の数値根拠として、`kind` v1.37 に対する 30 シナリオ以上が毎晩完走し偽陽性が 1 週間 0 件であることを挙げている。本 ADR の 7 日連続毎晩記録はこの基準をそのまま機械確認可能な運用手順へ落とす。
  - [[0021]] 決定 4 が常時起動と `main` ルールセット必須チェックを課しているのは既存の 3 ワークフロー（`ci.yml`・`lean.yml`・`drt.yml`）であり、独立ワークフロー `k8s-diff.yml` を `push: [main]` + 日次 `schedule` + `workflow_dispatch` で運用しても [[0021]] の契約に抵触しない。
  - [[0043]]・[[0044]] の CI 利用時間削減および 10 GB キャッシュ枠保護と整合させるため、PR 毎の起動を避け、かつ `kindest/node` を共有キャッシュへ入れない。
- **GitHub Actions ランナー仕様・移行・`kind` 起動コストの一次資料（2026-11-28 確認）**：
  - GitHub Actions ランナー仕様および `actions/runner-images`（https://docs.github.com/en/actions 、https://github.com/actions/runner-images ）：private リポジトリの標準ランナーは 2 vCPU / 7–8 GB RAM / 14 GB SSD（公開リポジトリは 4 vCPU / 16 GB RAM / 14 GB SSD）である。また `ubuntu-latest` は 2026-10-19〜11-19 に `ubuntu-24.04` から `ubuntu-26.04` へ移行済みであり、`ubuntu-24.04` を明示固定しないと OS・カーネル・Docker 環境が予告なく変化する。
  - `kind` 既知問題（https://kind.sigs.k8s.io/docs/user/known-issues/ ）：コンテナ化ノードはホストの `inotify` 上限を共有するため、CI での `Too many open files` を防ぐ `fs.inotify.max_user_watches=524288`・`fs.inotify.max_user_instances=512` の事前設定が公式推奨されている。
  - `kind` 単一ノード起動時間（https://github.com/kubernetes-sigs/kind ）：`ubuntu-24.04` での単一ノード起動は約 20〜45 秒（イメージ pull 8〜15 秒＋`kubeadm init` 10〜20 秒＋`kube-network-policies` 2〜10 秒＋`kwok` 1〜3 秒）であり、[[0041]] の単一共有クラスタ上で 30 シナリオ以上を実行しても 1 回あたり約 2〜3 分に収まる見込みである（実測値は初回 `main` push 後に確認する）。

## 検討した代替案

- **`k8s-diff.yml` を `pull_request` 必須チェックにして毎回の PR で実行する**：マージ前に差分退行を必ず止められる。しかし private リポジトリでの PR ごとのランナー消費が増え、Docker Hub の一時的障害やレート制限で無関係な文書・Lean 証明 PR まで停止するため、G0 段階では `main` push と毎晩実行に留める。
- **既存の `ci.yml` に `k8s-diff` ジョブを直接追加する**：ワークフロー数が 3 本のまま保てる。しかし `ci.yml` は [[0021]] 決定 4 により全 PR 常時起動が義務付けられており、PR 起動を避ける要件と両立しないため採らない。
- **日次 `schedule` のみとし `push: [main]` を置かない**：ランナー消費をさらに少し減らせる。しかし差分退行を入れたコミットの特定が最大 24 時間遅れ、複数 PR が重なると原因切り分けが難しくなるため、`main` push 時にも毎回走らせる。
- **毎晩 1 回の成功だけで G0 合格とする**：最短 1 日で G0 を閉じられる。しかし結果整合性・ネットワーク同期・ランナー性能差に潜む間欠的フレークを見逃し、「偽陽性 0 件」の主張が弱くなるため、[[0018]] 根拠の 1 週間基準に従い 7 日連続を要件とする。

## 影響とトレードオフ

- **得るもの**：PR の待ち時間とランナー利用分を増やさずに、`main` マージ直後の退行検出と 7 日連続毎晩完走による客観的な偽陽性 0 件証跡の双方を得られる。既存 `ci.yml`・`lean.yml`・`drt.yml` および `main` ルールセットへの影響もゼロである。
- **失うもの**：PR マージ前に自動で Kubernetes 差分が走らないため、差分退行が `main` に入ってから数分後に赤で検出される運用になる（変換核やハーネス変更時は手動 `workflow_dispatch` で補う）。
- **引き受けるリスク**：
  - `kindest/node` の Docker Hub からの毎回 pull がレート制限に当たると、プロダクト無関係の失敗（外部要因）が起きうる。実測で発生した場合は GHCR ミラーまたは認証付き pull を導入する。
  - GitHub Actions の `schedule` トリガは負荷状況により実行時刻が数分〜数十分ずれる場合がある（日次 1 回の完走記録という目的には影響しない）。
- **今後の検証ゲート**：[[0041]] の `core/k8sdiff` 実装後に `.github/workflows/k8s-diff.yml` を導入し、`core/ci_test.go` と `zizmor --pedantic --strict-collection --offline .` を通したうえで、`schedule` 実行の 7 日連続全件緑・偽陽性 0 件をもって [[0018]] 決定 1 の合格を記録する。将来 G1 以降でリポジトリを公開化した場合や、PR での差分退行が多発した場合は、`pull_request` トリガ追加を再評価する。

## 関連ADR

- [[0018]]：本 ADR が決定 1（「`kind` 上の Kubernetes v1.37 差分 30 シナリオ以上・偽陽性 0 件」）の運用上の合格証跡を定める G0 合格条件 ADR。
- [[0021]]：既存 3 ワークフローの常時起動と `main` ルールセット構成を定める。本 ADR はこれらに影響を与えず独立ワークフローを置く。
- [[0041]]：本 ADR が実行する Kubernetes v1.37（`kind` + `kwok`）差分オラクルの技術構成と 30+ シナリオ契約を定める。
- [[0043]]・[[0044]]：既存 CI の重複排除と Go・Lean キャッシュ有効化および 10 GB キャッシュ枠保護を定める。本 ADR はこれらの最適化と整合するトリガ・キャッシュ規律を採る。
