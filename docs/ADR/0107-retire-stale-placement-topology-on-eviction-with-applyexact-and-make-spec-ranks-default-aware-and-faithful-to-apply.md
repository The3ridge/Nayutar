---
title: 退避再配置を ApplyExact で原子化し、spec rank を PlanApplyExactDocument に基づく全域自然数意味論的 rank k と忠実な Apply モデルへ改める
status: proposed
date: 2026-12-08
depends-on: ["0013", "0026", "0027", "0030", "0040", "0042", "0047", "0051", "0052", "0054", "0066", "0094", "0095", "0096", "0102", "0103", "0104", "0106", "0112", "0123"]
---

# 0107: 退避再配置を ApplyExact で原子化し、spec rank を PlanApplyExactDocument に基づく全域自然数意味論的 rank k と忠実な Apply モデルへ改める

## コンテキスト

> **注記（設計段階）**：本 ADR は設計（`proposed`）であり、以下に示す `core/resource.PlanApplyExactDocument` の抽出・Go 実装・Lean モデル（`spec/Nayutar/Esr.lean`）・証明・DRT・回帰試験はいずれも未実装である。`spec/Nayutar/Esr.lean`・`spec/Nayutar/Statements/`・`spec/Nayutar/Fixture/`・`spec/comparator.json` はユーザー所有ファイル（[[0042]]）であるため、エージェントは直接編集せず、対応する Go / DRT 変更に先立ってリポジトリ外パッチをユーザーがレビュー・適用する。

[[0094]]（`Objects.ApplyExact` と葉単位差分 `WorkloadSpecRank`）・[[0096]]（構造化デバイス要求と抽象配置結果）・[[0103]]（`PlacementSpecMeasure`）・[[0104]]（`controller:unit-placement` 単一 `ActorID` による `spec/placement/**` 専有）の実装後、実 `Objects` を使った `go test` 検証により、収束測度・退避再配置・Lean モデルの忠実性にわたる欠陥群が再現確認された。

1. **F1：`spec/devices/<d>/count` の退役後にスキーマ既定値が再実体化すると構文的 `WorkloadSpecRank` が厳密減少せず [[0054]] に反する**
   - 再現条件：他アクタが `spec/devices/gpu0/{class,container}` を所有し、`workload` コントローラが `spec/devices/gpu0/count = 2` を所有する既存 `unit` に対し、`workload` がデバイス要求 `gpu0` を外して `Objects.ApplyExact` を実行する。
   - 現象：`PlanApplyExact` は `workload` の `.created` 葉 `spec/devices/gpu0/count = 2` を削除してストアを変更するが、他アクタ所有葉が残るため `spec/devices/gpu0` レコード自体は存続し、続く `ks.completeCandidate`（`core/resource/schema.go:251-270`）と `ownership.MarkCompletedDefaults`（`core/resource/objects.go:1488`）が `core/work/unit.schema.lkal:318-323` の既定値 `count = 1` を `.defaulted` 葉として再実体化する。にもかかわらず、現行の構文的 `WorkloadSpecRank`（`core/controller/rank.go:67-130,316-331`）は `spec/devices` を生の `(path, value)` 葉集合として比較しているため `6 → 6` のまま厳密減少せず、[[0054]] の主契約に違反する。
2. **F2：陳腐化した `spec/placement/forTopology` を持つ非デバイス `unit` の退避再配置で `ActionApply` が `forTopology` を新ノードへ持ち越し、ノード実行面が拒否し `PlacementSpecMeasure` も停滞する**
   - 再現条件：退避対象ノード（`Evictable == true`）上に配置された非デバイス `unit`（`spec/devices` 不在、`spec/deviceTopology` 不在、`spec/placement/devices` 不在）が、過去の配置に由来する陳腐化した `spec/placement/forTopology` を保持した状態で、別の健全ノードが存在する状況で `ReconcilePlacement` と実 `Objects` 書き込みを実行する。
   - 現象：
     - `ReconcilePlacement`（`core/controller/placement.go:81-110`）および `plPlan`（`spec/Nayutar/Esr.lean:1191-1207`）は `len(cur.Devices) > 0` だけを検査し、`forTopology` を無視して `{node: nextNode, epoch: cur.Epoch + 1}` の **`ActionApply`**（`ActionApplyExact` ではない）を発行する。
     - `Objects.Apply`（`ModeApply`）は [[0013]] 決定 4 および保護定理 `apply_never_deletes_leaves` により未宣言葉を一切削除しないため、古い `spec/placement/forTopology/**` がそのまま `nextNode` 上の配置へ持ち越される。
     - 新ノード上の `work.ToNodeUnitWithDevices`（`core/work/bridge.go:361-363`）は `spec/devices` 不在のまま `spec/placement/forTopology` が残存していることを検出し、`ErrStaleDeviceAllocation` で fail-closed 拒否する。
     - さらに現行の `PlacementSpecMeasure`（`core/controller/rank.go:467-484`、`spec/Nayutar/Esr.lean:1802-1811` の `unitPlacementEvictDevices`）も `forTopology` を無視しているため、退避書き込み前後で `unitPlacementSpecBad` が真のままとなり、ストアを変更したにもかかわらず測度が `2 → 2` で厳密減少せず [[0054]]・[[0066]] に反する。
     - 加えて、`ExecutePlacementReconcile`（`core/controller/roc.go:1715-2060`）には `ActionApplyExact` の分岐が存在せず、`placementsEqual`（`core/controller/roc.go:2085-2090`）も `Node` と `Epoch` のみを比較して `Devices`・`ForTopology` を無視している。
   - **この欠陥を形式証明が見逃した原因（抽象化ギャップ）**：
     - `spec/Nayutar/Esr.lean:1531-1542` の `applyPlacementAction`（および `core/controller/spec_rank_test.go:458-490` の `rankModelStore.applyPlacementSpecOp`）が `.apply` を **`spec := { u.spec with placement := some p }`（部分木全体の丸ごと置換）** としてモデル化していたため、モデル上では `ActionApply` が未宣言の `cur.devices` や `cur.forTopology` を削除したかのように振る舞い、実 `Objects.Apply` の非削除契約（`apply_never_deletes_leaves`）と食い違っていた。
     - その結果、`spec/Nayutar/Proofs/Esr/Guarantee.lean:2484,2502`（`applyPlacementAction_specMeasure_lt`）が `.apply` 分岐で置換後の新鮮な `p` に対する `hPTopo : p.forTopology = []` を用いて証明を通してしまい、実 `Objects.Apply` での `forTopology` 残留を隠蔽していた。
3. **構文的葉カウント rank の構造的限界（R1・R2・R3 および 3 度のプローブ破綻）**：
   - F1 に対して構文的葉カウント rank をスキーマ既定値認識へ拡張しようとしたところ、実 `Objects.ApplyExact` に対するプローブ検証で 3 度にわたり反例が露見した（各反例の詳細は「検討した代替案」にインライン記録する）：
     1. 親レコードに非既定葉があるときだけ既定値葉を重み 0 とする条件付き規則は、任意レコード内の他アクタ既定値葉＋自アクタ非既定葉の退役で単調性が破綻（`1 → 2` 増加）。
     2. 親レコード重み `1 + nonDef(R)`（`extraParents`）へ改め `VariantGuard` 付きで既定値を判定すると、弁別子切替で存続する他アクタ所有葉の重みが `0 → 1` へ跳ね上がって停滞・増加（`2 → 2`, `2 → 3`）。
     3. ガードなし既定値分類へ改めると、兄弟 `variant` が同一パスに異なる既定値を持つ合法な LKAL v0.3 スキーマ（[[0095]]）で停滞（`2 → 2`）し、回避のために「1 パスパターン 1 既定値」というスキーマ制限を [[0123]] へ押し付ける必要が生じた。
   - さらに構文的 `o/` のみ rank では、(a) `o/` 文書を変えずに `own/` のみを更新する実 `ApplyExact` の 4 経路（`Defaulted → Owned(Created)`・`AdoptModified`・`Unmanage`・既定値一致 `.created` 退役）で `obs.RevAfter > obs.RevBefore` にもかかわらず rank が減らず、[[0066]] 決定 7 の監視非弱化原則との緊張（`own/` 有界免除の特例設計）を生んでいたこと（R2）、(b) `core/work/unit.schema.lkal:25,45,49` が許容する空リスト葉（`command = []`・`args = []`・`mounts/*/options = []`）を退役して `o/` が変化しても、`core/work/schemas.go:1653-1670`（`decodeStringList`）・`core/controller/rank.go:224-229`（`slices.Equal`）が `nil` と `[]` を同一視して rank が減らないこと（R3）も判明した。

これらの欠陥の共通原因は、実際の書き込み意味論（`Objects.applyExisting` における `PlanApplyExact`・既定値剥がし・[[0123]] 非活性空レコード除去・`completeCandidate`・`MarkCompletedDefaults`）を構文的葉数えで近似し続けた点にある。本 ADR は、(1) 退避再配置の `ApplyExact` 原子化と Lean `.apply` モデルの忠実化（F2）、(2) 収束 rank を `core/resource.PlanApplyExactDocument`（参照検査失敗を `blocked` へ畳み込んだラッパ `planR` を含む）に基づく**全域な自然数意味論的 rank `k ∈ ℕ`**（Lean では一般再帰ではなく仮定 H2 により正当化された fuel 3 の構造的再帰で定義；配置側は前提下で `k ≤ 1` かつ `Apply`/`Prune` 残余決定回数と合算、葉距離 `d` は診断専用）へ全面再定義すること、(3) Lean 仕様の非自明化（H1–H7：単一状態 H5・フレーム H6・局所性 H7・ステップ単位 rely (iv) に基づく他アクタ不変補題・`ClusterConfig` キャリア［`complete`・`applyExactPlan`・`valid`・3 つの状態述語・ステップ単位 rely `otherStepFramesWriter`・仮定 H2/H3/H5/H6/H7］・スコープ限定計画と (iv) を満たし少なくとも 1 回のコミット済みコントローラ `.applyExact` を含む証人トレースを持つ `esr_spec_witness`・既存 `weakFairness (wlWriteStep/plWriteStep)` と `temporal_leadsTo_nat_rank` の明示的 `p`/`q`・15/19 保護定理への影響）、および (4) `planR` も `k` も参照しない 3 つの名前付き状態述語（`noForeignInScope`・`noConflictingUnowned`・`refsValid`）の `eventually (always (liftState P))` とステップ単位 rely (iv) `eventually (always (liftAction otherStepFramesWriter))` として定式化した拡張 C3 rely および所望文書妥当性 `cfg.valid desired` のコントローラ保証義務（状態 rely＋`cfg.valid desired`＋単一状態 H5 から「最終的に非ブロック」を導出）、ならびに既承認 [[0106]]・[[0054]]・[[0066]] の条項単位改定を決定する。

## 決定

### 1. 退避再配置の `ActionApplyExact` 原子化と `ExecutePlacementReconcile` の対応（F2）

1. **`ReconcilePlacement`（`core/controller/placement.go`）および `plPlan`（`spec/Nayutar/Esr.lean`）の退避再配置を `ActionApplyExact` に統一する**：
   - `u.Spec.Placement != nil` かつ `ShouldEvictPlacement(cur.Node, nodes) == true` のとき：
     - `hasDevices == true`（`len(u.Spec.Devices.Fields) > 0`）の場合：G0 はデバイス付き `unit` を再配置しないため、従来どおり空 `spec = {}` の `ActionPrune` を発行して `spec/placement/**` 全体を消去する（`Scheduled=false/DeviceSchedulingUnsupported`, `Evicted=true/NodeEvicted`）。
     - `hasDevices == false` かつ `SelectPlacementNode(u.Name, nodes)` が配置先 `nextNode` を返す場合：**`cur.Devices` と `cur.ForTopology` の有無で分岐せず、単一の `ActionApplyExact`（`{node: nextNode, epoch: cur.Epoch + 1}`、`devices`・`forTopology` なし）を発行する**（`Scheduled=true/Placed`, `Evicted=true/ReassignedAfterEviction`）。
       - `spec/placement/**` 全体は通常 `controller:unit-placement` が `Origin = .created` で専有するため（[[0104]] 決定 1・3；静止後に他アクタ葉が混在しない rely は決定 2.4 および [[0112]] 決定 4.3 で強制）、`Objects.ApplyExact` は新 `node`・`epoch + 1` の設定と、**コントローラ所有の**退役した `spec/placement/devices/**` および `spec/placement/forTopology/**` のすべての削除を **1 回の CAS `Txn` で原子的に完了**させる。
       - これにより、コントローラ所有葉に由来する F2 の `forTopology` 持ち越しを解消するとともに、従来の `len(cur.Devices) > 0` に対する 2 段退避迂回（`core/controller/placement.go:81-92`、`spec/Nayutar/Esr.lean:1191-1197`）も廃止し、退避再配置は常に未配置の中間状態を作らず `epoch` を単調増加させる 1 手遷移へ統合する。**ただし、ブレイクグラス等で他アクタが `spec/placement/forTopology/**` の葉を所有している場合、`Objects.ApplyExact` は他アクタ所有葉を保護するため陳腐化した `forTopology` が新ノードへ持ち越され、`work.ToNodeUnitWithDevices`（`core/work/bridge.go:361-363`）は引き続き `ErrStaleDeviceAllocation` で当該 `unit` を fail-closed 拒否する**（完全な再発防止は決定 2.4 の明示的 rely および [[0112]] 決定 4.3 のコントローラ所有スコープ保護規則と合わせて成立する）。
     - `hasDevices == false` かつ `SelectPlacementNode` が `none` の場合：従来どおり空 `spec = {}` の `ActionPrune` を発行し、`spec/placement/**` 全体（`devices`・`forTopology` を含む）を消去する（`Scheduled=false/Unschedulable`, `Evicted=true/NodeEvicted`）。
   - 初回配置（`u.Spec.Placement == nil`）は引き続き `ActionApply`（`{node: target, epoch: 1}`）、非退避ノード上の孤立割当・陳腐化 `forTopology` のみの部分掃除および非最新デバイス割当の全解除は引き続き `ActionPrune` とする（[[0104]] 決定 3 の 3 入口の使い分けと完全整合する）。
   - `UnitPlacementControllerScope`（`core/controller/scope.go:631-655`、`spec/Nayutar/Esr.lean:478-503`）は既に `VerbApplyExact` と `PlacementUnitScope()`（`Subtree("spec", "placement")`, `PermRegular`）を保持しているため、権限追加は不要であり `ScopesDisjoint` も不変である。
2. **`ExecutePlacementReconcile`（`core/controller/roc.go`）へ `ActionApplyExact` を配線する**：
   - `ExecutePlacementReconcile`（`core/controller/roc.go:1715-2060`）の `switch act.Kind` に `case ActionApplyExact:` を追加し、`client.checkThenApplyExact` を呼び出す。`KindCasConflict`・`K502` の再読込再評価（`findMatchingAction(recomputed, uObj, ActionApplyExact)`）・`targetDeleted`・`specMutated`・`mutatedPlacement`・`mutatedStatusOps` の扱いは `case ActionApply:` と同一の規律に従う。
   - `placementsEqual`（`core/controller/roc.go:2085-2090`）を拡張し、`Node`・`Epoch` に加えて `Devices` と `ForTopology` も比較する。これにより、`K502` 後の冪等性再読込で、古い `Devices` または `ForTopology` が残存している配置を `ApplyExact` 適用済みと誤認する可能性を排除する。

### 2. `PlanApplyExactDocument` に基づく全域自然数意味論的 rank `k ∈ ℕ`・外部データ C3 rely・保証義務

旧構文的 rank の要素——**2 倍係数（`2 * (...)`）、`extraParents`（`1 + nonDef(R)`）、ガードなし既定値分類表と LKAL 既定値抽出 API、[[0123]] の「1 パスパターン 1 既定値」スキーマ前提、および `own/` のみ書き込み有界免除（旧 R2）**——はすべて廃止する。本 ADR が支配するすべての `ApplyExact` 収束 rank（`WorkloadSpecRank` および `PlacementSpecMeasure`）を、コミットなしの dry-run 計画関数から定義する**全域（total）な自然数意味論的 rank `k ∈ ℕ`**（配置側は前提下で `k ≤ 1` かつ `Apply`/`Prune` 残余決定回数と合算）へ全面置換する。葉距離 `d` は rank の構成要素から外し、診断専用とする。

1. **ストア非依存・CAS 入力なしの純粋計画関数 `core/resource.PlanApplyExactDocument` の抽出（単一実装源）**：
   - `Objects.applyExisting`（`core/resource/objects.go:1414-1542`）から、ストア読書き・CAS 前提検査・参照検査を切り離した純粋関数を抽出する：
     ```text
     core/resource.PlanApplyExactDocument(
       schema *KindSchema,
       desired lkal.Record,
       currentDoc lkal.Record,
       currentOwn ownership.State,
       actor ownership.ActorID,
       scope ownership.Scope,
     ) -> PlanDocumentResult
     ```
     ここで `PlanDocumentResult` は **`ok(nextDoc, nextOwn, diagnostics)`** または **`blocked(reason, diagnostics)`**（入力不正・内部異常はエラー）を返すタグ付き結果とする。
   - **CAS 前提入力の除外と `desired` からの `meta/revision`・`meta/generation` 除外（反復可能化）**：
     - **`PlanApplyExactDocument` は CAS 前提（`Expect`・`ExpectedOwnerRev`・`CurrentOwnerRev`、`core/resource/objects.go:1446-1449`）を一切受け取らない。** `lk-gate`（`Objects.applyExisting`）が `PlanApplyExactDocument` を呼ぶ前に CAS 前提（`Expect`・`ExpectedOwnerRev`・`meta/revision`・`meta/generation`）を検証し、計画完了後に `o.st.Txn` でストア CAS を強制する。
     - **rank 計算用の `desired` 文書は `meta/revision` と `meta/generation` を含めない。** `envelope.Update`（`core/resource/envelope/envelope.go:159-164, 350-366`）は宣言に `meta/revision` または `meta/generation` が存在すると厳密一致を要求し、さらに spec 変更時に `nextGen` を進めるため、これらや CAS トークンが計画入力に残ると 1 手目後の反復 `planR(planR(x))` が即座に `ErrConflict` / `ErrForbidden` / `K201` / `K203` で失敗する。両者を除外してはじめて固定入力下の反復 `planR^n(x)` が定義できる。
   - **処理範囲・参照検査失敗を畳み込んだ計画ラッパ `planR`・ブロック理由**：
     - `PlanApplyExactDocument` 自体の処理範囲は `Objects.applyExisting` の `envelope.Update` 事前検証（`:1432`、不変識別子・`uid`・`status` 不変更のみ検査）→ `ownership.PlanApplyExact`（`:1440-1470`、CAS 入力なし）→ `stripDefaultedFn`（[[0123]] の非活性未所有空レコード除去を含む、`:1472`）→ `ks.completeCandidate`（`core/resource/schema.go:251-270`・`objects.go:1473`）→ `restoreSpecFieldOrder`（`:1477`）→ `envelope.Update`（`:1478`）→ `ks.validateSpec` / `ks.validateSpecSemantics`（`:1482-1487`）→ `ownership.MarkCompletedDefaults`（`:1488`）の全体を含み、ストア非依存を保つため **`o.checkRefs`（`:1489`）およびストア `Txn`（`:1515-1529`）は含まない**。
     - 完全書き込み境界および形式モデルでは、`PlanApplyExactDocument` の後段に参照検査 `o.checkRefs`（`core/resource/objects.go:1489`）の結果を畳み込み、参照検査失敗も `blocked(refError)` として返す計画ラッパ **`planR`** を定義する。これにより、**`blocked(reason)` となる理由**は (a) 他アクタ所有競合・構造衝突・未所有値衝突・ポリシー拒否等の所有権計画ブロック（`K201`/`K202`/`K203`/`K204`/`K206`/`K301`/`K302`/`K401`、`core/resource/ownership/types.go:18-32`）、(b) スキーマ補完・構文検証・意味検証の失敗（`ks.completeCandidate`・`ks.validateSpec`・`ks.validateSpecSemantics`）、(c) 参照検査失敗（`o.checkRefs`）の 3 類すべてが **`planR` の `blocked` 結果に集約され、`planR` が「ブロック」の唯一の源泉となる**（参照を持たない種別または参照先が妥当な状態では `planR` は `PlanApplyExactDocument` と一致する）。
   - **単一関数の共有とクライアント側計算（ワイヤ呼出なし）**：
     - `lk-gate` の `Objects.ApplyExact` と、各コントローラおよび `clustersim` の rank 計算は**この同一の 1 関数 `PlanApplyExactDocument` のみ**を呼ぶ。
     - コントローラおよび `clustersim` は、観測済みのオブジェクト文書（`o/`）・所有権記録（`own/`）・コンパイル済み `KindSchema`（[[0027]]・[[0095]]）からクライアント側ローカルに rank を計算し、ワイヤ呼出は一切行わない。
     - ワイヤ層補足：現行の `core/wire` には dry-run 機能が存在しない（`grep -n -F "dry" core/wire/handler.go` 等で 0 件）。[[0112]]（および CLI 側の [[0113]]）で提案されている `?dryRun=true` も、実装時には同一の `PlanApplyExactDocument`（[[0123]] の除去段階を含む）を共有する。
   - **スキーマ無制限の維持**：`PlanApplyExactDocument` が実 `ks.completeCandidate` と [[0123]] の空レコード除去を直接実行するため、LKAL 側の `DefaultRule` 導出 API も `KindSchema.SpecDefaultRules()` も、兄弟バリアント間の「1 パスパターン 1 既定値」スキーマ制限も不要となる。既承認 [[0095]] の `variant` 内既定値許容を一切制限せずに維持する（[[0123]] も当該スキーマ制限を削除する）。

