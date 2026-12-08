---
title: TemplateEquivalent は既定値補完済み文書を前提とし、補完不変条件を書き込み境界・実行外殻ガード・スキャンで強制する
status: accepted
date: 2026-12-07
depends-on: ["0051", "0054", "0096"]
---

# 0102: TemplateEquivalent は既定値補完済み文書を前提とし、補完不変条件を書き込み境界・実行外殻ガード・スキャンで強制する

## コンテキスト

[[0096]] の構造化デバイス要求の導入により、`core/work/workload.schema.lkal` の `def "unit-template"` と `core/work/unit.schema.lkal` の `root/spec` には、従来の 7 箇所の既定値欄に加えて `def "device-request"` の `count`（`default = 1`、`core/work/workload.schema.lkal:252-257`・`core/work/unit.schema.lkal:318-323`）が加わった。両スキーマのテンプレート範囲で `default =` を宣言する欄は現在、次の 8 箇所である。

1. `def "mount"` の `type = "bind"`（`workload.schema.lkal:20-24`・`unit.schema.lkal:20-24`）
2. `def "device-request"` の `count = 1`（`workload.schema.lkal:252-257`・`unit.schema.lkal:318-323`）
3. `runtimeClass = "runc"`（`workload.schema.lkal:332-338`・`unit.schema.lkal:414-420`）
4. `restart = .onFailure`（`workload.schema.lkal:339-343`・`unit.schema.lkal:421-425`）
5. `stopGraceMs = 10000`（`workload.schema.lkal:344-349`・`unit.schema.lkal:426-431`）
6. `backoffBaseMs = 1000`（`workload.schema.lkal:350-355`・`unit.schema.lkal:432-437`）
7. `backoffMaxMs = 300000`（`workload.schema.lkal:356-361`・`unit.schema.lkal:438-443`）
8. `backoffResetMs = 60000`（`workload.schema.lkal:362-367`・`unit.schema.lkal:444-449`）

一方、`core/controller/workload.go:190-219` の `TemplateEquivalent` は、従来の 7 欄を定数・手書き補助関数（`effRuntimeClass`・`effRestart`・`effInt64`・`effMountType`、`workload.go:14-22, 194-210, 379-405, 441`）で既定値へ正規化して比較する一方、`Devices`（`:212`）と `DeviceTopology`（`:215`）をスキーマ補完なしの生の `lkal.Equal` で比較している。その結果、`devices/<req>` の `count` を省略したテンプレートと `count = 1` を明示したテンプレートは `TemplateEquivalent` 上で不一致となる。

現行の製品経路では `core/resource.Objects` の全 `EntranceSpec` 書き込み入口が `KindSchema.completeCandidate` で既定値を実体化してから保存するため（[[0027]]・[[0095]]）、ストアから読んだ `workload` と `unit` の比較ではこの差異が表面化していない。しかし、(1) この前提が契約として明文化・機械強制されておらず、(2) 将来のスキーマ改定で既存欄へ新しい `default` を追加した場合や `Objects` を経由しない呼び出し元が未補完テンプレートを純粋核へ渡した場合に無言の不一致や収束阻害が起きうる。さらに、ユーザー所有の保護 Lean 4 モデル `spec/Nayutar/Esr.lean`（[[0042]]）は `devices` と `deviceTopology` を不透明な葉マップとして `opaqueLeafMapEqual`（`spec/Nayutar/Esr.lean:814-816, 871-880`）で比較しており、`nayutar-drt esr` が Go 実装と 1 対 1 で照合している。

いま決めるべきことは、**`TemplateEquivalent` における既定値補完の責務を「入力文書の補完済み不変条件（書き込み境界＋実行外殻ガード＋スキャンで強制）」として固定するか、`TemplateEquivalent` 側でコンパイル済みスキーマ補完を行うか**である。

## 決定

> **注記（設計段階）**：本 ADR は設計（`proposed`）であり、以下に定める実行外殻ガード・スキャン拡張・スキーマ同期試験は未実装である。既存の Go 実装・保護 Lean 仕様（`spec/Nayutar/Esr.lean`）・他 ADR は本起票時点では変更しない。

