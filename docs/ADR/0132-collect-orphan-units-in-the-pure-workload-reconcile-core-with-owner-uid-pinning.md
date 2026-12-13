---
title: 純粋な workload 調整核へ親不在・旧 UID 孤立 unit の回収動作と spec/ownerUid 束縛を導入する
status: accepted
date: 2026-12-13
depends-on:
  - "0025"
  - "0026"
  - "0037"
  - "0039"
  - "0042"
  - "0051"
  - "0052"
  - "0054"
  - "0064"
  - "0066"
  - "0067"
  - "0074"
  - "0094"
  - "0098"
  - "0101"
  - "0102"
  - "0106"
---

# 0132: 純粋な workload 調整核へ親不在・旧 UID 孤立 unit の回収動作と spec/ownerUid 束縛を導入する

## コンテキスト

2026-12-13 のレビューで確認されたとおり、現在の Nayutar では親 `work.nayutar/workload` を削除しても、その子 `work.nayutar/unit` が一切回収されず、ノードへ配置されたまま永続的に孤立する欠陥がある。原因は次の 3 層にまたがっている。

1. **SDK 実行外殻が親不在で早期終了している**：`ExecuteWorkloadReconcile`（`core/controller/roc.go:1430-1435`）は `client.Get` で対象 `workload` が `!exists` のとき `nil` を返して即座に終了し、`unit` の一覧取得も純粋調整核 `ReconcileWorkload` の呼び出しも行わない。CAS 競合や結果不明（`K502`）の再試行時に呼ばれる `recomputeForUnit`（`core/controller/roc.go:1475-1482`）も同様に `!wlExists` で `(Action{}, false, nil)` を返して削除を打ち切る。
2. **純粋調整核と `unit` スキーマが親の不在と化身（UID）の区別を表現できない**：
   - `WorkloadSnapshot`（`core/controller/reconciler.go:172-177`）は値型の `WorkloadItem` を必須とし、親 `workload` の不在を表現できない。
   - `work.nayutar/unit` の所有関係は `spec/owner`（`&workload.work.nayutar/<name>`、[[0037]] 決定 3）の**名前だけ**で表され、親 `workload` の `meta/uid`（[[0025]] 決定 6）を記録していない。そのため、親 `workload` を削除した直後に同名の `workload` を再作成した場合、新しい親が古い親の孤立 `unit` を誤って引き継いだり（誤養子化）、逆に遅延した孤立回収が新しい親の `unit` を誤削除する危険が生じる。
3. **検証オラクルと形式仕様が親削除後の孤立残存を検出しない**：
   - `clustersim` の `ExtractDesiredClusterState` と `EvaluateConvergencePredicate`（`core/sim/clustersim/ctrl_gates.go:106-178`）は静止点に生存している `snap.Workloads` のみを走査するため、削除済み `workload` を指す孤立 `unit` が残っていても `CONVERGED` と判定する。
   - `RankMonitor`（`core/sim/clustersim/ctrl_gates.go:472-477`）は `!liveExists` でのストア変更を無条件に `non_strict_decrease` 違反とみなすため、親不在時の孤立削除を許容できない。
   - `spec/Nayutar/Esr.lean`（`StoreSnap`・`ClusterState`・`WorkloadSnapshot`、`:668-672, 1307-1358`）も親 `workload` の不在と `uid` を表現できず、親削除後の孤立回収を証明していない。

一方で、既存 ADR が定める次の不変条件は崩してはならない。

- **純粋調整核の原則（[[0051]] 決定 1）**：調整判断はすべて純粋な決定論的関数 `ReconcileWorkload` に置き、SDK 実行外殻（`roc.go`）が核の外で独自に削除を組み立ててはならない。外殻で直接削除する安易な修正は [[0051]] 決定 1 に違反する。
- **非ブロック削除とファイナライザ不在（[[0025]] 決定 12・[[0026]] 決定 8）**：`Objects.Delete` は 1 回の `Txn` でキーを消し、猶予つき削除やファイナライザを持たず、参照先の削除を逆参照索引で止めない。
- **2 層コントローラの非交スコープ（[[0039]]・[[0051]] 決定 5・`core/controller/scope.go:523-557`）**：`workload` コントローラと `unit-placement` コントローラは互いに非交な書き込みスコープで動作し、`unit-placement` は `work.nayutar/workload` を読まない。
- **ノード側配置フェンス（[[0098]] 決定 4）**：`cmd/lk-node` は `(meta/revision, meta/uid, spec/placement/node, spec/placement/epoch)` の `OpTest` 付き `PatchStatus` を行い、`404 NotFound` または `409 Conflict` で即座に厳密 LIFO ティアダウンを起動する。

本 ADR は、親 `workload` 削除後および同名再作成時の孤立 `unit` 回収を、純粋調整核・`spec/ownerUid` 束縛・CAS 削除前提・`clustersim` 収束判定・Lean 4 ESR モデルと DRT まで一貫して定める。

## 決定

> **注記（実装状況）**：本 ADR は採択（`accepted`）済みであり、決定 1〜7 すべて実装・検証済みである。Go 試験（`-race`・`clustersim`・実 3 メンバー etcd 試験 `TestEtcdControllerOrphanGC` を含む）、保護 3 定理（`workload_absent_gc_esr`・`reconcile_workload_orphan_gc_safe`・`workload_orphan_gc_safe`）を含む Lean の `lake build`・`check-protected-theorems`・`lake comparator` 通過、および `esr` DRT（1004 ケース・88/88 破損実装検出・91/91 欄変異検出）を確認済みである。

**親 `work.nayutar/workload` の削除および同名再作成に伴う孤立 `work.nayutar/unit` のバックグラウンド回収を、`spec/owner`・`spec/ownerUid` による作成後不変な UID 束縛、純粋調整核 `ReconcileWorkload` の新抽象操作 `ActionDeleteOrphan`、親側線形化可能フェンス（`List(unit)` 先行読込＋`rev >= unit` 観測版の親確認）と子側 `(meta/revision, meta/uid)` CAS 削除前提の二段防御、`clustersim` の削除済み親を含む収束述語と rank 監視、および Lean 4 ESR モデル・保護定理・`esr` DRT の同期拡張として定める。**

以下は、この 1 つの決定を構成する 6 つの仕様と、既存 `accepted` ADR に対する条項単位の改定である。

### 1. 所有権の識別：`spec/owner` と `spec/ownerUid` による UID 束縛

1. **スキーマと型（`core/work`・`core/controller`）**：
   - `core/work/unit.schema.lkal`（`root/spec`）に任意の `.string` 欄 **`ownerUid`** を追加する。パターンは [[0025]] 決定 6（`core/resource/envelope/validate.go:128-132`）と同一の小文字正規 UUIDv4 `"[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}"` とし、`default` は置かない。
   - `work.UnitSpec`（`core/work/schemas.go:429-442`）に `OwnerUID string` を、`controller.WorkloadItem`・`controller.UnitItem`（`core/controller/reconciler.go:148-165`）に `meta/uid` から復号する `UID string` を追加する（`EnvelopeUID` ヘルパを追加）。
   - `work.WorkloadUnitScope()`（`core/work/schemas.go:167-179`）へ 12 番目の規則として `Exact("spec", "ownerUid")`（`PermRegular`）を追加する。`PlacementUnitScope()`（`Subtree("spec", "placement")`）および `NodeUnitStatusScope` との非交性を維持する。
