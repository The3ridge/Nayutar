---
title: 葉パス所有権に宣言葉の設定と退役葉の削除を単一 CAS で行う ApplyExact 入口を追加し、workload コントローラから利用する
status: proposed
date: 2026-12-06
depends-on: ["0013", "0030", "0051", "0052", "0054", "0066", "0089"]
---

# 0094: 葉パス所有権に宣言葉の設定と退役葉の削除を単一 CAS で行う ApplyExact 入口を追加し、workload コントローラから利用する

## コンテキスト

> **注意（設計段階）**：本 ADR は設計提案（`proposed`）であり、本 ADR が定める Go・Lean 4・DRT・`clustersim` の変更はまだ一切実装していない。

現行の葉パス所有権（[[0013]]・[[0030]]・[[0052]]）は、`EntranceSpec` の宣言的書き込みを「宣言葉の設定（`Objects.Apply` / `ownership.ModeApply`）」と「自己 `.created` 退役葉の削除（`Objects.Prune` / `ownership.ModePrune`）」の 2 入口へ分離している（`core/resource/ownership/plan.go:14-17`、`core/resource/objects.go:1075-1206`）。`SelectModeForPath`（`core/resource/ownership/plan.go:444-550`）において：

- `ModeApply` は `ClassDeclaredSet` / `ClassDeclaredAdoptModified` / `ClassRetiredModifiedKnown` を `SelectCandidate` とする一方、`ClassRetiredCreatedPrunable` は `SelectDeferred` として削除を実行せず通知 `K604` を返す（`core/resource/ownership/plan.go:512-525`）。
- `ModePrune` は `ClassRetiredCreatedPrunable` を `SelectCandidate`（`ActionDelete`）とする一方、`ClassDeclaredSet`（`:454-462`）と `ClassDeclaredAdoptModified`（`:464-472`）を `SelectDeferred` とし、宣言葉の追加・更新を一切行わない。

これに対応して、workload コントローラの純粋調整核 `ReconcileWorkload`（`core/controller/workload.go:74-111`）は、子 `work.nayutar/unit` が不在なら `ActionApply`（`ExpectedRev: 0`、`:80-90`）、既存で内容が異なるなら `hasRetiredUnitOwnedFields(desiredUnitSpec, existing.Spec)`（`:241-257`、`hasRetiredContainerFields` `:259-284`）が真のとき `ActionPrune`、偽のとき `ActionApply` を発行する 2 段収束を採っている（`:93-107`）。

[[0089]]（`proposed`）が導入した対等な複数コンテナ集合 `spec/containers`（`core/work/unit.schema.lkal:111-116`：`required = true`、`min-entries = 1`、`max-entries = 32`、`unique-by = ["order"]`）は、この 2 段収束の破綻を**恒久的な停滞（permanent stall）**として露呈させた。

- **具体入力 1（単一コンテナ名の置換・同 `order` または別 `order`）**：既存子 `unit` が `spec/containers = {a: {order: 10, image: "img1"}}` を持ち、親 `workload` が `{c: {order: 10, image: "img2"}}`（または `{c: {order: 20, image: "img2"}}`）へ更新されたとする。`ReconcileWorkload` は退役コンテナキー `a` を検出して `ActionPrune` を選ぶ（`core/controller/workload.go:97-99,247-250`）。`ModePrune` は `c` を `SelectDeferred` に送って `a` のみを削除し、`deleteLeafPruneInDoc`（`core/resource/ownership/project.go:312-386`）が `spec/containers/a` と空になった `spec/containers` をボトムアップで除去する。続く `ks.validateSpec(next)`（`core/resource/objects.go:1359`）は空になった `spec/containers` に対し `envelope: malformed: spec/containers: L502 missing required field` で fail-closed 拒否する。次の reconcile パスでも同じ状態から再び `ActionPrune` が選ばれ、永久に収束しない。
- **具体入力 2（全置換＋要素数変更）**：`{a: {order: 10}}` から `{c: {order: 10}, d: {order: 20}}` への置換も、`a` の退役により `ActionPrune` が選ばれて同一の `L502` 停滞を起こす。
- **「先に `Apply`、次に `Prune`」へ順序を逆転しても救えない**：具体入力 1・2 のように新コンテナ `c` が退役コンテナ `a` と同じ `order = 10` を再利用する場合、先に `Apply` した中間状態 `{a: {order: 10}, c: {order: 10}}` は `unique-by = ["order"]` のスキーマ制約に違反して拒否される。

より一般に、`min-entries`・`unique-by`・相互排他・項目間不変条件といったスキーマ制約を持つ任意の種別において、「宣言葉の書き込み」と「退役葉の削除」の間に**正当な中間状態が 1 つも存在しない遷移**が必然的に生じる。2 回の独立した `Txn` に分ける収束方式自体が不健全である。

本 ADR はプロジェクトオーナーの決定を記録する。既存の `Objects.Apply`（非削除保証）と `Objects.Prune`（削除専用）を維持したまま、1 回の CAS `Txn` で「アクタが宣言する葉の設定」と「アクタが所有する退役 `.created` 葉の削除」を原子的に行う新入口を追加し、workload コントローラをこの単一入口へ移行する。

## 決定

> 本決定は設計（`proposed`）であり、以下に示すコード・Lean モデル・DRT・試験は未実装である。

### 1. 新入口 `Objects.ApplyExact` とその書き込み契約

新入口の名前は、既存 `ApplyOptions` に真偽値フラグを足す案ではなく、独立メソッド **`Objects.ApplyExact`**（純粋核は `ownership.ModeApplyExact`・`ownership.PlanApplyExact`、ワイヤ層は `PUT /t/{tenant}/o/{group}/{kind}/{name}/apply-exact`）を採用する。

- **独立入口を選ぶ理由**：
  1. [[0013]] 決定 4 および保護定理 `apply_never_deletes_leaves`（`spec/Nayutar/Statements/Ownership.lean:108-110`）が定める「`Objects.Apply` は葉を一切削除しない」という契約を型・入口名・HTTP ルートの水準で不変に保てる。
  2. 退役葉の削除には `PermDelete | PermOwn` が必要であり（[[0030]] 決定 2）、`ControllerScope.Writes`（`VerbApplyExact`）・`InScope`・HTTP/2 ルート・将来の認可ポリシーおよび監査ログで「削除を伴う宣言適用」を明示的に区別できる。
  3. 作成専用前提 `CreateOnly: true`（[[0052]] 決定 3）は不在作成専用の `Objects.Apply` に閉じ込め、意味の混線を避けられる。

`Objects.ApplyExact` の契約を [[0052]] と同一の様式で次のとおり定める（`Objects` の書き込み入口は 10 入口から 11 入口へ拡張される）。

1. **入力と前提条件**：
   - シグネチャは `Objects.Apply` / `Objects.Prune` と同一の `(ctx context.Context, principal identity.Principal, declaration lkal.Record, opts ApplyOptions) (ApplyResult, error)` とする（`core/resource/objects.go:1041-1045,1075,1154`）。
   - `opts.CreateOnly == true` は `K101`（`CodeInvalidInput`, `Path: "createOnly"`）で即座に拒否する（`Objects.Prune` の `core/resource/objects.go:1155-1161` と同じ。不在作成専用は `Objects.Apply` が担う）。
   - `opts.ExpectedOwnerRev < 0` は `K101`（`Path: "ownerRevision"`）で拒否する。`opts.Expect`（文書トークン）と `opts.ExpectedOwnerRev` は `Apply` / `Prune` と同じ規則で検証する。
   - 主体の検証（[[0093]] の `K401`・テナント・トラストドメイン検査）、封筒の同一性検証、LKAL 正規化、登録済み `KindSchema` 検索、`ScopeResolver` による `(ActorID, Scope)` 解決をストア読み取り前に行う。