2. **全域な自然数意味論的 rank `k ∈ ℕ`・作成補題・配置 `Apply`/`Prune` 測度（`d` は診断専用）**：
   - 対象状態 `x = (o/, own/)` は **オブジェクト文書本体（`o/`）と所有権記録（`own/`）の対** とする。
   - **全状態上で全域（total）に定義する自然数 rank `k(x) ∈ ℕ`（免除なし）**：
     - 固定入力 `(schema, desired, actor, scope)`（および参照先スナップショット）の下で、`planR(x)` を `PlanApplyExactDocument` に参照検査失敗を畳み込んだ計画ラッパの結果（`ok(next)` または `blocked(reason)`）とする。
     - **`k(x) ∈ ℕ` はすべての状態 `x = (o/, own/)` 上の全域関数（total function）として定義し、免除も未定義状態も設けない。** 具体的には、**`k(x) ∈ ℕ`** を、`x` から固定入力のまま `planR` を反復適用したときに **不動点（`planR(y) = ok(y)`、すなわち `!envChanged && !ownChanged`）またはブロック状態（`planR(y) = blocked(reason)`）のいずれかへ到達するまでに要する `ok` 計画ステップ数**と定義する：
       - `planR(x) = blocked(...)` のとき **`k(x) = 0`**。
       - `planR(x) = ok(x)`（不動点）のとき **`k(x) = 0`**。
       - `planR(x) = ok(y)` かつ `y ≠ x` のとき **`k(x) = 1 + k(y)`**（全状態に対し仮定 H2 により `k(x) ≤ 2` で有限確定）。
     - **Lean 4 における fuel 3 構造的再帰による `k` の定義（一般再帰不使用）**：Lean 仕様（`spec/Nayutar/Esr.lean`）では一般再帰（well-founded recursion）ではなく、仮定 H2（任意の事前状態から 2 回の `ok` ステップ以内に不動点またはブロック状態へ到達）によって正当化された **fuel 3 の構造的再帰**で `k` を全域定義する：
       ```text
       kFuel 0 _       := 0
       kFuel (f + 1) x := match planR x with
                          | blocked _ => 0
                          | ok y      => if y == x then 0 else 1 + kFuel f y
       k x             := kFuel 3 x
       ```
       H2（`k ≤ 2`）の下では、2 手の `ok` ステップ後に到達する状態 `z` が不動点またはブロック状態であるため `kFuel 1 z = 0` が確定し、任意の非不動点ステップ `planR x = ok y`（`y ≠ x`）に対して `kFuel 2 y = kFuel 3 y`、ゆえに **`k(x) = 1 + k(y)`** が一般再帰なしで補題として導かれる。
     - **簡略化の誠実な明示・`k = 0` の意味・厳密減少とブロック脱出**：
       - 全域化の結果、**`k(x) = 0 ⇔ planR(x) = ok(x) ∨ planR(x) = blocked(...)`** が成り立ち、ブロック状態と不動点はどちらも `k = 0` を共有する。これは意図的な簡略化であることを明記する。両者は**計画結果（`planR(x) = ok(x)` 対 `planR(x) = blocked(...)`）および具体的整合述語 `concreteMatched`（決定 3・H4）**によって区別される。
       - **`matched` は具体的述語（H4、`cfg.complete` のみを参照）のみで定義する**ため、`k = 0` であるブロック状態は決して `matched` にならない（`k = 0 ⇔ matched` は主張しない）。
       - **厳密減少と rely 窓内での他アクタ不変**：不動点もブロック状態も書き込みを一切発行しない。コミットされたすべてのコントローラ書き込みは `planR(x) = ok(y)`（`y ≠ x`）から生じるため、必ず **`k(y) = k(x) - 1`** と厳密に 1 減少する。さらに rely 窓内（下記 2.4 の状態述語 `p` 成立中）における他アクタのステップは、決定 3 の仮定 **H6（フレーム）・H7（局所性）および他アクタ不変補題**により自書き手の `k` を上昇させない（不変に保つ）。
       - **ブロック状態からの脱出**：ブロック状態（`k = 0`）からの脱出は **rely ステップ（外部イベント）によってのみ**起こり、rely ステップは `k` を上昇させ得る（例：外部移行後に `k: 0 → 1` となり、次の `ApplyExact` で `1 → 0` へ収束）。
     - **全域 `Nat` 関数としての `temporal_leadsTo_nat_rank` 直接適合と `d` の診断専用化**：`k : S → Nat` が全域関数であるため、Lean 仕様の **`temporal_leadsTo_nat_rank`**（`spec/Nayutar/Statements/Esr.lean:18`、`r : S → Nat`）へ部分関数の持ち上げや辞書式順序なしに直接適合する。`x` と `planR(x)` のあいだの `o/` spec 葉差分＋`own/` エントリ差分としての葉距離 **`d(x)` は診断・デバッグ表示専用**として残してよいが、**rank の一部には含めない**。
   - **`own/` のみ書き込みの自然な包含（旧 R2 有界免除の撤廃）**：状態 `x` が `o/` と `own/` の双方を含むため、`o/` を変えず `own/` のみを更新する実 `ApplyExact` の 4 経路——(a) 既定値一致 `.created` 葉の退役（`.created → .defaulted`、`objects.go:1472-1506`）、(b) `Defaulted → Owned(Created)`（`ClassDeclaredSet`、`plan.go:306-317`）、(c) `Unowned → Owned(Modified)`（`ClassDeclaredAdoptModified`、`plan.go:324-335`）、(d) `Owned(Modified) → Unowned`（`ClassRetiredModifiedKnown`、`plan.go:349-375`）——はすべて `planR(x) = ok(next) ≠ ok(x)`（`k(x) ≥ 1`）であり、コミット後に `k` が 1 減少する**通常の厳密減少書き込み**となる。よって `own/` のみ書き込みに対する有界免除や別枠カウンタは不要である。
   - **空リスト `[]` と不在の区別（R3・内在化）**：`PlanApplyExactDocument` は型付き Go 構造体（`decodeStringList` 等）を介さず生の `lkal.Record`（`o/`）と `ownership.State`（`own/`）上で直接動作するため、`command = []`・`args = []`・`mounts/*/options = []`（`core/work/unit.schema.lkal:25,45,49`）という空リスト葉の存在と不在は `o/` 上で自明に区別される。空リスト葉を退役する `ApplyExact` では `nextDoc ≠ currentDoc` となって `k(x) ≥ 1` から `k` が 1 減少し、R3 の空リスト対不在区別は意味論的 rank に**内在的に備わる**（なお、空リストを保有する既存 `unit` に対して `ReconcileWorkload` が `ActionApplyExact` を発行できるよう、`core/work/schemas.go:495-521,1653-1670` の往復符号化・復号は `nil` と空スライス `[]string{}` を潰さないよう維持・修正し、スキーマへの `min-items = 1` 導入は [[0040]]・[[0047]] の KRM 互換性のため採らない）。
   - **不在オブジェクトの作成補題義務（Creation Lemma）**：
     - 所望 `unit` がストアに不在の場合（`ActionApply` `CreateOnly: true` の対象）、`k(absent) = 1 + k(created)` と定める。ここで `created = (createdSpecDoc, createdOwn)` は `Objects.applyCreate`（`core/resource/objects.go:1354-1383`：`ownership.Create` → `ks.completeCandidate` → `envelope.Create` → `validateMeta`/`validateSpec`/`validateSpecSemantics` → `ownership.MarkCompletedDefaults`）が生成する `spec` 入口配下の文書と `own/` エントリのみから成る決定的状態（`UID` や乱数を除外）である。
     - **検証義務**：`applyCreate` 経路の `(o/ spec, own/)` 出力が、空状態 `(empty o/, empty own/)` に対する `PlanApplyExactDocument` の出力と一致すること（作成補題）を**性質試験（property test）で検証する義務**を課す。この補題の下で、作成コミットは状態を `absent → created` へ移し、`k` を **`1 + k(created) → k(created)`（厳密に -1）** 減少させる（空状態からの計画が 1 手で不動点なら `k(created) = 0`、`k(absent) = 1 → 0`）。
   - **クラスタ集計（`WorkloadSpecRank ∈ ℕ` と `PlacementSpecMeasure ∈ ℕ`）および配置 `Apply`/`Prune` 遷移補題**：
     - **`WorkloadSpecRank(d, units, owns) ∈ ℕ`**：所望 `0 ≤ i < replicas` の各 `unit` について、存在すれば全域 rank `k(x_u)`（不動点およびブロック状態では `0`）、不在であれば `1 + k(created_u)`、さらに余剰所有 `unit`（`ActionDelete` 対象）ごとに `1` を足した自然数和とする（旧 2 倍係数は廃止）。コミットされた作成 `Apply(CreateOnly)`・既存 `ApplyExact`（ケース `c1` の Pass 1 を含む全事前状態）・余剰 `Delete` はいずれも `WorkloadSpecRank` を正確に `1` 減少させる。
     - **`PlacementSpecMeasure(nodes, units, owns) ∈ ℕ`**：各 `unit` について、固定された `nodes` と非配置 `u.Spec` の下で `ReconcilePlacement` が配置 spec 不動点に到達するまでに残る **配置固有の自然数測度 `placementStepMeasure(nodes, u) ∈ ℕ`**（残余の `Apply`/`Prune` 決定回数、または `ApplyExact` 時の `k(x_u)`）を定義し、全 `unit` にわたり和をとる。従来の `unitPlacementEvictDevices`・`unitPlacementEvicting`・`unitPlacementStaleExtraLeaves` および 2 倍係数は廃止する。
     - **配置 `Apply`/`Prune` 測度のコード根拠に基づく遷移補題**（決定 1 で `core/controller/placement.go:81-92` の旧 2 段退避分岐を除いた後の `ReconcilePlacement` 全分岐 `placement.go:41-182` および `core/work/bridge.go:315-340, 554-584` に対する全数検証；拡張 C3 rely［決定 2.4・2.5］下で `spec/placement/**` に他アクタ所有葉および外部由来の未所有・`OriginModified` 値が残存しないことを前提）：
       1. **spec 操作なし**（`placement.go:42-43` デバイス有かつ未配置、`:62-64` 配置先ノードなし、`:176-180` 非退避かつ最新・孤立なし・陳腐化トポロジなし）：残余決定回数 = **`0`**。
       2. **`ActionApply`（初回配置、`placement.go:45-61`）**：`u.Spec.Placement == nil`・`!hasDevices`・`target, true := SelectPlacementNode(...)`。`bridge.go:570-584` より `IsPlacementEligible(target)` が成立するため `Evictable == false` であり `ShouldEvictPlacement(target, nodes) == false`（`bridge.go:554-564`）。また適用前 `Placement == nil` より `devices`・`forTopology` は空であるから、1 回の `ActionApply` コミット後の次決定は `:176-180`（操作なし `0`）へ到達する。よって残余決定回数 = **`1`**（厳密減少 `1 → 0`）。
       3. **`ActionPrune`（全消去 `spec = {}`：`placement.go:69-80` 退避＋デバイス有、`:111-123` 退避＋代替ノードなし、`:128-137` 非退避＋デバイス割当非最新）**：`spec/placement/**` のコントローラ所有葉をすべて消去して `u.Spec.Placement == nil` へ遷移する。上記 3 分岐はいずれも `hasDevices == true`（次決定は `:42-43`）または `SelectPlacementNode == false`（次決定は `:62-64`）を満たすため、次決定は直ちに操作なし `0` となる。よって残余決定回数 = **`1`**（厳密減少 `1 → 0`）。
       4. **`ActionPrune`（部分掃除 `cleaned`：`placement.go:138-175`）**：`ShouldEvictPlacement == false`・`!(hasDevices && !current)` かつ `(len(orphans) > 0 || hasStaleTopology)` で発火する。`placement.go:139-160` は単一の `cleaned` レコード内で、`cur.Node`（非退避維持）・`cur.Epoch` と非孤立 `kept` 割当のみを保持し、**すべての孤立デバイス割当 `orphans`（`:143-157`）と、`len(u.Spec.DeviceTopology.Fields) == 0` 時の陳腐化 `ForTopology`（`:158-160`）を同時に除外**する。また `bridge.go:315-340` より、非孤立割当と最新 `ForTopology` は無変更のまま保たれるため `!(hasDevices && !current)` も維持される。ゆえに 1 回の `ActionPrune` コミットで `orphans` 空かつ `hasStaleTopology == false` が同時成立し、次決定は `:176-180`（操作なし `0`）へ到達する。よって残余決定回数 = **`1`**（厳密減少 `1 → 0`）。
          - **連続 `Prune` 不発生と一般化の上界**：決定 1 により旧 2 段退避（`:81-92`）が撤廃され、孤立掃除と陳腐化トポロジ掃除も `:138-160` の単一 `cleaned` へ統合されており、全消去 `Prune` 後の `Placement == nil` も即座に不動点（`:42-43` または `:62-64`）となるため、現行の `ReconcilePlacement` では 2 回連続の `Prune` や `Prune → Apply` は発生しない（すべての `Apply`/`Prune` 分岐は **`≤ 1`** で有界）。仮に将来の拡張で複数段の `Prune`/`Apply`（例：孤立掃除に続く別段の陳腐化掃除）を導入する場合、本測度は「不動点までに残る `Prune`/`Apply` 決定回数の総数（自然数）」としてそのまま一般化される。
       5. **`ActionApplyExact`（退避再配置、決定 1 により `placement.go:81-110` を置換）**：`ReconcilePlacement`（`core/controller/placement.go:96`）は現在状態から読み取った `epoch: cur.Epoch + 1` を用いて所望配置を構成するため、入力が固定とみなせるのは **`k(x_u) ≤ 1`** のときに限られる。上記前提（C3 rely 下で `spec/placement/**` に他アクタ所有葉および未所有・`OriginModified` 葉が存在しないこと）は K603（退役 `OriginModified` 葉の遅延）の発生自体を排除するため、配置 `ActionApplyExact` では一般の H2 上界 `k ≤ 2` ではなく **`k(x_u) ≤ 1`** が成立する。下記サーバ・スナップショット補題により 1 回のコミットで `k: 1 → 0` と厳密に 1 減少し、`cur.Node = nextNode`（非退避）・`devices` 空・`forTopology` 空の `:176-180`（`0`）へ到達する。
     - 以上より、上記前提下で単一 `unit` の `placementStepMeasure(nodes, u)` は現行 `ReconcilePlacement` 全分岐で **`≤ 1`** に有界であり、全 `unit` 和 `PlacementSpecMeasure ∈ ℕ` は配置コントローラの任意コミットで厳密に `1` 減少する（なお、`workload` コントローラによる新規未配置 `unit` の作成は `PlacementSpecMeasure` を増やし得るが、配置コントローラにとっては外部［rely］ステップである）。
     - **適用スコープの注記（D9）**：`PlacementSpecMeasure` は `spec/Nayutar/Esr.lean` の抽象配置層（単体配置・退避・陳腐化割当掃除）のみを支配する。`lk-scheduler`（[[0121]]）のプリエンプションおよび Gang ロールバックは独自の進捗測度を要し、その定義は [[0121]] が所有する。

3. **全事前状態に対するサーバ・スナップショット厳密減少補題・`k ≤ 2` 仮定（H2）・実測プローブ結果**：
   - **全事前状態に対するサーバ・スナップショット厳密減少補題**：
     - `Objects.applyExisting`（`core/resource/objects.go:1300, 1435, 1514-1516, 1523`）は、単一のストアスナップショット `snapRev` で対象文書 `old`（`oModRev`、`:1300`）と所有権記録 `oldOwn`（`ownModRev`、`:1435`）を読み取り、`PlanApplyExactDocument`（および参照検査 `o.checkRefs` を含む `planR`）を適用した後、`key` の `ModRev == oModRev` と `ownKey` の `ModRev == ownModRev` の双方を CAS 条件として `buildWriteTxn`（`:1515-1516`）および `o.st.Txn`（`:1523`）を実行する。
     - **参照整合性（`refs`）がスナップショットからコミットまで安全に保たれる根拠**：`refs.Prepare`（`core/resource/refs/refs.go:342, 382-393`）は既存参照ではなく**新たに追加された参照先オブジェクト（`addedObjs`）のみ**を検査して `compare`（`delta.Compare` / `Targets`）へ積み、`buildWriteTxn`（`core/resource/objects.go:536-542`、`if writeObj` 配下）はその `delta.Compare` の各追加参照先（`target != source`）に対して `store.Cmp{Key: info.key, Op: store.CmpEqual, ModRev: info.modRev}` の CAS 比較ガードを同一 `Txn` へ付与する。また、`own/` のみを更新する書き込み（`!envChanged && ownChanged`、`writeObj == false`）では `next` と `old` が一致し新規参照を一切追加しない（`delta.Compare` 空）ため、参照安全性を損なわない。ゆえに `o.st.Txn` がコミットした時点で、`o/`・`own/` とともに追加参照先すべての存在・版も `snapRev` と一致したまま原子的に確定している。
     - したがって、固定された所望入力に対してコミットに成功した任意の `ApplyExact` は、**すべての事前状態 `s_commit = (old, oldOwn)` に対して（ブロック状態へ遷移するケース `c1` の Pass 1 を含む）**、コントローラがキャッシュや事前読取で何を観測していたかにかかわらず、`planR(s_commit) = ok(next)`（`next ≠ s_commit`）を満たす `next` を正確にコミットする（不動点およびブロック状態は書き込みを発行しない）。
     - ストアを変更する（`envChanged || ownChanged`、すなわち `planR(s_commit) = ok(next) ≠ ok(s_commit)`）すべてのコミットについて、全域 rank `k` の定義 `k(s_commit) = 1 + k(next)` から、コミット前後のライブサーバ状態上で **`k(next) = k(s_commit) - 1 < k(s_commit)`** が無例外で成り立ち、他オブジェクトの `(o/, own/)` は不変であるため、自然数 rank が正確に `1` 厳密減少する。F1（`spec/devices/gpu0/count = 2 → 1` 再実体化）、反例 1A（任意レコード全欄既定値）、入れ子サブレコード、`variant` 内既定値と弁別子切替、他アクタ所有 `forTopology` 残存下の退避（反例 2）、`own/` のみ 4 経路、空リスト退役（R3）、および **ケース `c1` の Pass 1（`k(x0) = 1 → k(x1) = 0`、`x1` はブロック状態）** のすべてが、特例分岐も免除もなしにこの単一のサーバ・スナップショット補題で厳密減少する。
   - **`k ≤ 2` は全状態上の仮定（H2）であり、依存するサブステップの冪等性**：
     - **任意の事前状態 `x` から、2 回の `ok` ステップ以内に不動点（`planR(y) = ok(y)`）またはブロック状態（`planR(y) = blocked(...)`）へ到達すること（すなわち全域で `k(x) ≤ 2`）**は**未証明の仮定（決定 3 の仮定 H2）**として明示的に位置づけ、反復ランダム性質試験および DRT（`ownership` DRT・`esr` DRT）で継続的に検証する。
     - コード上、2 手目の `ok` ステップを要する経路（`k(x) = 2`）は K603（`ClassDeferredUntilRelease`、`core/resource/ownership/types.go:30`、`plan.go:214-230, 364-375, 492-501, 882-887`）による Pass 1 遅延と退役 `OriginModified` 葉の `ActionUnmanage` 解放である（`c1` のように Pass 2 が `K202` ブロックとなる経路は 1 回の `ok` ステップでブロック状態 `x1` に達するため `k(x0) = 1`）。ただし `k ≤ 2` が Pass 2 出力で不動点またはブロックに達するためには、所有権核単体だけでなく、Pass 2 出力に対する以下 **4 つのサブステップの冪等性** に依存する：
       1. スキーマ既定値補完（`ks.completeCandidate`、`core/resource/schema.go:251-270`・`objects.go:1473`）、
       2. [[0123]] の非活性未所有空レコード除去（`stripDefaultedFn`、`objects.go:1472`）、
       3. `ownership.MarkCompletedDefaults`（`objects.go:1488`）、
       4. K603 の部分遅延（partial K603 deferral）が Pass 1 で混在バリアント文書（mixed-variant document）を生じ得る経路（一部宣言葉のみ Pass 1 で遅延され、他方が適用された中間文書に対して上記補完・除去・マークが Pass 2 で不動点またはブロックに終端すること）。
   - **実行プローブ（rr6-c）による実測結果（単一アクタ・固定入力・反復 `ApplyExact`）**：
     - 以下のケースを実 `Objects` に対して実行計測した：

       | ケース | 構成 | `k(x0)` と終端結果 |
       | --- | --- | --- |
       | `a1`, `a2`, `a3` | 旧構文的 rank R1 の 3 反例（既定値再実体化・弁別子切替・クロスバリアント異既定値） | 各 **`k = 1`**（1 コミットで不動点 no-op） |
       | `d1`, `d2` | ガード付きレコードでのバリアント弁別子切替 | 各 **`k = 1`**（1 コミットで不動点 no-op） |
       | `c2` | K603（不在の退役 `OriginModified` 葉との重複） | **`k = 2`**（2 コミットで不動点 no-op） |
       | `d3` | バリアント切替 ＋ K603 ＋ 入れ子既定値 | **`k = 2`**（2 コミットで不動点 no-op） |
       | `c1` | K603（存在する退役 `OriginModified` 葉との重複） | **`k(x0) = 1`**：Pass 1 で `x1` へコミット（**`k: 1 → 0`** 厳密減少）、`x1` は **`K202`（`CodeStructureConflict`）のブロック状態**（`k(x1) = 0`、書き込みなし・非 `concreteMatched`；下記 2.5 節） |

     - 全実測ケース（ブロック到達ケース `c1` を含む）で 2 `ok` ステップ超（`k > 2`）を要したものは 0 件であった。また 2 アクタが交互に書き込む R2 相当ケース（ケース `b`）でも、各アクタにつき `own/` のみコミット 1 回ずつ、その後は完全 no-op へ収束した。

