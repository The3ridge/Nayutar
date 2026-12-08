---
title: LKAL スキーマ言語 0.3 を採用し、現在 Go 側で強制しているスキーマ規則を全スキーマへ移行する
status: accepted
date: 2026-12-06
depends-on: ["0001", "0026", "0027", "0028", "0029", "0030", "0031", "0033", "0037", "0088"]
---

# 0095: LKAL スキーマ言語 0.3 を採用し、現在 Go 側で強制しているスキーマ規則を全スキーマへ移行する

## コンテキスト

[[0027]] は LKAL v0.2.0（`lkal-schema = "0.2"`）を採用し、環境宣言・システム内部記録・リソース封筒・種別スキーマ・ワイヤ形式の検証を埋め込みスキーマへ集約した。しかし、スキーマ言語 0.2 は単一フィールド単位の型・範囲・正規表現しか表現できず、レコード内の兄弟フィールド間の大小比較（`backoffBaseMs <= backoffMaxMs`、`ports.min <= ports.max`）、フィールド有無の排他・必須組（`peerTenant` / `peerCIDR`、`cordon` / `devices` / `links`、所有権トライ節点の `s` / `c`）、タグ値による形状切替（`patch` の `op` → `value`、`watch_event` の `type`、`explain` の `state`）、および同一文書内のマップキー参照（`netpol` の `peerTenant` → `tenants`）を書けなかった。結果として、これらの規則は Go の手書き検査として分散し、`lkal check --schema` 単体では違反を検出できなかった。

さらに、別 ADR（`proposed` の [[0096]]）で導入予定の構造化デバイス要求は、量（`.quantity`）の上下限・排他境界・弁別子付きレコード・文書内キー参照を必要とする。これに対し、LKAL 側で 2026-12-06 に `v0.3.0`（タグ `v0.3.0`、LKAL ADR 0015）が公開され、9 つのキーワード（`min-exclusive`、`max-exclusive`、`unit-scales`、`discriminator`、`variant`、`at-least-one`、`at-most-one`、`non-decreasing`、`key-ref`）と検証コード `L511`・`L512` が追加された。

また、現行コードの確認により次の 2 点も明らかになった。

1. `core/resource/schema.go:625,662,715` の `build{Meta,Spec,Status}Subschema` および `core/work/schemas.go:190` の `compileUnitTemplateSubschema` が `lkal-schema = "0.2"` をハードコードしており、`checkNoStructuralCycles`（`core/resource/schema.go:353-381`）・`checkOrderedSets`（`:400-431`）・`checkDisallowedInSection`（`:495-529`）・`extractSpecRefRules`（`:531-605`）・`stripRefTargets`（`:675-710`）が `variant` ブロックと `root` 直下の 0.3 制約を走査しない。
2. `core/work/schemas.go` の `Decode*` 関数群（`:474,587,656,808,864,937,1008,1104,1244,1258`、特に `:529-552,709-740,774-779`）はコントローラ熱経路（`DecodeWorkloadItem` / `DecodeUnitItem`）から呼ばれる内部復号器であり `schema.ValidateValue` を呼ばないため、現行の 0.2 スキーマが拒否する 4 種の入力（`env` キー `"1A"`、重複マウント `destination`、`options = [""]`、`stopGraceMs = 3600001`）を直接渡せば受理する。また `core/netpol/schema.go:99-106` の `DecodeTenantPolicySpec` も `ValidateValue` を呼んでいない。外部入力を受け付ける境界でコンパイル済みスキーマ検証を徹底し、内部復号器の責務境界を明文化する必要がある。

プロジェクトオーナーは次の 3 方針を決定した。(1) 公開タグ `v0.3.0` を採用する（pseudo-version・`replace` は使わない）、(2) Nayutar の全スキーマを `lkal-schema = "0.3"` へ移行し、0.2 で書けなかったためだけに Go 側で強制していた規則をスキーマへ移す、(3) 本 ADR は `KindSchema` の 0.3 対応により [[0096]] の土台を整えるが、構造化デバイス要求自体は設計しない。

**実装状況：決定 1（`go.mod:6` の `github.com/Kaikei-e/LKAL v0.3.0`・`go.sum:7-8`、`.github/workflows/ci.yml:125` の `go install github.com/Kaikei-e/LKAL/cmd/lkal@v0.3.0`、`core/ci_test.go:169`、およびローカル `lkal v0.3.0` CLI）は作業ツリーで実装済み（未コミット）であり、通常の全試験、全 Lean–Go 差分試験（DRT）、およびその etcd 版が `v0.3.0` 上で通過している。決定 2〜8（全スキーマの `"0.3"` 化、`KindSchema` 0.3 対応、規則移行、Go 重複検査削除、境界試験、移行スキャン、文書更新）はすべて未実装の設計である。**

## 決定

### 1. LKAL v0.3.0 の採用とツールチェーン固定（作業ツリーで実装済み・未コミット）

1. **Go モジュール依存を `github.com/Kaikei-e/LKAL v0.3.0` に固定する（実装済み）。**
   - `go.mod:6` の `github.com/Kaikei-e/LKAL` を公開タグ `v0.3.0` に固定し、`go.sum:7-8` のハッシュを `v0.3.0` へ更新済み。pseudo-version およびローカル `replace` は使用しない。
2. **CI と検証試験の `lkal` 導入版を `v0.3.0` に揃える（実装済み）。**
   - `.github/workflows/ci.yml:125` の `go install github.com/Kaikei-e/LKAL/cmd/lkal@v0.3.0` を更新済み。
   - 同じ行を文字列検査で固定している `core/ci_test.go:169`（`TestLkalJobDecodesTheDevelopmentDeclaration`）を `@v0.3.0` へ更新済み。
3. **ローカル開発環境とハーネスの扱い（実装済み）。**
   - 開発環境の `PATH` 上の `lkal` を `v0.3.0` へ更新済み。編集後フック本体（`scripts/agent-harness/post_edit_checks.py:51-67` および `internal/agentharness/policy/postedit.go`）は版固定を持たず `PATH` 上の `lkal` を呼ぶため実装変更は要らない（フィクスチャと試験文言の更新は決定 8 に列挙する）。
   - 作業ツリー上で通常の全試験・全 Lean–Go 差分試験（DRT）・etcd 版 DRT が `v0.3.0` で通過することを確認済み。
4. **データ文書の版は変えない。**
   - すべてのデータ文書および LKAL-JSON ペイロードは従来どおり `@lkal "0.1"`（`"$lkal":"0.1"`）のままとする（LKAL ADR 0015 決定 1）。

### 2. 全追跡スキーマ（＋新規 1 件）の `lkal-schema = "0.3"` 化と移行順

1. **対象スキーマ一覧（全 20 件）**
   - `git ls-files '*.schema.lkal'` で追跡中の 19 件すべて、および `proposed` の [[0092]] が導入する未追跡 1 件（計 20 件）のヘッダを `lkal-schema = "0.3"` に統一する。
     1. `config/dev.schema.lkal`
     2. `core/liveness/evictions.schema.lkal`
     3. `core/liveness/node.schema.lkal`
     4. `core/netpol/kind.schema.lkal`
     5. `core/netpol/netpol.schema.lkal`
     6. `core/node/node.schema.lkal`
     7. `core/resource/envelope/envelope.schema.lkal`
     8. `core/resource/ownership/ownership.schema.lkal`
     9. `core/resource/patch/patch.schema.lkal`
     10. `core/store/tenant/tenant.schema.lkal`
     11. `core/wire/error.schema.lkal`
     12. `core/wire/explain.schema.lkal`
     13. `core/wire/list.schema.lkal`
     14. `core/wire/resolve.schema.lkal`
     15. `core/wire/watch_event.schema.lkal`
     16. `core/work/configmap.schema.lkal`
     17. `core/work/secret.schema.lkal`
     18. `core/work/unit.schema.lkal`
     19. `core/work/workload.schema.lkal`
     20. `core/nodehealth/nodehealth.schema.lkal`（新規・未追跡。[[0092]] 追跡時に `"0.3"` で確定する）
   - `core/sim/clustersim/sim.go:399,446` 等のシミュレーション用インラインスキーマも `"0.3"` へ揃える。既存の単体試験が持つ `"0.2"` 互換試験フィクスチャは後方互換性確認として残してよい。
2. **移行順序（CI を途中で赤にしない 4 段階）**
   - **段 1（依存・CLI 更新 — 作業ツリーで完了済み・未コミット）**：`go.mod` / `go.sum`、`.github/workflows/ci.yml:125`、`core/ci_test.go:169`、ローカル `lkal` を `v0.3.0` に更新済み。0.3 コンパイラは現行 `"0.2"` スキーマを無修正で受理し、この段単独で全試験・全 DRT・etcd DRT が通過している。
   - **段 2（`KindSchema` と部分スキーマコンパイラの 0.3 対応）**：決定 3 の変更（版伝播、`variant` 走査、`root` 0.3 制約拒否、`variant` 内 `.ref` 全面拒否、`spec` 内レコード値型（`.record`・`.map`）`default` 拒否、バリアント非依存の補完前 `.defaulted` 剥がし＋再補完）と専用試験・プロパティベース試験を入れる。
   - **段 3（スキーマの `"0.3"` 化・規則移行・境界検証整合・重複削除）**：全スキーマのヘッダを `"0.3"` に上げ、決定 5 の移行表に従って 0.3 キーワードを宣言し、`core/netpol.DecodeTenantPolicySpec` へスキーマ検証・`core/k8smap/codec_envelope.go:99` へ補完後検証を追加し、証明済みの重複 Go 検査のみを削除し、規則ごとの検証試験・変異対照試験・決定 6 の境界別 4 ケース試験・決定 5.2 の移行スキャン検査を入れる。
   - **段 4（文書更新と実現 ADR）**：決定 8 の文書・コメントを更新し、完了を記す後続の実現 ADR（`supersedes` なし・`depends-on` による条項単位の改定）を起票する。