**`TemplateEquivalent` および純粋調整核 `ReconcileWorkload` は「入力となる `workload` と `unit` の仕様文書はすべてスキーマ既定値補完済みである」という不変条件の上で動作すると定め、`TemplateEquivalent` の内部では LKAL スキーマ補完を行わない。補完済み不変条件は、`core/resource.Objects` の書き込み境界、コントローラ実行外殻（`ExecuteWorkloadReconcile`）の fail-closed ガード、デプロイ前スキャン（`ScanStoredSpecs`）、およびスキーマ同期試験の 4 層で機械的に強制する。**

具体的な境界と規則は次のとおりとする。

1. **純粋調整核の契約と `eff*` の凍結（`core/controller/workload.go`）**
   - `TemplateEquivalent`（`core/controller/workload.go:190-219`）は、`Devices`（`:212`）と `DeviceTopology`（`:215`）を引き続き `lkal.Equal` のまま比較し、`work.UnitTemplateSchema().Complete` の呼び出しも `devices/*/count` 専用の手書き補完も追加しない。
   - 従来の 7 欄（`runtimeClass`・`restart`・`stopGraceMs`・`backoffBaseMs`・`backoffMaxMs`・`backoffResetMs`・`containers/*/mounts/*/type`）に対する既存 `eff*` 正規化（`workload.go:14-22, 194-210, 379-405, 441`）は、保護 Lean モデル `spec/Nayutar/Esr.lean:871-880` および既存 DRT（`core/drt/esr_drt_test.go:6889-6891`）との 1 対 1 一致を無変更で維持するために **凍結** する。補完済み文書上では `eff*(v) == v` の恒等写像となるため実行時の挙動に影響しない一方、新しい既定値欄へ `eff*` パターンを拡張することは禁止する。
   - `TemplateEquivalent`・`ReconcileWorkload`・`WorkloadSpecRank` の docstring に、ストア由来または `Complete` 済みのテンプレートを前提とすること、および未補完の `Devices` / `DeviceTopology`（将来の新規既定値欄を含む）は同値扱いしないことを明記する。

2. **書き込み境界の補完不変条件の明示（`core/resource`）**
   - ストアへ保存されるすべての `work.nayutar/workload` と `work.nayutar/unit` は、`Objects` の全 `EntranceSpec` 書き込み入口（`Create`・`Update`・`Patch`・`Apply`・`Prune`）で `KindSchema.completeCandidate`（`core/resource/schema.go:218-246`）により全既定値を実体化済みであることを不変条件として維持する。
   - [[0095]] が導入した `stripDefaultedForRecomplete`（`core/resource/defaulted.go:13-46`）は、未宣言かつ値不変の `.defaulted` 葉を剥がした直後に必ず同一経路内で `completeCandidate` を再実行するため、有効なスキーマ既定値が保存文書から欠落することはない。非 `EntranceSpec` 入口（`UpdateStatus`・`PatchStatus`・`Adopt`・`Release`）は `spec` を書き換えないためこの不変条件を保存する。

3. **コントローラ実行外殻の fail-closed ガード（`core/controller/roc.go`）**
   - 純粋核の内部ではなく、SDK 実行外殻 `ExecuteWorkloadReconcile`（`core/controller/roc.go:1284-1565`）が `ReconcileWorkload` を呼ぶ直前（初回読込 `:1290-1303`、競合再計算 `:1334-1354`、status 再試行 `:1510-1521`）に、復号済み `WorkloadItem` および親所有の `UnitItem` に対するゼロ割り当ての構造検査 `CheckUnitTemplateCompleted` を置く。
   - `CheckUnitTemplateCompleted` は、`workload.schema.lkal` / `unit.schema.lkal` が `def "unit-template"` 配下で宣言するすべての既定値欄（現行 8 箇所：`runtimeClass`・`restart`・`stopGraceMs`・`backoffBaseMs`・`backoffMaxMs`・`backoffResetMs`・全 `containers/*/mounts/*/type`・全 `devices/*/count`）が存在することを検証する。
   - 欠落を検出した場合は、再投入対象外の fail-closed 誤り `ErrUncompletedDocument`（`IsReadFailure`・`ShouldRequeueError` から除外）を返して書き込みを抑止し、未補完テンプレートが `TemplateEquivalent` や `hasRetiredUnitOwnedFields` に到達するのを遮断する。

