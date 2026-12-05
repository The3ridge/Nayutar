---
title: 種別スキーマの meta 検証を作成経路に導入し、work.nayutar/workload の meta/name に max-length = 59 を宣言して強制する
status: accepted
date: 2026-12-05
depends-on: ["0027", "0071"]
---

# 0088: 種別スキーマの meta 検証を作成経路に導入し、work.nayutar/workload の meta/name に max-length = 59 を宣言して強制する

## コンテキスト

[[0071]] は、`work.nayutar/workload` の子 `unit` 名 `<name>-<index>`（`index` は `0..999`）が常に有効なノードの unit id（63 バイト以下）かつオブジェクト名（253 バイト以下）になるよう、`workload` のオブジェクト名を 59 バイト以下に制限し、作成の時点（`Create` と `Apply` の作成経路 `applyCreate`）でのみ強制することを決めた。ただし、強制の方法（種別スキーマの `meta/name` で宣言して `Objects` が検査するか、`core/work` の受理段階に専用検査を置くか）は [[0071]] 決定 3 で保留し、実装時の別 ADR に委ねていた。

承認済みの [[0027]]（決定 5）は、`core/resource` に LKAL v0.2 による種別スキーマ（`KindSchema`）を導入した。`CompileKindSchemaFile`（`core/resource/schema.go:93-103`）は既に `root` 内の `field "meta"` を `.record` として受理し、`default` と `.ref` の禁止を検査している。しかし `KindSchema` は `specSchema` と `statusSchema` のみを保持して `meta` の部分スキーマを捨てており、`Objects` の書き込み経路では `meta` に対する種別スキーマ検証を実行していない。

一方、`go.mod:6` で固定済みの LKAL `v0.2.0` は `.string` フィールドの `max-length` 制約を既に備えており、LKAL 側への変更は不要である。本 ADR は、[[0027]] 決定 5（種別スキーマ検証の位置とエラー契約）と [[0071]] 決定 2（作成経路限定の強制による既存オブジェクト保護）の双方を満たす強制方式を確定する。

## 決定

**`KindSchema` が `root` 内の任意欄 `field "meta"` から部分スキーマをコンパイル・保持し、`Objects` の作成経路（`Create` と `applyCreate`）のみで検証する。あわせて `core/work/workload.schema.lkal` の `root` に `open = true` の `field "meta"` と `field "name" { type = .string, max-length = 59 }` を宣言し、[[0071]] の 59 バイト制限を強制する。**

具体的な仕様は次のとおりとする。

1. **`KindSchema` による `meta` 部分スキーマのコンパイルと検証（`core/resource/schema.go`）。**
   - `CompileKindSchemaFile` は `root` に `field "meta"` が宣言されている場合、既存の不変条件検査（`type = .record`、`default`・`.ref` 禁止、構造的再帰禁止、順序付きレコード集合の双方向検査）に通したうえで、`buildMetaSubschema` により `root { field "meta" { ... } }` の部分スキーマをコンパイルし、`KindSchema.metaSchema` として保持する。`field "meta"` を宣言しない種別スキーマでは `metaSchema == nil` とし、既存種別の挙動を変えない。
   - `buildMetaSubschema` は宣言された `field "meta"` をそのままコンパイルし、封筒の他欄の自動補完は行わない。封筒の `meta` 欄集合（`group`・`kind`・`name`・`labels`・`uid`・`revision`・`generation`）は先行する `envelope.Create` が閉じて検証するため、種別スキーマ側で `meta` の一部欄だけを制約するときは `open = true` を明記する。これにより、単体 CLI の `lkal check --schema` と `Objects` 実行時の意味論を一致させる。
   - `KindSchema.validateMeta(doc lkal.Record) error` を追加する。`metaSchema == nil` なら `nil` を返し、非 `nil` なら `doc` の `meta` 欄を `{ meta = ... }` として `metaSchema.ValidateValue` で検証する。検証失敗は `validateSpec`・`validateStatus` と同一の `toMalformedEnvelopeErr`（`*envelope.Error{Kind: envelope.ErrMalformed, Path: ..., Detail: ...}`）で返す。