2. **書き込み時の共在強制・作成後不変性と `core/k8smap` の非破壊分離**：
   - `work.ValidateUnitSpec`（`core/work/admission.go`、[[0101]] により全 5 つの `EntranceSpec` 書き込み経路と `ToNodeUnit` へ不可分束縛）で、`spec/owner` と `spec/ownerUid` の**共在・共不在**を強制する。片方のみを持つ `unit` は fail-closed（`ErrMalformed`）で拒否する。
   - [[0101]] の `resource.SpecValidator` は単一状態の変更後 `spec` のみを受け取り変更前文書を参照しないため、[[0101]] の `*resource.KindSchema` 不可分束縛機構を拡張し、`core/resource`（`core/resource/objects.go`・`core/resource/schema.go`）に遷移検証フック `SpecTransitionValidator func(oldSpec, nextSpec lkal.Record) error`、不変コピー束縛入口 `(*KindSchema).WithSpecTransitionValidator`（`k == nil`・`k.specSchema == nil`・`fn == nil`・再束縛は fail-closed）、および非公開メソッド `validateSpecTransition(oldDoc, nextDoc)`（`mapSpecValidatorErr` により `*envelope.Error{Kind: envelope.ErrMalformed}` へ写像）を追加する。テスト専用バイパス `UnsafeWithoutSpecValidatorForTest` は `specValidator` と `specTransitionValidator` の双方を解除し、[[0101]] の `core/boundaries_test.go` AST 検査（非テスト参照禁止・非テスト `Objects` 構築許可リスト）で引き続き双方を一括保護する。`validateSpecTransition` は既存オブジェクトに対する全 `EntranceSpec` 書き込み経路（`Update`・`Patch`、および `applyExisting` 経由の `Apply`・`ApplyExact`・`Prune`）で `validateSpecSemantics` 直後・所有権検査および `checkRefs` の前に実行し、作成（`Create`・`applyCreate`）・読み取り・削除・`status` 入口では呼ばない。
   - `core/work`（`core/work/admission.go`・`core/work/schemas.go`）に `ValidateUnitSpecTransition(oldSpec, nextSpec)` を追加して `init()` で `compiledUnitSchema` へ `WithSpecTransitionValidator` により不可分束縛し、作成後の `spec/owner` および `spec/ownerUid` を**完全不変**とする（値の変更、双方の削除による所有 `unit` → 単独 `unit` 変換、および単独 `unit` への `spec/owner`・`spec/ownerUid` 後付け付与を全既存オブジェクト書き込み入口で `ErrInvalidOwnerSpec` → `ErrMalformed` 拒否する）。
   - `unit.schema.lkal` 自体では `ownerUid` を任意のまま残す。`core/k8smap` の `ModeOracleProject`（`core/k8smap/validate.go:107-113`）は `Schema().ValidateValue` のみを呼び `ValidateUnitSpec` / `ValidateUnitSpecTransition` を呼ばないため、既存の `spec/Nayutar/K8sMap.lean` を破壊しない（`ownerReferences[].uid` の KRM 写像拡張は別 ADR に送る）。
3. **純粋核での所有判定規則（誤養子化・誤削除の防止）**：
   - `u.Spec.Owner != [work.QualifiedWorkload, wlName]` である `unit`（`spec/owner` 不在の単独 `unit` および他 `workload` 所有 `unit`）は**一切対象外**とし、作成・更新・削除のいずれも発行しない。
   - 親 `workload` が存在する場合（`snap.Workload != nil`、非空の妥当な `wl.UID` と `wl.Name == snap.WorkloadName` を要求）：
     - **現化身所有（`owned`）**：`u.Spec.Owner == [work.QualifiedWorkload, wl.Name] && u.Spec.OwnerUID == wl.UID`。従来どおり `ActionApplyExact`（`spec/owner` と `spec/ownerUid = wl.UID` を含む）で収束し、余剰（`u.Name ∉ {UnitName(wl.Name, 0..replicas-1)}`）を `ActionDelete` で削除し、`WorkloadStatus` の `currentUnits`・`readyUnits` に計上する。
     - **旧化身孤立（`staleOwned`）**：`u.Spec.Owner == [work.QualifiedWorkload, wl.Name] && u.Spec.OwnerUID != wl.UID`（削除済み旧化身 `U1 != U2`、および未検証の `ownerUid == ""` を含む）。**絶対に養子化しない**（`ActionApplyExact` を出さず、`WorkloadStatus` の `currentUnits`・`readyUnits` に数えない）。代わりに名前昇順で **`ActionDeleteOrphan`** を発行する。さらに、所望名 `uName = UnitName(wl.Name, i)` が `staleOwned` に占有されている間は `uName` への `ActionApply`（`CreateOnly`）を抑止し、旧化身 `unit` の削除完了後に次パスで新化身 `wl.UID` の `unit` を新規作成する。
   - 親 `workload` が不在の場合（`snap.Workload == nil`）：`u.Spec.Owner == [work.QualifiedWorkload, snap.WorkloadName]` を満たす全 `unit`（`ownerUid` の値によらず、空を含む）に対して名前昇順で **`ActionDeleteOrphan`** を発行する。
   - **検証オラクル**：`core/work` の `ValidateUnitSpec` / `ValidateUnitSpecTransition` / `Objects` 全 5 `EntranceSpec` 入口試験（共在拒否および作成後変更・削除・単独→所有変換の拒否）、`core/controller` の純粋核単体試験（旧 UID 非養子化・同名衝突時の削除先行→再作成・単独 `unit` 非接触・他 `workload` 非接触）、および `clustersim` の同名削除→再作成シナリオ。

### 2. 純粋調整核の表現と SDK 実行外殻の配線

1. **新抽象操作 `ActionDeleteOrphan` と `WorkloadSnapshot` の拡張（`core/controller/reconciler.go`・`workload.go`）**：
   - `ActionKind`（`reconciler.go:17-46`）へ 7 番目の抽象操作 **`ActionDeleteOrphan`**（文字列表現 `"deleteOrphan"`）を追加する。
   - `Action.ToRequest()`（`reconciler.go:60-104`）は `ActionDeleteOrphan` を既存の `{Entrance: EntranceSpec, Verb: VerbDelete}` へ写像する。したがって `ControllerScope.Writes`・`Verb`・`InScope`・`ScopesDisjoint`・`Objects` の 11 書き込み入口・RoC の 6 入口・HTTP/2 ワイヤ層に新しい動詞やエンドポイントは増やさない。
   - `Action`（`reconciler.go:49-57`）に **`ExpectedUID string`** を追加し、`ActionDelete` と `ActionDeleteOrphan` の双方へ対象 `unit` の `u.UID` を設定する。
   - `WorkloadSnapshot`（`reconciler.go:172-177`）を `WorkloadName string`（必須・`keyspace.ValidateName` で検証）と `Workload *WorkloadItem`（`nil` が親不在を表す）へ改める。`Workload != nil` のときは `Workload.Name == WorkloadName` と非空の `Workload.UID` を必須とし、違反時は fail-closed エラーを返す。
   - `ReconcileWorkload` は `snap.Workload == nil` のとき、`ActionApply`・`ActionApplyExact`・`ActionUpdateStatus` を一切発行せず、`ActionDeleteOrphan` 列（孤立 `unit` 0 件なら空列）のみを返す。
