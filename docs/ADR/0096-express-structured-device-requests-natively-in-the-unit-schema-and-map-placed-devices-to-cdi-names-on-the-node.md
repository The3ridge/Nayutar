---
title: "unit スキーマに LKAL 0.3 原生の構造化デバイス要求と抽象配置結果を組み込み、ノード側で CDI 完全修飾名へ決定論的に写像する"
status: accepted
date: 2026-12-06
depends-on: ["0027", "0030", "0037", "0040", "0042", "0047", "0051", "0054", "0078", "0089", "0090", "0091", "0092", "0094", "0095"]
---

# 0096: unit スキーマに LKAL 0.3 原生の構造化デバイス要求と抽象配置結果を組み込み、ノード側で CDI 完全修飾名へ決定論的に写像する

## コンテキスト

[[0078]] 決定 3 は、アクセラレータや特殊デバイスの構造化デバイス要求を Kubernetes DRA のような「汎用 CRD 群＋埋め込み CEL 式言語」にせず、LKAL スキーマ原生の型・値域・制約として宣言し、スケジューラが配置を確定した後にノード側で CDI（Container Device Interface）境界へ決定論的に写像する方針を定めた。

一方、現行リポジトリの実装と関連 ADR の状況は次のとおりである。

- [[0089]] は `work.nayutar/unit` と `work.nayutar/workload` を対等な複数コンテナ集合 `spec/containers` へ刷新し、ノード側（`core/node/node.schema.lkal`・`core/node/containerd`）に CDI `specDirs` 設定・コンテナ別 `cdiDevices` 注入・コンテナ作成前 CDI 事前解決・`BuildSpecOpts` 最後尾注入を導入した。同時に、物理・ベンダー固有の CDI 完全修飾名（`<vendor>/<class>=<name>`）をクラスタ API（`unit` / `workload` スキーマ）へ一切置かない境界を固定した（[[0089]] 決定 5）。
- [[0091]] は `/sys/nodes/<node>` の `rack` 欄を広域から狭域への階層トポロジパス `topology`（長さ `1..16` の RFC 1123 ラベル列）と `SameDomainAtDepth`（`core/liveness/record.go:124-126`）へ置き換えた。
- [[0092]] はノードのデバイス・リンク健全性と cordon を死活記録から分離した `/sys/node-health/<node>`（`MaxDevicesBytes = 31720`、`core/nodehealth/record.go:39`）へ配置したが、デバイス健全性を用いた配置適格性判定は後続のスケジューラ ADR へ送っている。
- [[0094]] は、宣言葉の設定と退役葉の削除を単一 CAS で実行する新書き込み入口 `Objects.ApplyExact` を設計している。現行の `ReconcileWorkload`（`core/controller/workload.go:97-99`）は退役欄があるとき `ActionPrune` を先に発行し、かつ全書き込み入口が `ks.validateSpec`（`core/resource/objects.go:581,756,921,1263,1359`）で `spec` 全体を検証するため、`key-ref` を含む構造化デバイス欄の改名・削除を収束させるには [[0094]] が前提となる。
- LKAL は ADR 0015（タグ `v0.3.0`）でスキーマ言語 `"0.3"` を策定し、排他境界（`min-exclusive` / `max-exclusive`）、量の単位換算と上下限（`unit-scales`）、弁別子付きレコード（`discriminator` / `variant`）、フィールド群制約（`at-least-one` / `at-most-one` / `non-decreasing`）、文書内キー参照（`key-ref`）およびコード `L511`・`L512` を導入した。Nayutar 全体での LKAL `v0.3.0` 採用と `core/resource.KindSchema`（[[0027]]）の `0.3`・`variant` 対応は並行起票中の [[0095]] が担う。

いま必要なのは、[[0095]] と [[0094]] の上で動作する **構造化デバイス要求の全語彙（種別・個数・型付き属性制約・分割・共有・ノード局所トポロジ結合）・コンテナ結合・スケジューラ所有の抽象配置結果（ノード・要求内容・トポロジ内容拘束付き）・ノード側カタログによる CDI 写像** を単一の設計として固定し、スキーマ強制・Go アドミッション・Go ノード橋渡し・未実装の G1 フルスケジューラ（[[0078]]・[[0090]]）の責務境界を切り分けることである。

満たすべき不変条件は次の 5 点である。

1. **クラスタ API からの物理デバイス名隔離**（[[0089]] 決定 5）：`work.nayutar/unit` と `work.nayutar/workload` のどの欄にもベンダー名・PCI アドレス・CDI 完全修飾名（`/`・`=` を含む識別子）を出現させない。
2. **所有権の非交分離**（[[0030]]・[[0037]]・[[0051]]）：デバイス要求とトポロジ結合は親ワークロード所有（`WorkloadUnitScope()`）、配置後のデバイス割当結果はスケジューラ／配置コントローラ専有（`PlacementUnitScope()` = `spec/placement/**`）に分離し、`ScopesDisjoint == true` と `K102`（入れ子空レコード禁止）を保つ。非交所有者間の整合規則をスキーマ `key-ref` に押し込んで他所有者の書き込みを永久封鎖してはならない。
3. **式言語の不採用**（[[0078]] 決定 3）：CEL 等の埋め込み式言語を持ち込まず、LKAL 0.3 の宣言的制約語彙だけで表現する。
4. **LKAL 原則の順守**：スキーマで表せる規則は LKAL 0.3 原生で記述し、Go 側でスキーマキーワードを模倣しない。Go 側に残す意味規則はすべて書き込み経路（アドミッション）またはノード橋渡しへ明確に割り当てる。
5. **KRM 変換の fail-closed**（[[0040]]・[[0047]]）および **保護 Lean モデルの最小健全変更**（[[0042]]）：損失を伴う暗黙変換を行わず、影響する保護 Lean モデルと DRT・共通見落とし対策を明示する。

## 決定

> **注記（設計段階）**：本 ADR は設計（`proposed`）であり、以下に示すスキーマ・Go 実装・Lean モデル・DRT・試験はいずれも未実装である。LKAL スキーマ言語 `"0.3"`（`v0.3.0`）の全面採用と `core/resource.KindSchema` の `0.3`・`variant` 対応は [[0095]] に、原子的な適用＋退役入口 `Objects.ApplyExact` は [[0094]] に委ね、本 ADR では再設計しない。

### 1. デバイス要求の配置場所・`WorkloadUnitScope` の拡張・[[0094]] による収束境界

- 構造化デバイス要求とノード局所トポロジ結合制約はコンテナ内インラインではなく、**ユニット水準の `spec/devices/<request>` と `spec/deviceTopology/<constraint>`** に置く。複数コンテナ間の共有・デバイス間トポロジ結合・配置結果との対応がいずれもユニット単位の性質だからである。
- `spec/devices/<request>` と `spec/deviceTopology/<constraint>` のマップキー文法は小文字 RFC 1123 ラベル（`min-length = 1`・`max-length = 63`・`pattern = "[a-z0-9]([a-z0-9-]*[a-z0-9])?"`）に固定する（`spec/containers`・`spec/placement/devices` と同一）。
- `core/work/unit.schema.lkal`（[[0095]] に従い `lkal-schema = "0.3"`、`id = "nayutar:work.nayutar/unit/0.3"`、`version = "0.3.0"`）の `root/spec` に任意 `.map` 欄 `devices`（`min-entries = 1`, `max-entries = 32`）と任意 `.map` 欄 `deviceTopology`（`min-entries = 1`, `max-entries = 16`）を追加する。デバイス要求が無いときは欄ごと省略し、空マップ `{}` は `min-entries = 1` と `K102`（[[0030]]）の両方で拒否する。
- `core/work/workload.schema.lkal`（`lkal-schema = "0.3"`、`id = "nayutar:work.nayutar/workload/0.3"`、`version = "0.3.0"`）の `def "unit-template"` に同一の `devices`・`deviceTopology` 欄、および決定 2・5 の 4 本の `key-ref` を追加する。`compileUnitTemplateSubschema`（`core/work/schemas.go:165-211`）は新規 `def` 群（`container-name-list`・`bytes-quantity`・`bandwidth-quantity`・`attr-constraint`・`device-slice`・`device-time-sliced`・`device-fractional`・`device-request`・`device-topology-constraint`）を含めて `UnitTemplateSchema()` を組み立てる。
- `workload` コントローラ（`core/controller/workload.go`）は `UnitTemplate` の `Devices`・`DeviceTopology` を子 `unit` の `spec/devices`・`spec/deviceTopology` へ転写し、`TemplateEquivalent`（`core/controller/workload.go:190-213`）と `hasRetiredUnitOwnedFields`（`core/controller/workload.go:241-257`）に含める。`hasRetiredUnitOwnedFields` は要求・トポロジ制約の削除に加え、要求内の任意欄（`attributes` とその個別エントリ・`profile`・`slice`・`slice/memory`・`slice/compute`・`container`・`timeSliced`・`fractional` の切替に伴う退役葉）をすべて検出する。
- **`work.WorkloadUnitScope()`**（`core/work/schemas.go:151-161`、`core/controller/scope.go:571` が参照）を従来の 9 規則から次の **11 規則**（すべて `ownership.PermRegular` = `Set | Delete | Own`）へ拡張する：
  1. `Exact`: `spec/owner`
  2. `Subtree`: `spec/containers`（`spec/containers/**`）
  3. `Exact`: `spec/runtimeClass`
  4. `Exact`: `spec/restart`
  5. `Exact`: `spec/stopGraceMs`
  6. `Exact`: `spec/backoffBaseMs`
  7. `Exact`: `spec/backoffMaxMs`
  8. `Exact`: `spec/backoffResetMs`
  9. `Subtree`: `spec/devices`（**追加**：`spec/devices/**`）
  10. `Subtree`: `spec/deviceTopology`（**追加**：`spec/deviceTopology/**`）
  11. `Subtree`: `spec/refs`（`spec/refs/**`）
- `work.PlacementUnitScope()`（`core/work/schemas.go:162`）は `Subtree("spec", "placement")` のまま変更しない。追加 2 規則の第 2 セグメント（`devices`・`deviceTopology`）は `placement` と完全に非交であるため、`controller.ScopesDisjoint(WorkloadControllerScope, UnitPlacementControllerScope) == true`（[[0051]]）を維持する。
- **[[0094]] への依存と実現前の既知制約**：デバイス欄の変更（とくに `deviceTopology/*/requests` が参照している要求名の改名・削除、または `devices/*/{container,timeSliced/containers,fractional/containers}` が参照しているコンテナ名の改名・削除、あるいは排他／共有モード切替）は、**[[0094]] の原子的な適用＋退役入口（`Objects.ApplyExact`）を通じてのみ収束する**。[[0094]] が実現されるまでは、`ReconcileWorkload`（`core/controller/workload.go:97-99`）が退役欄を検出すると `ActionPrune` を `ActionApply` より先に発行し、かつ全書き込み入口が `ks.validateSpec`（`core/resource/objects.go:581,756,921,1263,1359`）で候補 `spec` 全体を検証するため、旧キーだけを外した中間文書が未解決キー参照 `L512`（あるいは `at-least-one` 違反 `L502`）で拒否されて fail-closed 停止する。これを [[0094]] 実現までの既知制約とし、期待どおり fail-closed で停止すること自体を検証ゲート（決定 12）に置く。

