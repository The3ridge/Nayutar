---
title: ADR 0094 が置換したコントローラ SDK 操作集合・書き込み動詞・単調性論法・workloadSpecRank 式を ADR 0051・0054・0066 に対して条項単位で改定する
status: accepted
date: 2026-12-08
depends-on: ["0013", "0051", "0052", "0054", "0066", "0092", "0094", "0096", "0102", "0104"]
---

# 0106: ADR 0094 が置換したコントローラ SDK 操作集合・書き込み動詞・単調性論法・workloadSpecRank 式を ADR 0051・0054・0066 に対して条項単位で改定する

## コンテキスト

[[0094]]（`accepted`）は、葉パス所有権に宣言葉の設定と自己 `.created` 退役葉の削除を単一 CAS `Txn` で行う独立入口 `Objects.ApplyExact` を導入し、`workload` コントローラから利用する設計を定めた。現在、この設計は Go 実装（`core/resource/ownership`・`core/resource`・`core/wire`・`core/controller`）・Lean モデルと保護定理（`spec/Nayutar/Ownership.lean`・`spec/Nayutar/Statements/Ownership.lean`・`spec/Nayutar/Esr.lean`）・差分ランダム試験（`core/drt` の `ownership`・`esr`）・`clustersim` にわたって実装済みである。

一方で、[[0094]] 決定 7「改める既存の決定」は、既承認（`accepted`）である [[0051]]・[[0054]]・[[0066]] の特定条項を **置換** に分類し、`accepted` ADR の既存行は編集できないため（`AGENTS.md`「決定記録（DocDag）」5・`docdag validate --immutable-since`）、「置換に当たる条項を実現・承認するときは、当該条項を明示的に改める `supersedes` 関係または後続の改定 ADR を用いる必要がある」と要求していた。

しかし、[[0094]] が `accepted`・実装済みとなった現在も、`docdag resolve 0051 --fields id,status`・`docdag resolve 0054 --fields id,status`・`docdag resolve 0066 --fields id,status` はいずれも旧文面のまま `accepted` を返し、置換条項を正式に改める改定 ADR が存在しない。その結果、規範グラフ上では次の旧条項が拘束力を持つ形で残存している。

- **[[0051]] 決定 1**：「操作は `Apply`・`Prune`・`UpdateStatus`・`PatchStatus`・`Delete` の 5 つである」
- **[[0051]] 決定 3**：「入口は 5 つである」（`CheckThenApply`・`CheckThenPrune`・`CheckThenUpdateStatus`・`CheckThenPatchStatus`・`CheckThenDelete`）
- **[[0051]] 決定 5**：`workload` コントローラの `work.nayutar/unit` への `EntranceSpec` 書き込み権限に `VerbPrune` を含む構成
- **[[0054]] 決定 1**：`workload` 核の spec 書き込み範囲が `Apply`・`Prune`・`Delete` のまま
- **[[0054]] 決定 2**：退役葉がある既存 unit には `Prune` のみ（重み 4 → 2 または 4 → 0）、退役葉が無い既存 unit には `Apply` のみ（重み 2 → 0）とする 2 段の厳密減少論法
- **[[0066]] 決定 1**：`workloadSpecRank` の具体式が `2 * (badDesiredCount + retiredDesiredCount + surplusCount)` のまま

他方で、[[0051]]（2 層分離・クライアント境界 `InScope`・3 類失敗分類・`Runner` 再投入・進捗仮定）、[[0054]]（外から書かれる入力が現在と内容一致するときの spec rank 非増加・ストア変更時狭義減少の主契約と status の契約外境界）、[[0066]]（回復フェーズの実行時監視・狭義減少表明・DRT 対照・監視を黙って緩めない原則）の大部分の条項は現在も変わらず拘束力を持つ。したがって、[[0091]] が [[0024]]・[[0027]] を `supersedes` ではなく `depends-on`＋条項単位改定で改めた方式にならい、本 ADR で [[0094]] 決定 7 が列挙した全条項について「維持」「拡張」「置換」と新しい規範文面を正式に固定する。

なお、本 ADR で正式化する葉単位差分 `leafDiffCount` には、スキーマ既定値を持つ葉（`spec/devices/*/count` 等）の退役後再実体化に対する欠陥が見つかっており、その既定値認識一般化と `ReconcilePlacement` 退避経路への `ApplyExact` 展開・`PlacementSpecMeasure` 改定は後続の [[0107]] で扱う。

