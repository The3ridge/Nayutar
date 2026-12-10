---
title: storage.nayutar/volume 種別・一時 scratch ボリューム・ノード固定配置・ファイナライザなしの削除プロトコル・lk-node の CSI Node gRPC クライアント・最小ローカル hostpath CSI ドライバを定める
status: proposed
date: 2026-12-08
depends-on: ["0001", "0006", "0010", "0013", "0014", "0022", "0024", "0025", "0026", "0027", "0030", "0031", "0037", "0051", "0089", "0095", "0096", "0097", "0098", "0101", "0104", "0109", "0110", "0111", "0112", "0114", "0120"]
---

# 0117: storage.nayutar/volume 種別・一時 scratch ボリューム・ノード固定配置・ファイナライザなしの削除プロトコル・lk-node の CSI Node gRPC クライアント・最小ローカル hostpath CSI ドライバを定める

## コンテキスト

Nayutar は [[0014]] で CRI を採用せず、`lk-node` が containerd v2.3 Go クライアント・Linux `netns`・CNI `exec` を直接駆動し、永続ストレージは CSI Node gRPC を直接呼び出す方針を定めた。現行の `core/node`（[[0031]]・[[0089]]）および `core/work`（[[0037]]・[[0096]]）にはコンテナの低水準 `mounts`（ホスト bind マウント）しかなく、テナント管理下の永続ボリューム抽象・ユニット寿命に閉じた一時 `scratch` ボリューム・所有者／権限の宣言・ノード固定配置制約・ファイナライザに頼らない安全な削除手順・CSI Node クライアント・最初のローカル CSI ドライバがいずれも未定義である。

一方、Nayutar には動かさない前提と確定済みの設計制約がある。

- **テナント最上位キー空間と namespace 不在（[[0001]]・[[0006]]・[[0022]]）**：Kubernetes のクラスタ共通 `PersistentVolume` と namespace 所属 `PersistentVolumeClaim` の 2 層分割を持ち込まず、テナント `/t/<tenant>/o/...` に閉じた単一の永続ボリューム種別とする。
- **YAML 禁止と LKAL v0.3 スキーマ（[[0001]]・[[0095]]）**：リソース種別も `lk-node` の CSI ドライバ設定（`core/node/node.schema.lkal` の拡張）も LKAL で宣言し、CSI ドライバの配備に Kubernetes の DaemonSet / CSIDriver YAML を用いない。
- **書き込み時参照検査と逆参照索引（[[0010]]・[[0026]]・[[0027]]）**：`unit` から `volume` への参照は `spec` 内の `.ref` として表現し、同一テナント制約・Cedar `Reference` 認可・逆参照索引 `ref/` の同一 CAS `Txn` 更新をそのまま適用する。現行コンパイラは `variant` 内の `.ref` を `ErrVariantRefNotSupported`（`core/resource/schema.go:19,827`）で拒否するため、参照欄は非 `variant` の平坦な構造に置く。また、承認済みの [[0026]] 決定 8 は「参照先の削除は止めない」としており、現行の `(*Objects).Delete`（`core/resource/objects.go:1720-1773`）は削除対象を指す受信側の `ref/` 索引を検査しない。さらに封筒の `meta` は 7 欄固定であり Kubernetes 型のファイナライザは存在しない（[[0025]]）。そのためボリューム削除の安全性をファイナライザなしで成立させるプロトコルが要る。
- **葉パス所有権と単一アクタ専有（[[0013]]・[[0030]]・[[0051]]・[[0104]]）**：ユーザ宣言とコントローラが書くバインド情報、およびノードが書くボリューム実行状態は部分木で構造分離し、コントローラ間・ノード間の `ScopesDisjoint` と `unit` の `spec/placement/**` に対する `controller:unit-placement` 単一アクタ専有を崩さない。また入れ子空レコード `{}`（`K102`）を避け、未バインド状態は欄の不在で表す。
- **ノード実行と LIFO 解放（[[0031]]・[[0089]]・[[0097]]・[[0098]]）**：1 `unit` の対等複数コンテナ群は `netns`・CNI・タスクの厳密な LIFO 解放に従う。ボリュームの Publish/Unpublish と `scratch` の作成・破棄もこの LIFO 順序と `PhaseTeardownFailed`（`core/node/lifecycle/lifecycle.go:163`）の fail-closed 境界に統合する必要がある。
- **制御面プロセス分離とノード間通信境界（[[0109]]・[[0110]]・[[0111]]・[[0112]]・[[0114]]）**：制御面は `lk-gate`・`lk-reconciler`・`lk-scheduler`・`lk-live` に分離され、全ノードおよびコントローラは `lk-gate` へ外向きの TLS 1.3 mTLS 接続のみを行う。制御面からノードへの逆方向 CSI RPC サーバは公開しない。ノード在庫は [[0114]] が所有する `/sys/node-inventory/<node>`（`/sys/` キーファミリー一覧は [[0109]]、ルート・書き手・Cedar 認可表は [[0112]]）へ集約する。

本 ADR は、永続ボリューム種別 `storage.nayutar/volume` のデータ形状、`unit` からの永続ボリューム参照と一時 `scratch` ボリューム、`spec/binding/node` による遅延バインドと遅延バインド競合の解消、スケジューラとの固定配置連携、ファイナライザなしのボリューム削除プロトコル、`lk-node` の CSI Node gRPC クライアント、自前最小 hostpath CSI ドライバ（`lk-csi-hostpath`）、初回公開時の `uid`/`gid`/`mode` 適用、障害処理・冪等性、および検証オラクルを決定する。

## 決定

> 本決定は設計（`proposed`）であり、以下に示すスキーマ・Go 実装・CSI ドライバ・試験はいずれも未実装である。Lean の保護対象定義および定理主張（`spec/Nayutar/Esr.lean`・`spec/Nayutar/Node.lean`・`spec/Nayutar/Statements/`・`spec/comparator.json`）の変更はユーザーが適用する。

### 1. リソース種別 `storage.nayutar/volume` のデータ形状と LKAL v0.3 スキーマ

グループ `storage.nayutar` の下に小文字の種別 `volume`（修飾つき kind `volume.storage.nayutar`）を定義し、テナント最上位キー空間 `/t/<tenant>/o/storage.nayutar/volume/<name>` に格納する。Kubernetes の `PV`/`PVC` 分割および `StorageClass` 必須の間接層は持ち込まない。

埋め込み LKAL v0.3 スキーマ `core/storage/volume.schema.lkal`（新規追加、`lkal-schema = "0.3"`、`id = "nayutar:storage.nayutar/volume/0.1"`、`version = "0.1.0"`）を次の構造で定める。

```lkal
@lkal "0.1"

lkal-schema = "0.3"
id = "nayutar:storage.nayutar/volume/0.1"
version = "0.1.0"
doc = "Resource kind schema for storage.nayutar/volume."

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

def "volume-ownership" {
  type = .record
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
  field "mode" {
    type = .string
    pattern = "0[0-7]{3}"
  }
  at-least-one "any" = ["uid", "gid", "mode"]
}

def "volume-binding" {
  type = .record
  field "node" {
    type = .string
    required = true
    min-length = 1
    max-length = 63
    pattern = "[a-z0-9]([a-z0-9-]*[a-z0-9])?"
  }
  field "topology" {
    type = .map
    min-entries = 1
    max-entries = 16
    key {
      min-length = 1
      max-length = 128
      pattern = "[a-z0-9./_-]+"
    }
    value {
      type = .string
      min-length = 1
      max-length = 128
    }
  }
}

def "volume-node-status" {
  type = .record
  field "stageState" {
    type = .enum
    values = [.unstaged, .staged, .teardownFailed]
  }
  field "reclaimState" {
    type = .enum
    values = [.none, .deleted, .retained, .failed]
  }
  field "volumeHandle" {
    type = .string
    min-length = 1
    max-length = 253
  }
  field "volumeContext" {
    type = .map
    min-entries = 1
    max-entries = 32
    key {
      min-length = 1
      max-length = 128
      pattern = "[A-Za-z0-9._/-]+"
    }
    value { type = .string }
  }
  field "capacityBytes" {
    type = .int
    min = 0
  }
}

root {
  field "spec" {
    type = .record
    required = true
    field "driver" {
      type = .string
      required = true
      min-length = 1
      max-length = 63
      pattern = "[a-z0-9]([a-z0-9.-]*[a-z0-9])?"
    }
    field "capacity" {
      required = true
      use = &def/bytes-quantity
    }
    field "accessMode" {
      type = .enum
      default = .readWriteOncePod
      values = [.readWriteOnce, .readWriteOncePod, .readOnlyMany, .readWriteMany]
    }
    field "reclaimPolicy" {
      type = .enum
      default = .retain
      values = [.retain, .delete]
    }
    field "ownership" { use = &def/volume-ownership }
    field "parameters" {
      type = .map
      min-entries = 1
      max-entries = 32
      key {
        min-length = 1
        max-length = 63
        pattern = "[A-Za-z0-9._-]+"
      }
      value { type = .string }
    }
    field "binding" { use = &def/volume-binding }
    field "releaseRequested" {
      type = .bool
    }
  }
  field "status" {
    type = .record
    field "phase" {
      type = .enum
      values = [.pending, .bound, .releasing, .released, .failed]
    }
    field "node" { use = &def/volume-node-status }
  }
}
```