### 2. 存在ベース平坦形状によるコンテナ結合・分割・共有の強制境界

- `def "container-spec"` には `devices` 欄を追加しない。代わりに、各要求（`def "device-request"`）が自身の消費者コンテナを直接名指しする **存在ベース（平坦）形状** を採用する：
  - **排他結合（正準表記）**：`container = "<name>"`（単一 `.string`、RFC 1123 ラベル `1..63` バイト）。`.exclusive` タグは持たず、排他結合の表記は `container` の 1 通りのみとする。
  - **時分割共有**：`timeSliced { maxClients = <2..64>; containers = [...] }`（`def "device-time-sliced"`）。`maxClients` は **同一ノード上で 1 デバイスを共有するノード全体（他ユニットを含む）の最大同時共有クライアント数** を表す。ノード横断の照合・残余枠計算の意味論はスケジューラ ADR（決定 8）へ送る。
  - **比率共有**：`fractional { share = <0.0 < s < 1.0>; containers = [...] }`（`def "device-fractional"`）。
  - **空間分割**：ハードウェアプロファイルは `profile = "<name>"`（`1..63` バイト、`[A-Za-z0-9][A-Za-z0-9._-]*`）、数値分割は `slice { memory = ...; compute = ... }`（`def "device-slice"`）。**全体占有（whole）の正準表記は `profile` と `slice` の双方を省略する形のみ** とし、`.whole` タグは持たない。
- **LKAL 0.3 原生で強制する規則**：
  - `def "device-request"` に次の 4 本のフィールド群制約を置く：
    - `at-most-one "partition" = ["profile", "slice"]`（`L511`：プロファイルと数値分割の併記禁止）
    - `at-least-one "binding" = ["container", "timeSliced", "fractional"]`（`L502`：**未参照要求を構造的に禁止**）
    - `at-most-one "sharing" = ["container", "timeSliced", "fractional"]`（`L511`：排他・時分割・比率共有の併記禁止。排他は単一 `.string` 欄 `container` のみのため **排他ファンインを構造的に禁止**）
    - `at-most-one "slice-fractional" = ["slice", "fractional"]`（`L511`：**無効交差組 `(slice, fractional)` をスキーマ原生で禁止**）
  - `unit.schema.lkal` の `root/spec` と `workload.schema.lkal` の `def "unit-template"` に次の 3 本の `key-ref` を置く：

    ```lkal
    key-ref "device-exclusive-container" {
      from = "devices/*/container"
      to = "containers"
    }
    key-ref "device-timesliced-containers" {
      from = "devices/*/timeSliced/containers"
      to = "containers"
    }
    key-ref "device-fractional-containers" {
      from = "devices/*/fractional/containers"
      to = "containers"
    }
    ```

    これにより、コンテナ存在検査（`L512`）・非空性（`min-items = 1`）・上限（`max-items = 32`）・重複禁止（`unique = true`）・RFC 1123 ラベル文法（`L505`）をすべてスキーマ単独で強制する。どの要求からも名指しされないコンテナへはデバイスを一切注入しない（最小権限）。
- **なぜ `variant` ではなく平坦形状を採るか**：`discriminator` / `variant` を用いた分割・共有表現では、`slice` と `fractional` の交差禁止のために 3 重複定義を強いられるだけでなく、LKAL ADR 0015 決定 6 により **`key-ref` が `variant` 枝の中へ入れない** ため、要求側から `containers` への `key-ref` をスキーマ内で記述できない。存在ベースの平坦形状なら、3 重複も `variant` 制約も無く、排他ファンイン・未参照要求・`(slice, fractional)` の 3 規則すべてを `L502` / `L511` / `L512` に収められる。
- **`TemplateEquivalent`（`core/controller/workload.go:190-213`）の同値比較**：全体占有（`profile`/`slice` 省略）も排他結合（`container` 指定）も正準表記が 1 通りしかないため、`TemplateEquivalent` は省略と明示タグの同値正規化を要しない。`count` の既定値（`1`、`effInt64` と同じ様式）を正規化したうえで、マップ（`devices`・`attributes`・`deviceTopology`）のキー集合と各値（LKAL 補完後の正準値）を順序非依存で比較する。

### 3. 構造化デバイス要求の語彙表・型付き属性制約・LKAL 0.3 スキーマ形状

構造化デバイス要求の全語彙と値域・リテラル規則を次に固定する。

| 欄パス | 型・制約 | 備考・リテラル規則 |
| --- | --- | --- |
| `devices/<req>` キー | RFC 1123 ラベル `1..63` バイト `[a-z0-9]([a-z0-9-]*[a-z0-9])?` | 1..32 件、空マップ禁止（`min-entries = 1`・`K102`） |
| `class` | `.string` 必須、RFC 1123 ラベル `1..63` バイト | 抽象種別名（例：`"gpu-h100"`）。`/`・`=` 禁止で CDI 漏洩を防止（[[0089]] 決定 5） |
| `count` | `.int`、`default = 1`、`min = 1`、`max = 64` | 要求個数 |
| `attributes/<attr>` | `.map` 任意、`1..32` 件、キー `[A-Za-z]([A-Za-z0-9._-]*[A-Za-z0-9])?`（`1..63` バイト） | 値は閉じた 6 種 `variant`（`.bytes`・`.bandwidth`・`.int`・`.decimal`・`.string`・`.bool`） |
| `profile` | `.string` 任意、`1..63` バイト `[A-Za-z0-9][A-Za-z0-9._-]*` | ハードウェア分割プロファイル（`slice` と排他：`L511`） |
| `slice/memory` | `.quantity`（`B`/`Ki`/`Mi`/`Gi`/`Ti`、`1Mi..64Ti`） | `slice` 内で `memory`・`compute` の少なくとも一方必須（`L502`） |
| `slice/compute` | `.decimal`、`min-exclusive = 0.0`、`max = 1.0` | **小数リテラル必須**（`1.0` のように小数点を書く。整数リテラル `compute = 0` は型不一致 `L501`、`compute = 0.0` は範囲外 `L504`） |
| `container` | `.string`、RFC 1123 ラベル `1..63` バイト、`key-ref -> containers` | 排他結合の唯一表記（`timeSliced`・`fractional` と排他：`L511`） |
| `timeSliced` | `maxClients`（`.int` 必須 `2..64`）、`containers`（1..32 一意、`key-ref -> containers`） | `maxClients`＝1 デバイス当たりノード全体共有者上限（照合意味論はスケジューラ ADR） |
| `fractional` | `share`（`.decimal` 必須 `min-exclusive = 0.0`・`max-exclusive = 1.0`）、`containers`（`key-ref -> containers`） | `slice` と排他（`L511`）。`share` も小数リテラル必須（`share = 0` は `L501`、`share = 1.0` は `L504`） |

- **`attr-constraint` の排他境界の扱い**：
  - 排他境界（`minExclusive` / `maxExclusive`）は連続量である **`.bytes`・`.bandwidth`（`.quantity`）および `.decimal` のみ** に置く。
  - **`.int` バリアントからは排他境界（`minExclusive` / `maxExclusive`）を削除し、`min`・`max`・`in` のみとする。** 離散整数では `x > a` は `x >= a + 1` と等価であり、空区間（たとえば連続量の `minExclusive == max` を含む）は不正書式データではなく充足不能な要求だからである。
  - 連続量 3 種（`.bytes`・`.bandwidth`・`.decimal`）は 4 組の `non-decreasing` により逆転範囲（`lower > upper`）を `L504` で拒否し、等値排他区間（`minExclusive == max` 等）は充足不能要求としてスケジューラ照合側へ委ねる（決定 11）。

`unit.schema.lkal`・`workload.schema.lkal` 共通の `def` 群（リードが LKAL `v0.3.0` でコンパイル成功を実測済みの `unit.schema.lkal`・`workload.schema.lkal` と一致）の正確な形状は次のとおりである：

```lkal
def "container-name-list" {
  type = .list
  min-items = 1
  max-items = 32
  unique = true
  items {
    type = .string
    min-length = 1
    max-length = 63
    pattern = "[a-z0-9]([a-z0-9-]*[a-z0-9])?"
  }
}

def "bytes-quantity" {
  type = .quantity
  unit-scales {
    B = 1
    Ki = 1024
    Mi = 1048576
    Gi = 1073741824
    Ti = 1099511627776
  }
  min = 1Mi
  max = 64Ti
}

def "bandwidth-quantity" {
  type = .quantity
  unit-scales {
    Mbps = 1
    Gbps = 1000
    Tbps = 1000000
  }
  min-exclusive = 0Mbps
  max = 100Tbps
}

def "attr-constraint" {
  type = .record
  discriminator = "type"
  field "type" {
    type = .enum
    required = true
    values = [.bytes, .bandwidth, .int, .decimal, .string, .bool]
  }
  variant "bytes" {
    field "min" { use = &def/bytes-quantity }
    field "minExclusive" { use = &def/bytes-quantity }
    field "max" { use = &def/bytes-quantity }
    field "maxExclusive" { use = &def/bytes-quantity }
    at-least-one "bound" = ["min", "minExclusive", "max", "maxExclusive"]
    at-most-one "lower" = ["min", "minExclusive"]
    at-most-one "upper" = ["max", "maxExclusive"]
    non-decreasing "min-max" = ["min", "max"]
    non-decreasing "min-max-excl" = ["min", "maxExclusive"]
    non-decreasing "min-excl-max" = ["minExclusive", "max"]
    non-decreasing "min-excl-max-excl" = ["minExclusive", "maxExclusive"]
  }
  variant "bandwidth" {
    field "min" { use = &def/bandwidth-quantity }
    field "minExclusive" { use = &def/bandwidth-quantity }
    field "max" { use = &def/bandwidth-quantity }
    field "maxExclusive" { use = &def/bandwidth-quantity }
    at-least-one "bound" = ["min", "minExclusive", "max", "maxExclusive"]
    at-most-one "lower" = ["min", "minExclusive"]
    at-most-one "upper" = ["max", "maxExclusive"]
    non-decreasing "min-max" = ["min", "max"]
    non-decreasing "min-max-excl" = ["min", "maxExclusive"]
    non-decreasing "min-excl-max" = ["minExclusive", "max"]
    non-decreasing "min-excl-max-excl" = ["minExclusive", "maxExclusive"]
  }
  variant "int" {
    field "min" { type = .int }
    field "max" { type = .int }
    field "in" {
      type = .list
      min-items = 1
      max-items = 32
      unique = true
      items { type = .int }
    }
    at-least-one "pred" = ["min", "max", "in"]
    at-most-one "min-or-in" = ["min", "in"]
    at-most-one "max-or-in" = ["max", "in"]
    non-decreasing "min-max" = ["min", "max"]
  }
  variant "decimal" {
    field "min" { type = .decimal }
    field "minExclusive" { type = .decimal }
    field "max" { type = .decimal }
    field "maxExclusive" { type = .decimal }
    at-least-one "bound" = ["min", "minExclusive", "max", "maxExclusive"]
    at-most-one "lower" = ["min", "minExclusive"]
    at-most-one "upper" = ["max", "maxExclusive"]
    non-decreasing "min-max" = ["min", "max"]
    non-decreasing "min-max-excl" = ["min", "maxExclusive"]
    non-decreasing "min-excl-max" = ["minExclusive", "max"]
    non-decreasing "min-excl-max-excl" = ["minExclusive", "maxExclusive"]
  }
  variant "string" {
    field "equals" {
      type = .string
      min-length = 1
      max-length = 128
    }
    field "in" {
      type = .list
      min-items = 1
      max-items = 32
      unique = true
      items {
        type = .string
        min-length = 1
        max-length = 128
      }
    }
    at-least-one "pred" = ["equals", "in"]
    at-most-one "pred-excl" = ["equals", "in"]
  }
  variant "bool" {
    field "equals" {
      type = .bool
      required = true
    }
  }
}

def "device-slice" {
  type = .record
  field "memory" { use = &def/bytes-quantity }
  field "compute" {
    type = .decimal
    min-exclusive = 0.0
    max = 1.0
  }
  at-least-one "dim" = ["memory", "compute"]
}

def "device-time-sliced" {
  type = .record
  field "maxClients" {
    type = .int
    required = true
    min = 2
    max = 64
  }
  field "containers" {
    required = true
    use = &def/container-name-list
  }
}

def "device-fractional" {
  type = .record
  field "share" {
    type = .decimal
    required = true
    min-exclusive = 0.0
    max-exclusive = 1.0
  }
  field "containers" {
    required = true
    use = &def/container-name-list
  }
}

def "device-request" {
  type = .record
  field "class" {
    type = .string
    required = true
    min-length = 1
    max-length = 63
    pattern = "[a-z0-9]([a-z0-9-]*[a-z0-9])?"
  }
  field "count" {
    type = .int
    default = 1
    min = 1
    max = 64
  }
  field "attributes" {
    type = .map
    min-entries = 1
    max-entries = 32
    key {
      min-length = 1
      max-length = 63
      pattern = "[A-Za-z]([A-Za-z0-9._-]*[A-Za-z0-9])?"
    }
    value { use = &def/attr-constraint }
  }
  field "profile" {
    type = .string
    min-length = 1
    max-length = 63
    pattern = "[A-Za-z0-9][A-Za-z0-9._-]*"
  }
  field "slice" { use = &def/device-slice }
  field "container" {
    type = .string
    min-length = 1
    max-length = 63
    pattern = "[a-z0-9]([a-z0-9-]*[a-z0-9])?"
  }
  field "timeSliced" { use = &def/device-time-sliced }
  field "fractional" { use = &def/device-fractional }
  at-most-one "partition" = ["profile", "slice"]
  at-least-one "binding" = ["container", "timeSliced", "fractional"]
  at-most-one "sharing" = ["container", "timeSliced", "fractional"]
  at-most-one "slice-fractional" = ["slice", "fractional"]
}
```