## 決定

[[0013]]・[[0051]]・[[0052]]・[[0054]]・[[0066]] の既存本文は書き換えず、`depends-on` による条項単位の改定として次のとおり規範を確定する。

### 改定対象の一覧

| 対象 ADR | 対象条項 | 区分 | 改定後の規範要約 |
| --- | --- | --- | --- |
| [[0051]] | 決定 1 | **置換**（一部維持） | 純粋調整核の抽象操作を `ApplyExact` を含む **6 操作**へ置換 |
| [[0051]] | 決定 2 | **拡張**（既存維持） | `ControllerScope.Writes`・`InScope`・`ScopesDisjoint` に `VerbApplyExact` を追加 |
| [[0051]] | 決定 3 | **置換**（一部維持） | RoC の入口を `CheckThenApplyExact` を含む **6 入口**へ置換 |
| [[0051]] | 決定 5 | **置換**（一部維持） | `workload` コントローラの `unit` 書き込み動詞から `VerbPrune` を外し `VerbApply`（不在作成）・`VerbApplyExact`（既存収束）・`VerbDelete`（余剰削除）へ置換し、非交性文面を `ApplyExact` を含む形へ改定 |
| [[0054]] | 決定 1 | **置換**（一部維持） | `workload` 核の spec 書き込み範囲を `Apply`・`ApplyExact`・`Delete` へ置換 |
| [[0054]] | 決定 2 | **置換**（一部維持） | `workload` 核の厳密減少論法を 2 段 `Prune`/`Apply` から単段 `ApplyExact`＋葉差分 `WorkloadSpecRank` へ置換 |
| [[0066]] | 決定 1 | **置換**（一部維持） | `workloadSpecRank` 具体式を `2 * (absentDesiredCount + leafDiffCount + surplusCount)` へ置換（既定値補正は [[0107]]） |
| [[0013]] | 決定 4 | **維持＋拡張** | `apply` 非削除・`prune` 限定削除を維持し、単一 CAS の第 3 独立入口 `ApplyExact` を追加 |
| [[0052]] | 決定 1・2・3 | **維持＋拡張** | 全 10 書き込み入口を `ApplyExact` を含む **11 入口**へ拡張し、版付き不在時版競合を適用（`CreateOnly` は `K101` 拒否） |

### 1. [[0051]] の部分改定（決定 1・2・3・5）

1. **決定 1（置換・一部維持）**
   - **置換**：純粋な調整核が発行する抽象操作の列の操作種別は、「`Apply`・`Prune`・`UpdateStatus`・`PatchStatus`・`Delete` の 5 つ」から、**`Apply`・`Prune`・`ApplyExact`・`UpdateStatus`・`PatchStatus`・`Delete` の 6 操作**（`core/controller/reconciler.go:17-47`、`spec/Nayutar/Esr.lean:136` の `ActionKind`）へ置き換える。
   - **維持**：純粋調整核と SDK 実行外殻の 2 層分離、AST による純粋性検査（`core/boundaries_test.go`）、`nayutar-drt` による Lean モデル照合、および外殻が核の計算値を再計算しない原則。
2. **決定 2（拡張・既存維持）**
   - **拡張**：`ControllerScope.Writes`（`EntranceSpec`）の許可動詞集合に `VerbApplyExact`（`"applyExact"`）を追加する（`core/controller/scope.go:26-72`）。`InScope` は `VerbApplyExact` に対して、(a) `Entrance == EntranceSpec`、(b) `WritePerm{Group, Kind, EntranceSpec, VerbApplyExact}` の所持、(c) `OwnershipScopes[gk]` が非空の `PermDelete` 規則を持つこと、(d) 非空の宣言葉または `LeafPaths` について全宣言葉が `PermSet | PermOwn` を満たすことを fail-closed に検査する（実際に削除される退役葉の `PermDelete | PermOwn` は `ownership.PlanApplyExact` Stage 4 が全葉に対して強制する）。`ScopesDisjoint`（`core/controller/scope.go:523-557`）は `VerbApplyExact` を `VerbApply`・`VerbPrune` と同様に `OwnershipScopes` の非交性検査へ通す。
   - **維持**：構築時および `Scope()` の深いコピー、クライアント境界の協調的強制とサーバ境界強制の認証 ADR 送付（(a)〜(d)）、テナント境界・`/sys/` 読み取り専用制限・テナント内読み取り境界・`BindingChecker` 拡張点。