4. **3 つの名前付き状態述語とステップ単位 rely `otherStepFramesWriter` による拡張 C3 rely、所望文書妥当性の保証義務、および `temporal_leadsTo_nat_rank` 収束導出**：
   - **3 つの名前付き状態述語と 1 つのステップ単位アクション述語（いずれも `planR` も `k` も一切参照しない）**：
     - `ScopesDisjoint`（`core/controller/scope.go:523-557`）はコントローラ間の非重複のみを検査し非コントローラ主体や外部データを排除しない。また全域 rank `k` ではブロック状態も `k = 0` であり、そこからの脱出は rely ステップ（外部イベント）によってのみ起こる。rely 自体や仮定 H5 が「非ブロック」や「衝突」を `planR` 経由で読んで同語反復（tautology）になる循環を防ぐため、`cfg.complete desired`・`x.o`・`x.own`（およびストア上の参照先状態：存在・復号可能性・現在の `meta/labels` に基づく有効な Cedar ポリシー認可）のみ上で定義され、**`planR` も `k` も一切参照しない 3 つの純粋な状態述語**と、他アクタステップによる非干渉を表す **1 つのステップ単位アクション述語**を明示的に命名する：
       - **`noForeignInScope x`**：所有コントローラ以外の他アクタが所有する葉が、コントローラの宣言スコープ（親所有 `unit` 上の `WorkloadUnitScope`、または `spec/placement/**` の `PlacementUnitScope`）と一切重複しない。
       - **`noConflictingUnowned cfg desired x`**：未所有（`StateUnowned`）の葉が、宣言パス上に異なる値で存在することも、宣言パスの真の接頭辞（strict prefix）または真の拡張（strict extension）のパス上に存在すること（構造衝突）もない（決定 2.5 のケース `c1` で K603 管理解除後に `o/` へ残存する外部由来の既存値も含む）。
       - **`refsValid x`**：所望文書（`cfg.complete desired`）が参照するすべての外部参照先（`refs` の対象オブジェクト）が状態 `x` のストアに存在し、参照スキーマ上許容され、格納文書として正常に復号でき（`decodeStored` 相当）、かつ各参照先の現在の `meta/labels` を用いて有効な Cedar ポリシーの下で参照認可される（[[0026]] 決定 5）。`refsValid x` は引き続き `planR` も `k` も一切参照しない。
       - **`otherStepFramesWriter s s'`**（ステップ単位アクション述語；**`planR` も `k` も一切参照せず、自書き手以外のステップのみを制約する**）：自書き手以外の主体による任意のステップ `s → s'` は、対象オブジェクト上の**自書き手の宣言スコープ内の `o/` 葉および自書き手の `own/` エントリを一切変更しない**（自書き手所有葉の改変・削除、スコープ内未宣言パスへの未所有葉の追加、および rely 窓中の対象オブジェクト丸ごとの削除をすべて排除する）。
   - **明示的 rely（C3 の拡張：状態述語 (i)–(iii) およびステップ単位 rely (iv)）**：
     - 本 ADR は **[[0051]] 決定 6 と並ぶ進捗仮定**として、上記 3 つの状態述語それぞれを `eventually (always (liftState P))`、ステップ単位アクション述語 `otherStepFramesWriter` を `eventually (always (liftAction otherStepFramesWriter))` として拡張 C3 rely を定式化する（(i)–(iv) のいずれも `planR`・`k`・「ブロック」・「収束」に一切言及しない）：
       - **(i) `eventually (always (liftState noForeignInScope))`**（実運用上の強制は **[[0112]] 決定 4.3** の非コントローラ書込既定 `403` 拒否と `cluster-admin` 専用 `BreakGlassWrite` 監査付き例外が担う）。
       - **(ii) `eventually (always (liftState (noConflictingUnowned cfg desired)))`**（ケース `c1` の K603 管理解除後に `o/` へ残存する外部由来値の、外部の信頼された手順による移行・除去を含む）。
       - **(iii) `eventually (always (liftState refsValid))`**。
       - **(iv) `eventually (always (liftAction otherStepFramesWriter))`**（他アクタのステップのみに関するステップ単位 rely；`planR` も `k` も参照しない）。この条項は次の 3 つの強制機構と窓前提によって支えられる：
         1. **全書き込み入口での所有権書き込み契約（[[0030]] 決定 2・決定 5、[[0052]] 決定 1・決定 3）**：全書き込み入口（`Create`・`Update`・`Patch`・`Apply`・`Prune`・`Adopt`・`Release`・`UpdateStatus`・`PatchStatus`・`Delete`［[[0052]] 決定 1］および `ApplyExact`［[[0094]]］）のうち `EntranceSpec` を変更する全入口が所有権検査を通過し、他アクタ所有葉と同一パス・真の先祖・真の子孫で重なる変更・削除を **`K201`（`OwnershipConflict`）** で拒否する（[[0030]] 決定 2・決定 5、[[0052]] 決定 3）。したがって、オブジェクト全体の `Delete` を除き、他アクタが自書き手所有の葉を変更または削除することは契約上できない。
         2. **ピアコントローラの保証（`spec/Nayutar/Esr.lean:2291-2304`）**：`workloadGuaranteeStep`（`:2291-2296`：`workload` の全要求が `inScope` であり、障害静止・新鮮入力・`workloadMatched` からの `workload` ステップが配置所有欄 `placementPreserved` を保つ）および `placementGuaranteeStep`（`:2300-2304`：`placement` の全要求が `inScope` であり、任意の `placement` ステップがワークロード所有欄 `workloadPreserved` を保つ）がピアコントローラによる他方スコープ内への非干渉を保証する（非コントローラ主体からの未所有葉追加等は [[0112]] 決定 4.3 の既定 `403` 拒否で抑止される）。
         3. **rely 窓中のオブジェクト非削除**：所有権契約（`K201`）が単独では防がない対象オブジェクト全体の `Delete`（[[0030]] 決定 5：`o/`・`own/`・逆参照索引を同一 `Txn` で削除）が rely 窓中に実行されないこと自体を、本 rely 条項 (iv) の一部として明示的に仮定する。
     - スコープ外葉（`workload` にとっての `spec/placement/**`・`status/**`、`unit-placement` にとっての `spec/placement/**` 外）は `ScopesDisjoint` と決定 3 の仮定 H6（フレーム）により `PlanApplyExactDocument` が一切触れない。
   - **コントローラ保証義務（`cfg.valid desired`：所望文書の構成による妥当性）**：
     - コントローラ自身がスキーマ検証失敗や自己起因の参照不整合を引き起こさないため、**「rank 支配下のすべてのコントローラが生成する所望文書 `desired` は、構成によりスキーマ妥当かつ参照構造妥当（`cfg.valid desired`）である」**ことを明示的な**保証義務（guarantee obligation）**として課す。
     - 現行 2 コントローラにおける成立箇所：
       - `workload`：`ReconcileWorkload`（`core/controller/workload.go:52-57`）は、ストア格納時にスキーマ検証・参照検査を通過済みの親 `Workload.Spec.Template`・`Workload.Spec.Refs` と、存続中の親自身を指す `ownerRef` から `desiredUnitSpec` を構成する（Lean モデルでも `validWorkloadSpec`、`spec/Nayutar/Esr.lean:1576-1579` がテンプレートと参照キーの妥当性を維持する）。
       - `unit-placement`：`ReconcilePlacement`（`core/controller/placement.go:47, 96, 139-161`）は、`SelectPlacementNode`（`core/work/bridge.go:570-584`）が検証済みの RFC 1123 ラベルのノード名と単調増加 `epoch ≥ 1` のみを `spec/placement` へ符号化し、外部参照を一切生成しない。
     - 将来追加される rank 支配下コントローラについても、有効な親入力から `cfg.valid desired` を満たす所望文書を構成することを必須の保証義務とし、単体・性質試験で検査する。
   - **明示的な `p` / `q` 目標と `temporal_leadsTo_nat_rank`（`n = 0`・`n > 0`・弱公平性）による収束導出**：
     - `temporal_leadsTo_nat_rank`（`spec/Nayutar/Statements/Esr.lean:18-21`）へ適用する状態述語 `p` と到達目標 `q` を明示的に定める：
       - **`p x := noForeignInScope x ∧ noConflictingUnowned cfg desired x ∧ refsValid x ∧ cfg.valid desired`**（拡張 C3 rely の 3 状態述語と所望文書妥当性の連言；安定所望入力・障害静止後の rely 窓上で `eventually (always (liftState p))` とともにステップ単位 rely (iv) `eventually (always (liftAction otherStepFramesWriter))` が成立する）。
       - **`q x := concreteMatched cfg desired x`**（フル定理 `workloadMatched` / `placementMatched` ではこれに unit 個数および status 収束条件を連言する）。
     - **「最終的に非ブロック」の導出**：単一状態の仮定 **H5**（決定 3：`∀ x, p x → ∃ y, planR x = ok y`）を `eventually (always (liftState p))` へ持ち上げることで、`eventually (always (liftState (fun x => ∃ y, planR x = ok y)))` が補題として導出される（所有権計画の他アクタ競合・スコープ外拒否は `noForeignInScope` と `InScope`、未所有値・構造衝突は `noConflictingUnowned`、スキーマ検証失敗は `cfg.valid desired` と前 2 者、参照検査失敗は `refsValid` と `cfg.valid desired` により排除される）。
     - **`p ∧ k = n ~> q ∨ (p ∧ k < n)` の場合分け**：
       - **`n = 0` の場合**：`p x ∧ k x = 0` を仮定する。`p x` より単一状態 **H5** から `planR x` は `blocked` ではない（`∃ y, planR x = ok y`）。`k x = 0` かつ非ブロックであることから `planR x = ok x`（不動点）が成り立ち、**H3** により **`concreteMatched cfg desired x`（すなわち `q x`）** が即座に従う。
       - **`n > 0` の場合**：`p x ∧ k x = n`（`n > 0`）を仮定する。fuel 3 定義と H2 より `planR x = ok y`（`y ≠ x`）かつ `k y = n - 1 < n` であり、コントローラの `.applyExact` ステップが有効化（enabled）されている。
         1. **コントローラ自身の `.applyExact` ステップ**：上記 2.3 のサーバ・スナップショット補題（Lean 遷移定義）により `y` がコミットされ、`k` は **`n → n - 1 < n`** へ厳密減少する。
         2. **他アクタのステップ（ステップ単位 rely (iv) に基づく他アクタ不変補題）**：状態述語 `noForeignInScope` のみでは、ステップの前後で `p` を保ったまま他アクタが自書き手所有の葉を変更・削除したりスコープ内未宣言パスへ未所有葉を追加したりするステップ自体を禁止できない。そこで本補題は `noForeignInScope` ではなく**ステップ単位 rely (iv) `otherStepFramesWriter`** を根拠とする。rely 窓内で `always (liftState p)`（特に `always (liftState refsValid)`）と `always (liftAction otherStepFramesWriter)` が成り立つ間、他アクタによる任意のステップ `s → s'` は **(iv)** により自書き手のスコープ内 `o/` 葉と自書き手の `own/` エントリを一切変えない（対象オブジェクト削除も起きない）。参照先オブジェクトに対する他アクタの変更については、(a) `refsValid` を保つ変更であれば、決定 3 の **H7（局所性：`planR` は参照先に対し `refsValid` の真偽値のみに依存し `ok` 出力は参照先内容に非依存）** により自書き手の **`k` は変化せず `k = n` に保たれる**；(b) `refsValid` を破る変更（削除・復号不能化・Cedar 認可を崩す `meta/labels` 変更等）は `always (liftState refsValid)` が成り立つ rely 窓と矛盾して排除される。ゆえに他アクタステップが自書き手の `k` を上昇させることはない。
         3. **弱公平性（既存 `Esr.lean` の確認と引用）**：`spec/Nayutar/Esr.lean` の `OpenWorkloadSpec`（`:2413-2422`）・`OpenPlacementSpec`（`:2425-2434`）・`Spec`（`:2437-2452`）および等価な弱公平性専用定式化 `SpecWF`（`:2455-2470`）・`OpenWorkloadSpecWF`（`:2473-2482`）・`OpenPlacementSpecWF`（`:2485-2494`）は、既に **`weakFairness (wlWriteStep cfg) tr`**（`:2422, :2449, :2467, :2482`、`wlWriteStep` `:2040-2067` は `applyWorkloadAction` を実行）および **`weakFairness (plWriteStep cfg) tr`**（`:2434, :2452, :2470, :2494`、`plWriteStep` `:2141-2180` は `applyPlacementAction` を実行）、ならびに前段の `Start`/`Read`/`Sync`/`Restart` の弱公平性を備えている。ユーザー適用 `Esr.lean` パッチで `applyPlacementAction` へ `.applyExact` 分岐を追加すれば（`applyWorkloadAction` は `.applyExact` を既実装）、追加の公平性条項を新設せずにコントローラの `.applyExact` ステップの弱公平性が既存 `weakFairness (wlWriteStep cfg) tr`・`weakFairness (plWriteStep cfg) tr` から直ちに供給され、`temporal_wf1`（`spec/Nayutar/Statements/Esr.lean:9-15`）により `p ∧ k = n ~> q ∨ (p ∧ k < n)` が閉じる。
     - 逆に rely (i)–(iv) が成立していない間は、コントローラは単調性を破らずに不動点（`planR(x) = ok(x)`、`k = 0`、no-op）またはブロック状態（`planR(x) = blocked(...)`、`k = 0`、書き込みなし）に留まり、`concreteMatched` およびノード受理（`core/work/bridge.go:361-363` の `ErrStaleDeviceAllocation` 回避）は (i)–(iv) の最終的常時成立後に達成される。

5. **K603 → K202 列（ケース `c1`・`Adopt` 不要での到達）の全域 rank 挙動（`k(x0) = 1 → x1`）、外部データ・ブロック分類、および既存 fail-closed 処理**：
   - **`Adopt` 不要での到達と実測列（プローブ rr6-e、インライン記録）**：ケース `c1`（存在する `OriginModified` 葉に対する構造変更での K603 → K202）は、**明示的な `Adopt` なしでも到達可能**であることがプローブ（rr6-e）で実測された。`classifyDeclared`（`core/resource/ownership/plan.go:324-334`、`:325` の `Origin: OriginModified`、`:328` の `StateClass: ClassDeclaredAdoptModified`）は、宣言葉が既存の未所有（`StateUnowned`、非 `.defaulted`、他アクタ重複なし、`ObsLeaf`）値と等しいとき、明示的 `Adopt` なしで `OriginModified` として自動採用するためである（値が異なる場合は `plan.go:317-323` の `K206` `CodeUnownedValueConflict` でブロック）。実測された列は次のとおりである：
     1. アクタ B が `spec/dyn/leaf = "x"` を `ApplyExact` で書き込み、続いて B が `Release` して `StateUnowned` の既存値 `"x"`（`ObsLeaf`）を `o/` に残す。
     2. アクタ A（`Adopt` 権限を持たないコントローラを含む）が同じ値 `spec/dyn/leaf = "x"` を `ApplyExact` する。`ClassDeclaredAdoptModified`（`plan.go:324-334`）によりコミットされ、`own/` は所有者 A・`OriginModified` となる。
     3. アクタ A が、`spec/dyn/leaf` と構造が競合する宣言（葉をレコード親とする重複パス宣言などの構造変更）を `ApplyExact` で反復適用する（この事前状態を `x0` とする）：
        - **Pass 1（`x0 → x1`、`k(x0) = 1 → k(x1) = 0`）**：重複宣言葉は重複判定（`plan.go:800-809`）・`classifyDeclared`（`:214-230`）・`selectForMode`（`:492-495`）により **K603（`ClassDeferredUntilRelease`、`types.go:30`）** として遅延され、退役した `OriginModified` 葉 `spec/dyn/leaf` は `classifyRetired`（`plan.go:351-377`）で `ObsLeaf` のため `After = StateUnowned` へ分類され、`ActionUnmanage`（`:497-501`）・`applyPlan`（`:882-887`）により **`own/` のみが `StateUnowned` へコミットされ（診断に `K202`＋`K603`）、値 `"x"` 自体は `o/` に残存する状態 `x1` へ遷移する**（Lean モデル `spec/Nayutar/Ownership.lean:557-559, 603-605, 714-715, 729-731` も同一意味論）。`planR(x0) = ok(x1)`（`x1 ≠ x0`）かつ `planR(x1) = blocked(K202)` であるため、全域 rank の定義により **`k(x0) = 1`** であり、Pass 1 コミットは **`k: 1 → 0` と厳密に 1 減少する**（`RankMonitor` を免除なしで通過する）。
        - **Pass 2 以降（状態 `x1`：`k(x1) = 0`・ブロック状態）**：`x1` では `o/` に残存した未所有葉 `"x"` と構造変更宣言が衝突し、`plan.go:1317-1322, 1342-1347` により **`planR(x1) = blocked(K202)`（`CodeStructureConflict`、`types.go:21`）** となる。全域 rank では **`k(x1) = 0`** であり、`x1` はブロック状態であって書き込みを発行せず、具体的述語 `concreteMatched`（H4）も満たさない（`x0` は 1 回の `ok` ステップでブロック状態へ達しているため仮定 H2 `k(x0) = 1 ≤ 2` に完全に収まる）。
   - **kisage の意図的設計（計画核は変更しない）**：この K603 → K202 の挙動は計画核の欠陥ではなく、**kisage の意図的設計**である（kisage `docs/ADR/0003:104`、およびこれを継承した Nayutar [[0013]] 決定 4・[[0030]] 決定 2・[[0094]] 決定 1.3）。`OriginModified` は既存の外部値を引き継いだ所有であり削除権を与えないため、既存値の構造移行には外部の信頼された手順を要求する。本 ADR では所有権計画を変更せず、同一コミット置換のための別 ADR も起票しない（検討した代替案 M）。
   - **分類と C3 rely (ii) による脱出（外部データ・ブロック）**：衝突している値 `"x"` はコントローラが作成したものではなく事前に存在した外部データであるため、状態 `x1` における `K202` ブロックは **外部データ・ブロック（foreign-data block）** と分類する。`x1` は `k(x1) = 0` のブロック状態であり、脱出は決定 2.4 の **C3 rely 条項 (ii)**（宣言値・構造と衝突する未所有値は外部の信頼された手順によって移行または除去され、最終的かつ常時存在しない）による rely ステップによってのみ起こる。外部手順による移行または除去の rely ステップは `k` を上昇させ得（例：`0 → 1`）、その後の `ApplyExact` が同値採用または設定により `k: 1 → 0`・`concreteMatched` へ収束する。旧ドラフトの保証義務（「rank 支配下コントローラは構造変更パス上に `OriginModified` を保持しない」）は `Adopt` 不要で到達可能であるため**撤廃**する。
   - **既存 fail-closed 処理による表出（新規条件型は設けない）**：コントローラはこの `K202` ブロックを既存の fail-closed 処理のまま表面化する。[[0051]] 決定 3（失敗 3 類の分類）は `K202` を明示的に **fail-closed** 類に含めており（再試行せず即座に呼び出し元へ返す）、[[0051]] 決定 4 により Runner は fail-closed 誤りを再投入せず既存の失敗理由記録機構で表面化し、外部移行・除去の完了後に定期再同期で進行を再開する。本ブロックのために新しい status 条件型は一切追加しない。

### 3. Lean 4 仕様 `spec/Nayutar/Esr.lean` の非自明化（H1–H7）・`ClusterConfig` キャリア・スコープ限定証人・保護定理 15/19 件への影響