- `(.profile, .fractional)` や `(.profile, .timeSliced)` はスキーマ上許可し、特定ハードウェアプロファイル上で共有が実機成立するか否かはスケジューラ側のインベントリ照合（決定 8）へ委ねる。

### 4. Go 意味検証の残余規則と実行経路の割り当て（アドミッション vs ノード橋渡し）

- 決定 2 の平坦形状により、排他ファンイン・未参照要求・`(slice, fractional)` はすべて LKAL 0.3 スキーマ（`L502`/`L511`/`L512`）へ吸収された。
- 現行の `core/resource.Config`（`core/resource/objects.go:51-59`）には種別固有のセマンティック検証フックが存在しない。Go 側に残る規則を「誰にも呼ばれない補助関数」にしないため、**すべての残余規則に実行経路を割り当てる**：
  - **アドミッション経路（`Objects` 書き込み入口および `core/wire` HTTP/2）**：ユニットまたはワークロード文書だけを読んで完結し、かつ非交所有者の書き込みを阻害しない規則を配置する。`resource.Config` に種別ごとの `SpecValidator`（`map[keyspace.GroupKind]func(spec lkal.Record) error`）フックを追加し、`Objects` の全 `spec` 書き込み入口（`Create`/`Update`/`Patch`/`Apply`/`Prune`、および [[0094]] 後の `ApplyExact`）で `ks.validateSpec` 直後（`core/resource/objects.go:581,756,921,1263,1359`）に実行して、違反時は `envelope.ErrMalformed`（`core/wire` では HTTP 422 `KindUnprocessable`）として拒否する。
  - **ノード橋渡し経路（`core/work.ToNodeUnitWithDevices`）**：ノード名・ローカル `deviceCatalog`・または `spec/devices`・`spec/deviceTopology` と `spec/placement/{devices,forTopology}` の所有者横断整合を必要とする規則を配置する。

| 残余 Go 規則 | 実行経路 | 番兵エラー（`core/work`） | 経路選択の根拠 |
| --- | --- | --- | --- |
| 同一要求内で `len(timeSliced.containers) <= maxClients` | **アドミッション**（`unit`・`workload` 書き込み時。ノード橋渡しでも防御的再検査） | `ErrInvalidDeviceSpec` | 要求内の全コンテナが割当デバイスを共有するため単一文書だけで自己矛盾が確定する |
| `spec/placement/devices` 存在時に全エントリの `forNode == spec/placement/node` | **アドミッション**（`unit` 書き込み時。ノード橋渡しでも防御的再検査） | `ErrDeviceAllocationNodeMismatch` | `PlacementUnitScope()` 内完結の整合条件であり、親 `workload` 書き込みを阻害しない |
| `spec/devices` 全要求に対する `spec/placement/devices/<req>` の存在・個数一致（`len(ids) == count`） | **ノード橋渡し** | `ErrUnallocatedDeviceRequest` / `ErrDeviceAllocationCountMismatch` | 非交所有者（`WorkloadUnitScope` vs `PlacementUnitScope`）横断規則のためアドミッションに置けない |
| `spec/placement/devices` に `spec/devices` 不在の孤立キーが無いこと | **ノード橋渡し** | `ErrOrphanDeviceAllocation` | 同上（親 `workload` が要求削除する遷移を阻害しない。決定 6） |
| `placement/node == nodeName`・`alloc.forNode == nodeName`・`lkal.Equal(alloc.forRequest, spec/devices/<req>)`・`lkal.Equal(placement/forTopology, spec/deviceTopology)` | **ノード橋渡し** | `ErrDeviceAllocationNodeMismatch` / `ErrStaleDeviceAllocation` | ノード局所コンテキスト `nodeName` および非交所有者間の要求・トポロジ内容一致検査が必要 |
| 同一ユニット内で排他要求（`container` 指定）に割り当てた抽象 ID が別要求（とくに別の排他要求）にも重複割り当てされていないこと | **ノード橋渡し** | `ErrExclusiveDeviceConflict` | `spec/devices`（親所有）と `spec/placement/devices`（配置所有）の横断規則 |
| `catalog[abstractID]` 存在・CDI 文法・カタログ内 `cdiName` 重複禁止・`class` 一致・同一コンテナ内 CDI 重複禁止 | **ノード橋渡し** | `ErrUnknownDeviceID` / `ErrInvalidCatalogEntry` / `ErrDeviceClassMismatch` / `ErrDuplicateResolvedDevice` | ノード局所の `deviceCatalog` が必要 |

### 5. ノード局所デバイス間トポロジ結合制約（`spec/deviceTopology`）

- 単一 `unit` のすべてのデバイスは単一のノード（`spec/placement/node`）上に配置される。[[0091]] の `liveness.SameDomainAtDepth(a, a, d)`（`core/liveness/record.go:124-126`）は `1 <= d <= len(a)` で常に `true` を返すため、単一 `unit` 内のデバイス間制約に `.cluster-depth` を置くと `.same` は自明真・`.distinct` は充足不能にもかかわらずスキーマを通過する欠陥を生む。
- よって **`unit` の `spec/deviceTopology` から `.cluster-depth` を削除し、ノード局所バス階層（`.numa`・`.pcie-root`・`.interconnect`）専用** の平坦レコードとする（`unit.schema.lkal`・`workload.schema.lkal` と一致）：

  ```lkal
  def "device-topology-constraint" {
    type = .record
    field "requests" {
      type = .list
      required = true
      min-items = 2
      max-items = 32
      unique = true
      items {
        type = .string
        min-length = 1
        max-length = 63
        pattern = "[a-z0-9]([a-z0-9-]*[a-z0-9])?"
      }
    }
    field "relation" {
      type = .enum
      required = true
      values = [.same, .distinct]
    }
    field "level" {
      type = .enum
      required = true
      values = [.numa, .pcie-root, .interconnect]
    }
  }
  ```

- `unit.schema.lkal` の `root/spec` と `workload.schema.lkal` の `def "unit-template"` に次の `key-ref` を置く：

  ```lkal
  key-ref "topology-requests" {
    from = "deviceTopology/*/requests"
    to = "devices"
  }
  ```

- [[0091]] の階層トポロジパス（`/sys/nodes/<node>` の `topology`、`1..16` 段）と `SameDomainAtDepth` による複数 `unit` 間のラック・スイッチ・ファブリック集約／分散結合は、**Gang / `PlacementGroup` ADR（[[0078]] 決定 1・2）** の責務として分離する。

### 6. 配置結果 `spec/placement/devices/<request>`・`spec/placement/forTopology` と割当ライフサイクル

- 配置結果はスケジューラ／配置コントローラ専有部分木 `spec/placement/**`（`PlacementUnitScope()`、[[0037]]・[[0051]]）の下に **`spec/placement/devices/<request>`** と **`spec/placement/forTopology`** として格納する。各割当には対象ノード **`forNode`**（抽象 RFC 1123 ラベル）と割当時点の要求内容の複製 **`forRequest`**（`use = &def/device-request`, `required = true`）および抽象デバイス識別子列 **`ids`** を刻み、`spec/placement/forTopology` には割当時点の `spec/deviceTopology` の複製（ユニットに `spec/deviceTopology` が無いときは不在）を刻む（`core/work/unit.schema.lkal` と一致）：

  ```lkal
  def "device-allocation" {
    type = .record
    field "forNode" {
      type = .string
      required = true
      min-length = 1
      max-length = 63
      pattern = "[a-z0-9]([a-z0-9-]*[a-z0-9])?"
    }
    field "forRequest" {
      required = true
      use = &def/device-request
    }
    field "ids" {
      type = .list
      required = true
      min-items = 1
      max-items = 64
      unique = true
      items {
        type = .string
        min-length = 1
        max-length = 63
        pattern = "[a-z0-9]([a-z0-9-]*[a-z0-9])?"
      }
    }
  }

  def "placement" {
    type = .record
    field "node" {
      type = .string
      required = true
      min-length = 1
      max-length = 63
      pattern = "[a-z0-9]([a-z0-9-]*[a-z0-9])?"
    }
    field "epoch" {
      type = .int
      required = true
      min = 1
    }
    field "devices" {
      type = .map
      min-entries = 1
      max-entries = 32
      key {
        min-length = 1
        max-length = 63
        pattern = "[a-z0-9]([a-z0-9-]*[a-z0-9])?"
      }
      value { use = &def/device-allocation }
    }
    field "forTopology" {
      type = .map
      min-entries = 1
      max-entries = 16
      key {
        min-length = 1
        max-length = 63
        pattern = "[a-z0-9]([a-z0-9-]*[a-z0-9])?"
      }
      value { use = &def/device-topology-constraint }
    }
  }
  ```