4. **スキーマ改定時の既存データ検出とスキーマ同期試験（`core/resource/scan.go`・試験）**
   - `resource.ScanStoredSpecs`（`core/resource/scan.go:43-135`）の `validateStoredSpec`（`:117-135`）を拡張し、`ks.specSchema.Complete(wrapper)` の前後で `!lkal.Equal(wrapper, completed)` となる保存済みオブジェクトを違反（例：`UNCOMPLETED_DEFAULT`）として報告する。これにより、将来のスキーマ改定で既存欄に新しい `default` を足した際、未移行データをデプロイ前に機械検出できる。
   - `workload.schema.lkal` と `unit.schema.lkal` を解析して `def "unit-template"` および `unit` 親所有部分木の全 `default =` 宣言を列挙し、`CheckUnitTemplateCompleted` の検査対象と 1 対 1 で一致することを固定するスキーマ同期試験を追加する。これにより、将来のスキーマに新しい `default` が追加されたとき、ガードの更新漏れを CI で即座に落とす。

## 根拠（調査結果・出典）

1. **補完済み不変条件は `TemplateEquivalent` だけでなく `ReconcileWorkload` の収束と [[0054]] の前提そのものである**
   - `ReconcileWorkload`（`core/controller/workload.go:48-49`）は `wl.Spec.Template` をそのまま `work.UnitSpecFromTemplate` → `work.EncodeUnitSpec` に渡す。`encodeUnitTemplateFields`（`core/work/schemas.go:660-700`）と `EncodeContainerSpec`（`:498-500`）は未設定の既定値欄を省略し、`Devices` も `cloneRecord(t.Devices)`（`:693-695`）でそのまま転写する。
   - もし未補完の `workload`（例：`devices/gpu0/count` 省略や `stopGraceMs == nil`）が `ReconcileWorkload` に入ると、次の 2 重の破綻が生じる。
     - **破綻 1（`ModeApply` での値戻し不能）**：既存 `unit` が `count = 2`（所有状態 `StateOwned`）や `stopGraceMs = 5000` を持つとき、`workload` 側が既定値欄を省略したままだと `EncodeUnitSpec` がその葉を出力しない。[[0030]] の `ModeApply` は宣言葉だけを上書きするため既存値が残り、`stripDefaultedForRecomplete`（`core/resource/defaulted.go:100-121`）も `StateDefaulted` しか剥がさないため既定値へ戻らない。
     - **破綻 2（`ActionPrune` の無限ループ）**：既存 `unit` がストア補完済みの `count = 1` を持ち、未補完 `workload` が `count` を省略している場合、`TemplateEquivalent`（`workload.go:212`）が `false` を返すだけでなく、`hasRetiredRecordLeaves`（`workload.go:262, 271-304`）が `count` を退役葉と誤判定して `ActionPrune` を発行する。しかし `Objects.Prune`（`core/resource/objects.go:1311, 1460-1461`）は再補完で `count = 1` を復元するため、収束しない。
   - この構造的理由から、[[0054]] 決定 2 はデバイス欄導入以前から既に「実 `Objects` での厳密 rank 減少は snapshot の `workload` が `workload.schema.lkal` の既定値補完済みであること（`Objects` に保存された `workload` では `Complete` により常に成立）を前提とする」と明記している（`core/controller/spec_rank_test.go:505, 1186, 1806` も同一前提で試験している）。したがって、`TemplateEquivalent` だけを比較時に補完しても問題は閉じず、入力文書が補完済みである不変条件を境界で守る方が本質に合う。

2. **書き込み境界での補完は現行 `Objects` の全 `EntranceSpec` 入口で既に成立している**
   - `Objects.Create`（`core/resource/objects.go:659`）→ `ks.completeCandidate`（`core/resource/schema.go:218-246`、`k.specSchema.Complete` は `:223`）→ `validateSpec`（`:674`）→ `ownership.MarkCompletedDefaults`（`:684`）。
   - `Objects.Update`（`objects.go:844-845`）・`Objects.Patch`（`:1014-1015`）・`Objects.Apply` 作成経路（`:1245` → `applyCreate:1354`）・`Objects.Apply` / `Prune` 既存経路（`:1256, 1311` → `applyExisting:1460-1461`）のすべてが `stripDefaultedFn`＋`completeCandidate` を通ってから永続化する。
   - `Objects.UpdateStatus`（`:908-965`）・`Objects.PatchStatus`（`:1079-1144`）・`Objects.Adopt` / `Release`（`:1572-1677`）は `spec` を変更しない。
   - `ExecuteWorkloadReconcile`（`core/controller/roc.go:1286-1302, 1327-1354, 1510-1521`）は `ScopedClient.Get` / `List` → `ObjectsBackend`（`:387-408`）→ `Objects.Get` / `List`（`objects.go:718-804`）のみから文書を受け取る。
   - 同様に、`work.DeviceAllocationState`（`core/work/bridge.go:315-340`）も `spec/devices/<req>` と `spec/placement/devices/<req>/forRequest`（`core/work/unit.schema.lkal:99-102` で同じ `&def/device-request` を使用）を `lkal.Equal`（`:320, 329`）で比較しており、同一の書き込み時補完不変条件に立脚している。

