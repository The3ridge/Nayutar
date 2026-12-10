---
title: secret と configmap の tmpfs ファイルおよび環境変数への射影、ノード限定読み取り、ならびに NYTRENC1 単一エンベロープ暗号化を定める
status: accepted
date: 2026-12-08
depends-on: ["0001", "0004", "0006", "0007", "0010", "0022", "0023", "0026", "0027", "0029", "0030", "0031", "0037", "0041", "0052", "0089", "0093", "0095", "0097", "0101", "0109", "0112", "0114", "0117", "0120"]
---

# 0118: secret と configmap の tmpfs ファイルおよび環境変数への射影、ノード限定読み取り、ならびに NYTRENC1 単一エンベロープ暗号化を定める

## コンテキスト

`core/work` には [[0037]] で最小の参照先種別 `core/secret`・`core/configmap` と `work.nayutar/unit` の `spec/refs` が定義済みであるが、現行の `core/work/bridge.go:60`（`ToNodeUnit`）は `spec/refs` を無視しており、コンテナへのファイル射影・環境変数射影の仕組みが存在しない。また、`core/store`（[[0004]]）と `core/store/watchcache`（[[0007]]・[[0023]]）はオブジェクトを平文の LKAL-JSON バイト列としてそのまま `etcd` に保存しており、`core/secret` や制御面組み込み CA の署名鍵（[[0111]] の `/sys/ca/signers/*`）の保存時暗号化が欠けている。さらに、`lk-node` がどの `secret`/`configmap` を読み取れるかを配置済み `unit` に基づいてサーバ側で制限する境界（[[0112]] のノード制限表）を、射影契約と整合させて固定する必要がある。

Nayutar の既存の不変条件と制約は次のとおりである。

- **書き込み時 `Ref` 検査と逆参照索引（[[0010]]・[[0026]]・[[0027]]）**：`unit.spec.refs` は `targets = [&secret, &configmap]` の `.ref` マップとして既に存在し（`core/work/unit.schema.lkal:451-462`）、同一テナント制約・Cedar `Reference` 認可・存在確認・逆参照索引 `/t/<tenant>/ref/<kind>/<name>/...` の同一 CAS `Txn` 更新、および 32 参照先上限を備える。現行スキーマコンパイラは `variant` 内の `.ref` を `ErrVariantRefNotSupported`（`core/resource/schema.go:19,827`）で拒否する。
- **ワイヤ上限とストア上限の整合（[[0029]]・[[0052]]）**：承認済みの [[0029]] 決定 5 と現行の `core/wire/handler.go:32` は `DefaultMaxBodyBytes int64 = 1 << 20`（1 MiB = 1,048,576 バイト）であり、`etcd` 既定の 1 リクエスト上限（`--max-request-bytes`）は `1,572,864` バイト（1.5 MiB）である。`Objects` の 1 回の書き込み `Txn` は、暗号化後の `o/` 値（`NYTRENC1`）と圧縮トライの `own/` 値（[[0030]]）を同一リクエストで送るため、`DefaultMaxBodyBytes` の 1 MiB 既定値を維持しつつ `core/secret`・`core/configmap` の正準符号化サイズとエントリ数上限を `etcd` 上限の内側に収める必要がある。
- **ストア契約と watch キャッシュの形式仕様（[[0004]]・[[0007]]・[[0023]]）**：`Store` の `Txn` 比較条件 `Cmp` は値のバイト列ではなく `ModRev` のみを比較し、`Get`/`Range`/`Watch` は値の意味を解釈しない不透明な `[]byte` を運ぶ。`spec/Nayutar/Store.lean` と `spec/Nayutar/WatchCache.lean`（4 保護定理）および既存の契約試験・線形化可能性検査・DRT を壊さずに、全制御面で単一の保存時暗号化方式を導入できる層を選ぶ必要がある。
- **制御面プロセス分離とノード実行境界（[[0031]]・[[0089]]・[[0093]]・[[0097]]・[[0109]]・[[0112]]・[[0114]]）**：機密データ（`secret`）はワーカーノードの不揮発ディスクへ書き出さず、`lk-node` のユニット別経路は [[0114]] が所有する `<stateDir>/sandboxes/<SandboxID>/` レイアウト表配下に閉じ込める。`lk-node` には自ノード配置済み `unit` が参照するオブジェクトだけを読み取る最小権限を `lk-gate` 側で強制する。設定宣言はすべて LKAL で書き、YAML は用いない（[[0001]]）。

本 ADR は、`core/secret`・`core/configmap` および `unit` の射影スキーマとサイズ／ワイヤ上限の整合、ユニット単位 `tmpfs` 上のファイル射影と原子的更新、環境変数射影の解決時刻と更新時の挙動、[[0112]] と連携するサーバ側ノード限定読み取り、および `lk-gate` での単一エンベロープ暗号化方式 `NYTRENC1`（`core/secret` と `/sys/ca/signers/*` の双方を統一保護・DEK/KEK・鍵ローテーション・再暗号化・`watchcache`/DRT/契約試験への影響）と検証オラクルを決定する。

## 決定

> 本決定は設計（`proposed`）であり、以下に示すスキーマ・Go 実装・暗号化ラッパ・試験はいずれも未実装である。Lean の保護対象定義および定理主張（`spec/Nayutar/Node.lean`・`spec/Nayutar/Statements/`・`spec/comparator.json`）の変更はユーザーが適用する。

### 1. `core/secret`・`core/configmap` および `work.nayutar/unit` の射影データ形状（LKAL v0.3）

