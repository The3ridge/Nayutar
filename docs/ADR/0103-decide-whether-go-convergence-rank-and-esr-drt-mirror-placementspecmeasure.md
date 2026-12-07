---
title: Go の配置収束 rank・clustersim 監視ゲート・esr DRT に Lean 証明の placementSpecMeasure を反映する
status: proposed
date: 2026-12-07
depends-on: ["0054", "0066", "0096"]
---

# 0103: Go の配置収束 rank・clustersim 監視ゲート・esr DRT に Lean 証明の placementSpecMeasure を反映する

## コンテキスト

[[0054]] は、調整核の spec 書き込み（外から書かれる入力が書き込み時点でストアと内容一致するもの）に対し、収束測度を増やさず、ストアを変える書き込みは厳密に減らす単調性を課している。[[0066]] はこの契約を `clustersim` の回復フェーズで実行時監視するため、Lean モデルと `nayutar-drt` の `esr` DRT で対にした Go の `specRank` 関数を用い、成功した spec 書き込みごとに非増加と狭義減少を検査することを定めた。

[[0054]] 時点の配置コントローラでは、`spec/placement` が必須 2 葉（`node`・`epoch`）のみであったため、`placementSpecRank`（`2 * |{u | unitPlacementSpecBad nodes u}|`）は 1 回の `Apply` または `Prune` で常に `2 -> 0` へ厳密に減少した。ところが [[0096]] の構造化デバイス配置結果（`spec/placement/devices`・`spec/placement/forTopology`）の導入に伴い、次の 2 段階遷移が生じた。

- **退避時デバイス割当クリア経路**: `u.spec.devices` が空であり、かつ `u.spec.placement = some cur` が退避対象ノード上にあって非空の `cur.devices` を持ち、さらに別の配置可能ノードが存在するとき、`reconcilePlacement`（`spec/Nayutar/Esr.lean:1148-1155`）および `ReconcilePlacement`（`core/controller/placement.go:81-94`）は `ModeApply` で退役葉を消せないため、1 手目で `ActionPrune` により `spec/placement` 全体を除去し（`placement = none`）、2 手目で `ActionApply` により別ノードへ再配置する。
- この 1 手目（`ActionPrune`）の前後では、除去前も `shouldEvictPlacement = true` により `unitPlacementSpecBad = true`、除去後も `placement = none` かつ配置可能ノードありにより `unitPlacementSpecBad = true` のままである。したがってストア版は進み内容も変わるのに、`placementSpecRank` は `2 -> 2` で厳密には減少しない。

このため Lean 証明では、旧補題 `applyPlacementAction_specRank_lt` が不成立となり、`spec/Nayutar/Proofs/Esr/Guarantee.lean:2395-2401` で `placementSpecMeasure := placementSpecRank + |{u | unitPlacementEvictDevices nodes u}|` を導入し、1 手目で `3 -> 2`、2 手目で `2 -> 0` と狭義減少する `applyPlacementAction_specMeasure_lt`（同 `:2620-2762`）へ置き換えた。閉じた系・開いた系の収束証明（`ClosedConvergence.lean`・`OpenConvergence.lean`）もこの `placementSpecMeasure` を辞書式測度の第 2 成分として使い、`placementSpecMeasure_eq_zero_iff`（`Guarantee.lean:2403-2420`）で不動点 `placementSpecRank = 0` に接続している。

一方、Go 実装（`core/controller/rank.go:226-234`・`:425-441`）、`clustersim` の実行時監視ゲート（`core/sim/clustersim/ctrl_gates.go:506-512`）、`core/controller/spec_rank_test.go`、および `esr` DRT（`spec/Nayutar/Drt/Esr.lean:790-797`・`core/drt/esr_drt_test.go:5076-5112`）は依然として `placementSpecRank` のみを反映しており、Go 側ゲートは現在もストア変更 spec 書き込みごとに狭義減少を直接アサートしている。このままでは、退避時デバイス割当クリア経路が `clustersim` や性質試験に現れた瞬間に正当な収束動作を偽陽性違反（`non_strict_decrease`）として落とす不整合が残る。Go の収束測度と `esr` DRT を Lean 証明の `placementSpecMeasure` に揃えるか、Go を `placementSpecRank` のまま残して監視条件を改めるかを決める必要がある。