2. **検証の位置と作成経路限定の強制（`core/resource/objects.go`）。**
   - [[0027]] 決定 5 が定める「種別スキーマによる値検証は `envelope` の遷移の直後（参照検査の前）に行う」に従い、`Objects.Create` と `Objects.applyCreate` において `envelope.Create(completed, uid)` の直後・`ks.validateSpec(doc)` および `o.checkRefs(...)` の前に `ks.validateMeta(doc)` を呼ぶ。これにより、作成時に禁止された欄（`meta/uid`・`meta/revision`・`meta/generation`・`status`）に対する `envelope.ErrForbidden` の優先順を保ったまま、種別 `meta` 制約違反を `envelope.ErrMalformed` として拒否する。
   - [[0071]] 決定 2 に従い、`validateMeta` は作成経路（`Create` と `applyCreate`）でのみ実行する。既存オブジェクトに対する `Update`・`Patch`・`Apply` の更新経路（`applyExisting`）・`Prune`・`UpdateStatus`・`PatchStatus`・`Delete`・`Explain`・`Adopt`・`Release` では `validateMeta` を呼ばない。
   - `Objects.Apply` に `CreateOnly: true` を指定したときは、対象が不在なら `applyCreate` へ進み `validateMeta` を強制する。対象が既に存在する場合は（59 バイトを超える既存のオブジェクトであっても）`applyCreate` に入らず、既存の `envelope.ErrConflict`（`casConflict`）を返す。
3. **`work.nayutar/workload` スキーマへの宣言と連動検査（`core/work/workload.schema.lkal`・試験）。**
   - `core/work/workload.schema.lkal` の `root` に次の `field "meta"` を追加する（`required = true` は付けず任意欄とする）：
     ```lkal
     field "meta" {
       type = .record
       open = true
       field "name" {
         type = .string
         max-length = 59
       }
     }
     ```
   - `core/work` の試験で、`workload.schema.lkal` の `meta/name` の `max-length` が `maxNodeUnitIDLen - 1 - len(strconv.Itoa(maxReplicas - 1))`（`63 - 1 - 3 = 59`）と一致すること、および 59 バイト名と添字 `0..999` の全子 unit 名が `keyspace.ValidateName` と `ToNodeUnit` を通ることを固定する。

## 根拠（調査結果・出典）

1. **LKAL v0.2.0 は `.string` の `max-length` を既に実装済みであり、LKAL 側の変更は不要である。**
   - `go.mod:6` で固定している `github.com/Kaikei-e/LKAL v0.2.0` の実ファイルを確認した。
   - `schema/meta.lkal:45-46` に `min-length` と `max-length`（`type = .int, min = 0`）が定義されている。
   - `schema/schema.go:601-609` が `.string` 型の `max-length` をコンパイルして `ts.hasMaxLen = true; ts.maxLen = int64(n)` を設定する。
   - `schema/validate.go:214-221` が `utf8.RuneCountInString(s)` を `spec.maxLen` と比較し、超過時に `L504` を返す。
   - Nayutar の `meta/name` は先行する `envelope.Create` / `keyspace.ValidateName` で ASCII `[a-z0-9.-]` に限定されるため、Unicode コードポイント数とバイト長は一致する。
   - Nayutar 内でも既に `core/resource/envelope/envelope.schema.lkal:43-49`（`meta/name` に `max-length = 253`）と `core/node/node.schema.lkal:136-142`（`unit/id` に `max-length = 63`）で同一機能を使用している。
2. **Nayutar 側の既存不変条件とワイヤ契約への整合。**
   - `core/resource/schema.go:93-103` は `root` の `field "meta"` を既に受け入れて `.record`・`default` 禁止・`.ref` 禁止を検査しており、未実装だったのは `metaSchema` の保持と `validateMeta` の呼び出しだけである。
   - `core/resource/objects.go:528-534`（`Create`）と `objects.go:1206-1212`（`applyCreate`）は `envelope.Create` の直後に `ks.validateSpec(doc)` を実行する。その直前に `ks.validateMeta(doc)` を置くことで、[[0027]] 決定 5 の検証順序および `envelope.Create` の `ErrForbidden` 優先順を保てる。
   - `core/wire/errors.go:610-619` は `envelope.ErrMalformed` を HTTP `422 Unprocessable Content`（`wire.KindUnprocessable`）へ写像する。`validateMeta` が `validateSpec` / `validateStatus` と同じ `toMalformedEnvelopeErr` を返すことで、種別スキーマ検証のエラー契約が一貫する（[[0029]]）。
   - `core/k8smap/validate.go:83-112, 139-150` は `spec`（および種別 `status`）のみを抜き出して `ks.Schema().ValidateValue` と `Complete` に渡す。`workload.schema.lkal` の `field "meta"` に `required = true` を付けず `open = true` とすることで、既存の `k8smap` の `spec` 単体検証・既定値補完と、完全な封筒文書に対する `lkal check --schema` の双方が両立する。

