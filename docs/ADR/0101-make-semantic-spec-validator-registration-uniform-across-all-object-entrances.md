---
title: 種別固有の SpecValidator を KindSchema に束縛し、全オブジェクト書き込み入口で一様に強制する
status: proposed
date: 2026-12-07
depends-on: ["0027", "0029", "0096"]
---

# 0101: 種別固有の SpecValidator を KindSchema に束縛し、全オブジェクト書き込み入口で一様に強制する

## コンテキスト

[[0027]] は `core/resource.KindSchema` を 1 リソース種別の宣言的スキーマ検証・既定値補完・参照規則導出の単一単位として定め、[[0088]] は作成経路限定の `meta` 部分スキーマも同じ `KindSchema` へ束縛した。一方、[[0096]] が導入した `work.nayutar/unit` と `work.nayutar/workload` のセマンティック検証（`timeSliced` のコンテナ数が `maxClients` を超えないこと、および `spec/placement/devices/*/forNode` が `spec/placement/node` と一致すること）は LKAL v0.3 スキーマ単独では表現できないため、Go 側の検証フック `resource.SpecValidator`（`core/resource/objects.go:50`）および `work.ValidateUnitSpec` / `work.ValidateWorkloadSpec`（`core/work/admission.go:49-76`）として実装されている。

しかし現行の登録機構では、`SpecValidator` が `KindSchema` とは切り離された**`resource.Config` 単位の任意マップ**（`resource.SpecValidators`、`core/resource/objects.go:54,66`）として扱われている。`Objects` は 5 つの `spec` 書き込み経路（`Create` `core/resource/objects.go:677`、`Update` `:857`、`Patch` `:1027`、`applyCreate` `:1372`、`applyExisting` `:1473`（`Apply` と `Prune` の双方））すべてで `ks.validateSpec` の直後に `runSpecValidator` を呼ぶものの、`Config.SpecValidators` が空でも `validateSpecValidatorsMap`（`core/resource/objects.go:117-135`）はエラーを返さず、`runSpecValidator`（`:141-144`）は静かに素通りする。

この分離が原因で、呼び出し側ごとに登録が食い違う構造的欠陥が生じている。

- `core/wire/handler.go:42-43,94-102,649-658` は `Schemas` と `SpecValidators` を別フィールドとして受け取り `openWriteObjects` へ転送するだけなので、`wire.New` に `work.Schemas()` を渡して `SpecValidators` を忘れた呼び出し側は HTTP/2 境界（[[0029]]）でセマンティック検査を黙って落とす。
- 非テストの `resource.NewObjects` 呼び出し 3 箇所のうち、`core/sim/clustersim/ctrl_harness.go:919-927` は `work.Schemas()` と `work.SpecValidators()` を両方渡しているが、`core/sim/clustersim/sim.go:566-573`（[[0032]]）は `SpecValidators` を渡さずに構築している（現状は `:397-464` の合成スキーマを使うが、種別スキーマを共有した瞬間に検証器が欠落する）。
- さらに、`work.Schemas()` を使う多数のコントローラ／シミュレーション／ワイヤ試験（`core/sim/clustersim/controller_clustersim_test.go:1198-1202`、`contention_focused_test.go:92-96,141-145,371-375`、`contention_gaps_test.go:132-136`、`core/controller/controller_test.go:94-98,2657-2661`、`core/wire/wire_meta_test.go:28` 等）が `SpecValidators` を省略しており、シミュレーションや結合試験が本番では拒否される `unit`/`workload` の `spec` を受理する状態になっている。
- `resource.ScanStoredSpecs`（`core/resource/scan.go:43`）も `resource.Schemas` のみを受け取るため、`Config` 側に分離された `SpecValidator` へ到達できない。

ここで満たすべき不変条件は次の 4 点である。