1. **`core/secret`・`core/configmap` の拡張（`max-entries`）、新規 `SpecValidator`、および `DefaultMaxBodyBytes` 1 MiB 維持下での正準符号化サイズ上限**：
   - **`core/wire.DefaultMaxBodyBytes` の 1 MiB 既定値を維持する（[[0029]] 不変）**：承認済みの [[0029]] 決定 5 および `core/wire/handler.go:32` の `DefaultMaxBodyBytes int64 = 1 << 20`（**1,048,576 バイト = 1 MiB**、`http.MaxBytesReader`［`core/wire/handler.go:546`］で超過時 `413 Content Too Large`）は**引き上げない**。[[0109]] の `gate.schema.lkal` における `limits.maxBodyBytes` の既定値も 1 MiB（`1048576`）のまま維持する。
   - **スキーマ拡張（`binaryData` と `max-entries = 256`）**：`core/work/secret.schema.lkal` および `core/work/configmap.schema.lkal` の既存 `spec/data`（UTF-8 文字列マップ、キー文法 `[A-Za-z0-9._-]+` `1..253`、`core/work/secret.schema.lkal:11-19`・`core/work/configmap.schema.lkal:11-19`）に **`min-entries = 1`・`max-entries = 256`** を追加し、同一キー文法・**`min-entries = 1`・`max-entries = 256`** の任意欄 **`spec/binaryData`**（Base64 符号化文字列マップ）を追加する。
   - **新規追加する `SpecValidator`**：現行の `core/work/schemas.go:131-138` では `compiledSecretSchema` と `compiledConfigMapSchema` に `SpecValidator` が未束縛である。`core/work/admission.go` に `ValidateSecretSpec` および `ValidateConfigMapSpec` を新規追加し、`(*KindSchema).WithSpecValidator`（[[0101]]）で不可分に束縛して、全 5 書き込み入口（`Create`・`Update`・`Patch`・`Apply`・`ApplyExact`）で次を一様に強制する。
     - `spec/binaryData` の各値が標準 Base64（パディング付き RFC 4648）として妥当であること。
     - `spec/data` と `spec/binaryData` の間でキーが重複しないこと、および合算エントリ数 `len(data) + len(binaryData) <= 256` であること。
     - **`spec` の正準符号化サイズ上限**：`spec` レコードを空白なし正準 LKAL-JSON（`core/resource/codec.go:43-51` と同一の `lkal.ToJSON`＋`jsontext.Value.Compact()`）へ符号化したバイト長が **`1,032,192` バイト（1,008 KiB = `1008 << 10`）以下**であること（復号後の論理バイト長ではなく正準符号化長で制限することで、増分 `Patch` / `Apply` / `ApplyExact` を含む全入口で `o/` 肥大を遮断する）。
   - **サイズ上限バジェットの算出（`DefaultMaxBodyBytes = 1 MiB` と `etcd` `--max-request-bytes = 1.5 MiB` の両立）**：
     - **HTTP ワイヤ層（1,048,576 B = 1,024 KiB）**：`spec` 正準 LKAL-JSON 上限 `1,008 KiB`（`1,032,192 B`）に対し、封筒 `meta`（`kind`/`name` 最大 253 B/`uid` 36 B/`generation`/`labels`）・`status`・JSON フレーミング用の余白として **16 KiB（`16,384 B`）** を確保する。
     - **実効バイナリデータ容量（約 756 KiB、理論天井 768 KiB 未満）**：RFC 4648 Base64 の 4/3 膨張（`4 × ⌈N / 3⌉`）により、1 MiB ワイヤ上限自体の理論天井は `1,048,576 × 3/4 = 786,432 B`（**768 KiB**）、`spec` 正準符号化上限 `1,032,192 B`（1,008 KiB）の理論天井は `1,032,192 × 3/4 = 774,144 B`（**756 KiB**）となる。単一 1 バイトキー（`{"$lkal":"0.1","binaryData":{"k":""}}` = 37 B）では最大 **`774,114` バイト（約 755.97 KiB ≒ 756 KiB）**、253 バイトキー 1 件では最大 **`773,925` バイト（約 755.79 KiB）** の生バイナリを格納できる（UTF-8 `spec/data` はエスケープ無しで約 1,008 KiB）。
     - **`etcd` 単一 `Txn` 上限（既定 `--max-request-bytes = 1,572,864 B = 1,536 KiB = 1.5 MiB`、`etcd.io` v3.6 設定文書）**：
       - 暗号化後 `o/` 値：平文封筒（最大 `1,024 KiB = 1,048,576 B`）＋ `NYTRENC1` 固定オーバヘッド（`101 + len(kekID)` バイト、`kekID <= 255 B` で最大 **`356 B`**）= 最大 **`1,048,932 B`（約 1,024.35 KiB）**。
       - `own/` 圧縮トライ（`core/resource/ownership/ownership.schema.lkal`）：`max-entries = 256` と合算 256 件上限により、最悪ケース（256 件すべてが 253 B キーかつ相異なる外部アクタ所有で部分木圧縮が効かない場合）でも、トライ節点約 `256 × 318 B ≈ 81.4 KiB`＋アクタ表約 `67 KiB`（最大 256 B URI 想定）= **`< 160 KiB`**（`meta/labels` を加えても `< 192 KiB`；単一作成者の通常時は約 50 B）に有界化される。
       - キー名（`o/`・`own/`・`/sys/tenants/<t>`）・`Cmp`・gRPC/protobuf フレーミング：**`< 4 KiB`**。
       - 合計：**最大約 `1,220 KiB`（約 1.19 MiB）** となり、`etcd` 既定の **`1,572,864 B`（1.5 MiB）** に対し **300 KiB 以上（約 20%）の安全マージン**をもって収まる。`meta/labels` の異常肥大等で下層ストア上限を超過した場合も `store.ErrTooLarge`（未適用保証、[[0052]]）で fail-closed 拒否される。
   - **Kubernetes との意図的乖離（`core/k8sdiff` `DIVERGE-SPEC`、[[0041]]）**：Kubernetes は単一 `Secret` / `ConfigMap` の上限を**復号後データ 1 MiB（1,048,576 バイト）**としているのに対し、Nayutar は [[0029]] の 1 MiB ワイヤ上限を保ちつつ `spec` の**正準符号化サイズ `1,032,192 B`（1,008 KiB、生バイナリ約 756 KiB）**および **`max-entries = 256`** で制限する。この差異を `core/k8sdiff`（[[0041]]）の **`DIVERGE-SPEC`** シナリオとして記録する（例：850 KiB のバイナリ `Secret` は Kubernetes v1.37 で受理され、Nayutar では `Create`/`Update` で `413 Content Too Large`、増分 `Patch`/`Apply` で `ValidateSecretSpec` による `400 Bad Request` となる；700 KiB のバイナリ `Secret` は双方で受理される）。

2. **`work.nayutar/unit`（および `workload` の `def "unit-template"`）の射影宣言**：
   - `unit.schema.lkal`・`workload.schema.lkal`・`node.schema.lkal` のスキーマ版引き上げは [[0120]] に従う。
   - 既存のユニット水準 **`spec/refs`**（`map<alias, Ref(&secret | &configmap)>`、`core/work/unit.schema.lkal:451-462`）を、`unit` が参照する全 `secret`/`configmap` の唯一の参照入口として維持する。これにより [[0026]] の書き込み時検査・Cedar `Reference` 認可・逆参照索引 `ref/`・32 参照先上限、および `WorkloadUnitScope` の既存規則 `Subtree("spec", "refs")`・`Subtree("spec", "containers")`（`core/work/schemas.go:161,170`）を無変更で活かし、複数コンテナや複数キーから同一 `secret` を参照しても参照先計数は 1 件に収まる。
   - 各コンテナの `def "container-spec"` に、環境変数射影 **`envRefs`** とファイル射影 **`projectedMounts`** を追加し、LKAL v0.3 の `key-ref` で `spec/refs` のキーへ結合する。