- **パーミッション文法**：`ownership/mode` は LKAL の整数リテラルが十進表記であることによる 8 進・10 進誤記を防ぎ、[[0118]] のファイル射影モードと統一するため、先頭 `0` の 4 桁 8 進文字列 **`0[0-7]{3}`**（setuid/setgid/sticky ビット不許可）に固定する。`at-least-one` により空の `ownership = {}`（`K102`）を禁止する。
- **ノード固定の単一正本**：バインド先ノードの正本は **`spec/binding/node`** のみとし、`status` に重複する `boundNode` 欄は置かない。未バインド状態は `spec/binding` 欄の不在で表す（`spec/binding = {}` は禁止）。
- **解放要求の単調性**：`spec/releaseRequested` は省略時を未要求とみなし、ユーザが `true` を書いた後は `false` への戻しおよび欄の削除を禁止する（決定 5）。
- `reclaimPolicy` の既定値はデータ保護側（fail-safe）の `.retain` とする。
- **ステータス所有権の構造分離**：
  - `controller:volume`（`lk-reconciler`）は `status/observedGeneration`・`status/phase`・`status/condition/{Bound,Provisioned,Releasing,Ready}` を所有する（封筒の `observedGeneration` と `condition` は [[0027]] により自動補完され、条件の `state` は `.true`/`.false` を用いる）。
  - バインド先ノード `node:<N>`（`lk-node`）は **`status/node/**`**（`stageState`・`reclaimState`・`volumeHandle`・`volumeContext`・`capacityBytes`）のみを専有所有する。両者の `StatusPrefixes` は互いに素であり、`ScopesDisjoint == true` を維持する（[[0098]]・[[0112]]）。
- **バインド後不変規則と `SpecValidator`**：`core/storage` に新規追加する遷移検証器を `(*KindSchema).WithSpecValidator`（[[0101]]）および `Objects` 遷移検査へ束縛し、`spec/binding` 設定後の `spec/driver`・`spec/accessMode`・`spec/ownership`・`spec/parameters`・`spec/binding/**` の変更および `spec/binding` の削除、`spec/releaseRequested == true` のボリュームへの `spec/binding` の新規設定、ならびに `spec/releaseRequested = true` の取り消しを fail-closed 拒否する。

### 2. `work.nayutar/unit` と `work.nayutar/workload` からのボリューム参照・一時 `scratch` ボリューム・マウント

`core/work/unit.schema.lkal` および `core/work/workload.schema.lkal`（`def "unit-template"`）を拡張し、[[0096]] の `spec/devices` と同じユニット水準の宣言＋コンテナ側 `key-ref` 結合を採る（`unit.schema.lkal`・`workload.schema.lkal`・`node.schema.lkal` のスキーマ版引き上げは [[0120]] に従う）。

- **ユニット水準 `spec/volumes`（永続 `volume` と一時 `scratch` の 2 形態）**：任意の閉じた `.map`（`min-entries = 1`、`max-entries = 32`、キーは小文字 RFC 1123 ラベル `1..63`）。各エントリ（`def "unit-volume"`）は次の構造を採る。

```lkal
def "scratch-volume" {
  type = .record
  field "medium" {
    type = .enum
    default = .disk
    values = [.disk, .memory]
  }
  field "sizeLimit" { use = &def/bytes-quantity }
}

def "unit-volume" {
  type = .record
  field "volume" {
    type = .ref
    targets = [&volume.storage.nayutar]
  }
  field "scratch" {
    use = &def/scratch-volume
  }
  at-least-one "source" = ["volume", "scratch"]
  at-most-one "source" = ["volume", "scratch"]
}
```

  - **永続参照（`volume`）**：現行の `CompileKindSchema` は `variant` 内の `.ref` を `ErrVariantRefNotSupported`（`core/resource/schema.go:19,827`）で拒否するため、`discriminator`/`variant` ではなく非 `variant` の `at-least-one`/`at-most-one` 制約で `volume` と `scratch` を相互排他とする。これにより `spec/volumes/*/volume` に対し、[[0026]]・[[0027]] の同一テナント制約・Cedar `Reference` 認可・存在検査・逆参照索引 `/t/<tenant>/ref/volume.storage.nayutar/<name>/unit.work.nayutar/<unit>` の同一 CAS `Txn` 更新、および 32 参照先上限がそのまま機能する。
  - **一時ボリューム（`scratch`）**：Kubernetes の `emptyDir` に相当するユニット寿命限定のノード局所ディレクトリである。LKAL v0.3 では `default` を持つ欄（`medium`）を `at-least-one` に含められないため（`L606`）、`scratch-volume` には `at-least-one` を置かない（`Apply`/`ApplyExact`/`Prune` の空 `scratch = {}` は `ownership.ProjectDeclaration` が `K102` で拒否し、`Create` 等で存在する `scratch` レコードには `schema.Complete` が `medium = .disk` を補完する）。`medium = .disk` はノード局所ディスク上のディレクトリ、`medium = .memory` は `size=<sizeLimit>`（省略時は `lk-node` 設定の既定上限）かつ `MS_NOSUID | MS_NODEV`（カーネル対応時は `noswap`）の `tmpfs` を用いる。`scratch` は単一サンドボックス実行サイクル内で同一 `unit` の `initContainers`（[[0119]]）と `containers` から共有でき、ユニット停止・ロールバック・`PhaseBackoff` の全 LIFO ティアダウン（`UnpublishVolumes`）時に `lk-node` が削除する（`PhaseBackoff` 再起動を跨ぐ永続化には `storage.nayutar/volume` を用いる）。CSI ドライバ・`storage.nayutar/volume`・ノード固定配置の対象にはならない。
  - **`WorkloadUnitScope` へのパス追加**：`core/work/schemas.go:159-171` の既存 11 規則（`spec/owner`・`spec/containers`・`spec/runtimeClass`・`spec/restart`・`spec/stopGraceMs`・`spec/backoffBaseMs`・`spec/backoffMaxMs`・`spec/backoffResetMs`・`spec/devices`・`spec/deviceTopology`・`spec/refs`）に、本 ADR で **`Subtree("spec", "volumes")`** を追加する（他 ADR が追加する `meta/labels`・`spec/initContainers`・`spec/imagePullSecrets`・`spec/placementGroup` と合わせて列挙管理する）。`PlacementUnitScope`（`core/work/schemas.go:172`、`Subtree("spec", "placement")`）と完全に非交であり、`ScopesDisjoint == true` を維持する。
- **コンテナ水準 `volumeMounts`（`spec/containers/<c>/volumeMounts` および [[0119]] の `spec/initContainers/<i>/volumeMounts`）**：任意の閉じた `.map`（`min-entries = 1`、`max-entries = 32`、`unique-by = ["destination"]`、キー `[A-Za-z0-9._-]+` `1..63`）。各エントリ（`def "volume-mount"`）は次の欄を持つ。
  - `volume`（`.string`、`required = true`、小文字 RFC 1123 ラベル）：`spec/volumes` のキー名（永続 `volume`・一時 `scratch` の双方を統一参照）。参照整合性は各スキーマの `root/spec` に配置する LKAL v0.3 `key-ref` で強制する：
    - `core/work/unit.schema.lkal`（`root/spec`）：
      - `key-ref "container-volume-mounts" { from = "containers/*/volumeMounts/*/volume", to = "volumes" }`
      - `key-ref "init-container-volume-mounts" { from = "initContainers/*/volumeMounts/*/volume", to = "volumes" }`
    - `core/work/workload.schema.lkal`（`root/spec`）および `core/work/job.schema.lkal`（`root/spec`、[[0119]]）：`def "unit-template"`（`core/work/schemas.go:139,175-220` で単独コンパイルされる）ではなく `root/spec` 側へ `template/...` 経路で配置する。
      - `key-ref "container-volume-mounts" { from = "template/containers/*/volumeMounts/*/volume", to = "template/volumes" }`
      - `key-ref "init-container-volume-mounts" { from = "template/initContainers/*/volumeMounts/*/volume", to = "template/volumes" }`
    - **`core/node/node.schema.lkal` の非保持**：スタンドアロンノード設定 `core/node/node.schema.lkal` の `def "unit"` はクラスタ側 `refs` を持たないため、`refs` を指す `key-ref` を一切持たない（`volumes` を持たない `def "unit"` にもボリューム `key-ref` は複写せず、`lk-node` が公開済みマウントを OCI `specs.Mount` へ解決する）。
  - `destination`（`.string`、`required = true`、正規絶対パス、`"/"` 禁止）。
  - `readOnly`（`.bool`、`default = false`）。
  - `subPath`（任意 `.string`、`min-length = 1`、`max-length = 253`）：公開済みボリュームまたは `scratch` ディレクトリ内の相対パスに限定し、先頭 `/`、`.`・`..` セグメント、NUL バイトを `ValidateUnitSpec`（`core/work/admission.go:31`）および `ValidateWorkloadSpec`（`core/work/admission.go:47`）の拡張で拒否する。`lk-node` はマウント時に公開ディレクトリを根とする `os.Root`（`sim.NewRootedDisk`、`core/sim/interfaces.go:251`）で `subPath` を解決し、シンボリックリンク経由のホスト脱出と TOCTOU 競合を防ぐ。
- `ValidateUnitSpec` / `ValidateWorkloadSpec` / `ValidateJobSpec`（[[0119]]）は同一コンテナ（`containers`・`initContainers` の各要素）内の `mounts`（低水準ホスト bind）・`volumeMounts`（永続／`scratch` ボリューム）・`projectedMounts`（[[0118]]）の間で `destination` の重複を拒否する。また `BuildSpecOpts` でこれら 3 種を OCI `Spec.Mounts` へ統合する際は、親マウントが入れ子の射影マウントや `subPath` マウントを覆い隠さないよう、**正準 `destination` のパス深さ昇順、同深さは辞書順昇順**で整列する。