2. **対象不在時の扱い（[[0052]] 決定 2 と整合）**：
   - `declaration` に `meta/revision` が付いているとき、対象が不在なら `&envelope.Error{Kind: envelope.ErrConflict, Path: "meta/revision"}`（ワイヤ 409 `casConflict`）を返す（`core/resource/objects.go:1131-1138,1196-1202` と同一）。
   - `declaration` に `meta/revision` が無く対象が不在のときは、`Apply` の不在作成経路 `applyCreate`（`core/resource/objects.go:1208-1299`）と同一に処理する（`opts.ExpectedOwnerRev != 0` は `K201`、`opts.Expect != ""` は `K203`、`ownership.Create`、[[0088]] の `ks.validateMeta`、`ks.validateSpec`、`checkRefs`、全宣言葉を `Origin = .created`・補完既定値を `.defaulted` として単一 `Txn` で作成し、`Created: true`・HTTP `201 Created` を返す）。
3. **純粋計画核 `ownership.PlanApplyExact`（`ModeApplyExact`）**：
   - `SelectModeForPath`（`core/resource/ownership/plan.go:444-550`）へ `ModeApplyExact = 3` を追加する。各 `StateClass` の選択結果は次のとおり固定する：
     - `ClassOutsideDomain`・`ClassConverged` → `SelectNoOp`（`ActionNone`, `PermNone`）
     - `ClassDeclaredSet` → `SelectCandidate`（`ActionSet`, `PermSet | PermOwn`）
     - `ClassDeclaredAdoptModified` → `SelectCandidate`（`ActionAdoptModified`, `PermOwn`）
     - `ClassDeclaredConflict` → `SelectBlocker`（`ActionNone`, `PermNone`：`K201`・`K202`/`K302`・`K203`・`K206`・`K301`）
     - `ClassDeferredUntilRelease` → `SelectDeferred`（`ActionNone`, `PermNone`：自己 `.modified` 退役葉との構造重なりは既存どおり `K603` で 2 段評価を維持）
     - `ClassRetiredModifiedKnown` → `SelectCandidate`（`ActionUnmanage`, `PermOwn`）
     - `ClassRetiredModifiedUnknown` → `SelectBlocker`（`ActionNone`, `PermNone`：`K301`）
     - `ClassRetiredCreatedAbsent` → `SelectCandidate`（`ActionClearRecord`, `PermOwn`）
     - `ClassRetiredCreatedPrunable` → `SelectCandidate`（`ActionDelete`, `PermDelete | PermOwn`；`K604` は発行しない）
     - `ClassRetiredCreatedAnomaly` → `SelectBlocker`（`ActionNone`, `PermNone`）
     - `ClassMigrationRequired` → `SelectBlocker`（`ActionNone`, `PermNone`：同一パス系譜での葉↔レコード型変更は既存どおり `K204`）
   - Stage 4（`AuthorizePath`）は `SelectCandidate` となった**書き込む葉（`ActionSet`：`PermSet | PermOwn`、`ActionAdoptModified`：`PermOwn`）と削除・解除する葉（`ActionDelete`：`PermDelete | PermOwn`、`ActionUnmanage` / `ActionClearRecord`：`PermOwn`）の双方**を `Scope` で検査する。1 パスでも不足があれば `K401`（`DecisionPolicyDenied`）となり、Stage 5（`GateBatch`）の All-or-Nothing でバッチ全体をブロックする。
   - **他アクタ所有葉と `K201`・残存する恒久停滞（`L502`）**：他アクタが所有する葉はアクタ `A` の評価集合 `M_A(d, σ)` の退役集合に含まれず（`core/resource/ownership/plan.go:753-764`）、`ApplyExact` が他アクタ所有葉を削除することは決してない。宣言葉が他アクタ所有葉と同一パス・真の先祖・真の子孫で重なれば、`Apply` と同様に `K201`（`CodeOwnershipConflict`）を報告し、Stage 5 により本体も所有権も一切変更せず拒否する。一方、**退役するコンテナ（例：`spec/containers/a`）の配下に他アクタ所有葉（例：管理者が追加した `spec/containers/a/env/X`）が残存している場合**、`PlanApplyExact` 自体は他アクタ葉に触れずに自己 `.created` の必須欄（`spec/containers/a/order`・`spec/containers/a/image`、`core/work/unit.schema.lkal:34-44`）を削除する。他アクタ葉が残るため `deletePruneSubRec`（`core/resource/ownership/project.go:360-386`）は `spec/containers/a` レコードを除去せず、必須欄を欠いた退役レコードが `NextDoc` に残る。この結果、書き込みは `K201` ではなく続く `ks.validateSpec(next)`（`core/resource/objects.go:1359`）により **`envelope: malformed: spec/containers/a/image: L502`** で fail-closed 拒否される（`o/`・`own/` ともに無変更）。この停滞は `ApplyExact` では解消されず、他アクタが当該葉を削除・`Release` するか、運用者が介入するまで継続する（決定 6 参照）。
   - **文書・所有権遷移の適用順とボトムアップ空レコード除去・`.defaulted` 葉**：
     - 宣言葉と自己 `.created` 退役葉の任意の重なりは Stage 2 で `ClassMigrationRequired`（`K204`）として必ずブロックされるため（`core/resource/ownership/plan.go:193-209,376-400,788-805`）、Stage 5 を通過した `ActionSet` の葉集合と `ActionDelete` の葉集合は互いに素かつ接頭辞非交である。
     - 適用ループ（`core/resource/ownership/plan.go:839-868`）では、`ModeApplyExact` の決定論性と共有親レコードの保全のため、**第 1 段で `ActionSet`・`ActionAdoptModified` を適用し、第 2 段で `ActionDelete`・`ActionUnmanage`・`ActionClearRecord` を適用する**。
     - `ActionDelete` は既存の `deleteLeafPruneInDoc`（`core/resource/ownership/project.go:312-414`）により、空になった中間レコードまたは `.defaulted` 葉のみが残った中間レコードをボトムアップで除去し（`spec/**` の深さ 2 以上、および全ラベル削除時の `meta/labels`；トップレベル `spec = {}` は維持）、除去された中間レコード配下の孤立 `.defaulted` 記録も `NextState` から削除する。第 1 段で新葉が先に設定されているため、`spec/containers` のような共有親マップは全コンテナ置換（`{a}` → `{c}`）でも空にならず、コンテナ名（`a` と `c` の辞書順）に依存しない同一の結果を与える。
     - 既存の `.defaulted` 葉は、宣言葉で上書きされれば `.owned(actor, .created)` へ遷移し（`core/resource/ownership/plan.go:302-313`）、退役した任意既定値欄は `PlanApplyExact` 後の `ks.completeCandidate(planRes.NextDoc)` と `ownership.MarkCompletedDefaults`（`core/resource/objects.go:1351,1362`）によってスキーマ既定値が再実体化され `.defaulted` として記録される。