- **なぜ `meta/generation`（`forGeneration`）ではなく内容複製＋`lkal.Equal` で拘束するか**：
  - **実測した破綻**：`spec/placement` への割当書き込み自体が `spec` 書き込みであるため、書き込むたびに `meta/generation` が 1 増える（プローブ実測：作成時 `generation = 1` → 配置適用後 `generation = 2`、橋渡しが `"forGeneration 1 does not match unit generation 2"` で常に拒否）。よって読み取り時の `meta/generation` を刻む設計は成立しない。
  - **内容同値比較の利点**：`spec/placement/devices/<r>/forRequest` に割当時点の `spec/devices/<r>`、`spec/placement/forTopology` に割当時点の `spec/deviceTopology`（無ければ不在）を保持し、LKAL の Go API `lkal.Equal`（キー順非依存）で比較する。これにより、デバイスと無関係な `spec` 更新（コンテナイメージ更新や `stopGraceMs` 変更など）で既存割当が無効化されなくなる。
  - **ハッシュダイジェストを採らない理由**：LKAL には正準ダイジェスト関数が存在せず、`AGENTS.md` は Nayutar 側で LKAL 正準化を手書きすることを禁じている。また複製同値は Lean モデル上で不透明な葉の同値として直接表現できるのに対し、ハッシュは未解釈関数を要する。
  - **`def "device-request"` 再利用の安全性**：4 本の `key-ref`（`device-exclusive-container`・`device-timesliced-containers`・`device-fractional-containers`・`topology-requests`）は `root/spec` 上で `from = "devices/..."` / `"deviceTopology/..."` に対して宣言されている（`core/work/unit.schema.lkal`）。したがって `spec/placement` 配下の複製は `key-ref` の参照元にならず、`workload` コントローラがコンテナや要求を削除する際に `L512` でデッドロックしない。一方、複製自体は `def "device-request"`・`def "device-topology-constraint"` の語彙規則で検証されるため、CDI 名の漏洩は引き続き `L505` で排除される。
- **抽象識別子のみを許すパターン強制**：`forNode`・`devices` キー・`ids` の各要素を小文字 RFC 1123 ラベル `[a-z0-9]([a-z0-9-]*[a-z0-9])?`（`1..63` バイト、例：`"node-01"`, `"gpu-0"`）に制限する。`/`・`=`・`.`・`:`・大文字を含む CDI 完全修飾名（例：`"nvidia.com/gpu=0"`）はスキーマ検証の段階で `L505` として拒否される。
- **`DecodePlacement`・`EncodePlacement`・`DeviceAllocationState`**：`work.DeviceAllocation` を `{ForNode string; ForRequest lkal.Record; IDs []string}`、`work.Placement` を `{Node string; Epoch int64; Devices map[string]DeviceAllocation; ForTopology lkal.Record}`（空レコード＝不在）とし、`DecodePlacement`/`EncodePlacement` で往復符号化・`Equal` で `lkal.Equal` によるキー順非依存比較を行う。さらに配置コントローラ用の純粋関数 **`work.DeviceAllocationState(spec UnitSpec) (current bool, orphans []string)`** を公開する（`spec.Placement == nil` のとき `false, nil`；`orphans` は `spec/placement/devices` にあり `spec/devices` に無いキーの昇順列；`current` は全要求に `forNode == placement.node` かつ `lkal.Equal(forRequest, spec/devices/<r>)` の割当が存在し、かつ `lkal.Equal(placement.ForTopology, spec.DeviceTopology)` であるとき真）。
- **「全割当キーが既存要求を指す」は所有権横断の整合規則である（マップキー `key-ref` を置かない理由）**：
  - 仮に `spec/placement/devices` のキーから `spec/devices` へのスキーマ `key-ref` を置くと、配置済みユニットから親 `workload` コントローラがデバイス要求を削除した際、`workload` コントローラは `WorkloadUnitScope()` のみに制限されていて `spec/placement/**` を一切書けないため、削除書き込みが永久に `L512` で失敗し続ける。
  - したがって、この規則はスキーマ欠落の回避策ではなく、2 つの非交所有者間の整合規則である。配置コントローラ／スケジューラが消滅した要求の孤立割当を削除（または要求内容変更に合わせて解除・再割当）し、ノード橋渡し（決定 7）は内容不一致（失効）・孤立割当を fail-closed で拒否する。
- **再配置時の `spec/placement` 置換ライフサイクル**：
  - [[0094]] 実現後は、再配置は `ApplyExact` で `spec/placement` 全体を原子置換し、旧ノード向けの `spec/placement/devices`・`forTopology` を同一 CAS で新割当へ置換または削除する。
  - [[0094]] 実現前（暫定）：現行の `ReconcilePlacement`（`core/controller/placement.go:64-76`）は `ActionApply` で `{node, epoch}` しか適用せず、既存の葉を削除しない。配置コントローラがノードを変更するとき `spec/placement/devices` が残っている場合は、`{node, epoch}` だけの部分上書きを行わず fail-closed（`ActionPrune` で `spec/placement` 全体を解除）とする。仮に外部書込で不整合が残っても、アドミッション（`forNode == placement.node`）とノード橋渡し（`ErrDeviceAllocationNodeMismatch`・`ErrStaleDeviceAllocation`）が二重に止める。
- **G1 スケジューラ ADR 実装までの配置コントローラ挙動（暫定境界）**：
  - スケジューラ ADR（[[0078]]・[[0090]]）が実装されるまで、`ReconcilePlacement`（`core/controller/placement.go`）は **未配置の非空 `spec/devices` 付き `unit` を新規配置しない**（`ActionApply` を出さず `Scheduled = {state: .false, reason: "DeviceSchedulingUnsupported"}`）。既に配置済みのデバイス付き `unit` が退避対象になった場合も再配置せず `ActionPrune` で `spec/placement` 全体を解除し、`Scheduled = {state: .false, reason: "DeviceSchedulingUnsupported"}`・`Evicted = {state: .true, reason: "NodeEvicted"}` を記録する。
  - **健全ノード上に配置済みの `unit` に対する最新性検査と孤立割当削除**：
    - 非空の `spec/devices` を持ち健全ノード上に配置されている `unit` に対し、割当が完全かつ最新でない場合（いずれかの要求に割当が無い、`forNode != placement/node`、`lkal.Equal(forRequest, spec/devices/<r>)` が偽、または `lkal.Equal(placement/forTopology, spec/deviceTopology)` が偽）は **`ActionPrune` で `spec/placement` 全体を解除**し `Scheduled = {state: .false, reason: "DeviceSchedulingUnsupported"}` とする。
    - 割当が完全かつ最新である場合は配置を維持し `Scheduled = {state: .true, reason: "Placed"}` とする。
    - **`spec/placement/devices` に孤立割当（`spec/devices` にキーが無いエントリ）がある場合**：配置自体を維持すべきとき（要求がすべて最新であるか、あるいは `spec/devices` が空になったとき）は、配置コントローラが部分 `ActionPrune` で孤立割当だけを削除し、残りの配置を維持する。
- **単一書き手制約（現行書き込み入口の実測帰結）**：
  - 現行の [[0030]] 書き込み入口では、配置コントローラが割当葉（`spec/placement/devices/**`・`spec/placement/forTopology/**`）を `Prune` で削除できるのは **同一の `ActorID`（`controller:unit-placement`）が書いた葉に限られる**。実測プローブ（`q2_probe_test.go`、`TestQ2PlacementDeletion` 全 6 サブテスト通過）：
    - 同一 `PlacementUnitScope()` でも別アクタ（`controller:scheduler`）が書いた場合：`DifferentActor_EmptyPrune_IsSilentNoOp`（空 spec `Prune` は静かな no-op で配置が残存）、`DifferentActor_PartialPrune_IsSilentNoOp`（孤立キーを外した部分 `Prune` も静かな no-op で孤立が残存）、`DifferentActor_MixedOwnership_EmptyPrune_FailsL502`（`node`/`epoch` と `devices` の所有者が混在した状態で空 spec `Prune` が `L502` `ErrMalformed` で失敗）、`DifferentActor_PatchAndUpdate_FailK201`（`Patch`/`Update` は所有権衝突 `K201` で拒否）。
    - 同一アクタ（`controller:unit-placement`）が書いた場合：`SameActor_EmptyPrune_DeletesWholePlacement`（空 spec `Prune` が `spec/placement` 全体を除去）、`SameActor_PartialPrune_DeletesOnlyOrphan`（部分 `Prune` が孤立キーのみを除去し、最後のデバイス削除時は `spec/placement/devices` もボトムアップ除去）。
  - よって、デバイス割当は配置コントローラの `ActorID`（`controller:unit-placement`）で書き込む必要がある。後続のスケジューラ ADR は同一の `ActorID` で書き込むか [[0094]]（`ApplyExact`）を待つ。割当を直接書き込む試験も `controller:unit-placement` として書き込む。
  - **明示**：G1 スケジューラ ADR が実装されるまで、デバイス要求付き `unit` は `controller:unit-placement` として `spec/placement/devices`（および必要時 `spec/placement/forTopology`）を直接書き込む試験（単体試験・`nodesim`・実 containerd 結合試験）でのみ実行される。

### 7. ノード側カタログ（`node.schema.lkal`）・`ToNodeUnitWithDevices` 橋渡し・[[0089]] との合成

- **`core/node/node.schema.lkal` の拡張**（[[0095]] 準拠の `lkal-schema = "0.3"`、`id = "nayutar:node/config/0.3"`、`version = "0.3.0"`）：
  - `root` に任意の `deviceCatalog` マップを追加し、ノード局所の抽象デバイス識別子から `(class, cdiName)` への 1 対 1 写像を宣言する（`core/node/node.schema.lkal` と一致）：

    ```lkal
    def "device-catalog-entry" {
      type = .record
      field "class" {
        type = .string
        required = true
        min-length = 1
        max-length = 63
        pattern = "[a-z0-9]([a-z0-9-]*[a-z0-9])?"
      }
      field "cdiName" {
        type = .string
        required = true
        min-length = 5
        max-length = 253
        pattern = "[A-Za-z]([A-Za-z0-9._-]*[A-Za-z0-9])?/[A-Za-z]([A-Za-z0-9._-]*[A-Za-z0-9])?=[A-Za-z0-9]([A-Za-z0-9._:-]*[A-Za-z0-9])?"
      }
    }

    field "deviceCatalog" {
      type = .map
      min-entries = 1
      max-entries = 256
      unique-by = ["cdiName"]
      key {
        min-length = 1
        max-length = 63
        pattern = "[a-z0-9]([a-z0-9-]*[a-z0-9])?"
      }
      value { use = &def/device-catalog-entry }
    }
    ```

  - `cdiName` の `pattern`（`"[A-Za-z]([A-Za-z0-9._-]*[A-Za-z0-9])?/[A-Za-z]([A-Za-z0-9._-]*[A-Za-z0-9])?=[A-Za-z0-9]([A-Za-z0-9._:-]*[A-Za-z0-9])?"`）と `min-length = 5` は、既存のローカル CDI 検証関数 `isQualifiedCDIDevice`（`core/node/config.go:357-399`、`isValidCDIVendorOrClass` `:369-383`・`isValidCDIDeviceName` `:385-399`）の受理言語と 1 対 1 で一致する。スキーマ層で不正 CDI 名を `L505`、同一ノード上の `cdiName` 重複を `unique-by = ["cdiName"]` により `L509` で拒否する。
  - `core/node` に `DeviceCatalogEntry{Class, CDIName string}` 型・`Config.DeviceCatalog map[string]DeviceCatalogEntry`・公開関数 `IsQualifiedCDIDevice(string) bool`（`isQualifiedCDIDevice` の公開）を追加し、スキーマを経由しないプログラム的呼び出しに対しても `DecodeConfig` とノード橋渡しで防御的に検証する。