### 3. ノードバインドの所有権・1 回限り不変性・遅延バインド（WaitForFirstConsumer）

- **書き込み主体（`ActorID`・SVID・リーダフェンス）**：`lk-reconciler`（[[0109]]、リーダ役 `reconciler`、[[0110]]）内で動作する単一アクタ **`controller:volume`**（SVID `/controller/volume`、[[0111]]・[[0112]]）が `storage.nayutar/volume` の **`spec/binding/**`** を専有所有する（新規追加する `VolumeControllerScope`：`ownershipScopes` に `Subtree("spec", "binding")`、`statusPrefixes` に `status/observedGeneration`・`status/phase`・`status/condition/{Bound,Provisioned,Releasing,Ready}`、`VerbDelete` を含める）。ユーザおよび他コントローラは `spec/binding/**` を書き込めない（[[0013]]・[[0030]]・[[0112]]）。`controller:volume` の全書き込みは `reconciler` の term フェンスを通す（[[0110]]）。
- **遅延バインド手順**：
  1. ユーザが `spec/binding` 不在の `volume` を作成する（`controller:volume` が `status/phase = .pending` を記録）。
  2. `unit` が当該 `volume` を参照すると、`lk-scheduler` の `controller:unit-placement`（[[0104]]・[[0121]]）が `unit` の全制約、決定 4 のピン選択規則、および `/sys/node-inventory/<node>`（[[0114]]）の `csiDrivers` を評価してノード `N` を選び、`unit.spec.placement.node = N` を CAS `Apply` で確定する。
  3. `controller:volume` が `unit.spec.placement.node = N` と未バインドの参照先 `volume`（`spec/releaseRequested` 未設定）を観測し、対象 `volume` に対し `meta/revision` CAS 付き `Objects.Apply` で `spec/binding = { node = N, topology = { "topology.nayutar.io/node" = N } }` を **1 回限り**書き込む。
- **遅延バインド競合の防御**：通常経路では決定 4 のスナップショット内ピン選択規則により、未バインドの RWO ボリュームを参照する複数 `unit` が別ノードへ同時配置されること自体を防ぐ。万一スケジューラ再起動直後の古いキャッシュや並行配置により複数ノード上の `unit` が同一未バインド `volume` を参照する状態が生じた場合でも、`controller:volume` は配置済み消費者の中から辞書順最小の `(tenant, unitName)` が置かれた単一ノード `N` を決定論的に選んで `spec/binding/node = N` を 1 回限り確定する。別ノード上の `lk-node` は `spec/binding/node != <自ノード名>` を検知して fail-closed でマウントを拒否し、スケジューラは当該消費者の再配置を `VolumePinConflict` で遮断するため、2 ノード同時プロビジョニングや分割脳は起きない。
- **不変性の根拠と再バインド禁止**：`spec/binding/node` はノード局所データの物理的所在を確定するフェンスであり、一度記録された後は変更も削除も許可しない。ノード `N` が恒久故障した場合に別ノードへ暗黙再バインドして空ディレクトリをマウントすると状態喪失やスプリットブレインを引き起こすため、復旧は明示的な運用操作とする。

### 4. スケジューラ（[[0121]]）との固定配置連携とアクセスモード排他

`lk-scheduler`（`controller:unit-placement`、[[0104]]・[[0121]]）の純粋スケジューラ核に次の 4 規則を組み込む。

1. **実効ボリュームピン選択と固定配置（Pinning）**：`unit` が参照する各永続 `volume` `V`（`scratch` は除く）に対し、実効ノードピン `pin(V)` を次で定義する。
   - `V.spec.binding.node = N` が設定済みであれば `pin(V) = N`。
   - `V` が未バインドであり、かつ `V.spec.accessMode` が `.readWriteOnce` または `.readWriteOncePod` である場合、同一スケジューリングスナップショット（[[0121]] の assumed placements を含む）内に `V` を参照する配置済み消費者 `unit` がノード `N` 上に既に存在すれば `pin(V) = N`。
   - 上記のいずれにも該当しない未バインド `V` は未固定とする。
   - `unit` が参照する `volume` 群から導かれる実効ピン集合 `{ pin(V) }` が単一ノード `{N}` である場合、候補ノード集合を `{N}` のみに制限する。
   - 異なる 2 ノード `N1 != N2` が導かれた場合（バインド済み同士の衝突、または同一スナップショット内の既配置消費者との衝突を含む）、候補集合は空となり、配置を行わず `status/condition/Scheduled = { state = .false, reason = "VolumePinConflict" }` を記録する。
   - 固定先ノード `N` が `NotReady`・`Cordoned`・資源不足のいずれであっても、他ノードへの配置は禁止する（`status/condition/Scheduled = { state = .false, reason = "VolumeNodeUnavailable" }`）。
   - 参照先 `volume` のいずれかが `spec/releaseRequested == true`（または `status/phase` が `.releasing`/`.released`）である場合、配置を行わず `status/condition/Scheduled = { state = .false, reason = "VolumeReleasing" }` を記録する。
2. **退避（Eviction）との整合**：ノード `N` が `Evictable` になった場合（[[0024]]）、`controller:unit-placement` は既存の `unit.spec.placement` を `Prune` して古い配置フェンスを解除してよいが、再配置評価時には規則 1 が引き続き `spec/binding/node = N` へ固定するため、`N` が復帰するまで別ノードでは起動しない。
3. **未バインドボリュームのノード適格性**：未固定の未バインド `volume` については、[[0114]] が所有するノード在庫記録 `/sys/node-inventory/<node>` の `csiDrivers` 欄を参照し、`volume.spec.driver` を広告し容量・トポロジ条件を満たすノードだけを候補とする（独立した `/sys/node-storage` キーファミリーは設けない）。
4. **アクセスモード排他**：`.readWriteOncePod` の `volume` は同一時点で高々 1 つの配置済み `unit` のみに割り当て、2 つ目以降は `status/condition/Scheduled = { state = .false, reason = "VolumeExclusiveConflict" }` で待機させる。`.readWriteOnce` は同一ピン先ノード `N` 上の複数 `unit` からの共有配置を許す。

### 5. Kubernetes 型ファイナライザを用いないボリューム削除プロトコル

承認済みの [[0026]] 決定 6・決定 8・決定 9 は「追加 `Ref` 検査は存在・可読性・Cedar `Reference` 認可のみを行い参照先の `spec` 状態では拒否しない」「参照先の削除は止めない」と定めており、現行の `(*Objects).Delete`（`core/resource/objects.go:1720-1773`）は削除対象自身の送出側 `ref/` キーを削除するだけで、対象を指す受信側の `/t/<tenant>/ref/<tQKind>/<tName>/...` を検査しない。また [[0025]] の封筒 `meta` にはファイナライザ欄がなく、`store.Cmp`（`core/store/store.go:37`）は単一キーの `ModRev` 比較のみであるため、受信 `ref/` 接頭辞が空であることを削除 `Txn` の比較条件に直接含めることはできない。本 ADR は Kubernetes 型の `meta/finalizers` を導入せず、**[[0026]] 決定 6・決定 8・決定 9 に対する種別限定の条項改定**、`buildWriteTxn`（`core/resource/objects.go:541`）が既に行う参照先 `ModRev` 完全一致比較を活かした単調フェンス（`spec/releaseRequested = true`）、**ノード所有ステータス `status/node` でのアンステージ／回収完了確認**、および**ノード恒久喪失時の管理者強制解放ルート**を組み合わせた次のプロトコルで安全な削除を実現する。

1. **[[0026]] 決定 6・決定 9 の種別限定改定（新規参照ターゲット検査 `TargetRefGuard`）**：
   - `core/resource/refs` 純粋核および `spec/Nayutar/Refs.lean`（8 保護定理）は変更しない（既存 7 段の検査順序と `notFound` 判定は不変）。
   - ストア結合 `core/resource.Objects`（`core/resource/objects.go:428-515` の `checkRefs` 後段、`plan.Check` で Cedar 認可・存在確認・可読性検査がすべて通過した直後）に、種別オプトインの参照先状態検査（`KindSchema` 側 `TargetRefGuard`）を追加し、`storage.nayutar/volume` で有効化する。`plan.Check` の後に置くことで、未認可の呼び出し元に参照先の解放状態を漏洩させない（[[0026]] 決定 6 の `denied_ignores_presence` を維持する）。
   - 追加された `Ref` 出現の参照先 `storage.nayutar/volume` が `spec/releaseRequested == true` である場合、書き込み（`Create`/`Update`/`Patch`/`Apply`/`ApplyExact`）を HTTP `409 Conflict`（`reason = "VolumeReleasing"`）で拒否する。
   - **新規参照レースの完全直列化**：`buildWriteTxn`（`core/resource/objects.go:536-542`、特に `:541`）は `delta.Compare` に含まれる全追加参照先に対し `store.Cmp{Key: info.key, Op: store.CmpEqual, ModRev: info.modRev}` を同一 `Txn` へ自動投入する（[[0026]] 決定 9）。そのため、ある `unit` が `spec/releaseRequested` 未設定の `volume` を読んだ直後に `spec/releaseRequested = true` が確定（`ModRev` 更新）すると、その `unit` の `Txn` は必ず CAS 競合で失敗し、以後に読んだ `unit` は `TargetRefGuard` で拒否される。