3. **決定 3（置換・一部維持）**
   - **置換**：コントローラ SDK の check-then-update（RoC）入口を 5 入口から **`CheckThenApply`・`CheckThenPrune`・`CheckThenApplyExact`・`CheckThenUpdateStatus`・`CheckThenPatchStatus`・`CheckThenDelete` の 6 入口**（`core/controller/roc.go:823-1285`、`checkThenDelete` 末尾までを含む）へ置き換える。
   - **新入口の規範文面**：`CheckThenApplyExact`（`core/controller/roc.go:985-1052`）は既存オブジェクトの収束用入口であり、宣言に `meta/revision = latest.ModRev` を付け、`ApplyOptions{ExpectedOwnerRev: 0, Expect: ""}` で `Backend.ApplyExact` を呼ぶ。再読込（`attempt == 0 && initial == nil` または `KindCasConflict` / `K502` 後の再試行）で対象が不在（`!exists`）だった場合、`checkThenApplyExact`（`core/controller/roc.go:1014-1016`）は **`compute` を呼ばずに即座に `ApplyOutcome{Applied: false, Attempts: attempt}, nil` を返して終了する**。対象が読み取り後から書き込み前までに並行削除された場合は `Backend.ApplyExact` が `meta/revision` 版競合（[[0052]] 決定 2）を返し、`KindCasConflict` として有界ジッタ付きバックオフの後に最新再読込へ戻る（再読込時点で依然として不在なら上記のとおり `compute` を呼ばずに `ApplyOutcome{Applied: false}` で終了し、再作成等で存在する場合は `compute(attempt, latest)` で純粋核を再評価して同種操作 `ActionApplyExact` の有無を判定する）。`K502`（結果不明）は即座に最新再読込へ戻り（存在時は `compute` で冪等性判定、不在時は `ApplyOutcome{Applied: false}`）、fail-closed 誤りは 0 回で返却し、読み取り失敗は書き込み失敗と分離して再投入へ委ねる。`MaxImmediateRetries` 既定値 5・上限超過時の `ErrConflictBudgetExhausted` を既存 5 入口と共有する。
   - **維持**：3 類失敗分類（CAS 版競合／結果不明／fail-closed）の閉包性、読み取り失敗の分離、ワイヤ `KindCasConflict` の分離、既存 5 入口の手順と前提、キャッシュ読み取りと結果不明後冪等性の条件。
4. **決定 5（置換・一部維持）**
   - **置換（書き込み動詞と非交性文面）**：
     - `workload` コントローラの `work.nayutar/unit` に対する `EntranceSpec` 書き込み動詞から `VerbPrune` を外し、最小権限として **`VerbApply`（不在 `unit` の初回作成、`CreateOnly: true`）・`VerbApplyExact`（既存 `unit` の親所有部分木収束）・`VerbDelete`（余剰 `unit` の削除）** の 3 動詞へ置き換える（`core/controller/scope.go:605-625`、`spec/Nayutar/Esr.lean:443-473`）。なお、親所有部分木 `WorkloadUnitScope`（`core/work/schemas.go:159-171, 277`）は [[0096]] で拡張された 11 規則（`spec/owner`・`spec/containers/**`・`spec/runtimeClass`・`spec/restart`・`spec/stopGraceMs`・`spec/backoffBaseMs`・`spec/backoffMaxMs`・`spec/backoffResetMs`・`spec/devices/**`・`spec/deviceTopology/**`・`spec/refs/**`）で構成される。
     - [[0051]] 決定 5「非交性」の文面を改定し、対象動詞を `Apply`・`Prune` に加えて **`ApplyExact`** へ広げる。すなわち「2 つのコントローラが `Apply`・`Prune`・`ApplyExact` で書く葉パスと、status の入口で書く欄は重ならない。`unit` の `Delete` は `workload` コントローラだけが持つ。`ScopesDisjoint` は、葉パスの重なり、status の接頭辞の重なり、`Delete` どうしの重なりを検査し、`Delete` と `Apply`・`Prune`・`ApplyExact` の組は検査しない」（`core/controller/scope.go:531-544`、`spec/Nayutar/Esr.lean:423-440`）。
   - **維持と現行スコープの照合**：`workload` コントローラの `work.nayutar/workload` `EntranceStatus` 書き込み・読み取り境界（`RefSourceKinds` は `workload` のみ）、`unit-placement` コントローラの基本スコープ構造（`spec/placement/**` と `status/condition/{Scheduled,Evicted}`）、2 層間の非交性（`ScopesDisjoint`）、status 協調更新（`CheckThenPatchStatus`）、依存方向（`workload → unit`）、および `clustersim` 検証要件を維持する。なお現行の `UnitPlacementControllerScope`（`core/controller/scope.go:631-655`、`spec/Nayutar/Esr.lean:476-504`）には既に `ReadOnlySys` の `SysNodeHealth`（`/sys/node-health/*`、[[0092]]）および `Writes` の `VerbApplyExact`（[[0104]] の単一 `controller:unit-placement` 専有方針と整合）が含まれている。`ReconcilePlacement` の退避再配置経路で実際に `ActionApplyExact` を発行する変更と実行外殻配線は [[0107]] が定める。