4. **単一 `Txn`・CAS・無変化省略・結果不明 `K502`・ワイヤ層**：
   - `applyExisting`（`core/resource/objects.go:1301-1417`）の単一パイプラインを共有し、`envelope.Update` による不変／サーバ管理 `meta` の先行検査 → `PlanApplyExact` → `ks.completeCandidate` → `envelope.Update` → `ks.validateSpec` → `MarkCompletedDefaults` → `checkRefs` の順に実行する。
   - **無変化検出（no-op）**：`!envChanged && !ownChanged`（`core/resource/objects.go:1368-1380`）のときは `Store.Txn` を一切発行せず、リビジョンも所有権リビジョンも進めずに現在の `old`・`ownModRev`・非ブロッキング診断を返す。
   - **単一 CAS `Txn`**：`o/` の `ModRev`、`own/` の `ModRev`、および新規追加された参照先の `ModRev` を比較条件とし、1 回の `Txn` で `o/`（`envChanged` のときのみ）・`own/`（`ownChanged` のときのみ）・`ref/` 逆参照索引の差分を原子的に更新する。比較失敗時は `&envelope.Error{Kind: envelope.ErrConflict, Path: "meta/revision"}` を返し、暗黙の再試行は行わない。
   - **結果不明 `K502` と読み取り失敗の分離（[[0052]] 決定 1）**：`Store.Txn` が誤りを返したときは `store.ErrTooLarge`・`store.ErrInvalidArgument`・`tenant.ErrFenced` の 3 除外を除きすべて `K502`（`CodeIndeterminateOutcome`、原因ラップ付き）を返す。`Txn` 前の読み取り失敗および `Txn` 前の `ctx.Err()` は `ErrReadFailed` で返す。
   - **HTTP/2 ワイヤ層（`core/wire`）**：`PUT /t/{tenant}/o/{group}/{kind}/{name}/apply-exact` と `wire.Client.ApplyExact` を追加する。許可クエリ引数は `expect`・`ownerRev` のみ（`createOnly` や未知引数は `400`、`K101`）。応答は `201 Created`（`res.Created`）または `200 OK` に `Nayutar-Owner-Revision` ヘッダを付与し、誤り写像は `apply` / `prune` と完全に揃える。

### 2. 既存の `Apply` と `Prune` との関係

`Objects.Apply` と `Objects.Prune`（および `PUT .../apply`・`POST .../prune`・`ownership.PlanApply`・`ownership.PlanPrune`）は削除せず、意味論も変更しない。3 入口の使い分けは次のとおり定める。

- **`Objects.Apply` を使う場面**：
  1. `ApplyOptions{CreateOnly: true}` による不在オブジェクトの作成専用書き込み（[[0052]] 決定 3）。
  2. 人手・CLI・補助ツールによる保守的な加算適用（[[0013]] 決定 4）：葉を削除しない保証（`apply_never_deletes_leaves`）の下で宣言葉を反映し、退役 `.created` 葉は `K604` で確認してから別手順で消したいとき。
  3. 呼び出し元が自分の所有葉の一部だけを送る場合、または `PermDelete` を持たない `Scope` の場合（例：`ReconcilePlacement` の配置書き込み）。
- **`Objects.Prune` を使う場面**：
  1. 2 段ワークフローで `K604` 確認後に退役 `.created` 葉のみを明示的に削除するとき。
  2. 新規葉の設定を一切伴わない純粋な所有部分木の消去（例：`ReconcilePlacement` が退避先ノード不在時に空宣言で `spec/placement/**` を消去する経路、`spec/Nayutar/Esr.lean:942-947`）。
- **`Objects.ApplyExact` を使う場面**：
  - 担当範囲の完全な目標状態を毎回計算する宣言的コントローラ（まず workload コントローラ）や宣言的クライアントが、スキーマ制約を跨いで宣言葉の設定と退役葉の削除を 1 回の原子遷移で収束させたいとき。

### 3. コントローラ SDK と workload コントローラの変更

1. **純粋調整核（`core/controller/reconciler.go`・`workload.go`・`scope.go`・`rank.go`）**：
   - `ActionKind` に `ActionApplyExact`（文字列表現 `"applyExact"`）を、`Verb` に `VerbApplyExact`（`"applyExact"`）を追加する（`core/controller/reconciler.go:19-43`、`core/controller/scope.go:25-68`）。
   - `ReconcileWorkload`（`core/controller/workload.go:79-111`）は、子 `unit` が不在のときは引き続き `ActionApply`（`ExpectedRev: 0`）を発行し、**子 `unit` が存在して親所有部分木が目標と異なるときは、退職葉の有無で分岐せず常に単一の操作種別 `ActionApplyExact`**（`ExpectedRev: existing.Revision`、`Spec: &specCopy`）を発行する。
   - **退役欄検出関数の廃止**：`hasRetiredUnitOwnedFields`（`core/controller/workload.go:241-257`）および `hasRetiredContainerFields`（`:259-284`）は、`ActionApply` と `ActionPrune` の分岐のためだけに存在していたため**削除する**。どの葉を設定しどの自己 `.created` 葉を削除するかの計算は、所有権核 `ownership.PlanApplyExact` に一元化する。
   - **1 手収束の範囲限定**：`ActionApplyExact` による 1 手収束が成り立つのは、**対象 `unit` の親所有部分木（`spec/owner`・`spec/containers/**`・`spec/runtimeClass`・`spec/restart`・`spec/stopGraceMs`・`spec/backoffBaseMs`・`spec/backoffMaxMs`・`spec/backoffResetMs`・`spec/refs/**`）に属するすべての葉が、当該コントローラアクタの `.created` 葉または `.defaulted` 葉のみで構成され、かつ同一パス系譜の葉↔レコード構造変更（`K204`）を含まない場合**に限る。自己 `.modified` 退役葉の重なり（`K603`）、`K204`、および親所有部分木配下に他アクタ所有葉が混在する場合は 1 手では収束しない（決定 6 参照）。
   - **収束 rank（`WorkloadSpecRank`、`core/controller/rank.go:60-100`）の改定方針**：他アクタ（例：管理者の `Update`）が存続コンテナ配下に葉（`spec/containers/a/env/X`）を追加した状態で `workload` が `a` の `image` を変更すると、`ApplyExact` は `image` を更新しつつ他アクタ葉 `env/X` を保持する。このときストア（`o/`）は変化して版が進むが、`unitOwnedSpecMatches` は偽のまま（`hasRetiredUnitOwnedFields` も真のまま）であるため、単純な `2 * (badDesired + surplus)`（`2 → 2`）も現行の `2 * (badDesired + retiredDesired + surplus)`（`4 → 4`）も厳密減少せず、[[0054]] の主契約（「ストアを変える書き込みは spec rank を厳密に減らす」）に反する。ここで [[0054]] の前提へ「親所有部分木に他アクタ所有葉が無い」を足す案は、[[0054]] の契約と [[0066]] の実行時監視を弱める（[[0066]] 決定 7(i)「監視を黙って緩めない」に反する）ため**採らない**。代わりに**案 (i)（他アクタ葉を含む親所有部分木の差分を葉単位で数える rank への改定）**を採用し、[[0054]] の前提を弱めずに単調性を保つ：
     - 各所望 `unit`（`0 ≤ i < replicas`）について、不在なら重み 1（`absentDesired`）、既存なら親所有部分木上の葉単位差分 **`leafDiffCount(desiredSpec, u.Spec) = missingOrDifferentDesiredLeaves + extraNonDefaultLeaves`** を数える（`missingOrDifferentDesiredLeaves` は既定値補完済み `desiredSpec` の葉のうち `u.Spec` に不在または実効値が異なる葉数、`extraNonDefaultLeaves` は `u.Spec` の親所有部分木にのみ存在する余剰／退役葉数。退役マウント内の `type` のようにスキーマ既定値を持つ葉は実効値が既定値 `"bind"` と異なるときのみ 1 と数え、`completeCandidate` による既定値再実体化でも厳密減少させる）。
     - `WorkloadSpecRank(d, units) = 2 * (absentDesired + sum_u leafDiffCount(desiredSpec, u.Spec) + surplus)` とする。係数 2 により `wlStatusBad ∈ {0, 1}` を引き続き上回り、`WorkloadSpecRank == 0 ↔ badDesired == 0 ∧ surplus == 0` も保つ。
     - これにより、(a) 他アクタ葉が無い `unit` は 1 回の `ApplyExact` で `2k → 0` へ減り、(b) 存続コンテナ配下に他アクタ葉 `env/X` が混在していても `image` 更新や自己 `.created` 退役葉削除など `o/` を変える任意の `ApplyExact` 書き込みで `leafDiffCount` が少なくとも 1 減って rank が厳密減少する（例：`4 → 2`）。続く再調整パスでは `!envChanged && !ownChanged` の no-op となりストアを変えないため違反しない。（なお、事前の `Adopt` 等で作られた自己 `.modified` 葉の `ActionUnmanage` のように `o/` を変えず `/own/` のみを更新するメタデータ専用遷移は `o/` ベースの rank では観測されないが、これは現行の `Apply` / `Prune` と同一の境界である。）