2. **[[0026]] 決定 8 の種別限定改定（`DeleteGuard`）と未バインド／バインド共通の削除ガード `Txn`**：
   - 既存種別（`core/secret`・`core/configmap` 等）に対する [[0026]] 決定 8 の既定動作（「参照先の削除は止めない」）は変更しない。
   - `core/resource` の `KindSchema` / `Objects.Delete` に種別オプトインの削除前検査（`DeleteGuard`）を追加し、`storage.nayutar/volume` で有効化する。破損・読取不能な `storage.nayutar/volume` レコードは `DeleteGuard` をバイパスせず fail-closed で拒否する。
   - `lk-gate` 内の `Objects.Delete` は `o.st.Get(ctx, key, 0)` で得た `(kv, snapRev)` に対し、次の 3 条件をすべて検査し、違反時は削除 `Txn` を発行せず HTTP `409 Conflict` で拒否する。
     - **(a) 解放要求フラグの必須化（未バインド・バインド済み共通）**：`spec/releaseRequested == true` でなければ `reason = "ReleaseNotRequested"` で拒否する。`store.Cmp`（`core/store/store.go:37`）は単一キー比較のみであるため、未バインドボリュームであっても `spec/releaseRequested` 未設定のまま直接 `DELETE` を許すと、`Range(refPrefix)` 確認から削除 `Txn` までの間に並行する `unit` 書き込みが `volume` の不変 `ModRev` を比較（`core/resource/objects.go:541`）して `ref/` を挿入する TOCTOU が生じる。未バインド経路でも `spec/releaseRequested = true` の確定を必須とすることで、バインド済み経路と同一の `ModRev` 完全一致比較（`core/resource/objects.go:541`）＋`TargetRefGuard`＋`SpecValidator`（`releaseRequested == true` 後の `spec/binding` 追加禁止）が効き、`snapRev` 以降に新規 `ref/` も新規 `spec/binding` も一切生じないことが線形化可能に保証される。
     - **(b) 受信 `ref/` 非空の拒否**：同一スナップショット版 `snapRev` で `/t/<tenant>/ref/volume.storage.nayutar/<name>/` を `Range(prefix, snapRev, limit=1, "")` し、1 件でも存在すれば `reason = "VolumeInUse"` で拒否する。
     - **(c) バインド済みボリュームのノード解放未完了の拒否**：`spec/binding/node` が存在する場合、`status/node/stageState` が不在または `.unstaged` であること、かつ（`status/node/volumeHandle` 不在、または `reclaimPolicy == .retain` かつ `status/node/reclaimState` が不在／`.retained`、または `reclaimPolicy == .delete` かつ `status/node/reclaimState == .deleted`）を満たさなければ `reason = "VolumeNotReleased"` で拒否する。
   - **削除ガード `Txn` の厳密仕様**：上記 (a)〜(c) をすべて満たしたとき、`Objects.Delete` は比較条件 `Cmps = [store.Cmp{Key: oKey, Op: store.CmpEqual, ModRev: kv.ModRev}]`（加えて `tenant.Registry` フェンス、および `controller:volume` 経由時は [[0110]] の `reconciler` term フェンス）と操作 `Ops = [OpDelete(oKey), OpDelete(ownKey)]`（`volume` 自身は `Ref` を持たないため送出側 `ref/` は空）からなる単一 `Txn` を実行する。条件 (a) により `kv.ModRev` の時点で `spec/releaseRequested == true` が確定済みであるため、`snapRev` での `ref/` 空確認は `Txn` コミット時点まで単調に保持される。

3. **未バインドボリュームの削除手順**：
   - `spec/binding` 不在のボリュームに対し、ユーザが `spec/releaseRequested = true` を書き込む（単調・取消不可）。受信 `ref/` が空であればノード側アンステージ／回収を待つ必要はなく、ユーザの `DELETE` または `controller:volume` の `Objects.Delete(vol, latest.ModRev)`（`reconciler` term フェンス付き）が上記ガード `Txn` を通過して即座にレコードを削除する。

4. **バインド済みボリュームの 2 段階解放・削除シーケンス**：
   - **手順 1（解放要求と新規参照遮断）**：ユーザが `volume` に `spec/releaseRequested = true` を書き込む（単調・取消不可）。決定 5.1 の `TargetRefGuard` と `core/resource/objects.go:541` の `ModRev` 比較により、以後の新規 `unit` からの `Ref` 追加は完全に遮断される。スケジューラも決定 4 により未配置消費者の配置を止める。
   - **手順 2（消費者の終了とノード側アンパブリッシュ／アンステージ確認）**：参照中の全 `unit` が削除または参照解除されると、[[0026]] の同一 CAS `Txn` で `/t/<tenant>/ref/volume.storage.nayutar/<name>/...` が消え、バインド先ノード `N` の `lk-node` が各 `unit` の統一 LIFO 解放（`StopProbes` → `StopAppContainers`［[[0097]] の追跡 `ActionDeleteTask` 再試行付き］ → `StopSidecarContainers`/`CleanupInitContainers` → `CleanupProjections` → `UnpublishVolumes`［`NodeUnpublishVolume`＋`scratch` 破棄；最後のローカル消費者終了時のみ `NodeUnstageVolume`］ → `DelCNI` → `RemoveNetns`）を実行する。ノード `N` 上の最後の参照 `unit` の `NodeUnpublishVolume` および（`STAGE_UNSTAGE_VOLUME` 時）`NodeUnstageVolume` が完了すると、`lk-node` は `meta/revision`・`meta/uid`・`spec/binding/node == N` の `OpTest` 付き `PatchStatus`（`NodeVolumeStatusScope`）で `status/node/stageState = .unstaged` を書き込む（最後の消費者 `unit` とその `ref/` 削除後も、`spec/binding/node == N` に基づく [[0112]] §6 のノード制限行により認可される）。アンパブリッシュまたはアンステージが再試行上限を超えた場合は fail-closed で `status/node/stageState = .teardownFailed` を記録し、以後の回収・削除を止める。
   - **手順 3（`controller:volume` による `.releasing` 遷移）**：`lk-reconciler` の `controller:volume` は、`spec/releaseRequested == true`、受信 `ref/` が空、かつ `status/node/stageState` が不在または `.unstaged` であることを確認すると、`status/phase = .releasing`（`status/condition/Releasing = { state = .true, reason = "ReleaseRequested" }`）へ遷移させる。
   - **手順 4（ノード側 `DeleteVolume` または保全確認）**：ノード `N` の `lk-node` は `GET /sys/nodes/{node}/volumes?watch=true`（`{node} == N`、テナント横断で `spec/binding/node == N` にサーバ側フィルタする投影ルート、`GET /sys/nodes/{node}/units` と対称、[[0109]]・[[0112]] §6）で自ノードへバインド済みの `volume` を監視し（最後の `unit` 削除後に `lk-node` が再起動して当該テナントの配置 `unit` が 0 件でもテナント名を発見できる；`ref/` 空でも許可）、`status/phase == .releasing` かつ `status/node/stageState != .staged`（かつ `!= .teardownFailed`）を観測すると：
     - `provisioningMode == .nodeLocal` かつ `reclaimPolicy == .delete` かつ `status/node/volumeHandle` 設定済みなら、`Controller.DeleteVolume(volumeHandle)` を冪等呼び出し（`NotFound` は成功）し、ノード局所の所有権センチネルを除去したうえで `status/node/reclaimState = .deleted` を `PatchStatus` で書き込む。
     - `reclaimPolicy == .retain`（または `volumeHandle` 未作成）なら、`DeleteVolume` を呼ばずに実体データを保全し、`status/node/reclaimState = .retained` を `PatchStatus` で書き込む。
   - **手順 5（`controller:volume` による最終レコード削除）**：`controller:volume` は `status/phase == .releasing`、受信 `ref/` 空、`status/node/stageState` 不在または `.unstaged`、および `reclaimPolicy` と整合する `status/node/reclaimState`（`.deleted` または `.retained`）を確認した後、`status/phase = .released` への確定（または直接）を経て `reconciler` term フェンス付き `Objects.Delete(vol, latest.ModRev)` を発行する。`lk-gate` の `DeleteGuard` が条件 (a)〜(c) を再確認し、上記ガード `Txn` でレコードと `own/` を原子的に削除する。