2. **SDK 実行外殻の配線と親側線形化可能フェンス（`core/controller/roc.go`・`core/sim/clustersim/ctrl_harness.go`）**：
   - `ExecuteWorkloadReconcile` は **必ず `client.List(unit)` を先に読み、その後に親 `workload` を `client.Get` で読む**（線形化可能バックエンド上で親 `Get` → 子 `List` の間に親と子が新規作成・再作成される TOCTOU を排除する）。`client.Get` が `!exists` を返しても早期リターンせず、`WorkloadSnapshot{Tenant: tenantName, WorkloadName: workloadName, Workload: nil, Units: units}` を `ReconcileWorkload` へ渡す。外殻は核が返した `ActionDeleteOrphan` 列のみを実行し、核の外で削除対象を計算しない（[[0051]] 決定 1 維持）。
   - `Backend` および `ScopedClient` に `GetLinearizable(ctx, tenantName, obj, minRev) (lkal.Record, bool, store.Rev, error)` を追加する（`ScopedClient.GetLinearizable` は `InScope`（`VerbGet`）検査と `wrapReadFailure` を行い、`ObjectsBackend` は `Objects.GetWithRev` により不在時も含めて線形化可能ストア版を返し、バックエンドが `minRev` 以上を返せない場合（`minRev > 0 && rev < minRev`）は `IsReadFailure`／`ShouldRequeueError` で再投入可能な `resource.ErrReadFailed` により fail-closed 拒否する）。`ReconcileWorkload` が `ActionDeleteOrphan` を 1 件でも返した場合、`ExecuteWorkloadReconcile` は削除を実行する前に `minRev = maxUnitObservationRev(unitList.Revision, units)`（`max(unitList.Revision, max_{u ∈ units} u.Revision)`）で `client.GetLinearizable(ctx, tenantName, wlObj, minRev)` を呼び、確認済み親状態で `checkWorkloadSnapshotCompleted` と `ReconcileWorkload` を再評価してから操作列を実行する。
   - `recomputeForUnit` も同様に `client.List(unit)` を先に読み、`latest` を反映したうえで親 `workload` を読む。削除系操作（`ActionDelete`・`ActionDeleteOrphan`）の再評価では `minRev = max(freshList.Revision, max_{u ∈ freshUnits} u.Revision)` で `client.GetLinearizable` を呼び、`!wlExists` 時も `Workload: nil` で `ReconcileWorkload` を再評価する。核が同一対象かつ同一 `ExpectedUID` に対する削除系操作を依然として返すかぎり削除を継続し、返さなければ書き込みを中止する。
   - `clustersim` の `ctrlBackendWrapper.GetLinearizable` は種別別遅延 `KindSnapshot` を参照せず `baseBackend.GetLinearizable` から線形化可能に読み、遅延スナップショット差（`unit` 先行・`workload` 遅延）による不可能な履歴からの孤立誤削除を排除する。
   - `checkWorkloadSnapshotCompleted`（`roc.go`、[[0102]] 決定 3）は、親が存在する場合の `wl.Spec.Template` と現化身所有 `unit`（`ownerUid == wl.UID`）のみを対象とする。親不在時および旧化身孤立 `unit` の削除を未補完文書ガードで妨げてはならない。
   - **検証オラクル**：`core/boundaries_test.go`（純粋核の AST 境界検査）、`core/controller` 単体試験（`ExecuteWorkloadReconcile` の `!exists` 回収・`Get`/`List` TOCTOU 回避・遅延 `workload` キャッシュ下での生存 `unit` 保護・`rev < minRev` の fail-closed 拒否・`recomputeForUnit` の並行親削除・未補完孤立 `unit` 回収）、`clustersim` の種別別スナップショット遅延下の生存 `unit` 非削除試験（30 シード）、および `RunnerCore` 再起動／再リスト時の `UnitOwnerKeyFunc` 経由回収試験。

### 3. 配置（`unit-placement`）およびノードティアダウン（`lk-node`）との順序

1. **バックグラウンドカスケード削除と `unit-placement` との非待機並列実行**：
   - [[0025]] 決定 12 および [[0026]] 決定 8 に従い、親 `workload` の削除は単一 `Txn` で即時完了させ、`workload` コントローラがバックグラウンドで孤立 `unit` を削除する。
   - `workload` コントローラは `unit-placement` による `spec/placement` の `Prune` 完了を待たず、孤立 `unit` に対して `Objects.Delete` を直接実行する。`ScopesDisjoint`（`core/controller/scope.go:532-539`）が親の `VerbDelete` と `unit-placement` の葉パス操作を非交と定めており、`unit-placement` へ `workload` 読み取りを足すことなく 2 層分離を維持できる。
   - 削除と配置の競合は単一オブジェクトの `ModRev` CAS で解決する。`unit-placement` が先に書いた場合は `workload` 側の `checkThenDelete` が再読込・再評価のうえ新 `ModRev` で再試行し、`workload` 側が先に消した場合は `unit-placement` の `Apply`/`Prune` が版競合（[[0052]] 決定 2）→ 再読込 `!exists` で正常終了し（`roc.go:1803-1805, 1940-1942`）、`PatchStatus` が `ErrNotFound` で 0 回終了する。
2. **ノード側 LIFO ティアダウンとの非同期連携（[[0098]] 決定 4 との整合）**：
   - `Objects.Delete` による `unit` 削除は `unit` の `watchcache` へ `EventDelete` を配信し、ノード実行系の所望集合から当該 `unit` を除いて厳密 LIFO ティアダウン（`TermTask` → `stopGraceMs` → `KillTask` → `DeleteTask` → `DeleteContainer` → `DelCNI` → `RemoveNetns`）を起動させる。
   - watch 配送が遅延したノードが稼働中のまま `PatchStatus` を送った場合も、[[0098]] 決定 4 の `OpTest` フェンス（`meta/revision`・`meta/uid`・`spec/placement/node`・`spec/placement/epoch`）が `404 NotFound` または同名再作成時の `409 Conflict`（`meta/uid` 不一致）を返し、ノード書込器は 0 回再試行でローカル `node.Runner` の厳密 LIFO ティアダウンを即座に起動する。
   - **検証オラクル**：`core/controller` での `workload` 孤立削除と `unit-placement` 配置／退避の並行 CAS 競合試験、および `clustersim` での配置済み・稼働中 `unit` に対する親削除シナリオ（ノード上の稼働ユニットが消滅し配置整合が回復すること）。

### 4. 削除の親側線形化可能フェンスと子側 CAS 前提条件

孤立回収が新化身の生存 `unit` を絶対に誤削除しないためには、子 `unit` 側の `(ModRev, meta/uid)` CAS だけでは不十分であり（親の観測が子の観測より古い場合、生存中の新 `unit` の現行 `ModRev` と `UID` で `Delete` が成功してしまう）、**親側線形化可能フェンス**と**子側 CAS 前提**の二段を必須とする。

1. **親側線形化可能フェンス（観測順序と版下限 `rev >= minRev`）**：
   - `unit` の作成時に `spec/owner` は `.ref` 存在検査を通過し、決定 1.2 により `spec/owner`・`spec/ownerUid` は作成後不変であり、親の `meta/uid` は化身ごとに新規採番される（[[0025]] 決定 6）。したがって版 `R_u` に存在する生存子 `unit` の親化身は必ず版 `<= R_u` で作成済みである。
   - よって、`List(unit)` を先に読んで `minRev = max(unitList.Revision, max_{u} u.Revision)` を得たうえで、親 `workload` を `GetLinearizable(ctx, tenantName, wlObj, minRev)` により版 `R_p >= minRev` で線形化可能に観測し（`Objects.GetWithRev` は不在時にも線形化可能ストア版を返し、バックエンドが `minRev` 以上を返せない `R_p < minRev` は再投入可能な `resource.ErrReadFailed` で fail-closed 拒否する）、確認済み親状態で純粋核を再評価して親不在または `wl.UID != u.Spec.OwnerUID` が成立する場合に限り、`u` の親化身が真に削除済みであることが保証される。