2. **`InScope`・`ControllerScope`・`ScopesDisjoint`（`core/controller/scope.go`）**：
   - `InScope`（`core/controller/scope.go:203-345`、書き込み境界 `:266-330`）は `VerbApplyExact` に対し、(a) `Entrance == EntranceSpec`、(b) `WritePerm{Group, Kind, EntranceSpec, VerbApplyExact}` の所持、(c) `OwnershipScopes[gk]` が非空の `PermDelete` 規則を持つこと（`VerbPrune` の `:295-307` と同一）、(d) `Declaration` / `LeafPaths` に現れる全宣言葉に対して `PermSet | PermOwn` を満たすこと、および `Declaration` が非空または `LeafPaths` が指定されることを検査する。あわせて、実際に削除される退役葉の権限（`PermDelete | PermOwn`）は実行側 `ownership.PlanApplyExact` の Stage 4 が全対象葉に対して fail-closed で強制する（`WorkloadUnitScope()` の全 9 規則はいずれも `PermRegular = PermSet | PermDelete | PermOwn` を持つ、`core/work/schemas.go:151-161`）。
   - `WorkloadControllerScope`（`core/controller/scope.go:555-575`）の `Writes` は、`work.nayutar/unit` について `VerbApply`（不在作成用）・`VerbApplyExact`（既存収束用）・`VerbDelete`（余剰削除用）とし、使わなくなった `VerbPrune` を外して最小権限とする。`UnitPlacementControllerScope`（`:581-604`）は不変とする。
   - `ScopesDisjoint`（`:474-508`）は `VerbApplyExact` を `VerbApply` / `VerbPrune` と同様に `OwnershipScopes` の非交性検査へ通す。`WorkloadUnitScope()` と `PlacementUnitScope()` の非交性は不変である。
3. **コントローラ SDK の RoC 契約と `KindCasConflict`（`core/controller/roc.go`）**：
   - 従来の 5 入口 RoC 契約（`CheckThenApply` `:743-832`・`CheckThenPrune` `:834-908`・`CheckThenUpdateStatus` `:910-984`・`CheckThenPatchStatus` `:986-1073`・`CheckThenDelete` `:1081-1157`、計 `core/controller/roc.go:743-1157`）を **6 入口**へ拡張し、**`CheckThenApplyExact`** と `Backend.ApplyExact`（`core/controller/roc.go:344-355`）を追加する（既存 5 入口はそのまま維持する）。
   - `CheckThenApplyExact` は既存オブジェクト前提の RoC として `meta/revision = latest.ModRev` かつ `ApplyOptions{ExpectedOwnerRev: 0, Expect: ""}` で `Backend.ApplyExact` を呼ぶ。
   - 失敗処理は既存の `ClassifyWriteError`（`core/controller/roc.go:50-61`）をそのまま共有する：
     - `KindCasConflict`（`resource.IsTransientCASConflict` / `wire.IsCasConflict`；対象が並行削除されて版付き `ApplyExact` が `meta/revision` 版競合を返した場合も含む）は、有界ジッタ付きバックオフの後に手順 1 の最新再読込＋`recomputeForUnit(..., ActionApplyExact)` へ戻る（対象が消えて `ReconcileWorkload` が `ActionApply` 作成を返す状態へ変わっていれば `ok = false` で安全に打ち切り、次パスで作成する）。
     - `K502` は即座に手順 1 の最新再読込＋冪等性判定へ戻る。
     - `K101`–`K401`・スキーマ／封筒／参照誤り・`ErrOutOfScope` 等の fail-closed 誤りは 0 回で返却し、`SpecFailureReasons` / `ConditionUnitsReconciled` に記録する。
     - `ErrReadFailed` / コードなし 503 は `IsReadFailure` としてその場で再試行せず `RunnerCore`（[[0069]]）のバックオフ再投入に委ねる。
   - `ExecuteWorkloadReconcile`（`core/controller/roc.go:1284-1565`、`specActions` ループ `:1375-1471`・status 再計算 `:1535`）は `ActionApplyExact` を `CheckThenApplyExact` へ配線する（`ActionPrune` 分岐は `ReconcileWorkload` から到達しなくなるため整理する）。

### 4. 形式仕様（Lean 4）・保護定理・差分ランダム試験（DRT）