5. **ノード恒久喪失時の管理者強制解放ルート（[[0112]] Cedar アクション）**：
   - バインド先ノード `N` が恒久故障して二度と `.unstaged`/`.deleted` を報告できない場合、自動バイパスは一切行わない。代わりに、クラスタ管理者専用の明示的な強制解放サブリソースルート **`POST /t/{tenant}/o/storage.nayutar/volume/{name}/force-release`** を設ける。
   - **認可（[[0112]]）**：[[0112]] にテナントオブジェクト操作アクション **`Nayutar::Action::"ForceReleaseVolume"`**（リソース `Nayutar::Object::"<tenant>/volume.storage.nayutar/<name>"`）を定義し、`Nayutar::Group::"cluster-admin"` のみに許可する。通常の `PatchStatus` で管理者が `status/node/**` を直接書き換える権限は開かず、`NodeVolumeStatusScope` の分離を維持する。
   - **要求本文とサーバ側 fail-closed 前提条件**：要求は LKAL-JSON 本文で `expectedModRev`・`expectedUID`・必須の非空監査理由 `reason` を指定する。`lk-gate` は同一スナップショットで次を検証し、1 つでも満たさなければ HTTP `409 Conflict` で拒否する：
     1. 対象 `volume` が `spec/binding/node == N` を持ち、かつ `spec/releaseRequested == true` であること。
     2. 受信 `ref/`（`/t/<tenant>/ref/volume.storage.nayutar/<name>/`）が空であること（残存参照があれば `VolumeInUse`）。
     3. バインド先ノード `N` が恒久喪失または廃止済みであること：`/sys/nodes/<N>` が不在（管理者が `DELETE /sys/nodes/<N>` 済み）、または `/sys/nodes/<N>` が `state == .notready && evictable == true` であること（`.ready` の稼働中ノードに対する強制解放は `reason = "BoundNodeStillActive"` で拒否する）。
   - **原子的遷移と監査**：`lk-gate` は `volume` の `expectedModRev` 比較と `/sys/nodes/<N>` の状態比較（不在 `ModRev == 0` または読込時の `ModRev` 一致）を同一 CAS `Txn` に含め、`status/node/stageState = .unstaged` および `status/node/reclaimState`（`reclaimPolicy == .delete` なら `.deleted`、`.retain` なら `.retained`）、ならびに `status/condition/Releasing = { state = .true, reason = "AdminForceReleased" }` を書き込み、[[0112]] §8 の監査ログへ `action = "ForceReleaseVolume"`・`reason`・喪失ノード `N` を記録する。以後、`controller:volume` が手順 5 の通常経路でレコードを削除する。

### 6. `lk-node` の CSI Node gRPC クライアントとローカルドライバの `CreateVolume`/`DeleteVolume`

- **ドライバプロセス配置とソケット経路（YAML 不使用）**：
  - CSI ドライバはホスト上の常駐プロセス（`containerd`・`lk-node` と並ぶホストサービス）として起動し、Kubernetes の DaemonSet / CSIDriver YAML や `node-driver-registrar` サイドカーは用いない。
  - 各ドライバは `lk-node` の状態ディレクトリ `<stateDir>`（[[0114]]）配下の専用 Unix ドメインソケット **`<stateDir>/csi/<driver>/csi.sock`**（親ディレクトリ `0700`・root 所有、コンテナからは不可視）で待ち受ける。
  - `lk-node` 設定は既存の `core/node/node.schema.lkal` を拡張し（[[0114]]、別スキーマ `daemon.schema.lkal` は作らない）、新規 `csi` ブロック（`drivers` マップ：`<driver> -> { socket, provisioningMode = .nodeLocal | .external }`、省略時のソケット既定は `<stateDir>/csi/<driver>/csi.sock`）から読み込む。
- **ノード認可境界（[[0112]] §6 との整合）**：`lk-node`（主体 `Nayutar::Node` `/node/<node>`、`ActorID = node:<node>`、[[0111]]）に対する `storage.nayutar/volume` の認可は、[[0112]] §6 のノード制限表に従い、**`spec/binding/node == caller.node`** を満たすボリュームに対して **テナント横断投影 `GET /sys/nodes/{node}/volumes`（`?watch=true`、`{node} == caller.node`）・`Get`・ノード限定 `Watch`（`spec/binding/node == caller.node` にサーバ側フィルタ）・`PatchStatus`（`status/node/**` のみ）** を許可する。この許可は **`ref/` 逆参照の有無にもテナント内アクティブ `unit` の有無にも依存しない**ため、最後の消費者 `unit` とその `ref/` が削除された後や `lk-node` 再起動後の `.unstaged` 報告・`.releasing` 発見／監視・`Controller.DeleteVolume`・`reclaimState` 報告でも `403` やテナント未知でデッドロックしない（未バインドまたは他ノードバインドのボリュームへの `PatchStatus`/ノード限定 `Watch`、他ノードの `/sys/nodes/{node}/volumes`、無フィルタ `List`/`Watch`、および `spec` 書き込みは `403 Forbidden`）。
- **ローカルドライバの `CreateVolume`/`DeleteVolume` の呼び出し主体**：
  - `provisioningMode = .nodeLocal` のドライバでは、**バインド先ノード `N` 上の `lk-node` 自身**がローカル UDS 経由で CSI `Controller.CreateVolume` / `Controller.DeleteVolume` を呼び出す。`lk-reconciler` からノードへの逆方向プロキシ RPC は設けない。
  - **分割脳の防止**：`lk-node` が `CreateVolume` を実行してよいのは、`volume.spec.binding.node == <自ノード名>` が `lk-gate` 上で確定しており、`spec/releaseRequested` が未設定で、かつ `volume.status.node.volumeHandle` が未設定のときに限る。作成名には冪等キー `<tenant>/<volume-uid>` を渡し、`accessibility_requirements` に `{"topology.nayutar.io/node": N}` を指定する。成功後、`lk-node` は `meta/revision`・`meta/uid`・`spec/binding/node == N` の `OpTest` 付き `PatchStatus`（[[0098]]・[[0112]] と同一フェンス契約）で `status/node/{volumeHandle, volumeContext, capacityBytes, stageState = .unstaged, reclaimState = .none}` を書き込む。これを観測した `controller:volume` が `status/phase = .bound`・`status/condition/Bound = { state = .true }`・`status/condition/Provisioned = { state = .true }` を確定する。
  - 将来（G2 以降）のネットワーク型 CSI ドライバ（`provisioningMode = .external`）では、制御面側 `controller:volume` が外部 Controller サービスへ `CreateVolume`/`DeleteVolume` を発行し、`lk-node` は Node サービスと `status/node/stageState` 報告のみを行う設計へ無変更で拡張できる。
- **ユニット単位の経路レイアウト（[[0114]] 準拠）**：ユニット単位の `<stateDir>/sandboxes/<SandboxID>/` 経路レイアウト正本表は [[0114]] が所有する。本 ADR はそのうち `<stateDir>/sandboxes/<SandboxID>/volumes/`（CSI 公開マウント）および `<stateDir>/sandboxes/<SandboxID>/scratch/`（一時 `scratch` マウント）を使用する。ノード大域の CSI ステージングディレクトリ（`<stateDir>/volumes/staged/<volume-uid>/globalmount`）および所有権センチネル（`<stateDir>/volumes/meta/<volume-uid>/ownership-applied`）はサンドボックス単位経路から明確に分離する。
- **`lk-node` が呼び出す CSI v1 Identity / Node RPC と統一ライフサイクル順序**：
  - 起動・登録時：`Identity.Probe` → `Identity.GetPluginInfo`（返却 `name` が設定の `<driver>` と完全一致しなければ fail-closed）→ `Identity.GetPluginCapabilities` → `Node.NodeGetInfo`（`node_id`・`max_volumes_per_node`・`accessible_topology` を取得）→ `Node.NodeGetCapabilities`（`STAGE_UNSTAGE_VOLUME`・`VOLUME_MOUNT_GROUP` の有無を記録）。これらを [[0114]] の `/sys/node-inventory/<node>` の `csiDrivers` 欄へ報告する。
  - **統一起動順序**（`core/node/lifecycle`）：(1) `PrepareNetns`（`ActionCreateNetns`）→ `AddCNI`（`ActionAddCNI`、`resolv.conf` および活性サブネットリースを含む）→ (2) **`StageAndPublishVolumes`**（本 ADR）→ (3) `PrepareProjections`（[[0118]]：`tmpfs` マウント＋原子的ファイル生成）→ (4) `RunInitContainers` / サイドカー init（[[0119]]）→ (5) `StartAppContainers`（[[0089]]・[[0120]]：`ActionEnsureImage` → `ActionCreateContainer` → `ActionStartTask`）→ (6) `StartProbes`（[[0119]]）。`StageAndPublishVolumes` は次を実行する：
    1. 各 `scratch` ボリュームについて `<stateDir>/sandboxes/<SandboxID>/scratch/<volume-name>` を作成（`medium = .memory` は `tmpfs` マウント）する。
    2. 各永続 `volume` について、ドライバが `STAGE_UNSTAGE_VOLUME` を持つ場合は未ステージ（ノード内 `(volume_id)` 参照計数 `0 → 1`）のときに `Node.NodeStageVolume` を `<stateDir>/volumes/staged/<volume-uid>/globalmount` へ呼び出す。
    3. ユニットごとに `Node.NodePublishVolume` を **`<stateDir>/sandboxes/<SandboxID>/volumes/<volume-name>/mount`** へ呼び出す（`readonly`・`volume_context`・`volume_capability` を渡し、`status/node/stageState = .staged` を記録する）。
    4. 決定 8 の初回公開所有権適用を行い、`containerd` の `BuildSpecOpts`（`core/node/containerd/adapter.go:331`）へ `specs.Mount`（`subPath` 指定時は `os.Root` で安全解決した下位パス、`readOnly` 時は `ro`）を渡す。`mounts`・`volumeMounts`・`projectedMounts`（[[0118]]）の統合時は、親マウントが入れ子マウントを覆い隠さないよう**正準 `destination` パス深さ昇順、同深さは辞書順昇順**で整列する。
  - **統一完全ティアダウン順序（厳密な LIFO）**：ユニット停止・ロールバック・起動時照合（`ReconcileUnit`、`core/node/containerd/adapter.go:647`、[[0097]]）時は、`StopProbes` → `StopAppContainers`（[[0097]] の追跡 `ActionDeleteTask` 再試行付き）→ `StopSidecarContainers`/`CleanupInitContainers` → `CleanupProjections`（[[0118]]）→ **`UnpublishVolumes`**（本 ADR）→ `DelCNI`（`ActionDelCNI`）→ `RemoveNetns`（`ActionRemoveNetns`）を実行する。`UnpublishVolumes` は次を実行する：
    1. ユニットごとに `Node.NodeUnpublishVolume` を呼び出す。
    2. ユニットの `scratch` ディレクトリ（`medium = .memory` の場合は `MNT_DETACH` アンマウント後）を削除する。
    3. `STAGE_UNSTAGE_VOLUME` を持つ場合、ノード上の最後のローカル消費者が終了した時点（参照計数 `1 → 0`、**`PhaseBackoff` 再起動を除く**）でのみ `Node.NodeUnstageVolume` を呼び出し、完了後に `status/node/stageState = .unstaged` を `PatchStatus` で書き込む（`STAGE_UNSTAGE_VOLUME` を持たないドライバでは最後のローカル消費者終了時に `.unstaged` を書き込む）。
  - **`PhaseBackoff` 再起動時の意味論**：`PhaseBackoff` 遷移時はサンドボックス単位の完全 LIFO ティアダウン（`StopProbes` → `StopAppContainers` → `StopSidecarContainers`/`CleanupInitContainers` → `CleanupProjections` → `UnpublishVolumes`［`NodeUnpublishVolume`＋`scratch` 破棄］ → `DelCNI` → `RemoveNetns`）を実行する一方、**ノード大域の `NodeStageVolume` はバックオフ再起動を跨いでステージ済み状態を維持する**（`tmpfs` 機密の確実な破棄と LIFO 不変条件を保ちつつ、冗長な CSI アンステージ／再ステージを避ける）。