```lkal
def "env-ref" {
  type = .record
  field "ref" {
    type = .string
    required = true
    min-length = 1
    max-length = 253
    pattern = "[A-Za-z0-9._-]+"
  }
  field "key" {
    type = .string
    required = true
    min-length = 1
    max-length = 253
    pattern = "[A-Za-z0-9._-]+"
  }
  field "optional" {
    type = .bool
    default = false
  }
}

def "projected-item" {
  type = .record
  field "ref" {
    type = .string
    required = true
    min-length = 1
    max-length = 253
    pattern = "[A-Za-z0-9._-]+"
  }
  field "key" {
    type = .string
    required = true
    min-length = 1
    max-length = 253
    pattern = "[A-Za-z0-9._-]+"
  }
  field "path" {
    type = .string
    required = true
    min-length = 1
    max-length = 253
    pattern = "[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)*"
  }
  field "mode" {
    type = .string
    pattern = "0[0-7]{3}"
  }
  field "uid" {
    type = .int
    min = 0
    max = 2147483647
  }
  field "gid" {
    type = .int
    min = 0
    max = 2147483647
  }
}

def "projected-mount" {
  type = .record
  field "destination" {
    type = .string
    required = true
    min-length = 1
  }
  field "defaultMode" {
    type = .string
    default = "0400"
    pattern = "0[0-7]{3}"
  }
  field "uid" {
    type = .int
    min = 0
    max = 2147483647
  }
  field "gid" {
    type = .int
    min = 0
    max = 2147483647
  }
  field "items" {
    type = .map
    required = true
    min-entries = 1
    max-entries = 64
    unique-by = ["path"]
    key {
      min-length = 1
      max-length = 63
      pattern = "[A-Za-z0-9._-]+"
    }
    value { use = &def/projected-item }
  }
}
```

- `def "container-spec"`（および [[0119]] の `def "init-container-spec"`）内の制約とスキーマ別 `key-ref` 配置：
  - `envRefs`：任意 `.map`（`min-entries = 1`、`max-entries = 128`、キーは `[A-Za-z_][A-Za-z0-9_]*`、値 `use = &def/env-ref`）。
  - `projectedMounts`：任意 `.map`（`min-entries = 1`、`max-entries = 32`、`unique-by = ["destination"]`、キー `[A-Za-z0-9._-]+` `1..63`、値 `use = &def/projected-mount`）。
  - `refs` は `root/spec/refs` にあり `def "unit-template"` の外側である（`compileUnitTemplateSubschema`［`core/work/schemas.go:139,175-220`］が `def "unit-template"` を単独コンパイルするため、`def "unit-template"` に `to = "refs"` の `key-ref` を置くと `L606` で `init()` がパニックする）。したがって `key-ref` はすべて各スキーマの **`root/spec`** に配置する：
    - `core/work/unit.schema.lkal`（`root/spec`）：
      - `key-ref "container-env-refs" { from = "containers/*/envRefs/*/ref", to = "refs" }`
      - `key-ref "init-container-env-refs" { from = "initContainers/*/envRefs/*/ref", to = "refs" }`
      - `key-ref "container-projected-refs" { from = "containers/*/projectedMounts/*/items/*/ref", to = "refs" }`
      - `key-ref "init-container-projected-refs" { from = "initContainers/*/projectedMounts/*/items/*/ref", to = "refs" }`
    - `core/work/workload.schema.lkal`（`root/spec`）および `core/work/job.schema.lkal`（`root/spec`、[[0119]]）：
      - `key-ref "container-env-refs" { from = "template/containers/*/envRefs/*/ref", to = "refs" }`
      - `key-ref "init-container-env-refs" { from = "template/initContainers/*/envRefs/*/ref", to = "refs" }`
      - `key-ref "container-projected-refs" { from = "template/containers/*/projectedMounts/*/items/*/ref", to = "refs" }`
      - `key-ref "init-container-projected-refs" { from = "template/initContainers/*/projectedMounts/*/items/*/ref", to = "refs" }`
    - **`core/node/node.schema.lkal` の非保持**：スタンドアロンノード設定 `core/node/node.schema.lkal` の `def "unit"` は `refs` を持たないため、`refs` を指す `key-ref` を一切置かない。
- **パス・キー文法およびモード文法の統一**：
  - `spec/data`・`spec/binaryData` のキー、`env-ref`・`projected-item` の `ref`/`key` はすべて `[A-Za-z0-9._-]+`（`1..253`）に統一する。
  - `projected-item.path` はスキーマ側で `[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)*`（`1..253`、先頭／末尾 `/`・空セグメント `//`・空白・制御文字・NUL・バックスラッシュをスキーマ段で遮断）を強制し、さらに `ValidateUnitSpec`（`core/work/admission.go:31`）と `ValidateWorkloadSpec`（`core/work/admission.go:47`）の拡張で、各セグメントが `"."` または `".."` 始まり（`".."`・`"..data"`・`"..data_tmp"`・`"..<rev>-<seq>"` との衝突防止）であるパスと、同一マウント内で一方が他方のディレクトリ接頭辞になる組み合わせ（例：`a` と `a/b`）を拒否する。
  - `mode` および `defaultMode` はすべて先頭 `0` の 4 桁 8 進文字列 **`0[0-7]{3}`**（setuid/setgid/sticky 不許可、[[0117]] のボリューム `ownership/mode` と同一文法）に統一する。`defaultMode` の既定値は最小権限の `"0400"` とし、グループ読取や公開設定ファイルには明示的に `"0440"`・`"0444"` を指定する。
- `ValidateUnitSpec` / `ValidateWorkloadSpec` / `ValidateJobSpec`（[[0119]]）のその他の追加検証（`containers`・`initContainers` 双方）：
  - 同一コンテナ内で `env`（リテラル環境変数）と `envRefs` に同じ環境変数名を重複宣言することを拒否する（暗黙の上書き優先順位を置かない）。
  - `projectedMounts/*/destination` は正規絶対パスかつ `"/"` 禁止とし、同一コンテナの `mounts`・`volumeMounts`（[[0117]]）・`projectedMounts` 間で重複を拒否する。また `BuildSpecOpts` でこれら 3 種を OCI `Spec.Mounts` へ統合する際は、親マウントが入れ子の射影マウントや `subPath` マウントを覆い隠さないよう、**正準 `destination` のパス深さ昇順、同深さは辞書順昇順**で整列する。

### 2. ユニット単位 `tmpfs` 上のファイル射影と原子的シンボリックリンク切替