3. **保護 Lean モデル（`spec/Nayutar/Esr.lean`）と DRT の健全性・抽象境界**
   - `spec/Nayutar/Statements/Esr.lean:1` が `Nayutar.Esr` を import しているため、`spec/Nayutar/Esr.lean` は [[0042]] に従うユーザー所有の保護モデルである。
   - `Esr.lean` は `UnitTemplate.devices` / `deviceTopology`（`:514-515`）を不透明な葉マップ `List (List String × String)` として抽象化し、`templateEquivalent`（`:871-880`）・`hasRetiredUnitOwnedFields`（`:901-909`）・`deviceAllocMatchesRequest`（`:835-844`）のすべてで `opaqueLeafMapEqual`（`:814-816`）と `hasRetiredOpaqueLeaves`（`:898-899`）を用いる。これにより、ESR 収束証明（19 保護定理）は LKAL スキーマ語彙の詳細から独立に保たれている。
   - `core/drt/esr_drt_test.go` は Go と Lean を既知モデル乖離 0 件で照合しており、`genEsrDevicesAndTopology`（`:1487-1531`、分岐 1〜4 は `count` 省略）やロバスト性入力（`$SECRET` 等、`:1533-1565`）を生成し、`wl/noop/runtime_class_default_equiv`（`:6889-6891`）のカバレッジも課している。`TemplateEquivalent` だけを変更すれば DRT が即座に破綻し、逆に `Esr.lean` へスキーマ補完を持ち込めば保護モデルの抽象境界が崩れ、将来の既定値追加のたびにユーザー所有ファイルと定理証明の改定を強いられる。

4. **実行コストと単一情報源の原則**
   - [[0095]] 代替案 4 の実測が示すとおり、コントローラ熱経路で毎回 LKAL スキーマ検証／補完を走らせるコストは大きい（`Decode*` への `ValidateValue` 挿入で 4.7µs → 41.7µs・約 9 倍）。`TemplateEquivalent` は各レプリカの調整ごとおよび `WorkloadSpecRank` の評価ごとに呼ばれるため、ゼロ割り当ての構造ガードを `ExecuteWorkloadReconcile` の入口に 1 回だけ置く方が熱経路コストを最小化でき、かつ既定値の単一情報源を `.schema.lkal` に維持できる（[[0027]]・[[0095]]）。

## 検討した代替案

1. **代替案 1：`TemplateEquivalent` の内部で毎回 `work.UnitTemplateSchema().Complete` を実行し、両辺を補完してから比較する**
   - 不採用理由：(a) `ReconcileWorkload` の `EncodeUnitSpec` と `hasRetiredRecordLeaves` には効かず、`ModeApply` での既定値戻し不能や `ActionPrune` ループを防げない（根拠 1）。(b) `TemplateEquivalent` は `bool` を返す純粋関数であり、不正文書に対する `Complete` の失敗を返す経路を持たない。(c) 毎回 `EncodeUnitTemplate` → `schema.Complete` → 比較を走る割り当て・CPU コストが熱経路に乗る。(d) 保護 Lean モデル `spec/Nayutar/Esr.lean` の `opaqueLeafMapEqual` および `esr` DRT の省略 `count`・ロバスト性入力と即座に乖離し、一致させるにはユーザー所有の `Esr.lean` へ LKAL スキーマ補完を複製する必要がある（根拠 3）。