2. **ストア `Txn` 層の子側前提（`ModRev` 単調性の活用）**：
   - 削除実行は既存の `Objects.Delete(ctx, obj, rev)`（`core/resource/objects.go`）と HTTP `DELETE ?revision=<rev>` を用い、**必ず `rev >= 1`** を渡す。
   - ストア契約（[[0004]]・[[0067]]）により `ModRev` はストア全体で狭義単調増加し再利用されないため、`store.Cmp{Key: key, Op: store.CmpEqual, ModRev: rev}`（`rev >= 1`）の成立は、親側フェンス通過後に純粋核が検査した `(meta/revision, meta/uid, spec/owner, spec/ownerUid)` と完全に同一のオブジェクト版を削除することを原子的に保証する。したがって `Objects.Delete` や HTTP ワイヤ契約への破壊的引数追加は行わない。
3. **RoC 再試行ループ層の子側前提（`checkThenDelete` の fail-closed と UID 固定）**：
   - `checkThenDelete`（`core/controller/roc.go`）は、`EnvelopeRevision(latest) <= 0`・`expectedUID == ""`・`EnvelopeUID(latest) == ""` のいずれかを検出した場合、無条件削除（`rev = 0`）へ絶対にフォールバックせず、非再試行の fail-closed エラーを返す。
   - `attempt >= 1`（CAS 版競合または `K502` 結果不明の再読込後）では、`c.Get` で取得した `latest` に対し最初に **`EnvelopeUID(latest) == expectedUID`** を検査する。不一致なら元の `unit` 化身はすでに削除済み（かつ同名別オブジェクトへ置換済み）であるため、書き込みを行わずに終了する。
   - UID が一致した場合のみ `recomputeForUnit` で `List(unit)` 先行読込および `GetLinearizable(wlObj, max(freshList.Revision, maxUnitRev))` による親側線形化可能再確認を行って `ReconcileWorkload` を再評価し、同一対象・同一 `ExpectedUID` の削除系操作が残っている場合のみ `EnvelopeRevision(latest)`（`>= 1`）で `Delete` を再試行する。
   - **検証オラクル**：`core/controller` の `TestADR0132_OrphanGCParentSideFence`（`Get`/`List` TOCTOU 2 種、遅延 `workload` キャッシュ 2 種、`rev < minRev` の fail-closed 拒否）および `checkThenDelete` 単体試験（`rev <= 0` / 空 UID の fail-closed 拒否、CAS 競合および `K502` の間に `unit` が削除→新 UID 再作成された場合に新 `unit` を削除せず終了すること、並行 `unit-placement` 更新後に新 `ModRev` で孤立削除を完遂すること）、ならびに `clustersim` の種別別スナップショット遅延試験。

### 5. `clustersim` の収束述語と `RankMonitor` の拡張

1. **収束述語 `EvaluateConvergencePredicate` への削除済み親・旧 UID 孤立検査の追加（`core/sim/clustersim/ctrl_gates.go:99-178`）**：
   - `controller.DesiredWorkload`（`core/controller/rank.go:20-24`）へ `UID string` を追加し、`ExtractDesiredClusterState`（`ctrl_gates.go:106-130`）が静止点の `item.UID` を記録する。
   - `EvaluateConvergencePredicate`（`ctrl_gates.go:134-178`）は、既存の生存 `desired.Workloads` ごとの `ProjectedWorkloadMatched`・`ProjectedPlacementMatched` 検査（`wl.UID == dw.UID` および `staleOwnerCount == 0` を含む）に加え、**`snap.Units` の全要素を走査して次の孤立不在条件を必須化**する。
     - `u.Spec.Owner` が不在（単独 `unit`、既存の `rogue-k201` プローブ等）の要素は対象外として維持する。
     - `u.Spec.Owner` が `[work.QualifiedWorkload, ownerName]` のとき、`ownerName` が `desired.Workloads` に不在（削除済み親）であれば `AbsentWorkloadSpecRank(ownerName, units) == 0` 違反（`STALL`）として失敗させる。`ownerName` が存在するが `u.Spec.OwnerUID != desiredByName[ownerName].UID` である場合も旧化身孤立残存（`STALL`）として失敗させる。
2. **`WorkloadSpecRank`・`AbsentWorkloadSpecRank` と `RankMonitor` の同期（`core/controller/rank.go`・`core/sim/clustersim/ctrl_gates.go:448-491`）**：
   - 生存親 `d` の `WorkloadSpecRank(d, units)` を **`2 * (absentDesiredCount + leafDiffCount + surplusCount + staleOwnerCount)`** へ拡張する。ここで `absentDesiredCount`・`leafDiffCount`・`surplusCount` は `(d.Name, d.UID)` の現化身所有 `unit` 上で算出し、`staleOwnerCount` は `u.Spec.Owner == [QualifiedWorkload, d.Name] && u.Spec.OwnerUID != d.UID` の件数とする。
   - 削除済み親 `wlName` 用の **`AbsentWorkloadSpecRank(wlName, units) = 2 * |{u ∈ units | u.Spec.Owner == [QualifiedWorkload, wlName]}|`** と **`ProjectedAbsentWorkloadMatched(wlName, units)`** を `core/controller/rank.go` に追加する。
   - `RankMonitor`（`ctrl_gates.go:453, 472-477`）では、`workloadExternalInputsEqual` に `meta/uid` 一致を含め、`!liveExists` 時の無条件違反判定を削除し、生存親と同様に `AbsentWorkloadSpecRank` の非増加およびストア変更時の厳密減少（`rankAfter < rankBefore`）を検証する。
3. **シナリオと変異検査（`core/sim/clustersim/`）**：
   - **親削除回収シナリオ**：`workload`（`replicas = 3`）を作成して配置・稼働後に `AdminDeleteWorkload` を実行し、揺らぎなし実行では [[0074]] の `ComputeScriptBounds` 上限内、かつ遅延 `[1, D]`・故障・再起動・`unit-placement` 競合付きの 200 シード実行では [[0064]] の `20 * R` 予算内で全子 `unit` が削除されて `CONVERGED` かつ `RankMonitor` 違反 0 件となることを検証する。
   - **同名削除→再作成シナリオ**：`web`（`U1`, `replicas = 2`）を `AdminDeleteWorkload` 直後に同名 `web`（`U2`, `replicas = 2`、別テンプレート）で再作成し、遅延スナップショットと `unit-placement` 競合の下で `U1` の `unit` が養子化されず `ActionDeleteOrphan` で回収され、`U2` の新 `unit` が [[0074]] 上限（`MaxCreates = 2, MaxDeletes = 1`）かつ `20 * R` 予算内で収束することを検証する。
   - **サボタージュ変異検査**：`ControllerSimMutations` に `SkipAbsentWorkloadGC`（親不在時に旧挙動どおり `return nil` に戻す変異）を追加し、`TestControllerClusterSimInvariantsCatchSabotage`（`core/sim/clustersim/controller_clustersim_test.go`）で `EvaluateConvergencePredicate` が確実に `STALL` を返すこと、および単独 `unit` は誤検出しないことを検証する（`core/sim/AGENTS.md:11`）。