- **ユニット単位の `tmpfs` と経路レイアウト（[[0114]] 準拠）**：
  - `lk-node` 設定は既存の `core/node/node.schema.lkal` を拡張して `projected` セクション（`tmpfsSizeLimit` 既定 `16Mi` 等、[[0114]]）を追加する。
  - ユニット単位の `<stateDir>/sandboxes/<SandboxID>/` 経路レイアウト正本表は [[0114]] が所有する。本 ADR はそのうち **`<stateDir>/sandboxes/<SandboxID>/projected/`** を使用し、`projectedMounts` を持つ `unit` ごとに専用の Linux `tmpfs` をマウントする。オプションは `size=16m`（`projected` 設定で上限調整可）・`mode=0755`・`MS_NOSUID | MS_NODEV | MS_NOEXEC`（カーネルが `noswap` を支援する場合は `noswap` を付与）とし、`secret` の平文バイトはワーカーノードの不揮発ストレージへ一切書き出さない。
  - 各コンテナへは対象サブディレクトリ **`<stateDir>/sandboxes/<SandboxID>/projected/<container>/<mount>`** を **読み取り専用 bind マウント**（`MS_BIND | MS_RDONLY | MS_NOSUID | MS_NODEV | MS_NOEXEC`）で `destination` へ注入し、OCI `Spec.Mounts` への統合時は `mounts`・`volumeMounts`・`projectedMounts` を**正準 `destination` パス深さ昇順、同深さは辞書順昇順**で整列する。
- **Kubernetes `AtomicWriter` 方式の原子的更新**：
  - マウントディレクトリ内に世代ディレクトリ `..<rev>-<seq>/` を作成し、その配下に全 `items` のファイルを書き込む。ファイル作成は `os.Root`（`sim.NewRootedDisk`、`core/sim/interfaces.go:251`）境界内で `O_CREAT | O_EXCL | O_NOFOLLOW` により行い、開いたファイル記述子に対して `fchmod`（`item.mode` または `defaultMode`、`0[0-7]{3}`）と `fchown`（`item.uid`/`gid`、未指定時はマウントの `uid`/`gid`、さらに未指定時はコンテナ実行ユーザ［[[0120]]］または root）を適用してから閉じる。
  - 一時シンボリックリンク `..data_tmp -> ..<rev>-<seq>` を作成し、`os.Rename("..data_tmp", "..data")` で原子的切替を行い、ユーザ可視の各 `<path>` シンボリックリンクは `..data/<path>` を指す。切替後に旧世代ディレクトリを削除する。
  - `lk-node` は配置済み `unit` が参照する `secret`/`configmap` を Watch し、リビジョン更新を検知すると同じ原子的切替手順で `tmpfs` 上のファイルを更新する。単一ファイル `subPath` bind マウントを持たないため、更新が黙って反映されない問題は構造的に起きない。
- **統一起動・LIFO 解放・`PhaseBackoff` 順序**：
  - **起動順序**：(1) `PrepareNetns`（`ActionCreateNetns`）→ `AddCNI`（`ActionAddCNI`、`resolv.conf` および活性サブネットリースを含む）→ (2) `StageAndPublishVolumes`（[[0117]]：`NodeStageVolume`＋`NodePublishVolume`＋`scratch`）→ (3) **`PrepareProjections`**（本 ADR：`tmpfs` マウント＋原子的ファイル生成）→ (4) `RunInitContainers` / サイドカー init（[[0119]]）→ (5) `StartAppContainers`（[[0089]]・[[0120]]）→ (6) `StartProbes`（[[0119]]）。
  - **完全ティアダウン順序（厳密な LIFO）**：ユニット停止・ロールバック・`ReconcileUnit`（`core/node/containerd/adapter.go:647`、[[0097]]）において、`StopProbes` → `StopAppContainers`（[[0097]] の追跡 `ActionDeleteTask` 再試行付き）→ `StopSidecarContainers`/`CleanupInitContainers` → **`CleanupProjections`**（本 ADR：`<stateDir>/sandboxes/<SandboxID>/projected/` を `MNT_DETACH` でアンマウントしディレクトリを削除してメモリ上の平文を即座に破棄）→ `UnpublishVolumes`（[[0117]]：`NodeUnpublishVolume`＋`scratch` 破棄；最後のローカル消費者終了時のみ `NodeUnstageVolume`）→ `DelCNI`（`ActionDelCNI`）→ `RemoveNetns`（`ActionRemoveNetns`）を実行する。
  - **`PhaseBackoff` 再起動時の意味論**：`PhaseBackoff` 遷移時にも上記と同一のサンドボックス単位完全 LIFO ティアダウンを実行し、**`CleanupProjections` で `tmpfs` 上の機密平文を必ず破棄する**（次サイクルの `PrepareProjections` で最新スナップショットを再展開する。ノード大域の `NodeStageVolume` のみ [[0117]] に従いステージ済み状態を維持する）。

### 3. 環境変数射影（`envRefs`）の解決時刻・サイズ制限・変更時挙動

- **解決時刻**：`lk-node` はコンテナ作成直前（`ActionCreateContainer` / `BuildSpecOpts`［`core/node/containerd/adapter.go:331`］実行前）に、`lk-gate` から取得済みの最新 `secret`/`configmap` スナップショットから全 `envRefs` を解決し、`ContainerSpec.Env`（`core/node/interfaces.go:123`）へ展開する（`env` と統合後、キー昇順に整列）。
- **欠落時の fail-closed**：参照先オブジェクトが取得不能、または `optional = false` のキーが `spec/data` に存在しない場合（`binaryData` の生バイナリを環境変数へ展開することは NUL バイト混入防止のため拒否し、`envRefs` は UTF-8 `spec/data` のみを対象とする）、コンテナを起動せず `status/condition/Ready = { state = .false, reason = "ProjectionFailed" }` を記録して `sim.Clock`（`core/sim/interfaces.go:19`）駆動の有界バックオフで再試行する。
- **サイズ制限**：1 コンテナあたりの解決済み環境変数総バイト数（`env` + `envRefs` 合計）を **128 KiB** 以下に制限し、Linux の `MAX_ARG_STRLEN` / `ARG_MAX` 超過による起動失敗を事前に防ぐ。
- **更新時の挙動（自動再起動しない）**：稼働中プロセスの `environ` は外部から安全に書き換えられないため、参照先 `secret`/`configmap` が更新されても `envRefs` を理由とした**自動コンテナ再起動は行わない**。更新値は次回のコンテナ再起動またはワークロードのロールアウト時に反映される。無停止ローテーションが必要な認証情報・設定には決定 2 の `projectedMounts` を用いる。

### 4. サーバ側ノード限定読み取り（[[0112]] ノード制限表との連携）

ルート・書き手・Cedar 認可およびノード制限の全体表は [[0112]] が所有する。本 ADR は `core/secret`・`core/configmap` に対する `lk-gate` 側の検査手順と Watch 失効契約を次のとおり定める。