2. **代替案 2：`ReconcileWorkload` または `DecodeWorkloadItem` / `DecodeUnitItem` の入口で `schema.Complete` を毎回実行して正規化する**
   - 不採用理由：(a) [[0095]] 代替案 4 で不採用とした `Decode*` 熱経路へのスキーマ走査の持ち込みと同じ性能劣化を招く。(b) `ReconcileWorkload` の出力が Lean モデル `reconcileWorkload` と乖離するため、`Esr.lean` 側への補完ロジック追加を余儀なくされる。(c) スキーマ改定後に残った未補完の保存済み文書を黙って補い続けることになり、データ不整合を検知しにくくなる。

3. **代替案 3：`TemplateEquivalent` に `devices/*/count = 1` 専用の手書き正規化を追加し、従来の `eff*` パターンを踏襲する**
   - 不採用理由：(a) `.schema.lkal` の `default = 1` を Go（`core/controller`）と保護 Lean モデル（`spec/Nayutar/Esr.lean`）の両方へ三重定義することになり、[[0027]]・[[0095]] の単一情報源原則に反する。(b) `Esr.lean` の不透明葉マップ抽象を破って `"count"` キーを特別扱いすることになり、将来 `devices` や `deviceTopology` に新しい `default` が増えるたびに同じ破綻と保護モデル改定を繰り返す。(c) 根拠 1 の `EncodeUnitSpec` / `hasRetiredRecordLeaves` の破綻を解消しない。

4. **代替案 4：既存の 7 欄の `eff*` 正規化も同時に削除し、`TemplateEquivalent` を全欄厳密等価へ統一する**
   - 不採用理由：補完済み文書上では 7 欄の `eff*` は恒等写像であり実害がゼロであるのに対し、削除するとユーザー所有の `spec/Nayutar/Esr.lean:871-880` の変更、19 保護定理の再レビュー、および既存試験（`core/controller/controller_test.go:3108-3121`・`core/drt/esr_drt_test.go:6889-6891`）の書き換えが必要になる。本 ADR の目的（デバイス欄と既定値補完の意味論確定）に対して不要な保護モデル変更コストを負うため採らない。将来、別の理由で `Esr.lean` を改定する機会があればその時点で再検討してよい。

5. **代替案 5：`Objects.Get` / `Objects.List` の読み取り経路で毎回 `completeCandidate` を再適用する**
   - 不採用理由：読み取り時にストア保存値と異なる文書を合成すると、`own/` の `.defaulted` 状態（[[0030]]・[[0095]]）とオブジェクト本体の対応が崩れ、未移行の破損データを隠蔽する。またすべての List / Get 熱経路へスキーマ補完コストが乗る。デプロイ前の `ScanStoredSpecs` 検出と実行外殻の fail-closed ガードの組の方が安全で軽量である。

## 影響とトレードオフ