1. **変更する Lean モデル（いずれも [[0042]] のユーザー所有ファイル）**：
   - **`spec/Nayutar/Ownership.lean`・`spec/Nayutar/Statements/Ownership.lean`・`spec/comparator.json`**：
     - 現行の `Ownership.lean:11` と `Statements/Ownership.lean:9` は外部パッケージ `Kisage` から 2 値の `Mode`（`.apply`・`.prune`）を直接 `open` している。外部パッケージ `Kisage` は変更せず、`Nayutar.Ownership` 内に 3 値の `PlanMode`（`.apply`・`.prune`・`.applyExact`）を定義して `selectModeKind`（`:622-642`）・`planLeaf`（`:738`）・`planMulti`・`stepPlanMode`・`CASAction`（`:1465-1490`）へ拡張する。
     - **`Statements/Ownership.lean` の `(mode : Mode)` を取る保護定理 7 件すべてを 3 値 `PlanMode` 上の主張へ書き直す**（`Statements/Ownership.lean:9` の `open Kisage` から `Mode` を外す）：
       1. `plan_scope_and_frame`（`Statements/Ownership.lean:11-18`、`:12`）
       2. `plan_no_structure_destruction`（`:20-24`、`:21`）
       3. `prune_conservative_deletion`（`:26-37`、`:27`；`:29` の `mode = .prune` を `mode = .prune ∨ mode = .applyExact` へ一般化し、削除の安全条件を `.applyExact` でも証明する）
       4. `plan_no_silent_overwrite`（`:39-55`、`:39`）
       5. `apply_fixed_point`（`:57-76`、`:59`）
       6. `plan_deterministic`（`:78-85`、`:80` の `(m₁ m₂ : Mode)`）
       7. `planMulti_foreign_frame`（`:112-120`、`:114`）
     - **2 値 `Kisage.Mode → PlanMode` への強制変換（`Coe` 等）による迂回は実現として不可とする。** 2 値 `Mode` のまま主張を残すと、frame・権限・無断上書き防止・構造破壊防止の保護定理が `.applyExact` を一切覆わないまま緑になってしまうためである。
     - `apply_never_deletes_leaves`（`:108-110`）は `PlanMode.apply` 上でそのまま不変に保つ。`cas_step_preserves_invariant`（`:133-136`）・`cas_trace_invariant`（`:138-141`）・`cas_conflict_unchanged`（`:143-146`）・`cas_atomic_pair`（`:148-157`）は `CASAction.applyExact` の追加により主張の意味が拡張される。これら主張と `Ownership.lean` はユーザー所有ファイルであり、ユーザーのみが変更する。
   - **`spec/Nayutar/Esr.lean`**（ユーザー所有）と **`spec/Nayutar/Proofs/Esr/*.lean`**（エージェント編集可）：
     - `Esr.lean` に `Verb.applyExact`・`ActionKind.applyExact`（`:107-138`）を追加し、`inScope`・`workloadControllerScope`・`wlUnitAction`（`:813-832`）・`wlRecomputeAction`（`:1555-1591`）を `.applyExact` へ更新する。
     - `applyUnitOwnedSpec` / `pruneUnitOwnedSpec`（`:1180-1238`）を単一ステップの `applyExactUnitOwnedSpec`（親所有欄を目標値で置換しつつ sibling 所有の `placement` を保持）へ置き換え、`hasRetiredUnitOwnedFields`（`:697-707`）および `retiredDesiredCount`（`:1426-1435`）を削除し、`workloadSpecRank`（`:1455-1456`）を Go の決定 3.1 と同一の葉単位差分カウント式 `2 * (absentDesiredCount d units + desiredUnitsLeafDiffSum d units + surplusCount d units)` へ更新して [[0066]] の DRT 対照を維持する。
     - **抽象化ギャップの明示**：`Esr.lean` は閉じた 2 層系（`workload` と `unit-placement`）の抽象モデルであり、親所有部分木配下の葉単位 `OwnerState` や任意の第三者アクタを持たないため、`applyExactUnitOwnedSpec` は親所有欄を目標値で丸ごと置換する。一方、実 Go の `Objects.ApplyExact`（`ownership.PlanApplyExact`）は親所有部分木配下の他アクタ所有葉を保持する。この意図的な抽象化ギャップは、`esr` DRT ではなく下の **`ownership` DRT（存続コンテナ配下・退役コンテナ配下の他アクタ所有葉ケース）** と実 `Objects` 結合試験・`spec_rank_test.go`（決定 5.2・5.3）で塞ぐ。
     - **`spec/Nayutar/Statements/Esr.lean` の 19 保護定理（`:1-170`）は主張文のテキスト自体は変わらないが、主張が import・参照する定義（`:68` の `scopesDisjoint`・`workloadControllerScope`、`:153-168` の `reconcileWorkload`・`reconcilePlacement`・`inScope`、および `:36-151` の `Spec`・`OpenWorkloadSpec`・`Next`・`WorkloadGuarantee`・`workloadMatched` 等）が変わるため、主張の意味は変わる。** `spec/AGENTS.md` の規則どおり、`lake comparator` は import 先定義の差を検出しないため、これを「主張の変更」として扱い、ユーザーの明示的なレビューと `Esr.lean` 適用、および証明追従後の `cmd/check-protected-theorems`・`lake comparator` 通過を必須とする。
   - **`spec/Nayutar/Patch.lean`**：変更しない（命令的 Patch 核であり `ApplyExact` と独立）。
2. **差分ランダム試験（`core/drt`）**：
   - **`ownership` DRT**（`core/drt/ownership_drt_test.go`・`spec/Nayutar/Drt/Ownership.lean`）：`ModeApplyExact` / `PlanApplyExact` / `CASAction.applyExact` のケースを追加し、設定＋削除の同時遷移・他アクタ `K201` 非削除・`K204`・`K603`・`K401`（`PermDelete` 欠如 / `PermSet` 欠如）・`.defaulted` と空レコード除去・無変化に加え、上記 `Esr.lean` との抽象化ギャップを覆うゲートとして **存続コンテナ配下に他アクタ所有葉があるケース**（コントローラ葉のみ更新し他アクタ葉を保持）と **退役コンテナ配下に他アクタ所有葉があるケース**（コントローラの自己 `.created` 葉を削除しつつ他アクタ葉が `planMulti` 結果に残る挙動）を Lean モデルと照合する。
   - **`esr` DRT**（`core/drt/esr_drt_test.go`・`spec/Nayutar/Drt/Esr.lean`）：`"applyExact"` のワイヤ符号化、更新後の `reconcileWorkload`・`inScope`・`scopesDisjoint`・葉単位差分 `workloadSpecRank` を同期し、既知モデル乖離 0 件を維持する（純粋核出力と rank の照合であり、他アクタ葉の保持は `ownership` DRT が担う；実 `lake` 照合は CI で実行）。
   - **`patch` DRT**（`core/drt/patch_drt_test.go`）：変更しない。
3. **ユーザー所有ファイルの変更規律**：
   - `spec/Nayutar/Ownership.lean`・`spec/Nayutar/Statements/Ownership.lean`・`spec/Nayutar/Esr.lean`・`spec/comparator.json` はすべてユーザー所有ファイルである（[[0042]]・`AGENTS.md`）。エージェントはこれらを直接編集せず、リポジトリ外パッチとして用意し、ユーザーのレビューと適用を経て証明と DRT を追従させる。

### 5. 検証ゲート（実装時に満たすべき試験一式）

本 ADR の実装完了を宣言するには、次の検証をすべて通過させる。

1. **純粋所有権核の単体試験（`core/resource/ownership`）**：
   - `SelectModeForPath(..., ModeApplyExact)` の全 11 行、`ActionSet` 先行＋`ActionDelete` 後行の辞書順非依存性（`a → c` と `c → a`；等価判定はフィールド順序のバイト一致ではなく、結果文書の **`lkal.Equal`** と所有状態の **`Equal`**、および `EnvChanged` / `OwnChanged` / 診断列の一致で行う）、他アクタ所有葉の非削除と `K201` ブロック、`K204` / `K603`、`PermDelete` または `PermSet` 欠如時の `K401`、`.defaulted` のみ残った中間レコードのボトムアップ除去、無変化（`!EnvChanged && !OwnChanged`）。