### 7. 最初のドライバ：Nayutar 自前の最小ローカル hostpath CSI ドライバ（`cmd/lk-csi-hostpath`）

Nayutar は `kubernetes-csi/csi-driver-host-path` をそのまま同梱・依存せず、公式 CSI v1 プロトコル（`github.com/container-storage-interface/spec` v1.13.0+）に準拠した自前の最小ローカル hostpath CSI ドライバ **`cmd/lk-csi-hostpath`**（ノードアドオン、ドライバ名 **`local.csi.nayutar.io`**）を同梱する。

- 実装範囲：`Identity`（`GetPluginInfo`・`GetPluginCapabilities`・`Probe`）、`Controller`（`ControllerGetCapabilities`・`CreateVolume`・`DeleteVolume`・`ValidateVolumeCapabilities`）、`Node`（`NodeGetInfo`・`NodeGetCapabilities` で `VOLUME_MOUNT_GROUP` を広告、`NodePublishVolume`・`NodeUnpublishVolume`）。単純なディレクトリ bind 型であるため `STAGE_UNSTAGE_VOLUME` は不要だが、`lk-node` の CSI クライアント側は `NodeStageVolume` / `NodeUnstageVolume` を完全実装する。
- セキュリティ境界：実体ディレクトリを `<dataRoot>/volumes/<volume-id>/data` に閉じ込め、`<volume-id>` の厳格な文法検証と `os.Root` 境界検査によりパストラバーサルおよびシンボリックリンク脱出を遮断する。公開は `MS_BIND | MS_NOSUID | MS_NODEV`（`readonly` 時は読み取り専用再マウント）で行い、`.readWriteOnce` / `.readWriteOncePod` 以外の `accessMode` は `InvalidArgument` で fail-closed 拒否する。
- **本番利用上の制約の明示**：`local.csi.nayutar.io` は単一ノードのローカルディスクに依存するため、ノードまたはローカルディスクの障害時にデータ冗長性・自動フェイルオーバー・ノード間マイグレーションを持たない。単一ノード構成およびノード固定型ステートフルワークロード向けの初期ドライバとして位置づけ、分散／ネットワーク型 CSI ドライバは G2 以降の範囲とする。

### 8. 所有権・パーミッション（`uid`/`gid`/`mode`）の初回公開時適用

- ドライバが CSI `VOLUME_MOUNT_GROUP` を広告し、かつ `volume.spec.ownership.gid` が指定されている場合、`lk-node` は `VolumeCapability.MountVolume.volume_mount_group` に 10 進文字列の GID を渡す。
- ただし CSI `VOLUME_MOUNT_GROUP` はグループ ID のみを運び、ファイル所有者 `uid` とディレクトリ `mode` を表現できない。そこで `lk-node` は `volume.spec.ownership`（`uid`・`gid`・`mode`）を**初回公開時のみ**適用する。
  - ボリューム実体ディレクトリ（コンテナに公開される `data/`）の**外側**にあるノード局所メタデータ経路（`<stateDir>/volumes/meta/<volume-uid>/ownership-applied`）を初期化センチネルとして用いる（コンテナから不可視であり改ざんできない）。
  - `NodePublishVolume` 成功直後、センチネルが未作成であれば、公開ルートディレクトリに対して非再帰の `chown(uid, gid)` および `chmod(mode)`（`0[0-7]{3}`）を実行し、適用済み `(uid, gid, mode)` の記録をセンチネルへ原子的に書き込む（`O_CREAT | O_EXCL` + rename）。
  - 2 回目以降の公開（コンテナ再起動やユニット再作成）ではセンチネルが存在するため、`lk-node` は一切の再帰 `chown`/`chmod` を行わない（O(1) 起動時間を保ち、アプリ自身が作成した下位ファイル権限を上書きしない）。

### 9. CSI 呼び出しの失敗分類・冪等性・フェイルクローズ

- 全 CSI RPC に `sim.Clock`（`core/sim/interfaces.go:19`）駆動の有界タイムアウト（Node RPC 既定 30 秒、Create/Delete 既定 60 秒）を課す。
- **再試行可能誤り**（gRPC `Unavailable`・`DeadlineExceeded`・`Aborted`・`ResourceExhausted`・一時的 `Internal`）：`sim.Clock` 上の有界指数バックオフで再試行する。全呼び出しは CSI 仕様の冪等性契約（同一引数での再送は既に目標状態にあれば `OK`）に依拠する。
- **非再試行誤り**（`InvalidArgument`・`FailedPrecondition`・`PermissionDenied`・`OutOfRange`・`Unimplemented`、および `CreateVolume` の容量不一致による `AlreadyExists`）：即座に失敗確定とし、`unit.status.condition.Ready = { state = .false, ... }` または `volume.status.condition.Provisioned = { state = .false, ... }` に構造化理由を記録する。
- **解放時の冪等性**：`DeleteVolume`・`NodeUnpublishVolume`・`NodeUnstageVolume` における `NotFound` は解放済み（成功）として扱う。一方、解放系 RPC が再試行上限を超えて失敗し続けた場合、`core/node/lifecycle` は [[0097]] の `ActionDeleteTask` 失敗と同じく fail-closed な終端相 **`PhaseTeardownFailed`** へ遷移し、`lk-node` は `volume.status.node.stageState = .teardownFailed` を記録して、マウント残留のままボリューム解放済みと誤認することを防ぐ。

### 10. 検証オラクル・保護対象 Lean 変更の宣言・検証コマンド

実装完了の判定基準を次の 4 層オラクルに固定する。