## 決定

**Lean 証明の `placementSpecMeasure` を正準の配置 spec 収束測度として採用し、ユーザー適用の Lean モデル定義昇格を通じて Go の `core/controller`・`clustersim` 監視ゲート・`esr` DRT に一貫して反映する。** 既存の `placementSpecRank`・`placementRank`・`placementMatched` は不動点述語との整合のため意味を変えずに保持する。

1. **Lean モデルと DRT ブリッジ（単一の真実の源）**
   - `unitPlacementEvictDevices` と `placementSpecMeasure` の定義を `spec/Nayutar/Proofs/Esr/Guarantee.lean:2395-2401` から `spec/Nayutar/Esr.lean`（`placementSpecRank` 定義の直後）へ昇格させる。`spec/Nayutar/Esr.lean` は `spec/Nayutar/Statements/Esr.lean` から推移的に import されるユーザー所有ファイル（[[0042]]）であるため、この追記はユーザー手元で適用する。既存定義（`placementSpecRank`・`placementStatusRank`・`placementRank`・`placementMatched`）と `Statements/` 配下の定理主張は一切変更しない。
   - `spec/Nayutar/Proofs/Esr/Guarantee.lean` は昇格後の `Nayutar.Esr.placementSpecMeasure` をそのまま参照し、重複定義を持たない。
   - `spec/Nayutar/Drt/Esr.lean:790-797` の `placement_rank` 出力 JSON に `"placement_spec_measure"` 欄を追加し、証明で使われる定義と DRT が照合する定義を同一化する。

2. **Go の測度関数・実行時ゲート・性質試験・DRT**
   - `core/controller/rank.go` に `PlacementSpecMeasure(nodes []work.NodeCandidate, units []UnitItem) int`（`PlacementSpecRank(nodes, units)` に `unitPlacementEvictDevices(nodes, u)` を満たす `unit` 数を足した値）を追加する。`PlacementSpecRank`・`PlacementStatusRank`・`PlacementRank`・`ProjectedPlacementMatched` の定義は維持する。
   - `core/sim/clustersim/ctrl_gates.go` の `RankMonitor.ObserveWrite` について、回復フェーズの配置 spec 書き込みに対する非増加・狭義減少検査（`:506-512`）および status 書き込み時の spec 測度不変性集計（`:419`）の対象を `PlacementSpecRank` から `PlacementSpecMeasure` へ切り替える。
   - `core/controller/spec_rank_test.go` の配置 spec 単調性・狭義減少アサーション（`:867-874`・`:895-898`・`:1010-1019`・`:1343-1350`）を `PlacementSpecMeasure` 基準へ改め、退避ノード上の `placement.devices` 非空かつ別ノード配置可能な非デバイス `unit` に対する 2 段階遷移（`Prune` で `3 -> 2`、続く `Apply` で `2 -> 0`）を試験ケースに含める。
   - `core/drt/esr_drt_test.go`（`:5076-5112`・デコード・比較・変異検査）で `placement_spec_measure` を Go と Lean で厳密照合し、`unitPlacementEvictDevices` 項の欠落を検出する変異フックを追加する。

3. **[[0054]]・[[0066]] の契約との関係**
   - [[0054]] の「外から書かれる入力が現在と内容一致するストア変更 spec 書き込みは収束測度を厳密に減らす」契約と、[[0066]] の「回復フェーズで Lean と DRT 対にした Go 関数により狭義減少を実行時監視する」原則は維持し、配置コントローラの監視対象測度のみを `placementSpecRank` から `placementSpecMeasure` へ精細化する。`placementSpecMeasure = 0 ↔ placementSpecRank = 0` のため、不動点（`ProjectedPlacementMatched`）の判定条件は変わらない。