- **`core/work/bridge.go` の純粋橋渡し `ToNodeUnitWithDevices`**：
  - 既存の `ToNodeUnit(tenant, name string, spec lkal.Record) (node.UnitSpec, error)` に加え、ノード名を受け取る純粋関数 **`ToNodeUnitWithDevices(tenant, name, nodeName string, spec lkal.Record, catalog map[string]node.DeviceCatalogEntry) (node.UnitSpec, error)`** を導入する（`unitGeneration` 引数は持たない）。既存の `ToNodeUnit` は `ToNodeUnitWithDevices(tenant, name, "", spec, nil)` へ委譲し、デバイス無しユニットは従来どおり通し、`spec/devices`・`spec/placement/devices`・`spec/placement/forTopology` を持つユニットは fail-closed 拒否する。
  - **決定論的解決手順**：
    1. `compiledUnitSchema` で `Complete` + `ValidateValue` を通し（`spec/devices/<req>` と `spec/placement/devices/<req>/forRequest` の双方に `count = 1` 等の既定値が補完される）、決定 4 のアドミッション規則（`len(timeSliced.containers) <= maxClients`、`forNode == placement.node`）を防御的に再検査する。
    2. `spec/devices` が不在のとき：`spec/placement/devices` が存在すれば `ErrOrphanDeviceAllocation`、`spec/placement/forTopology` が存在すれば `ErrStaleDeviceAllocation` で fail-closed 拒否し、いずれも無ければ各コンテナの `CDIDevices` を `nil` のまま返す。
    3. `spec/devices` が存在するとき：
       - `spec/placement` 不在 → `ErrUnallocatedDeviceRequest`
       - `nodeName == ""` または `spec/placement/node != nodeName` → `ErrDeviceAllocationNodeMismatch`
       - `spec/placement/devices` に `spec/devices` に存在しないキーがある → `ErrOrphanDeviceAllocation`
       - `spec/devices` の全キー `<req>` を ASCII 昇順で検査：
         - `spec/placement/devices/<req>` 不在 → `ErrUnallocatedDeviceRequest`
         - `alloc.ForNode != nodeName` または `alloc.ForNode != spec/placement/node` → `ErrDeviceAllocationNodeMismatch`
         - `!lkal.Equal(alloc.ForRequest, spec/devices/<req>)`（キー順非依存） → `ErrStaleDeviceAllocation`
         - `len(alloc.IDs) != count` → `ErrDeviceAllocationCountMismatch`
       - `!lkal.Equal(spec/placement/forTopology, spec/deviceTopology)`（欠落・相違・トポロジ無しユニットへの過剰付着を含む） → `ErrStaleDeviceAllocation`
       - **排他抽象 ID の衝突検査**：排他要求（`container` 指定）に割り当てられた任意の `abstractID` が、同一ユニット内の他の要求（とくに別の排他要求）の `alloc.IDs` にも含まれる場合は **`ErrExclusiveDeviceConflict`** で fail-closed 拒否する。
       - カタログ内で複数のエントリが同一 `cdiName` を共有する場合は、キー昇順で決定論的に `ErrInvalidCatalogEntry` を返して fail-closed 拒否する。
       - 各 `alloc.IDs` の `abstractID` について：
         - `catalog[abstractID]` 不在 → `ErrUnknownDeviceID`
         - `entry.Class == ""` または `!isValidRFC1123Label(entry.Class)` または `!node.IsQualifiedCDIDevice(entry.CDIName)` → `ErrInvalidCatalogEntry`
         - `entry.Class != req.Class` → `ErrDeviceClassMismatch`
    4. 続いて `order` 昇順の各コンテナ `c` について、`c` を名指しする全要求（`req.Container == c` または `c ∈ req.TimeSliced.Containers` または `c ∈ req.Fractional.Containers`）を要求キー `<req>` の ASCII 昇順、各要求内は `alloc.IDs` の宣言順で解決済み `entry.CDIName` を列挙し、同一コンテナ内で同一 CDI 名が重複した場合は `ErrDuplicateResolvedDevice` で fail-closed 拒否し、重複が無ければ `node.UnitContainerSpec.CDIDevices` へ設定する。
- **番兵エラー（`core/work`、11 番兵）**：`ErrInvalidDeviceSpec`・`ErrUnallocatedDeviceRequest`・`ErrOrphanDeviceAllocation`・`ErrDeviceAllocationNodeMismatch`・`ErrStaleDeviceAllocation`・`ErrDeviceAllocationCountMismatch`・`ErrExclusiveDeviceConflict`・`ErrUnknownDeviceID`・`ErrDeviceClassMismatch`・`ErrDuplicateResolvedDevice`・`ErrInvalidCatalogEntry` を定義し、いずれも `errors.Is` で機械判別可能にする。
- **[[0089]] のノード側 CDI 設定・事前解決との合成**：
  - `ToNodeUnitWithDevices` が出力する `node.UnitSpec` は [[0089]] と同一の `UnitContainerSpec.CDIDevices` を持ち、下流の `core/node/containerd`（`core/node/containerd/adapter.go:107-115,157-159,309-312,326-342,353-355`）は無変更で動作する。単独 `cmd/lk-node -config` 実行時の直接 `unit.containers.<c>.cdiDevices` 指定（[[0089]]）は維持し、クラスタ `unit` 変換経路では `deviceCatalog` 経由のみを許す。

### 8. デバイスインベントリ記録と照合意味論の先送り境界

次の 4 領域は **G1 フルスケジューラおよびノードインベントリ ADR（[[0078]]・[[0090]]）へ明示的に送る**。本 ADR では実装もスキーマ確定も行わない。

1. **クラスタ側ノードデバイスインベントリ記録**：`/sys/node-health/<node>`（[[0092]]、`MaxDevicesBytes = 31720`）には載せず、静的属性インベントリを動的障害遷移の CAS 競合から分離する専用キーファミリー（例：`/sys/node-devices/<node>`）をスケジューラ／インベントリ ADR で定める。
2. **「デバイスが要求に一致する」の厳密な照合意味論**：`attributes` の 6 型述語評価（連続型の等値排他区間が充足不能となる扱いを含む）、`profile`/`slice` 分割の実現可否、`timeSliced`（ノード全体の共有者数上限 `maxClients` の計上を含む）と `fractional` の残余容量計算、およびノード局所 `deviceTopology`（`.numa`/`.pcie-root`/`.interconnect`）の充足判定。
3. **スケジューラソルバ・Gang 配置・クラスタ階層トポロジ・モデル検査**：複数 `unit` にまたがる Gang / `PlacementGroup` 配置と [[0091]] `topology` 階層結合（[[0078]] 決定 1・2）、プリエンプション、公平キューイング、および [[0090]] に基づく Quint（Apalache / TLC）モデル検査。
4. **[[0092]] 健全性シグナルの配置適格性への接続**：インベントリ記録内の内部 CDI キーと `/sys/node-health/<node>` の `devices` マップ（CDI 完全修飾名キー）を照合して `.degraded` / `.failed` デバイスを配置候補から除外する規則。

**本 ADR がスケジューラ ADR へ残す契約インターフェース**：スケジューラは本 ADR が定めた `unit/spec/devices`・`unit/spec/deviceTopology` を入力として読み、配置コントローラと同一の `ActorID`（`controller:unit-placement`、または [[0094]] `ApplyExact` 実現後の所有権契約）で `PlacementUnitScope()` の下に `unit/spec/placement/devices/<req>/{forNode,forRequest,ids}`（`forRequest` は割当時点の `spec/devices/<req>` の複製、`ids` は `count` 個の一意な抽象 RFC 1123 ID）および（`spec/deviceTopology` 存在時に）`unit/spec/placement/forTopology`（割当時点の `spec/deviceTopology` の複製）を書き込む。ノード上の将来のインベントリ発行器は、本 ADR の `deviceCatalog` と同一の抽象識別子・`class`・CDI 名対応を共有する。

### 9. `core/k8smap` の扱い

- **`FromKRM`（KRM → LKAL）**：
  - Kubernetes DRA の Pod 水準 `spec.resourceClaims` は既存の `decodeKrmUnitTemplate` 許可欄表（`core/k8smap/codec_krm.go:597-603`）に含めず、コンテナ水準の `spec.containers[].resources` も既存の `decodeKrmContainer` 許可欄表（`core/k8smap/codec_krm.go:811`）に含めない。現行どおり `ModeStrict` では `ErrUnsupportedFeature`、`ModeOracleProject` では `DroppedFields` に記録する（[[0040]]・[[0047]]）。
- **`ToKRM`（LKAL → KRM）**：
  - `core/k8smap/codec_envelope.go`（`decodeCompletedWorkloadSpec`・`decodeCompletedUnitSpec`・`extractCompletedUnitTemplate`、`:211-335`）において、スキーマ検証を通過した `unit` が `spec/devices`・`spec/deviceTopology`・`spec/placement/devices`・`spec/placement/forTopology` のいずれかを持つ場合、または `workload` が `spec/template/devices`・`spec/template/deviceTopology` のいずれかを持つ場合、該当パスを明示して **`ErrUnsupportedFeature`** で拒否する。
  - とくに **`spec/devices` が不在で `spec/placement/devices` または `spec/placement/forTopology` だけが存在する `unit`** についても、`decodeCompletedUnitSpec`（`:284-292`）が黙って落とさず `ErrUnsupportedFeature`（`Path: "spec/placement/devices"` または `"spec/placement/forTopology"`）を返すことを必須とする。スキーマ違反がある場合は既存順序どおり `ErrMalformed` を優先する（[[0047]]）。

### 10. 形式仕様（Lean 4 モデル）の最小健全変更とオラクル（DRT・`nodesim`・実 containerd）