### 6. Lean 4 ESR モデル・保護定理・`esr` DRT の変更とユーザー所有ファイル

本決定の実装は、Lean 4 の ESR モデル・保護定理・`esr` DRT の**すべて**の更新を要する（[[0039]] 決定 2・[[0042]]・`core/drt/AGENTS.md:26,32`）。

1. **変更が必須となるユーザー所有ファイル（3 ファイル、エージェントは直接編集せずユーザーへパッチ引き渡し）**：
   - **`spec/Nayutar/Esr.lean`**（`spec/Nayutar/Statements/Esr.lean:1` から import される推移的閉包内の保護モデル、[[0042]]・`.claude/settings.json:47`）：
     - 第 1 層：`ActionKind.deleteOrphan`、`Action.expectedUid`、`workloadControllerScope` の 12 番目規則 `["spec", "ownerUid"]`、`UnitSpec.ownerUid`、`WorkloadItem.uid`、`UnitItem.uid`、`WorkloadSnapshot`（`workloadName : String`・`workload : Option WorkloadItem`）、`reconcileWorkload`、`leafDiffCount`、`staleOwnerCount`、`workloadSpecRank`、`absentWorkloadSpecRank`、`projectedAbsentWorkloadMatched`。
     - 第 2 層：`StoreSnap.workload` および `ClusterState.workload` を `Option WorkloadItem` へ拡張、`faultStep` に親削除と新 UID での再作成を追加（`recreateWorkload` に既存 `unit` の `ownerUid` と新 `s!"wl-{s.rev + 1}"` の非衝突を要求する `hFreshUid` ガード、および `Init` に `s.rev < k` に対する未来 UID `wl-{k}`・`unit-{k}` 非衝突条件を追加し、第 2 層モデルの UID 新鮮性を保証）、親側線形化可能フェンスを表す `WlPC.verifyingParent`・`wlHasDeleteOrphan`・`wlVerifyParentStep`（`wlReadUnitsStep` で `.deleteOrphan` を含むパスを `.verifyingParent` へ送り、`wlVerifyParentStep` が独立ステップで現行ストアの `s.workload` を再読込して `reconcileWorkload` を再評価したうえで `.exec` へ遷移し、`wlReadStep` の 2 分岐目として `weakFairness` の対象とする）、`wlStartStep`・`wlReadUnitsStep`・`wlRereadStep`（`wlRecomputeAction` の `.deleteOrphan` 分岐も現行ストアの `s.workload`・`s.units` で `reconcileWorkload` を再評価）・`wlWriteStep`（`ActionDeleteOrphan` と `expectedUid` 照合を含む）、ならびに親不在安定述語 `workloadAbsentStable` と回収収束述語 `workloadAbsentMatched`。
   - **`spec/Nayutar/Statements/Esr.lean`**：
     - 既存の 19 保護定理はすべて維持する（ただし `ClusterState.workload : Option WorkloadItem` と `uid` の追加により、`StoreWellFormed`・`Init`・`Spec`・`workloadDesiredStable`・`workloadMatched`・`storeWlSnap` を参照する `workload_guarantee`・`workload_core_esr`・`placement_guarantee`・`placement_core_esr`・`two_layer_composed_core_esr`・`spec_is_realizable`・`spec_iff_specWF`・`open_*`・`*_machine_closed`・`esr_spec_witness`・`reconcile_workload_in_scope` は定義の意味が変わるため、`spec/AGENTS.md:7` に従い主張の変更としてユーザーレビューを受ける；一般時相定理 `temporal_*` の 4 定理は不変）。
     - 20〜22 番目の保護定理として次の 3 定理（計 22 ESR 保護定理）を追加する。
       - **`Nayutar.Esr.workload_absent_gc_esr`**（活性・回収収束）：`leadsTo (always (liftState (workloadAbsentStable cfg))) (always (liftState (workloadAbsentMatched cfg))) tr` — 故障停止後に親 `workload` が不在で安定すれば、所有参照を持つ全孤立 `unit` が有限手数で削除され不在を維持する。
       - **`Nayutar.Esr.reconcile_workload_orphan_gc_safe`**（第 1 層安全性）：`unitsNoDup snap.units` かつ `reconcileWorkload snap = .ok acts` のとき、発行された任意の `act ∈ acts`（`act.kind = .deleteOrphan`）に対し、`u ∈ snap.units` が存在して `act.object = { group := groupWork, kind := kindUnit, name := u.name }`・`act.expectedRev = u.revision`・`act.expectedUid = u.uid`・`u.spec.owner = [qualifiedWorkload, snap.workloadName]`・`∀ wl, snap.workload = some wl → u.spec.ownerUid ≠ wl.uid` を満たすことを保証する。これにより、純粋調整核は単独 `unit`・他 `workload` 所有 `unit`・現化身と UID が一致する生存 `unit` に対して `.deleteOrphan` を一切発行しない。
       - **`Nayutar.Esr.workload_orphan_gc_safe`**（第 2 層安全性）：`Init cfg (tr 0)` と `always (liftAction (Next cfg)) tr` の下で、`s.wlPc = .exec wl act rest retries false`・`act.kind = .deleteOrphan` から `s'.lastActor = some .workload` となる任意の遷移において、`u ∈ s.units` が「`u.spec.owner ≠ [qualifiedWorkload, cfg.workloadName]`（単独・他 `workload` 所有）」または「`∃ liveWl, s.workload = some liveWl ∧ u.spec.owner = [qualifiedWorkload, liveWl.name] ∧ u.spec.ownerUid = liveWl.uid`（現化身と UID 一致の生存 `unit`）」を満たすならば `findUnit s'.units u.name = some u` として保存されることを保証する（親側フェンス `WlPC.verifyingParent`／`wlVerifyParentStep`・`wlRecomputeAction` 再評価・UID 新鮮性により成立する）。なお、現行の第 2 層モデルでは `StoreSnapWellFormed` が全 `u ∈ snap.units` に `u.spec.owner = [qualifiedWorkload, cfg.workloadName]` を強制するため、第 2 層定理の `u.spec.owner ≠ [qualifiedWorkload, cfg.workloadName]` 選言肢は現時点では空（将来のモデル緩和に対する防護として保持）であり、単独 `unit` および他 `workload` 所有 `unit` の非削除は第 1 層定理 `reconcile_workload_orphan_gc_safe` により非自明に覆われる。
   - **`spec/comparator.json`**：`theorem_names` へ `"Nayutar.Esr.workload_absent_gc_esr"`・`"Nayutar.Esr.reconcile_workload_orphan_gc_safe"`・`"Nayutar.Esr.workload_orphan_gc_safe"` を追加する。