1. **種別登録とセマンティック検証の不可分性**：ある種別の `KindSchema` を登録したすべての書き込み入口で、その種別に付随するセマンティック検証器が必ず同じ順序で実行されること。
2. **依存方向の維持（循環 import 禁止）**：`core/resource` は種別非依存の基盤層であり、`core/work` や `core/netpol` などの種別パッケージを import してはならない。
3. **試験用バイパスの安全な分離**：既存の違反オブジェクトに対する `Prune`・`Update`・`Patch` の拒否を確かめる試験（`core/resource/spec_validator_test.go:37-47`、`core/wire/spec_validator_test.go:380-391`）やスパイ検証器試験（`core/resource/spec_validator_test.go:611-695`）を壊さず、かつ非テストコードからのバイパスを禁止すること。
4. **機械的な境界検証**：非テストコード内の `resource.Objects` 構築箇所とバイパス禁止が `core/boundaries_test.go` で継続検査されること。

## 決定

> **注記（設計段階）**：本 ADR は設計（`proposed`）であり、以下に示す API 変更・`core/work` 束縛・`core/boundaries_test.go` 検査はいずれも未実装である。

**`resource.Config.SpecValidators` および `wire.Config.SpecValidators` による独立した任意登録を廃止し、`SpecValidator` をコンパイル済み種別定義 `*resource.KindSchema` に不可分に束縛する。あわせて、テスト専用の明示的バイパス入口と非テストの `resource.Objects` 構築箇所を `core/boundaries_test.go` の AST 検査で機械的に保護する。**

具体的な仕様は次の 5 点とする。

1. **`*resource.KindSchema` への `SpecValidator` 束縛と不変性の強制（`core/resource/schema.go`）**
   - `KindSchema` に非公開フィールド `specValidator SpecValidator` を追加し、束縛入口として `(*KindSchema).WithSpecValidator(fn SpecValidator) (*KindSchema, error)` を設ける。
   - `WithSpecValidator` はレシーバを変更せず、`raw`・`metaSchema`・`specSchema`・`statusSchema`・`refRules` を引き継いで `specValidator = fn` を設定した新しい `*KindSchema` を返す。`k == nil`、`k.specSchema == nil`、`fn == nil`、および既に `k.specValidator != nil` である場合の上書きはいずれも fail-closed でエラーを返す。
   - `KindSchema` に非公開メソッド `validateSpecSemantics(doc lkal.Record) error` を置く。`specValidator == nil` なら `nil` を返し、非 `nil` なら `doc` の `spec` レコードに対して `specValidator` を実行し、既存の `mapSpecValidatorErr`（`core/resource/objects.go:165-192`）で `*envelope.Error{Kind: envelope.ErrMalformed}` へ写像する。
   - 実行位置と入口分離は現行契約を維持する。`Objects` の全 5 つの `spec` 書き込み経路（`Create`・`Update`・`Patch`・`applyCreate`・`applyExisting`（`Apply` と `Prune`））で、`ks.validateSpec` の直後・所有権検査および `checkRefs` の前に `ks.validateSpecSemantics` を呼ぶ。読み取り・削除・`status` 入口（`Get`・`List`・`Delete`・`Explain`・`Adopt`・`Release`・`UpdateStatus`・`PatchStatus`）では呼ばない。
2. **`Config.SpecValidators` の廃止と `core/work` 側での束縛（`core/resource`・`core/wire`・`core/work`）**
   - `resource.SpecValidators` マップ型、`resource.Config.SpecValidators`、`Objects.specValidators`、`validateSpecValidatorsMap`、および `wire.Config.SpecValidators`・`wire.Handler.specValidators` をすべて廃止する（`resource.SpecValidator` 関数型のみ残す）。
   - `core/work/schemas.go` の `init()` で、`compiledUnitSchema` に `ValidateUnitSpec`、`compiledWorkloadSchema` に `ValidateWorkloadSpec` を `WithSpecValidator` で束縛する。これにより `work.UnitSchema()`・`work.WorkloadSchema()`・`work.Schemas()`・`work.RegisterSchemas()` のどれを用いても、スキーマ登録とセマンティック検証器が不可分になる。
   - 独立登録ヘルパ `work.SpecValidators()` と `work.RegisterSpecValidators()` は廃止する。純粋検証関数 `work.ValidateUnitSpec`・`work.ValidateWorkloadSpec` は単体検証・試験用に維持する。
   - `core/resource` は引き続きどの種別パッケージも import しない。