5. **決定 4・決定 6・決定 7（維持）**
   - Runner の再投入・再同期・1 件 fail-closed 非停止・失敗理由記録（決定 4）、Welder 由来 2 原則と進捗仮定（決定 6）、実現状態記録の規律（決定 7）はすべて維持する。

### 2. [[0054]] の部分改定（決定 1・2）

1. **決定 1（置換・一部維持）**
   - **置換**：`workload` 核（`ReconcileWorkload` および Lean の `reconcileWorkload`）が単調性契約の対象とする spec 書き込みの範囲を、`Apply`・`Prune`・`Delete` から **`Apply`（不在作成）・`ApplyExact`（既存収束）・`Delete`（余剰削除）**（`core/controller/workload.go:40-128`、`spec/Nayutar/Esr.lean:1147-1160`）へ置き換える。
   - **維持**：主契約（「外から書かれる入力が現在と内容で一致するかぎり、成功した spec 書き込みが spec rank を増やさず、ストアを変える書き込みは spec rank を厳密に減らす」）、出力の 2 番目以降の操作への適用、`UpdateStatus`・`PatchStatus` を契約外に置く境界。`placement` 核の spec 書き込み範囲は本 ADR では [[0054]] のまま維持し、退避再配置への `ApplyExact` 展開は [[0107]] が改定する。
2. **決定 2（置換・一部維持）**
   - **置換**：実 `Objects` 下における `workload` 核の厳密減少論法から、「退役葉がある既存 unit には `Prune` のみ（重み 4 → 2 または 4 → 0）、退役葉が無い既存 unit には `Apply` のみ（重み 2 → 0）」という 2 段論法を廃止し、**単段の `ApplyExact` と葉単位差分カウント `WorkloadSpecRank` に基づく単段厳密減少論法**へ置き換える。
     - 親所有部分木（11 規則）が当該コントローラの `.created` 葉および `.defaulted` 葉のみで構成され、`K204`・`K603` を含まない既存 `unit` は、1 回の `ApplyExact` により `leafDiffCount` が `k → 0`（rank `2k → 0`）へ厳密減少する。
     - 存続コンテナ配下に他アクタ所有葉が混在する既存 `unit` であっても、他アクタ所有葉を保持しつつ宣言葉の更新または自己 `.created` 退役葉の削除を行って `o/` を変える任意の `ApplyExact` 書き込みは（既定値再実体化を伴う [[0107]] F1 を除く）、`leafDiffCount` を少なくとも 1 減らして `WorkloadSpecRank` を少なくとも 2 厳密減少させる。続く再調整パスでは `!envChanged && !ownChanged` の無変化（no-op）となりストアを変更しないため契約に反しない（なお、存続する他アクタ所有レコード配下で値が既にスキーマ既定値と一致する自己 `.created` 葉を退役させる場合は、`!envChanged && !ownChanged` に達する前に `/own/` のみを更新する `Txn`（`!envChanged && ownChanged`、`o/` 不変；`RankMonitor` の境界は [[0107]] で固定）が 1 回実行される）。
     - [[0054]] の前提へ「親所有部分木に他アクタ所有葉が無い」という弱化条件は追加しない（[[0066]] 決定 7 の監視非弱化原則を維持する）。
   - **維持**：前半（非増加）の前提が「外から書かれる入力が内容で現在であること」のみである点、後半（厳密減少）の前提である [[0067]] 補題 (v)（版非再利用）、不在作成（`v = 0`）の `CreateOnly` 前提（[[0052]] 決定 3）による `2 → 0` 論法、および入力文書がスキーマ既定値補完済みである前提（[[0102]]）。なお、退役葉削除後にスキーマ既定値が再実体化される葉（`spec/devices/*/count` 等）における `leafDiffCount` の厳密減少補正は [[0107]] が定める。