2. **変更しないユーザー所有ファイル**：`spec/Nayutar/Statements.lean`、`spec/Nayutar/Fixture.lean`、`spec/Nayutar/Fixture/`、`spec/Nayutar/Envelope.lean`、`spec/Nayutar/Refs.lean`、`spec/Nayutar/Ownership.lean`、`spec/Nayutar/Patch.lean`、`spec/Nayutar/K8sMap.lean`、`spec/lakefile.*`、`spec/lake-manifest.json`、`spec/lean-toolchain`。
3. **エージェント編集対象の証明・DRT**：
   - `spec/Nayutar/Proofs/Esr.lean` および `spec/Nayutar/Proofs/Esr/*.lean`（安全性証明 `Safety.lean` を含む）：既存 19 定理の証明を新モデルへ追随させ、新 3 定理（`workload_absent_gc_esr`・`reconcile_workload_orphan_gc_safe`・`workload_orphan_gc_safe`）を `sorry` なし・許容 3 公理のみで証明する。
   - `spec/Nayutar/Drt/Esr.lean` および `core/drt/esr_drt_test.go`：`nayutar-drt esr` へ親不在 `reconcileWorkload`・`uid`/`ownerUid`・`deleteOrphan`・`expected_uid`・`absent_workload_rank`・`projected_absent_workload_matched` の照合と変異検出フック（`CatchesBrokenImplementations`）を追加し、`esrKnownModelDivergences` を 0 件に保つ。
   - **検証オラクル**：`go test -tags drt ./core/drt`、`(cd spec && lake build)`、`cmd/check-protected-theorems`、`(cd spec && lake comparator)`、`bash scripts/tests/test-comparator-rejections.sh`。

### 7. 既存 `accepted` ADR に対する条項単位の改定

既存 `accepted` ADR の本文は書き換えず、`depends-on` による条項単位の改定（[[0106]]・[[0126]] と同一様式）として次を確定する。

| 対象 ADR | 対象条項 | 区分 | 改定後の規範要約 |
| --- | --- | --- | --- |
| [[0037]] | 決定 3 | **拡張** | `work.nayutar/unit` の親所有部分木へ `spec/ownerUid` を追加（`WorkloadUnitScope` を 12 規則へ拡張、`ValidateUnitSpec` で `spec/owner` と共在強制、`ValidateUnitSpecTransition` で作成後不変強制） |
| [[0051]]・[[0106]] | 決定 1 | **置換**（一部維持） | 純粋調整核の抽象操作を `ActionDeleteOrphan` を含む **7 操作**へ置換（`VerbDelete` と RoC 6 入口は維持、`Backend` へ親確認用 `GetLinearizable` を追加） |
| [[0054]]・[[0106]] | 決定 1・2 | **拡張** | `workload` 核 spec 操作集合へ `ActionDeleteOrphan` を追加し、生存親 `WorkloadSpecRank` へ `staleOwnerCount` 項、削除済み親へ `AbsentWorkloadSpecRank` を導入（ストア変更時の厳密減少 `Δ ≤ -2` を維持） |
| [[0064]] | 決定 5 | **拡張** | `clustersim` の収束述語へ「削除済み親および旧 UID 親を指す孤立 `unit` が 0 件」を追加 |
| [[0066]]・[[0106]] | 決定 1・2 | **拡張** | `RankMonitor` の `!liveExists` 分岐へ `AbsentWorkloadSpecRank` 監視を導入し、`workloadExternalInputsEqual` に `meta/uid` を含める |
| [[0101]] | 決定 1 | **拡張** | `*resource.KindSchema` に遷移検証 `WithSpecTransitionValidator`（`(oldSpec, nextSpec)`）を追加し、既存オブジェクトの全 `EntranceSpec` 書き込み経路（`Update`・`Patch`・`Apply`・`ApplyExact`・`Prune`）で一様に強制する |
| [[0102]] | 決定 3 | **明確化** | `CheckUnitTemplateCompleted` を生存親と現化身所有 `unit` に限定し、親不在・旧 UID 孤立 `unit` の削除を阻害しない |
| [[0039]] | 決定 2・3 | **拡張** | `Esr.lean` の `workload` を `Option WorkloadItem` + `uid` 化（親側フェンス `WlPC.verifyingParent`／`wlVerifyParentStep` と UID 新鮮性を含む）し、保護定理を 22 定理（`workload_absent_gc_esr`・`reconcile_workload_orphan_gc_safe`・`workload_orphan_gc_safe` 追加）へ拡張 |

## 根拠（調査結果・出典）

### 内部不変条件とコードベース検証結果

1. **欠陥の直接原因（親不在時の早期リターンと収束述語の抜け）**：
   - `core/controller/roc.go:1432-1435` が `!exists` で即 `return err`（`= nil`）、`core/controller/roc.go:1480-1482` の `recomputeForUnit` が `!wlExists` で即 `return Action{}, false, nil` するため、親削除後の孤立 `unit` に対して一度も `Delete` が発行されない。
   - `core/sim/clustersim/ctrl_gates.go:110-121, 157-176` の `ExtractDesiredClusterState` / `EvaluateConvergencePredicate` は静止点に存在する `snap.Workloads` だけを検査するため、親が消えたあとに孤立 `unit` が残存しても `matched = true` となる。
   - `core/sim/clustersim/ctrl_gates.go:472-477` の `RankMonitor` は `!liveExists` でのストア変更を無条件に違反扱いするため、孤立回収が実装されると既存の rank 監視と矛盾する。
   - 一方で、`core/sim/clustersim/ctrl_perturbation.go:844-874` の `ComputeScriptBounds` と `core/sim/clustersim/ctrl_core_unit_test.go:1039-1051` はすでに `AdminDeleteWorkload` で子 `unit` が非所望へ遷移し `MaxDeletes` が 1 増えることを前提としており（同名再作成時は `MaxCreates = 2, MaxDeletes = 1`）、本決定の UID 非養子化＋孤立削除と完全に整合する。
   - また、`RunnerCore.MapWatchEvent`（`core/controller/runner.go:252-264`）は `workload` の `EventDelete` から `workloadName` をすでにキュー投入し、`UnitOwnerKeyFunc`（`core/sim/clustersim/ctrl_harness.go:116-137`）は初期一覧・定期再同期の `unit` `EventPut` から `spec/owner` の親名をすでに抽出してキュー投入するため、トリガ経路自体は既存基盤で足りる。
2. **純粋核原則と単調性の保存**：
   - [[0051]] 決定 1 により、削除判断を外殻（`roc.go`）へ直書きせず `ReconcileWorkload` へ集約することで、AST 純粋性検査・`nayutar-drt esr` 1 対 1 照合・Lean 4 証明のすべてが孤立回収経路を直接検証できる。
   - 生存親 `d` の `WorkloadSpecRank` へ `staleOwnerCount` を加え、旧化身が所望名 `UnitName(wl.Name, i)` を占有している間は `ActionApply` を抑止する設計により、旧化身 `unit` 削除時は `(absentDesiredCount + staleOwnerCount)` が `2 → 1`（rank `4 → 2`）、次パスの新規作成時は `1 → 0`（rank `2 → 0`）と、すべてのストア変更書き込みが厳密に 2 以上減少する（[[0054]]・[[0066]]・[[0106]] と完全整合）。親不在時の `AbsentWorkloadSpecRank` も 1 削除ごとに厳密に 2 減る。