3. **非テスト全書き込み入口の一様化（`core/wire`・`core/sim/clustersim`）**
   - `core/wire/handler.go` の `wire.New` と `openWriteObjects` は `Schemas` のみを `resource.NewObjects` へ渡すだけで、`Schemas` 内の全種別のセマンティック検証を自動適用する。
   - `core/sim/clustersim/ctrl_harness.go:919-927` は `Schemas: work.Schemas()` のみで従来と同一の検証を適用する。
   - `core/sim/clustersim/sim.go:566-573` は現行の合成スキーマ（`compileClusterSchemas()`）をそのまま維持しつつ、将来 `work.Schemas()` 等の本番種別スキーマを取り込んだ瞬間にセマンティック検証が漏れなく有効化される構造へ揃える。
4. **テスト専用の明示的バイパス入口（`core/resource/schema.go`）**
   - 既存の違反オブジェクトをストアへ事前投入する試験（`core/resource/spec_validator_test.go:37-47` や `core/wire/spec_validator_test.go:380-391`）および既存種別にスパイ検証器を差し替える試験（`core/resource/spec_validator_test.go:611-695`）のために、`(*KindSchema).UnsafeWithoutSpecValidatorForTest() *KindSchema` を 1 つだけ用意する（レシーバを変更せず `specValidator = nil` のコピーを返す。スパイ試験は `UnsafeWithoutSpecValidatorForTest().WithSpecValidator(spy)` で構成できる）。
5. **`core/boundaries_test.go` による AST 境界検査の追加**
   - `core/boundaries_test.go` のモジュール全体 AST 走査（[[0032]]）に次の 2 検査と負例スニペット試験を追加する：
     - **テスト専用バイパスの非テスト禁止**：`*_test.go` 以外のすべての Go ファイルで `UnsafeWithoutSpecValidatorForTest` の参照を失敗させる。
     - **非テスト `resource.Objects` 構築箇所の許可リスト列挙**：非テスト Go ファイル内のすべての `resource.NewObjects(...)` 呼び出しおよび `resource.Objects{...}` / `Objects{...}` 構築を抽出し、許可リスト（現行は `core/resource/objects.go` の `NewObjects` 本体、`core/wire/handler.go` の `openWriteObjects`、`core/sim/clustersim/ctrl_harness.go`、`core/sim/clustersim/sim.go` の 4 箇所）以外の未登録構築、および `Config` リテラルで `Schemas` を省略した構築を失敗させる。

## 根拠（調査結果・出典）

本決定は外部製品や慣例ではなく、本リポジトリの内部不変条件と実装の棚卸しに基づく。

- **種別単位の単一登録原則との整合（[[0027]]・[[0088]]）**：[[0027]] はかつて `Config` に別置していた `References` を廃止し、`KindSchema`（`core/resource/schema.go:26-32`）へ参照規則導出を集約した。[[0088]] も作成時 `meta` 検証を `Config` フックではなく `KindSchema.metaSchema` に収めた。セマンティック検証器だけを `Config.SpecValidators` として別マップに分離する現状は、この設計原則に反している。
- **任意マップ分離によるサイレント欠落の実測証拠**：
  - `core/resource/objects.go:97-101,117-135,141-152` は `Config.SpecValidators` が空でも正常扱いとし、書き込み経路 5 箇所（`Create` `:677`、`Update` `:857`、`Patch` `:1027`、`applyCreate` `:1372`、`applyExisting` `:1473`）で検証を完全に飛ばす。
  - 非テスト Go コード全体の `resource.Objects` 構築箇所は 4 箇所のみである：`core/resource/objects.go:87`（コンストラクタ本体、`&Objects{` は `:102`）、`core/wire/handler.go:649`（`openWriteObjects`）、`core/sim/clustersim/ctrl_harness.go:919`、`core/sim/clustersim/sim.go:566`。このうち `ctrl_harness.go:924` のみが `work.SpecValidators()` を明示し、`wire/handler.go:655` は呼び出し側依存、`sim.go:566-573` は未指定である。
  - `work.Schemas()` を渡しながら `SpecValidators` を欠く試験は `core/sim/clustersim/controller_clustersim_test.go:1198-1202`・`contention_focused_test.go:92-96,141-145,371-375`・`contention_gaps_test.go:132-136`・`core/controller/controller_test.go:94-98,2657-2661`・`controller_etcd_test.go:97-101,328-332`・`scope_roc_runner_test.go:1549-1553,1674-1678,3544-3548`・`core/wire/wire_meta_test.go:28`・`schema_v03_boundary_test.go:175`・`core/k8sdiff/scenarios_k8sdiff_test.go:277` に広がっており、任意登録では人手による同期が維持できないことが実証されている。