- `lk-node`（SVID `/node/<nodeName>` → `ActorID = node:<nodeName>`、[[0111]]・[[0112]]）は、`GET /sys/nodes/{node}/units?watch=true`（[[0112]]・[[0114]]）を通じて自ノード配置済み `unit` のみを観測する。`core/secret`・`core/configmap` への包括的な読み取りやテナント内一覧取得（`List`）権限は一切付与しない（`List` は無条件に HTTP `403 Forbidden`）。
- `lk-node` による単一オブジェクト `GET` および `name` 指定単一オブジェクト `WATCH`（`/t/<tenant>/o/core/{secret,configmap}/<name>`）に対し、`lk-gate` の認可層（[[0112]]）は次のサーバ側検査を強制する。
  1. [[0026]] が同一 CAS `Txn` で維持する逆参照索引 `/t/<tenant>/ref/{secret,configmap}/<name>/unit.work.nayutar/<unitName>` を走査し、対象オブジェクトを参照している `unit` 集合を取得する。
  2. それらの `unit` のうち、`spec/placement/node == <nodeName>` かつ `spec/refs` に当該オブジェクトを含むものが **少なくとも 1 つ存在する** ときに限り許可する。該当する配置済み `unit` が 0 件（未配置・他ノード配置・退避済み・削除済み）であれば `403 Forbidden` で拒否する。
- **Watch の動的失効**：ノード `<nodeName>` が開いている `secret`/`configmap` の Watch ストリームについて、当該ノード上で参照する最後の `unit` が退避または削除されたとき、`lk-gate` はその Watch ストリームを即座に終了（エラーイベント送出のうえ切断）させ、退避後に後続の機密更新がノードへ配信され続けることを防ぐ。

### 5. `lk-gate` での単一エンベロープ暗号化方式（`NYTRENC1`）と鍵ローテーション

Nayutar 全体で保存時暗号化方式を **`core/store/crypto.EncryptedStore`（`NYTRENC1`）の 1 方式に統一**する。組み込み CA 署名鍵を含むどのコンポーネントも、個別の欄単位暗号化（`encryptedKey` 等）や別個の AAD 方式を持たない。

1. **暗号化レイヤと `Store` / `watchcache` / DRT 境界**：
   - 暗号化・復号は **`lk-gate` 内部のストア境界**（新規追加する `core/store/crypto` の `EncryptedStore`、`core/store.Store` 実装ラッパ）で実行し、下層の `etcdstore`（および `memstore`）の直上に配置する。`Objects` と `watchcache.Manager` は `EncryptedStore` の上に置く。
   - **境界の不変性**：下層 `Store`（`etcd`）には対象キーの**暗号文のみ**が保存される。`Store` インタフェース（[[0004]]）は値の意味を解釈せず、`Txn` の `Cmp` は `ModRev` のみを比較するため、`core/store` の契約、`spec/Nayutar/Store.lean`、`nayutar-drt store`、および `core/store/watchcache`・`spec/Nayutar/WatchCache.lean`（4 保護定理）・`nayutar-drt watchcache` の意味論は一切変わらない。
   - `watchcache` は `lk-gate` プロセス内の信頼境界として復号済みバイト列を保持し、複数 Watch 購読者への再復号コストを省く。`lk-gate` 稼働ホストはコアダンプ無効化・スワップ無効化を運用要件とし、リングバッファから追い出された `core/secret` エントリのバイト列はゼロクリアする。

2. **暗号化対象キー接頭辞**：
   - 全テナントの `core/secret` 本体：`/t/<tenant>/o/core/secret/<name>`（`own/` は葉パスと `ActorID` のみ、`ref/` は空値 `[]byte{}` であるため、機密値を含まないメタデータ索引は暗号化せずそのまま維持する）。
   - 制御面組み込み CA の署名鍵レコード（[[0111]]、`/sys/` ファミリー一覧は [[0109]]）：**`/sys/ca/signers/`** 配下の全キー（`/sys/ca/signers/<id>` の値全体を不透明な `NYTRENC1` ブロブとして暗号化する。別経路 `/sys/ca/keys/` や欄単位 `encryptedKey`＋独自 AAD 方式は廃止・不採用とする）。
   - `core/configmap` は既定では平文保存とするが、`gate.lkal` の接頭辞設定で追加可能とする。

3. **オブジェクト単位 DEK と AES-256-GCM エンベロープ形式（`NYTRENC1`）**：
   - 対象キーへの `OpPut`（`core/store/store.go:63`）ごとに `crypto/rand` から新鮮な **256 ビット（32 バイト）DEK** と **96 ビット（12 バイト）ナンス**を生成し、平文を **AES-256-GCM** で認証暗号化する。
   - DEK 自体は現在のプライマリ **KEK**（256 ビット鍵）と新鮮な 96 ビットランダムナンスによる AES-256-GCM でラップする（`KeyWrapper` インタフェースで抽象化）。
   - **AAD（追加認証データ）によるキー束縛**：DEK ラップと本文暗号化の双方に `aad = "nayutar:enc:v1:" || storeKey || "\x00" || kekID` を渡す。これにより、`etcd` 上でテナント A の暗号文をテナント B のキーや `/sys/ca/signers/` へ差し替えるクロスキー／クロステナント置換攻撃を復号時の認証タグ検証で確実に検知・遮断する。
   - **自己記述バイナリ形式（`NYTRENC1`）**：
     `magic("NYTRENC1", 8B) || version(0x01, 1B) || kekIDLen(u16BE) || kekID || wrappedDEKLen(u16BE) || wrappedDEK(12B nonce + 32B ct + 16B tag) || dataNonce(12B) || dataCiphertext || dataTag(16B)`。
   - **平文ダウングレード拒否（fail-closed）**：暗号化対象接頭辞から読み込んだ値が `NYTRENC1` で始まらない場合、復号は既定で `ErrNotEncrypted` を返して失敗させる（明示的な一方向マイグレーション指定時のみ既存平文読み取りを許可）。