## 根拠（調査結果・出典）

1. **Go 側消費者における狭義減少アサーションの実態調査（問いへの結論）**
   Go 側の主要消費者は不動点ゼロや非増加だけではなく、**アクション 1 手ごとの狭義減少を明示的にアサートしている**ため、退避時デバイス割当クリア経路では現行の `PlacementSpecRank` のままでは破綻する。各消費者の検査内容は次のとおりである。
   - `core/sim/clustersim/ctrl_gates.go:506-512`（`RankMonitor.ObserveWrite`）：回復フェーズで外から書かれる入力（`Nodes`）が書き込み時点で現在であるすべての配置 spec 書き込みに対し、`rankAfter > rankBefore` を `rank_increased`、`obs.RevAfter > obs.RevBefore && rankAfter >= rankBefore` を **`non_strict_decrease` 違反**として記録し、`core/sim/clustersim/controller_clustersim_test.go:392-394` で試験を即失敗させる。また `ctrl_gates.go:419-424` は status 書き込み時の `PlacementSpecRank` 変化数と `PlacementRank` 増加数を統計記録し、`ctrl_gates.go:171-174` は不動点不一致時の診断出力に `PlacementSpecRank` と `PlacementStatusRank` を用いる。なお現行の `clustersim` シナリオ群は `unit` の `spec/placement/devices` をまだ投入していないため顕在化していないだけである。
   - `core/controller/spec_rank_test.go:867-874`（`TestSpecRankPlacementExhaustiveGrid`）：`after > before` の非増加違反に加え、`changed && after >= before` で **狭義減少を強制**する（版再利用時は `:895-898` で非増加のみ検査）。
   - `core/controller/spec_rank_test.go:1010-1019`（`TestSpecRankPlacementDeviceAllocations`）：D2/D3 の非退避 3 ケースに対し `before != 2 || after != 0`（`:1016-1018`）で **1 手での狭義減少を強制**する（退避ノード＋`placement.devices` ケースは未収録）。
   - `core/controller/spec_rank_test.go:1343-1350`（`TestSpecRankMonotonicitySeededRandomTracesOnRealObjects`）：`unitsSpecsChanged(beforeUnits, afterUnits) && afterRank >= beforeRank`（`:1347-1349`）で **狭義減少を強制**する。
   - `core/controller/device_reconcile_test.go:1581-1595`：非退避ケースに対して `ActionPrune` 時の `PlacementSpecRank` 狭義減少（`:1586-1588`）、全操作での `PlacementRank` 狭義減少（`:1589-1591`）、および不動点での `PlacementRank == 0`（`:1593-1595`）をアサートする。
   - `core/controller/rank_test.go:671-875` および `core/drt/esr_drt_test.go:5076-5112`：単一状態での値一致および不動点 `ProjectedPlacementMatched`（`PlacementRank == 0`）のみを検査し、ステップ間の遷移は検査しない。

2. **形式性質と Lean 証明との整合**
   - `spec/Nayutar/Esr.lean:1148-1155` と `core/controller/placement.go:81-94` は、退避対象ノード上で `u.spec.devices` が空かつ `cur.devices` が非空のときに `placement` 全体を `Prune` する同一の分岐を持つ。
   - `spec/Nayutar/Proofs/Esr/Guarantee.lean:2395-2420` は `unitPlacementEvictDevices` と `placementSpecMeasure` を定義し、`placementSpecMeasure_eq_zero_iff` により `placementSpecMeasure = 0 ↔ placementSpecRank = 0` を証明している（`unitPlacementEvictDevices = true` なら必ず `shouldEvictPlacement = true` すなわち `unitPlacementSpecBad = true` であるため）。
   - 同 `:2620-2762`（`applyPlacementAction_specMeasure_lt`）は、すべての spec 書き込み（退避時デバイス割当クリアの `Prune` を含む）で `placementSpecMeasure` が厳密に減少することを証明しており、同 `:2764-2797`（`applyPlacementAction_specMeasure_le`）および `:2799-2850`（`applyPlacementAction_statusRank_lt`）は `.patchStatus` に対して `placementSpecMeasure` が不変であることを証明している。
   - `spec/Nayutar/Proofs/Esr/ClosedConvergence.lean:538, 1251, 1447, 1642` および `spec/Nayutar/Proofs/Esr/OpenConvergence.lean:2009, 2035, 2245, 2406-2419` は、`placementSpecMeasure` を辞書式収束測度の第 2 成分として用いている。