2. **ストア結合・ワイヤ層試験（インメモリおよび `-tags etcd` 3 メンバー etcd）**：
   - `work.nayutar/unit`（`0.2` スキーマ）における**全コンテナ集合置換シナリオ 3 種**：
     1. `{a (order=10)}` → `{c (order=10)}`（**同一 `order` 再利用**：`L502` も `unique-by = ["order"]` 違反も起こさず 1 回の `Txn` で完了）
     2. `{a (order=10)}` → `{c (order=20)}`（**異なる `order` への全置換**）
     3. `{a (order=10)}` → `{c (order=10), d (order=20)}`（**1 → 2 コンテナへの全置換＋`order` 再利用**）
   - 他アクタ（`unit-placement`）が所有する `spec/placement/**` が全コンテナ置換で一切変更されないこと、および `spec/placement/**` を宣言に含めた `ApplyExact` が `K201` で原子的に失敗すること。
   - **退役コンテナ配下に他アクタ所有葉がある fail-closed シナリオ**：他アクタが `spec/containers/a/env/X` を所有する状態で `{a}` → `{c}` へ `ApplyExact` したとき、`K201` ではなく **`envelope: malformed: spec/containers/a/image: L502`** で fail-closed 拒否され、`o/`・`own/` ともに無変更であることを確認する。
   - [[0052]] 整合：`Txn` 失敗時 `K502`（3 除外除く）、`Txn` 前読取失敗時 `ErrReadFailed`、版付き不在時 `envelope.ErrConflict`（`meta/revision`）、`CreateOnly: true` 時 `K101`、無変化時のリビジョン不変、`spec/refs` 全置換時の `ref/` 逆参照索引の原子的更新、および `core/wire` の `PUT .../apply-exact` 試験。
3. **コントローラ SDK 試験（`core/controller`、インメモリおよび `-tags etcd`）**：
   - `ReconcileWorkload` + `ExecuteWorkloadReconcile` で上記 3 種の全コンテナ置換シナリオが（親所有部分木に他アクタ葉が無い前提で）各 `unit` あたり 1 回の `ApplyExact` で収束すること、`CheckThenApplyExact` の `KindCasConflict` 再試行（並行変更・並行削除）と `K502` 冪等再読込、`InScope` の `PermDelete` 欠如／範囲外拒否。
   - 退役コンテナ配下に他アクタ所有葉（`spec/containers/a/env/X`）がある状態で `ExecuteWorkloadReconcile` を実行したとき、`L502` で fail-closed 拒否されてストアを変更せず、`ConditionUnitsReconciled` へ記録されること。
   - `core/controller/spec_rank_test.go` の [[0054]] 単調性試験へ、従来の別ワークロード所有 `unit`（`other-0`、`:962-975`）に加えて、**親所有部分木（`spec/containers/a/env/X`）に他アクタ所有葉が混在するケース**を追加し、(a) `image` 変更や自己 `.created` 退役葉削除を行う `o/` 変更 `ApplyExact` で新 `WorkloadSpecRank`（葉単位差分カウント）が厳密減少すること（例：`4 → 2`）、(b) 続く再調整パスが no-op（リビジョン不変）となって違反しないことを検証する。
4. **`clustersim` シナリオ（`core/sim/clustersim`）**：
   - `workload` と `unit-placement` の 2 コントローラが並行動作し、古いキャッシュ・注入 CAS 競合・`K502` の下で稼働中ワークロードのコンテナ集合を全置換（`{a}`→`{c}` 同 `order` および `{a}`→`{c,d}`）するシナリオを追加し、回復フェーズでの静止収束、`WorkloadSpecRank` 単調減少、範囲外試行 0 件、`spec/placement/**` の保全を確認する。
5. **変異コントロール（mutation controls）**：
   - `ModeApplyExact` で `ActionDelete` を `SelectDeferred` へ落とす、または他アクタ葉を削除する変異が `ownership` DRT・単体試験で即座に落ちること。
   - `ReconcileWorkload` を一時的に `ActionPrune` 分岐へ戻す変異が `{a}`→`{c}` シナリオで `L502` 失敗として即座に検出されること。
   - ユーザーによる Lean パッチ適用後、`(cd spec && lake build)`・`cmd/check-protected-theorems`・`(cd spec && lake comparator)`・`scripts/tests/test-comparator-rejections.sh` および CI の `drt.yml`（`ownership`・`esr`）・`store-etcd` が通過すること。

### 6. 本 ADR のスコープ外・既知制約

- 既存 `Objects.Apply`・`Objects.Prune` の廃止や意味変更。
- Kubernetes の `force=true` / `--force-conflicts` に相当する他アクタ所有葉の強制上書き（[[0013]] 決定 3 により引き続き禁止）。
- **残存する恒久停滞（既知制約）**：退役するコンテナの配下に他アクタ所有葉（例：`spec/containers/a/env/X`）が残存する場合、`ApplyExact` は他アクタ所有葉を保持したまま自己 `.created` 必須欄（`order`・`image`）のみを削除するため、不完全な退役コンテナレコードが残り、`K201` ではなく **`envelope: malformed: spec/containers/a/image: L502`** で fail-closed 拒否される。本 ADR はこれを自動解消しない。解消には他アクタによる当該葉の削除・`Release`、または運用者の介入が必要である。
- `ReconcilePlacement` の `ActionApply` / `ActionPrune` 変更（`spec/placement` は任意欄であり空集合の中間状態が存在しない問題がないため）。
- `K204`（同一パス系譜での葉↔レコード構造変更）や `K603`（自己 `.modified` 退役葉の重なり）の 1 手解決（明示的 `Release` を維持）。
- ノード実行面 `core/node.Runner` での稼働中コンテナの in-place 更新（[[0089]] 決定 4.3 のとおり後続 ADR）および `InScope` のサーバ境界強制（[[0051]] 決定 2・7）。
- 外部パッケージ `Kisage` の Lean 定義変更。

### 7. 改める既存の決定

本 ADR が既存の `accepted` ADR の各条項に対して「維持」「拡張」「置換」のどれを行うかを条項単位で明示する。`accepted` の ADR の既存行は書き換えられないため（`AGENTS.md`「決定記録（DocDag）」5）、**置換**に当たる条項を実現・承認するときは、当該条項を明示的に改める `supersedes` 関係または後続の改定 ADR を用いる必要がある。

1. **[[0013]] 決定 4**（`apply` と `prune` の分離および `Origin = Created` 限定削除）：
   - **維持**：既存の `apply`（非削除）と `prune`（削除専用）の分離、および自動削除対象を `Origin = Created` の葉のみに限定する原則。
   - **拡張**：両操作の分離を保ったまま、1 回の CAS `Txn` で宣言葉の設定と自己 `.created` 退役葉の削除を原子的に行う第 3 の独立入口 `ApplyExact` を追加する。
2. **[[0052]] 決定 1・決定 2・決定 3**（全 10 書き込み入口の `K502` / `ErrReadFailed`、版付き不在時の版競合、`CreateOnly`）：
   - **維持**：3 除外（`ErrTooLarge`・`ErrInvalidArgument`・`ErrFenced`）、`K502` と `ErrReadFailed` の分離、決定 3 の `CreateOnly: true`（`Apply` 専用）。
   - **拡張**：決定 1 が列挙する 10 書き込み入口を **`ApplyExact` を含む 11 入口**へ拡張し、決定 2（`meta/revision` 付き不在時の `envelope.ErrConflict`）を `ApplyExact` へも適用する（`ApplyExact` で `CreateOnly: true` は `K101` 拒否）。
