---
title: スケジューラのデバイス割当書き込みを controller:unit-placement 単一 ActorID に統合し spec/placement/** 専有を維持する
status: accepted
date: 2026-12-07
depends-on: ["0030", "0051", "0078", "0094", "0096"]
---

# 0104: スケジューラのデバイス割当書き込みを controller:unit-placement 単一 ActorID に統合し spec/placement/** 専有を維持する

## コンテキスト

[[0096]] は `work.nayutar/unit` の `spec/placement` 配下に抽象デバイス割当（`spec/placement/devices/<r>`：`forNode`・`forRequest`（要求レコードの完全コピー）・`ids`）およびトポロジ拘束（`spec/placement/forTopology`）を配置し、配置コントローラ（`ReconcilePlacement`）がノード退避・要求変更に伴う陳腐化・孤立割当を `ActionPrune` で回収する契約を定めた（`core/work/unit.schema.lkal:90-154`・`core/work/bridge.go:315-340`・`core/controller/placement.go:68-181`）。

しかし、[[0013]]・[[0030]] が定める葉パス所有権（`core/resource/ownership`）の単一所有者排他と保守的削除のもとでは、`PlacementUnitScope()`（`spec/placement/**`、`core/work/schemas.go:164,265-267`）を許可された主体であっても、**異なる `ActorID` が書いた葉を配置コントローラ（`ActorID = "controller:unit-placement"`、`core/controller/scope.go:581-604`）が削除・置換することはできない**。現行の全書き込み入口における挙動は次のとおり実測・確認されている。

1. **`Objects.Prune` のサイレント no-op**：`PlanPrune` の評価集合 $M_A(d, \sigma) = D \cup \mathrm{dom}(\sigma_A)$ は呼び出し側アクタ $A$ が所有する葉のみを含み、他アクタ所有葉は退役対象に含めない（`core/resource/ownership/plan.go:746-764`）。そのため、別アクタ（仮に `controller:scheduler`）が `spec/placement/**` を書き込むと、`controller:unit-placement` の `Prune` は文書・所有権とも無変更のまま正常終了し（`core/resource/objects.go:1488-1494`）、陳腐化・退避・孤立割当が永久に残留する。
2. **混合所有での `L502` 恒久停滞**：`spec/placement/{node,epoch}` を `controller:unit-placement`、`spec/placement/devices/**` を別アクタが所有する混在状態では、全退避の `Prune` が自所有の必須欄 `node`・`epoch` のみを削除する一方、他アクタ所有の `devices/**` が残存するため `deletePruneSubRec`（`core/resource/ownership/project.go:360-386`）が `spec/placement` レコードを除去できず、必須欄欠落により `ks.validateSpec`（`core/resource/objects.go:1470`）が `L502` で fail-closed 拒否する。
3. **`Objects.Update` / `Objects.Patch` の `K201` 拒否**：命令的更新入口でも `ownership.CheckUpdate` / `CheckPatch` が他アクタ所有葉の変更・削除を `K201`（`CodeOwnershipConflict`）で拒否し（`core/resource/ownership/plan.go:1142-1148,1182-1189,1237-1243`）、[[0051]] の `ClassifyWriteError` はこれを再試行不可の fail-closed として停止させる（`core/controller/roc.go:50-61`）。
4. **正常回収の必要条件**：`spec/placement/**` 配下の全葉が同一 `ActorID`（`controller:unit-placement`）かつ `Origin = .created` で書かれている場合に限り、退避・陳腐化・孤立割当回収の `Prune` が成功する（`core/work/device_allocation_binding_test.go:447-465`・`core/controller/device_reconcile_test.go:574-657,1175-1408`）。

[[0078]]（G1 フルスケジューラのプリミティブ）と [[0090]]（スケジューラモデル検査器としての Quint 選定）は、この `ActorID` 所有権制約のもとで G1 スケジューラがどの主体・書き込み経路でデバイス割当を書き込むかを定めていない。本 ADR は、葉パス所有権・テナント分離・CAS/`epoch`・2 層 ESR 証明モデル・Quint 検証のすべてと矛盾しない単一の書き込み所有権アーキテクチャを固定する。

## 決定

> 本決定は設計（`proposed`）であり、G1 フルスケジューラの実装・Quint モデル・Lean/DRT 拡張は後続 ADR および実装タスクで実現する。

1. **G1 スケジューラの書き込み主体を単一 `ActorID`（`controller:unit-placement`）に統合し、`spec/placement/**` の単一アクタ専有を固定する。**
   - `work.nayutar/unit` の `spec/placement/**`（`node`・`epoch`・`devices/**`・`forTopology/**`）および `status/condition/{Scheduled,Evicted}` を書き込む主体は、G0 の最小配置コントローラから G1 フルスケジューラ（[[0078]]）へ進化した後も **`controller:unit-placement` の単一 `ActorID` に固定する**。
   - 独立した別 `ActorID`（例：`controller:scheduler`）を `spec/placement/**` へ併置しない。スケジューラと配置コントローラを 2 つの書き込みアクタに分離して同じ部分木を共有させると、葉パス所有権の単一所有者排他（[[0030]]）とコントローラ間スコープ非交条件 `ScopesDisjoint`（[[0051]]）の双方に構造的に衝突するためである。

2. **スケジューリング計算は `unit-placement` コントローラ内部の純粋核の差し替え・委譲として組み込む。**
   - `UnitPlacementControllerScope`（`core/controller/scope.go:581-604`）・`ScopedClient`・`RunnerCore`・`RoC` 外殻は維持し、G0 の単純辞書順選択（`SelectPlacementNode`）を G1 の純粋スケジューラ核（Gang 配置・階層トポロジ・構造化デバイス割当・プリエンプション・退避／陳腐化／孤立割当回収）へ統合・差し替える。
   - 計算アルゴリズム（ソルバ・候補フィルタ・トポロジ評価）は純粋 Go パッケージとして独立設計・単体試験・Quint ITF 差分検証できるが、ストアに対して `Apply` / `Prune` / `ApplyExact` / `PatchStatus` を発行する書き込み境界は必ず単一の `controller:unit-placement` 外殻に集約する。

3. **配置・再割当・回収の全遷移を同一 `ActorID` の `Origin = .created` と `meta/revision` CAS で完結させる。**
   - `spec/placement/**` の全葉は常に `controller:unit-placement` が `Origin = .created` で所有する。
   - 遷移ごとの書き込み入口は次のとおり固定する（いずれも `meta/revision` CAS 付き、[[0051]]・[[0052]]）：
     - **初回配置（`spec/placement` 不在 → 設定）**：`Objects.Apply` で `node`・`epoch = 1`・`devices`・`forTopology` を単一 CAS `Txn` で同時作成する。
     - **全解除（退避・プリエンプション・再割当不能な陳腐化）および孤立割当・不要 `forTopology` の部分削除**：`Objects.Prune`（全削除は空 spec、部分削除は残存 `placement` のみ宣言）を実行する。全葉が自アクタの `.created` 所有であるため、サイレント no-op も `L502` も `K201` も起きない。
     - **同一ノード上のデバイス再割当やノード移動を伴う原子的置換（`epoch + 1` と新旧 `devices/<r>`・`forTopology` の同時入替）**：[[0094]] の `Objects.ApplyExact` を使用する。新葉設定と自己 `.created` 退役葉の削除を単一 CAS `Txn` で実行するため、中間に未配置状態や旧デバイス割当を残さずに `epoch` を単調増加させられる。
   - 複数レプリカ構成での二重割当や競合は、別アクタ間の所有権調停ではなく、各 `unit` の `meta/revision` CAS（不整合時は最新スナップショット再読込＋純粋核再評価）と、`unit-placement` 実行外殻の単一アクティブ書込（リーダ選出または割当直列化）によって防ぐ。

4. **テナント分離・2 層 ESR 証明モデル・形式検証（Lean 4 + DRT + Quint）の役割境界を保つ。**
   - **テナント分離**：`UnitPlacementControllerScope` の `Tenants` 集合とテナントビュー境界（`/t/<tenant>/o/...`・`/t/<tenant>/own/...`）を維持する。G1 でクラスタ横断のデバイス空き容量や健全性を評価する入力は、既存の `/sys/nodes/`・`/sys/node-health/`（[[0092]]）と同様に読み取り専用 `/sys/` キーファミリー（G1 で追加するノードデバイス在庫等）から取得し、他テナントの `unit` 仕様を跨いで読み書き・参照しない。将来の認証 ADR（[[0051]] 決定 2 (a)〜(d)・[[0093]]）でも単一主体 `controller:unit-placement` の `ScopeResolver` へ 1 対 1 に写像できる。
   - **ESR 証明モデル**：`spec/Nayutar/Esr.lean` の 2 層コントローラ構造（`Actor` = `.workload` / `.placement`）・`ScopesDisjoint(WorkloadControllerScope, UnitPlacementControllerScope) == true`・`WorkloadGuarantee` / `PlacementGuarantee`・`two_layer_composed_core_esr`（[[0039]]・[[0054]]・[[0055]]・[[0072]]）の合成骨格を変更しない。G1 化に伴う変更は `.placement` 側の純粋調整核と `PlacementSpecRank` の拡張に局所化する。
   - **検証の分担**：
     - **Lean 4 + DRT（`ownership`）**：[[0030]] の保護定理（`prune_conservative_deletion`・`planMulti_foreign_frame`・`resolve_safety`）を一切弱めず、[[0094]] の `ApplyExact` を同一アクタ置換の形式根拠として `nayutar-drt ownership` で検証する。
     - **Lean 4 + DRT（`esr`）＋ `clustersim`**：2 層非交スコープ・`PlacementGuarantee`・`InScope`・[[0054]] の `spec` 単調性を維持する。
     - **Quint（[[0090]]）**：G1 スケジューラの Gang 全数配置・プリエンプション優先度単調性・弱公平性下の飢餓不在に加え、単一アクタ `controller:unit-placement` による `spec/placement/**` への原子的配置／退避／要求変更による陳腐化回収と `meta/revision` CAS 競合再試行の相互作用を `model/scheduler/`（Apalache＋TLC＋ITF 差分検証）でモデル検査する。

## 根拠（調査結果・出典）

### 1. 内部不変条件（コード上の根拠）

- **配置スキーマと内容拘束**：`work.nayutar/unit` は `spec/placement` 内に必須欄 `node`・`epoch` と任意欄 `devices`（`forNode`・`forRequest`・`ids`）・`forTopology` を持つ（`core/work/unit.schema.lkal:90-154`）。`work.DeviceAllocationState` は `spec/devices`・`spec/deviceTopology` と `spec/placement/{node,devices,forTopology}` の内容一致と孤立キーを判定する（`core/work/bridge.go:315-340`）。
- **`spec/placement/**` のスコープと `ActorID`**：`work.PlacementUnitScope()` は `Subtree("spec", "placement")` に `PermRegular`（`Set | Delete | Own`、`Resolve` なし）を与え（`core/work/schemas.go:136-165,263-267`）、`UnitPlacementControllerScope` は `Name: "unit-placement"` で `VerbApply`・`VerbPrune` と `status/condition/{Scheduled,Evicted}` の `VerbPatchStatus` を宣言する（`core/controller/scope.go:581-604`）。`ScopeResolver` 結合試験でも `controller:unit-placement` が `spec/placement/**` の唯一の所有者として機能する（`core/work/device_allocation_binding_test.go:447-465`）。
- **異 `ActorID` による `Prune` サイレント no-op**：`ownership.PlanApply` / `PlanPrune` の評価集合 $M_A(d, \sigma)$ は `e.Owner == in.Actor` の葉だけを `sigmaAPaths` に集め、他アクタ所有葉は `foreignPaths` へ分離する（`core/resource/ownership/plan.go:746-764`）。したがって他アクタ所有葉は `Prune` の退役削除対象に現れず、変化なしの場合は `Objects.applyExisting` がそのまま成功返却する（`core/resource/objects.go:1488-1494`）。
- **混合所有での `L502` 失敗**：`deletePruneSubRec` は子フィールドが空または `.defaulted` 葉のみになったときに限り中間レコードを削除する（`core/resource/ownership/project.go:360-386`）。`spec/placement` 内に他アクタ所有葉が残ると `spec/placement` レコードが削除されず、必須欄 `node`/`epoch` を欠いた状態で `ks.validateSpec(next)` に到達して `L502` 拒否となる（`core/resource/objects.go:1470`）。
- **命令的更新の `K201` と fail-closed 分類**：`Objects.Update`（`core/resource/objects.go:860`）と `Objects.Patch`（`core/resource/objects.go:1030`）は `ownership.CheckUpdate` / `CheckPatch` を呼び、他アクタ所有葉の変更・重複追加・削除をすべて `CodeOwnershipConflict`（`K201`）で拒否する（`core/resource/ownership/plan.go:1142-1148,1182-1189,1237-1243`）。`controller.ClassifyWriteError` は `K201` を `DispositionFailClosed`（再試行 0 回）に分類する（`core/controller/roc.go:50-61`）。
- **`Adopt` / `Release` の権限と `Origin` 制約**：`RequiredPerms` は `ActionExplicitAdopt` / `ActionExplicitRelease` に `PermOwn | PermResolve` を要求し（`core/resource/ownership/plan.go:96-109`）、`ownership.Adopt` は常に `OriginModified` のみを付与して `OriginCreated` を決して与えない（`core/resource/ownership/plan.go:975-1028`）。また `ownership.Release` は現所有者以外の呼び出しを `K201` で拒否する（`core/resource/ownership/plan.go:1031-1038`）。
- **`ScopesDisjoint` の非交要件**：`controller.ScopesDisjoint` は同一 `(group, kind)` の `EntranceSpec` で `ownershipScopesOverlap` が真、または `EntranceStatus` で `statusPrefixesOverlap` が真のとき `false` を返す（`core/controller/scope.go:475-546`）。別アクタのスケジューラが `spec/placement/**` や `status/condition/Scheduled` に書き込むと即座に非交条件が破れる。

### 2. 形式性質（Lean 4 保護定理）

- **`prune_conservative_deletion`**（`spec/Nayutar/Statements/Ownership.lean:26-37`）：`planLeaf` が削除操作（`docOp = some (.delete p)`）を発行できるのは `mode = .prune` かつ `inp.status = some (.owned inp.actor .created)` のときに限られる。
- **`plan_no_silent_overwrite`・`planMulti_foreign_frame`**（`spec/Nayutar/Statements/Ownership.lean:39-55,112-120`）：他アクタ $m \neq \mathrm{actor}$ が所有する葉 $p$ に対して、計画核はいかなる `docOp` も発行せず、`nextOwner.get p` も不変に保つ。[[0094]] の `ApplyExact` もこの枠組みを維持する。
- **`resolve_safety`**（`spec/Nayutar/Statements/Ownership.lean:95-106`）：`Release` は現所有者しか受理されず、`Adopt` で得られる所有権の `Origin` は必ず `.modified` であり、`Prune` 削除権を移転できない。
- **2 層 ESR・CORE 合成定理**（`spec/Nayutar/Statements/Esr.lean:24-34,49-78,161-168`、`spec/Nayutar/Esr.lean:387,443-467,1245,2253-2285`）：`two_layer_composed_core_esr` は `scopesDisjoint (workloadControllerScope [cfg.tenant]) (unitPlacementControllerScope [cfg.tenant]) = true` と 2 層 `Actor`（`.workload`・`.placement`）の `WorkloadGuarantee` / `PlacementGuarantee` の相互 `rely` 放電に依拠している。単一アクタ統合によりこの合成構造をそのまま保存できる。

### 3. 一次情報（先行事例の検証：`search_web`）

代替案 (d) として比較対象にした Kubernetes Dynamic Resource Allocation（DRA）の意味論について、`kubernetes.io` を優先ドメインとした `search_web` により一次情報を確認した。

- クエリ：`site:kubernetes.io/docs/concepts/scheduling-eviction/dynamic-resource-allocation/ ResourceClaim status.allocation reservedFor` / ドメイン：`kubernetes.io` / 引用 URL：https://kubernetes.io/docs/concepts/scheduling-eviction/dynamic-resource-allocation/
  - 確認事実：Kubernetes DRA ではスケジューラが Pod とは独立した `ResourceClaim` の `status.allocation` に割り当て詳細（デバイス情報等）を書き込み、`status.reservedFor` で利用許可 Pod を追跡して複数スケジューラ間の楽観的競合制御を行う。また `status.allocation`・`status.reservedFor` の更新には通常のステータス権限と分けた `resourceclaims/binding` 権限が用いられる。
- クエリ：`"kubernetes.io/docs/concepts/scheduling-eviction/dynamic-resource-allocation" ResourceClaim status.allocation` / ドメイン：`kubernetes.io` / 引用 URL：https://kubernetes.io/docs/concepts/scheduling-eviction/dynamic-resource-allocation/
  - 確認事実：`status.allocation` には割り当てられたデバイス詳細やノード制約（`nodeSelector`）が記録され、スケジューリング後に kubelet／DRA ドライバが参照するライフサイクルを採る。

## 検討した代替案

1. **代替案 (b)：独立したスケジューラ `ActorID`（例：`controller:scheduler`）＋所有権ハンドオフ機構（`Release`/`Adopt` または新規委譲プロトコル）**
   - **不採用の理由**：既存の `Release`/`Adopt` では、(i) コントローラは `PermResolve` を持たない（[[0051]] 決定 2）、(ii) `resolve_safety`（`spec/Nayutar/Statements/Ownership.lean:95-106`）により `Adopt` 後の `Origin` が必ず `.modified` となり `unit-placement` が `Prune` 自動削除権を得られない、(iii) 葉単位の `Release` → `Adopt` が多段 CAS となり途中障害で `.unowned` 葉が残留して `K206` 停滞を起こす。これを回避するために「`Origin = .created` 付き所有権移譲」や「強制奪取（force-takeover）」を新設すると、`plan_no_silent_overwrite`・`planMulti_foreign_frame`・`prune_conservative_deletion` という保護定理群の安全保証を弱めることになり、さらに 2 アクタが `spec/placement/**` を共有するため `ScopesDisjoint` が偽になって [[0039]]・[[0051]] の 2 層 CORE 合成証明も成立しなくなる。

2. **代替案 (c)：[[0094]]（`Objects.ApplyExact`）の導入を待ち、別アクタのスケジューラが書いた葉を `unit-placement` が `ApplyExact` で置換・削除する**
   - **不採用の理由**：技術的に不成立である。[[0094]] 決定 1.3 が明記するとおり、`ModeApplyExact` の評価集合 $M_A(d, \sigma)$ は依然として自アクタ `A` の所有葉のみを対象とし、他アクタ所有葉には一切触れない（`planMulti_foreign_frame` を維持する）。宣言葉が他アクタ葉と重なれば `K201` で拒否され、退役レコード配下に他アクタ葉が混在していれば `ks.validateSpec` が `L502` で fail-closed 停止する。[[0094]] は同一アクタ内での新葉設定と自己 `.created` 退役葉削除の原子化を解決する入口であり、異アクタ間の `spec/placement/**` 削除問題を解決しない。

3. **代替案 (d)：`unit` 本体から独立した割当専用リソース（Kubernetes DRA の `ResourceClaim`＋`status.allocation` 相当）を新設し、`unit` から `Ref` で参照する**
   - **不採用の理由**：次の 3 点で Nayutar の不変条件とコストに見合わない。(i) `unit` の `spec/placement`（ノード・`epoch`）と別オブジェクトのデバイス割当が 2 つの独立キーに分かれ、配置・退避・要求変更を単一 CAS `Txn` で原子更新できなくなる（2 オブジェクト間の不整合、参照検査 [[0010]] の逆参照索引と削除順序調整、孤立オブジェクト GC が新設される）。(ii) [[0096]] の中核である「単一 `unit` 文書スナップショットだけで `DeviceAllocationState` とノード側 `ToNodeUnitWithDevices` が陳腐化を即座に判定できる」性質が失われ、ノード側も 2 オブジェクトの同一リビジョン結合読取を強いられ、[[0078]] 決定 3 の多層 CRD 排除方針とも反する。(iii) 3 番目のリソース種別とコントローラが増えて 2 層 ESR 証明（`two_layer_composed_core_esr`）を 3 層へ再構成する負担が生じる。なお、将来「複数 `unit` を跨いで生存する永続デバイス予約」という明確な要件が生じた場合に限り、別 ADR で共有予約オブジェクトを再検討する余地は残る。

## 影響とトレードオフ

- **得るもの**：
  - [[0013]]・[[0030]] の単一所有者排他・`prune_conservative_deletion`・`planMulti_foreign_frame`・`resolve_safety` を一切弱めずに、G1 スケジューラのデバイス割当書込・退避・陳腐化回収・孤立割当回収をすべて同一 `ActorID`（`controller:unit-placement`）の単一 CAS `Txn`（`Apply` / `Prune` / [[0094]] `ApplyExact`）で完結させられる。
  - `WorkloadControllerScope` と `UnitPlacementControllerScope` の `ScopesDisjoint == true` および 2 層 ESR・CORE 合成骨格（[[0039]]・[[0051]]・[[0054]]・[[0055]]・[[0072]]）を維持でき、[[0096]] の単一文書内容拘束（`forNode`・`forRequest`・`forTopology`）とノード側単一スナップショット判定もそのまま保てる。
  - [[0078]] 決定 1 の「単一 `unit` 配置を要素数 1 の配置グループとして統一扱いし、別経路を並立させない」設計方針と完全に一致する。
- **失うもの**：
  - G0 の簡易配置コントローラと G1 のデバイス／Gang スケジューラを別プロセス・別 `ActorID` として同時に稼働させて同じ `unit` の `spec/placement/**` へ書き分ける構成は採れない（G1 移行時は配置核を置き換えるか、同一の `controller:unit-placement` 実行外殻の内側でモード切替する）。
  - 監査ログや `/own/` トライ上で「単純ノード配置」と「デバイス割当」を異なる `ActorID` として見分けることはできない（どちらも `controller:unit-placement` として記録される）。
- **引き受けるリスク**：
  - `controller:unit-placement` 単一アクタに G1 スケジューラ全体（Gang 配置・トポロジ・デバイス割当・プリエンプション・退避回収）が集約されるため、将来の高スケール環境でスループットや障害分離を要する場合、同一 `ActorID` のシャード分割（例：テナント／配置グループ単位の担当分割と `meta/revision` CAS）またはリーダ選出の設計が必須になる。
  - 同一ノード上のデバイス再割当やノード移動を中断なく原子置換するには [[0094]]（`Objects.ApplyExact`）の実現が前提となる。[[0094]] 実現前は全削除 `Prune` → 再配置 `Apply` の 2 往復となり、中間に未配置状態が一時的に露出しうる。
  - [[0078]] の `PlacementGroup`（複数 `unit` 間の Gang 配置）では複数 `unit` に跨る書き込みが必要になるため、単一オブジェクト CAS を跨ぐ部分配置の扱い（予約・ロールバック・タイムアウト）を G1 スケジューラ本体 ADR および Quint モデル（[[0090]]）で厳密に閉じる必要がある。
- **今後の検証ゲート**：
  1. **所有権・書き込み経路（Lean 4 + DRT + Go 結合試験）**：[[0094]] 実装時に `controller:unit-placement` 単一 `ActorID` による `Apply`（初回配置＋デバイス割当）→ `ApplyExact`（`epoch` 増加を伴うデバイス再割当・ノード移動）→ `Prune`（退避・陳腐化・孤立割当回収）の往復を `core/controller` と `core/resource` の結合試験（インメモリ・3 メンバー etcd）で検証する。あわせて、異 `ActorID` が `spec/placement/**` へ混入した場合に既存保護定理どおり `Prune` 無変更・`Update`/`Patch` `K201`・混合所有 `L502` となる否定対照を固定する。
  2. **2 層 ESR 契約（Lean 4 + DRT + `clustersim`）**：G1 配置核拡張時も `ScopesDisjoint(WorkloadControllerScope, UnitPlacementControllerScope) == true`・`PlacementGuarantee`・`reconcile_placement_in_scope`・`PlacementSpecRank` 単調性（[[0054]]）を維持することを `nayutar-drt esr` と `clustersim` で検証する。
  3. **G1 スケジューラモデル検査（Quint、[[0090]]）**：実装着手前に `model/scheduler/` で、単一アクタ `controller:unit-placement` が発行する `spec/placement/**` への原子的書込・退避回収・要求変更による陳腐化回収・`meta/revision` CAS 競合再試行を含むモデルについて、[[0078]] 決定 5 の (a)(b)(c) を Apalache＋TLC＋ITF 差分検証で合格させる。
- **未確認事項**：
  - G1 スケジューラ（[[0078]]）における複数 `unit` 間の Gang 原子的配置プロトコル（単一 `unit` の CAS `Txn` を複数 `unit` へまたがせて `InvNoPartialAllocation` を保つ具体的ステートマシンと予約表現）およびノードデバイス在庫 `/sys/node-devices/<node>` のスキーマは本 ADR の範囲外であり、後続の G1 スケジューラ／インベントリ ADR で定める必要がある。
  - G1 以降の認証 ADR（[[0051]] 決定 2 (a)〜(d)・[[0093]]）が導入する `controller:unit-placement` の実認証主体形式（例：システムコントローラ用の SPIFFE ID または専用主体型）と `ScopeResolver` 導出規則は未確定である。
  - 複数スケジューラレプリカの HA 構成において、単一アクティブ（リーダ選出）を採るか、テナント／シャード単位の分割配置を採るかは G1 スケジューラ実行外殻 ADR で実測評価する。
  - 本 ADR は設計（`proposed`）段階であり、`ApplyExact` を用いた `controller:unit-placement` のデバイス再割当試験・Quint モデル・G1 スケジューラ実装は未実行である。

## 関連ADR

- [[0010]]：テナント内 `Ref` 解決と書き込み時認可・逆参照索引。代替案 (d) の独立リソース参照に伴う逆参照・削除順序コストの根拠。
- [[0013]]・[[0030]]：葉パス所有権の単一所有者排他・保守的 `Prune`（`Origin = .created` 必須）・`Adopt`/`Release`（`PermResolve`・`Origin = .modified`）・保護定理 `prune_conservative_deletion` / `planMulti_foreign_frame` / `resolve_safety`。
- [[0039]]・[[0054]]・[[0055]]・[[0072]]：2 層コントローラ（`.workload`・`.placement`）の Lean 4 ESR・CORE 合成モデルと `spec` 単調性・実 CAS 競合モデル。
- [[0051]]・[[0052]]：コントローラ SDK の `ControllerScope`・`ScopesDisjoint`・3 類書き込み失敗分類（`K201` は fail-closed）・`meta/revision` CAS と結果不明 `K502`。
- [[0078]]：G1 フルスケジューラの Gang 配置・階層トポロジ・構造化デバイス要求・デバイス健全性シグナルと、`spec/placement/**` 専有方針。
- [[0090]]：G1 フルスケジューラのモデル検査器としての Quint 選定・バックエンド使い分け・ITF 差分検証契約。
- [[0092]]：`/sys/node-health/<node>` 読み取り専用キーファミリーと `UnitPlacementControllerScope` の `/sys/` 拡張様式。
- [[0093]]：SPIFFE ID と `identity.Principal` の多層検証。将来のサーバ境界 `ScopeResolver` 統合先。
- [[0094]]：同一アクタ内の宣言葉設定と自己 `.created` 退役葉削除を単一 CAS で行う `Objects.ApplyExact`（他アクタ葉には触れず、代替案 (c) を否定しつつ本決定の原子的再割当を支える）。
- [[0096]]：`spec/placement/devices/<r>`（`forNode`・`forRequest`・`ids`）・`spec/placement/forTopology` のスキーマと `ReconcilePlacement` の陳腐化／孤立割当回収契約。