4. **KEK の取得元（当面は LKAL 設定経由のローカル鍵ファイル、将来は KMS プラグイン）**：
   - `lk-gate` の LKAL 設定ファイル（`gate.lkal` の `encryption` ブロック、[[0109]]）に `primaryKekId` と `keyRingFile`（Git 管理外のローカル LKAL 鍵リングファイル、パーミッション `0600` 必須）を指定する。鍵リングには `primary` 1 件と復号専用（`decryptOnly`）の旧 KEK 群を保持する。
   - 起動時 fail-closed 検査：`keyRingFile` 不在、グループ／他者読取権限あり（`mode & 0077 != 0`）、鍵長 ≠ 32 バイト、重複 `kekID`、`primaryKekId` 未登録のいずれでも `lk-gate` を起動させない。
   - **KMS プラグイン拡張境界（Kubernetes KMS v2 との比較）**：`KeyWrapper` インタフェース（`Wrap` / `Unwrap`）により、G2 以降で外部 KMS プラグイン（Unix ソケット gRPC）へ差し替え可能とする。なお Kubernetes KMS v2（KEP-3299）は外部 KMS 呼び出し削減のためにプロセス内 DEK シードと「8 バイト原子的カウンタ＋4 バイト乱数」の 12 バイトナンスを用いる結果、VM スナップショット巻き戻し時のナンス再利用という重大な運用制約を伴う。Nayutar のローカル KEK 期では `OpPut` ごとに `crypto/rand` から独立な 256 ビット DEK と 96 ビットナンスを生成するため、カウンタ状態の巻き戻しによるナンス再利用が構造的に発生しない。

5. **無停止鍵ローテーションと CAS 再暗号化**：
   - **2 段階ローリング切替**：(1) 新 KEK を `decryptOnly` として全 `lk-gate` レプリカへ配布・再読込 → (2) 全レプリカが新 KEK を復号可能になった後に `primaryKekId` を新 KEK へ切替（以後の全書き込みは新 KEK で暗号化）。
   - **オンライン再暗号化**：運用サブコマンド **`lk-gate re-encrypt -config <gate.lkal>`**（入力は `gate.lkal` の `encryption` ブロックから読み取り、`-config`/`-version` 以外の独自フラグは設けない、[[0109]]）が対象接頭辞（`/t/*/o/core/secret/` および `/sys/ca/signers/` 等）を下層ストアで走査し、`NYTRENC1` ヘッダの `kekID != primaryKekId` のキーだけを対象に、`EncryptedStore` 経由で復号・新 KEK で再暗号化し、`CmpEqual`（`core/store/store.go:29`）の CAS `Txn` で書き戻す。オブジェクトの `spec`・`meta/generation`・`own/` は不変であり、競合時は再読込してスキップまたは再試行する。全キーの移行完了を確認した後、旧 KEK を鍵リングから除去する。

### 6. 検証オラクル・保護対象 Lean 変更の宣言・検証コマンド

実装完了の判定基準を次の 5 層オラクルに固定する。

1. **スキーマ・検証器単体試験（`core/work`・`core/wire`）および `core/k8sdiff` `DIVERGE-SPEC`（[[0041]]）**：`envRefs` / `projectedMounts` の `key-ref`、`env` との変数名重複拒否、`items/*/path` の `[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)*` および `.`/`..*`/接頭辞衝突拒否、`0[0-7]{3}` モード検証、`secret.schema.lkal`/`configmap.schema.lkal` の `max-entries = 256`、`ValidateSecretSpec`/`ValidateConfigMapSpec` による合算 256 件超過拒否・正準符号化 `spec` 上限 `1,032,192 B`（1,008 KiB、増分 `Patch`/`Apply` 経路を含む）超過拒否・Base64 検査・`data`/`binaryData` キー重複拒否、`envRefs` へのバイナリ参照拒否、128 KiB 環境変数上限検査、不変の `DefaultMaxBodyBytes = 1 << 20`（1 MiB）により約 755 KiB バイナリの HTTP/2 往復＋`NYTRENC1`＋最悪 256 件 `own/` が `etcd` 1.5 MiB 上限内で成功しつつ 1 MiB 超過本文が `413` 拒否されること、および Kubernetes 復号後 1 MiB 上限との差異を検証する `core/k8sdiff` `DIVERGE-SPEC` シナリオ。
2. **エンベロープ暗号化単体試験＋`Store` 契約・線形化可能性試験（`core/store/crypto`）**：AES-256-GCM 往復、誤 KEK 拒否、**クロスキー／クロステナントおよび `/sys/ca/signers/` 間の暗号文差し替え（AAD 不一致）拒否**、破損ヘッダ・平文ダウングレード拒否、2 段階 KEK ローテーションと CAS 再暗号化、および `EncryptedStore` 自体に対する `storetest.Run`（`core/store/storetest/contract.go:33`）と `storetest.RunLinearizability`（`core/store/storetest/linearizability.go:530`）の全通過。
3. **3 メンバー `etcd` 結合試験（ビルドタグ `etcd`）**：`etcdtest.Start`（`core/store/etcdstore/etcdtest/etcdtest.go:93`）で起動した実 3 台 `etcd` クラスタ上で、`core/wire.Client` 経由で `core/secret` を、また `EncryptedStore` 経由で `/sys/ca/signers/<id>` を書き込み、**(a) 下層 `etcdstore.Get` を直接読んで先頭が `NYTRENC1` であり平文秘密文字列・秘密鍵バイトが一切含まれないこと**、**(b) `core/wire.Client.Get` / `Watch`（`core/wire/client.go:153,501`）および `EncryptedStore.Get` を通じて完全な平文が返ること**、**(c) ローテーション＋再暗号化後に旧 KEK を外しても復号できること**を機械証明する。
4. **ノード限定読み取りの否定試験（`core/wire`、`testing/synctest` + `sim.MemNet`［`core/sim/memnet.go:30`］）**：`node-a` の主体が自ノード配置済み `unit` の参照先 `secret`/`configmap` を `GET`/`WATCH` できること、未配置・`node-b` 配置の `unit` の参照先およびテナント内 `List` が `403` で拒否されること、ならびに `unit` 退避時に開いていた `WATCH` が即座に終了することを検証する。
5. **`nodesim` 射影試験＋Linux `tmpfs` 結合試験（`core/node`）**：`envRefs` の起動時展開（更新時に自動再起動せず再起動後に反映）、`projectedMounts` のファイル別 `mode`（`0[0-7]{3}`）/`uid`/`gid`、`..data` 原子的切替（並行リーダが旧世代・新世代の混在や部分書込を観測しないこと）、OCI `Spec.Mounts` のパス深さ昇順＋辞書順整列、`<stateDir>/sandboxes/<SandboxID>/projected/` への読み取り専用マウント・`tmpfs` サイズ上限・停止時および `PhaseBackoff` 時の `CleanupProjections` アンマウント破棄を検証する。
6. **保護対象 Lean 定義・定理主張の変更範囲（ユーザー適用）**：
   - `spec/Nayutar/Store.lean`・`spec/Nayutar/WatchCache.lean`・`spec/Nayutar/Refs.lean`・`spec/Nayutar/Esr.lean`・`spec/Nayutar/Keyspace.lean` は変更しない（`EncryptedStore` は `Store` 契約を保存し、`spec/refs` と `spec/containers/**` は既存の `WorkloadUnitScope` に含まれており、`/sys/ca/signers/` ファミリーの `Keyspace.lean` 変更は [[0109]] が宣言する）。
   - **`spec/Nayutar/Node.lean`・`spec/Nayutar/Statements/Node.lean`（[[0117]] 決定 10.5 が所有する単一統合ユーザーパッチを参照）**：本 ADR が `core/node/lifecycle` へ追加する `PrepareProjections` / `CleanupProjections` および `PhaseBackoff` 時の `tmpfs` 破棄を含む全サンドボックス LIFO 解放は、[[0117]]・本 ADR・[[0119]] の 1 回の統合ユーザーパッチとして適用する。変更対象となる `spec/Nayutar/Node.lean` 定義の和集合および影響を受ける `spec/Nayutar/Statements/Node.lean` の 14 定理（`backoff_bounded_and_monotone` は不変）の正本一覧は [[0117]] 決定 10.5 に従う。
   - 上記の保護対象 Lean ファイルおよび `spec/comparator.json` の変更は、対応する Go / DRT 変更に先立ち、**ユーザーがリポジトリ外パッチとして適用する**（エージェントは編集しない）。