- **循環 import を起こさない依存構造**：`core/work/schemas.go:16`・`core/work/admission.go:8`・`core/netpol/schema.go:11` はいずれも `core/resource` を import しており、`core/resource/objects.go:3-24` と `core/resource/schema.go:3-15` は種別パッケージを一切 import しない。`KindSchema.WithSpecValidator` による束縛はこの一方向依存をそのまま保つ。
- **既存の AST 境界検査基盤との整合**：`core/boundaries_test.go`（`walkGoFiles` `:1358-1380`、`TestControllerPureCoreBoundary` `:1477-1524`）は既にモジュール全体の非テスト Go ファイルを AST 解析し、禁止参照や構造境界を通常の `go test ./...` で強制している。

## 検討した代替案

1. **`Config.SpecValidators` を残し、検証器が欠けた種別があれば `NewObjects` / `wire.New` を失敗させる（必須種別の列挙またはプロセス大域レジストリ）**
   - 不採用理由：`core/resource` に `work.QualifiedUnit` 等の種別名をハードコードすると層境界を破り（あるいは循環 import を招き）、逆に `init()` で埋めるプロセス大域の必須登録簿を置くと、どのパッケージを import したかに依存する隠れた大域状態が生じる。しかも呼び出し側が `Schemas` と `SpecValidators` を二重管理する冗長性自体が残る。
2. **全入口を 1 つの上位コンストラクタ（例：`NewStandardObjects`）に集約し、直接の `resource.NewObjects` 呼び出しを禁止する**
   - 不採用理由：新しい種別パッケージ（`core/netpol` や今後の Export / `Binding` 等）が増えるたびに上位集約パッケージへ依存を寄せ続ける必要があり、単一種別だけを扱う試験や独自合成スキーマを使う `core/sim/clustersim/sim.go:397-464`、および任意の `resource.Schemas` を受け取る `core/wire`（[[0029]]）の汎用性と衝突する。
3. **テスト専用バイパス API を一切設けず、不正文書の事前投入は生の `tenant.Store` 書き込みで手組みさせる**
   - 不採用理由：`Objects.Create` は封筒正規化・UUID 付与に加えて `own/` の圧縮トライ符号化と `ref/` 逆参照索引を一貫して構築する（`core/resource/objects.go:655-701`）。`core/resource/spec_validator_test.go:37-47` や `core/wire/spec_validator_test.go:380-391` に `o/` と `own/` の生バイト列を手組みさせると、所有権トライの内部表現変更に対して試験が脆くなる。明示的な `UnsafeWithoutSpecValidatorForTest` を 1 つに絞り、`core/boundaries_test.go` で非テスト利用を全面禁止する方が安全性と保守性の均衡に優れる。
4. **`core/sim/clustersim/sim.go:566` に `SpecValidators: work.SpecValidators()` を足す局所修正に留める**
   - 不採用理由：`sim.go` は現在 `work.Schemas()` ではなく `compileClusterSchemas()`（`:397-464`）の合成スキーマ（`"workload"`・`"secret"`）を使っているため、修飾名の異なる `work.SpecValidators()` を渡しても実行されず、`wire.New` の呼び出し側や多数のコントローラ／シミュレーション試験、さらに将来の新規入口・新規種別における取りこぼしを何ら解消しない。

## 影響とトレードオフ