### 3. `KindSchema`・部分スキーマコンパイラの 0.3 対応と `Complete`／`.defaulted` の扱い

1. **元スキーマの `lkal-schema` 版を全部分スキーマへ伝播する。**
   - `core/resource/schema.go` の `buildMetaSubschema`（`:625`）・`buildSpecSubschema`（`:662`）・`buildStatusSubschema`（`:715`）は、`lkal-schema = "0.2"` の固定埋め込みを廃止し、入力スキーマ `data` の `lkal-schema` 文字列（`"0.2"` または `"0.3"`）をそのまま転写する。
   - `core/work/schemas.go:190` の `compileUnitTemplateSubschema` も `lkal-schema = "0.2"` の固定埋め込みを廃止し、`workload.schema.lkal` の `lkal-schema` を転写する。あわせて `def` の転写は固定 3 種（`mount`・`container-spec`・`unit-template`、`:193-197`）に限定せず `workload.schema.lkal` の `def` ブロック全体（`defRec`）を転写し、[[0096]] のような追加 `def` が入っても欠落しないようにする。
2. **`KindSchema` の全 AST 走査を `variant`（入れ子を含む）に対応させる。**
   - `checkNoStructuralCycles`（`core/resource/schema.go:353-381`）：レコード仕様の `variant` マップ内の各バリアント本体の `field` と入れ子 `variant` を再帰的に走査し、バリアント経由の循環 `def` も拒否する。
   - `checkOrderedSets`（`:400-431`）と `checkOrderedSetMap`（`:450-493`）：レコード仕様の `variant` と入れ子 `variant` 配下の `.map` も走査対象に含める。さらに `checkOrderedSetMap` は `.map` の `value` レコードの `variant` 配下を再帰走査し、**`.map` 値レコードの `variant` 内に `field "order"` を宣言することをコンパイル時に拒否する**（LKAL ADR 0015 決定 4 により `.map` の `unique-by` は本体フィールドしか指せないため、`variant` 内の `order` は [[0028]] 決定 1 の双方向一意性保証を破る）。
   - `checkDisallowedInSection`（`:495-529`）：`meta` と `status` 配下の `variant` および入れ子 `variant` を再帰走査し、その中の `.ref` 型および `default` 宣言を拒否する（[[0025]]・[[0026]]・[[0027]]）。
   - `extractSpecRefRules`（`:531-605`）：`spec` 配下の `variant` および入れ子 `variant`（`use = &def/...` を経由して到達する `def` 内を含む）を走査し、**`variant` 本体配下に `.ref` 型（`typeAllows(resolved, "ref")`）を宣言することを名前付き番兵エラー（例：`ErrVariantRefNotSupported`）でコンパイル時に fail-closed 拒否する**。
     - **理由（実測済み）**：`variant "a"` が `field "cfg" { field "r" { type = .ref, targets = [&secret] } }` を宣言し、兄弟 `variant "b"` が同一パスに `field "cfg" { type = .any }`（または `open = true` のレコード）を宣言すると、LKAL 0.3 はこのスキーマおよび `mode = .b` 下での `cfg.r = &secret/s1` を受理する。ところが `refs.Schema`（[[0026]] 決定 4）は弁別子を見ず `sourcePath`（`spec/cfg/r`）のみで照合するため、`variant "a"` から導出した規則が `variant "b"` の `.any`／`open` 位置にも適用され、[[0027]] の「`.any` や `open` 下の `Ref` は fail-closed 拒否する」不変条件が破れる。したがって、兄弟 `variant` 間の `.ref` 対競合検査案は撤回し、弁別子付き参照規則を必要とする具体用途が生じるまで `variant` 内 `.ref` を一律禁止とする。
   - `stripRefTargets`（`:675-710`）：妥当な `KindSchema` には `variant` 内 `.ref` が現れないが、防御的に `variant` マップも再帰走査して `.ref` の `targets` を剥がす。これにより `specSchema` が `L508` を先に出して `refs.Prepare` の `refs.ErrKind` と誤り順序（[[0026]] 決定 6）を壊す事態を防ぐ。
   - `augmentClosedStatus`（`:735-786`）：閉じた `status` レコードに `observedGeneration` と `condition` を自動補完する際、`status` 配下の `variant` がこれらと同名のフィールドを宣言していれば LKAL 0.3 の外側シャドーイング禁止（`L606`）がコンパイル時に拒否する。封筒所有欄の乗っ取り防止としてこれを維持する。
3. **`root` 直下の 0.3 制約（セクション横断を含む）は `CompileKindSchemaFile` でコンパイル時拒否する。**
   - `KindSchema` は [[0025]] の 2 入口分離（`EntranceSpec` と `EntranceStatus`）および [[0088]] の作成経路限定 `meta` 検証に合わせ、`root` を独立した 3 部分スキーマ（`metaSchema`・`specSchema`・`statusSchema`）へ分割する。
   - したがって、`root` 直下に置かれた `at-least-one`・`at-most-one`・`non-decreasing`・`discriminator`・`variant`・`key-ref` は、分割後の部分スキーマで忠実に評価できない（たとえば `at-least-one = ["spec", "status"]` や `key-ref { from = "status/...", to = "spec/..." }` は入口分離に反し、同一セクション内に閉じた `key-ref` は LKAL ADR 0015 決定 6 に従い共通の親である `field "spec"` / `field "status"` / `field "meta"` の中に宣言すべきである）。
   - `CompileKindSchemaFile` は `root` 直下に上記 6 キーワードのいずれかが存在すれば、現行の `root` `open = true`（`core/resource/schema.go:80-82`）や未知ルート欄（`:133`）と同じ `resource:` コンパイルエラーで fail-closed 拒否する。`field "meta"`・`field "spec"`・`field "status"` の内部および `def` 内での 0.3 キーワードはすべて許可し、各部分スキーマへそのまま保持する（ただし決定 3.2 の `variant` 内 `.ref` 禁止・`.map` 値 `variant` 内 `order` 禁止および決定 3.4(a) のレコード値型（`.record`・`.map`）`default` 禁止を満たすこと）。