- **変更が必要な Lean 4 モデル（最小健全変更。いずれも `spec/Nayutar/Statements.lean` の推移 import 閉包に属する [[0042]] のユーザー所有保護対象であり、ユーザーレビューを経て変更する）**：
  1. **`spec/Nayutar/Esr.lean`**（`spec/Nayutar/Statements/Esr.lean:1` が import）：
     - `workloadControllerScope`（定義 `spec/Nayutar/Esr.lean:408`、`ownershipScopes` 規則 `:424-436`［現行 9 規則は `:426-434`］）へ `Subtree ["spec", "devices"]` と `Subtree ["spec", "deviceTopology"]` を追加し 11 規則化する。
     - `UnitTemplate`（`:496-504`）と `UnitSpec`（`:520-`）には `devices`・`deviceTopology` を **不透明な葉（opaque leaves：同値比較・非空判定・`hasRetiredUnitOwnedFields`［`:788-794`］のみ）** として追加する。
     - `Placement`（`:474-477`）に `devices`（各割当の `forNode`・不透明な葉としての `forRequest`・`ids`）と `forTopology`（不透明な葉）を追加し、`reconcilePlacement` は決定 6 に従い未配置デバイス付きユニットの非配置、健全ノード上の配置に対する最新性判定（欠落・`forNode` 不一致・`forRequest` 不一致・`forTopology` 不一致での全解除）、および孤立割当の部分 `Prune` 削除を同期する。
     - **保証範囲の明示**：[[0053]]〜[[0057]]・[[0062]]〜[[0067]] の ESR 保護定理群（19 定理）は、デバイス要求付きユニットの配置可能性（feasibility）やスケジューラによるデバイス割当生成については **何も語らない**（決定 6 の暫定規則のもとでの収束のみを扱う）。`Statements/Esr.lean` の主張自体は変更せず、`Proofs/Esr.lean` を追従させて `(cd spec && lake comparator)` を通す。
  2. **`spec/Nayutar/K8sMap.lean`**（`spec/Nayutar/Statements/K8sMap.lean:1` が import）：
     - `unitTemplateSchemaOk`（`:1000-1003`）・`specSchemaStructOk` `.unit` の `fieldsKeysAllowed`（`:1078-1079`）・`placementSchemaOk`（`:1033-1039`）の許可キー集合を更新し（`devices`・`deviceTopology`・`placement/devices`［`forGeneration` を `forRequest` へ置換］・`placement/forTopology`）、`extractCompletedUnitTemplate`（`:1453`）・`decodeCompletedWorkloadSpec`（`:1538`）・`decodeCompletedUnitSpec`（`:1548`）でこれらの存在を `unsupportedFeature` に分類する。
     - **デバイススキーマの全規則を Lean へ複製しない**。`k8smap` DRT 生成器はスキーマ妥当なデバイス部分木だけを生成することで Go（`compiledUnitSchema`/`compiledWorkloadSchema`）と Lean の照合ドメインを一致させる。`Proofs/K8sMap.lean` で `Statements/K8sMap.lean` の 4 定理を再証明する。
  - **変更不要な Lean モデル**：`spec/Nayutar/Node.lean`（`core/node/lifecycle` 純粋状態機械）はライフサイクル状態と厳密 LIFO 解放のみをモデル化し、CDI 解決はその外殻で行うため変更しない。
- **差分ランダム試験（`core/drt` / `nayutar-drt`）と Go・Lean 共通見落とし対策**：
  - **`esr` スイート**（`core/drt/esr_drt_test.go`・`spec/Nayutar/Drt/Esr.lean`）：11 規則 `WorkloadUnitScope` の `InScope` / `ScopesDisjoint`、不透明デバイス欄の追加／変更／退役検出（`hasRetiredUnitOwnedFields`）、デバイス付き `unit` の非配置（`Scheduled=false` / `"DeviceSchedulingUnsupported"`）、および完全・欠落・失効（`forRequest` 不一致）・孤立・トポロジ不一致（`forTopology` 欠落／不一致／過剰）の割当に対する `ReconcilePlacement` と rank を照合する。
  - **`k8smap` スイート**（`core/drt/k8smap_drt_test.go`・`spec/Nayutar/Drt/K8sMap.lean`）：`FromKRM` の `spec.resourceClaims`・`containers[].resources`（`ModeStrict` 拒否・`ModeOracleProject` `DroppedFields` 記録）および `ToKRM` のスキーマ妥当デバイス欄付き `unit`/`workload`（`spec/devices` 不在＋`spec/placement/devices` または `spec/placement/forTopology` 存在を含む）が `ErrUnsupportedFeature` となる対照ケースを追加する。
  - **Go と Lean が同じ見落としを共有する DRT 盲点の明示と対策**：DRT は Go と Lean の**差**しか検出できない。たとえば `k8smap` で Go `decodeCompletedUnitSpec` と Lean `decodeCompletedUnitSpec` の双方が「`spec/devices` 不在かつ `spec/placement/devices` 存在」に対する `unsupportedFeature` 検査を同時に抜かした場合、両者が同じ誤った Pod KRM を返して `nayutar-drt k8smap` は素通りする（`esr` でも Go・Lean 双方が `ReconcilePlacement` のデバイス未対応・失効・孤立ガードを同時に抜かせば同様に素通りする）。したがって、これらの境界は DRT に加えて **非差分の直接オラクル単体試験**（期待エラー・期待条件の直接表明）と **片側変異対照** で二重に守る（決定 12）。
- **ノード側写像の 3 層検証**：
  1. **単体・書き込み経路試験（`core/work`・`core/node`・`core/resource`・`core/wire`）**：スキーマ全規則、アドミッション Go 規則の `Objects` / `core/wire` 書き込み経路通し試験、`DecodePlacement`/`EncodePlacement`/`DeviceAllocationState`、`ToNodeUnitWithDevices` 全 11 番兵エラー・キー順非依存比較・ストア往復試験（`workload` 作成→`unit-placement` 配置適用→橋渡し受理）・決定論的順序、`deviceCatalog` の `cdiName` パターンおよび `unique-by = ["cdiName"]`。
  2. **決定論的シミュレーション（`core/node/nodesim`）**：`ToNodeUnitWithDevices` が生成した複数コンテナ `node.UnitSpec`（解決済み `CDIDevices` 付き）を `nodesim.World` へ投入し、期待 `CDIDevices` 到達と `FailCreateContainerIndex` 時の逆順ロールバック・リーク 0・`TraceHash` 一致を検証する。
  3. **実 containerd Linux 結合試験（`core/node/containerd_linux_test.go`、`//go:build linux && containerd`）**：既存の `TestContainerdUnresolvedCDIDeviceLeavesNothingBehind`（`:904-1000`）を拡張し、`unit` LKAL 文書（`spec/devices`＋事前記述 `spec/placement/devices`［`forNode`・`forRequest`・`ids`］）→ `ToNodeUnitWithDevices`＋`deviceCatalog` → `Adapter.CreateContainer` の一気通貫で、未解決 CDI の残骸 0 と解決済み CDI の OCI 環境変数注入を実デーモン上で確認する。

### 11. LKAL 0.3 の表現境界と初期草稿の LKAL 提案の撤回

- **本設計は LKAL `v0.3.0`（スキーマ言語 `"0.3"`）のみで完結し、LKAL 側への言語変更提案は 0 件とする。**
- 初期草稿で検討した 2 件の LKAL 提案はいずれも撤回する：
  1. **旧提案 1（マップキー `key-ref` / `from-keys`）の撤回**：`spec/placement/devices` キーから `spec/devices` へのスキーマ `key-ref` は、親 `workload` コントローラがデバイス要求を削除する正当な書き込みを `L512` で永久封鎖する（決定 6）。これはスキーマの不足ではなく、`WorkloadUnitScope()` と `PlacementUnitScope()` という非交所有者間の整合規則である。
  2. **旧提案 2（厳密増加制約 `strictly-increasing`）の撤回**：離散整数 `.int` からは排他境界を削除し、連続量（`.bytes`・`.bandwidth`・`.decimal`）の空区間（`minExclusive == max` 等）は不正データ（スキーマ違反）ではなく充足不能な要求として扱う（決定 3）。
- 残余の規則の最終分類を次に整理する：

| 規則 | 最終分類 | 実装場所 |
| --- | --- | --- |
| 排他ファンイン禁止・未参照要求禁止・`(slice, fractional)` 禁止・`profile`/`slice` 排他・コンテナ／要求 `key-ref`・CDI 名漏洩禁止・`cdiName` 文法と重複禁止 | **LKAL 0.3 スキーマ原生** | `unit.schema.lkal`・`workload.schema.lkal`・`node.schema.lkal`（`L501`/`L502`/`L503`/`L504`/`L505`/`L509`/`L511`/`L512`） |
| `len(timeSliced.containers) <= maxClients`・`forNode == placement.node` | **Go アドミッション意味規則** | `core/resource.Config` の `SpecValidator` フック（`Objects` / `core/wire` 書き込み経路） |
| 割当網羅性・孤立割当・`nodeName`／`forRequest`／`forTopology` 照合・`len(ids) == count`・排他抽象 ID 衝突・カタログ照合・コンテナ内 CDI 重複 | **Go ノード橋渡し意味規則** | `core/work.ToNodeUnitWithDevices`（11 番兵エラー、fail-closed） |
| 連続量空区間・属性述語照合・`maxClients` ノード全体共有者数・`deviceTopology` 充足・`PlacementGroup` 階層結合 | **スケジューラ照合意味論** | 後続 G1 スケジューラ ADR（[[0078]]・[[0090]]） |

### 12. 検証ゲートと未検証境界

実装時に各決定を通過させる具体ゲート（変異対照を含む）を次に固定する。

- **スキーマ規則の対照文書群（実測済み）**：対象スキーマ（`core/work/unit.schema.lkal`・`core/work/workload.schema.lkal`・`core/node/node.schema.lkal`）は LKAL `v0.3.0` でのコンパイル成功をリードが実測済みである。対照文書 16 件（正当 2 件 `ok-unit.lkal`・`ok-node.lkal`、違反 14 件 `bad-unbound-request.lkal`・`bad-two-sharing.lkal`・`bad-two-partition.lkal`・`bad-slice-fractional.lkal`・`bad-keyref-container.lkal`・`bad-keyref-shared-containers.lkal`・`bad-keyref-topology.lkal`・`bad-cdi-leak-alloc.lkal`・`bad-compute-int-literal.lkal`・`bad-compute-zero-decimal.lkal`・`bad-attr-inverted-bounds.lkal`・`bad-attr-int-excl-disallowed.lkal`・`bad-node-cdi-pattern.lkal`・`bad-node-cdi-dup.lkal`）についても、リードが LKAL `v0.3.0` の `lkal check --schema` で（草稿スキーマに続いてマージ済みリポジトリスキーマ `core/work/unit.schema.lkal`・`core/node/node.schema.lkal` に対して）実測し、正当 2 件が通過し違反 14 件がすべて期待コードで拒否されることを確認した。実測上の差異は 1 点のみで、未結合要求（`bad-unbound-request.lkal`）は `spec/devices/gpu-a` ではなく `at-least-one` 群の先頭メンバである `spec/devices/gpu-a/container` に `L502` を報告する。