検証コマンド：

```sh
lkal schema check core/work/secret.schema.lkal core/work/configmap.schema.lkal core/work/unit.schema.lkal core/work/workload.schema.lkal core/node/node.schema.lkal
go test ./core/work/... ./core/store/crypto/... ./core/wire/... ./core/node/...
go test -tags etcd ./core/store/crypto/... ./core/wire/...
go test -tags drt ./core/drt/...
```

## 根拠（調査結果・出典）

1. **内部不変条件（`Store` 契約・逆参照索引・単一暗号化境界）**：[[0004]] の `Store` は `ModRev` のみで CAS するため、下層 `etcdstore` 直上に `EncryptedStore`（`NYTRENC1`）を挟む構成は `Store`・`watchcache` の形式モデル（`Store.lean`・`WatchCache.lean`）を一切崩さずに `core/secret` と `/sys/ca/signers/*` の全書き込み経路へ単一の暗号化方式を強制するチョークポイントになる。また [[0026]] の `ref/` 逆参照索引は既に `unit` の書き込みと同一 CAS `Txn` で原子更新されているため、ノード限定読み取りの根拠をクラスタ全走査なしに O(参照元 unit 数) で検査できる。
2. **`etcd` v3.6 既定リクエスト上限（`--max-request-bytes`）**：`etcd` サーバは 1 クライアントリクエストの既定上限を **`1572864` バイト（1.5 MiB、`ETCD_MAX_REQUEST_BYTES`）**に固定しており、超過時は `etcdserver: request is too large` で拒否される。単一 `Txn` に `o/`（`NYTRENC1` 暗号文）と `own/`（圧縮トライ）の双方を収めるため、Nayutar は `DefaultMaxBodyBytes = 1 MiB`（[[0029]]）を保ちつつ `spec` 正準符号化長 `1,008 KiB` と `max-entries = 256` で総 `Txn` サイズを約 1.2 MiB 以下に抑える。
   - 出典：https://etcd.io/docs/v3.6/op-guide/configuration/
3. **Kubernetes Secret / ConfigMap の `tmpfs` 射影・1 MiB 復号後上限・`subPath` 制約**：Kubernetes 公式文書は単一 Secret/ConfigMap を復号後 1 MiB に制限して制御面とノードのメモリ枯渇を防ぎ、Secret ボリュームをメモリ上（`tmpfs`）へ展開する。Nayutar は `DefaultMaxBodyBytes = 1 MiB` と `etcd` 1.5 MiB 上限の両立を優先し、正準符号化 `spec` 長 `1,008 KiB`（生バイナリ約 756 KiB）と `max-entries = 256` を採る意図的乖離を [[0041]] の `DIVERGE-SPEC` に記録する。また単一ファイル `subPath` マウントでは自動更新が反映されない制約を排除するため、ディレクトリ単位の `projectedMounts` のみを許す。
   - 出典：https://kubernetes.io/docs/concepts/configuration/secret/
4. **Kubernetes `AtomicWriter` の `..data` 原子的シンボリックリンク切替**：世代ディレクトリへの全ファイル書込完了後に `..data_tmp` → `..data` を単一の `os.Rename` で切り替えることで、読み手が一貫したスナップショットのみを観測できる。
   - 出典：https://github.com/kubernetes/kubernetes/blob/master/pkg/volume/util/atomic_writer.go
5. **Kubernetes Node Authorizer と NodeRestriction**：kubelet（`system:node:<nodeName>`）が読み取れる Secret/ConfigMap を自ノードにバインドされた Pod が参照するものだけに限定し、ノード侵害時の横展開（クラスタ全 Secret 窃取）を遮断する最小権限原則。
   - 出典：https://kubernetes.io/docs/reference/access-authn-authz/node/
6. **Kubernetes 保存時暗号化と KMS v2（KEP-3299、v1.29 安定化）**：`aesgcm` ローカル暗号化と KMS v2 エンベロープ暗号化（DEK＋外部 KEK・AES-GCM・鍵ローテーションと再暗号化）の設計、および KMS v2 における 8 バイト原子的カウンタ＋4 バイト乱数ナンスの VM スナップショット巻き戻し注意点を参照した。
   - 出典：https://kubernetes.io/docs/tasks/administer-cluster/encrypt-data/
   - 出典：https://kubernetes.io/docs/tasks/administer-cluster/kms-provider/
   - 出典：https://github.com/kubernetes/enhancements/issues/3299
   - 出典：https://github.com/kubernetes/enhancements/tree/master/keps/sig-auth/3299-kms-v2-improvements

## 検討した代替案

1. **`spec/refs` を使わず、`envRefs` / `projectedMounts` 内に `.ref` を直接埋め込む案**
   - **棄却理由**：複数コンテナや複数項目が同一 `secret` の別キーを参照するたびに重複する `.ref` が出現してスキーマと逆参照規則が肥大化するうえ、[[0037]] で確立済みの `spec/refs` との二重管理になる。`spec/refs` を唯一の `.ref` 入口に統一し、コンテナ側から LKAL v0.3 `key-ref` で論理名を参照する方が、参照検査・逆参照索引・葉パス所有権のすべてで一貫する。
2. **射影ファイルを起動時固定（不変）とし、更新時はユニット再起動を必須とする案**
   - **棄却理由**：TLS 証明書やデータベース認証情報のローテーションごとにアプリケーションの強制再起動が必要になり、無停止運用が成立しない。`..data` の原子的シンボリックリンク切替は実装が小さく OS の `rename(2)` で原子性が保証されるため、動的更新を採るべきである。