1. **スキーマ・所有権・削除ガード・スケジューラ単体試験（`core/storage`・`core/resource`・`core/work`・`core/controller`）**：`volume.schema.lkal` / `unit.schema.lkal` / `workload.schema.lkal` のコンパイル・既定値補完・`key-ref`・`scratch` と `volume` の相互排他および `K102` 拒否・`0[0-7]{3}` モード検証・`subPath` 脱出拒否・`spec/binding` バインド後不変性・`spec/releaseRequested` 単調性および設定後の `spec/binding` 追加拒否・`Objects.checkRefs` の `TargetRefGuard`（`VolumeReleasing`、および未認可時の `denied_ignores_presence`）・`Objects.Delete` の `DeleteGuard`（未バインド／バインド共通の `ReleaseNotRequested`・`VolumeInUse`・`VolumeNotReleased`、並行 `unit` 参照追加との TOCTOU 非発生）・`POST .../force-release`（`ForceReleaseVolume`、`BoundNodeStillActive` 拒否）・`ScopesDisjoint`（`WorkloadControllerScope` / `UnitPlacementControllerScope` / `VolumeControllerScope` / `NodeVolumeStatusScope`）・遅延バインド競合を含むピン選択と `VolumePinConflict` / `VolumeExclusiveConflict` / `VolumeReleasing` の決定論的単体試験。
2. **偽 CSI サーバ＋`nodesim` 決定論試験（`core/node/csi`・`core/node`）**：`testing/synctest` とインメモリ偽 CSI gRPC サーバ上で、`Identity` / `Controller` / `Node` 全 RPC、`STAGE_UNSTAGE_VOLUME` 有無、`VOLUME_MOUNT_GROUP` 有無、重複呼び出しの冪等性、再試行可能／不可の gRPC ステータス分類、初回公開時のみ `chown`/`chmod` される性質、`scratch`（`.disk`/`.memory`）の作成・共有・削除、OCI `Spec.Mounts` のパス深さ昇順＋辞書順整列、および `StopProbes`→`StopAppContainers`→`StopSidecarContainers`/`CleanupInitContainers`→`CleanupProjections`→`UnpublishVolumes`→`DelCNI`→`RemoveNetns` の厳密 LIFO（`PhaseBackoff` 時の `NodeStageVolume` 維持を含む）と `PhaseTeardownFailed` / `status/node/stageState = .teardownFailed` を検証する。
3. **上流 `csi-sanity` 適合試験（コミット済み試験としての実装義務）**：`kubernetes-csi/csi-test`（v5.4.0、CSI v1.12+ 準拠）の `csi-sanity` を `cmd/lk-csi-hostpath` の UDS エンドポイントへ実行し、CSI 仕様適合性を機械検証する。本 ADR の実装時に、固定の一時パスへ依存しない自己完結のコミット済み試験 `TestCSISanity`（`cmd/lk-csi-hostpath` 配下へ追加、`//go:build linux`）としてリポジトリへ組み込むことを実装義務とする。
   - **入力**：実装時に追加する `cmd/lk-csi-hostpath`（ドライバ名 `local.csi.nayutar.io`）と、試験内で `t.TempDir()` から確保する独立作業ディレクトリ `<workDir>` 配下の UDS ソケット `<workDir>/csi.sock` および `<dataRoot>`（`<workDir>/data`）、ならびに `kubernetes-csi/csi-test` v5.4.0 の `csi-sanity` バイナリ。
   - **再現手順**：(1) `TestCSISanity` が `t.TempDir()` で `<workDir>` を作成し、`dataRoot = <workDir>/data`・待受 UDS `unix://<workDir>/csi.sock` で `cmd/lk-csi-hostpath` の gRPC サーバを起動する、(2) `csi-sanity --csi.endpoint=unix://<workDir>/csi.sock` を実行し、`Identity`（`GetPluginInfo`・`GetPluginCapabilities`・`Probe`）・`Controller`（`CreateVolume`・`DeleteVolume`・`ValidateVolumeCapabilities`）・`Node`（`NodeGetInfo`・`NodeGetCapabilities`・`NodePublishVolume`・`NodeUnpublishVolume`、重複呼出の冪等性および不正引数拒否）の全該当ケースを実行する、(3) 終了時に gRPC サーバを停止し `<workDir>` 配下のマウント残留が無いことを確認して回収する。
   - **期待される観測出力（合格条件）**：実装済み能力に対応する全 CSI v1 契約テストが失敗 0 件（終了コード 0）で通過し、未広告能力（`STAGE_UNSTAGE_VOLUME`・スナップショット・ブロックボリューム等）のみ能力宣言どおりスキップされ、`<workDir>` 外への残存マウント・ファイルリークが 0 件であること（本 ADR 段階では未実装・未実行であり、実装完了時の必須コミット試験とする）。
4. **実 Linux＋containerd スモーク試験（`//go:build linux && containerd`）**：`cmd/lk-csi-hostpath` と `lk-node` と実 `containerd` を使い、`uid`/`gid`/`mode` を宣言した `volume` と `scratch` をマウントして所有者・権限・書込永続性・ユニット再起動後のデータ残存と再 `chown` 非実行・ファイナライザなし削除シーケンス（`reclaimPolicy = .delete`/`.retain` の差異）を実機で検証する。
5. **保護対象 Lean 定義・定理主張の変更範囲（ユーザー適用）**：
   - `spec/Nayutar/Keyspace.lean`（`/sys/node-storage` 不採用のため変更なし）および `spec/Nayutar/Refs.lean`（`DeleteGuard` はストア結合 `core/resource` のガードであり純粋核 `DeleteDelta` の 8 定理は不変）は変更しない。
   - **`spec/Nayutar/Esr.lean`**：変更する保護対象定義は `workloadControllerScope`（`spec/Nayutar/Esr.lean:443-475`）であり、その `ownershipScopes` に `{ matchKind := .subtree, prefixPath := ["spec", "volumes"], allowDelete := true }` を追加する（`unitPlacementControllerScope.readOnlySys` の変更は [[0121]] が所有する）。`spec/Nayutar/Statements/Esr.lean` でスコープ定義に言及する保護対象定理は `workload_guarantee`・`placement_guarantee`・`two_layer_composed_core_esr`・`reconcile_workload_in_scope`・`reconcile_placement_in_scope` の **5 定理**のみである（本 ADR の `workloadControllerScope` 変更が直接または `WorkloadGuarantee` 経由で関与するのは `workload_guarantee`・`two_layer_composed_core_esr`・`reconcile_workload_in_scope` であり、他の保護定理はスコープ定義を参照しない）。
   - **`spec/Nayutar/Node.lean`（本 ADR が所有する本 ADR・[[0118]]・[[0119]] の単一統合保護モデルユーザーパッチ）**：`core/node/lifecycle` へ `StageAndPublishVolumes` / `UnpublishVolumes`（本 ADR）・`PrepareProjections` / `CleanupProjections`（[[0118]]）・`PhaseInitializing` / `RunInitContainers` / サイドカー / `StartProbes` / `StopProbes` / `probeLivenessFailed`（[[0119]]）および `PhaseBackoff` の全サンドボックス LIFO 解放を**1 回の統合パッチ**として反映する（[[0118]]・[[0119]] は本項を参照する）。変更される `spec/Nayutar/Node.lean` の保護対象定義の和集合は次の 18 定義である：`Spec`（`:32`）・`Phase`（`:77`）・`ContainerSlot`（`:104`）・`State`（`:128`）・`initState`（`:146`）・`resourcesEmpty`（`:150`）・`slotHierarchyOk`（`:184`）・`wellFormed`（`:193`）・`SlotHierarchy`（`:227`）・`Hierarchy`（`:236`）・`WellFormed`（`:244`）・`Action`（`:271`）・`nextStep`（`:314`）・`EventKind`（`:371`）・`Event`（`:394`）・`canCreateContainer`（`:405`）・`applyEvent`（`:418`）・`run`（`:731`）（`backoffMs`［`:72`］は変更しない）。`spec/Nayutar/Statements/Node.lean` 全 15 定理のうち、`backoffMs` のみに依存する `backoff_bounded_and_monotone`（`:124-128`）は**不変**であり、意味が変化する保護対象定理は次の **14 定理**である：`step_preserves_hierarchy`（`:7`）・`delete_container_requires_task_stopped`（`:12`）・`del_cni_reverse_and_safe`（`:33`）・`remove_netns_requires_clean_stack`（`:44`）・`stopped_has_no_leaks`（`:56`）・`kill_requires_grace_elapsed`（`:63`）・`restart_policy_sound`（`:74`）・`backoff_resets_after_healthy_run`（`:130`）・`multi_container_forward_order`（`:144`）・`multi_container_reverse_teardown_order`（`:156`）・`multi_container_lifecycle_witness`（`:169`）・`task_delete_failure_retains_task_created`（`:270`）・`teardown_failed_preserves_lifo`（`:299`）・`task_delete_retry_witness`（`:311`）。あわせて [[0119]] の新規保護定理 2 件（`init_containers_complete_before_apps`・`liveness_failure_triggers_restart_policy`）を同パッチで `spec/Nayutar/Statements/Node.lean` と `spec/comparator.json` へ追加する。
   - 上記の保護対象 Lean ファイルおよび `spec/comparator.json` の変更は、対応する Go / DRT 変更に先立ち、**ユーザーがリポジトリ外パッチとして適用する**（エージェントは編集しない）。

検証コマンド：

```sh
lkal schema check core/storage/volume.schema.lkal core/work/unit.schema.lkal core/work/workload.schema.lkal core/node/node.schema.lkal
go test ./core/storage/... ./core/resource/... ./core/work/... ./core/node/... ./core/controller/...
go test -tags drt ./core/drt/... -run TestNode
go test -tags "linux containerd" ./core/node/... -run TestCSIVolumeSmoke
go test -tags linux ./cmd/lk-csi-hostpath/... -run TestCSISanity
```

## 根拠（調査結果・出典）

1. **内部不変条件（葉パス所有権・単一アクタ・非交スコープ・`ref/` 索引）**：[[0013]]・[[0030]] の単一所有者排他と [[0051]] の `ScopesDisjoint`、[[0098]] のノード所有ステータス分離、および [[0104]] の `controller:unit-placement` 単一アクタ原則により、`volume.spec.binding/**` は `controller:volume`、`volume.status.node/**` は `node:<N>`、`unit.spec.volumes/**` は `WorkloadUnitScope`、`unit.spec.placement/**` は `PlacementUnitScope` にそれぞれ衝突なく分離できる。また [[0026]] の逆参照索引を活かすため、`unit` の `spec/volumes/*/volume` を非 `variant` の `.ref` として配置し、`Objects.Delete` の `DeleteGuard` と `status/node` 確認でファイナライザなしに安全な削除を保証する。
2. **CSI v1 仕様（v1.13.0 / v1.14.0）**：`NodeStageVolume`・`NodePublishVolume`・`NodeUnpublishVolume`・`NodeUnstageVolume`・`CreateVolume`・`DeleteVolume` の冪等性要件、トポロジ制約 `accessibility_requirements`、および Node 能力 `STAGE_UNSTAGE_VOLUME` と `VOLUME_MOUNT_GROUP`（`MountVolume.volume_mount_group`）は公式 CSI 仕様に基づく。
   - 出典：https://github.com/container-storage-interface/spec/blob/v1.13.0/spec.md
   - リリース一覧（最新 v1.14.0）：https://github.com/container-storage-interface/spec/releases