3. **[[0051]] 決定 1・決定 2・決定 3・決定 5**（コントローラ SDK の 5 操作・`InScope`・5 入口 RoC・2 層コントローラスコープ）：
   - **維持**：純粋調整核と SDK 実行外殻の 2 層分離・AST 純粋性・外殻非再計算（決定 1）、クライアント境界 `InScope` とサーバ強制の後続認証 ADR 送付（決定 2）、3 類失敗処理と既存 5 入口の契約（決定 3）、`unit-placement` スコープ・書き込み非交性・読み取り境界・status 協調更新（決定 5）。
   - **拡張**：決定 2 の `ControllerScope.Writes`（`EntranceSpec`）と `InScope`・`ScopesDisjoint` へ `VerbApplyExact` を追加する。
   - **置換（承認・実現時に `supersedes` または改定 ADR が必要）**：
     - 決定 1 の「操作は `Apply`・`Prune`・`UpdateStatus`・`PatchStatus`・`Delete` の 5 つである」を **`ApplyExact` を加えた 6 操作**へ置き換える。
     - 決定 3 の「入口は 5 つである」を **`CheckThenApplyExact` を加えた 6 入口**へ置き換える。
     - 決定 5 の `workload` コントローラの `work.nayutar/unit` に対する `EntranceSpec` 書き込み権限から `VerbPrune` を外し、**`VerbApply`（不在作成）・`VerbApplyExact`（既存収束）・`VerbDelete`（余剰削除）** へ置き換える。
4. **[[0054]] 決定 1・決定 2**（調整核 spec 操作の単調性・範囲と厳密減少の論法）：
   - **維持**：主契約（外から書かれる入力が現在と内容で一致するかぎり、成功した spec 書き込みが spec rank を増やさず、ストアを変える書き込みが spec rank を厳密に減らす、status は契約外、前提を弱めない点）と `placement` 核の `Apply` / `Prune`（2 → 0）。
   - **置換（承認・実現時に `supersedes` または改定 ADR が必要）**：
     - 決定 1 の `workload` 核 spec 書き込み範囲を `Apply`・`Prune`・`Delete` から **`Apply`・`ApplyExact`・`Delete`** へ置き換える。
     - 決定 2 の「退役葉がある既存 unit には `Prune` のみ（重み 4 → 2 または 4 → 0）、退役葉が無い既存 unit には `Apply` のみ（重み 2 → 0）」という 2 段論法を、**`ApplyExact` と葉単位差分カウント `WorkloadSpecRank` による単段厳密減少論法**へ置き換える。
5. **[[0066]] 決定 1**（`clustersim` で監視し Lean と DRT 対照する `workloadSpecRank` の具体式）：
   - **維持**：回復フェーズの実行時監視・狭義減少表明・Go と Lean の `nayutar-drt` 対照・監視を黙って緩めない原則（決定 7）。
   - **置換（承認・実現時に `supersedes` または改定 ADR が必要）**：決定 1 の `workloadSpecRank` 具体式 `2 * (badDesiredCount + retiredDesiredCount + surplusCount)` を、**葉単位差分カウントに基づく新式 `2 * (absentDesiredCount + leafDiffCount + surplusCount)`** へ置き換える。

## 根拠（調査結果・出典）

### 1. リポジトリ内の一次コード事実と内部不変条件

- `core/controller/workload.go:79-108,241-284`：`ReconcileWorkload` は既存 `unit` に退役欄（`hasRetiredUnitOwnedFields` / `hasRetiredContainerFields`）があると `ActionPrune`、無ければ `ActionApply` の 2 入口へ分岐する。
- `core/resource/ownership/plan.go:444-550`：`ModePrune` は `ClassDeclaredSet`（`:454-462`）と `ClassDeclaredAdoptModified`（`:464-472`）を `SelectDeferred` とし、`ModeApply` は `ClassRetiredCreatedPrunable`（`:512-525`）を `SelectDeferred`（`K604`）とする。
- `core/resource/ownership/plan.go:193-209,376-400,788-805`：宣言葉と自己 `.created` 退役葉の重なりは常に `ClassMigrationRequired`（`K204`）でブロックされるため、ゲート通過後の `ActionSet` と `ActionDelete` の葉集合は常に非交である。
- `core/resource/ownership/project.go:312-414`：`deleteLeafPruneInDoc` / `deletePruneSubRec` は空または `.defaulted` のみの中間レコードをボトムアップ除去する。
- `core/work/unit.schema.lkal:34-44,111-116`：`def "container-spec"` は `order`・`image` を `required = true` とし、`spec/containers` は `required = true`、`min-entries = 1`、`max-entries = 32`、`unique-by = ["order"]` を課す。
- `core/resource/objects.go:1041-1206,1301-1417`：`Objects.Apply`・`Objects.Prune`・`applyExisting` の前段検証、無変化省略、単一 CAS `Txn`、`ErrReadFailed`、`K502` 写像。
- `core/controller/scope.go:25-68,203-345,474-604`、`core/controller/roc.go:50-61,344-355,743-1157,1284-1565`、`core/controller/rank.go:60-100`、`core/controller/spec_rank_test.go:962-975`、`core/work/schemas.go:151-162`：コントローラ SDK の `InScope`・RoC 5 入口・`ExecuteWorkloadReconcile`・`WorkloadSpecRank`・`WorkloadUnitScope`。
- `spec/Nayutar/Ownership.lean:11-13,622-656,738,1375-1490`、`spec/Nayutar/Statements/Ownership.lean:9,11-85,108-120,133-157`、`spec/Nayutar/Esr.lean:107-138,697-707,813-832,1180-1280,1426-1456,1555-1591`、`spec/Nayutar/Statements/Esr.lean:1-170`（特に `:68,153-168`）：Lean 4 モデルと保護定理の構成。

### 2. Kubernetes Server-Side Apply の公式仕様（先行事例との対比）

本設計の原子的「宣言葉の設定＋自己所有退役葉の削除」は内部不変条件（スキーマ制約下の正当遷移）から導かれるが、先行事例である Kubernetes Server-Side Apply（SSA）と意図的に対応する点と、Nayutar の前提（[[0013]] の `force` 禁止・CAS 版管理）により意図的に異なる点を一次資料で確認した。以下はいずれも `search_web`（`domain: "kubernetes.io"`）で `kubernetes.io` 出典が返った事実のみを記載する（2026-12-06 確認）。

- **出典 URL**：`https://kubernetes.io/docs/reference/using-api/server-side-apply/`
- **クエリ 1**：`site:kubernetes.io/docs/reference/using-api/server-side-apply "Conflicts" "Using Server-Side Apply in a controller"`
  - コントローラが SSA を使う場合、担当する全欄を含む完全な意図（fully specified intent）を毎回送る。コントローラが以前に適用していない欄を apply だけで削除する手段はない。
  - コントローラは reconcile のたびに apply 構成を最初から組み立て直して担当欄の所有権を主張するパターンが推奨される。
  - 他の field manager が管理する欄を変更しようとすると競合（conflict）が発生する。Kubernetes のコントローラは通常 `Force: true` で所有権を強制奪取する（**Nayutar との差異**：Nayutar は [[0013]] 決定 3 により `force` を設けず `K201` で fail-closed とする）。
  - Kubernetes SSA は事前の読み取りや `resourceVersion` 指定を必須としない（**Nayutar との差異**：Nayutar のコントローラ RoC は [[0051]]・[[0052]] により `meta/revision` を固定した CAS で書き込む）。