3. **環境変数（`envRefs`）の参照先変更時に `lk-node` がコンテナを自動再起動する案**
   - **棄却理由**：1 つの `secret` 更新で全レプリカが同時一斉再起動し、ローリング更新や可用性予算を無視したサービス停止を引き起こす。環境変数は起動時スナップショット固定とし、ホットリロードには `projectedMounts` を使う明確な責務分離の方が安全である。
4. **`watchcache` の上に暗号化を置き（キャッシュ内に暗号文を保持し）、HTTP 応答のたびに復号する案**
   - **棄却理由**：`watchcache` と `Objects` の双方に暗号化・復号ロジックが分散し、読み書き経路の取りこぼし（平文のまま `etcd` へ書く欠陥）を招きやすい。また同一オブジェクトを監視する複数 Watch クライアントごとに毎回復号が走る。下層 `etcdstore` 直上の `EncryptedStore` に単一チョークポイントとして集約する方が構造的に堅牢であり、`Store` 契約試験・線形化可能性検査もそのまま適用できる。
5. **単一の静的鍵で全 `secret` を直接 AES-GCM 暗号化する案、または CA 署名鍵に別個の暗号化・AAD 方式を持たせる案**
   - **棄却理由**：単一静的鍵ではクラスタ全体の書き込み総量で 96 ビットランダムナンスの安全境界を消費し、将来の外部 KMS プラグイン移行時に格納形式の刷新が要る。また CA 署名鍵へ独自の欄単位暗号化（`encryptedKey` 等）を並立させると、鍵ローテーション・再暗号化・監査・AAD 検証の経路が二重化する。最初からオブジェクト単位 DEK＋KEK の単一 `NYTRENC1` 形式を `core/secret` と `/sys/ca/signers/*` の双方に適用する方が、鍵管理と移行経路が一本化される。
6. **`core/wire.DefaultMaxBodyBytes` を 1.5 MiB へ引き上げて Kubernetes と同じ復号後 1 MiB の `binaryData` を許容する案**
   - **棄却理由**：承認済み [[0029]] の全ルート共通 1 MiB ワイヤ DoS 上限を緩和するうえ、1 MiB 復号後 `binaryData`（Base64 で約 1.34 MiB）に `NYTRENC1` と多数エントリの `own/` トライを加えると `etcd` 既定の 1.5 MiB（`--max-request-bytes = 1,572,864`）を超過して `store.ErrTooLarge` を招く。[[0029]] の 1 MiB 既定値を維持し、`spec` 正準符号化長 `1,008 KiB` と `max-entries = 256` で制限する方が安全マージンと単一 `Txn` 成立性の両面で堅牢である。

## 影響とトレードオフ

- **得るもの**：
  - `secret`/`configmap` のファイル射影（メモリ限定 `tmpfs`・ファイル別 `uid`/`gid`/`mode`・原子的更新）と環境変数射影の安全かつ決定論的な契約。
  - [[0026]] の逆参照索引を直接活用した、高速かつ一貫したサーバ側ノード限定読み取り（侵害ノードからの他テナント・他ノード `secret` 窃取の遮断）。
  - `Store` 契約・`watchcache`・Lean 形式仕様を壊さず、`core/secret` と `/sys/ca/signers/*` を単一方式で保護する `NYTRENC1` エンベロープ暗号化と無停止ローテーション。
- **失うもの・引き受けるリスク**：
  - `watchcache` が `lk-gate` のメモリ内に復号済み `secret` バイト列を保持するため、`lk-gate` ホストのメモリ保護（スワップ・コアダンプ無効化、最小特権実行）が必須前提となる。
  - ローカル KEK 期は鍵ファイルが `lk-gate` ホスト上に存在するため、制御面ホスト自体の完全侵害に対しては外部 HSM/KMS ほどの分離を持たない（`etcd` 単体のディスク・スナップショット・バックアップ侵害に対しては完全に保護される）。外部 KMS プラグイン連携は G2 以降の後続 ADR で追加する。
  - [[0029]] の `DefaultMaxBodyBytes = 1 MiB` を維持し `spec` 正準符号化長を `1,008 KiB`（および `max-entries = 256`）に制限するため、`spec/binaryData` の実効容量は約 756 KiB（Kubernetes の復号後 1 MiB 上限より小さい、`core/k8sdiff` [[0041]] に `DIVERGE-SPEC` 記録）となる。約 756 KiB を超える大容量バイナリ／機密資産は永続ボリューム（[[0117]]）または外部シークレット基盤で扱う。
- **今後の検証ゲート**：
  - Pre-G1 / G1 ゲート（[[0122]]）で、実 3 台 `etcd` 上の `NYTRENC1` 暗号文検証・ノード限定読み取り否定試験・`lk-node` 上の `tmpfs` 原子的更新を結合検証する。

## 関連ADR

- [[0001]]：動かさない前提（YAML 禁止・検証オラクル先行）
- [[0004]]・[[0006]]・[[0022]]：ストア契約・テナント最上位キー空間・キー文法
- [[0007]]・[[0023]]：watch キャッシュと 4 不変条件
- [[0010]]・[[0026]]・[[0027]]・[[0101]]：書き込み時 `Ref` 検査・Cedar `Reference` 認可・逆参照索引・種別スキーマ・`WithSpecValidator`
- [[0029]]・[[0052]]：HTTP/2 ワイヤ層（`DefaultMaxBodyBytes = 1 MiB` 既定値の維持）・`store.ErrTooLarge` 未適用保証
- [[0030]]：葉パス所有権と `own/` 分離
- [[0031]]・[[0089]]・[[0097]]：`lk-node` 実行基盤・対等複数コンテナ・LIFO 解放
- [[0037]]・[[0095]]：`core/secret`・`core/configmap`・`unit.spec.refs`・LKAL v0.3 スキーマ
- [[0041]]：Kubernetes v1.37 差分オラクル（`core/secret` サイズ上限の `DIVERGE-SPEC` シナリオ）
- [[0093]]：SPIFFE ID 正準形と Cedar 主体・3 境界の多層強制
- [[0109]]・[[0112]]・[[0114]]・[[0117]]・[[0120]]：制御面プロセス分割と `/sys/` ファミリー一覧・mTLS＋Cedar 認可とノード制限表・`lk-node` デーモンと `SandboxID` 経路・永続ボリューム（`volumeMounts` と `0[0-7]{3}` 統一・統合 `Node.lean` ユーザーパッチの所有者）・セキュリティコンテキストとスキーマ版管理
- [[0040]]・[[0111]]・[[0115]]・[[0119]]・[[0122]]（関連・消費者・下流 ADR）：KRM 変換・組み込み CA（`/sys/ca/signers/*` の `NYTRENC1` 暗号化消費者）・DNS `resolv.conf` 経路共有・`initContainers`／`job`（`key-ref`・統合 `Node.lean` LIFO）・E2E オラクル