| 対象決定 | 検証ゲート（具体試験） | 変異対照（壊すと必ず落ちることの確認） |
| --- | --- | --- |
| 2・3・5・6・7（スキーマ） | 上記 3 改訂スキーマ＋16 対照文書への `lkal schema check` / `lkal check --schema` 実測、`core/work` の `CompileKindSchema`＋`UnitTemplateSchema()` 単体試験（`L501`/`L502`/`L503`/`L504`/`L505`/`L509`/`L511`/`L512` 全コードと CDI 漏洩拒否） | `ids` の `pattern` 緩和で `"nvidia.com/gpu=0"` が通る変異、`at-most-one "slice-fractional"` 削除で併用が通る変異、`key-ref` 削除で未定義参照が通る変異で試験失敗を確認 |
| 1（所有権・退役・[[0094]] 前制約） | `WorkloadUnitScope()` 11 規則・`ScopesDisjoint`・`InScope` 試験、`hasRetiredUnitOwnedFields`（`core/controller/workload.go:241-257`）が `devices`・`deviceTopology`・要求内任意欄の退役を検出する試験、および **[[0094]] 実現前の期待 fail-closed 試験**（参照中要求／コンテナの改名・削除で `Prune` 先行 → `L512` 停止を確認） | `WorkloadUnitScope` から `spec/devices` または `spec/deviceTopology` を外す変異、`hasRetiredUnitOwnedFields` からデバイス退役検査を外す変異で試験失敗を確認 |
| 4（Go アドミッション書き込み経路） | `len(timeSliced.containers) <= maxClients` と `forNode == placement.node` の双方を、単体関数だけでなく **`Objects`（`Create`/`Update`/`Patch`/`Apply`/`Prune`）および `core/wire` HTTP/2 ハンドラ経由**で検証（拒否時 HTTP 422 `KindUnprocessable` / `envelope.ErrMalformed`、正当な親 `workload` 書き込みが `spec/placement/devices` により阻害されないことも確認） | `Objects` 書き込み経路から `SpecValidator` 呼び出しを外す変異で `Objects` / `core/wire` 試験が失敗することを確認 |
| 6（配置ライフサイクル・`DecodePlacement`・単一書き手） | `work.DecodePlacement`/`EncodePlacement` の `devices`（`forNode`/`forRequest`/`ids`）と `forTopology` 往復・キー順非依存 `Equal` 試験、`work.DeviceAllocationState` 全分岐試験、`ReconcilePlacement` の非空 `spec/devices` 非配置・健全ノード上での失効全解除／孤立割当部分 `Prune`・退避時全解除の直接オラクル試験、および単一書き手実測プローブ（`TestQ2PlacementDeletion` 6 サブテスト） | `ReconcilePlacement` のデバイス未対応／失効／孤立ガードを外す変異で直接オラクル試験と `nayutar-drt esr` の双方が失敗することを確認 |
| 7（ノード写像・カタログ） | `core/node/config_test.go`（`deviceCatalog`・`cdiName` パターンと `IsQualifiedCDIDevice` 一致・`unique-by = ["cdiName"]`・1 文字 vendor/class 回帰）、`ToNodeUnitWithDevices` の **ノード不一致（`ErrDeviceAllocationNodeMismatch`）・失効割当（`ErrStaleDeviceAllocation`：`forRequest` の `count`/`class`/`attributes` 変更、`forTopology` 欠落／相違／過剰付着）・キー順非依存受理・排他抽象 ID 衝突（`ErrExclusiveDeviceConflict`）・孤立割当（`ErrOrphanDeviceAllocation`）** を含む全 11 番兵・順序決定論・`core/resource` ストア往復試験、`core/node/nodesim` ロールバック試験、実機 `core/node/containerd_linux_test.go`（`-tags containerd`）一気通貫 CDI 注入・未解決残骸 0 試験 | ノード照合省略・`forRequest` 照合省略・`forTopology` 照合省略・排他 ID 衝突検査省略・クラス照合省略・`count` 照合省略・`BuildSpecOpts` 最後尾順序崩しの各変異で試験失敗を確認 |
| 9（`core/k8smap`・共通見落とし対策） | `core/k8smap` 直接オラクル単体試験（**`spec/devices` 不在＋`spec/placement/devices` 存在の `unit` が黙って落とされず `ErrUnsupportedFeature` になる試験** を必須含む）＋`nayutar-drt k8smap`（`FromKRM` `resourceClaims`/`resources`、`ToKRM` 全デバイス欄） | `ToKRM` の `spec/placement/devices` 拒否分岐を外す片側変異で直接オラクル試験と `nayutar-drt k8smap` の双方が失敗することを確認 |
| 10（形式仕様・DRT） | `(cd spec && lake build)`・`check-protected-theorems`・`(cd spec && lake comparator)`・`go test -tags drt ./core/drt`（`esr`・`k8smap`・`node`） | `Esr.lean` の `workloadControllerScope` と Go 側 11 規則を 1 規則ずらした変異で `nayutar-drt esr` が失敗することを確認 |

- **G1 フルスケジューラ実装および [[0094]] 実現まで検証できない範囲（未検証境界の明示）**：
  1. [[0094]]（`Objects.ApplyExact`）実現前の、参照中デバイス要求または参照中コンテナの改名・削除に伴う `workload` コントローラの自動収束（実現前は `L512` fail-closed 停止が既知制約）。
  2. G1 スケジューラ ADR（[[0078]]・[[0090]]）実装前の、実スケジューラによるデバイス付き `unit` の自動配置（それまでは `spec/placement/devices` を直接書く単体試験・`nodesim`・実 containerd 試験でのみ動作）。
  3. `/sys/node-devices/<node>` に対する属性述語・分割・共有（ノード全体 `maxClients` を含む）・ノード局所トポロジ結合の自動照合とソルバ動作、および `PlacementGroup` のクラスタ階層トポロジ結合・Quint モデル検査（[[0090]]）。
  4. [[0092]] の `/sys/node-health/<node>` デバイス／リンク異常を配置候補除外へ反映する閉ループ、およびホスト CDI スペック JSON／ハードウェアプローブからの自動インベントリ発行。

## 根拠（調査結果・出典）

### 内部不変条件と現行コードの照合結果

- **[[0078]] 決定 1・2・3**：Gang / `PlacementGroup` と階層トポロジ結合（決定 1・2）をスケジューラ核に置き、構造化デバイス要求を LKAL スキーマ原生・式言語ゼロで表現して配置後に CDI へ写像する（決定 3）。
- **[[0089]] 決定 2・4・5**：対等な複数コンテナ集合 `spec/containers`、クラスタ API に物理 CDI 名を置かない境界、およびノード側 `cdi.specDirs`・`precheckCDIDevices`（`core/node/containerd/adapter.go:326-355`）・`BuildSpecOpts` 最後尾注入（`adapter.go:309-312`）・ローカル CDI 文法検証 `isQualifiedCDIDevice`（`core/node/config.go:357-399`、`isValidCDIVendorOrClass` `:369-383`・`isValidCDIDeviceName` `:385-399`）。
- **[[0030]]・[[0037]]・[[0051]]・[[0054]]・[[0094]]**：
  - `WorkloadUnitScope()`（`core/work/schemas.go:151-161`、`core/controller/scope.go:571`）と `PlacementUnitScope()`（`core/work/schemas.go:162`）の非交分離、`K102`、`ScopesDisjoint`。
  - `ReconcileWorkload`（`core/controller/workload.go:97-99`）が `hasRetiredUnitOwnedFields`（`:241-257`）真のとき `ActionPrune` を先に発行すること、`TemplateEquivalent`（`:190-213`）、および `Objects` 全書き込み入口が `ks.validateSpec`（`core/resource/objects.go:581,756,921,1263,1359`）で `spec` 全体を検証すること。
  - `core/resource.Config`（`core/resource/objects.go:51-59`）にセマンティック検証フックが存在しないこと。
  - `ReconcilePlacement`（`core/controller/placement.go:39-98`）が再配置時に `{node, epoch}` のみを `ActionApply` すること（`:64-76`）、`status/condition/Scheduled`・`status/condition/Evicted`（`core/work/schemas.go:41-42`）を `ActionPatchStatus`（`core/controller/placement.go:106-128`）で書くこと。
  - `work.DecodePlacement`（`core/work/schemas.go:808-841`）が現行 `"node"` と `"epoch"` 以外を `:831` で `work: unknown placement field %q` として拒否すること。
- **[[0091]]**：`liveness.SameDomainAtDepth(a, b, depth)`（`core/liveness/record.go:124-126`）は `a == b` のとき `1 <= depth <= len(a)` で恒真であり、単一ノード配置の `unit` 内デバイス制約には `.cluster-depth` が不適であること。
- **[[0092]]**：`/sys/node-health/<node>` のデバイス健全性領域予算 `MaxDevicesBytes = 31720`（`core/nodehealth/record.go:39`）により、静的デバイスインベントリは別キーファミリーへ分離すべきこと。
- **[[0040]]・[[0047]]**：`core/k8smap/codec_krm.go:597-603`（PodSpec 許可欄：`resourceClaims` 除外）、`core/k8smap/codec_krm.go:811`（コンテナ許可欄：`resources` 除外）、`core/k8smap/codec_envelope.go:211-335`（`ToKRM` の検査順序と `:284-292` の `placement` 復号）。
- **[[0042]]**：`spec/Nayutar/Esr.lean`（`workloadControllerScope` 定義 `:408`、`ownershipScopes` 規則 `:424-436`［現行 9 規則 `:426-434`］、`Placement` `:474-477`、`UnitTemplate` `:496-504`、`hasRetiredUnitOwnedFields` `:788-794`、`placementSpecRank` `:1585`）および `spec/Nayutar/K8sMap.lean`（`unitTemplateSchemaOk` `:1000-1003`、`placementSchemaOk` `:1033-1039`、`specSchemaStructOk` `.unit` の `fieldsKeysAllowed` `:1078-1079`、`extractCompletedUnitTemplate` `:1453`、`decodeCompletedWorkloadSpec` `:1538`、`decodeCompletedUnitSpec` `:1548`）がいずれも `Statements.lean` の推移 import 閉包に属するユーザー所有保護対象であること。

### LKAL 0.3 一次仕様と実測状況

- **LKAL ADR 0015**（ローカル clone `/home/koko/Documents/dev/LKAL/docs/ADR/0015-define-schema-language-0-3-with-quantity-bounds-exclusive-bounds-record-variants-field-group-constraints-and-key-references.md`、タグ `v0.3.0`）：決定 4（弁別子 `required = true`・`default` 不可）、決定 6（`key-ref` は `variant` 内へ入れない）、決定 9（後方互換規則）。
- **割当拘束と単一書き手境界の実測結果（決定 6）**：
  - `meta/generation` 拘束（旧 `forGeneration`）の破綻実測：割当書き込み自体が `spec` 書き込みとして `meta/generation` を `1 → 2` へ進めるため、読み取り時の世代を刻むと橋渡しが `"forGeneration 1 does not match unit generation 2"` で常に拒否することを確認した。
  - 単一書き手境界の実測（`q2_probe_test.go`、`TestQ2PlacementDeletion` 全 6 サブテスト通過）：別アクタ（`controller:scheduler`、同一 `PlacementUnitScope()`）書き込みに対する配置コントローラ（`controller:unit-placement`）の削除試行は `DifferentActor_EmptyPrune_IsSilentNoOp`・`DifferentActor_PartialPrune_IsSilentNoOp`（いずれも静かな no-op）・`DifferentActor_MixedOwnership_EmptyPrune_FailsL502`（`L502`）・`DifferentActor_PatchAndUpdate_FailK201`（`K201`）となり、同一アクタ書き込みに対してのみ `SameActor_EmptyPrune_DeletesWholePlacement`・`SameActor_PartialPrune_DeletesOnlyOrphan` が成立することを確認した。