4. **レコード値型（`.record`・`.map`）`default` の禁止と、`Complete` 前のバリアント非依存 `.defaulted` 剥がし＋再補完。**
   - **確認した LKAL 0.3 の仕様と公開 API 境界**：LKAL ADR 0015 決定 7（`:165-169`）および `LKAL/schema/complete.go:120-153` のとおり、`Complete` は `resolveVariantChain` で有効な弁別子に対応する `variant` 鎖だけを解決し、本体と選ばれた `variant` の `default` のみを補完する（選ばれなかった `variant` の `default` は注入しない）。また LKAL `schema` パッケージの公開 API は `ID`・`Version`・`Compile`・`CompileFile`・`Default`・`Complete`・`Validate`・`ValidateValue` のみであり（`LKAL/schema/{schema,validate,complete}.go` で確認済み）、「ある欄が現在の弁別子のもとで有効か」を判定する API は持たない。Nayutar 側で弁別子解決を再実装することは `AGENTS.md` の LKAL 原則に反する。
   - **旧案（レコード型 `default` 許容＋非選択バリアント空レコード除去）の破綻（実測済み）**：実物の `schema.Complete` と `ownership.MarkCompletedDefaults` 上のシミュレーションにより、旧案には次の 4 つの欠陥があることが確認された。(1) レコード型 `default`（`retry { default { attempts = 3 }; field "attempts" { default = 1 } }`）があると無関係な `Patch` で `attempts` が `3 → 1` へ無言変化する。(2) `limits { default { cpu = 2 }; field "cpu" { required = true } }` では葉の剥がし後に `limits = {}` が残って `L502` となり以後の全書き込みが失敗する。(3) `variant "a"` で `cfg` が `.record`（`default { x = 1 }`）・`variant "b"` で `cfg` が `.int` のとき `cfg = {}` が残って `L501` になる。(4) `Objects.Update` の GET-modify-PUT で弁別子を変えたとき、旧バリアントの既定値（例：`opt = 10`）が `.defaulted` のまま新バリアントへ残留する。さらに `.map` 型への非空 `default`（例：`m { type = .map, value { type = .int }, default { k = 1 } }`）でも、`Complete` が生成したマップエントリが `.defaulted` として記録され、剥がしがそのエントリを除去して空マップ `m = {}` を残し、`Complete` が既存空マップを再補完しないため、無操作 GET→`Update` で `m = {k: 1}` が `m = {}` へ変化して `generation` が進み、`min-entries = 1` があれば以後の `Update`/`Patch`/`Apply` がすべて `L504` で失敗する（実測済み）。
   - **決定 (a)：`CompileKindSchemaFile` はレコード値型（`.record`・`.map`）フィールドへの `default` 宣言を名前付きエラーで拒否する。**
     - `spec`（`field "spec"` 自身および配下の全フィールド・`variant`・`.map` 値・`.list` 要素・到達可能な `def`）において、レコード値型である `.record` および `.map`（`types` 共用体で `.record` または `.map` を含む場合、ならびに `.any` にレコード／マップ値の `default` を持つ場合も含む）に `default` を宣言することを、名前付き番兵エラー（例：`ErrRecordDefaultNotSupported`）でコンパイル時拒否する。
     - `meta` と `status` は既にすべての `default` をコンパイル時拒否しており（`core/resource/schema.go:98-100,119-121,505-507`）、`Complete` にも渡されない（`completeCandidate` は `k.specSchema.Complete` のみ実行、`:202-269`）。
     - 追跡中の全 `*.schema.lkal`（19 件＋`core/nodehealth/nodehealth.schema.lkal`）に `.record` 型および `.map` 型の `default` が 0 件であることを `rg` で確認済みである（既存の単体試験フィクスチャ `core/resource/schema_test.go:689,820-829` の `field "spec" { default {} }` のみが該当し、実現時に更新する）。
   - **決定 (b)：バリアント非依存の補完前 `.defaulted` 葉剥がし＋再補完。**
     - `completeCandidate` を実行する既存オブジェクトの全書き込み入口は、`Complete` の**直前**に純粋ヘルパ `stripDefaultedForRecomplete` を呼び、**バリアントに関する知識を一切使わず**、所有状態が `.defaulted` であり、その書き込みが宣言しておらず、かつ保存済み文書 `old` から値が変化していない**すべての `spec/**` 葉**を除去する。
     - その後、`ks.completeCandidate`（`schema.Complete`）が選択済みバリアントに対して有効な既定値だけを正確に再実体化し、`ownership.MarkCompletedDefaults`（`core/resource/ownership/plan.go:681-708`）がそれらを `.defaulted` として再記録する。
     - 決定 (a) により `Complete` がレコードやマップを生成することは一切ないため、葉の剥がしによって `Complete` 由来の空レコードや空マップが残留することは起きない。したがって旧案の「非選択バリアントに属する空レコードのボトムアップ除去条件」は撤回する。
   - **決定 (c)：適用対象入口（`Complete` を実行する全書き込み入口）。**
     - **`Objects.Apply`**（`core/resource/objects.go:1075,1150` → `applyExisting:1301,1351-1362`）：`planRes.NextState` で `StateDefaulted` のまま残っており（同一書き込みで宣言された葉は `PlanApply` で既に `StateOwned` へ遷移済み）、かつ `old` と値不変の `spec/**` 葉をすべて剥がし、剥がした文書を `ks.completeCandidate` と `MarkCompletedDefaults` の `rawDoc` に渡す。
     - **`Objects.Prune`**（`core/resource/objects.go:1154,1205` → `applyExisting:1301,1351-1362`）：`Apply` と同一の `applyExisting` 経路を共有する。
     - **`Objects.Update`**（`core/resource/objects.go:712,748-763`）：GET-modify-PUT での旧バリアント既定値残留を防ぐため、`oldOwn` で `StateDefaulted` かつ `canonical` で `old` と値不変の `spec/**` 葉をすべて剥がし、剥がした文書を `ks.completeCandidate`・`ownership.CheckUpdate`（`core/resource/ownership/plan.go:1251-1253` が削除済み `StateDefaulted` を無権限で消す）・`MarkCompletedDefaults` の `rawDoc` に渡す（呼び出し側が値を変更した葉は不変でないため剥がされず、`CheckUpdate:1156-1161` で `StateOwned` に昇格する）。
     - **`Objects.Patch`**（`core/resource/objects.go:869,905-928`）：`oldOwn` で `StateDefaulted`、`canonical` で `old` と値不変、かつ `canonicalOps` のいずれの `.set` 対象パス（自身・先祖・子孫）にも含まれない `spec/**` 葉をすべて剥がし、剥がした文書を `ks.completeCandidate`・`ownership.CheckPatch`（`plan.go:1251-1253`）・`MarkCompletedDefaults` に渡す。
     - **[[0094]] の `Objects.ApplyExact`**（実現後、同じ `applyExisting` 経路を共有）。
     - （注：`Objects.Create`［`:537,566`］と `applyCreate`［`:1208,1248`］は既存保存状態と既存 `.defaulted` 葉を持たない新規作成経路であるため剥がし対象はない。）
   - **決定 (d)：保証する性質と検証オラクル。**
     - **P1（不変性）**：弁別子も既定値関連欄も変更しない書き込みは、現行挙動とバイト単位で同一の保存状態（`o/`・`own/`・`generation`・`Txn` 省略可否）を生む。
     - **P2（弁別子切替の完全性）**：弁別子変更後、非選択バリアントの `.defaulted` 欄は 1 つも残らず、選択済みバリアントのすべての既定値が存在し `.defaulted` として記録される。
     - **P3（非破壊性）**：書き込みが宣言（または値を変更）した葉、および非 `.defaulted`（`StateOwned`・`StateUnowned`）の葉は決して除去されない（旧バリアントにユーザー所有葉が残っていれば `validateSpec` が fail-closed に `L503` で拒否する）。
     - **オラクル**：現行の `ownership` / `patch` DRT スイート（`core/drt/ownership_drt_test.go`・`core/drt/patch_drt_test.go`）は `Objects`・`Complete`・`MarkCompletedDefaults` を一切参照しておらずこの経路に到達しない（`rg` で確認済み）。したがって検証ゲートは、自動生成したバリアント付きスキーマと文書列に対して `Objects`（`Apply`・`Prune`・`Update`・`Patch`、実現後は `ApplyExact`）上で P1・P2・P3 を検査する**プロパティベース試験**、および**変異対照 3 種**（(1) 剥がしを無効化、(2) 値変更済み葉も剥がす、(3) `StateOwned` 葉も剥がす）とする。

### 4. 検証エラー（`L511`・`L512` を含む）の封筒・ワイヤへの写像

1. **現行の写像経路（実コード確認済み）**
   - `core/resource/schema.go:202-286`：`completeCandidate`・`validateMeta`・`validateSpec`・`validateStatus` は、`schema.ValidateValue` / `schema.Complete` の返した `*lkal.ErrorList` を一括して `toMalformedEnvelopeErr`（`:271-286`）へ渡し、先頭エラー `el.Errors[0]` の `Code`・`Msg`・`Hint` を `Detail`、`first.Path` を `Path` に入れた `&envelope.Error{Kind: envelope.ErrMalformed}` を返す。Go 側に `L5xx` コードごとの分岐はなく、`L508` だけが `stripRefTargets`（`:645-710`）で抑止されて `refs.Prepare` の `refs.ErrKind` に委ねられている。
   - `core/wire/errors.go:610-619`：`mapBackendError` は `envelope.ErrMalformed` を HTTP `422 Unprocessable Content`（`KindUnprocessable`、`Status: http.StatusUnprocessableEntity`、`Path: ee.Path`、`Message: ee.Detail`）に写像する（`core/wire/wire_meta_test.go:78-79` で検証済み）。
   - `core/resource/patch/patch.go:417-419`：`patch.Decode` は `Schema().Validate(f)` の失敗を `toMalformedErr`（`&patch.Error{Kind: patch.Malformed}`）に写像し、`core/wire/errors.go:567-573` が同じく HTTP 422 `KindUnprocessable` に写像する。
   - 非封筒スキーマ（`config/dev`、`core/liveness`、`core/nodehealth`、`core/node`、`core/netpol`、`core/wire`、`core/resource/ownership`）は `*lkal.ErrorList` をそのまま、または各パッケージ固有の入力／破損番兵エラー（`ErrCorruptRecord`・`ErrInvalidInput`・`ownership.CodeInvalidInput`）で包んで返す。
2. **`L511` と `L512` の扱い**
   - `L511`（`conflicting fields`、`at-most-one` 違反）および `L512`（`unresolved key reference`、`key-ref` 違反）は、いずれも**単一文書内の構造制約違反**であり、別オブジェクトへの参照検査（[[0026]] の `refs.ErrKind` / `refs.ErrNotFound`）ではない。
   - したがって、どちらも既存の `L501`〜`L507`・`L509`〜`L510` と同じ経路に乗せ、`core/resource` では `envelope.ErrMalformed`（`Detail` に `L511` / `L512` と hint を保持）、`core/wire` では HTTP 422 `KindUnprocessable` に写像する。新しい `envelope.ErrorKind` や `wire.ErrorKind` は追加しない。

### 5. スキーマ移行表と Go 側検査の存廃（引き算優先）

「引き算優先（subtract first）」に従い、**その Go 検査へ到達するすべての経路が事前にスキーマ検証を通ることを証明でき、かつ Lean モデル／DRT による照合対象でない場合に限り** Go 側の重複検査を削除（`REMOVE`）する。Lean／DRT が照合する純粋核、スキーマを通らずに Go 構造体から直接呼ばれる入口、または未シリアライズ構造体欄を検査する符号化器は維持（`KEEP`）する。