3. **決定 3・決定 4（維持）**
   - 前提崩れ時の振る舞い（決定 3）および status に求める性質（決定 4）はすべて維持する。

### 3. [[0066]] の部分改定（決定 1）

1. **決定 1（置換・一部維持）**
   - **置換**：`clustersim` の回復フェーズで実行時監視し Lean モデルと `nayutar-drt esr` で対にする `workloadSpecRank` の具体式 `2 * (badDesiredCount + retiredDesiredCount + surplusCount)` を、次の葉単位差分カウント式へ置き換える（`core/controller/rank.go:67-130`、`spec/Nayutar/Esr.lean:1720-1767`）：
     - `WorkloadSpecRank(d, units) = 2 * (absentDesiredCount + leafDiffCount + surplusCount)`
     - ここで `absentDesiredCount` は所望 `0 ≤ i < replicas` のうち不在の `unit` 数、`leafDiffCount`（Lean では `desiredUnitsLeafDiffSum d units`）は存在する各所望 `unit` に対する親所有部分木上の葉単位差分 `leafDiffCount(desiredSpec, u.Spec)` の総和、`surplusCount` は所望外の親所有 `unit` 数とする。
     - 係数 2 により `wlStatusBad ∈ {0, 1}` を上回る重み関係、および `WorkloadSpecRank == 0 ↔ badDesiredCount == 0 ∧ surplusCount == 0` の零点同値性を保つ。
   - **維持**：入力はストアの現在状態と凍結所望状態から取りコントローラキャッシュを使わないこと、イベント列と `TraceHash` を乱さないこと、および決定 2〜7（監視窓・狭義減少表明・status 書き込みの扱い・Go/Lean DRT 対照・監視を黙って緩めない原則）。
   - **後続改定との接続**：本式における `leafDiffCount` のスキーマ既定値認識への一般化（`spec/devices/*/count` 等の再実体化対応）および配置側測度 `PlacementSpecMeasure` の改定は [[0107]] が引き継ぐ。

### 4. [[0013]] 決定 4 および [[0052]] 決定 1・2・3 の整理（維持＋拡張の固定）

1. **[[0013]] 決定 4（維持＋拡張）**
   - **維持**：`apply`（葉を一切削除しない、`apply_never_deletes_leaves`）と `prune`（`Origin = Created` の葉のみ削除）の操作分離。
   - **拡張**：両操作の分離と意味論を保ったまま、宣言葉の設定と自己 `.created` 退役葉の削除を単一 CAS `Txn` で原子的に行う第 3 の独立入口 `ApplyExact`（純粋核 `ModeApplyExact` / `PlanApplyExact`、ワイヤ `PUT .../apply-exact`）を追加する。
2. **[[0052]] 決定 1・決定 2・決定 3（維持＋拡張）**
   - **維持**：`Txn` 失敗時 `K502` の 3 除外（`store.ErrTooLarge`・`store.ErrInvalidArgument`・`tenant.ErrFenced`）、`Txn` 前読み取り失敗 `ErrReadFailed` の分離、および `Apply` 専用の `CreateOnly: true`（決定 3）。
   - **拡張**：決定 1 の全 10 書き込み入口を **`ApplyExact` を含む 11 入口**へ拡張し、決定 2（`meta/revision` 付き不在時の `&envelope.Error{Kind: envelope.ErrConflict, Path: "meta/revision"}`）を `ApplyExact` へも適用する（`ApplyExact` に `CreateOnly: true` を渡した場合は `K101` で即座に拒否する）。