3. **親側線形化可能フェンス・作成後不変性・子側単調版 CAS による誤削除防止**：
   - `Get(workload)` → `List(unit)` の順で未固定読込を行うか、種別別遅延キャッシュから `unit` より古い `workload` 観測を得ると、新化身の生存 `unit` に対して現行 `ModRev`・`UID` 付き `ActionDeleteOrphan` が発行され、子側 CAS だけでは誤削除を防げない。`List(unit)` を先に読み、孤立削除発行前および削除再試行時に `GetLinearizable(wlObj, max(listRev, maxUnitRev))` で親を線形化可能に確認し、かつ `ValidateUnitSpecTransition` で作成後の `spec/owner`・`spec/ownerUid` を不変に固定することで、観測時点で存在する生存子 `unit` の親が必ず `<= minRev` に作成済みであることが成立し、遅延した回収やキャッシュ遅延が新化身の生存 `unit` を誤削除する経路を遮断できる。
   - 子側では `core/resource/objects.go` が `rev != 0` に対して `store.Cmp{Key: key, Op: store.CmpEqual, ModRev: kv.ModRev}` を単一 `Txn` で評価する。[[0004]]・[[0067]] のストア全体単調版の下では、一度使われた `ModRev` は削除・再作成を跨いでも二度と現れないため、`rev >= 1` の CAS は対象オブジェクトの版と UID の両方を原子的に固定する。さらに RoC 再試行ループ（`core/controller/roc.go`）で `EnvelopeUID(latest) == expectedUID` を再確認することで、CAS 競合や `K502` の合間に同名再作成された別 `unit` の誤削除を構造的に遮断できる。
4. **`core/k8smap` と保護 Lean ファイルの境界**：
   - `core/k8smap/validate.go:107-113` は `ks.Schema().ValidateValue` のみを呼び `ValidateUnitSpec` を呼ばず、`core/k8smap/codec_envelope.go:260-261` は `spec/owner` 付き `unit` の `ToKRM` を拒否している。したがって `ownerUid` の共在強制を `ValidateUnitSpec` に置くことで `spec/Nayutar/K8sMap.lean` を無変更に保てる。
   - `spec/Nayutar/Statements/Esr.lean:1` が `Nayutar.Esr` を import しているため、[[0042]] と `.claude/settings.json:47` により `spec/Nayutar/Esr.lean`・`spec/Nayutar/Statements/Esr.lean`・`spec/comparator.json` の 3 ファイルがユーザー所有の保護対象となる。

### 一次資料（先例との比較・クリーンルーム境界）

- Kubernetes 公式ドキュメント「Owners and Dependents」（https://kubernetes.io/docs/concepts/overview/working-with-objects/owners-dependents/）：従属オブジェクトの `metadata.ownerReferences` が親オブジェクトの `name` と `uid` の組を保持して所有権を一意化し、他コントローラとの干渉を防ぐこと、および `blockOwnerDeletion` でフォアグラウンド削除時の親削除ブロックを制御すること。
- Kubernetes 公式ドキュメント「Garbage Collection」（https://kubernetes.io/docs/concepts/architecture/garbage-collection/）：親削除後に API サーバが親を即時削除しバックグラウンドで従属オブジェクトを非同期回収する Background Cascading Deletion と、ファイナライザを用いて従属の完全削除後に親を削除する Foreground Cascading Deletion の区別。
- **クリーンルーム境界**：Kubernetes のコードや `metadata.ownerReferences` 配列・汎用 GC コントローラ・ファイナライザは持ち込まない。Nayutar では [[0009]]・[[0025]] の閉じた封筒 `meta` と [[0037]] の `spec/owner`（LKAL `.ref`）・葉パス所有権・純粋調整核の不変条件の上で、`spec/ownerUid` と `ActionDeleteOrphan` として独立に設計する。

## 検討した代替案

1. **SDK 実行外殻（`core/controller/roc.go`）で親不在時に直接 `Delete` を発行する案（不採用）**：
   - 2026-12-13 のレビューで最初に挙げられた案だが、調整判断を純粋核 `ReconcileWorkload` の外へ逃がすことになり、[[0051]] 決定 1（「外殻は核が返した操作の本体のみを実行する」）に正面から反する。また `nayutar-drt esr` や Lean 4 ESR モデルで孤立回収の正しさを検証できなくなるため不採用とした。
2. **`spec/ownerUid` を導入せず `spec/owner`（名前のみ）で判定する案（不採用）**：
   - 親 `workload` を削除して同名で即座に再作成したとき、新親が旧親の `unit` を区別できず誤って養子化してしまう（旧コンテナ設定や配置状態・実行履歴の混入）。また `WorkloadItem.UID` が欠落すると `RankMonitor` が同名再作成を外部入力の変化として認識できないため不採用とした。
3. **封筒の `meta` に `meta/ownerReferences` を新設する案（不採用）**：
   - [[0025]] 決定 2 は `meta` を閉じた 7 欄集合に固定しており、`meta` 変更は `core/resource/envelope`・`spec/Nayutar/Envelope.lean`（10 保護定理）・全書き込み入口・`core/k8smap` へ波及する。一方、`work.nayutar/unit` はすでに `spec/owner` を親所有部分木に持つため（[[0037]] 決定 3）、`spec/ownerUid` を同じ親所有部分木へ置くほうが最小変更で葉パス所有権とも一貫する。
4. **独立した汎用ガベージコレクタコントローラを新設する案（不採用）**：
   - 既存の `ScopesDisjoint`（`core/controller/scope.go:534-536`）は「同一種別に対して 2 つのコントローラが同時に `VerbDelete` を持つこと」を禁止している。別コントローラへ `work.nayutar/unit` の `VerbDelete` を与えると `workload` コントローラの余剰削除と衝突し、2 層合成 CORE 証明（[[0039]]）の前提を壊す。G0〜G1 で親子関係を持つ種別は `workload` → `unit` のみであり、`workload` コントローラの純粋核に統合するほうが非交スコープと合成証明をそのまま保てる。将来の多段親子種別で汎用 GC が必要になれば別 ADR で再評価する。
5. **親 `workload` にファイナライザを足し、全 `unit` 削除完了まで親削除をブロックする案（フォアグラウンド削除・不採用）**：
   - [[0025]] 決定 12（「猶予つきの削除とファイナライザは無い」）と [[0026]] 決定 8（「参照先の削除は止めない」）の前提を覆し、封筒・`Objects.Delete`・HTTP ワイヤ層・ノード状態機械の全面改定を要する。本 ADR の目的である孤立 `unit` 回収にはバックグラウンド削除で十分であり、猶予つき削除とファイナライザは将来の専用 ADR へ残す。
6. **`Objects.Delete` に `expectedUID` 引数を追加する案（不採用）**：
   - [[0004]]・[[0067]] のストア全体単調 `ModRev` の下で `Objects.Delete(ctx, obj, rev)`（`rev >= 1`）はすでに原子的に単一版・単一 UID を一意特定する。子側フェンスとしては RoC 再試行ループ（`checkThenDelete`）側で `EnvelopeUID(latest) == expectedUID` を検査すれば足り（親の古い観測による生存 `unit` 誤削除の防止は決定 2.2・4.1 の親側線形化可能フェンスが担う）、`Objects.Delete` と HTTP/2 `DELETE` の既存契約を変更する必要がない。
7. **既存の `ActionDelete` だけを使い `ActionDeleteOrphan` を設けない案（不採用）**：
   - 親生存時のレプリカ縮小（余剰削除）と、親不在・旧化身による孤立回収は、純粋核の判断経路・`WorkloadSpecRank` の寄与項・監査／試験のアサーションで明確に区別できる必要がある。`ActionDeleteOrphan` を独立の `ActionKind` とし、`ToRequest()` で既存 `VerbDelete` へ写像すれば、スコープや RoC 入口を増やさずに純粋核・DRT・単体試験の明瞭さを両立できる。

## 影響とトレードオフ

### 得るもの