- **クエリ 2**：`"Server-Side Apply" controllers managedFields omit field remove` および `"kubernetes.io/docs/reference/using-api/server-side-apply" "Removing fields" "Conflicts"`
  - field manager が適用構成からある欄を省略すると、その欄の所有権を放棄する合図となる。他に所有する field manager が無ければ、その欄は実オブジェクトから削除されるか既定値へ戻る。他の field manager が依然として所有している場合、その欄は実オブジェクト上に残り削除されない。

## 検討した代替案

1. **コンテナ名集合が変わったときに子 `unit` を削除して再作成する案（不採用）**
   - `unit` の削除・再作成は `uid`・`generation`・`spec/placement`（配置コントローラが所有するノード割当とエポック）を巻き添えで破壊し、スケジュール済みユニットの不要な再配置を誘発する。また `spec/containers` 以外のスキーマ（将来の `min-entries` や `unique-by`・相互制約を持つ種別）に同じ停滞が残るため不採用とした。
2. **2 入口分離のまま維持し、全コンテナ置換の停滞を既知制約として文書化する案（不採用）**
   - ワークロードの単一コンテナを別名へ改名するだけの通常の宣言変更が永久に収束しなくなり、宣言的オーケストレータの基本契約に反するため不採用とした。
3. **既存の `Objects.Prune` 自体を「宣言葉も書き込む」意味へ変える案（不採用）**
   - [[0013]] 決定 4 および [[0030]] が定める「`Prune` は削除専用で宣言葉を書き換えない」という保守的分離を破壊し、削除だけを行いたい人手ワークフローや `ReconcilePlacement` の退避経路と衝突する。既存の `Apply`（非削除）と `Prune`（削除専用）をそのまま保ち、原子的収束を明示的な `ApplyExact` として追加する方が安全であり、かつ単一スキーマの場当たり回避ではなくすべてのスキーマ制約に対して根本的に不正中間状態を排除できるため、プロジェクトオーナーは原子的入口の追加を選択した。

## 影響とトレードオフ

- **得るもの**：
  - 全コンテナ集合の置換（同一 `order` 再利用・別 `order`・要素数変更）を含め、任意のスキーマ制約を跨ぐ宣言遷移が単一 CAS `Txn` で原子的に収束する。
  - `ReconcileWorkload` と `Esr.lean` から脆弱な退役欄検出器（`hasRetiredUnitOwnedFields`・`hasRetiredContainerFields`）が消え、調整核の分岐構造が単純になる。一方、`WorkloadSpecRank` は他アクタ所有葉混在時にも [[0054]] の厳密減少を維持するため葉単位差分カウントへ精緻化する。
  - 既存の `Apply`（`apply_never_deletes_leaves`）・`Prune`・`CreateOnly` の契約を一切壊さない。
- **失うもの・コスト**：
  - `Objects` の書き込み入口が 10 から 11 へ、コントローラ SDK の RoC 入口が 5 から 6 へ、HTTP/2 所有権サブリソースが 1 つ（`PUT .../apply-exact`）増える。
  - ユーザー所有の Lean ファイル（`Ownership.lean`・`Statements/Ownership.lean` の 7 定理書き直し・`Esr.lean` の定義更新に伴う 19 定理の意味変更・`comparator.json`）に対するユーザーレビュー・パッチ適用と、`Proofs/Ownership.lean`・`Proofs/Esr/*.lean`・`ownership` / `esr` DRT の追従コスト、および [[0051]]・[[0054]]・[[0066]] の置換条項を改める `supersedes`／改定 ADR の手続きが発生する。
- **引き受けるリスクと今後の検証ゲート**：
  - `ApplyExact` は 1 回の呼び出しで葉を削除し得るため、`InScope`（`PermDelete` 規則検査）と `ownership.Scope`（Stage 4 の `PermDelete | PermOwn` 検査）の二重防壁を単体試験・DRT・`clustersim` で必ず検証する。
  - 退役コンテナ配下に他アクタ所有葉が残るケースは `envelope: malformed: spec/containers/a/image: L502` の恒久停滞として残る（決定 1.3・6）。他アクタによる削除・`Release` または運用者介入を要する既知制約として引き受ける。
  - 本 ADR 承認後の実装では、決定 5 の全検証ゲート（全コンテナ置換 3 シナリオ、退役コンテナ他アクタ葉の `L502` 拒否、親所有部分木内他アクタ葉の rank 単調性、etcd 結合、ワイヤ試験、`clustersim`、変異コントロール、`lake build` / `lake comparator` / `check-protected-theorems`、CI `drt.yml`）を通過させる。

## 関連ADR

- [[0013]]：葉パス所有権の独立キー分離・`force` 禁止（決定 3）・`apply`/`prune` 分離と `.created` 限定削除（決定 4）。本 ADR は決定 3・4 の原則を維持したまま第 3 の原子的入口 `ApplyExact` を追加する（決定 7.1）。
- [[0030]]：葉パス所有権の純粋計画核・圧縮トライ・ストア結合・HTTP/2 サブリソースの基盤。本 ADR は `ModeApply`・`ModePrune` を維持したまま `ModeApplyExact` と `Objects.ApplyExact`・`PUT .../apply-exact` を追加する。
- [[0051]]：コントローラ SDK の `InScope`・RoC・3 類失敗処理契約。本 ADR は `VerbApplyExact`・`ActionApplyExact`・`CheckThenApplyExact` を追加して操作・RoC 入口を 6 へ拡張し、`workload` コントローラの `unit` 権限から `VerbPrune` を外して `VerbApplyExact` へ置き換える（決定 7.3；承認・実現時は `supersedes` または改定 ADR が必要）。
- [[0052]]：全書き込み入口の `K502` / `ErrReadFailed`・版付き不在時の版競合・`CreateOnly` 契約。本 ADR は `Objects.ApplyExact` をこの契約の 11 番目の入口として組み込む（決定 7.2）。
- [[0054]]：調整核 spec 操作の単調性契約。本 ADR は主契約と前提を弱めず、`workload` 核の操作集合（決定 1）と厳密減少論法（決定 2）を `ApplyExact` と葉単位差分 `WorkloadSpecRank` へ置き換える（決定 7.4；承認・実現時は `supersedes` または改定 ADR が必要）。
- [[0066]]：`clustersim` での実行時 spec rank 監視と Go/Lean DRT 対照。本 ADR は決定 1 の `workloadSpecRank` 具体式を葉単位差分カウント式へ置き換える（決定 7.5；承認・実現時は `supersedes` または改定 ADR が必要）。
- [[0089]]：`work.nayutar/unit` へ `min-entries = 1`・`unique-by = ["order"]` の `spec/containers` を導入した提案 ADR。本 ADR は [[0089]] 決定 4.3 の全コンテナ置換停滞を根本解決する。
- 関連する周辺 ADR（本 ADR の `depends-on` ではない）：[[0042]]（推移的 import Lean モデルのユーザー所有保護）、[[0069]]（同期 `RunnerCore` と再投入分類）、[[0072]]（強化 ESR モデルの呼び出し規律）、[[0093]]（主体境界 `K401` の多層強制）。