### 5. 未改定条項の拘束力

本 ADR で明示的に置換・拡張と定めなかった [[0013]]・[[0051]]・[[0052]]・[[0054]]・[[0066]] のすべての決定は、そのまま有効な規範として拘束力を維持する。

## 根拠（調査結果・出典）

1. **決定グラフ上の未閉鎖状態の検証**：
   - `docdag resolve 0051 --fields id,status`・`docdag resolve 0054 --fields id,status`・`docdag resolve 0066 --fields id,status` はいずれも `accepted` を返し、旧条項（5 操作・5 入口・`VerbPrune`・2 段論法・旧 `workloadSpecRank` 式）を置き換える記録が存在しなかった。
   - [[0094]] 決定 7 は、0051 決定 1・3・5、0054 決定 1・2、0066 決定 1 を明示的に「置換（承認・実現時に `supersedes` または改定 ADR が必要）」と定めていた。
2. **現行コードベースおよび Lean モデルとの整合確認**：
   - 6 操作（`ActionApplyExact`）：`core/controller/reconciler.go:17-47`、`spec/Nayutar/Esr.lean:136` の `ActionKind`
   - `VerbApplyExact` と `WorkloadControllerScope`（`VerbPrune` 除去）・`UnitPlacementControllerScope`（`VerbApplyExact`・`SysNodeHealth` 保持）・`ScopesDisjoint`：`core/controller/scope.go:26-72, 523-557, 605-655`、`core/work/schemas.go:159-171, 277`、`spec/Nayutar/Esr.lean:368-504`
   - 6 入口 RoC（`CheckThenApplyExact` 含む全 6 入口、`checkThenApplyExact` の不在時即時返却、`checkThenDelete` 末尾まで）：`core/controller/roc.go:823-1285`（`checkThenApplyExact`: `997-1052`、不在分岐 `1014-1016`）
   - `workload` 核の単段 `ApplyExact` 発行：`core/controller/workload.go:40-128`（`ActionApply`: `88`、`ActionApplyExact`: `102`、`ActionDelete`: `121`）、`spec/Nayutar/Esr.lean:1147-1160`
   - 葉単位差分 `WorkloadSpecRank` / `workloadSpecRank`：`core/controller/rank.go:67-130`、`spec/Nayutar/Esr.lean:1720-1767`
   - `Objects.ApplyExact`（11 入口）と `PUT .../apply-exact`：`core/resource/objects.go`、`core/wire/`
3. **条項単位改定の先例**：
   - [[0091]] 決定 7 が、既承認の [[0024]]・[[0027]] 全体を `supersedes` で失効させずに `depends-on`＋条項単位の改定範囲と未改定条項の有効性明示によって規範を同期した設計様式と一致する。

## 検討した代替案

1. **代替案 A：`supersedes: ["0051", "0054", "0066"]` で 3 件の ADR 全体を置き換える**
   - **不採用の理由**：[[0051]]・[[0054]]・[[0066]] の大部分の条項（2 層分離、クライアント境界 `InScope` とサーバ強制送付条件、3 類失敗分類、`Runner` 再投入・再同期、進捗仮定、単調性主契約、回復フェーズ監視窓と DRT 対照、監視非弱化原則）は現在もそのまま拘束力があり、多数の後続 ADR（[[0053]]・[[0055]]・[[0062]]・[[0064]]・[[0065]]・[[0069]]・[[0072]]・[[0073]]・[[0092]]・[[0098]]・[[0102]]・[[0103]]・[[0104]] 等）がそれらを前提としている。全体 `supersedes` は未変更の規範まで形式上失効させるか、あるいは 3 件分の全文を再転記して単一の真実の源を損なうため、グラフの意味論として不正確である。加えて、`docdag.yaml`（`:32-37`）は `depends-on.target.leaf_of: supersedes` を機械強制しているため、`0051`・`0054`・`0066` を `supersedes` すると、それらに依存する不変の `accepted` ADR 群が `docdag validate` で失効参照エラーとなる。