1. **ユーザー所有ファイルと適用規律（C33・[[0042]]）**：
   - `spec/Nayutar/Esr.lean`・`spec/Nayutar/Statements/Esr.lean`・`spec/Nayutar/Fixture/`・`spec/comparator.json` はすべてユーザー所有ファイル（[[0042]]・`spec/AGENTS.md`）であり、**エージェントは保護ファイルを一切編集しない**。以下の `spec/Nayutar/Esr.lean` および `spec/Nayutar/Statements/Esr.lean`（`esr_spec_witness` のスコープ限定証人構成）への変更はリポジトリ外パッチとして作成し、対応する Go / DRT 変更に先立ってユーザーがレビュー・適用する。
2. **最小の非自明（non-vacuous）モデル設計（H1–H7）と `ClusterConfig` キャリア**：
   - `spec/Nayutar/Ownership.lean`（`:922`）は純粋所有権計画 `planApplyExact` のみをモデル化しており、**スキーマ補完（`completeCandidate`）・既定値再実体化・[[0123]] 空レコード除去まではモデル化していない**。また、(a) `workloadMatched` / `placementMatched` を単に `rank = 0` と定義すると恒等写像 `plan = id` が `k ≡ 0` を与えて ESR 定理群が自明（vacuous）になり、(b) 全域 rank `k` ではブロック状態も `k = 0` をとるため、制約のない `planR` には全面ブロック関数 `fun _ => blocked` が H2（0 手でブロック到達）と H3（前件偽で空虚に真）を同時に満たしてしまう危険があり、(c) `temporal_leadsTo_nat_rank` の `p ∧ k = n ~> q ∨ (p ∧ k < n)` を閉じるには、rely 窓内の他アクタステップが自書き手の `k` を上昇させないフレーム・局所性仮定が要る。
   - これらをすべて解決し、かつ `spec/comparator.json:124-128` の許可公理集合（`propext`・`Quot.sound`・`Classical.choice` のみ）を厳守するため、次の **H1–H7** を採用する：
     - **（H1）全称量化パラメータとしての `complete`・`applyExactPlan`・`valid`・状態述語・ステップ単位 rely（`ClusterConfig` キャリア）**：`complete`（スキーマ補完関数）・`applyExactPlan`（参照検査失敗を `blocked` に畳み込んだ計画ラッパ `planR`）・`valid`（所望文書妥当性述語）は `axiom` や `opaque` として宣言**しない**。これらと 3 つの状態述語（`noForeignInScope`・`noConflictingUnowned`・`refsValid`）・ステップ単位 rely アクション述語（`otherStepFramesWriter`）および仮定（**H2・H3・H5・H6・H7**）はすべて **`ClusterConfig`**（`spec/Nayutar/Esr.lean:1300-1305`）のフィールド（および `Esr.lean` の状態・アクション述語定義）として保持し、各定理が受け取る `(cfg : ClusterConfig)` の全称量化パラメータとして渡す。
     - **（H2）全状態上の 2 `ok` ステップ終端仮定と fuel 3 定義**：固定入力下の**任意の事前状態 `x`** に対し、`cfg.applyExactPlan`（`planR`）の反復は **2 回の `ok` ステップ以内に不動点（`planR y = ok y`）またはブロック状態（`planR y = blocked ...`）へ到達する**（すなわち全域 rank が `k(x) ≤ 2`）。Lean の `k` は一般再帰ではなく、この H2 で正当化された **fuel 3 の構造的再帰（`kFuel 3`、決定 2.2）** で定義する。
     - **（H3）不動点→具体的整合の接続仮定（LINK；冗長な `¬blocked` を削除）**：`planR x = ok x → concreteMatched cfg desired x`（`planR x = ok x` が既に非ブロックを含意するため、冗長な `¬blocked x` は書かない）。ここで **`concreteMatched cfg desired x`** は Lean が補完を直接モデル化しないため **`cfg.complete` のみを参照し、`cfg.applyExactPlan`（計画関数）は一切参照しない**：(a) `cfg.complete desired` のすべての葉が `x.o` に一致値で存在すること、かつ (b) 宣言外の自アクタ所有葉が `x.own`・`x.o` に残存しないことを意味する（さらに `noForeignInScope x` によりスコープ内の他アクタ所有葉も不在となる）。
     - **（H4）`workloadMatched`・`placementMatched` の具体的再定義**：`workloadMatched`（`Esr.lean:1774-1779`）および `placementMatched`（`Esr.lean:1822-1823`）は **`rank = 0` や `planR` で定義してはならない**。`cfg.complete` に基づく `concreteMatched` に既存の unit 個数条件（所望レプリカ存在・余剰所有 unit 不在）および status 収束条件（`wlStatusBad = 0`・`placementStatusRank = 0`）を連言した**具体的述語**として再定義する。これにより、ブロック状態は `k = 0` であっても決して `matched` にならない。
     - **（H5）単一状態の非ブロック接続仮定（3 状態述語から `∃ y, planR x = ok y`；`fun _ => blocked` の排除）**：
       ```text
       ∀ x, noForeignInScope x ∧ noConflictingUnowned cfg desired x ∧ refsValid x ∧ cfg.valid desired → ∃ y, planR x = ok y
       ```
       ここで `noForeignInScope`・`noConflictingUnowned`・`refsValid` はいずれも決定 2.4 のとおり `cfg.complete desired`・`x.o`・`x.own`（および参照先の存在・復号可能性・現在の `meta/labels` に基づく有効な Cedar ポリシー認可）のみ上の純粋な状態述語であり **`planR` も `k` も一切参照しない**。したがって H5 は同語反復にならず、かつ各述語の `eventually (always (liftState P))` と合わせて「最終的に非ブロック」を導出し、`fun _ => blocked` を排除する。
     - **（H6）フレーム仮定（Frame）**：`planR x = ok y → y` は、自書き手の宣言スコープ外の `o/` 葉および自書き手以外のアクタの `own/` エントリについて `x` と一致する。
     - **（H7）局所性仮定（Locality）**：`planR` が自書き手の宣言スコープ内の `o/` 葉および自書き手の `own/` エントリに対して返す結果（および `ok`/`blocked` の別）は、`x` の自書き手スコープ内 `o/` 葉・自書き手の `own/` エントリ・`cfg.complete desired`、および外部参照先については **`refsValid x` の真偽値のみ** に依存する——すなわち、`ok`/`blocked` の別は `refsValid x` の真偽に従い、`ok` 時の出力 `(nextDoc, nextOwn)` は参照先オブジェクトの内容に一切依存しない。これは、実コードの `Objects.checkRefs`（`core/resource/objects.go:428-515`、`:1489` で呼出）が `readTargets`（`:395-425`）で各参照先を読み取り `decodeStored`（`:413`、失敗時は `:507-513` で `ErrInternal`）で復号し、`extractLabels`（`:365-393`）で抽出した `meta/labels` を `refs.Request.TargetLabels`（`core/resource/refs/refs.go:560-568`）として Cedar 認可（`core/resource/refcedar/refcedar.go:281-290`；既承認 [[0026]] 決定 5）へ渡すのみで、参照先の `spec`・`status` を一切読まず、`next`/`nextOwn` も一切変更しないという事実に裏づけられる。
     - **他アクタ不変補題（Other-Actor Lemma；ステップ単位 rely (iv) に基づき `temporal_leadsTo_nat_rank` の `n > 0` 枝を閉じる）**：状態述語 `noForeignInScope` 単体では他アクタのステップが自書き手所有葉を改変・削除することやスコープ内未宣言パスへ未所有葉を追加することを防げないため、本補題は `noForeignInScope` ではなく**ステップ単位 rely (iv) `eventually (always (liftAction otherStepFramesWriter))`** を直接の根拠とする。rely 窓内で `p x := noForeignInScope x ∧ noConflictingUnowned cfg desired x ∧ refsValid x ∧ cfg.valid desired`（したがって `always (liftState refsValid)`）と `otherStepFramesWriter` が常時成り立つ間、他アクタによる任意のステップは **(iv)** により自書き手のスコープ内 `o/` 葉も自書き手の `own/` エントリも（対象オブジェクト存在も含めて）変更しない。参照先オブジェクトに対する他アクタの変更は、`refsValid` を保つならば **H7（局所性：`planR` の参照依存は `refsValid` の真偽値のみ）により自書き手の `k` は不変** であり、`refsValid` を破るならば `always (liftState refsValid)` が成り立つ rely 窓と矛盾するため起こり得ない（なお H6 フレームは各コントローラ自身の `.applyExact` がピアコントローラの領域を壊さない保証側 `workloadGuaranteeStep`/`placementGuaranteeStep` を支える）。これと決定 2.4 の `n = 0` 枝（H5 + H3）・`n > 0` 枝（サーバ・スナップショット減少 + 既存 `weakFairness (wlWriteStep cfg)` / `weakFairness (plWriteStep cfg)` + `temporal_wf1`）により `temporal_leadsTo_nat_rank` が閉じる。
   - **遷移の定義によるコミット一致（「コミット忠実性仮定」の廃止）**：
     - `UnitItem`（`Esr.lean:652-659`）は現行で `own/` を持たないため、`own` フィールドを追加する。
     - `applyWorkloadAction` の `.applyExact` 分岐（`Esr.lean:1477-1496`）および `applyPlacementAction` の新設 `.applyExact` 分岐（`Esr.lean:1525-1562`）は、現在の `(o/, own/)` に対して **`cfg.applyExactPlan`（`planR`）の結果 `ok(next)` をそのままコミットする（`blocked` 時は遷移しない）よう定義する**。よって「コミット忠実性」は独立の仮定としては**廃止**され、遷移関係の定義そのものから成り立つ。
   - **前提の誠実な位置づけと 6 本柱の DRT 検査**：
     - 影響を受ける保護定理群は、`cfg : ClusterConfig` を通じて **仮定 H2・H3・H5・H6・H7 を前提（premises）として受け取る**。**これら H2・H3・H5・H6・H7 の前提が収束と非干渉の振る舞い的実体を担っており、Lean 内で証明されるのではなく Go 実装（`core/resource.PlanApplyExactDocument` および `o.checkRefs` を畳み込んだラッパ `planR`）に対して DRT およびランダム性質試験で機械検査される**ことを誠実に明記する。DRT は次の 6 義務を検査する：
       1. **計画一致**：Go–Lean の純粋計画・文書計画一致（`ownership` DRT `core/drt/ownership_drt_test.go` および `esr` DRT `core/drt/esr_drt_test.go`）、
       2. **H2 検査**：任意の事前状態での 2 `ok` ステップ以内の不動点またはブロック到達（全域で `k(x) ≤ 2`）、
       3. **H3 検査**：`planR(x) = ok(x) → concreteMatched(cfg.complete, desired, x)` の成立、
       4. **H5 検査**：3 状態述語 `noForeignInScope x ∧ noConflictingUnowned cfg desired x ∧ refsValid x` と `cfg.valid desired` を満たす状態 `x` を生成し、`planR(x)` が `blocked` を返さないこと、
       5. **H6 検査（フレーム）**：`planR(x) = ok(y)` で自書き手スコープ外の `o/` 葉と他アクタの `own/` エントリが `x` と一致すること、
       6. **H7 検査（局所性）**：(a) 自書き手スコープ内の `o/` 葉と自書き手の `own/` エントリを固定し、スコープ外 `o/` 葉・他アクタのスコープ外 `own/` エントリ、ならびに `refsValid` が真のまま保たれる範囲で参照先オブジェクトの内容（`spec`・`status`・および Cedar 認可を維持する `meta/labels`）を変化させても、`planR` のスコープ内・自書き手所有権上の結果 `(nextDoc, nextOwn)`（および `k`）が不変であること、かつ (b) 参照先（存在・復号可能性・`meta/labels` 等）を変化させて `refsValid` の真偽を偽へ反転させたとき、`planR` が `blocked` へ反転すること。
   - **`esr_spec_witness` による非空性とスコープ限定計画＋具体的 `.applyExact` 証人トレースの保証**：
     - `ClusterConfig` が `complete`・`applyExactPlan`・`valid`・状態述語と仮定 H2・H3・H5・H6・H7 をフィールドに持つ以上、これらをすべて満たし、かつ `fun _ => blocked` ではない具体的な `ClusterConfig` と非自明な `.applyExact` 実行が存在しなければ `(cfg : ClusterConfig)` 上の全定理は空虚に真（vacuous）になる。
     - したがって **`esr_spec_witness`**（`spec/Nayutar/Statements/Esr.lean:139-151`、ユーザー適用パッチで更新）は抽象的な証人で済ませず、またオブジェクト全体を上書きして他コントローラとピンポンする定数計画も採らず、次の **スコープ限定の具体的構成** を Lean 内で実際に証明する：
       1. **具体的 `cfg.complete`**：証人用の具体的な補完関数（`completedDesired := cfg.complete desired` を与える具体的な関数）。
       2. **スコープ限定の具体的計画 `cfg.applyExactPlan`**：自書き手の宣言スコープ内の `o/` 葉を `completedDesired` へ、自書き手の `own/` エントリを `declaredOwn`（宣言葉のみを自アクタ所有とする具体的な所有権状態）へ設定し、**スコープ外の `o/` 葉および他アクタの `own/` エントリはすべて `x` のまま保持する**具体的な計画関数。これは (a) 任意状態から 1 回の `ok` ステップでスコープ内と自書き手所有権が不動点に達するため **H2 を 1 手で満たし**、(b) `planR(x) = ok(x)` ならばスコープ内葉が `completedDesired`・自書き手所有エントリが `declaredOwn` と一致するため **`concreteMatched cfg desired x` を構成により満たし（H3）**、(c) 常に `ok(...)` を返すため **単一状態 H5 を自明に満たし**（`fun _ => blocked` ではない）、(d) スコープ外の `o/` 葉と他アクタの `own/` エントリを無変更のまま保持するため **H6（フレーム）を満たし**、(e) スコープ内・自書き手所有出力がスコープ外状態に依存しないため **H7（局所性）を満たす**（全体を上書きする定数計画では他コントローラの領域を破壊してピンポンし H6 に反する）。
       3. **ステップ単位 rely (iv) を満たし少なくとも 1 回のコミット済みコントローラ `.applyExact` を含む証人トレース**：構成した具体的 `cfg` 上の実行トレース `tr` が、**ステップ単位 rely (iv) `eventually (always (liftAction otherStepFramesWriter))` を満たし**（窓内のすべての他アクタステップが自書き手のスコープ内 `o/` 葉と `own/` エントリを保持し、対象オブジェクトを削除しない）、未整合の初期状態から出発して **少なくとも 1 回のコミット済みコントローラ `.applyExact` 遷移を含み、その書き込みを通じて `concreteMatched`（`workloadMatched ∧ placementMatched`）へ到達する**こと（あわせて既存の `Spec cfg tr`・`1 ≤ d.spec.replicas`・`hasCrossControllerStaleCacheCASRetry` を満たすこと）を提示する。
3. **`spec/Nayutar/Esr.lean` で変更・削除・追加する保護定義の一覧**：
   - **意味論的 rank・H1–H7・3 状態述語・ステップ単位 rely `otherStepFramesWriter`・fuel 3 `k`・`own/` 導入（決定 2・3）に伴う変更・削除・追加**：
     - **変更（キャリア・状態・遷移）**：
       - `ClusterConfig`（`:1300-1305`）：`complete`・`applyExactPlan`（`planR`）・`valid`、3 つの状態述語（`noForeignInScope`・`noConflictingUnowned`・`refsValid`）およびステップ単位 rely アクション述語（`otherStepFramesWriter`；いずれも `Esr.lean` の定義として追加し `ClusterConfig` 仮定・rely から参照）、ならびに仮定 **H2・H3・H5（単一状態）・H6（フレーム）・H7（局所性）** をフィールド追加（パラメータであり `axiom`/`opaque` ではない）。
       - `UnitItem`（`:652-659`）：所有権記録 `own` フィールドを追加（関連する `StoreSnap`・`StoreSnapWellFormed`・`initState`・`unitWorkloadSame`・`unitPlacementSame` を追従）。
       - `applyWorkloadAction`（`:1477-1496`）：`.applyExact` 分岐を `cfg.applyExactPlan`（`planR`）のコミットとして定義（`blocked` 時は `none`）。
       - `WorkloadRely` / `PlacementRely`（`:2308-2329`）：3 つの名前付き状態述語 `noForeignInScope`・`noConflictingUnowned`・`refsValid` に対する `eventually (always (liftState P))` 条項 (i)–(iii) と、ステップ単位 rely 条項 (iv) **`eventually (always (liftAction otherStepFramesWriter))`** を追加した拡張 C3 rely へ更新（(i)–(iv) いずれも `planR`・`k`・「ブロック」・「収束」を書かず、非ブロック性は単一状態 H5 とあわせて導出する）。
     - **追加**：3 つの名前付き状態述語（`noForeignInScope`・`noConflictingUnowned`・`refsValid`）、**ステップ単位アクション述語 `otherStepFramesWriter`（`s s' : ClusterState → Prop`、`planR`/`k` 非参照・他アクタステップ限定）**、**fuel 3 構造的再帰による全域自然数 rank `k` 計算補助（`kFuel 3`、H2 で正当化・一般再帰不使用）**、`cfg.complete` のみを参照する `concreteMatched` 述語、配置 `Apply`/`Prune` 残余決定回数 `placementStepMeasure`（前提下で `≤ 1`）。
     - **変更（rank・matched 述語）**：`workloadSpecRank`（`:1766-1767`）・`workloadRank`（`:1770`）・`placementSpecMeasure`（`:1810-1811`）・`placementRank`（`:1818`）を **fuel 3 構造的再帰に基づく全域 `Nat` 値の自然数意味論的 rank**（`temporal_leadsTo_nat_rank` `:18` へ直接適合；旧 2 倍係数と構文的 `leafDiffCount` `:1720-1731` を廃止）へ改める。`workloadMatched`（`:1774-1779`）・`placementMatched`（`:1822-1823`）を H4 に従い `cfg.complete` に基づく `concreteMatched`＋unit 数＋status 収束の具体的述語へ再定義する。
     - **維持（弱公平性・新設不要）**：`OpenWorkloadSpec`（`:2413-2422`）・`OpenPlacementSpec`（`:2425-2434`）・`Spec`（`:2437-2452`）および `SpecWF`/`OpenWorkloadSpecWF`/`OpenPlacementSpecWF`（`:2455-2494`）は既に `weakFairness (wlWriteStep cfg) tr`（`:2422, :2449, :2467, :2482`）・`weakFairness (plWriteStep cfg) tr`（`:2434, :2452, :2470, :2494`）を持つため、弱公平性条項の新設は不要であり既存定義を維持・利用する。
     - **削除**：`unitPlacementEvictDevices`（`:1802-1805`）。
   - **F2 退避再配置と忠実 `.apply` モデル（決定 1）に伴う変更・追加**：
     - **変更**：`plPlan`（`:1162-1240`）の退避非デバイス分岐から旧 `else if !cur.devices.isEmpty` の 2 段 `Prune` 迂回（`:1191-1197`）を除き、健全ノード選択時に `kind := .applyExact` を発行するよう改める。
     - **変更**：`applyPlacementAction`（`:1525-1562`）において、`.apply` を丸ごと置換から未宣言葉保持マージ `mergePlacementApply` へ改め（[[0013]] `apply_never_deletes_leaves` に忠実）、`.applyExact` 分岐を `cfg.applyExactPlan` のコミットとして追加し（既存の `plWriteStep` `:2141-2180` と `weakFairness (plWriteStep cfg) tr` がそのまま `.applyExact` に適用される）、`.prune` を削除限定の `prunePlacement` へ改める。
     - **追加**：`mergePlacementApply`・`prunePlacement`。
   - あわせて Go 側のモデルストア `rankModelStore.applyPlacementSpecOp`（`core/controller/spec_rank_test.go:458-536`）も、`.apply` を未宣言葉保持マージ、`.applyExact` を `PlanApplyExactDocument` 準拠、`.prune` を削除限定へ忠実化する。