- **得るもの**：`KindSchema` と `SpecValidator` が不可分になることで、`core/wire`・`core/sim/clustersim`・コントローラ試験・将来の API サーバ本体の全書き込み入口でセマンティック受理規則が構造的に一致する。`resource.Config` と `wire.Config` から `SpecValidators` 関連の重複コードと設定ミス（孤立検証器・`nil` 検証器・登録忘れ）を一掃でき、将来 `ScanStoredSpecs`（`core/resource/scan.go:43`）など `Schemas` のみを受け取る検査系へ拡張する際も追加引数が不要になる。
- **失うもの**：`resource.SpecValidators`・`resource.Config.SpecValidators`・`wire.Config.SpecValidators`・`work.SpecValidators()`・`work.RegisterSpecValidators()` を廃止する破壊的 API 変更が入り、`core/wire`・`core/sim/clustersim/ctrl_harness.go` および既存試験（`core/resource/spec_validator_test.go`・`core/wire/spec_validator_test.go`・`core/work/admission_test.go`・`core/work/device_allocation_binding_test.go`）の追従修正が必要になる。
- **引き受けるリスク**：これまで `work.Schemas()` のみを渡して `SpecValidators` を欠いていた既存試験群の中にセマンティック規則違反のフィクスチャが潜んでいる場合、実装後にそれらが失敗として顕在化する（本来の仕様違反の露見でありフィクスチャ側を正す）。また `UnsafeWithoutSpecValidatorForTest` は Go の公開メソッドであるため外部モジュールからの参照自体はコンパイラでは止められないが、リポジトリ内は `core/boundaries_test.go` の AST 検査で非テスト利用を確実に遮断する。
- **今後の検証ゲート**：実装時に (1) `go test ./...`（`core/boundaries_test.go` に追加する `UnsafeWithoutSpecValidatorForTest` 非テスト禁止検査、非テスト `resource.Objects` 構築箇所の許可リスト列挙検査、および負例スニペット試験を含む）が全件通過すること、(2) `core/resource/spec_validator_test.go` と `core/wire/spec_validator_test.go` で `work.Schemas()` のみを渡した `Objects` と `wire.Handler` が全 5 書き込み経路（`Create`・`Update`・`Patch`・`Apply` 作成／更新・`Prune`）で違反 `unit`/`workload` を `ErrMalformed`（HTTP `422`）で拒否し読み取り・削除・`status` 入口では呼ばれないことを検証すること、(3) `go test -tags etcd ./core/resource/ ./core/wire/ ./core/controller/` で 3 メンバー etcd 結合試験に回帰が無いこと。
- **未確認事項**：本 ADR は設計（`proposed`）段階であり、`KindSchema.WithSpecValidator`・`UnsafeWithoutSpecValidatorForTest`・`core/boundaries_test.go` の AST 検査・既存呼び出し箇所の移行はいずれも未実装・未実行である。現在 `work.Schemas()` のみを渡している既存試験群の全フィクスチャが検証器自動適用後もそのまま通過するかは、実装後の `go test ./...` 実行まで未確認である。また `resource.ScanStoredSpecs`（`core/resource/scan.go:43`）が保存済み文書スキャンに `validateSpecSemantics` を含めるか（およびその `ScanViolation.Code`）は本 ADR の範囲外とし別途検討する。

## 関連ADR

- [[0027]]（`depends-on`）：`KindSchema` による種別単位のコンパイル・既定値補完・値検証・参照規則導出の一本化。本 ADR は同じ単一登録の原則をセマンティック `SpecValidator` へ拡張する。
- [[0029]]（`depends-on`）：HTTP/2 LKAL-JSON ワイヤ層（`core/wire`）と 2 入口 Patch のストア結合。本 ADR は `wire.Config.SpecValidators` を廃止し `Schemas` のみで全書き込み入口の検証を一様化する。
- [[0096]]（`depends-on`）：`work.nayutar/unit`・`work.nayutar/workload` のセマンティック検証規則を導入した設計。本 ADR はその登録漏れを構造的に排除する。
- [[0032]]：`core/sim/clustersim` と `core/boundaries_test.go` の AST 境界検査を導入した ADR。本 ADR は非テストの `resource.Objects` 構築箇所の統一と `core/boundaries_test.go` による機械的保護をその基盤に載せる。
- [[0062]]・[[0069]]：コントローラ統合 `clustersim` ハーネス（`core/sim/clustersim/ctrl_harness.go`）の設計。本 ADR によりハーネスも `Schemas: work.Schemas()` のみで本番と同一のセマンティック検証を共有する。
- [[0088]]：種別 `meta` 部分スキーマを `KindSchema` へ束縛して作成経路で強制した先例。種別固有の検査を `KindSchema` 自身に持たせる方針を共有する。
- [[0095]]：LKAL スキーマ言語 `0.3` 採用と `KindSchema` の `0.3` 対応・`ScanStoredSpecs` に関わる並行設計。