2. **代替案 B：[[0094]] 決定 7 の記述のみをもって改定済みとみなし、本 ADR を起票しない**
   - **不採用の理由**：[[0094]] 決定 7 自身が「置換条項は承認・実現時に `supersedes` または改定 ADR が必要」と要件を明記しており、未起票のままでは決定グラフと仕様のあいだに矛盾が残る。`docdag context 0051/0054/0066` を参照した実装者や監査者が旧条項（5 操作・5 入口・`VerbPrune`・2 段論法・旧 rank 式）を現行契約と誤認するリスクを塞げない。
3. **代替案 C：[[0051]]・[[0054]]・[[0066]] の既存行を直接書き換える**
   - **不採用の理由**：`accepted` ADR の不変性契約（`AGENTS.md`「決定記録（DocDag）」5・`docdag validate --immutable-since`）に反し、承認済み決定の履歴と監査可能性を破壊する。

## 影響とトレードオフ

- **得るもの**：[[0094]] 決定 7 が課した改定要件が閉じ、[[0013]]・[[0051]]・[[0052]]・[[0054]]・[[0066]] のどの条項が維持・拡張・置換されたか、および置換後の正確な規範文面が単一の ADR で一意に定まる。`accepted` 承認後は `docdag context 0051/0054/0066` の `ancestors` から本 ADR を直接辿れるようになる（`proposed` のあいだは `--all` の付与が必要）。
- **コード・形式仕様への影響**：本 ADR は規範の整合化に閉じており、コード・スキーマ・Lean モデル・保護定理の変更は伴わない。
- **残る課題と後続 ADR への委譲**：本 ADR で正式化した `leafDiffCount` には、`spec/devices/*/count` 等のスキーマ既定値再実体化時に rank が厳密減少しない欠陥（F1）が残っており、さらに `ReconcilePlacement` の退避再配置における `ActionApply` による `forTopology` 残留（F2）も未解決である。これらは [[0094]] 実現の追認ではなく新規の欠陥修正・設計拡張であるため、本 ADR に混ぜず [[0107]] で独立に決定する。
- **検証ゲート**：`docdag validate && docdag lint --strict` の通過、および `accepted` 承認後に `docdag context 0051/0054/0066` の `ancestors` に本 ADR が現れることの確認（`proposed` 段階では `--all` を付けて確認する）。

## 関連ADR

- [[0094]]：本 ADR が条項改定要件（決定 7）を閉じる直接の根拠となる `ApplyExact` 設計・実装 ADR（`depends-on`）
- [[0051]]：本 ADR 決定 1 で決定 1・2・3・5 を部分改定するコントローラ SDK 契約（`depends-on`）
- [[0054]]：本 ADR 決定 2 で決定 1・2 を部分改定する調整核 spec 操作の単調性契約（`depends-on`）
- [[0066]]：本 ADR 決定 3 で決定 1 の `workloadSpecRank` 式を部分改定する `clustersim` rank 監視契約（`depends-on`）
- [[0013]]：本 ADR 決定 4 で決定 4 の維持＋拡張を固定する葉パス所有権契約（`depends-on`）
- [[0052]]：本 ADR 決定 4 で決定 1・2・3 の維持＋拡張（11 入口化）を固定するオブジェクト書き込み契約（`depends-on`）
- [[0091]]：既承認 ADR を `supersedes` ではなく `depends-on`＋条項単位で部分改定した先行例
- [[0092]]：`UnitPlacementControllerScope` の `ReadOnlySys` に `SysNodeHealth`（`/sys/node-health/*`）を追加した ADR（`depends-on`）
- [[0096]]：`WorkloadUnitScope` を `spec/devices/**`・`spec/deviceTopology/**` を含む 11 規則へ拡張した ADR（`depends-on`）
- [[0102]]：`WorkloadSpecRank`・`ReconcileWorkload` が前提とするスキーマ既定値補完済み不変条件（`depends-on`）
- [[0104]]：デバイス割当書き込みを `controller:unit-placement` 単一 ActorID と `spec/placement/**` 専有へ統合し、`UnitPlacementControllerScope` の `VerbApplyExact` と整合する ADR（`depends-on`）
- [[0103]]：配置側の収束測度 `PlacementSpecMeasure` を導入した ADR
- [[0107]]：本 ADR で正式化した `leafDiffCount` をスキーマ既定値認識へ一般化し、`ReconcilePlacement` 退避経路の `ApplyExact` 化と Lean `Apply` モデル忠実化を行う後続 ADR