- **得るもの**：`TemplateEquivalent`・`ReconcileWorkload`・`WorkloadSpecRank`・`work.DeviceAllocationState` を一貫した「書き込み時補完済み文書」契約の下に統一し、ユーザー所有の `spec/Nayutar/Esr.lean`（19 保護定理）および `nayutar-drt esr` の 0 乖離を無変更で維持できる。さらに、`ExecuteWorkloadReconcile` の fail-closed ガード・`ScanStoredSpecs` の未補完検出・スキーマ同期試験により、従来は暗黙だった前提を機械的に検出・強制できる。
- **失うもの**：`Objects` を経由せずインメモリで組み立てた未補完の `work.UnitTemplate`（例：`devices/*/count` を省略したもの）を `TemplateEquivalent` や `ReconcileWorkload` へ直接渡したときの暗黙の同値扱いは得られない。直接呼び出し元（試験・シミュレーション・ツール）は補完済みテンプレートを渡すか `work.UnitTemplateSchema().Complete` を明示適用する責務を負う。また、既存 7 欄（`eff*` あり）と `Devices` / `DeviceTopology`（`lkal.Equal` のみ）の間の非対称性が docstring と試験で明示された形で残る。
- **引き受けるリスク**：(1) 将来のスキーマ改定で既存欄に新しい `default` を追加した際、デプロイ前に `ScanStoredSpecs` を走らせずに切り替えると、旧データに対して `ExecuteWorkloadReconcile` が `ErrUncompletedDocument` で fail-closed 停止する（無言のループより安全だが運用手順としてスキャン＋移行が必要）。(2) 将来 `core/wire` 経由の `Backend` や別のコントローラを追加する際、同じガードを適用し忘れると未補完文書が純粋核へ漏れる余地がある（`Backend` の契約試験で防ぐ）。(3) `work.DeviceAllocationState`（`ReconcilePlacement` 経路）側の `spec/placement/devices/*/forRequest/count` にも同じ不変条件が掛かるため、配置側ガードを忘れると対称性が欠ける。
- **今後の検証ゲート**：
  1. `core/controller` に `CheckUnitTemplateCompleted` と `ErrUncompletedDocument`（`ShouldRequeueError == false`・`IsReadFailure == false`）を実装し、`ExecuteWorkloadReconcile` の全読込箇所へ配線する。
  2. `workload.schema.lkal` と `unit.schema.lkal` の全 `default =` 宣言（`def "unit-template"` および `unit` 親所有部分木）を自動抽出し、`CheckUnitTemplateCompleted` の検査集合と 1 対 1 で一致することを検証するスキーマ同期試験を追加して通す。
  3. `count` 省略のデバイス要求を含む `workload` を `Objects` の `Create` / `Update` / `Patch` / `Apply` / `Prune` で保存し、`ExecuteWorkloadReconcile` 後に `TemplateEquivalent == true` かつ定常再調整が 0 操作となる結合試験、および未補完文書を返すスタブ `Backend` に対して `ExecuteWorkloadReconcile` が `ErrUncompletedDocument` で fail-closed 拒否する負試験を通す。
  4. `core/resource/scan.go` の `ScanStoredSpecs` に未補完既定値の検出（`!lkal.Equal(wrapper, completed)`）を追加し、単体試験で未補完保存文書が検出されることを確認する。
  5. `go test ./...` および `go test -tags drt ./core/drt`（`esr` スイート 0 乖離）、`docdag validate && docdag lint --strict` がすべて緑であることを確認する。
- **未確認事項**：
  - `TemplateEquivalent` 内で `work.UnitTemplateSchema().Complete` を呼んだ場合の正確なマイクロベンチマーク（ns/op・allocs/op）は未測定（本 ADR では [[0095]] 代替案 4 の `Decode*` + `ValidateValue` 計測を根拠の参考とした）。
  - 本 ADR の実装（`CheckUnitTemplateCompleted`・`ErrUncompletedDocument`・`ScanStoredSpecs` 拡張・スキーマ同期試験）は未着手であり、既存の `ExecuteWorkloadReconcile` 関連試験のすべてに `Objects` を迂回して未補完文書を返すスタブ `Backend` が含まれないことの実行確認も未実施（`rg` による呼び出し元の静的確認のみ）。
  - `ExecutePlacementReconcile` 側で `spec/placement/devices/*/forRequest/count` の補完済み不変条件を同様にガードするかどうかは、本 ADR の単一決定の範囲外とし後続の実装検討で確認する。

## 関連ADR

- [[0027]]：`KindSchema` の既定値補完（`schema.Complete`）と `Objects` 書き込み時のスキーマ検証を定めた前提 ADR。
- [[0030]]：葉パス所有権の `ModeApply` / `ModePrune` と `.defaulted` 状態の記録を定めた前提 ADR（未補完テンプレートによる `ModeApply` / `Prune` 破綻の根拠）。
- [[0042]]：`Statements` から推移的に import される製品 Lean モデル（`spec/Nayutar/Esr.lean`）の機械保護を定めた前提 ADR。
- [[0051]]：コントローラ SDK の純粋調整核と実行外殻の 2 層分離、および fail-closed 誤りと再投入対象の分類を定めた依存 ADR。
- [[0054]]：実 `Objects` 上での spec rank 厳密減少に「snapshot の `workload` が既定値補完済みであること」を前提として置いた依存 ADR。
- [[0095]]：LKAL スキーマ言語 0.3 採用、`.defaulted` 葉の剥がし＋再補完（`core/resource/defaulted.go`）、`Decode*` 熱経路での再検証不採用、および `ScanStoredSpecs` の枠組みを定めた関連 ADR（`proposed`）。
- [[0096]]：`def "device-request"` の `count`（`default = 1`）と `TemplateEquivalent` への `Devices` / `DeviceTopology` 組み込みを導入した依存 ADR（`proposed`）。