3. **モデル昇格と保護境界の整合**
   - `spec/Nayutar/Statements/Esr.lean:1` は `Nayutar.Esr` を import しているため、[[0042]] により `spec/Nayutar/Esr.lean` はユーザー所有保護対象であり、`spec/Nayutar/Drt/Esr.lean:2` も `Nayutar.Esr` のみを import する。`placementSpecMeasure` を `spec/Nayutar/Esr.lean` へ純粋に追加定義すれば、既存定義や保護定理主張の構文・意味を一切変えずに、`Proofs` と `Drt` が単一の Lean 定義を共有できる。

## 検討した代替案

1. **代替案 (b-1): Go を `placementSpecRank` のまま残し、配置ゲートの検査を非増加（`after <= before`）へ緩和する**
   - **棄却理由**: [[0054]] の狭義減少契約と [[0066]] 決定 3 の趣旨に反する。非増加だけでは、版再利用や誤った `Apply`/`Prune` がストア版を進めつつ同じ不良状態を書き直し続ける非進捗ループを書き込み時点で捕捉できず、`20×R` イベント予算切れまで遅延検出し、`VisitedSnapshots` による即座の異常特定能力を失う。

2. **代替案 (b-2): Go を `placementSpecRank` のまま残し、`ctrl_gates.go` や各テストに「退避時デバイス割当 `Prune` だけ狭義減少を免除する」特例分岐を入れる**
   - **棄却理由**: この特例条件は事実上 `unitPlacementEvictDevices` を非形式的に再実装するものであり、Lean 証明の測度とも `esr` DRT とも機械的に結ばれない。[[0066]] の核心である「Lean モデルと DRT で対にした単一の Go 関数で監視する」原則を破り、`ctrl_gates.go` と `spec_rank_test.go` の複数箇所へ特例が散在して将来の仕様変更時にドリフトする。

3. **代替案 (c-1): `spec/Nayutar/Esr.lean` には触れず、`spec/Nayutar/Drt/Esr.lean` 側に `placementSpecMeasure` の複製定義（ブリッジ関数）だけを置く**
   - **棄却理由**: `Proofs/Esr/Guarantee.lean` の定義と `Drt/Esr.lean` の定義が二重管理になり、両者の一致を型検査で保証できない（`Drt` から `Proofs` を import すると DRT バイナリが証明全体に依存し、モデル対実装の DRT 境界を崩す）。ユーザー所有ファイルへの 6 行の純粋追記のコストを惜しんで仕様とオラクルの分離リスクを抱えるのは本末転倒である。

4. **代替案 (c-2): `placementSpecRank` 自体を `placementSpecMeasure` の式に書き換える（または `ApplyExact` 導入まで先送りする）**
   - **棄却理由**: `placementSpecRank` は `Statements` が推移的に依存する `placementRank`・`placementMatched` の構成要素であり、既存定義の書き換えは保護主張の再レビュー範囲と既存テストの期待値（重み 2）を不要に広げる。また将来の原子的適用＋退役入口の導入を待つ案は、現行の 2 段階 `Prune`→`Apply` が実在する間に監視ゲートと性質試験の盲点を放置することになる。仮に将来 1 手化されても、`placementSpecMeasure` は `unitPlacementEvictDevices = false` で常に `placementSpecRank` と一致するため後方互換に破綻しない。

## 影響とトレードオフ