- **スキーマのコンパイル・対照文書群の実測済み**：
  - 対象スキーマ 3 件（`core/work/unit.schema.lkal`・`core/work/workload.schema.lkal`・`core/node/node.schema.lkal`）は LKAL `v0.3.0` でコンパイル成功することをリードが実測済みである。
  - 決定 12 に列挙した 16 件の対照文書（`ok-unit.lkal`・`ok-node.lkal`・`bad-*.lkal` 14 件）は、草稿スキーマおよびマージ済みリポジトリスキーマ（`core/work/unit.schema.lkal`・`core/node/node.schema.lkal`）に対してリードが LKAL `v0.3.0` の `lkal check --schema` で実測済みであり、正当 2 件の通過と違反 14 件の期待コード（`L501`/`L502`/`L503`/`L504`/`L505`/`L509`/`L511`/`L512`）拒否を確認した（未結合要求 `bad-unbound-request.lkal` の `L502` 報告パスは `spec/devices/gpu-a` ではなく `at-least-one` 群先頭メンバの `spec/devices/gpu-a/container`）。

### 先行仕様との比較参照（調査メモからの引用）

以下の Kubernetes DRA および CDI の事実は、代替案と境界整理のための比較参照であり、設計採用の根拠は上記内部不変条件と実測にある。調査メモ（`device-request-options.md` §4）に記録された検索結果（いずれも検索 API のリダイレクト URL 経由であり原典ページを直接取得していない）のみに基づく。

- **Kubernetes DRA（`resource.k8s.io/v1`）**：`DeviceClass`・`ResourceClaim`・`ResourceClaimTemplate`・ドライバ発行 `ResourceSlice` と Structured Parameters＋CEL セレクタで構成される。機能ゲートは検索結果上 `DynamicResourceAllocation` が GA（v1.34 GA / v1.35 locked-on の記述揺れあり）、`DRAPartitionableDevices` と `DRAConsumableCapacity` が v1.36 で Beta default-on、トポロジ結合は `ResourceClaim` の `constraints[].matchAttribute`（v1.36 `DRAListTypeAttributes`）を用いる（出典：調査メモ §4）。
- **CNCF CDI**：`cncf-tags/container-device-interface` `SPEC.md` が完全修飾名 `<vendor>/<class>=<name>` を定める（Nayutar の実装では `go.mod` の `tags.cncf.io/container-device-interface` および [[0089]] で確認済み）。

## 検討した代替案

- **決定 1：コンテナ内インラインにデバイス要求を置く案**：複数コンテナ間の同一デバイス共有（`timeSliced`/`fractional`）と複数コンテナにまたがるデバイス間トポロジ結合を表現できず、`spec/placement/devices` のキー構造とも噛み合わない。採らない。
- **決定 2：`container-spec/devices`＋`partition`/`sharing` 2 軸 `variant` 案**：`variant` 形状では排他ファンイン・未参照要求・`(slice, fractional)` の 3 規則がスキーマから漏れ Go 側検証へ押し出される（`variant` 内で `(slice, fractional)` を禁じようとすると 3 重複記述になり、しかも LKAL ADR 0015 決定 6 により `key-ref` は `variant` 内へ入れない）。存在ベース平坦形状なら 3 規則すべてを LKAL 0.3 原生（`L502`/`L511`/`L512`）で強制でき、全体占有・排他の正準表記も一意になる。採らない。
- **決定 2：全コンテナが全デバイスを継承する案**：不要なコンテナへまでアクセラレータを渡すため最小権限に反する。採らない。
- **決定 3：`class` に CDI の `<vendor>/<class>` を直接使う案**：ベンダー文字列がクラスタ API へ漏れ、[[0089]] 決定 5 に反する。採らない。
- **決定 3：`.int` に排他境界を残し LKAL へ `strictly-increasing` を提案する案**：離散整数に排他境界は冗長であり、空区間は不正書式ではなく充足不能な要求であるため、スキーマ言語の拡張理由にならない。採らない。
- **決定 5：`unit` の `deviceTopology` に `.cluster-depth` を含める案**：単一 `unit` は 1 ノードに配置されるため `SameDomainAtDepth(a, a, d)` が常に真になり、`.distinct` が充足不能のままスキーマを通る。クラスタ階層結合は複数 `unit` を扱う `PlacementGroup` ADR（[[0078]] 決定 1・2）に置く。採らない。
- **決定 6：`meta/generation`（`forGeneration`）またはハッシュダイジェストで割当を拘束する案**：割当書き込み自体が `meta/generation` を進めるため `forGeneration` は実測で常に自己矛盾して拒否され、またデバイスと無関係な `spec` 更新でも割当を失効させる。ハッシュダイジェストは LKAL に正準ダイジェスト関数が無く手書き正準化が禁じられており Lean モデルでも未解釈関数を要する。内容複製（`forRequest`・`forTopology`）＋`lkal.Equal` を採る。採らない。
- **決定 6：`spec/placement/devices` キーから `spec/devices` へのマップキー `key-ref`（`from-keys`）を LKAL へ提案する案**：親 `workload` コントローラは `spec/placement/**` を書けないため、配置済みユニットから要求を削除する書き込みが永久に `L512` で失敗しデッドロックする。非交所有者間の整合規則として配置コントローラ回収＋ノード橋渡し fail-closed で扱う。採らない。
- **決定 6：配置結果を別リソースオブジェクトへ分離する案／`spec/placement` に CDI 名を直接書く案**：別オブジェクト化はユニット削除・再配置時のオブジェクト間競合を生み、CDI 名直接記述は [[0089]] 決定 5 に反する。採らない。
- **決定 7：ノード側の抽象 ID → CDI 写像を `core/node/containerd` の内部へ押し込む案**：`core/work` の `ToNodeUnit` 変換と責務が二重化し、純粋単体試験・`nodesim` から抽象 ID・内容失効・ノード整合の失敗境界を切り離せなくなる。採らない。
- **決定 8：静的デバイスインベントリを `/sys/node-health/<node>` へ相乗りさせる案**：`MaxDevicesBytes = 31720` 予算（`core/nodehealth/record.go:39`）を圧迫し、インベントリ更新と障害遷移・cordon の CAS 競合を招く（[[0092]]）。採らない。
- **決定 9：`core/k8smap` で拡張資源や DRA の一部だけを部分写像する案**：意味を損失なく往復できず [[0040]]・[[0047]] に反する。採らない。
- **決定 10：`K8sMap.lean` や `Esr.lean` にデバイススキーマ詳細や未実装スケジューラソルバを複製する案**：不透明な葉による同値判定・孤立除去で配置コントローラ境界は完結でき、スキーマ全規則の複製は維持費だけが増える。最小健全変更にとどめ、直接オラクル試験で共通見落としを塞ぐ。採らない。

## 影響とトレードオフ

- **得るもの**：
  - [[0078]] 決定 3 の構造化デバイス要求の全語彙（種別・個数・6 型属性制約・分割・共有・ノード局所トポロジ結合）を、**LKAL への言語変更提案ゼロ・式言語ゼロ** の LKAL 0.3 スキーマとして一本化できる。
  - 存在ベース平坦形状により、排他ファンイン・未参照要求・`(slice, fractional)` をすべてスキーマ原生（`L502`/`L511`/`L512`）で閉じ、正準表記の一意性により `TemplateEquivalent` も簡潔に保てる。
  - 物理・ベンダー固有の CDI 名をクラスタ API から構造的に排除しつつ（`L505`）、`forNode`/`forRequest`/`forTopology` 内容拘束＋ノード側 `deviceCatalog`（CDI 正規表現 `L505`・重複禁止 `L509`）＋`ToNodeUnitWithDevices`＋[[0089]] 事前解決の多段 fail-closed で実 containerd 注入まで一気通貫で検証できる。
  - `WorkloadUnitScope()`（11 規則）と `PlacementUnitScope()`（`spec/placement/**`）の非交所有権と `ScopesDisjoint` を維持しつつ、将来の G1 スケジューラ（[[0078]]・[[0090]]）との明確な入出力契約を固定できる。
- **失うもの・引き受けるリスク**：
  - `unit.schema.lkal`・`workload.schema.lkal`・`node.schema.lkal` のスキーマ版が `0.3` へ上がり、[[0095]] の実装完了が前提となる。
  - デバイス要求・参照コンテナの改名や削除の自動収束は [[0094]]（`Objects.ApplyExact`）の実現が前提であり、実現前は `L512` fail-closed 停止となる既知制約を引き受ける。
  - G1 スケジューラ ADR 実装まで、デバイス付き `unit` は `ReconcilePlacement` により未配置（`Scheduled=false` / `"DeviceSchedulingUnsupported"`）となり、直接 `spec/placement/devices` を書き込む試験（単体・`nodesim`・実 containerd）でのみ実行できる。
  - 保護対象 Lean モデル 2 件（`spec/Nayutar/Esr.lean`・`spec/Nayutar/K8sMap.lean`）の最小変更とユーザーレビュー、および対応する `Proofs/`・`Drt/` の追従が必要になる（[[0042]]）。
  - `core/k8smap` はデバイス欄付き `unit` / `workload` を `ErrUnsupportedFeature` で拒否するため、`core/k8sdiff` ではデバイス要求シナリオを直接 KRM 往復させられない。
- **今後の進行と検証ゲート**：
  1. 16 対照文書（`ok-unit.lkal`・`ok-node.lkal`・`bad-*.lkal` 14 件）は、草稿スキーマおよびマージ済みリポジトリスキーマ（`core/work/unit.schema.lkal`・`core/node/node.schema.lkal`）に対してリードが LKAL `v0.3.0` の `lkal check --schema` で実測済みであり、正当 2 件の通過と違反 14 件の期待コード拒否を確認した（未結合要求の `L502` 報告パスは `spec/devices/gpu-a/container`）。
  2. [[0095]]（LKAL `v0.3.0` 導入・`KindSchema` の `0.3` / `variant` 対応）および [[0094]]（`Objects.ApplyExact`）を先行実装する（[[0094]] 完了前でも本 ADR のスキーマ・アドミッション・ノード橋渡し・期待 fail-closed 試験は段階検証可能）。
  3. 本 ADR のスキーマ・`WorkloadUnitScope`・`SpecValidator` 書き込み経路・`DecodePlacement`・`ReconcilePlacement` ガード・`deviceCatalog`・`ToNodeUnitWithDevices`・`core/k8smap`・保護 Lean モデル（ユーザーパッチ）・DRT・`nodesim`・実 containerd 試験を決定 12 の全ゲート（変異対照含む）で通過させる。
  4. 後続のスケジューラ／インベントリ ADR（[[0078]]・[[0090]]・[[0092]]）で `/sys/node-devices/<node>`・照合意味論・`PlacementGroup` 階層結合・ソルバ・健全性連動を実装し、決定 12 の未検証境界を閉じる。

## 関連ADR

- 前提（`depends-on`）：[[0027]]、[[0030]]、[[0037]]、[[0040]]、[[0042]]、[[0047]]、[[0051]]、[[0054]]、[[0078]]、[[0089]]、[[0090]]、[[0091]]、[[0092]]、[[0094]]、[[0095]]。
- 関連参照：[[0001]]（動かさない前提）、[[0002]]（Go＋Lean 4＋モデル検査）、[[0031]]（`core/node`・`cmd/lk-node` 基盤）、[[0038]]（[[0051]] により置換済みの旧コントローラ SDK 契約）、[[0077]]（[[0089]] が読み下げ・実現した CDI 注入方針）。