4. **影響を受ける保護定理の再集計（`spec/Nayutar/Statements/Esr.lean`、`grep -n -F "theorem" spec/Nayutar/Statements/Esr.lean` 全 19 定理の根拠付き全数検査 → 影響 15/19 定理のまま不変、すべてユーザー適用対象）**：
   - `ClusterConfig`（`:1300-1305`）への `valid`・3 状態述語・仮定 H6/H7 の追加、`WorkloadRely`/`PlacementRely`（`:2308-2329`）へのステップ単位 rely `otherStepFramesWriter` の追加、および `UnitItem`（`:652-659`）への `own` 追加は、純粋時相核 4 定理を除く全 15 非時相定理の型シグネチャまたは参照定義へ直接伝播する（純粋時相核 4 定理は `ClusterConfig` も `Esr` 状態も rely も一切参照しないため引き続き非影響）。したがって影響件数は **15/19 定理のまま変わらない**：
     - **影響を受ける 15 保護定理（全非時相定理）**：
       1. `workload_guarantee`（`:36`：`ClusterConfig`・`Init`/`Next` → `applyWorkloadAction`/`applyPlacementAction`/`plPlan`・`WorkloadGuarantee` → `workloadMatched`）
       2. `workload_core_esr`（`:42`：`ClusterConfig`・`OpenWorkloadSpec` → `applyWorkloadAction`・`WorkloadRely`［(i)–(iv) `otherStepFramesWriter` 含む］・`workloadMatched`）
       3. `placement_guarantee`（`:49`：`ClusterConfig`・`Init`/`Next` → `applyWorkloadAction`/`applyPlacementAction`/`plPlan`・`PlacementGuarantee`）
       4. `placement_core_esr`（`:55`：`ClusterConfig`・`OpenPlacementSpec` → `plPlan`/`applyPlacementAction`・`PlacementRely`［(i)–(iv) `otherStepFramesWriter` 含む］ → `workloadMatched`・`placementMatched`）
       5. `two_layer_composed_core_esr`（`:65`：`ClusterConfig`・`Spec`・`WorkloadGuarantee`・`PlacementGuarantee`・`workloadMatched`・`placementMatched`）
       6. `spec_is_realizable`（`:80`：`ClusterConfig`・`Spec` → `Init`/`Next`）
       7. `spec_iff_specWF`（`:98`：`ClusterConfig`・`Spec`/`SpecWF` → `Next`）
       8. `open_workload_spec_iff`（`:102`：`ClusterConfig`・`UnitItem`・`OpenWorkloadSpec`/`OpenWorkloadSpecWF` → `applyWorkloadAction`）
       9. `open_placement_spec_iff`（`:106`：`ClusterConfig`・`UnitItem`・`OpenPlacementSpec`/`OpenPlacementSpecWF` → `plPlan`/`applyPlacementAction`）
       10. `spec_machine_closed`（`:110`：`ClusterConfig`・`Init`/`Next`/`Spec`）
       11. `open_workload_spec_machine_closed`（`:117`：`ClusterConfig`・`UnitItem`・`OpenWorkloadNext` → `applyWorkloadAction`・`workloadRelyStep`/`WorkloadRely`［`otherStepFramesWriter` 含む］）
       12. `open_placement_spec_machine_closed`（`:128`：`ClusterConfig`・`UnitItem`・`OpenPlacementNext` → `plPlan`/`applyPlacementAction`・`placementRelyStep` → `workloadMatched`・`PlacementRely`［`otherStepFramesWriter` 含む］）
       13. `esr_spec_witness`（`:139`：具体的 `cfg.complete`・スコープ限定計画［H2–H7 充足、スコープ外と他アクタ所有権を保持］・ステップ単位 rely (iv) `otherStepFramesWriter` を満たし少なくとも 1 回のコミット済みコントローラ `.applyExact` で `concreteMatched` へ到達するトレースによる非空性証人・`Spec`・`workloadMatched`・`placementMatched`）
       14. `reconcile_workload_in_scope`（`:153`：`ClusterConfig`・`ClusterState`/`UnitItem` を含む `StoreWellFormed`）
       15. `reconcile_placement_in_scope`（`:161`：`ClusterConfig`・`UnitItem`・`StoreWellFormed`・`reconcilePlacement` → `plPlan`）
     - **影響を受けない 4 保護定理（純粋時相核のみ）**：`temporal_wf1`（`:9`）・`temporal_leadsTo_nat_rank`（`:18`）・`temporal_core_composition`（`:24`）・`temporal_machine_closure`（`:84`）。
   - `spec/AGENTS.md` の規則どおり、`lake comparator` は import 先定義の差を検出しないため、本 ADR による `spec/Nayutar/Esr.lean`（および `esr_spec_witness` の非空性更新）の変更は保護定理の主張変更と同等に扱い、ユーザーの明示的なレビューとリポジトリ外パッチ適用を必須とする。追従する証明は `spec/Nayutar/Proofs/Esr/{Base,Guarantee,ClosedConvergence,OpenConvergence}.lean` 側で更新する（他アクタ不変補題および `temporal_leadsTo_nat_rank` の `n = 0`・`n > 0` 証明を含む）。

### 4. オラクルと検証ゲート

実装完了を宣言するには、次のオラクルをすべて通過させる。

1. **実 `Objects` および `PlanApplyExactDocument` 上の恒久回帰試験（インメモリおよび `-tags etcd`）**：
   - **F1**：他アクタが `spec/devices/gpu0/{class,container}` を所有し `workload` が `spec/devices/gpu0/count = 2` を所有する `unit` に対し、`ExecuteWorkloadReconcile`（`ApplyExact`）で `gpu0` を退役させたとき、文書版が進み `completeCandidate` が `count = 1` を `.defaulted` として再実体化しつつ、自然数意味論的 `WorkloadSpecRank` が `1 → 0` へ厳密減少し、続く再調整パスが完全 no-op になること。
   - **旧構文的 rank を破綻させた全反例ケースおよび W3/W13 の恒久回帰試験（V5；「検討した代替案」にインライン仕様を記載）**：
     - (a) 反例 1A（任意レコード `spec/opts` の `a = 1` 他アクタ・`b = 99` 自アクタの退役）、入れ子サブレコードの退役、および `.decimal`/`.quantity` 既定値（例：`1.0` 対 `1`）の正準一致で自然数意味論的 rank が厳密減少すること。
     - (b) ガード付き既定値分類を破った合法 `variant` 弁別子切替 2 ケース（`variant "a"` 既定値 `opt = 10` または `y1 = 10, y2 = 20` から `variant "b"` 既定値なし任意スカラーへの切替で他アクタ所有葉が存続）で自然数意味論的 rank が `1 → 0` へ厳密減少すること。
     - (c) ガードなし既定値分類を破ったクロスバリアント異既定値スキーマ（`spec/cfg`、`variant "a"` `opt = 10` 対 `variant "b"` `opt = 20`、`mode = .a` 下の自アクタ `opt = 20` 退役）が `CompileKindSchema` で制限なく受理され、自然数意味論的 rank が `1 → 0` へ厳密減少すること。
     - (d) `own/` のみ書き込みの 4 経路すべて（既定値一致 `.created` 退役、`Defaulted → Owned(Created)`、`AdoptModified`、`Unmanage`）で、1 回目の `ApplyExact` が `ownRev` を進めると同時に自然数意味論的 rank を `1 → 0` へ厳密減少させ、2 回目が完全 no-op になること。
     - (e) R3 空リスト葉（`command = []`・`args = []`・`mounts/*/options = []`）の退役で `o/` が変化して `objRev` が進み、自然数意味論的 rank が `1 → 0` へ厳密減少すること。
     - (f) K603 2 手収束（ケース `c2`：不在の退役 `OriginModified` 葉との重複、およびケース `d3`：バリアント切替＋K603＋入れ子既定値）で `k(x) = 2` となり、Pass 1 コミットで `k: 2 → 1`、Pass 2 コミットで `k: 1 → 0` と各手で厳密減少すること（CAS 入力なし・`meta/revision` と `meta/generation` 除外により 2 手目の反復が失敗しないことも検証）。
     - (g) **rr6-e 列（ケース `c1`：`Adopt` 不要の未所有同値採用 → 構造変更 K603 → K202 → 外部移行後収束）の恒久回帰試験**：アクタ B が `spec/dyn/leaf = "x"` を書き込み `Release` して未所有葉を残し、アクタ A が `"x"` を `ApplyExact`（`ClassDeclaredAdoptModified` で `OriginModified` 化）したのち構造変更宣言を反復適用する列をリポジトリ内の恒久回帰試験として固定する。試験は (1) 事前状態 `x0` で全域 rank **`k(x0) = 1`** となり、Pass 1 が `K603` を返して `own/` を `StateUnowned` 化しつつ `o/` の値を残す状態 `x1` へコミットし、**`k: 1 → 0` と厳密に 1 減少する**こと（`RankMonitor` を免除なしで通過）、(2) 状態 `x1`（および以降の反復）が **`k(x1) = 0` のブロック状態（`planR(x1) = blocked(K202)`、書き込みなし・`concreteMatched` 偽）** となり、コントローラ外殻が [[0051]] 決定 3 の fail-closed として再試行せず扱うこと、(3) 外部の信頼された手順で衝突値を移行または除去する rely ステップ（C3 rely (ii)）の後、次の `ApplyExact` が同値採用または設定により `k → 0`・`concreteMatched`（完全 no-op）へ収束することを検証する（既存の `core/resource/ownership/ownership_test.go:499-519` は Pass 1 のみの検証であるため、Pass 1 の `k: 1 → 0`・Pass 2 の `K202` ブロック（`k = 0`）・外部移行後収束までを一貫検証する）。
   - **F2・反例 2・配置 `Apply`/`Prune` 1 手減少**：(a) 退避対象ノード上で陳腐化した `spec/placement/forTopology` のみ（または `devices` と `forTopology` の双方）を持つ非デバイス `unit` に対し、`ExecutePlacementReconcile` が `ActionApplyExact` を 1 回発行し、新ノードへ `epoch + 1` で再配置しつつコントローラ所有の `forTopology`・`devices` を原子的に消去し、`work.ToNodeUnitWithDevices` が `ErrStaleDeviceAllocation` なしで受理し、自然数 `PlacementSpecMeasure` が `1 → 0` へ厳密減少すること、(b) 他アクタが `spec/placement/forTopology/t0/*` を所有する状態での退避 `ApplyExact` でも `PlacementSpecMeasure` が厳密減少すること（同時に他アクタ所有 `forTopology` が残存した新ノードでは `work.ToNodeUnitWithDevices` が `ErrStaleDeviceAllocation` で fail-closed 拒否することを確認）、(c) 初回配置 `ActionApply`・全消去 `ActionPrune`・孤立＋陳腐化トポロジ同時掃除の `ActionPrune` がいずれも `1 → 0` で厳密減少すること。
2. **H2・H3・H5・H6・H7 および作成補題のランダム性質試験（`core/resource`・`core/controller`）**：
   - 多様な LKAL v0.3 スキーマ（`variant` 既定値・入れ子レコード・空リスト）、ランダムな初期 `(o/, own/)`、他アクタ所有葉、K603 重複（混在バリアント中間文書および `c1` 型ブロック遷移を含む）を生成し、`PlanApplyExactDocument`（および参照検査ラッパ `planR`）について次を検証する：
     - **H2（全域 `k ≤ 2` 仮定）**：任意の事前状態 `x` に対して `planR` を fuel 3（最大 3 回）反復し、2 回の `ok` ステップ以内に不動点（`planR(y) = ok(y)`）またはブロック状態（`planR(y) = blocked(...)`）へ到達すること（全域で `k(x) ≤ 2`）、およびすべての `ok` 非不動点ステップ `planR(x) = ok(y) ≠ ok(x)` で `k(y) = k(x) - 1 < k(x)` が成り立つこと。
     - **H3（接続仮定）**：`planR(x) = ok(x)` である状態について `concreteMatched(complete, desired, x)`（`complete(desired)` の全宣言葉が `o/` に一致値で存在し、宣言外の自アクタ所有葉が `own/`・`o/` に残存しないこと；`planR` を参照しない）が成り立つこと。
     - **H5（単一状態 rely 述語 → 非ブロック）**：3 つの名前付き状態述語 `noForeignInScope x ∧ noConflictingUnowned cfg desired x ∧ refsValid x`（いずれも `planR`・`k` 非参照）および `cfg.valid desired` を満たす状態 `x` を生成し、`planR(x)` が `blocked` を返さない（`∃ y, planR(x) = ok y`）こと。
     - **H6（フレーム）**：`planR(x) = ok(y)` を満たす任意の状態に対し、自書き手スコープ外の `o/` 葉および他アクタの `own/` エントリが `x` と完全に一致すること。
     - **H7（局所性）**：`planR` が外部参照に依存するのは **`refsValid x` の真偽値のみ** であること——すなわち、`ok`/`blocked` の別は `refsValid x` に従い、`ok` 時の出力 `(nextDoc, nextOwn)` は参照先オブジェクトの内容に依存しないこと（`Objects.checkRefs` `core/resource/objects.go:428-515`［`:1489` 呼出］・`readTargets` `:395-425`・`decodeStored` `:413`［失敗時は `:507-513` で `ErrInternal`］・`extractLabels` `:365-393`・`refs.Request.TargetLabels` `core/resource/refs/refs.go:560-568`・Cedar 認可 `core/resource/refcedar/refcedar.go:281-290`・既承認 [[0026]] 決定 5 が参照先の `spec`/`status` を読まず `next`/`nextOwn` を変更しない事実に整合）——を検証する。具体的には、(a) 自書き手スコープ内 `o/` 葉と自書き手 `own/` エントリを固定し、スコープ外 `o/` 葉・他アクタのスコープ外 `own/` エントリ、および `refsValid` が真のまま保たれる範囲で参照先オブジェクトの内容（`spec`・`status`・Cedar 認可を保つ `meta/labels`）をランダム摂動しても、`planR` の結果（`ok(nextDoc, nextOwn)` および `k`）が完全に一致すること、かつ (b) 参照先を削除・復号不能化または認可を崩す `meta/labels` へ変更して `refsValid` を偽へ反転させたとき、`planR` が `blocked` へ反転することを検証する。
     - **作成補題（W5）**：`applyCreate`（`core/resource/objects.go:1354-1383`）が生成する `(o/ spec, own/)`（`UID`/乱数除外）が、空状態 `(empty o/, empty own/)` に対する `PlanApplyExactDocument` の結果と一致し、`k(absent) = 1 + k(created)` が作成コミットで厳密に `1` 減少すること。
3. **`clustersim` `RankMonitor` 試験（`core/sim/clustersim`）**：
   - `RankMonitor`（`core/sim/clustersim/ctrl_gates.go:448-513`）の監視測度を `(o/, own/)` 上の全域自然数意味論的 rank（`WorkloadSpecRank ∈ ℕ`・`PlacementSpecMeasure ∈ ℕ`）へ更新する。
   - **監視スコープの明示（全事前状態・書き手ごとの自己 rank 監視）**：`RankMonitor` は `switch obs.Role`（`core/sim/clustersim/ctrl_gates.go:448-513`）により、**各書き手をその書き手自身の rank に対してのみ検査する**（`RoleWorkload` は `WorkloadSpecRank` のみ、`RolePlacement` は `PlacementSpecMeasure` のみ）。たとえば `workload` コントローラが新規未配置 `unit` を作成して `PlacementSpecMeasure` を増加させる書き込みは配置コントローラにとっての外部（rely）ステップであり、他アクタの外部書き込みと同様に配置側の減少検査対象外とする。既存の `extAtWrite` フィルタおよび陳腐化入力（`liveWl`・`liveNodes`）除外フィルタ（`core/sim/clustersim/ctrl_gates.go:453-470, 483, 492-501`）を通過した書き込みコントローラ自身の新鮮入力 spec 書き込みについて、**全事前状態（ブロック状態 `x1` へ遷移するケース `c1` の Pass 1 を含む）に対し、`obs.RevAfter > obs.RevBefore` を満たす `o/` 変更および `own/` のみ変更の双方**で当該コントローラ自身の全域自然数 rank の厳密減少を**無例外**で検査する。
   - F1・F2（1 手 `ApplyExact` 退避）・`own/` のみ 4 経路・R3 空リスト退役・ケース `c1` Pass 1・既存の `TestRankMonitorPlacementSpecMeasureTwoStepEviction`（`core/sim/clustersim/apply_exact_clustersim_test.go:222`）を回復フェーズ監視下で実行し、違反 0 件・静止収束・範囲外試行 0 件を確認する。
4. **DRT スイート（`core/drt/ownership_drt_test.go` および `core/drt/esr_drt_test.go`）**：
   - `ownership` DRT：純粋 `PlanApplyExact` の冪等性・K603 2 手収束を Go–Lean で対照する。加えて、現行の DRT ジェネレータ（`core/drt/ownership_drt_test.go:428` の `genOwnershipBucketCase` における `planApply/ok` バケット `:566-570` および `planApplyExact/ok` バケット `:852-861`）は不在（`ObsAbsent`）の `spec/legacy` に対する K603 のみを生成しているため、**`o/` に実在する `ObsLeaf` に対する K603 ケース**を両バケット（`planApply/ok`・`planApplyExact/ok`）のジェネレータに追加し、Pass 1 の `StateUnowned` 化・`o/` 値保持および Pass 2 の `K202` ブロックについて Go–Lean 一致を固定する義務を課す。
   - `esr` DRT：(1) 退避 `ApplyExact`・`planR`・全域自然数 `WorkloadSpecRank` / `PlacementSpecMeasure` の Go–Lean 一致、(2) **H2**（任意の事前状態での 2 `ok` ステップ以内の不動点またはブロック到達、`k(x) ≤ 2`）、(3) **H3**（`planR(x) = ok(x) → concreteMatched(complete, desired, x)`）、(4) **H5**（3 つの状態述語 `noForeignInScope ∧ noConflictingUnowned ∧ refsValid` と `cfg.valid desired` を満たす状態を生成した上での非ブロック性）、(5) **H6（フレーム）**（スコープ外 `o/` 葉・他アクタ `own/` エントリ不変）、および (6) **H7（局所性）**（スコープ外 `o/` 葉・他アクタ所有摂動に加え、`refsValid` が真のまま保たれる範囲で参照先オブジェクトの内容［`spec`・`status`・認可を維持する `meta/labels`］を変化させて `planR` の結果が不変であることを表明し、あわせて参照先を変化させて `refsValid` を反転させたときに `planR` が `blocked` へ反転することを表明）の 6 義務を Go 上で機械検査し、`esrKnownModelDivergences` を 0 件に保つ。
5. **変異コントロール（mutation controls）**：
   - 変異 M1：`ReconcilePlacement` の退避再配置を `ActionApply` へ戻すと、F2 実 `Objects` 試験・`ToNodeUnitWithDevices` 検査・忠実化 `rankModelStore` 試験・`clustersim` `RankMonitor`・Lean 証明が即座に赤になること。
   - 変異 M2：`PlanApplyExactDocument` から `ks.completeCandidate`・`MarkCompletedDefaults`・[[0123]] 空レコード除去のいずれかを外すと、F1・反例 1A・クロスバリアント既定値回帰試験および `esr` DRT が即座に赤になること。
   - 変異 M3：意味論的 rank の状態 `x` から `own/` を除外すると、`own/` のみ 4 経路の回帰試験および `clustersim` `RankMonitor`（新鮮入力コントローラ書込かつ `obs.RevAfter > obs.RevBefore` 厳密減少表明）が即座に赤になること。
   - 変異 M4：Pass 1 の `ActionUnmanage` を無効化して K603 を永続化させる、または `desired` へ `meta/revision`/`meta/generation` を混入させると、H2 性質試験および `ownership`/`esr` DRT が即座に赤になること。
   - 変異 M5：`planR` を恒等写像または定数 `blocked`（`fun _ => blocked`）へ差し替える、あるいはスコープ外葉を変更・参照するように改変すると、H3・H5・H6・H7 性質試験および `esr` DRT が即座に赤になり、Lean 側でも `esr_spec_witness` のスコープ限定計画・コミット済み `.applyExact` トレースと H4（`cfg.complete` のみ参照する `concreteMatched`）・H5–H7 により自明化・ピンポンを許さないこと。
6. **ユーザーパッチ適用後の Lean 検証ゲート**：
   - `(cd spec && lake build)`、`cmd/check-protected-theorems`、`(cd spec && lake comparator)`、`scripts/tests/test-comparator-rejections.sh`、および `go test -tags drt ./core/drt -run 'Test(Ownership|Esr)'`（ローカルに `lake`・`bwrap` が無い場合は CI の `lean.yml`・`drt.yml` まで未検証と明記）。

### 5. 既存 ADR との条項単位の関係

既承認 ADR の既存本文は編集せず、次の条項関係を明示する。

- **[[0094]] 決定 2・決定 3.1・決定 6**：
  - **維持**：`Objects.ApplyExact` の契約、および他アクタ葉混在時に [[0054]] の前提を弱めず厳密減少を保つ方針。
  - **改定（置換）**：決定 2・6 の「`ReconcilePlacement` の `ActionApply` / `ActionPrune` は変更しない」を改め、退避再配置で `ActionApplyExact` を用いるよう拡張する。決定 3.1 の構文的 `leafDiffCount` および 2 倍係数を、`PlanApplyExactDocument` に基づく自然数意味論的 rank `k ∈ ℕ`（葉距離 `d` は診断専用）へ置き換える。