## 検討した代替案

- **`core/work` の受理段階に workload 専用の名前長検査を置く（[[0071]] 決定 3 の第 2 案）。** `core/resource/schema.go` への変更は不要だが、59 バイト制限が `workload.schema.lkal` の宣言から消え、`Objects` に種別専用の検証フックという別機構を持ち込む必要がある。宣言的な制約を LKAL v0.2 スキーマへ一本化する [[0027]] の決定および「宣言を LKAL で書く」原則に反するため不採用。
- **`buildMetaSubschema` で閉じた `meta` に封筒の 7 欄を自動補完する（`augmentClosedStatus` 方式）。** `workload.schema.lkal` で `open = true` を書かずに済むが、単体 CLI の `lkal check --schema` は自動補完を知らないため、封筒の実文書（`group`・`kind`・`uid`・`generation` を含む）が `lkal check --schema` で拒否され、Go と CLI の意味論が食い違う。`open = true` を明記すれば双方が一致し、未知欄の排除は `envelope.Create` がすでに保証するため不採用。
- **`Update`・`Patch`・`applyExisting` などの更新経路でも `validateMeta` を呼ぶ。** 書き込み経路の対称性は高まるが、`meta/name` は作成後に不変であり、制限を改定した際に保存済みの既存オブジェクトに対する更新・パッチ・status 更新が拒否される（[[0071]] 決定 2 に反する）。不採用。

## 影響とトレードオフ

得るもの：

- `work.nayutar/workload` の 59 バイト名制限が `workload.schema.lkal` に宣言的に表現され、LKAL を変えずに `Create` と `Apply`（作成経路および `CreateOnly: true`）の双方で強制される。
- `KindSchema` の `field "meta"` 宣言が死んだ構文でなくなり、他のリソース種別も作成時の `meta` 制約を同じ方法で宣言できる。
- 60 バイト以上の既存オブジェクトがストアに存在しても、更新・パッチ・status 更新・削除は引き続き成功する。

失うもの・制約：

- `validateMeta` は作成経路のみに適用される。将来、更新時にも変わりうる `meta/labels` 等を種別スキーマで制約したい場合は、不変な欄（作成時のみ検査）と可変な欄（更新時も検査）の区別を別 ADR で定める必要がある。
- 60 バイト以上の `workload` の作成は `envelope.ErrMalformed`（`core/wire` では HTTP `422 Unprocessable Content`、`path = "meta/name"`）で拒否される。

引き受けるリスク：

- `workload.schema.lkal` の `meta/name` `max-length = 59`、`spec/replicas` `max = 1000`、`core/work/bridge.go` の `maxNodeUnitIDLen = 63` の 3 値が式で連動している。いずれかを単独で変更すると不変条件が崩れるため、式の一致を確かめる単体試験を `core/work` に常設する。

今後の検証ゲート：

- `docdag validate && docdag lint --strict`
- `lkal check core/work/*.lkal && lkal fmt -l core/work/*.lkal && lkal schema check core/work/workload.schema.lkal`
- `go test -race -count=1 ./core/resource/... ./core/work/... ./core/wire/... ./core/k8smap/... ./core/controller/...`（59B 作成受理、60B の `Create` / `Apply` / `Apply(CreateOnly)` 拒否、既存 60B の `Update` / `Patch` / `Apply` / `UpdateStatus` / `PatchStatus` / `Delete` 受理、`meta` 非宣言種別の非影響、`core/wire` 経由の HTTP 422 応答、59B 式の連動検査）

## 関連ADR

- [[0027]]：LKAL v0.2 による種別スキーマ（`KindSchema`）の導入と検証位置（決定 5）。本 ADR は `root` の `field "meta"` を作成経路の検証として有効化する。
- [[0071]]：`workload` 名の 59 バイト制限と作成経路限定の方針（決定 1〜3）。本 ADR は決定 3 で保留されていた強制方式を確定する。
- [[0029]]：HTTP/2 ワイヤ層のエラー写像（`envelope.ErrMalformed` → HTTP `422 Unprocessable Content`）。
- [[0030]]：葉パス所有権と `Apply` の作成経路（`applyCreate`）・`CreateOnly` 動作。
- [[0037]]：`work.nayutar/workload` と `work.nayutar/unit` の種別スキーマ、および `replicas` 上限・`id = name` 規則。