- 親 `workload` 削除時に全子 `unit` が純粋調整核経由で確実に回収され、孤立 `unit` とノード配置の永続リークが解消される。
- 同名 `workload` の削除→再作成で、旧化身の `unit` が新化身へ誤養子化されず、かつ遅延した回収が新化身の `unit` を誤削除しない。
- `clustersim` の収束述語・`RankMonitor`・`nayutar-drt esr`・Lean 4 保護定理（22 定理）のすべてが親削除後の孤立回収および非誤削除安全性まで検証対象に含めるようになる。
- `Objects.Delete`・HTTP/2 ワイヤ層・`ControllerScope` の動詞集合・`spec/Nayutar/Envelope.lean`・`spec/Nayutar/K8sMap.lean` に破壊的変更を生じない。

### 失うもの・引き受けるリスク

- **ノードティアダウン完了前のキー消滅（バックグラウンド削除のトレードオフ）**：ファイナライザが無いため、`unit` はノードの `stopGraceMs` 猶予つき LIFO ティアダウン完了より前にストアから消える。[[0098]] 決定 4 の `meta/uid` フェンスにより旧ノードからのステータス誤上書きは防げる一方、同一ノードへ同名 `workload` が即座に再作成・再配置された場合、ノード局所の `ContainerID(unitID, containerName)`（`core/node/AGENTS.md:8`）と旧ティアダウンの競合は将来の「猶予つき削除・ファイナライザ」ADR（[[0025]] 決定 12）まで残る。
- **`spec/ownerUid` 導入・作成後不変性に伴う既存フィクスチャの更新**：`ValidateUnitSpec` が `spec/owner` と `spec/ownerUid` の共在を強制し、`ValidateUnitSpecTransition` が作成後の変更を禁止するため、`core/work`・`core/controller`・`core/sim/clustersim` の既存テストフィクスチャで `spec/owner` を設定している箇所へ実親 `workload` と一致する `spec/ownerUid` を補う必要がある。
- **ユーザー所有の保護 Lean ファイル 3 点へのパッチ適用が必要**：実装時にエージェントは `spec/Nayutar/Esr.lean`・`spec/Nayutar/Statements/Esr.lean`・`spec/comparator.json` を直接編集できないため、ユーザーによるパッチ適用とレビューを経て `lake comparator` で検証する手順が必要になる。

### 実装時の検証ゲート

実装完了の条件として、以下すべてが通ることを要求する。

1. `lkal schema check core/work/unit.schema.lkal` および既存の `core/work` スキーマ同期試験（`ValidateUnitSpec` の `owner`/`ownerUid` 共在拒否、`ValidateUnitSpecTransition` の作成後不変性全 5 入口試験 `TestUnitOwnerAndOwnerUIDImmutableAfterCreation`、12 規則 `WorkloadUnitScope` と `PlacementUnitScope` の非交性）。
2. `go test ./...`（`core/boundaries_test.go` の純粋核 AST 検査・`UnsafeWithoutSpecValidatorForTest` 境界検査、`core/controller` の純粋核・親側線形化可能フェンス試験 `TestADR0132_OrphanGCParentSideFence`・`checkThenDelete` UID/rev ガード・`recomputeForUnit`・`spec_rank_test.go` 単調性試験、`core/sim/clustersim` の親削除回収シナリオ・同名再作成シナリオ・種別別スナップショット遅延下の生存 `unit` 非削除試験 `TestControllerClusterSimPerKindSnapshotLagSparesLiveUnit`・`SkipAbsentWorkloadGC` 変異検出試験を含む）。
3. `go test -tags etcd ./core/controller/...`（実 3 メンバー etcd 上での親削除回収と並行 `unit-placement` CAS 競合）。
4. `go test -tags drt ./core/drt`（`nayutar-drt esr` で `esrKnownModelDivergences` 0 件と変異検出通過）。
5. ユーザーによる保護 Lean ファイル適用後の `(cd spec && lake build)`、`cmd/check-protected-theorems`、`(cd spec && lake comparator)`（22 保護 ESR 定理すべて、`sorry` なし、許容 3 公理のみ）、および `bash scripts/tests/test-comparator-rejections.sh`。

## 関連ADR

- [[0025]]：封筒の `meta/uid` 不変性（決定 6）を所有権束縛と削除 UID 検証の基盤とし、単一 `Txn` 削除・ファイナライザ不在（決定 12）を前提にバックグラウンド削除を採用する。
- [[0026]]：参照先の削除を止めない設計（決定 8）と逆参照索引を前提とし、親 `workload` 削除後の孤立 `unit` 回収をコントローラ側で担う。
- [[0037]]：`work.nayutar/unit` の親所有部分木（決定 3）へ `spec/ownerUid` を拡張する。
- [[0039]]：Lean 4 ESR モデルと `nayutar-drt esr` 1 対 1 照合・保護定理（決定 2・3）を親不在・UID・親側フェンス・`workload_absent_gc_esr`・`reconcile_workload_orphan_gc_safe`・`workload_orphan_gc_safe` へ拡張する。
- [[0042]]：`Statements` 推移的 import 閉包により `spec/Nayutar/Esr.lean` がユーザー所有の保護対象となる根拠。
- [[0051]]：純粋調整核と実行外殻の分離（決定 1）・`InScope`（決定 2）・RoC（決定 3）・非交スコープ（決定 5）を維持しつつ、決定 1 の抽象操作集合へ `ActionDeleteOrphan` を追加する。
- [[0052]]：結果不明 `K502`（決定 1）・対象不在時の `ErrNotFound` と版競合（決定 2）・作成専用 `CreateOnly`（決定 3）を孤立削除の再試行および同名再作成時の新規作成でそのまま利用する。
- [[0054]]：調整核 spec 操作の単調性契約（決定 1・2）へ `ActionDeleteOrphan` と旧化身・親不在時の厳密減少を組み込む。
- [[0064]]：`clustersim` 回復フェーズの収束述語（決定 5）へ削除済み親・旧 UID 孤立 `unit` 不在条件を追加する。
- [[0066]]：`clustersim` の `specRank` 実行時監視と DRT 対照（決定 1・2・7）へ `staleOwnerCount`・`AbsentWorkloadSpecRank`・`meta/uid` 外部入力比較を組み込む。
- [[0067]]：ストア全体単調版と版非再利用を、子側フェンスとして `Objects.Delete(ctx, obj, rev)`（`rev >= 1`）が単一版・単一 UID 削除を原子的に保証する根拠とする。
- [[0074]]：`clustersim` 揺らぎなし実行の台本由来上限（`AdminDeleteWorkload` の `MaxDeletes`・同名再作成の `MaxCreates = 2, MaxDeletes = 1`）を本 ADR の回収シナリオのオラクルに用いる。
- [[0094]]・[[0106]]：`ApplyExact` 導入時の条項単位改定様式を引き継ぎ、[[0051]]・[[0054]]・[[0066]] の改定点を整合させる。
- [[0098]]：ノード側ステータス書込器の `(meta/uid, spec/placement/node, spec/placement/epoch)` フェンスと `404`/`409` 即時 LIFO ティアダウン（決定 4）により、バックグラウンド削除後の遅延ノード書き込みを遮断する。
- [[0101]]：`ValidateUnitSpec` と遷移検証 `ValidateUnitSpecTransition`（`WithSpecTransitionValidator`）の `KindSchema` 不可分束縛により、`spec/owner`・`spec/ownerUid` の共在規則および作成後不変性を全 `EntranceSpec` 書き込み入口で一様に強制する。
- [[0102]]：`CheckUnitTemplateCompleted` ガード（決定 3）の適用対象を生存親と現化身所有 `unit` に限定し、未補完孤立 `unit` の回収を妨げないことを明確化する。