- **[[0095]] 決定 3.3・決定 3.4**（維持）：`variant` 内 `default` 宣言を含む LKAL 0.3 スキーマの無制限受理と既定値補完契約をそのまま維持する。意味論的 rank はスキーマへ一切の追加制限を課さない。
- **[[0123]] 決定 2・決定 3**（連携）：`PlanApplyExactDocument` は [[0123]] の非活性未所有空レコード除去を `stripDefaultedFn` 段階に含めて実行する。なお、旧構文的 rank のガードなし分類のためだけに存在した「1 パスパターン 1 既定値」スキーマ規則は不要となり、[[0123]] 側でも撤廃される。
- **[[0096]] 決定 1・決定 4・決定 6**：
  - **維持**：`spec/devices`・`spec/deviceTopology`・`spec/placement/{devices,forTopology}` のスキーマ構造、および `ToNodeUnitWithDevices`（`core/work/bridge.go:361-363`）の `ErrStaleDeviceAllocation` による fail-closed 防御。
  - **拡張**：退避再配置時にコントローラ所有の `spec/placement/forTopology` を `ApplyExact` で原子的に退役させ、通常運用経路で陳腐化トポロジが `ToNodeUnitWithDevices` へ到達する経路を塞ぐ。
- **[[0103]] 決定 1・決定 2・決定 3**：
  - **維持**：配置 spec 測度を Go・`clustersim`・`esr` DRT・Lean モデルで一貫維持する原則。
  - **改定（置換）**：決定 1・2 の `unitPlacementEvictDevices` による測度定義を、決定 2.2 の全域自然数 `PlacementSpecMeasure ∈ ℕ`（残余 `Apply`/`Prune` 決定回数および `ApplyExact` 時の `k` の和；決定 2.2 の前提下で単一 unit あたり **`≤ 1`**）へ置き換える。全域 rank では **`k(x) = 0 ⇔ planR(x) = ok(x) ∨ planR(x) = blocked(...)`** であり、`placementMatched` への到達は `cfg.complete` のみを参照する具体的述語 `concreteMatched`（H3・H4）・単一状態 H5・フレーム/局所性 H6/H7 および 3 状態述語（`noForeignInScope`・`noConflictingUnowned`・`refsValid`）の `eventually (always (liftState P))` とステップ単位 rely (iv) `eventually (always (liftAction otherStepFramesWriter))` の拡張 C3 rely を介して定める。
- **[[0104]] 決定 1・決定 3**：
  - **維持・前倒し実現**：`controller:unit-placement` 単一 `ActorID` による `spec/placement/**` 専有（決定 1）とノード移動時の `Objects.ApplyExact`（決定 3）を維持し、G0 の `ReconcilePlacement` 退避再配置へ適用する。
- **[[0054]] 決定 1・決定 2**（既承認 [[0106]] 決定 2 に対する条項改定は決定 6.1・6.2 で確定）：
  - **維持**：主契約（「外から書かれる入力が現在と内容で一致するかぎり、成功した spec 書き込みが spec rank を増やさず、ストアを変える書き込みは spec rank を厳密に減らす」）と status の契約外境界。
  - **改定（置換）**：`placement` 核の spec 書き込み範囲を `Apply`・`ApplyExact`・`Prune` へ拡張し、両核の厳密減少論法を `PlanApplyExactDocument`（および参照検査失敗を畳み込んだラッパ `planR`）に基づく**全域**自然数意味論的 rank `k ∈ ℕ`（配置側は前提下で `k ≤ 1` かつ `Apply`/`Prune` 残余決定回数と合算、全事前状態上のサーバ・スナップショット補題によりストア変更 `ApplyExact` で `k` が 1 減少、仮定 H2 により全域で `k ≤ 2`、ブロック状態は `k = 0` で書き込みなし）へ置換する。`own/` のみ書き込みに対する有界免除は不要であり設けない。
- **[[0066]] 決定 1・決定 2・決定 7**（既承認 [[0106]] 決定 3 に対する条項改定は決定 6.3〜6.5 で確定）：
  - **改定（置換）**：決定 1 の rank 式を全域自然数意味論的 rank（`WorkloadSpecRank ∈ ℕ`・`PlacementSpecMeasure ∈ ℕ`、`d` は診断専用）へ置き換え、決定 2 の `RankMonitor` は `switch obs.Role`（`core/sim/clustersim/ctrl_gates.go:448-513`）により**各書き手をその書き手自身の rank に対してのみ検査**し、既存の `extAtWrite` および陳腐化入力フィルタ（`:453-470, 483, 492-501`）を維持したうえで、**全事前状態（ケース `c1` の Pass 1 を含む）における書き込みコントローラ自身の新鮮入力 spec 書き込みのうち `obs.RevAfter > obs.RevBefore` となるすべて（`own/` のみ書き込みを含む）**に対して厳密減少を検査する（他コントローラ・外部書き込みは rely ステップ）。これにより決定 7（監視非弱化原則）は一切の免除なしで真に満たされる。
- **[[0013]] 決定 4・[[0030]] 決定 2・[[0094]] 決定 1.3**（維持）：`Origin = .created` のみに自動削除権を認め `.modified` 葉を削除しない原則および K603 → K202 の kisage 設計（kisage `docs/ADR/0003:104`）をそのまま維持し、所有権計画の意味論は変更しない。
- **[[0051]] 決定 3・決定 4・決定 5・決定 6** および **[[0112]] 決定 4.3**：
  - **[[0051]] 決定 3・決定 4（維持）**：`K202` の fail-closed 分類（決定 3）および fail-closed 誤りの非再投入・既存失敗理由記録・定期再同期（決定 4）をそのまま維持し、K603 → K202 の外部データ・ブロックに対して新規の status 条件型は設けない。
  - **[[0051]] 決定 5（維持）**：`UnitPlacementControllerScope` は既に `VerbApplyExact` を保持しており、`ScopesDisjoint` は不変である。
  - **[[0051]] 決定 6（進捗仮定・保証義務の補足追加）**：決定 2.4・2.5 の拡張 C3 rely（`planR`/`k` 非参照の 3 状態述語 `noForeignInScope`・`noConflictingUnowned`・`refsValid`［ケース `c1` 残存値の外部信頼手順による移行・除去を含む］に対する `eventually (always (liftState P))`、および他アクタステップ限定のステップ単位 rely (iv) `eventually (always (liftAction otherStepFramesWriter))`［[[0030]]・[[0052]] の全書込入口 `K201` 所有権契約、`Esr.lean:2291-2304` のピア保証、および窓中非削除により支持］）を進捗仮定として並記し、あわせて決定 2.4 の所望文書妥当性保証義務 `cfg.valid desired`（状態 rely＋`cfg.valid desired`＋単一状態 H5 から「最終的に非ブロック」を導出）を記録する。
  - **[[0112]] 決定 4.3（強制手段・`depends-on`）**：上記 C3 rely を `lk-gate` サーバ側で強制する非コントローラ書込禁止規則および `BreakGlassWrite` 例外、ならびに提案中の `?dryRun=true` による `PlanApplyExactDocument` 共有。
- **[[0102]] 決定 1〜4**（維持）：`TemplateEquivalent` の既定値補完済み文書前提・`eff*` 凍結・`CheckUnitTemplateCompleted` ガード・`ScanStoredSpecs` は変更しない。

### 6. 既承認 [[0106]] 決定 2・決定 3（§2.1・§2.2・§3.1〜§3.3）の条項単位改定

[[0106]] は `accepted`（既承認・不変）であるため既存本文は一切編集せず、`depends-on: "0106"` を維持したまま、以下のとおり [[0106]] 決定 2（§2.1・§2.2）および決定 3（§3.1 の改定、ならびに [[0066]] 決定 2・決定 7 へ拡張する §3.2・§3.3 の新設相当）を条項単位で改定する。なお、以下の HEAD 時点の [[0106]] 引用文中の ADR リンク記法（`[[NNNN]]`）は DocDag 参照検査の誤検出を避けるため平文（`NNNN` または `ADR NNNN`）として表記しているが、それ以外の文面はすべて HEAD の逐語引用である。

1. **[[0106]] 決定 2 §2.1（`### 2. 0054 の部分改定（決定 1・2）` の `1. 決定 1（置換・一部維持）`）の条項改定（自然数意味論的 rank による `o/`・`own/` 一律厳密減少と免除撤廃）**
   - **HEAD 文面の引用**：
     - 置換：「`workload` 核（`ReconcileWorkload` および Lean の `reconcileWorkload`）が単調性契約の対象とする spec 書き込みの範囲を、`Apply`・`Prune`・`Delete` から **`Apply`（不在作成）・`ApplyExact`（既存収束）・`Delete`（余剰削除）**（`core/controller/workload.go:40-128`、`spec/Nayutar/Esr.lean:1147-1160`）へ置き換える。」
     - 維持：「主契約（「外から書かれる入力が現在と内容で一致するかぎり、成功した spec 書き込みが spec rank を増やさず、ストアを変える書き込みは spec rank を厳密に減らす」）、出力の 2 番目以降の操作への適用、`UpdateStatus`・`PatchStatus` を契約外に置く境界。`placement` 核の spec 書き込み範囲は本 ADR では 0054 のまま維持し、退避再配置への `ApplyExact` 展開は 0107 が改定する。」
   - **改定（置換・維持）**：
     - `workload` 核の spec 書き込み範囲（`Apply`・`ApplyExact`・`Delete`）は維持し、`placement` 核の spec 書き込み範囲は本 ADR 決定 1・決定 5 により `Apply`・`ApplyExact`・`Prune` へ拡張する。
     - 主契約における**「ストアを変える書き込みは spec rank を厳密に減らす」を全事前状態上で無例外維持する**。本 ADR の全域自然数意味論的 rank `k ∈ ℕ`（配置側は前提下で `k ≤ 1` かつ `Apply`/`Prune` 残余決定回数と合算）は状態 `x = (o/, own/)` としてオブジェクト文書本体（`o/`）と所有権記録（`own/`）の双方を含み、ブロック状態にも `k = 0` を与える全域関数であるため、**新鮮入力のコントローラが行う `o/` 変更 `ApplyExact` も `own/` のみ変更 `ApplyExact` も（ブロック状態 `x1` へ遷移するケース `c1` の Pass 1 を含め）、ストアリビジョンを進める（`obs.RevAfter > obs.RevBefore`）すべての書き込みが `k` を 1 減らして自然数 rank を厳密減少させる**。よって `own/` のみ書き込みに対する有界免除もブロック遷移への免除も不要であり設けない（出力の 2 番目以降の操作への適用および `UpdateStatus`・`PatchStatus` を契約外に置く境界も維持する）。
2. **[[0106]] 決定 2 §2.2（`### 2. 0054 の部分改定（決定 1・2）` の `2. 決定 2（置換・一部維持）`）の条項改定（自然数意味論的 rank・サーバ・スナップショット補題・C5 現行欠陥限定・R3 内在化）**
   - **HEAD 文面の引用**：
     - 置換第 2 箇条：「存続コンテナ配下に他アクタ所有葉が混在する既存 `unit` であっても、他アクタ所有葉を保持しつつ宣言葉の更新または自己 `.created` 退役葉の削除を行って `o/` を変える任意の `ApplyExact` 書き込みは（既定値再実体化を伴う 0107 F1 を除く）、`leafDiffCount` を少なくとも 1 減らして `WorkloadSpecRank` を少なくとも 2 厳密減少させる。続く再調整パスでは `!envChanged && !ownChanged` の無変化（no-op）となりストアを変更しないため契約に反しない（なお、存続する他アクタ所有レコード配下で値が既にスキーマ既定値と一致する自己 `.created` 葉を退役させる場合は、`!envChanged && !ownChanged` に達する前に `/own/` のみを更新する `Txn`（`!envChanged && ownChanged`、`o/` 不変；`RankMonitor` の境界は 0107 で固定）が 1 回実行される）。」
     - 維持末尾：「なお、退役葉削除後にスキーマ既定値が再実体化される葉（`spec/devices/*/count` 等）における `leafDiffCount` の厳密減少補正は 0107 が定める。」
   - **改定（置換・拡張）**：
     - **全域自然数意味論的 rank `k ∈ ℕ` と全事前状態上のサーバ・スナップショット補題への置換**：HEAD の構文的 `leafDiffCount`・2 倍係数・`own/` のみ書き込みの括弧書き別扱いを廃止し、本 ADR 決定 2.1〜2.5 の `PlanApplyExactDocument`（CAS 入力なし、`desired` から `meta/revision`・`meta/generation` 除外；参照検査失敗を畳み込んだラッパ `planR`）に基づく全域自然数意味論的 rank `k ∈ ℕ`（Lean では H2 で正当化した fuel 3 構造的再帰；葉距離 `d` は診断専用）および全事前状態に対するサーバ・スナップショット厳密減少補題（`core/resource/objects.go:1300, 1435, 1514-1516, 1523`、および追加参照先のみに `ModRev` 比較ガードを付与し `own/` のみ書き込みでは参照を追加しない `core/resource/refs/refs.go:342, 382-393`・`core/resource/objects.go:536-542`）へ置換する。固定所望入力下でコミットされた任意のストア変更 `ApplyExact`（全事前状態；`o/` 変更および `own/` のみ変更の 4 経路、ならびに `k(x0) = 1 → k(x1) = 0` となるケース `c1` の Pass 1 を含む）は、コントローラの観測状態にかかわらずコミット時点のサーバ状態 `s_commit` を正確に `planR(s_commit)` へ遷移させて `k` を正確に 1 減らす（仮定 H2 により全域で `k ≤ 2`、配置側は前提下で `k ≤ 1`、作成は作成補題により `1 + k(created) → k(created)`、配置 `Apply`/`Prune` は残余決定回数測度により `1 → 0`）。全域化により `k(x) = 0 ⇔ planR(x) = ok(x) ∨ planR(x) = blocked(...)` となるが、不動点（完全 no-op）とブロック状態（書き込みなし・非 `concreteMatched`）は計画結果と具体的述語 `concreteMatched`（`cfg.complete` のみ参照）で区別される。ブロック状態（ケース `c1` の `x1` における `K202` を含む）からの脱出は rely ステップによってのみ起こり、3 つの名前付き状態述語（`noForeignInScope`・`noConflictingUnowned`・`refsValid`）の `eventually (always (liftState P))` と所望文書妥当性保証義務 `cfg.valid desired`＋単一状態 H5 から「最終的に非ブロック」が導出される。`own/` のみ書き込みの有界免除は不要である。
     - **空リスト `[]` と不在の区別（R3・内在化）**：`PlanApplyExactDocument` は生の `o/` 文書（`lkal.Record`）と `own/` 記録を直接計画するため、`command`・`args`・`mounts/*/options` 等の空リスト葉（`[]`）とフィールド不在の区別は意味論的 rank に**内在的に備わる**。空リスト葉を退役させる書き込みは `o/` を変えて `k` を 1 厳密減少させる（KRM では `[]` が正当であり `core/k8smap`［[[0040]]・[[0047]]］へ波及するため、スキーマ側への `min-items = 1` 導入は採らない）。
     - **現行コードに対する C5 限定の保持**：本 ADR の意味論的 rank 実装前の現行コードにおける構文的 `WorkloadSpecRank` には、2 件の欠陥——(a) スキーマ既定値が再実体化される場合（本 ADR F1：`objRev` 進行に対し `rank 6 → 6`）および (b) 空リスト `[]` の退役（`core/controller/rank.go:224-229` 等が `nil` と `[]` を同一視）——が存在することを明示的限定（C5）として記録する。本 ADR の実装により、両欠陥とも自然数意味論的 rank によって解消される。
     - **維持**：[[0054]] へ「親所有部分木に他アクタ所有葉が無い」という弱化条件を追加しない原則（[[0066]] 決定 7）、前半の非増加前提・後半の版非再利用および `CreateOnly` 前提・入力文書の既定値補完済み前提（[[0102]]）はすべて維持する。
3. **[[0106]] 決定 3 §3.1（`### 3. 0066 の部分改定（決定 1）` の `1. 決定 1（置換・一部維持）`）の条項改定（自然数意味論的 rank `k ∈ ℕ` への置換）**
   - **HEAD 文面の引用**：
     - 見出し：「`### 3. 0066 の部分改定（決定 1）`」
     - 維持：「入力はストアの現在状態と凍結所望状態から取りコントローラキャッシュを使わないこと、イベント列と `TraceHash` を乱さないこと、および決定 2〜7（監視窓・狭義減少表明・status 書き込みの扱い・Go/Lean DRT 対照・監視を黙って緩めない原則）。」
     - 後続改定との接続：「本式における `leafDiffCount` のスキーマ既定値認識への一般化（`spec/devices/*/count` 等の再実体化対応）および配置側測度 `PlacementSpecMeasure` の改定は 0107 が引き継ぐ。」
   - **改定（置換・調整）**：
     - `WorkloadSpecRank` の旧構文式 `2 * (absentDesiredCount + leafDiffCount + surplusCount)`（2 倍係数および `leafDiffCount`）と旧 `PlacementSpecMeasure` を廃し、本 ADR 決定 2.2 の **`PlanApplyExactDocument` に基づく自然数意味論的 rank（`WorkloadSpecRank ∈ ℕ`・`PlacementSpecMeasure ∈ ℕ`、葉距離 `d` は診断専用）** へ置き換える（`o/` と `own/` の双方を入力に含み、R3 の空リスト対不在区別を内在的に備える）。
     - 入力はストアの現在状態（`o/` と `own/`）と凍結所望状態から取りコントローラキャッシュを使わないこと、イベント列と `TraceHash` を乱さないこと、および [[0066]] 決定 3〜6 は無変更で維持し、[[0066]] 決定 2 および決定 7 の扱いを下記 6.4・6.5 に明示する。
4. **[[0106]] 決定 3 §3.2 新設相当（[[0066]] 決定 2 の改定：`RankMonitor` スコープ維持と `own/` を含む新鮮入力コントローラ書込の厳密減少監視）**
   - **HEAD 文面の引用**：HEAD の 0106 決定 3 には §3.2 が存在せず、§3.1 の維持文面「および決定 2〜7（監視窓・狭義減少表明・status 書き込みの扱い・Go/Lean DRT 対照・監視を黙って緩めない原則）」および §5「本 ADR で明示的に置換・拡張と定めなかった 0013・0051・0052・0054・0066 のすべての決定は、そのまま有効な規範として拘束力を維持する。」により、0066 決定 2 を無変更維持としていた。
   - **改定（置換・明確化）**：`clustersim` の `RankMonitor`（`core/sim/clustersim/ctrl_gates.go:448-513`）は **`switch obs.Role` により各書き手をその書き手自身の rank に対してのみ検査**し（`RoleWorkload` は `WorkloadSpecRank` のみ、`RolePlacement` は `PlacementSpecMeasure` のみ；`workload` による新規 `unit` 作成など他コントローラおよび外部アクタの書き込みは rely ステップ）、既存の `extAtWrite` フィルタおよび陳腐化 `liveWl`/`liveNodes` フィルタ（`:453-470, :483, :492-501`）をそのまま維持する。そのスコープ内で、グローバルストア版の進行 **`obs.RevAfter > obs.RevBefore`** を狭義減少判定のトリガとして維持し、監視対象を `(o/, own/)` 上の全域自然数意味論的 rank へ更新する。これにより、フィルタ通過後の**全事前状態（ブロック状態 `x1` へ遷移するケース `c1` の Pass 1 を含む）**において、`o/` 変更書き込みも `own/` のみ変更書き込みも、`obs.RevAfter > obs.RevBefore` を満たすすべてについて当該書き手自身の全域自然数 rank の厳密減少（`rankAfter < rankBefore`）を一律に検査する。`obs.StoreChanged` への絞り込みや `own/` 有界免除カウンタは設けない。
5. **[[0106]] 決定 3 §3.3 新設相当（[[0066]] 決定 7 監視非弱化原則の充足明示）**
   - **HEAD 文面の引用**：HEAD の 0106 決定 3 には §3.3 が存在せず、§3.1 の維持文面「および決定 2〜7（監視窓・狭義減少表明・status 書き込みの扱い・Go/Lean DRT 対照・監視を黙って緩めない原則）」および §5 により、0066 決定 7 を無変更維持としていた。
   - **改定（整合明示）**：[[0066]] 決定 7（「監視を黙って緩めない」原則）は、**一切の弱化・免除なしに真に満たされる**。rank `k` を全事前状態上の全域関数とすることで、`c1` の Pass 1（`k(x0) = 1 → k(x1) = 0`）を含めコントローラが発行するすべてのストア変更 spec 書き込みに rank が定まり、`RankMonitor` が既存の `extAtWrite`・陳腐化入力フィルタおよび書き手ごとの自己 rank 監視の範囲内で `obs.RevAfter > obs.RevBefore` となる全書き込みの厳密減少を無例外で要求し続けられるためである。
6. **[[0106]] 改定対象一覧表および未改定条項の拘束力**
   - [[0106]] `### 改定対象の一覧` における `0054 決定 1`・`0054 決定 2`・`0066 決定 1` の各行は、上記 6.1〜6.5 の改定内容（自然数意味論的 rank `k ∈ ℕ` とサーバ・スナップショット補題による `o/`・`own/` 一律厳密減少、免除撤廃、C5 現行欠陥限定、R3 内在化、および `RankMonitor` スコープ明示を含む `0066 決定 1・2・7` への対応）を反映した規範として読む。
   - [[0106]] 決定 1（[[0051]] 決定 1・2・3・5）、決定 2.3（[[0054]] 決定 3・4）、決定 4（[[0013]] 決定 4・ADR 0052 決定 1〜3）、および決定 5 の未改定部分はそのまま有効な規範として拘束力を維持する。