- **得るもの**: Lean の収束証明（`applyPlacementAction_specMeasure_lt`・`ClosedConvergence`・`OpenConvergence`）、`esr` DRT、`clustersim` の回復フェーズ狭義減少ゲート、`core/controller/spec_rank_test.go` の 4 層すべてが単一の配置 spec 測度 `placementSpecMeasure` で一致する。退避時デバイス割当クリア経路を `clustersim` や性質試験へ投入しても偽陽性が出ず、同時に [[0054]]・[[0066]] の狭義減少検出能力を維持できる。
- **失うもの**: 配置コントローラの spec 測度として `PlacementSpecRank`（不動点・`PlacementRank` の構成要素）と `PlacementSpecMeasure`（狭義減少の実行時監視・証明測度）の 2 つの関数名が並存するわずかな概念コスト、および `spec/Nayutar/Esr.lean`（ユーザー所有）への追記に伴う 1 回のユーザー適用手順。
- **引き受けるリスク**: `placementSpecMeasure` は `unitPlacementEvictDevices` の項を含むため、将来さらに別の 2 段階 `Prune`→`Apply` 経路（例：`forTopology` 単独退避や実デバイススケジューラ導入時の新状態）が `ReconcilePlacement` に追加された場合、同様に測度の精細化とユーザー適用が必要になる。また、`core/controller/device_reconcile_test.go:1589-1591` のように `PlacementRank` 全体（status 込み）の狭義減少をアサートするテストは、退避時デバイス割当 `Prune` の前後で `PlacementStatusRank` が `0 -> 1` へ増え得る点に注意が必要である（spec 書き込みで status rank が増え得ることは [[0054]] の仕様どおりであり、狭義減少は `PlacementSpecMeasure` 側で検査すべきである）。
- **今後の検証ゲート**:
  1. ユーザーが `spec/Nayutar/Esr.lean` へ `unitPlacementEvictDevices`・`placementSpecMeasure` を適用したうえで、`(cd spec && lake build)`、`cmd/check-protected-theorems`、`(cd spec && lake comparator)` が既存の保護定理主張を一切変えず緑で通ること。
  2. `go test -tags drt ./core/drt` で `placement_spec_measure` が Go・Lean 間で既知乖離 0 件で一致し、`esrHooks` の変異検査が `unitPlacementEvictDevices` 項の欠落を検出すること。
  3. `go test ./core/controller/... ./core/sim/clustersim/...` で、退避ノード上の `placement.devices` 非空＋別ノード配置可能ケースを含む `spec_rank_test.go` と `clustersim` 回復フェーズ監視ゲートが `non_strict_decrease` なしで通ること。
- **未確認事項**:
  - 本 ADR 起票時点では `go test`・`go test -tags drt`・`lake build`・`lake comparator` を実行していない（設計決定段階でありコードおよび Lean ファイルは未編集）。
  - `clustersim` の既存シナリオ群に `spec/placement/devices` を持つ `unit` の退避シナリオをどの粒度で追加するか、および `device_reconcile_test.go:1581-1595` のような個別ユニットテストの拡張範囲は実装時に確定する。

## 関連ADR

- [[0054]]: 調整核 spec 操作の単調性・狭義減少契約を定めた前提 ADR。本 ADR はその狭義減少契約を配置コントローラ側で維持するため、測度を `placementSpecRank` から `placementSpecMeasure` へ精細化する。
- [[0066]]: `clustersim` 回復フェーズでの実行時 `specRank` 狭義減少監視と `esr` DRT 対照を定めた前提 ADR。本 ADR は配置コントローラ側の監視関数と DRT 出力に `placementSpecMeasure` を追加・切替する。
- [[0096]]: `unit` の構造化デバイス要求と `spec/placement/devices` を導入した前提 ADR（`proposed`）。本 ADR が対処する退避時 2 段階 `Prune`→`Apply` 経路の発生源である。
- [[0042]]: `Statements` から推移的に import される `spec/Nayutar/Esr.lean` をユーザー所有保護対象とする規則。本 ADR で `placementSpecMeasure` をモデルへ昇格させる際の適用境界の根拠である。