| # | スキーマパス | 0.3 キーワード（違反コード） | 現行 Go 検査（`file:line`） | Lean / DRT 照合 | Go 検査の存廃と根拠 |
| --- | --- | --- | --- | --- | --- |
| 1 | `core/node/node.schema.lkal:244-255` (`def "unit"`), `core/work/workload.schema.lkal:110-121` (`def "unit-template"`), `core/work/unit.schema.lkal:142-153` (`root/spec`) | `non-decreasing "backoff" = ["backoffBaseMs", "backoffMaxMs"]`（`L504`） | `core/node/lifecycle/lifecycle.go:72-74`（`core/node/config.go:270`, `core/work/bridge.go:153` から呼出） | なし（`spec/Nayutar/Node.lean:20-43` に対象なし） | **KEEP** — `lifecycle.Spec.Validate` は `nodesim` や直接 `lifecycle.Spec` を組み立てる Go 呼び出し元からスキーマ未経由で到達可能。`workload`・`unit` スキーマへの追加により、従来 `ToNodeUnit` まで漏れていた違反を `Objects` 受理時点で遮断できる。 |
| 2 | `core/netpol/kind.schema.lkal:8-22`, `core/netpol/netpol.schema.lkal:8-22` (`def "port-range"`) | `non-decreasing "range" = ["min", "max"]`（`L504`） | `core/netpol/netpol.go:377`（`Compile` の `ErrInvalidPortRange`） | **あり**（`spec/Nayutar/Netpol.lean:290-300`, `core/drt/netpol_drt_test.go:45`） | **KEEP** — Lean モデルと `nayutar-drt netpol` が `ErrInvalidPortRange` を照合しており、`netpol.Compile(PolicyBundle)` もスキーマ未経由で直接呼べる。 |
| 3 | `core/netpol/kind.schema.lkal:35-44`, `core/netpol/netpol.schema.lkal:35-44` (`def "rule"`) | `at-least-one "peer" = ["peerTenant", "peerCIDR"]`（`L502`）＋ `at-most-one "peer" = ["peerTenant", "peerCIDR"]`（`L511`） | `core/netpol/schema.go:194-196`（`decodeRuleRecord` の `hasPeerTenant == hasPeerCIDR`） | なし（Lean `Netpol.lean:286` は型付き `PeerKind` を受け取る） | **REMOVE（前提条件付き）** — 非公開関数 `decodeRuleRecord` は `decodeTenantPolicyBody`（`:149`）経由で `DecodeBundle`（`:71` で `compiledBundleSchema.ValidateValue` 済）と `DecodeTenantPolicySpec`（`:99-106`、現行は未検証）の 2 経路のみから呼ばれる。**`DecodeTenantPolicySpec` の先頭に `compiledKindSchema` の `spec` スキーマ検証を追加**すれば全到達経路がスキーマ検証済みとなるため、`:194-196` を削除する。 |
| 4 | `core/netpol/netpol.schema.lkal:81-92` (`root`) | `key-ref "peer-tenant" { from = "tenants/*/rules/*/peerTenant", to = "tenants" }`（`L512`） | `core/netpol/netpol.go:356-361`（`Compile` の `ErrUnknownPeerTenant`） | **あり**（`spec/Nayutar/Netpol.lean:287-289`, `core/drt/netpol_drt_test.go:44`） | **KEEP** — Lean モデルと `nayutar-drt netpol` が `ErrUnknownPeerTenant` を照合しており、`netpol.Compile` も直接呼べる（単一テナントの `kind.schema.lkal` には `tenants` マップが無いため対象外）。 |
| 5 | `core/resource/patch/patch.schema.lkal:8-26` (`def "op"`) | `discriminator = "op"` ＋ `variant "test"` / `"set"`（`value` 必須 `.any`）＋ `variant "del" {}`（`L502` / `L503`） | `core/resource/patch/patch.go:370-382`（`FromRecord`）, `:537-545`（`validateOps`） | **あり**（`spec/Nayutar/Patch.lean:58-65,270-280`, `core/drt/patch_drt_test.go:80-85`） | **KEEP** — Lean モデルと `nayutar-drt patch` が `fromRecord` と `opOk` を照合しており、`FromRecord`・`Apply`・`ApplyEntrance` は `patch.Decode` を経ずに直接呼べる。 |
| 6 | `core/wire/watch_event.schema.lkal:91-108` (`root`) | `discriminator = "type"` ＋ 4 `variant`（`put`: `revision` **`required = true`**・`min = 1`・`object` 必須、`delete`: `revision` **`required = true`**・`min = 1`・`target` 必須、`bookmark`: `revision` **`required = true`**・`min = 0`・任意 `initialEventsEnd`、`error`: `error` 必須）（`L502`/`L503`/`L504`；検証用断片は `review-e/rev/3-watch-event.*` で `lkal v0.3.0` 検証待ち） | `core/wire/codec.go:151-229`（`EncodeWatchEvent`）, `:255-322`（`DecodeWatchEvent` の `:257-262,278-283,295-300,308-310`） | なし | **分離：`EncodeWatchEvent`（`:151-229`）は KEEP / `DecodeWatchEvent`（`:257-262,278-283,295-300,308-310`）は REMOVE** — `EncodeWatchEvent` は Go 構造体 `WatchEvent` のうち `ev.Type` の欄だけを選ぶため、余剰構造体欄を省くとスキーマに渡らず無言脱落する。一方 `DecodeWatchEvent` は単一入口であり `:240` で必ず `watchEventSchema.Validate(f)` を通るため、3 バリアントすべてで `revision` に `required = true` を宣言したうえで、variant の有無・`revision` 必須／下限の Go 重複検査を削除する（`:263-270` の `envelope.CheckShape` と `meta/revision` 一致検査は維持）。 |
| 7 | `core/wire/explain.schema.lkal:8-28` (`def "leaf"`) | `discriminator = "state"` ＋ `variant "owned"`（`owner`・`origin` 必須）＋ `variant "unowned" {}` ＋ `variant "defaulted" {}`（`L502` / `L503`） | `core/wire/codec.go:487-500`（`EncodeExplain`）, `:588-606`（`DecodeExplain` の `:589-591,604-606`） | なし | **分離：`EncodeExplain`（`:487-500`）は KEEP / `DecodeExplain`（`:589-591,604-606`）は REMOVE** — `EncodeExplain` は非 `.owned` 葉で `Owner`/`Origin` を出力しないため構造体検査が要る。一方 `DecodeExplain` は単一入口であり `:521` で必ず `explainSchema.Validate(f)` を通るため、`:589-591,604-606` を削除する（制御文字検査 `ownership.ValidateActorID` `:593-595` とパス正準性 `:552-558` は維持）。 |
| 8 | `core/nodehealth/nodehealth.schema.lkal:46-70` (`root`、未追跡・[[0092]]） | `at-least-one "section" = ["cordon", "devices", "links"]`（`L502`） | `core/nodehealth/record.go:87-89`（`Record.IsEmpty`）, `:368-370`（`encodeRecord`）, `:506-508`（`DecodeRecord`） | なし | **分離：`Record.IsEmpty`（`:87-89`）は KEEP / `encodeRecord`（`:368-370`）・`DecodeRecord`（`:506-508`）は REMOVE** — `Record.IsEmpty()` は `core/nodehealth/registry.go:252,258` の自動削除判定に使うため残す。`encodeRecord` は `:403` の `encodeCompactLKAL`（`:316` で `ValidateValue`、`:405` で `ErrInvalidInput` 包装）を必ず通り、`DecodeRecord` は `:459` で `nodeHealthSchema.Validate(f)`（`:460` で `ErrCorruptRecord` 包装）を必ず通るため、2 か所の空検査を削除する。 |
| 9 | `core/resource/ownership/ownership.schema.lkal:8-29` (`def "node"`) | `at-least-one "content" = ["s", "c"]`（`L502`）＋ `field "c"` に `min-entries = 1`（`L504`、0.2 語彙） | `core/resource/ownership/codec.go:498-500`（`s`・`c` 双方不在）, `:504-506`（空 `c`） | なし（Lean は抽象 `State` のみで圧縮トライ JSON を持たず、`ownership_drt_test.go:1267` は Go 往復試験のみ） | **REMOVE** — 非公開関数 `parseTrieNode`（`:406`）の唯一の到達経路は `parseTrieMap` ← `ownership.Decode`（`:279-286`）であり、`:284` で必ず `ownershipSchema.Validate(f)` を通る（`Encode` も `:243` で検証）。一方 `s` は任意欄で弁別子にできず `a` はリスト `actors` の添字であるため、残りのトライ不変条件（`codec.go:474-497`）は Go に残す。 |

**0.3 へ移さず Go 検査を維持する項目（不適合・仕様外の確認結果）**：
- `min-exclusive` / `max-exclusive` / `unit-scales`：現行スキーマに `.decimal`・`.quantity` がない（[[0096]] で利用する）。
- `core/node/node.schema.lkal` の `unit.runtimeClass` → `runtimes`：`runtimes` は任意欄で不在時は Go 側で既定表 `{runc: io.containerd.runc.v2}` を補う（`core/node/config.go:179-188`）が、`key-ref` は `to` マップ不在を空集合として `L512` にするため使えない。
- `core/netpol/{kind,netpol}.schema.lkal` の `protocol` → `ports`：`protocol` は `default = .any` を持つため `discriminator` にできない（LKAL ADR 0015 決定 4）。
- `core/liveness/evictions.schema.lkal` の `granted` 非減少順：リスト要素間の単調性は表現できない（`core/liveness/record.go:263,301`）。
- その他のドメイン規則（正準絶対パス `core/node/config.go:139-150,303-311`・`core/work/bridge.go:91-109`、CIDR/IP 解析・非重複・順序 `core/node/config.go:401-436`・`core/netpol/netpol.go:252-308`、`unit.tenant` と `netpol`/ブリッジ導出 `core/node/config.go:211-225`、CDI 名 `core/node/config.go:357-399`、バイト予算 `core/nodehealth/record.go:411-422`、正準バイト列一致 `core/liveness/record.go:254,308`・`core/nodehealth/record.go:510`、`watch_event` の `revision == object.meta.revision` と `list` のキー一致 `core/wire/codec.go:126,267`、`dev-etcd` のループバック URL 検査）は引き続き Go で強制する。

**`non-decreasing` の受理集合に関する注意（補完前 vs 補完後）**：LKAL ADR 0015 の仕様により `non-decreasing` は欠落フィールドに既定値を注入せずに検査する。そのため、`backoffBaseMs = 500000` のみを指定し `backoffMaxMs` を省略した不完全文書は、単体 CLI の `lkal check --schema` を通過する一方、既定値補完（`backoffMaxMs = 300000`）後に検証する受理経路（`Objects`・`node.DecodeConfig`・`work.ToNodeUnit`・補完後 `k8smap`）では `L504` で拒否される（実測済み）。これは設計上の挙動であり、受理集合の一致主張は**既定値補完後に検証する経路**に限定する。

**保存済みオブジェクトの移行規則**：
1. **規則**：移行した規則の補完後受理集合が、書き込み受理境界で置き換える Go 検査と一致するなら、既存の保存済みオブジェクトを無効化しない。一方、保存済み種別の書き込み受理境界において既存より**厳格（stricter）**になる規則は、デプロイ前に当該種別の保存済みオブジェクトを全件スキャンすることを必須とする。
2. **スキャン方式の選択（テスト／デプロイ前専用スキャンツールを採用、起動時チェックは不採用）**：
   - API サーバ起動時チェックではなく、**テストおよびデプロイ前専用のオフライン・スキャン検査ツール（ヘルパ）**を採る。
   - 理由：(a) `Objects.Get` / `List` / `Delete`（`core/resource/objects.go:627-690`）は `validateSpec` を呼ばず（`validateSpec` は書き込み入口のみ、`:581,756,921,1263,1359`）、既存オブジェクトの読み取りと削除は継続できる。(b) 起動時チェックで全テナント・全種別を走査すると G2 規模で起動遅延を生むうえ、1 テナントの旧オブジェクト 1 件が API サーバ全体の起動と修復経路を塞ぎテナント分離に反する。(c) デプロイ前専用スキャンならロールアウト前に違反 `(tenant, kind, name, L-code, path)` を一覧化して是正でき、CI とテストでも再利用できる。
3. **移行表 9 規則のうち保存済みオブジェクトに対して厳格になる規則**：
   - **厳格になる 3 規則**（いずれも既存 Go 検査が `Objects` 書き込み受理の後段にしか無かったため、種別スキーマへの追加により `Objects` 受理時点で新たに厳格化される）：
     1. **規則 1（`work.nayutar/workload`・`work.nayutar/unit`）**：`non-decreasing "backoff" = ["backoffBaseMs", "backoffMaxMs"]`（従来は `ToNodeUnit` の `core/work/bridge.go:153` まで検査されず、`Objects` は `backoffBaseMs > backoffMaxMs` や片側 `backoffBaseMs > 300000` を保存できた）。
     2. **規則 2（`net.nayutar/networkpolicy`）**：`def "port-range"` の `non-decreasing "range" = ["min", "max"]`（従来は `netpol.Compile` の `core/netpol/netpol.go:377` まで検査されず、`Objects` は `min > max` を保存できた）。
     3. **規則 3（`net.nayutar/networkpolicy`）**：`def "rule"` の `at-least-one "peer"`＋`at-most-one "peer"`（従来は `decodeRuleRecord` の `core/netpol/schema.go:194-196` まで検査されず、`Objects` は `peerTenant`/`peerCIDR` の双方指定または双方欠落を保存できた）。
   - **厳格にならない 6 規則**：
     - 規則 4（`netpol.schema.lkal`）・5（`patch.schema.lkal`）・6（`watch_event.schema.lkal`）・7（`explain.schema.lkal`）および規則 1 の `node.schema.lkal` はストア保存オブジェクトではない（単体ファイルまたは一時ワイヤペイロードであり、かつ補完後受理集合は既存 Go 検査と一致）。
     - 規則 8（`/sys/node-health/<node>`、`nodehealth.schema.lkal`）と規則 9（`/t/<tenant>/own/...`、`ownership.schema.lkal`）はストア保存記録だが、既存の `encodeRecord:368-370`/`DecodeRecord:506-508` および `parseTrieNode:498-500,504-506` と補完後受理集合が完全一致するため保存済み記録を無効化しない。

### 6. 境界でのスキーマ検証方針（`core/work.Decode*` 再検証案の撤回）

1. **旧案（`core/work.Decode*` 内での `ValidateValue` 実行）の撤回**：
   - `core/work/schemas.go` の `Decode*` 関数群（`DecodeContainerSpec:474`、`DecodeContainers:587`、`DecodeUnitTemplate:656`、`DecodePlacement:808`、`DecodeWorkloadSpec:864`、`DecodeWorkloadStatus:937`、`DecodeUnitSpec:1008`、`DecodeUnitStatus:1104`、`DecodeSecretSpec:1244`、`DecodeConfigMapSpec:1258`）の内部で `schema.ValidateValue` を呼ぶ案は**撤回する**。
   - **根拠（実測と推論）**：
     - コントローラ熱経路（`DecodeWorkloadItem`［`core/controller/reconciler.go:197`］・`DecodeUnitItem`［`:231`］→ `core/controller/roc.go`）で `DecodeUnitSpec` にスキーマ検証＋補完を足すと、1 呼出あたり **4.7µs → 41.7µs**、アロケーション **28 → 158 回**へ増加する（実測）。
     - ESR 差分試験生成器 `genEsrTemplate`（`core/drt/esr_drt_test.go:1267-1300`、特に `case 5` `:1284-1286` の env キー `"$SECRET"` や `case 4` `:1281-1283` のマウントキー `"$mnt"`）は、スキーマが `L403` で拒否する一方で純粋調整核（`ReconcileWorkload`）が受理する `unit` spec を生成しており、`DecodeUnitSpec` でスキーマ検証すると ESR DRT が壊れる（推論）。
     - プロジェクトオーナーの常設方針は「**境界（ユーザー入力・外部 API）で検証し、内部保証を信頼する**」である。
2. **全境界の一覧と検証契約（`file:line`）**：
   - 外部入力が `core/work.Decode*`（または `controller.DecodeWorkloadItem` / `DecodeUnitItem`）へ到達する経路と、それぞれのコンパイル済みスキーマ検証位置を次に固定する。
     1. **HTTP/2 ワイヤ層（`core/wire/handler.go`）**：`handleCreate`（`:692,735`）、`handleUpdate`（`:1037-1041` → `handleUpdateEntrance:1049,1098`）、`handleUpdateStatus`（`:1043-1047` → `:1049,1098`）、`handlePatch`（`:1111-1115` → `handlePatchEntrance:1123,1167`）、`handlePatchStatus`（`:1117-1121` → `:1123,1167`）、`handleApplyOrPrune`（`:1224,1332,1334`）。いずれも `Objects` 書き込み入口へ委譲して検証する（Patch は `:1144` で `patch.Schema().Validate` も先行実行）。
     2. **`Objects` 書き込み経路（`core/resource/objects.go`）**：`Create`（`:537,566,578,581`）、`Update`（`:712,748,756`）、`UpdateStatus`（`:807,835`）、`Patch`（`:869,913,921`）、`PatchStatus`（`:973,1009`）、`Apply`（`:1075` → `applyCreate:1208,1248,1260,1263` / `applyExisting:1301,1351,1359`）、`Prune`（`:1154` → `applyExisting:1301,1351,1359`）、および実現後の [[0094]] `ApplyExact`。全 `spec` 書き込みは `completeCandidate` → `validateSpec` を通り、全 `status` 書き込みは `validateStatus` を通る。
     3. **ノード設定／ファイル読込（`cmd/lk-node/main.go`・`core/node/config.go`・`core/work/bridge.go`）**：`cmd/lk-node/main.go:131-138` → `node.DecodeConfig`（`core/node/config.go:102,111,115`、`compiledNodeSchema.Complete` → `ValidateValue`）、`cmd/lk-node/main.go:144-151` → `netpol.DecodeBundle`（`core/netpol/schema.go:62,67,71`）、および `work.ToNodeUnit`（`core/work/bridge.go:46,61,65`、`compiledUnitSchema.Schema().Complete` → `ValidateValue`）。
     4. **KRM ↔ LKAL 変換境界（`core/k8smap`）**：`FromKRM`（`core/k8smap/codec_krm.go:36,52`）と `ToKRM` → `decodeEnvelope`（`core/k8smap/codec_envelope.go:96,99`）が `validateKindSchema`（`core/k8smap/validate.go:107,113`）で検証する。さらに 0.3 の片側 `non-decreasing "backoff"` を `ToKRM` でも補完後にスキーマ誤りとして捕捉するため、`core/k8smap/codec_envelope.go:99` の `completeKindSchema` 直後に `validateKindSchema(rKind, completed)` を追加する。
     5. **テスト・DRT・シミュレータ（外部境界外）**：`core/work/work_test.go`・`core/drt/esr_drt_test.go`・`core/controller/*_test.go`・`core/sim/clustersim/*` は内部呼び出し元として `Decode*` や純粋核を直接呼ぶ。
3. **`core/work.Decode*` の文書化契約と 4 寛容ケースの到達不能性**：
   - `core/work.Decode*`（`:474,587,656,808,864,937,1008,1104,1244,1258`）は**コンパイル済みスキーマで検証済みの入力のみを受け取る内部復号器**であることを関数 docstring に明記し、防御的なスキーマ再検証は入れない。
   - 現行 `Decode*` が単独では素通りさせる 4 種の寛容ケース——`env` キー `"1A"`（`workload.schema.lkal:53-59`・`unit.schema.lkal:53-59`）、重複マウント `destination`（`:61-63`）、`options = [""]`（`:25-31`）、`stopGraceMs = 3600001`（`workload.schema.lkal:104-109`・`unit.schema.lkal:136-141`）——は、上記 1〜4 のすべての外部境界がコンパイル済みスキーマで検証するため外部入力からは到達不能である。検証ゲートは**各外部境界ごとにこれら 4 ケース（および `backoffBaseMs > backoffMaxMs`）を投入して期待スキーマエラーを確かめる試験**とする。
4. **ESR 差分試験生成器（`core/drt/esr_drt_test.go:1267-1300`）の扱い**：
   - `genEsrTemplate` は外部境界がいずれも通さないテンプレート（`case 5` `:1284-1286` の `"$SECRET"`、`case 4` `:1281-1283` の `"$mnt"`、空 `image`、不正 `restart` 等）を意図的に生成している。
   - **決定**：生成器をスキーマ妥当テンプレートのみに制限せず、**純粋調整核（`ReconcileWorkload` と Lean `reconcileWorkload`）のロバスト性入力としてそのまま維持する**。
   - **理由**：(a) `genEsrTemplate` の 10 種変異は `ReconcileWorkload` と `spec/Nayutar/Esr.lean` の全エラー分岐・境界挙動の 1 対 1 一致を DRT で検証する目的で置かれており、制限すると純粋核の防御経路の DRT 被覆が減る。(b) `Decode*` 再検証を撤回したため DRT との衝突はなく、Lean モデル・DRT の変更コストも **0** に保てる。

### 7. 改める既存の決定

以下は、本 ADR の設計を実現する際に拡張または置換される `accepted` ADR の条項である。既存の `accepted` ADR 本文は一切書き換えない。

| 対象 ADR | 該当条項 | 種別 | 改定内容 |
| --- | --- | --- | --- |
| [[0027]] | 決定 1（`go.mod`・`ci.yml` の `v0.2.0` 固定） | **置換** | `v0.3.0` に固定する（本 ADR 決定 1、作業ツリーで実装済み）。 |
| [[0027]] | 決定 3・4（内部記録・封筒の埋め込み v0.2 スキーマ） | **置換** | `lkal-schema = "0.3"` へ引き上げる（本 ADR 決定 2）。 |
| [[0027]] | 決定 5（`CompileKindSchema` の `lkal-schema = "0.2"` 固定、`L501`〜`L507`・`L509`〜`L510` の列挙） | **置換＋拡張** | `"0.2"`・`"0.3"` 双方を受理して部分スキーマへ版伝播し、`variant` 走査・`root` 直下 0.3 拒否・`variant` 内 `.ref` 全面拒否・`spec` 内レコード値型（`.record`・`.map`）`default` 拒否を加え、`envelope.ErrMalformed` 対象を `L501`〜`L507`・`L509`〜`L512` へ拡張する（本 ADR 決定 3・4）。 |
| [[0026]] | 決定 4（`KindSchema` の `.ref` `targets` からの `refs.Schema` 導出） | **拡張** | `spec` 配下の `variant` 本体内の `.ref` 宣言をコンパイル時 fail-closed 拒否とし、兄弟 `variant` の `.any`/`open` 下への参照許可拡大を防ぐ（本 ADR 決定 3.2）。 |
| [[0028]] | 決定 1（`CompileKindSchema` の順序付きレコード集合双方向検査） | **拡張** | `variant` 配下の `.map` も走査対象に含め、`.map` 値レコードの `variant` 内の `field "order"` 宣言をコンパイル時拒否する（本 ADR 決定 3.2）。 |
| [[0029]] | 決定 1（`patch.schema.lkal`）および決定 4（`Objects.Patch`・`Objects.Update` の既定値補完経路） | **拡張** | `patch.schema.lkal` を `lkal-schema = "0.3"`＋`discriminator = "op"` 化し、`Objects.Patch`・`Objects.Update` に補完前の未宣言・値不変 `.defaulted` 剥がし＋再補完を加える（本 ADR 決定 3.4・5）。 |
| [[0030]] | 決定 3（`ownership.schema.lkal`）および `MarkCompletedDefaults` / `applyExisting` / `CheckUpdate` / `CheckPatch` | **拡張** | `ownership.schema.lkal` に `at-least-one "content" = ["s", "c"]`・`min-entries = 1` を追加して `codec.go:498-500,504-506` を削除し、`Complete` を呼ぶ全既存書き込み入口へバリアント非依存の補完前 `.defaulted` 剥がし＋再補完を加える（本 ADR 決定 3.4・5）。 |
| [[0031]] | 決定 1（埋め込み LKAL v0.2 スキーマ `core/node/node.schema.lkal`） | **置換** | `lkal-schema = "0.3"` へ引き上げ、`def "unit"` に `non-decreasing "backoff"` を追加する（本 ADR 決定 2・5）。 |
| [[0033]] | 決定 3（LKAL v0.2 スキーマ `netpol.schema.lkal`・`kind.schema.lkal`） | **置換** | `lkal-schema = "0.3"` へ引き上げ、`non-decreasing`・`at-least-one`/`at-most-one`・`key-ref` を追加し、`DecodeTenantPolicySpec` にスキーマ検証を追加して `core/netpol/schema.go:194-196` を削除する（本 ADR 決定 2・5）。 |
| [[0037]] | タイトルおよび決定 1（`workload`/`unit`/`secret`/`configmap` の LKAL v0.2 スキーマ） | **置換** | `lkal-schema = "0.3"` へ引き上げ、`non-decreasing "backoff"` を追加し、外部境界での検証契約と `core/work.Decode*` の内部復号契約を明記する（本 ADR 決定 2・5・6）。 |
| [[0088]] | 決定 1（`buildMetaSubschema`） | **拡張** | `lkal-schema = "0.2"` 固定を元スキーマ版伝播へ改め、`meta` 内の `variant` も走査する（本 ADR 決定 3.1・3.2）。 |

**置換条項の DocDag 上の扱い（`supersedes` を使わない決定）**：
- `docdag.yaml` は `depends-on` に対し `target: { leaf_of: supersedes }` を課している。実測により、実現 ADR で `supersedes: ["0027"]` を宣言すると、[[0027]] に依存する既存の `accepted` ADR（実測で 8 件の直接依存を含む）が `stale_target` となり `docdag validate` が失敗する。
- したがって、**本 ADR および後続の実現 ADR のいずれも `supersedes` を宣言しない**。[[0027]] をはじめとする上表の既存 ADR（[[0026]]・[[0028]]・[[0029]]・[[0030]]・[[0031]]・[[0033]]・[[0037]]・[[0088]]）の該当条項は、[[0094]] 決定 7 と同じ方式に従い、本 ADR の `depends-on` と本節「改める既存の決定」による**条項単位の改定**として扱う。
- 未採択（`proposed`）の [[0089]]・[[0091]]・[[0092]] に含まれる `lkal-schema = "0.2"` 記述（および [[0092]]:139 の「任意欄のうち少なくとも 1 つが存在する制約の不在」記述）は、各 ADR の採択前に `"0.3"` へ揃える。

### 8. 検証ゲートと実現時の文書更新一覧

本設計の実装完了を宣言するには、次の全ゲートを通過しなければならない。

1. **LKAL v0.3.0 CLI ゲート**：全追跡 `*.schema.lkal`（19 件、[[0092]] 追跡後は 20 件）が `lkal check`・`lkal fmt -l`・`lkal schema check` を通り、対になる `config/dev.lkal` が `lkal check --schema config/dev.schema.lkal config/dev.lkal` を通ること（修正済み `watch_event` 断片の事前検証用ファイル群は `/tmp/claude-1000/s/859593088056/scratchpad/review-e/rev/3-watch-event.*` に配置済みで、リードの `lkal v0.3.0` 実行で検証する）。
2. **規則ごとのスキーマ＋Go／ワイヤ結合試験**：決定 5 の移行表 9 規則それぞれについて、違反文書を (a) 対象スキーマの `ValidateValue` / `Validate` が期待する `L`-コード（`L502`・`L503`・`L504`・`L511`・`L512`）とパスで拒否し、(b) 該当 Go／ワイヤ入口（`Objects` は `envelope.ErrMalformed`、ワイヤは HTTP 422 `KindUnprocessable`＋詳細内の `L`-コード、各 `Decode*` は期待エラー）でも拒否することを試験で固定する。規則 6（`watch_event.schema.lkal`）には **`revision` 欠落の 3 文書（`put`・`delete`・`bookmark` → いずれも `L502` at `revision`）**および `put` `revision = 0`（`L504`）・`error` への `revision` 付与（`L503`）を必須ケースとして含める。
3. **規則ごとの変異対照（mutation control）**：移行表 9 規則それぞれについて、埋め込みスキーマ文字列から該当 0.3 キーワード（`non-decreasing`・`at-least-one`・`at-most-one`・`key-ref`・`discriminator`/`variant`、および `watch_event` の `revision` `required = true`）を取り除いた変異スキーマで、対応する名前付き検証試験が必ず失敗することを自動試験で確かめる。
4. **削除する Go 検査の全経路被覆試験**：削除対象 5 件（`core/netpol/schema.go:194-196`、`core/wire/codec.go:257-262,278-283,295-300,308-310`、`core/wire/codec.go:589-591,604-606`、`core/nodehealth/record.go:368-370,506-508`、`core/resource/ownership/codec.go:498-500,504-506`）について、到達可能な全公開入口（`DecodeBundle` と `DecodeTenantPolicySpec`、`DecodeWatchEvent`［`put`/`delete`/`bookmark` の `revision` 欠落 3 文書を含む］、`DecodeExplain`、`encodeRecord` と `DecodeRecord`、`ownership.Encode` と `ownership.Decode`）がスキーマ検証経由で違反を拒否することを確かめる。
5. **`KindSchema` 0.3・`.defaulted` オラクル・境界 4 ケース・移行スキャン試験**：
   - `build{Meta,Spec,Status}Subschema`・`compileUnitTemplateSubschema` の版伝播（`"0.2"` と `"0.3"`）。
   - `variant`（入れ子を含む）配下の循環検出・順序付き集合検査（`.map` 値の `variant` 内 `field "order"` 拒否）・`meta`/`status` 内 `.ref`/`default` 禁止・`spec` 内 `variant` 配下 `.ref` の全面拒否（名前付きエラー、兄弟 `.any`/`open` 組合せを含む）・`spec` 内レコード値型（`.record`・`.map`）`default` のコンパイル時拒否（名前付きエラー、`spec` 自身・入れ子・`variant` 内・`.map` 値・共用体・`.any` レコード／マップ値を含み、`core/resource/schema_test.go:689,820-829` を更新）。
   - `root` 直下の 0.3 キーワード 6 種のコンパイル時拒否。
   - **`.defaulted` 剥がし＋再補完オラクル（決定 3.4(d)）**：自動生成したバリアント付きスキーマと文書列に対し、`Objects` の全補完書き込み入口（`Apply`・`Prune`・`Update`［GET-modify-PUT で弁別子を変えたときの旧既定値非残留を含む］・`Patch`、および実現後の [[0094]] `ApplyExact`）で性質 **P1・P2・P3** を確かめるプロパティベース試験、および**変異対照 3 種**（(i) 剥がし無効化、(ii) 値変更済み葉も剥がす、(iii) `StateOwned` 葉も剥がす）。
   - `L511`・`L512` の `envelope.ErrMalformed` → HTTP 422 `KindUnprocessable` 写像。
   - **外部境界ごとの 4 寛容ケース試験（決定 6）**：`core/wire`・`core/resource.Objects`・`cmd/lk-node`（`node.DecodeConfig`）・`core/work.ToNodeUnit`・`core/k8smap`（`FromKRM`・補完後検証付き `ToKRM`）の各外部境界へ 4 寛容ケース（`env` キー `"1A"`、重複マウント `destination`、`options = [""]`、`stopGraceMs = 3600001`）と `backoffBaseMs > backoffMaxMs`（片側既定値衝突を含む）を投入し、期待スキーマエラーで拒否されることを確かめる。
   - **保存済みオブジェクト移行スキャン試験（決定 5）**：厳格化される 3 規則（規則 1 `work.nayutar/workload`・`unit` の `backoff`、規則 2・3 `net.nayutar/networkpolicy` の `port-range`・`peer`）について、テスト／デプロイ前専用スキャンツールが違反オブジェクトを `(tenant, kind, name, L-code, path)` 付きで検出し適合オブジェクトを通過させること。
6. **CI・既存回帰ゲート**：`gofmt`、`go vet ./...`、`go test ./...`（`core/ci_test.go:169` を含む）、`go test -tags drt ./core/drt/...`（`netpol`・`patch`・`ownership`・`esr`）、`go test -tags "drt etcd" ./core/drt/...`、`docdag validate && docdag lint --strict`、`python3 scripts/tests/test-agent-harness.py`、および CI `lkal` ジョブ（`lkal@v0.3.0`）がすべて通ること。
7. **実現時に更新する文書・コメント一覧（本 ADR では編集しない）**：
   - 指示書・README：`AGENTS.md:22`、`README.md:60,73,277,284`、`config/AGENTS.md:7`、`core/resource/AGENTS.md:5,19`（v0.3・補完前 `.defaulted` 剥がし・レコード型 `default`／`variant` 内 `.ref` 禁止）、`core/work/AGENTS.md:6`、`core/wire/AGENTS.md:6`（`DecodeWatchEvent` 相互排他検査のスキーマ委譲）、`core/nodehealth/AGENTS.md:7`（空レコード禁止を Go 補完検証一覧から外す）、`core/node/AGENTS.md:8`（`node.schema.lkal（0.2）` → `（0.3）`）
   - 未採択 ADR（採択前に更新）：`docs/ADR/0092-record-device-and-link-health-and-a-placement-cordon-under-a-separate-node-health-key-family.md:139`（空レコード制約の不在記述および v0.2 言及）、および [[0089]]・[[0091]] の `"0.2"` 言及
   - Go パッケージコメント：`config/schema.go:1,24`、`core/resource/schema.go:17,31,54`、`core/resource/objects.go:48`、`core/resource/envelope/schema.go:23`、`core/resource/patch/schema.go:23`、`core/resource/ownership/codec.go:29`、`core/wire/schema.go:62,68,74,80,86`、`core/work/schemas.go:233`（および `Decode*` 関数群のスキーマ検証済み入力前提コメント）、`core/node/interfaces.go:1`、`core/node/config.go:33`、`core/netpol/schema.go:48`、`core/netpol/prefix.go:2`
   - ハーネス試験文言・フィクスチャ：`scripts/tests/test-agent-harness.py:1302,1472,1483`、`internal/agentharness/policy/postedit_test.go:21`

## 根拠（調査結果・出典）

### 内部不変条件からの導出

- **宣言の単一情報源と境界検証（[[0001]] 前提 2）**：Nayutar は LKAL 側のスキーマ拡張を許容し、宣言の形状制約をコードへ回避策として分散させない方針を採っている。0.3 で表現可能になった制約をスキーマへ移し、すべての外部境界（`core/wire`・`Objects`・`cmd/lk-node`・`work.ToNodeUnit`・`core/k8smap`・`netpol.DecodeTenantPolicySpec`）でコンパイル済みスキーマ検証を強制することで、**既定値補完後に検証する全受理経路**の受理集合を一致させる（一方、不完全文書に対する単体 `lkal check --schema` は LKAL ADR 0015 により `non-decreasing` へ既定値を注入しないため意図的に弱い）。内部の熱経路復号器（`core/work.Decode*`）には再検証を置かず境界保証を信頼する。
- **入口分離と参照検査の fail-closed（[[0025]]・[[0026]]・[[0027]]・[[0088]]）**：`root` を `meta`・`spec`・`status` へ分割する `KindSchema` の構造上、`root` 直下の 0.3 制約は部分スキーマへ忠実に射影できないためコンパイル時に拒否する。同様に `refs.Schema` は弁別子を見ずパスのみで照合するため、`variant` 内の `.ref` が兄弟 `variant` の `.any`/`open` 位置へ適用されて参照許可が拡大する（実測済み）。`variant` 内の `.ref` を全面拒否することで [[0027]] の fail-closed 不変条件を保つ。
- **順序付きレコード集合の双方向保証（[[0028]]）**：LKAL 0.3 の `unique-by` は値レコード本体のフィールドしか指せないため、`.map` 値の `variant` 内に `field "order"` を許すと `order` 一意性が抜ける。コンパイル時拒否でこの抜け道を塞ぐ。
- **`.defaulted` の所有権意味論と LKAL API 境界（[[0030]]）**：`StateDefaulted` は「どの Actor も宣言しておらず `schema.Complete` のみが実体化した葉」を表す。LKAL の公開 API は弁別子別の有効フィールド判定を持たないため、レコード値型（`.record`・`.map`、共用体および `.any` レコード／マップ値を含む）の `default` をコンパイル時拒否して `Complete` がレコードやマップを作らない不変条件を確立したうえで、全補完書き込み入口（`Apply`・`Prune`・`Update`・`Patch`・[[0094]] `ApplyExact`）でバリアント非依存に未宣言・値不変 `.defaulted` 葉を剥がして再補完する。
- **Lean / DRT との整合（[[0003]]）**：`netpol.Compile` と `patch.FromRecord`/`validateOps` の Go 検査は Lean 4 モデルおよび `nayutar-drt` と 1 対 1 で照合されているため、スキーマへ規則を宣言しても Go 核の検査は残す。`core/drt/esr_drt_test.go:1267-1300` の生成器も純粋調整核のロバスト性試験として維持する。
- **DocDag の非破壊改定（`docdag.yaml`）**：`depends-on` に `leaf_of: supersedes` が設定されているため、既存の `accepted` ADR 群が依存する [[0027]] へ `supersedes` を付けず、`depends-on` と条項単位の改定表で整合を保つ。

### 一次出典と実測

- **LKAL ADR 0015**（`status: accepted`、2026-12-06、`github.com/Kaikei-e/LKAL` タグ `v0.3.0`）：ローカル clone `/home/koko/Documents/dev/LKAL/docs/ADR/0015-define-schema-language-0-3-with-quantity-bounds-exclusive-bounds-record-variants-field-group-constraints-and-key-references.md`（決定 1〜10：9 キーワード、`.quantity` 境界、`Complete`/`Default`、`non-decreasing` 非既定値注入、`L511`・`L512`、0.2 上位集合互換）。
- **LKAL CHANGELOG 0.3.0**：ローカル clone `/home/koko/Documents/dev/LKAL/CHANGELOG.md:5-30`（`0.3.0 - 2026-12-06`、`v0.3.0` タグ、Go 公開 API および `@lkal "0.1"` 不変、`schema/meta.lkal` 凍結）。
- **LKAL 実装確認**：`/home/koko/Documents/dev/LKAL/schema/{schema,validate,complete}.go`（公開 API が `ID`・`Version`・`Compile`・`CompileFile`・`Default`・`Complete`・`Validate`・`ValidateValue` の 8 種であること、`complete.go:44-61,111-153` の `Default` / `Complete` 挙動）、`schema/errors.go:15-36`（`L511`・`L512`）。
- **実測（決定 1 と独立設計レビュー）**：
  - 決定 1（`v0.3.0` 依存・CI・ローカル CLI）は作業ツリーで実装済みであり、全試験・全 Lean–Go DRT・etcd DRT の通過、および既存追跡 `*.schema.lkal` 全 19 件の `lkal schema check` と `config/dev.lkal` の照合通過を確認済み。
  - 独立設計レビューによる実測：(a) `supersedes: ["0027"]` で既存 `accepted` ADR 8 件が `stale_target` となること、(b) レコード型 `default`（`retry`/`limits`/`cfg`）と `Update` GET-modify-PUT での旧案 `.defaulted` 剥がし破綻、(c) `variant` 内 `.ref`＋兄弟 `.any` で `&secret/s1` が通過すること、(d) `revision` に `required = true` が無い `watch_event` 断片が `revision` 欠落の `put`/`delete`/`bookmark` を受理すること、(e) `DecodeUnitSpec` スキーマ検証追加による `4.7µs → 41.7µs`・`28 → 158 allocs/op` 悪化と `esr_drt_test.go:1284-1286`（`$SECRET` → `L403`）、(f) 片側 `backoffBaseMs = 500000` が単体 `lkal check --schema` を通り補完後検証で落ちること。
  - **未検証（リードによる `lkal v0.3.0` 実行待ち）**：修正版 `watch_event` スキーマ（3 バリアントに `revision` `required = true` 追加）および肯定・否定文書群は `/tmp/claude-1000/s/859593088056/scratchpad/review-e/rev/3-watch-event.*` に配置済みであり、本 ADR 改訂時点では未実測（リード検証対象）。

## 検討した代替案

1. **スキーマ言語 0.2 に留まり、Go 側の手書き検査を維持する**
   - 不採用理由：[[0096]] の構造化デバイス要求に必要な `.quantity` 上下限・排他境界・`discriminator`/`variant`・`key-ref` をスキーマで表現できず、データ形状の妥協か Go 手書き検査の肥大化を招く。また既存の 9 規則が `lkal check --schema` で検出できない状態が続く。[[0001]] 前提 2 に反する。
2. **新規スキーマだけを `lkal-schema = "0.3"` にし、既存 19 件は `"0.2"` のまま混在させる**
   - 不採用理由：LKAL v0.3.0 上で `"0.2"` と `"0.3"` の混在は技術的に動作するが、リポジトリ内に 2 種類のスキーマ版規約が永続し、既存スキーマで表現可能な 9 規則が Go 側へ取り残されたまま単一情報源が分裂する。0.3 は 0.2 の厳密上位集合であり全件移行の破壊コストが小さいため、一括統一の方が保守負担が低い。
3. **0.3 を採用しつつ、既存の Go 重複検査をすべて残す**
   - 不採用理由：スキーマが全到達経路を被覆している箇所（`core/netpol/schema.go:194-196`、`DecodeWatchEvent`、`DecodeExplain`、`core/nodehealth/record.go:368-370,506-508`、`core/resource/ownership/codec.go:498-500,504-506`）に Go 検査を二重保持すると、将来のスキーマ改定時に Go 側と乖離する二重の真実源を生む。Lean／DRT が照合する核やスキーマ外から直接呼ばれる入口だけを残す「引き算優先」を採る。
4. **`core/work.Decode*` の先頭で毎回 `ValidateValue` を実行する**
   - 不採用理由：コントローラ熱経路の復号コストが 4.7µs → 41.7µs・28 → 158 allocs/op へ約 9 倍増え、さらに `core/drt/esr_drt_test.go:1284-1286`（`$SECRET`）等の純粋核ロバスト性入力を破壊する。外部境界での検証を徹底して内部復号器を再検証しない方がオーナー方針と性能の両方に適う。
5. **兄弟 `variant` 間の `.ref` 競合検査で `variant` 内 `.ref` を許容する**
   - 不採用理由：兄弟 `variant` が `.any` や `open = true` を持つと、パスのみの `refs.Schema` が非選択バリアントの `.ref` 規則を `.any` 位置へ適用してしまい、[[0027]] の fail-closed 規則を破る。弁別子対応参照規則が必要になるまで全面禁止する方が安全である。
6. **レコード値型（`.record`・`.map`）`default` を許したまま非選択バリアント空レコード除去条件を実装する**
   - 不採用理由：LKAL 公開 API に弁別子別の有効フィールド判定が存在せず Nayutar での再実装は `AGENTS.md` の LKAL 原則に反するうえ、`retry` の無言変化・`limits` の `L502`・`cfg` の `L501` 破壊および `.map` `default` の空マップ残留・`L504` が実測された。レコード値型（`.record`・`.map`）の `default` を禁止すればバリアント非依存の単純な葉剥がしで全問題が閉じる。
7. **実現 ADR で `supersedes: ["0027"]` を宣言する**
   - 不採用理由：`docdag.yaml` の `leaf_of: supersedes` 規則により、[[0027]] に依存する既存の `accepted` ADR 8 件が `stale_target` で `docdag validate` に落ちる。[[0094]] 決定 7 と同じく `depends-on`＋条項単位の改定表を採る。
8. **保存済みオブジェクトの厳格化移行検査を API サーバ起動時チェックにする**
   - 不採用理由：G2 規模での起動遅延と、1 テナントの旧データによる全サーバ起動阻害・修復経路遮断を招く。デプロイ前／テスト専用スキャンツールの方が運用・分離ともに安全である。

## 影響とトレードオフ

- **得るもの**：
  - 9 つの既存構造規則がスキーマ自身で宣言され、既定値補完後に検証する全受理経路（`Objects`・`node.DecodeConfig`・`work.ToNodeUnit`・補完後 `k8smap`・`netpol.DecodeBundle`/`DecodeTenantPolicySpec`）の受理集合が一致する。
  - `KindSchema` が 0.3 の `variant`・群制約・`key-ref`・バリアント非依存の `.defaulted` 再補完に安全に対応し、[[0096]] の構造化デバイス要求を受け入れられる。
  - `workload` / `unit` の `backoffBaseMs > backoffMaxMs` および `networkpolicy` の `port-range`/`peer` 違反が `Objects` 受理時点で遮断され、かつ `core/work.Decode*` の熱経路性能（4.7µs / 28 allocs）と ESR DRT ロバスト性被覆が維持される。
- **失うもの・引き受けるリスク**：
  - `KindSchema` では `root` 直下の 0.3 制約、`spec` 内のレコード値型（`.record`・`.map`）`default`、`variant` 内の `.ref` をコンパイル時禁止する制約が増える（セクション分離・`.defaulted` 安全剥がし・[[0027]] fail-closed を守るための明示的制限；既存試験 `core/resource/schema_test.go:689,820-829` の更新が必要）。
  - 単体 CLI の `lkal check --schema` は不完全文書の `non-decreasing` について補完後検証より弱い（LKAL ADR 0015 の仕様であり、受理境界の補完後検証で捕捉する）。
  - 厳格化される 3 規則（規則 1 `workload`/`unit`、規則 2・3 `networkpolicy`）について、既存ストアへのロールアウト前にテスト／デプロイ前専用スキャンツールで違反オブジェクトを検査・是正する必要がある。
  - `core/work.Decode*` はスキーマ検証済み入力を前提とするため、将来新しい外部境界を追加する際は必ずコンパイル済みスキーマ検証と 4 寛容ケース試験を併設する規律が要る。
  - 開発者はローカルの `lkal` バイナリを `v0.3.0` へ更新する必要がある（未更新だと編集後フックが `"0.3"` スキーマを `L607` で拒否する）。
- **今後の検証ゲート**：決定 8 の全ゲートを満たしたうえで実装を完了し、`supersedes` を付けず `depends-on` と条項単位の改定により完了を記録する後続の実現 ADR を起票する。

## 関連ADR

[[0001]]、[[0026]]、[[0027]]、[[0028]]、[[0029]]、[[0030]]、[[0031]]、[[0033]]、[[0037]]、[[0088]]。あわせて未採択（`proposed`）の [[0089]]・[[0091]]・[[0092]]・[[0094]]・[[0096]] に関連する。