## 根拠（調査結果・出典）

1. **`PlanApplyExactDocument` 抽出元・CAS 除外（W3）・サーバ・スナップショット補題（W4）・作成経路（W5）の内部コード根拠**：
   - `core/resource/objects.go:1414-1542`（`Objects.applyExisting`）：`:1432` の `envelope.Update` 検証から `:1440-1499`（`ownership.PlanApplyExact`・`stripDefaultedFn`・`ks.completeCandidate`・`restoreSpecFieldOrder`・`envelope.Update`・`ks.validateSpec`・`ks.validateSpecSemantics`・`ownership.MarkCompletedDefaults`）までが、`o.checkRefs`（`:1489`）と `o.st.Txn`（`:1515-1529`）を除いてストア非依存の純粋文書計画として抽出可能である。さらに `o.checkRefs`（`:1489`）の失敗を `blocked` 結果へ畳み込んだ計画ラッパ `planR` により、`planR` がブロックの唯一の源泉となる。固定入力の不動点到達時は `:1500-1506` の `!envChanged && !ownChanged` で `Txn` を発行せず復帰する。
   - `core/resource/objects.go:365-393, 395-425, 428-515, 1489`、`core/resource/refs/refs.go:560-568`、`core/resource/refcedar/refcedar.go:281-290`（および既承認 [[0026]] 決定 5）：`Objects.checkRefs`（`:428-515`、`:1489` で呼出）は各参照先を `readTargets`（`:395-425`）で読み取り `decodeStored`（`:413`、失敗時は `:507-513` で `ErrInternal`）で復号し、`extractLabels`（`:365-393`）で抽出した `meta/labels` を `refs.Request.TargetLabels`（`refs.go:560-568`）として Cedar 認可（`refcedar.go:281-290`）へ渡すのみであり、参照先の `spec`・`status` を読まず、`next`/`nextOwn` も変更しない。これが `refsValid x` の強化定義および H7（`planR` の外部参照依存は `refsValid x` の真偽値のみであり、`ok` 出力は参照先内容に非依存）の直接的コード根拠である。
   - `core/resource/objects.go:1446-1449` および `core/resource/envelope/envelope.go:159-164, 350-366`：`PlanInput` に `CurrentOwnerRev`・`Expect`・`ExpectedOwnerRev` を残した場合や、`desired` に `meta/revision`・`meta/generation` を残した場合、`envelope.Update` が `spec` 変更時に `nextGen` を進め（`:159-164`）、次反復の `checkIdentityRevUIDGen`（`:350-366`）や所有権 CAS 検査が不一致で失敗する。ゆえに `PlanApplyExactDocument` は CAS 前提入力を一切とらず、`desired` から `meta/revision`・`meta/generation` を除外する（CAS 前提は `lk-gate` が呼出前に検証する）。
   - `core/resource/objects.go:1300, 1435, 1514-1516, 1523`、`core/resource/refs/refs.go:342, 382-393`、および `core/resource/objects.go:536-542`：`Objects.ApplyExact` は `:1300` で単一スナップショット `snapRev` の `old`/`oModRev` を読み、`:1435` で同一 `snapRev` の `oldOwn`/`ownModRev` を読み、`:1515-1516` で `key`（`ModRev == oModRev`）と `ownKey`（`ModRev == ownModRev`）の双方を CAS 条件に組んで `:1523` の `o.st.Txn` を発行する。さらに参照検査では `refs.Prepare`（`core/resource/refs/refs.go:342, 382-393`）が新たに追加された参照先オブジェクト（`addedObjs`）のみを `compare`（`delta.Compare`）へ積み、`buildWriteTxn`（`core/resource/objects.go:536-542`、`if writeObj` 配下）が各追加参照先へ `ModRev == info.modRev` の CAS 比較ガードを付与する（`own/` のみ書き込みでは `writeObj == false` かつ追加参照なし）。ゆえにすべての事前状態（ブロック状態へ遷移するケース `c1` の Pass 1 を含む）において、コミット結果はコントローラの事前観測ではなくコミット時点のサーバ状態に対する `planR(s_commit)` に厳密一致し、追加参照先も含めてスナップショット整合を保ったままライブサーバ状態上で全域 rank `k` が 1 減少する。
   - `core/resource/objects.go:1354-1383`（`Objects.applyCreate`）：不在オブジェクト作成は `ownership.Create` → `ks.completeCandidate` → `envelope.Create` → `validateMeta`/`validateSpec`/`validateSpecSemantics` → `ownership.MarkCompletedDefaults` で `(o/ spec, own/)` を構築し、空状態に対する `PlanApplyExactDocument` との一致（作成補題）を性質試験で検証する対象となる。
   - `core/resource/ownership/types.go:21, 30`、`core/resource/ownership/plan.go:214-230, 317-334, 351-377, 492-501, 800-809, 882-887, 1317-1322, 1342-1347`、`core/resource/ownership/ownership_test.go:499-519`、`core/drt/ownership_drt_test.go:428, 566-570, 852-861`、および `spec/Nayutar/Ownership.lean:557-559, 593, 603-605, 714-715, 729-731`：`classifyDeclared`（`plan.go:324-334`）は既存の未所有 `ObsLeaf` と宣言葉の値が等しい場合に `Adopt` なしで `ClassDeclaredAdoptModified`（`Origin: OriginModified`）へ遷移させる（値が異なれば `:317-323` で `K206`）。その後、構造変更を伴う重複宣言（`:800-809`）では Pass 1 が K603（`:214-230, :492-495`）で遅延しつつ退役 `OriginModified` 葉を `classifyRetired`（`:351-377`）→ `ActionUnmanage`（`:497-501`）→ `applyPlan`（`:882-887`）で `StateUnowned` 化し `o/` の値を残す。Pass 2 は残存値との構造衝突により `:1317-1322, :1342-1347` の `K202`（`CodeStructureConflict`）でブロックする（プローブ rr6-e で実測）。これは kisage の意図的設計（kisage `docs/ADR/0003:104`；[[0013]] 決定 4・[[0030]] 決定 2・[[0094]] 決定 1.3）であり、Lean モデル `Ownership.lean` も同一の意味論を持つ。また [[0051]] 決定 3（`docs/ADR/0051-redefine-the-controller-sdk-contract-with-client-side-scoping-three-class-write-failure-handling-with-requeue-and-a-stated-progress-assumption.md:104`）は `K202` を既存の fail-closed 類に分類している。一方、既存の単体試験（`ownership_test.go:499-519`）は Pass 1 のみ、既存の DRT ジェネレータ（`ownership_drt_test.go:428, 566-570, 852-861`）は不在 `spec/legacy` のみを扱うため、決定 4.1(g) と 4.4 に回帰試験および `ObsLeaf` K603 DRT ケース追加義務を置く。
   - `core/resource/ownership/plan.go:306-317, 324-335, 349-375` および `core/resource/objects.go:1472-1506`：`own/` のみを変更する `ApplyExact` の 4 経路はすべて `PlanApplyExactDocument` の出力 `nextOwn` に直接反映されるため、`x = (o/, own/)` 上の自然数 rank `k` で 1 手厳密減少する。
   - `core/wire/handler.go`・`core/wire/client.go`：`grep -n -F "dry"` は 0 件であり、現行ワイヤ層に dry-run は存在しない。クライアント側で `PlanApplyExactDocument` を直接呼ぶ設計はワイヤ追加なしで即座に成立し、将来の `?dryRun=true`（[[0112]]・[[0113]]）とも同一実装を共有できる。
2. **Lean モデル境界・非自明化（H1–H7）・既存弱公平性・保護定理 15/19 件の根拠**：
   - `spec/Nayutar/Ownership.lean:922`：`planApplyExact` は純粋所有権計画のみを扱い、スキーマ補完や既定値再実体化をモデル化していない。
   - `spec/comparator.json:124-128`：許可公理は `propext`・`Quot.sound`・`Classical.choice` のみであるため、`complete`・`applyExactPlan`（`planR`）・`valid`・3 つの状態述語（`noForeignInScope`・`noConflictingUnowned`・`refsValid`）・ステップ単位 rely アクション述語（`otherStepFramesWriter`）および仮定 H2・H3・H5（単一状態）・H6（フレーム）・H7（局所性）は `axiom`/`opaque` ではなく `ClusterConfig`（`spec/Nayutar/Esr.lean:1300-1305`）のフィールド（全称量化パラメータ）と `Esr.lean` の状態・アクション述語定義として導入し、`esr_spec_witness`（`spec/Nayutar/Statements/Esr.lean:139-151`）で具体的 `complete`・スコープ限定計画（スコープ内を `completedDesired`・自書き手所有を `declaredOwn` に設定し、スコープ外 `o/` と他アクタ `own/` を保持；H2–H7 充足）およびステップ単位 rely (iv) `otherStepFramesWriter` を満たし少なくとも 1 回のコミット済みコントローラ `.applyExact` を含む証人トレースを構成して非空性・非自明性を保つ。また `k` は一般再帰を避け H2 で正当化した fuel 3 構造的再帰で定義する。
   - `spec/Nayutar/Statements/Esr.lean:9-21`（`temporal_wf1` `:9-15`・`temporal_leadsTo_nat_rank` `:18-21`）および `spec/Nayutar/Esr.lean:2040-2067, 2141-2180, 2291-2329, 2413-2494`：全域関数 `r : S → Nat` を直接受ける `temporal_leadsTo_nat_rank` に対し、`p := noForeignInScope ∧ noConflictingUnowned cfg desired ∧ refsValid ∧ cfg.valid desired`・`q := concreteMatched cfg desired` と置くことで、`n = 0` は単一状態 H5＋H3、`n > 0` はステップ単位 rely (iv) `otherStepFramesWriter`（[[0030]] 決定 2・5 および [[0052]] 決定 1・3 の全書込入口 `K201` 契約、`workloadGuaranteeStep` `:2291-2296`・`placementGuaranteeStep` `:2300-2304` のピア保証、および窓中の対象非削除に支持される）に基づく他アクタ不変補題（H7）＋サーバ・スナップショット減少＋既存 `OpenWorkloadSpec`/`OpenPlacementSpec`/`Spec`（`:2413-2452`）および WF 等価形（`:2455-2494`）の `weakFairness (wlWriteStep cfg) tr`・`weakFairness (plWriteStep cfg) tr` により `temporal_wf1` 経由で閉じる（新たな公平性条項は不要）。
   - `spec/Nayutar/Esr.lean:652-659`（`UnitItem` に `own/` が無い）、`:1300-1305`（`ClusterConfig`）、`:1477-1496`（`applyWorkloadAction` の `.applyExact` 分岐）、`:2308-2329`（`WorkloadRely`/`PlacementRely`）、および `grep -n -F "theorem" spec/Nayutar/Statements/Esr.lean` の全 19 定理照合：H6・H7・3 状態述語と `valid` を `ClusterConfig` に追加し、ステップ単位 rely `otherStepFramesWriter` を `Esr.lean` と `WorkloadRely`/`PlacementRely` へ追加した後も、純粋時相核 4 定理（`:9, :18, :24, :84`）を除く全 **15/19 定理**（`:36, :42, :49, :55, :65, :80, :98, :102, :106, :110, :117, :128, :139, :153, :161`）が影響対象であり件数は不変である。
3. **F2・W5（配置測度）・W1（所望文書妥当性）・W7（`RankMonitor`）・R3・C3 の内部コード・証明根拠**：
   - `core/controller/placement.go:41-182`・`core/work/bridge.go:315-340, 554-584`・`spec/Nayutar/Esr.lean:1191-1207`：退避分岐（`:81-110`）が `len(cur.Devices) > 0` だけを見て `cur.ForTopology` を検査せず `ActionApply` を発行していたこと、`:96` が現在状態から `cur.Epoch + 1` を読むため配置 `ApplyExact` の固定入力前提は `k ≤ 1`（決定 2.2 の前提下で K603 が排除されて成立）を要すること、また決定 1 で `:81-92` を除いた後の全 `Apply`/`Prune` 分岐（初回配置 `:45-61`、全消去 `:69-80, :111-123, :128-137`、孤立＋陳腐化トポロジ同時掃除 `:138-175`）がいずれも 1 コミットで操作なし（`:42-43, :62-64, :176-180`）へ到達し連続 `Prune` を生じないことを確認済み。
   - `core/controller/workload.go:52-57`・`spec/Nayutar/Esr.lean:1576-1579`・`core/controller/placement.go:47, 96, 139-161`：現行 2 コントローラが検証済み入力からスキーマ妥当・参照構造妥当な所望文書を構成する根拠（保証義務）。
   - `core/work/bridge.go:361-363`：`resolveUnitDevices`（`ToNodeUnitWithDevices` が呼ぶ）は `len(reqs) == 0` かつ `len(completedSpec.Placement.ForTopology.Fields) > 0` を `ErrStaleDeviceAllocation` で拒否する。
   - `core/controller/roc.go:1715-2060,2085-2090`：`ExecutePlacementReconcile` に `ActionApplyExact` 分岐が無く、`placementsEqual` も `Node`・`Epoch` のみ比較している。
   - `core/controller/scope.go:523-557,631-655`・`spec/Nayutar/Esr.lean:478-503`・`core/sim/clustersim/ctrl_harness.go:3347`：`UnitPlacementControllerScope` は既に `VerbApplyExact` に対応済みであり、`ScopesDisjoint` はコントローラ間非重複のみを比較して非コントローラ主体を排除しない（C3 rely の根拠）。
   - `spec/Nayutar/Esr.lean:1525-1562`・`core/controller/spec_rank_test.go:458-490`・`spec/Nayutar/Proofs/Esr/Guarantee.lean:2484,2502`：`.apply` を丸ごと置換としてモデル化し `hPTopo : p.forTopology = []` で証明していたため、`ModeApply` の非削除契約（[[0013]] `apply_never_deletes_leaves`）との乖離が見逃されていた。
   - `core/work/unit.schema.lkal:25,45,49`・`core/work/schemas.go:495-521,1653-1670`・`core/controller/rank.go:224-229`：`command`・`args`・`mounts/*/options` は空リスト `[]` を許容するが、現行の復号と構文的 rank が `nil` と `[]` を同一視していた（R3）。
   - `core/sim/clustersim/ctrl_gates.go:448-513`・`core/sim/clustersim/ctrl_snapshot.go:405-418`・`core/sim/clustersim/ctrl_harness.go:3328-3329`：`RankMonitor` は `:448` の `switch obs.Role`（`RoleWorkload` `:449`、`RolePlacement` `:492`）により各書き手をその書き手自身の rank に対してのみ検査し、`extAtWrite` および `liveWl`/`liveNodes` の新鮮入力フィルタ（`:453-470, :483, :492-501`）を通過した spec 書き込みを対象に `obs.RevAfter > obs.RevBefore` で厳密減少を監視しており、全域自然数意味論的 rank へ切り替えることでこのスコープを維持したまま全事前状態（`own/` のみ変更およびケース `c1` Pass 1 を含む）を無例外に監視できる。

## 検討した代替案

1. **代替案 S（不採用・旧構文的葉カウント rank 群およびプローブで露見した 3 系統の破綻）**：
   旧ドラフトでは構文的葉カウント rank（2 倍係数・`extraParents`・既定値分類表・`own/` 有界免除）を段階的に補修しようとしたが、実 `Objects.ApplyExact` に対するプローブ検証で以下のとおり 3 系統の破綻が相次いで露見したため、構文的 rank 路線自体を全面棄却した。以下の各反例はすべて実装時にリポジトリ内の恒久回帰試験（決定 4.1）として追加する義務とする。
   - **破綻 1（条件付き重み 0 規則 → 反例 1A：`leafDiff` が `1 → 2` へ増加）**：
     - **スキーマ**：任意レコード `spec/opts` に 2 つの既定値付き整数欄 `a: .int (default = 1)`、`b: .int (default = 2)` を宣言。
     - **初期文書・所有権**：`spec/opts = { a = 1 (他アクタ所有), b = 99 (コントローラ所有 `.created`) }`。
     - **目標文書**：`spec/opts` 省略（コントローラが `spec/opts` を退役）。
     - **観測結果**：`ApplyExact` は `b = 99` を削除し `completeCandidate` が `b = 2`（`.defaulted`）を再実体化して `objRev` を進める。親レコード内に非既定葉がある間だけ既定値葉を重み 0 とする規則では、退役前は非既定葉 `b = 99` の存在により `a = 1` が重み 0 で `leafDiff = 1` だったのに、退役後は非既定葉が消えて `a = 1` と `b = 2` の双方が重み 1 に跳ね上がり、`leafDiff` が **`1 → 2` へ増加**した。
     - **恒久試験義務**：実装時に `core/controller/` の恒久回帰試験として追加し、自然数意味論的 rank が `1 → 0` へ厳密減少することを検証する。
   - **破綻 2（`extraParents` `1 + nonDef(R)` ＋ ガード付き既定値分類 → 弁別子切替で `leafDiff` が `2 → 2` 停滞・`2 → 3` 増加）**：
     - **スキーマ**：`spec` に `discriminator = "mode"`（`.a | .b`）を置き、`variant "a"` が `opt: .int (default = 10)`（2 葉ケースでは `y1: .int (default = 10), y2: .int (default = 20)`）を宣言し、`variant "b"` が既定値なしの任意スカラー `opt: .int`（2 葉ケースでは `y1: .int, y2: .int`）を宣言。
     - **初期文書・所有権**：`mode = .a`（コントローラ所有 `.created`）、`opt = 10`（他アクタ所有）［2 葉ケースでは `y1 = 10, y2 = 20`（他アクタ所有）］。
     - **目標文書**：`{ mode = .b }`。
     - **観測結果**：`ApplyExact` は `mode` を `.a → .b` へ書き換え（`objRev` 進行）、他アクタ所有葉は存続する。`DefaultRule.Guards` を現在文書で評価するガード付き分類では、変更前は `.a` 下の既定値（重み 0）だった存続葉が変更後に `.b` 下の非既定（重み 1）へ跳ね上がり、`guarded leafDiff` が **`2 → 2` で停滞**（2 葉ケースでは **`2 → 3` へ増加**）した。
     - **恒久試験義務**：1 葉・2 葉の双方を実装時に `core/controller/` の恒久回帰試験として追加し、自然数意味論的 rank が `1 → 0` へ厳密減少することを検証する。
   - **破綻 3（`extraParents` `1 + nonDef(R)` ＋ ガードなし既定値分類 → クロスバリアント異既定値で `leafDiff` が `2 → 2` 停滞、および「1 パス 1 既定値」スキーマ制限の押し付け）**：
     - **スキーマ**：`spec/cfg` に `discriminator = "mode"`（`.a | .b`）を置き、`variant "a"` が `opt: .int (default = 10)`、`variant "b"` が `opt: .int (default = 20)` を宣言する合法な LKAL v0.3 スキーマ（[[0095]]）。
     - **初期文書・所有権**：`spec/cfg = { mode = .a (他アクタ所有), opt = 20 (コントローラ所有 `.created`) }`（`.a` 下では非既定だが `.b` の既定値 `20` と値が一致）。
     - **目標文書**：`spec/cfg` 省略（コントローラが `cfg/opt` を退役）。
     - **観測結果**：`ApplyExact` は `cfg/opt = 20` を削除し `completeCandidate` が `.a` の既定値 `cfg/opt = 10` を再実体化して `o/` を変え `objRev` を進めるが、ガードなし分類が変更前の `20`（`.b` の既定値）も変更後の `10`（`.a` の既定値）も既定値（重み 0）とみなすため、`leafDiff` が **`2 → 2` で停滞**した。これを防ぐために [[0123]] へ「兄弟バリアント間で同一パスに異なる既定値を禁止する（1 パス 1 既定値）」スキーマ制限を追加する案は、構文的 rank の都合だけで合法な LKAL スキーマを狭める本末転倒であり不採用とした。
     - **恒久試験義務**：本スキーマが `CompileKindSchema` で受理され、自然数意味論的 rank が `1 → 0` へ厳密減少することを実装時に `core/controller/` の恒久回帰試験として追加する。
   - **付随破綻（`o/` のみ構文的 rank の限界：R2 `own/` のみ 4 経路・R3 空リスト・反例 2 退避停滞）**：
     - **R2（`own/` のみ書き込み 4 経路）**：実 `work.nayutar/unit` に対し、`o/` 不変のまま `own/` のみを更新する 4 経路（`.created → .defaulted`、`Defaulted → Owned(Created)`、`Unowned → Owned(Modified)`、`Owned(Modified) → Unowned`）で `objRev` 不変・`ownRev` 進行が起き、`o/` のみ構文的 rank は `r → r` で停滞して有界免除の特例設計を強いられた。
     - **R3（空リスト `[]` 退役）**：実 `work.nayutar/unit` で初期文書にコントローラ所有 `.created` の `spec/containers/app/command = []` と他アクタ所有葉が並存し、目標文書で `command` を省略すると、`ApplyExact` は `command = []` を削除して `o/` を変え `objRev` を進めるが、`rank.go:224-229` の `slices.Equal` が `nil` と `[]` を同一視して構文的 `leafDiff` が停滞した。
     - **反例 2（他アクタ所有 `forTopology` 残存下の退避）**：実 `work.nayutar/unit` が退避対象 `node-1`（`epoch = 1`）に配置され、他アクタが `spec/placement/forTopology/t0/*`（非既定葉 3 件）を所有する状態で健全 `node-2` が存在するとき、退避 `ApplyExact` は `{ node = node-2, epoch = 2 }` を書くが他アクタ所有 `forTopology` は存続する。`unitPlacementEvicting` なしの構文的 `PlacementSpecMeasure` は `6 → 6` で停滞し、特例項の継ぎ足しを要した。
     - **恒久試験義務**：これら 3 件（4 経路の `own/` のみ書き込み・R3 空リスト退役・反例 2 退避）もすべて実装時に `core/controller/` の恒久回帰試験として追加し、自然数意味論的 rank `k ∈ ℕ`（配置側は残余決定回数と合算）で一律に厳密減少することを検証する。