3. **`kubernetes-csi/csi-driver-host-path` の位置づけと警告**：上流 README はデモ・CI 試験専用であり、多数の偽実装と非標準プラクティスを含むため実ドライバの実装例にも本番利用にも使うべきでないと明記している。また単一ノード限定のローカル経路でありノード障害時にデータ到達性を失う。
   - 出典：https://github.com/kubernetes-csi/csi-driver-host-path
   - リリース：https://github.com/kubernetes-csi/csi-driver-host-path/releases
4. **CSI 適合試験 `csi-sanity`（`kubernetes-csi/csi-test` v5.4.0）**：v5.4.0 は CSI v1.12.0 仕様に対応し、UDS 経由でドライバの `Identity`/`Controller`/`Node` 契約と冪等性を自動検証できる。
   - 出典：https://github.com/kubernetes-csi/csi-test/releases/tag/v5.4.0
5. **Kubernetes のローカル永続ボリューム・`WaitForFirstConsumer`・`nodeAffinity`**：ローカルストレージは単一ノードの障害ドメインに固定されるため、最初の消費者スケジューリングまでバインドを遅延させ、バインド後は `nodeAffinity` で配置先を当該ノードへ固定しなければスケジューリング不能やデータ喪失が起きる。
   - 出典：https://kubernetes.io/docs/concepts/storage/volumes/
   - 出典：https://kubernetes.io/docs/concepts/storage/persistent-volumes/
6. **Kubernetes `fsGroup` / `fsGroupChangePolicy` と CSI `VOLUME_MOUNT_GROUP` の比較**：Kubernetes の既定 `fsGroupChangePolicy: Always` は毎起動時に全ファイルへ再帰 `chown`/`chmod` を行うため大規模ボリュームで起動遅延を引き起こし、`OnRootMismatch` で緩和された。さらに Kubernetes v1.26 で安定化した CSI `VOLUME_MOUNT_GROUP` 委譲でも表現できるのはグループ ID（`gid`）のみで `uid` と `mode` は運べない。Nayutar は初回公開時のみ非再帰で `uid`/`gid`/`mode` を適用しセンチネルで記録することで、表現力と O(1) 起動時間の双方を満たす。
   - 出典：https://kubernetes.io/docs/concepts/storage/volumes/ （セキュリティコンテキストおよび CSI `VOLUME_MOUNT_GROUP` の節）
   - 関連 KEP（`kubernetes/enhancements`）：https://github.com/kubernetes/enhancements

## 検討した代替案

1. **Kubernetes 型の `PersistentVolume` + `PersistentVolumeClaim` + `StorageClass` 3 資源分割をそのまま導入する案**
   - **棄却理由**：PV/PVC 分割はクラスタ共通資源と namespace 資源を仲介するための設計であり、テナントを最上位境界として namespace を廃した Nayutar（[[0001]]・[[0006]]）では不要な間接層とテナント境界の複雑化を招く。単一のテナント内 `storage.nayutar/volume` 種別の方が参照検査（[[0026]]）・所有権（[[0030]]）・認可（[[0112]]）のすべてが直接的かつ堅牢である。
2. **Kubernetes 型の `meta/finalizers` と `deletionTimestamp` を封筒に導入してボリューム削除を守る案**
   - **棄却理由**：`core/resource/envelope` の 7 欄 `meta` 契約と `Envelope.lean`（10 保護定理）および全書き込み入口の意味論を全面改変する必要がある。`storage.nayutar/volume` の削除保護は、既存の `ref/` 逆参照索引（[[0026]]）に対する `DeleteGuard` と、ノード所有 `status/node` 確認による 2 段階解放プロトコルで封筒契約を崩さずに完結できる。
3. **`lk-reconciler` からノード上のローカル CSI ドライバへネットワーク経由で逆方向 gRPC 接続して `CreateVolume`/`DeleteVolume` を呼ぶ案**
   - **棄却理由**：制御面から各ワーカーノードへの着信 RPC サーバと専用の相互認証経路を新たに設ける必要があり、ノードから `lk-gate` への外向き mTLS に通信方向を統一するセキュリティ境界（[[0109]]・[[0112]]・[[0114]]）を壊す。`controller:volume` が `spec/binding/node` を CAS で 1 回限り確定した後に当該ノードの `lk-node` がローカル UDS で `CreateVolume`/`DeleteVolume` を呼ぶ方式なら、通信境界を守りつつ分割脳も構造的に防げる。
4. **`kubernetes-csi/csi-driver-host-path` をそのまま同梱して利用する案**
   - **棄却理由**：上流自身が CI デモ用途の偽実装を含み本番・実装見本に不適と警告しており、不要な機能面と外部依存を抱え込む。自前の最小 `cmd/lk-csi-hostpath` を `os.Root` 境界と `csi-sanity` 適合試験付きで実装する方が、信頼境界と保守性の両面で正しい。
5. **コンテナ起動のたびにボリューム全体へ再帰 `chown`/`chmod` を行う案（Kubernetes `fsGroupChangePolicy: Always` 相当）**
   - **棄却理由**：ファイル数に比例した O(N) の起動遅延を招き、さらにアプリケーション自身がサブディレクトリに設定した細粒度権限を破壊する。初回公開時のみの非再帰適用＋外部センチネル記録の方が正確かつ高速である。
6. **ノード障害時にバインド済みローカルボリュームの `spec/binding/node` を書き換えて他ノードへ自動再バインドする案**
   - **棄却理由**：ローカルディスク上の実データを持たない別ノードに空ボリュームを同一名で自動作成・接続すると、ステートフルアプリケーションのサイレントデータ喪失や分散 DB のスプリットブレインを引き起こす。`spec/binding` を 1 回限り不変とすることがデータ安全性の必須条件である。

## 影響とトレードオフ

- **得るもの**：
  - テナント分離・Cedar `Reference` 認可・逆参照索引・葉パス所有権に完全統合された単一リソースの永続ストレージ契約と、ユニット寿命の一時 `scratch` ボリューム契約。
  - Kubernetes 型ファイナライザを封筒に持ち込まずに、参照中削除とアンステージ未完了削除を構造的に遮断する削除プロトコル。
  - CRI・YAML・外部 CSI サイドカーを一切用いずに CSI v1 エコシステム（将来のネットワーク型ブロック／ファイル CSI ドライバを含む）へ接続できる `lk-node` の標準境界。
  - 初回公開時のみの `uid`/`gid`/`mode` 適用による O(1) 起動と、`os.Root` ベースの安全な `subPath` サポート。
- **失うもの・引き受けるリスク**：
  - 初期ドライバ `local.csi.nayutar.io` は単一ノードのローカルディスクに結合するため、ノード恒久障害時は自動復旧せず運用者によるリストアまたは再作成が必要になる。
  - ボリュームの動的容量拡張（`ControllerExpandVolume` / `NodeExpandVolume`）、スナップショット、生ブロックボリューム（`BlockVolume`）、およびネットワーク型ドライバの `ControllerPublishVolume`（Attach/Detach）は本 ADR の範囲外とし、G2 以降の拡張 ADR へ送る。
  - `storage.nayutar/volume` の削除は、未バインド・バインド済みを問わず `spec/releaseRequested = true` の確定を起点とする（未バインドかつ未参照のボリュームは `spec/releaseRequested = true` の直後にノード待機なしで削除可能、バインド済みはノード側解放完了または管理者 `ForceReleaseVolume` を経て削除する）。
- **今後の検証ゲート**：
  - Pre-G1 / G1 ゲート（[[0122]]）で、実 `containerd`・`lk-csi-hostpath`・`lk-node`・`lk-reconciler`・`lk-scheduler`（[[0121]]）を連結した E2E オラクルを通過させる。

## 関連ADR

- [[0001]]：動かさない前提（YAML 禁止・namespace 不在・検証オラクル先行）
- [[0006]]・[[0022]]：テナント最上位キー空間とキー文法
- [[0010]]・[[0025]]・[[0026]]・[[0027]]・[[0101]]：封筒・書き込み時 `Ref` 検査・逆参照索引（決定 6・8・9 の種別限定改定：`TargetRefGuard` と `DeleteGuard`）・種別スキーマ・`WithSpecValidator`
- [[0013]]・[[0030]]・[[0051]]・[[0104]]：葉パス所有権・コントローラ非交スコープ・`controller:unit-placement` 単一アクタ専有
- [[0014]]・[[0024]]・[[0031]]・[[0089]]・[[0097]]・[[0098]]：CRI 不採用の `lk-node`・死活退避・対等複数コンテナ・LIFO 解放・`PhaseTeardownFailed`・配置フェンス付き `PatchStatus`
- [[0037]]・[[0095]]・[[0096]]：`work.nayutar/unit`・LKAL v0.3 スキーマ・構造化デバイス要求と `key-ref` パターン
- [[0109]]・[[0110]]・[[0111]]・[[0112]]・[[0114]]・[[0120]]：制御面プロセス分割と `/sys/` ファミリー一覧・`reconciler` リーダ term フェンス・SVID・mTLS＋Cedar 認可とノード制限・`lk-node` デーモンと `/sys/node-inventory/<node>`・スキーマ版管理
- [[0118]]・[[0119]]・[[0121]]・[[0122]]（兄弟・下流 ADR）：Secret/ConfigMap 射影（`projectedMounts`・`0[0-7]{3}` 統一・統合 `Node.lean` LIFO）・プローブ／`initContainers`／`job`（`initContainers/*/volumeMounts` `key-ref`・統合 `Node.lean` LIFO）・`lk-scheduler`（ピン選択と `csiDrivers` 消費）・E2E オラクル