2. **代替案 L（不採用・辞書式対 `Rank(x) = (k(x), d(x))` を rank 本体に採用する案）**：
   - **不採用の理由**：第 1 成分 `k` がコミットごとに正確に 1 減少する以上、第 2 成分 `d` は収束証明に一切寄与せず、しかも `temporal_leadsTo_nat_rank`（`spec/Nayutar/Statements/Esr.lean:18`、`r : S → Nat`）へそのまま適用できなくなる。よって rank は純粋な自然数 `k ∈ ℕ`（＋配置残余決定回数）のみとし、葉距離 `d` は診断専用に降格した。
3. **代替案 A（F2）：退避分岐の `len(cur.Devices) > 0` 条件へ `|| len(cur.ForTopology.Fields) > 0` を足し、2 段退避（`Prune` → `Apply`）を維持する**
   - **不採用の理由**：[[0104]] 決定 3 の原子性・`epoch` 単調増加方針に反し、将来 `spec/placement` に新しい任意サブフィールドが追加されるたびに条件を手動追加し続ける構造的欠陥を残す。`ApplyExact` であれば `controller:unit-placement` 所有の退役葉が所有権核により網羅的・原子的に消去される。
4. **代替案 G（F2 形式モデル）：`Esr.lean` の `applyPlacementAction` の `.apply` は丸ごと置換のままにし、Go 側だけ `ActionApplyExact` へ直す**
   - **不採用の理由**：実 `Objects.Apply` の基本不変条件（`apply_never_deletes_leaves`、[[0013]]）に反した抽象化ギャップを放置すると、将来同型の欠陥を Lean 証明もモデルストア性質試験も再び見逃す。
5. **代替案 I（R3）：`core/work/unit.schema.lkal` の `command`・`args`・`mounts/*/options` に `min-items = 1` を課し、空リスト `[]` をスキーマで禁止する**
   - **不採用の理由**：Kubernetes KRM 仕様では `command: []`・`args: []`・空 `options` 配列が合法入力であり、`min-items = 1` で禁止すると `core/k8smap`（[[0040]]・[[0047]]）で合法 KRM の拒否やサイレント値損失を引き起こす。意味論的 rank であれば空リストと不在の区別が内在的に成立するためスキーマ制限は不要である。
6. **代替案 W（ワイヤ dry-run 経由の rank 計算）：コントローラや `clustersim` が `lk-gate` への `?dryRun=true` RPC を呼んで rank を計算する**
   - **不採用の理由**：現行 `core/wire` に dry-run は存在せず、rank 監視やテスト評価のたびにネットワーク往復とゲート負荷を増やす理由がない。ストア非依存・CAS 入力なしの純粋関数 `core/resource.PlanApplyExactDocument` を抽出すれば、コントローラ・`clustersim` はローカル計算で 0 RPC にでき、将来の `?dryRun=true`（[[0112]]・[[0113]]）とも同一計画実装を共有できる。
7. **代替案 M（不採用・自己所有 `OriginModified` 葉の同一コミット置換を定める新所有権 ADR の起票）**：
   - **概要**：ケース `c1`（K603 → K202）に対して、アクタが自己所有の `OriginModified` `ObsLeaf` に構造変更宣言を行った際に、管理解除＋K603 遅延の代わりに同一コミットで既存値を置換・削除するよう所有権計画を変更する新規 ADR を起票する案。
   - **不採用の理由**：
     1. **「`OriginModified` は削除権を持たない」原則との矛盾**：[[0013]] 決定 4・[[0030]] 決定 2・[[0094]] 決定 1.3 が定める「自動削除権の唯一の根拠は `Origin = .created` であり、既存値を引き継いだ `.modified` 葉は削除しない」という原則に正面から反する。
     2. **保護された所有権定理 3 件の変更が必要**：`spec/Nayutar/Statements/Ownership.lean` の保護定理 **`plan_no_structure_destruction`**（`:20`）、**`prune_conservative_deletion`**（`:26`）、および **`apply_never_deletes_leaves`**（`:108`）の変更（主張または依存定義の改変）を要し、所有権核の根幹的安全性保証を弱める。
     3. **kisage 仕様からの乖離**：K603 による管理解除と残存値に対する構造衝突ブロック（外部の信頼された手順による構造移行の要求）は kisage の意図的設計（kisage `docs/ADR/0003:104`）そのものであり、Nayutar の所有権核を kisage の意味論から乖離させるべきではない。

## 影響とトレードオフ

- **得るもの**：
  - **単調性契約の根本回復と単純化**：F1・F2・反例 1A・反例 2・`variant` 既定値と弁別子切替・クロスバリアント異既定値・`own/` のみ書き込み 4 経路・R3 空リスト退役・K603 2 手収束・ケース `c1` Pass 1 のすべてが、特例重みやスキーマ制限や免除なしに、単一の全域自然数意味論的 rank `k ∈ ℕ`（配置側は前提下で `k ≤ 1` かつ `Apply`/`Prune` 残余決定回数と合算）と全事前状態上のサーバ・スナップショット補題で一律に厳密減少する。
  - **`temporal_leadsTo_nat_rank` への直接適合と非自明な Lean 仕様**：rank が fuel 3 構造的再帰による全域の純粋な自然数関数 `S → Nat` であり部分関数や辞書式順序や一般再帰を要しない。また H1–H7（`ClusterConfig` の `complete`・`applyExactPlan`・`valid`・3 つの `planR`/`k` 非参照状態述語・ステップ単位 rely `otherStepFramesWriter`・H2/H3/H5/H6/H7、`cfg.complete` のみを参照する `concreteMatched`、(iv) `otherStepFramesWriter` に基づく他アクタ不変補題、既存 `weakFairness (wlWriteStep/plWriteStep)` との接続、およびスコープ限定計画と (iv) を満たし少なくとも 1 回のコミット済みコントローラ `.applyExact` を含む証人トレースを持つ `esr_spec_witness`）により、`plan = id`・`fun _ => blocked`・同語反復 H5・他アクタステップ干渉による破綻・禁止公理導入のすべてを防げる。
  - **[[0066]] 決定 7（監視非弱化原則）の無例外充足**：`clustersim` の `RankMonitor` は `switch obs.Role` による書き手ごとの自己 rank 監視と既存の `extAtWrite`・陳腐化入力フィルタの範囲内で、全事前状態（`own/` のみ変更およびケース `c1` Pass 1 を含む）における `obs.RevAfter > obs.RevBefore` の全コントローラ spec 書き込みに対し厳密減少を検査し続けられ、監視条件の弱化や免除ロジックが一切不要になる。
  - **[[0095]] スキーマ自由度の維持と LKAL 追加 API 不要化**：LKAL 側への `DefaultRule` 導出 API 追加も、[[0123]] の「1 パスパターン 1 既定値」スキーマ制限も不要になる。
  - **ノード実行面の安全性向上と形式モデルの忠実化（F2）**：退避再配置が 1 手 `ApplyExact` に統合され、コントローラ所有の陳腐化 `forTopology` が新ノードへ持ち越されなくなる。`Esr.lean` の `.apply` も `apply_never_deletes_leaves` へ忠実化される。
- **トレードオフ・引き受けるコスト**：
  - **全域化に伴う簡略化（不動点とブロック状態の `k = 0` 共有）**：全域 rank `k` は不動点（`planR(x) = ok(x)`）とブロック状態（`planR(x) = blocked(...)`）の双方に `k = 0` を割り当てる簡略化を採用している。両者は計画結果と `cfg.complete` のみを参照する具体的述語 `concreteMatched`（H4）で区別され、ブロック状態は決して `matched` にならないが、利用側・試験側はこの区別を常に保つ必要がある。
  - **Lean 前提（H2・H3・H5・H6・H7）と DRT 依存の明示的引き受け**：`Ownership.lean` がスキーマ補完・既定値をモデル化していないため、H2（全状態での 2 `ok` ステップ終端、`k ≤ 2`）、H3（`planR(x) = ok(x) → concreteMatched(cfg.complete, desired, x)`）、単一状態 H5（3 状態述語と `cfg.valid desired` の下での非ブロック性）、H6（フレーム：スコープ外 `o/` 葉・他アクタ `own/` エントリ不変）、および H7（局所性：スコープ内出力と `k` がスコープ内・自書き手所有・`cfg.complete desired`、および外部参照については `refsValid` の真偽値のみに依存し、`ok` 出力は参照先内容に非依存）は Lean 内で証明されず `ClusterConfig` の前提フィールドとして置かれ、`ownership` DRT・`esr` DRT（6 義務）およびランダム性質試験（作成補題を含む）により Go 実装との一致を機械検査する（ADR 0003 の差分検証境界に沿う）。
  - **既存未所有・`OriginModified` 値に由来する K603 → K202 ブロック（ケース `c1`）の外部移行依存**：決定 2.5 のとおり、既存の未所有値との同値採用（`ClassDeclaredAdoptModified`、`Adopt` 不要）を経た後に構造変更宣言を行う事前状態 `x0` は `k(x0) = 1` であり、Pass 1 コミットで `x1`（`own/` が `StateUnowned` 化・`o/` 値残存）へ遷移して `k: 1 → 0` と厳密減少する。状態 `x1` は `k(x1) = 0` の外部データ・ブロック（`planR(x1) = blocked(K202)`、書き込みなし・非 `concreteMatched`）となり、コントローラは [[0051]] 決定 3・4 の既存 fail-closed 処理でこれを表面化し自動削除は行わないため、脱出には C3 rely (ii) に従う外部の信頼された手順による値の移行・除去（rely ステップ、rank を上昇させ得る）を要する。
  - **rank 計算の入力拡張**：`WorkloadSpecRank`・`PlacementSpecMeasure` の計算には `o/` 文書に加えて `own/` 記録とコンパイル済み `KindSchema`（および `meta/revision`・`meta/generation` を除外した `desired`）が必要となり、`clustersim` のスナップショット取得および既存数値期待値テストの更新を要する（ただし rank 型自体は `int` / `Nat` のまま維持される）。
  - **拡張 C3 rely（3 状態述語＋ステップ単位 rely (iv)）と所望文書妥当性保証義務への依存**：ブロック状態からの脱出は rely ステップによってのみ起こり、$\Diamond \text{matched}$ の成立は決定 2.4 の 3 つの名前付き状態述語（`noForeignInScope`・`noConflictingUnowned`・`refsValid`）に対する `eventually (always (liftState P))` とステップ単位 rely (iv) `eventually (always (liftAction otherStepFramesWriter))`（[[0030]]・[[0052]] の全書込入口 `K201` 所有権契約、`Esr.lean:2291-2304` のピア保証、[[0112]] 決定 4.3 の非コントローラ書込拒否、および窓中の対象非削除により支持）ならびに所望文書妥当性保証義務 `cfg.valid desired`（状態 rely＋`cfg.valid desired`＋単一状態 H5 から「最終的に非ブロック」を導出）に依存する。管理者が `BreakGlassWrite` でスコープ内に葉を書いた場合や未所有の既存値が構造衝突する場合は、解放または外部移行・除去されるまでコントローラは単調性を保ったまま不動点（`planR(x) = ok(x)`、`k = 0`、no-op）またはブロック状態（`planR(x) = blocked(...)`、`k = 0`、[[0051]] 決定 3・4 の fail-closed）に留まり、他アクタ所有 `forTopology` が残る `unit` は `core/work/bridge.go:361-363` で fail-closed 拒否され続ける。
  - **ユーザー適用 Lean パッチの範囲（15/19 保護定理・不変）**：`spec/Nayutar/Esr.lean`（`ClusterConfig`［`complete`・`applyExactPlan`・`valid`・3 状態述語・仮定 H2/H3/H5/H6/H7］・`otherStepFramesWriter`・`UnitItem`・fuel 3 構造的再帰 `k` 補助・`applyWorkloadAction`・`applyPlacementAction`・`plPlan`・`workloadMatched`/`placementMatched`・rank 群・`WorkloadRely`/`PlacementRely`）および `esr_spec_witness` のスコープ限定証人・(iv) 充足トレース更新は、`Statements/Esr.lean` の全 19 保護定理のうち **15 定理**（純粋時相核 4 定理を除く全非時相定理）に影響する（件数は不変）ため、ユーザーによるレビューとリポジトリ外パッチ適用、および `Proofs/Esr/` 追従を要する。
  - **適用スコープ**：`PlacementSpecMeasure` は `Esr.lean` 抽象配置層に閉じ、`lk-scheduler`（[[0121]]）のプリエンプション・Gang ロールバック測度は [[0121]] が別途所有する。
- **未検証項目（設計段階）**：本 ADR は `proposed` であり、`core/resource.PlanApplyExactDocument` の抽出・Go 実装・恒久回帰試験（rr6-e 列を含む）・`ownership` DRT の `ObsLeaf` K603 ジェネレータ追加・H2/H3/H5/H6/H7/作成補題のランダム性質試験・`clustersim` `RankMonitor` 更新・`Esr.lean`/`Statements/Esr.lean` ユーザーパッチ・証明追従・`lake build`・`lake comparator`・`ownership`/`esr` DRT・`-tags etcd` 試験はいずれも未実装・未実行である。

## 関連ADR

- [[0094]]：`Objects.ApplyExact`・`CheckThenApplyExact`・旧葉単位差分 `WorkloadSpecRank` を導入した ADR（本 ADR で `ReconcilePlacement` 退避経路へ展開し、構文的 rank を `PlanApplyExactDocument` に基づく全域自然数意味論的 rank `k ∈ ℕ` へ置換、`depends-on`）
- [[0095]]：LKAL スキーマ言語 0.3 と `variant` 内既定値の許容を定めた ADR（本 ADR の意味論的 rank はスキーマ制限を一切追加せずこれを維持、`depends-on`）
- [[0096]]：構造化デバイス要求・`spec/placement/{devices,forTopology}`・`ToNodeUnitWithDevices` の `ErrStaleDeviceAllocation` 検査を定めた ADR（`depends-on`）
- [[0103]]：`PlacementSpecMeasure` を導入した ADR（本 ADR で残余 `Apply`/`Prune` 決定回数と `ApplyExact` の `k` から成る全域自然数 `PlacementSpecMeasure ∈ ℕ`［前提下で単一 unit `≤ 1`］へ改定し、`k = 0`［不動点またはブロック］と `cfg.complete` に基づく具体的 `placementMatched`［H4］を分離、`depends-on`）
- [[0104]]：`controller:unit-placement` 単一 `ActorID` とノード移動時の `Objects.ApplyExact` を定めた ADR（本 ADR で G0 退避再配置へ適用、`depends-on`）
- [[0054]]：調整核 spec 操作の単調性契約（本 ADR で `placement` の `ApplyExact` 拡張と、`o/`・`own/` 双方を含む全域自然数意味論的 rank `k ∈ ℕ`・全事前状態上のサーバ・スナップショット補題による厳密減少論法へ改定、`depends-on`）
- [[0066]]：`clustersim` 回復フェーズの spec rank 実行時監視と DRT 対照（本 ADR で決定 1・2 を `(o/, own/)` 上の全域自然数意味論的 rank へ更新しつつ `RankMonitor` の書き手ごとの自己 rank 監視および `extAtWrite`/陳腐化入力フィルタを全事前状態上で維持し、決定 7 の監視非弱化原則を免除なしで真に充足、`depends-on`）
- [[0106]]：[[0094]] による [[0051]]・[[0054]]・[[0066]] の条項単位改定 ADR（既承認のため本文は編集せず、本 ADR 決定 6 で決定 2［§2.1・§2.2］および決定 3［§3.1・新設 §3.2・§3.3］を条項単位で改定、`depends-on`）
- [[0013]]：`apply` 非削除（`apply_never_deletes_leaves`）・`Origin = Created` 限定削除（決定 4）と葉パス所有権の原則（本 ADR で `Esr.lean` の `.apply` を忠実化し、`.modified` 非削除原則と `PlanApplyExactDocument` の所有権核契約を維持、`depends-on`）
- [[0026]]：参照検査・参照スキーマ表・Cedar 認可（決定 5：参照先の `meta/labels` を属性 `labels` として Cedar へ渡す）および逆参照索引を定めた ADR（本 ADR の `refsValid` 定義および H7 局所性の根拠、`depends-on`）
- [[0027]]：`KindSchema` のコンパイル・既定値補完基盤（`PlanApplyExactDocument` が `ks.completeCandidate` 等を直接呼ぶ、`depends-on`）
- [[0030]]：葉パス所有権の純粋計画核・`Origin`（`.created` のみ自動削除権を持ち `.modified` は削除権を持たない）・診断コード `K201`/`K202`/`K603`・全 `EntranceSpec` 書込入口の所有権保護および `Delete` の同一 `Txn` 削除を定めた ADR（本 ADR は決定 2 の `.modified` 非削除原則を維持して同一コミット置換案を棄却し、決定 2・5 の `K201` 所有権保護をステップ単位 rely (iv) `otherStepFramesWriter` の強制根拠として引用、`depends-on`）
- [[0040]]：KRM ↔ LKAL パス写像変換（`core/k8smap`）の Lean モデル・DRT を定めた ADR（KRM の合法な空リスト `[]` を保持するため `min-items = 1` を棄却し、R3 を意味論的 rank に内在化、`depends-on`）
- [[0042]]：`Statements/` 推移的 import 閉包（`spec/Nayutar/Esr.lean` を含む）のユーザー所有・保護規律（本 ADR は 15/19 保護定理へ影響するユーザー適用パッチを宣言、`depends-on`）
- [[0047]]：[[0040]] の KRM パス写像でサイレント値損失を禁止した ADR（`min-items = 1` の波及を避け R3 を意味論的 rank で解決する制約、`depends-on`）
- [[0051]]：コントローラ SDK 契約・`UnitPlacementControllerScope`・`ScopesDisjoint`・失敗 3 類（決定 3 の `K202` fail-closed 分類と決定 4 の既存失敗理由記録・定期再同期を維持）・進捗仮定（本 ADR は決定 6 と並ぶ進捗仮定として `planR`/`k` 非参照の 3 状態述語 `noForeignInScope`・`noConflictingUnowned`・`refsValid` の `eventually (always (liftState P))` とステップ単位 rely (iv) `eventually (always (liftAction otherStepFramesWriter))` の拡張 C3 rely および所望文書妥当性保証義務 `cfg.valid desired` を記録、`depends-on`）
- [[0052]]：オブジェクトの全 10 書き込み入口（決定 1）と `Apply` の他主体葉 `K201` 保護（決定 3）を含む書き込み契約を定めた ADR（本 ADR は [[0030]] とあわせてステップ単位 rely (iv) `otherStepFramesWriter` の全書込入口における所有権強制根拠として引用、`depends-on`）
- [[0112]]：サーバ側 Cedar 認可・コントローラ所有スコープ保護規則（決定 4.3：`BreakGlassWrite` 例外付きで本 ADR の C3 rely をサーバ側強制）および提案中の `?dryRun=true`（`PlanApplyExactDocument` を共有、`depends-on`）
- [[0102]]：`TemplateEquivalent` の既定値補完済み文書不変条件と `eff*` 凍結（本 ADR はこれを維持、`depends-on`）
- [[0123]]：LKAL v0.4.0 の `(*Schema).InactiveVariantFields` による弁別子切替時の非活性未所有空レコード除去を定める姉妹 ADR（`PlanApplyExactDocument` がこの除去段階を内包する；なお旧構文的 rank のための「1 パスパターン 1 既定値」規則は U19 により [[0123]] からも撤廃、`depends-on`）
- [[0113]]：`lk` CLI の設計 ADR（提案中の `?dryRun=true` が本 ADR の `PlanApplyExactDocument` を共有する後続境界参照であり、`depends-on` ではない）
- [[0121]]：`lk-scheduler` の設計 ADR（本 ADR の `PlacementSpecMeasure` は `Esr.lean` 抽象配置層に閉じ、プリエンプションおよび Gang ロールバックの進捗測度は [[0121]] が所有する；後続境界参照であり `depends-on` ではない）
