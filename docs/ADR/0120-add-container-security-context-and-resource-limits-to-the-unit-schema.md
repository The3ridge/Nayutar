---
title: unit コンテナスキーマに既定で安全なセキュリティコンテキストと cgroup v2 資源要求・上限、ノード側特権許可リストを追加する
status: proposed
date: 2026-12-08
depends-on: ["0001", "0014", "0016", "0027", "0031", "0033", "0037", "0040", "0042", "0047", "0077", "0089", "0095", "0096", "0101", "0102", "0109"]
---

# 0120: unit コンテナスキーマに既定で安全なセキュリティコンテキストと cgroup v2 資源要求・上限、ノード側特権許可リストを追加する

## コンテキスト

Nayutar は [[0014]]・[[0031]]・[[0089]] により、CRI を使わずに `containerd v2.3 LTS`（`go.mod:10` の `v2.3.7`）を直接駆動し、Linux cgroup v2 の起動前検査（`core/node/cgroup.go:26` の `CheckCgroupV2`）、ノード側のランタイム許可リスト（`runtimes`）、および CDI デバイス注入（`core/node/containerd/adapter.go:379` の `withCDIDevices`）を実装している。しかし現行の `core/work/unit.schema.lkal`（`0.3`）および `core/node/containerd/adapter.go:331` の `BuildSpecOpts` は、コンテナのイメージ・引数・環境・マウント・`netns`・CDI のみを OCI Runtime Spec へ写像しており、次の 2 つの重要領域が未定義である。

1. **コンテナ隔離・プロセス権限の制御（セキュリティコンテキスト）**：プロセス UID/GID・補助グループ、Linux ケーパビリティ、`noNewPrivileges`、読み取り専用ルートファイルシステム、seccomp、AppArmor、POSIX `rlimits`、`/dev/shm` サイズがスキーマに存在せず、既定値のまま起動するとイメージ側の既定ユーザ（多くは root）やランタイム既定の権限・無制限な書き込み可能ルート FS がそのまま適用されてしまう。
2. **CPU・メモリ・PID の資源要求と上限（cgroup v2）**：`resources.requests.{cpu,memory}` / `resources.limits.{cpu,memory,pids}` がスキーマにないため、`lk-node` が cgroup v2（`cpu.weight`・`cpu.max`・`memory.low`・`memory.max`・`memory.swap.max`・`pids.max`）でコンテナを隔離できず、また `lk-scheduler`（[[0121]]）が配置判断の入力として消費する正規化済みのユニット資源要求量も定義されていない。

さらに [[0001]] のマルチテナント分離と [[0089]] の fail-closed 設計原則に照らせば、セキュリティ設定は「省略したら既定で安全（secure by default）」であるべきであり、root 実行・ケーパビリティ追加・`unconfined` seccomp/AppArmor・高上限 `rlimits` などの特権的要求は、[[0089]] の `runtimes` 許可リストと同じく**ノード側の明示的な許可リスト**がなければ拒否しなければならない。同時に、Kubernetes v1.37 との往復写像（[[0040]]・[[0047]]）においては、Nayutar の安全な既定値と Kubernetes の緩い暗黙既定値の差異を黙ってすり替えず、意味一致を厳密に保つ必要がある。

## 決定

> 本決定は設計（`proposed`）であり、以下に示す LKAL スキーマ更新・`core/work` / `core/node` / `core/k8smap` の Go 実装・保護 Lean モデルおよび主張・実機 `containerd` 試験はいずれも未実装である。保護 Lean ファイルの変更はユーザーがリポジトリ外パッチとして適用する（決定 2.3）。

### 1. スキーマ版上げ所有・データ構造・所有権・ノード側特権許可リスト・root 検査タイミング

1. **本バッチにおける `unit`・`workload`・`node` スキーマ版上げの単一所有**：
   - **本 ADR が本バッチの埋め込み LKAL 0.3 スキーマ版上げ（`0.3` → `0.4`）を単独で所有する。**
     - `core/work/unit.schema.lkal`：`id = "nayutar:work.nayutar/unit/0.4"`, `version = "0.4.0"`
     - `core/work/workload.schema.lkal`：`id = "nayutar:work.nayutar/workload/0.4"`, `version = "0.4.0"`
     - `core/node/node.schema.lkal`：`id = "nayutar:node/config/0.4"`, `version = "0.4.0"`（既存の `core/node/node.schema.lkal` を直接拡張し、別ファイル `daemon.schema.lkal` は作らない）
   - 同一バッチの兄弟 ADR（[[0114]]・[[0115]]・[[0116]]・[[0117]]・[[0118]]・[[0119]]・[[0121]]）によるこれら 3 スキーマへの欄追加は、すべて本 ADR の `0.4` / `0.4.0` 版上げに束ねる。
2. **対象スキーマと葉パス所有権**：
   - すべてのスキーマは LKAL 0.3（[[0095]]）で記述し、`unit.schema.lkal`・`workload.schema.lkal`・`job.schema.lkal`（[[0119]]）・`node.schema.lkal` の `def "container-spec"`（および [[0119]] の `def "init-container-spec"`）へ `security` と `resources` を追加する。
   - `core/node/node.schema.lkal` には現在 `def "bytes-quantity"` が存在しないため、`core/work/unit.schema.lkal:156-168` と同一の `def "bytes-quantity"` を `core/node/node.schema.lkal` にも定義する。
   - 新設欄はすべて `spec/containers/**`（および [[0119]] の `spec/initContainers/**`）配下に収まるため、葉パス所有権は既存の親所有スコープ `WorkloadUnitScope`（`core/work/schemas.go:159-171`・[[0119]] の `spec/initContainers` 追加を含む正準列挙集合）にそのまま含まれ、`PlacementUnitScope`（`core/work/schemas.go:283`、`spec/placement/**`）との非重複性を維持する。

#### 1.1 セキュリティコンテキストの LKAL 0.3 スキーマ（`def "security-context"`）

```lkal
def "capabilities" {
  type = .record
  field "drop" {
    type = .list
    default = ["ALL"]
    unique = true
    max-items = 64
    items { type = .string, pattern = "ALL|CAP_[A-Z0-9_]+" }
  }
  field "add" {
    type = .list
    unique = true
    max-items = 64
    items { type = .string, pattern = "CAP_[A-Z0-9_]+" }
  }
}

def "seccomp-profile" {
  type = .record
  discriminator = "type"
  field "type" {
    type = .enum
    required = true
    values = [.runtimeDefault, .localhost, .unconfined]
  }
  variant "runtimeDefault" {}
  variant "localhost" {
    field "profile" { type = .string, required = true, min-length = 1, max-length = 253 }
  }
  variant "unconfined" {}
}

def "apparmor-profile" {
  type = .record
  discriminator = "type"
  field "type" {
    type = .enum
    required = true
    values = [.runtimeDefault, .localhost, .unconfined]
  }
  variant "runtimeDefault" {}
  variant "localhost" {
    field "profile" { type = .string, required = true, min-length = 1, max-length = 253 }
  }
  variant "unconfined" {}
}

def "rlimit" {
  type = .record
  field "soft" { type = .int, required = true, min = 0 }
  field "hard" { type = .int, required = true, min = 0 }
  non-decreasing "bounds" = ["soft", "hard"]
}

def "security-context" {
  type = .record
  field "runAsUser"    { type = .int, min = 0, max = 4294967294 }
  field "runAsGroup"   { type = .int, min = 0, max = 4294967294 }
  field "supplementaryGroups" {
    type = .list
    min-items = 1
    max-items = 64
    unique = true
    items { type = .int, min = 0, max = 4294967294 }
  }
  field "runAsNonRoot"           { type = .bool, default = true }
  field "noNewPrivileges"        { type = .bool, default = true }
  field "readOnlyRootFilesystem" { type = .bool, default = true }
  field "capabilities"           { use = &def/capabilities }
  field "seccomp"                { use = &def/seccomp-profile }
  field "appArmor"               { use = &def/apparmor-profile }
  field "rlimits" {
    type = .map
    min-entries = 1
    max-entries = 16
    key {
      pattern = "RLIMIT_(AS|CORE|CPU|DATA|FSIZE|LOCKS|MEMLOCK|MSGQUEUE|NICE|NOFILE|NPROC|RSS|RTPRIO|RTTIME|SIGPENDING|STACK)"
    }
    value { use = &def/rlimit }
  }
}
```

- LKAL v0.3（`schema.go:2110-2112`・`schema.go:646-650`）では `discriminator` 欄に `required = true` が必須であり、かつ `required = true` 欄への `default` 指定は `L606` で禁止されている。したがって `seccomp-profile`・`apparmor-profile` の `field "type"` は `default` を置かず `required = true` とし、`seccomp` / `appArmor` レコード自体が省略された場合の実効既定値 `.runtimeDefault` は §1.3 の実効既定値規則で解決する。
- 包括的な `privileged = true` フラグ、および `hostNetwork`・`hostPID`・`hostIPC`・`hostUsers` はスキーマに一切導入しない（[[0016]]・[[0033]] のテナント別ブリッジ隔離と最小権限原則を守るため）。
- `ValidateUnitSpec`（`core/work/schemas.go:127`、[[0101]]）は以下を `lk-gate` 受理時に fail-closed 拒否する：
  - `runAsNonRoot == true` かつ `runAsUser == 0` の静的矛盾指定。
  - `seccomp.profile` または `appArmor.profile` に絶対パス・`..` セグメント・制御文字を含む不正パス。
  - `capabilities.add` に未知の Linux ケーパビリティ名（カーネル定義集合外）が含まれる場合。

#### 1.2 資源要求・上限と `/dev/shm` の LKAL 0.3 スキーマ（`def "container-resources"`）

浮動小数点を排し、既存の `bytes-quantity`（`core/work/unit.schema.lkal:156`）と同じく LKAL 0.3 の `.quantity` 型で整数ミリコアおよび整数バイトを宣言する。資源要求の正準パスは `resources.requests.{cpu,memory}` とする。

```lkal
def "cpu-quantity" {
  type = .quantity
  unit-scales {
    m = 1
    core = 1000
  }
  min = 10m
  max = 1024core
}

def "memory-quantity" {
  type = .quantity
  unit-scales {
    B = 1
    Ki = 1024
    Mi = 1048576
    Gi = 1073741824
    Ti = 1099511627776
  }
  min = 4Mi
  max = 64Ti
}

def "resource-requests" {
  type = .record
  field "cpu"    { use = &def/cpu-quantity }
  field "memory" { use = &def/memory-quantity }
}

def "resource-limits" {
  type = .record
  field "cpu"    { use = &def/cpu-quantity }
  field "memory" { use = &def/memory-quantity }
  field "pids"   { type = .int, default = 4096, min = 1, max = 1048576 }
}

def "container-resources" {
  type = .record
  field "requests" { use = &def/resource-requests }
  field "limits"   { use = &def/resource-limits }
  ### ValidateUnitSpec で 1Mi..64Gi に制限
  field "shmSize"  { use = &def/bytes-quantity, default = 64Mi }
}
```

- 欄間不変条件（`ValidateUnitSpec`・`ToNodeUnit` で強制）：
  - `requests.cpu` と `limits.cpu` が両方指定されたとき `requests.cpu <= limits.cpu`。
  - `requests.memory` と `limits.memory` が両方指定されたとき `requests.memory <= limits.memory`。
  - `limits.memory` が指定されたとき `shmSize <= limits.memory`（`/dev/shm` の `tmpfs` ページは cgroup v2 のメモリ使用量に算入されるため）。
  - `limits.cpu`（または `limits.memory`）が指定され、対応する `requests` が省略されたときは、Kubernetes v1.37 と同様に実効 `requests` を対応する `limits` と同値として扱う（スケジューラおよび `cpu.weight` / `memory.low` 計算で一貫させる）。
  - `mounts` 内に `destination == "/dev/shm"` を重複宣言した場合は fail-closed 拒否する。

#### 1.3 既定で安全（Secure by Default）の確定表と実効既定値規則

LKAL v0.3（`LKAL/schema/complete.go:63-66,132-153`）および `core/resource/schema.go:20,430-437`（`ErrRecordDefaultNotSupported`）により、**`schema.Complete` は既に存在するレコード配下のスカラー／リスト `default` のみを補完し、省略された親レコード（`security`・`capabilities`・`seccomp`・`appArmor`・`resources`・`resources/limits`・`securityPolicy`）を暗黙生成しない**（また `seccomp`・`appArmor` は存在時に `type` が必須でありスキーマ `default` を持たない）。したがって省略時の安全な既定値は、下記の確定表を単一の純粋ヘルパ（`core/work` の `EffectiveContainerSecurity` / `EffectiveContainerResources`）として定義し、全消費者で一致させる。

| 設定項目 | 実効既定値（省略時） | オプトアウト・緩和の扱い |
| --- | --- | --- |
| `runAsNonRoot` | `true`（UID `0` を起動前拒否） | `false` 指定は**ノード側特権許可リスト必須** |
| `noNewPrivileges` | `true`（`PR_SET_NO_NEW_PRIVS`） | `false` 指定は**ノード側特権許可リスト必須** |
| `capabilities` | `drop = ["ALL"]`, `add = []`（全 5 集合が空） | `add` の各要素は**ノード側特権許可リスト必須** |
| `readOnlyRootFilesystem` | `true`（`specs.Root.Readonly = true`） | `false` 指定はワークロード側宣言のみで可（非特権） |
| `seccomp` | `.runtimeDefault`（containerd 既定プロファイル） | `.unconfined` / `.localhost` は**ノード側許可リスト必須** |
| `appArmor` | `.runtimeDefault`（ホスト LSM 有効時適用） | `.unconfined` / `.localhost` は**ノード側許可リスト必須** |
| `rlimits` | `RLIMIT_CORE = {soft = 0, hard = 0}` を既定注入 | 上限超過・追加種別は**ノード側上限表で検査** |
| `resources.shmSize` | `64Mi`（`nosuid,noexec,nodev,mode=1777`） | `maxShmSize` 以下まで指定可 |
| `resources.limits.pids` | `4096`（フォークボム抑止） | `maxPids` 以下まで指定可 |
| `memory.swap.max` | `"0"`（スワップ禁止・スキーマ緩和入口なし） | 固定（将来スワップ対応時は別 ADR） |

親レコード省略時の具体的な実効既定値適用規則を、次の 3 層で固定する：

1. **`core/work`・`core/node` の実行時写像（`ValidateUnitSpec`・`ToNodeUnit`・`ValidateContainerSecurityPolicy`・`BuildSpecOpts`）**：`security`・`capabilities`・`seccomp`・`appArmor`・`resources`・`resources/limits`（および `rlimits/RLIMIT_CORE`）が省略されている場合、`EffectiveContainerSecurity` / `EffectiveContainerResources` が上表と同一の 10 項目（`runAsNonRoot = true`、`noNewPrivileges = true`、`readOnlyRootFilesystem = true`、`capabilities.drop = ["ALL"]`・`add = []`、`seccomp = .runtimeDefault`、`appArmor = .runtimeDefault`、`RLIMIT_CORE = {0, 0}`、`shmSize = 64Mi`、`limits.pids = 4096`、`memory.swap.max = "0"`）へ展開する。`ValidateUnitSpec` の欄間検査（`shmSize <= limits.memory` 等）も実効値に対して行う。
2. **`core/k8smap` の `ToKRM` 往復写像（§2.3）**：`ToKRM` は `schema.Complete` が親レコードを生成する前提に依存せず、`EffectiveContainerSecurity` / `EffectiveContainerResources` から解決した実効既定値を Kubernetes `container.securityContext` へ明示出力する。これにより `security` 省略封筒と全既定値明示封筒の双方で往復意味が一致する。
3. **`core/controller` の `TemplateEquivalent` と `WorkloadSpecRank`（[[0102]]・[[0107]]、`core/controller/workload.go:189-223`）**：`EffectiveContainerSecurity` / `EffectiveContainerResources` は `TemplateEquivalent` へ持ち込まず、`schema.Complete` 済みの部分木を**逐語（`lkal.Equal`）比較**する。`workload.spec.template` が `security` / `resources` を省略すれば `UnitSpecFromTemplate` と子 `unit` への `Objects.Apply` も同様に省略形となるため `nil == nil` で不要な `ActionApplyExact` 揺れ（drift）は起きない。逆にユーザが `workload.spec.template` から明示的な既定値 `security { runAsNonRoot = true }` を削除したときは、逐語比較により `ActionApplyExact` が発火して子 `unit` の古い `OriginCreated` 葉を確実に退役させるため、[[0102]]（既存 7 個の `eff*` 凍結）・[[0107]] の自然数意味論的ランク `k`（非ブロック状態での不動点同値性 `k(x) = 0 ⇔ plan(x) = ok(x)`；全域定義上ブロック状態も `k(x) = 0` であり、収束完了 `matched` は `k(x) = 0` ではなく具体的述語 `concreteMatched` のみで判定する）・`nayutar-drt esr`・および `spec/Nayutar/Esr.lean` 無変更（§2.3）のすべてが崩れない。

#### 1.4 ノード側特権許可リスト（`core/node/node.schema.lkal` `securityPolicy`）

[[0089]] の `runtimes` 許可リスト（`core/node/interfaces.go:28` の `ErrUnknownRuntimeClass` で fail-closed 拒否）と同一の設計原則に従い、`core/node/node.schema.lkal` の `root` に任意の `field "securityPolicy"` を追加する。`securityPolicy` が存在する場合は `schema.Complete` がスカラー既定値を補完し、`securityPolicy` 自体が省略された場合（`schema.Complete` は親レコードを生成しない）は `core/node` の設定復号器が最も厳格な実効既定値（特権緩和すべて `false`・許可リストすべて空・`appArmorMode = .enforce`・`maxShmSize = 1Gi`・`maxPids = 65536`）を適用する。

```lkal
def "security-policy" {
  type = .record
  field "allowRunAsRoot"           { type = .bool, default = false }
  field "allowPrivilegeEscalation" { type = .bool, default = false }
  field "allowedCapabilities" {
    type = .list
    unique = true
    max-items = 64
    items { type = .string, pattern = "CAP_[A-Z0-9_]+" }
  }
  field "allowUnconfinedSeccomp"  { type = .bool, default = false }
  field "seccompProfileDir"       { type = .string, min-length = 1 }
  field "allowedSeccompProfiles" {
    type = .list
    unique = true
    max-items = 64
    items { type = .string, min-length = 1, max-length = 253 }
  }
  field "allowUnconfinedAppArmor" { type = .bool, default = false }
  field "appArmorMode"            { type = .enum, default = .enforce, values = [.enforce, .bestEffort] }
  field "allowedAppArmorProfiles" {
    type = .list
    unique = true
    max-items = 64
    items { type = .string, min-length = 1, max-length = 253 }
  }
  field "maxShmSize" { use = &def/bytes-quantity, default = 1Gi }
  field "maxPids"    { type = .int, default = 65536, min = 1, max = 1048576 }
  field "maxRlimits" {
    type = .map
    max-entries = 16
    key {
      pattern = "RLIMIT_(AS|CORE|CPU|DATA|FSIZE|LOCKS|MEMLOCK|MSGQUEUE|NICE|NOFILE|NPROC|RSS|RTPRIO|RTTIME|SIGPENDING|STACK)"
    }
    value { type = .int, min = 0 }
  }
}
```

- `allowedCapabilities` 省略時は空集合（`CAP_NET_BIND_SERVICE` であってもノード管理者が明示許可しない限り拒否）。
- `appArmorMode = .enforce`（既定）のノードでホストカーネルの AppArmor LSM（`/sys/module/apparmor/parameters/enabled == "Y"`）が無効な場合、`lk-node` は起動前検査（`CheckCgroupV2` と同段階）で fail-closed 終了する。AppArmor を持たない Linux ディストリビューションではノード設定に `appArmorMode = .bestEffort` を明示した場合のみ `.runtimeDefault` を無適用へ読み下げる（ただし `.localhost` は常に LSM 有効かつロード済みプロファイルを要求し、欠落時は fail-closed 拒否する）。

#### 1.5 root 実行検査のタイミング決定（受理時とノード作成時の役割分担）

root 実行検査は 2 段階に明確に分離し、**実効 UID == 0 の最終判定（イメージ `USER` 解決とノード許可リスト `allowRunAsRoot` の照合）はノード側の `CreateContainer` 時点で行う。**

1. **`lk-gate` 受理時（`ValidateUnitSpec` / `ValidateWorkloadSpec` / `ValidateJobSpec`）**：
   - 単一文書内で静的に確定する矛盾（`runAsNonRoot == true && runAsUser == 0`）だけを HTTP 422 で即時拒否する。
   - `runAsNonRoot == false` や `runAsUser` 省略（イメージ既定 `USER` 依存）は、受理時点では拒否しない。
2. **`lk-node` コンテナ作成時（`core/node/containerd/adapter.go:408-455` の `CreateContainer` / `createContainerInDaemon`）**：
   - スナップショット・コンテナを作成する前に、まず純粋関数 `node.ValidateContainerSecurityPolicy(policy, spec)`（新規追加）で `runAsNonRoot == false` と `policy.AllowRunAsRoot` ほか全許可リストを検査し、違反時は即座に `ErrSecurityPolicyDenied`（新規追加）を返す。
   - 次に取得済みイメージ `img` の設定（`oci.WithImageConfig(img)`、イメージ内の `USER root` / `USER 0` / `USER` 未宣言 / 名前付きユーザの `/etc/passwd` 解決を含む）と宣言の `runAsUser` を合成した最終 `specs.Process.User.UID` を検査し、`UID == 0` かつ（`runAsNonRoot == true || !policy.AllowRunAsRoot`）であれば `ErrRootUserDisallowed`（新規追加）／`ErrSecurityPolicyDenied` でコンテナ作成を拒否する（コンテナおよびスナップショットを一切残さない）。
3. **ノード作成時を選ぶ理由（内部不変条件）**：
   - **状態・信頼ゲート境界の維持（[[0109]]）**：`lk-gate` は外部 OCI レジストリクライアントもコンテナ rootfs 展開機能も持たないステートレスな関門である。受理経路から外部レジストリへ問い合わせると制御面の可用性・応答遅延が外部レジストリに結合し、名前付き `USER` の `/etc/passwd` 解決も不可能である。
   - **TOCTOU 排除**：受理時にマニフェストを読んでも、ノード側 `EnsureImage` 実行時までにタグやレイヤが差し替われば検証結果が無効になる。実際に実行する取得済み `client.Image` をノード側 `CreateContainer` で検査して初めて TOCTOU を根絶できる。
   - **ノード局所許可リストとの一貫性**：`allowRunAsRoot` は [[0089]] の `runtimes` と同じくノード単位の特権許可リストであり、配置先ノードが確定した後にノード自身（およびスタンドアロン `lk-node -config` 実行）がホストカーネルの最終防御線として強制する構造と一致する。

---

### 2. OCI Runtime Spec・cgroup v2・スケジューラ・`k8smap` への写像

#### 2.1 `BuildSpecOpts`（`core/node/containerd/adapter.go:331`）による OCI Runtime Spec 写像

`CreateContainer`（`core/node/containerd/adapter.go:408`）はリース取得・スナップショット作成の**前**に `node.ValidateContainerSecurityPolicy(policy, spec)`（新規追加）を実行し、違反時は `ErrSecurityPolicyDenied`（新規追加）で即座に失敗させる（[[0089]] の `ResolveRuntime`・`precheckCDIDevices` と同じ事前検査位置）。通過後、`BuildSpecOpts` は以下の厳密な順序で `oci.SpecOpts` を組み立てる。

1. `oci.WithImageConfig(img)`（ベースイメージ設定の適用）。
2. プロセス引数・環境・作業ディレクトリ・ユーザマウント・`netns`・`runcV2GroupAnnotation`（`core/node/containerd/adapter.go:49`、既存どおり）。
3. **プロセス主体と `runAsNonRoot` 強制（決定 1.5）**：
   - `runAsUser` / `runAsGroup` / `supplementaryGroups` を `specs.Process.User`（`UID`・`GID`・`AdditionalGids`）へ設定する。未指定欄はイメージ設定を継承する。
   - 解決後の `specs.Process.User.UID == 0` であり、かつ `runAsNonRoot == true` または `!policy.AllowRunAsRoot` のときは `ErrRootUserDisallowed` / `ErrSecurityPolicyDenied` でコンテナ作成を拒否する（`NewContainer` の完了前に失敗させ、スナップショット・コンテナを一切残さない）。
4. **Linux ケーパビリティ**：
   - `drop` に `"ALL"` が含まれる場合は空集合から開始し、それ以外は既定集合から `drop` 要素を差し引いたうえで `add` 要素（ノード許可リスト検査済み）を加える。
   - `specs.Process.Capabilities` の `Bounding`・`Permitted`・`Effective` に結果集合を設定する。結果集合が空のときは `Inheritable`・`Ambient` も空とし、非 root UID に対して `add` が非空のときは `Inheritable`・`Ambient` にも同一集合を設定して `execve` 越しの実効権限（例：`CAP_NET_BIND_SERVICE`）を保証する。
5. **`noNewPrivileges` と `readOnlyRootFilesystem`**：
   - `noNewPrivileges == true` → `specs.Process.NoNewPrivileges = true`（`oci.WithNoNewPrivileges`）。
   - `readOnlyRootFilesystem == true` → `specs.Root.Readonly = true`（`oci.WithRootFSReadonly()`）。
6. **seccomp と AppArmor（ステップ 4 のケーパビリティ設定後に適用）**：
   - `seccomp.type == .runtimeDefault` → `contrib/seccomp.WithDefaultProfile()` を `specs.Linux.Seccomp` へ適用（`DefaultProfile(s)` がプロセスケーパビリティを参照するため、必ずステップ 4 より後に置く）。
   - `seccomp.type == .localhost` → `filepath.Join(policy.SeccompProfileDir, profile)`（ディレクトリ境界検証済み）から OCI Seccomp JSON を復号して `specs.Linux.Seccomp` へ適用。
   - `seccomp.type == .unconfined` → `specs.Linux.Seccomp = nil`。
   - `appArmor.type == .runtimeDefault` → AppArmor LSM 有効時は `contrib/apparmor.WithDefaultProfile("nayutar-default")` で `specs.Process.ApparmorProfile` を設定。
   - `appArmor.type == .localhost` → `specs.Process.ApparmorProfile = profile`（`/sys/kernel/security/apparmor/profiles` に存在しなければ fail-closed）。
   - `appArmor.type == .unconfined` → `specs.Process.ApparmorProfile = ""`。
7. **POSIX `rlimits`**：
   - 明示指定された `rlimits`（キー昇順）に加え、`RLIMIT_CORE` が未指定なら `{Type: "RLIMIT_CORE", Soft: 0, Hard: 0}` を補って `specs.Process.Rlimits` へ設定する。
8. **`/dev/shm` `tmpfs` マウント**：
   - `specs.Mounts` の `/dev/shm` エントリを `{Destination: "/dev/shm", Type: "tmpfs", Source: "shm", Options: ["nosuid", "noexec", "nodev", "mode=1777", "size=<shmSizeBytes>"]}` として設定する。
9. **cgroup v2 資源制限（`specs.Linux.Resources`）**：
   - `[[0089]]` が cgroup v2 専用を保証しているため、cgroup v1 向けの `cpu.shares`（`2..262144`）換算を経由せず、ネイティブ cgroup v2 へ決定論的整数計算で写像する：
     - `requests.cpu`（`m` ミリコア）→ `Resources.Unified["cpu.weight"] = strconv.FormatInt(clamp(1, 10000, m/10), 10)`（`1000m`＝1 コア＝カーネル既定値 `100`、`10m`→`1`、`100core`→`10000`；`Resources.CPU.Shares` は `nil` のままとし `runc` の重複競合を避ける）。
     - `limits.cpu`（`m` ミリコア）→ `Resources.CPU = &specs.LinuxCPU{Period: ptr(uint64(100000)), Quota: ptr(int64(m * 100))}`（cgroup v2 `cpu.max = "<m*100> 100000"`）。
     - `requests.memory`（`B` バイト）→ `Resources.Unified["memory.low"] = strconv.FormatInt(B, 10)`（メモリ圧迫時のベストエフォート保護；ハード保護 `memory.min` による回収不能デッドロックを避ける）。
     - `limits.memory`（`B` バイト）→ `Resources.Memory = &specs.LinuxMemory{Limit: &B}`（cgroup v2 `memory.max`）かつ `Resources.Unified["memory.swap.max"] = "0"`（スワップ禁止）。
     - `limits.pids`（`P`、既定 `4096`）→ `Resources.Pids = &specs.LinuxPids{Limit: P}`（cgroup v2 `pids.max`）。
10. **CDI 注入（厳密に最後尾を維持、[[0077]] D3・[[0089]]）**：
    - `withCDIDevices(spec.CDIDevices)`（`core/node/containerd/adapter.go:379`）は引き続き `BuildSpecOpts` の**最後尾**に置き、セキュリティ・資源設定の `oci.SpecOpts` が CDI 注入の環境変数・マウント・フックを上書きしない順序不変条件を契約試験で維持する。

#### 2.2 スケジューラ（[[0121]]）への資源要求集計契約

`core/work` に純粋関数 `EffectiveUnitRequests(spec UnitSpec) ResourceTotals`（新規追加；`ResourceTotals` は `{CPUMillicores int64, MemoryBytes int64}`、浮動小数点なし）を定義し、`lk-scheduler`（[[0121]]）および Quint/ITF 差分契約が**そのまま消費する**唯一の算出根拠とする。

- 各コンテナの実効要求は「`resources.requests.<r>` が明示されていればその値、省略時かつ `resources.limits.<r>` が明示されていれば `resources.limits.<r>`、両方省略時は `0`」とする。
- [[0119]] の通常 init コンテナ（直列実行）とサイドカー init コンテナ（常駐）・アプリコンテナ（並列実行）を考慮し、Kubernetes v1.37 と同一の式でユニット全体の実効要求（init ピークと app＋サイドカー和の最大値）を算出する：
  - `appSum(r) = Σ_{c ∈ containers} effReq(c, r) + Σ_{s ∈ initContainers, s.restartPolicy == .always} effReq(s, r)`
  - `initPeak(r) = max_{i ∈ initContainers, i.restartPolicy == .never} (effReq(i, r) + Σ_{s ∈ initContainers, s.order < i.order, s.restartPolicy == .always} effReq(s, r))`
  - `effectiveUnitRequest(r) = max(appSum(r), initPeak(r))`

#### 2.3 `core/k8smap` の双方向写像と保護 Lean 変更（[[0040]]・[[0042]]・[[0047]]）

- **暗黙既定値の非すり替え原則（[[0047]] 決定 1・2・4）**：
  - Kubernetes では `securityContext` 省略時の実効値が非制限（`runAsNonRoot: false`・`allowPrivilegeEscalation: true`・`readOnlyRootFilesystem: false`・`seccompProfile: Unconfined`・ランタイム既定ケーパビリティ）であるのに対し、Nayutar は省略時が制限的（secure by default）である。
  - したがって `FromKRM` は Kubernetes 側の省略値を Nayutar の安全な既定値へ黙って引き締めてはならず、Pod レベル `spec.securityContext` とコンテナレベル `securityContext` を合成した Kubernetes 実効値を Nayutar 封筒へ明示展開する（未指定の `capabilities` など K8s ランタイム依存既定は `ModeStrict` で `ErrUnsupportedFeature`、`ModeOracleProject` で `DroppedFields` とする）。
  - 逆に `ToKRM` は `schema.Complete` が省略親レコードを生成しない前提（§1.3）に立ち、`EffectiveContainerSecurity` / `EffectiveContainerResources` で解決した安全な実効既定値（`runAsNonRoot: true`, `allowPrivilegeEscalation: false`, `readOnlyRootFilesystem: true`, `capabilities: {drop: ["ALL"]}`, `seccompProfile: {type: "RuntimeDefault"}`, `appArmorProfile: {type: "RuntimeDefault"}`）を KRM の `container.securityContext` へ明示出力する（`spec/Nayutar/K8sMap.lean` の `complete`／正準化も省略親レコードと全既定値明示レコードを同一の実効既定値へ写像し、`k8smap_roundtrip_canonical` を成立させる）。これにより往復変換で意味が変わらない。
- **フィールド対応**：
  - `runAsUser`・`runAsGroup`・`runAsNonRoot`・`readOnlyRootFilesystem`・`supplementalGroups`（K8s Pod レベル）↔ `security.{runAsUser, runAsGroup, runAsNonRoot, readOnlyRootFilesystem, supplementaryGroups}`。
  - `allowPrivilegeEscalation` ↔ `security.noNewPrivileges`（真偽反転：`allowPrivilegeEscalation: false` ↔ `noNewPrivileges = true`）。
  - `capabilities.{drop, add}`：K8s 短縮名（`NET_BIND_SERVICE`・`ALL`）↔ Nayutar 正準名（`CAP_NET_BIND_SERVICE`・`ALL`）。
  - `seccompProfile.{type, localhostProfile}`・`appArmorProfile.{type, localhostProfile}` ↔ `security.seccomp`・`security.appArmor`。
  - `resources.{requests, limits}.{cpu, memory}` ↔ LKAL `.quantity`（整数ミリコア・整数バイトに収まらない小数値は `ErrMalformed` / `ErrUnsupportedFeature`）。
  - K8s 未対応欄（`privileged: true`, `seLinuxOptions`, `windowsOptions`, `procMount`, `fsGroup`, `fsGroupChangePolicy`, `sysctls`）は `ModeStrict` で `ErrUnsupportedFeature`、`ModeOracleProject` で `DroppedFields`。Nayutar 固有の `rlimits` および非既定 `limits.pids` は `ToKRM` で `ErrUnsupportedFeature`、明示 `shmSize` は KRM 側表現として `/dev/shm` の Kubernetes `emptyDir{medium: "Memory", sizeLimit: ...}` へ双方向写像する（なお Nayutar 側の一時ボリュームは [[0117]] の `scratch` であり `emptyDir` は持ち込まない）。
- **保護 Lean ファイルへの変更範囲とユーザー適用責任（[[0042]]・`spec/AGENTS.md`）**：
  - **保護ファイルの変更はユーザーがリポジトリ外パッチとして対応する Go/DRT 変更より先に適用する。エージェントは保護 Lean ファイルを一切編集しない。**
  - 変更される保護モデル定義（`spec/Nayutar/K8sMap.lean`）：`ContainerSpecIR`・`UnitTemplateIR`・`decodeKRM`・`encodeKRM`・`toKRM`・`fromKRM`・`complete`・`krmNormalize`。
  - 意味が変化する既存保護定理（`spec/Nayutar/Statements/K8sMap.lean`、全 5 件すべて）：
    1. `k8smap_roundtrip_canonical`
    2. `k8smap_fromKRM_well_formed`
    3. `k8smap_fromKRM_accounts_for_every_leaf`
    4. `k8smap_tenant_no_leak`
    5. `k8smap_deterministic`
  - 本 ADR の追加欄はすべて `spec/containers/**`（および [[0119]] の `spec/initContainers/**`）内に閉じるため、`spec/Nayutar/Esr.lean` のスコープ定義（`workloadControllerScope`・`unitPlacementControllerScope`・`nodeUnitStatusScope`）および `spec/Nayutar/Statements/Esr.lean` には変更を生じない。

---

### 3. オラクルと検証コマンド

実装完了時にすべて緑であることを合格条件とする（`t.Skip` 禁止）：

1. **スキーマ・ブリッジ・コントローラ・ポリシー単体試験（`core/work`・`core/controller`・`core/node`）**：
   - `unit` / `workload` / `job` / `node` スキーマ（`0.4` / `0.4.0`）の `lkal schema check`（`seccomp-profile`/`apparmor-profile` の `required = true` 弁別子を含む）と、`schema.Complete` が既存レコード配下のスカラー／リスト既定値のみ補完し省略親レコードを生成しないこと、ならびに `EffectiveContainerSecurity` / `EffectiveContainerResources` / `ToNodeUnit` が親レコード省略時にも全 10 項目の secure-by-default を適用することの検証。
   - `TemplateEquivalent`（[[0102]]、`core/controller/workload.go:189-223`）と `WorkloadSpecRank`（[[0107]]）が `schema.Complete` 済み `security`/`resources` 部分木を整合的に扱うことの検証（双方省略時は `TemplateEquivalent == true` で無意味な再調整を起こさず、テンプレートから明示的既定値 `security` を削除したときは `false` となり `ActionApplyExact` で子 `unit` の退役葉を片づけて非ブロック状態で `k(x) = 0 ⇔ plan(x) = ok(x)` および具体的述語 `concreteMatched` の成立へ収束すること；全域定義の `k(x) = 0` はブロック状態も含むため `matched` は具体的述語のみで判定する）。
   - 静的矛盾指定（`runAsNonRoot=true && runAsUser=0`、`requests > limits`、`shmSize > limits.memory`［`shmSize` 省略時の実効 `64Mi` 含む］、`rlimits soft > hard`、`mounts` と `/dev/shm` 衝突）の fail-closed 拒否試験。
   - `EffectiveUnitRequests` の init／サイドカー／アプリ混在・`limits` からの `requests` 補完テスト。
   - `ValidateContainerSecurityPolicy` の許可／拒否マトリクス試験（`allowRunAsRoot`・`allowPrivilegeEscalation`・`allowedCapabilities`・`allowUnconfinedSeccomp`・`allowedSeccompProfiles`・`appArmorMode`・`maxShmSize`・`maxPids`・`maxRlimits`）。
2. **`ToNodeUnit` → OCI Runtime Spec ゴールデン試験（`core/work`・`core/node/containerd`）**：
   - `ToNodeUnit` から `BuildSpecOpts` を通して生成した `specs.Spec` JSON のゴールデン試験で、既定（secure by default）および各種オプトイン構成に対する `Process.User`・`Capabilities`（5 集合）・`NoNewPrivileges`・`Rlimits`・`ApparmorProfile`・`Root.Readonly`・`Linux.Seccomp`・`Linux.Resources`（`CPU.Quota`/`Period`・`Memory.Limit`・`Pids.Limit`・`Unified["cpu.weight"]`・`Unified["memory.low"]`・`Unified["memory.swap.max"]`）・`/dev/shm` `tmpfs` オプション、ケーパビリティ→seccomp の順序、および CDI 最後尾順序不変条件を固定する。
3. **KRM ↔ LKAL DRT オラクル（`core/k8smap`・`core/drt`）**：
   - ユーザーによる `spec/Nayutar/K8sMap.lean` 更新適用後、`go test ./core/k8smap/...`・`(cd spec && lake build)`・`(cd spec && lake comparator)`・`go test -tags drt ./core/drt/...`（`k8smap` スイート）で `securityContext`・`resources` の往復一致と暗黙既定値非すり替えを照合する。
4. **実 `containerd` + `runc` + cgroup v2 Linux 結合スモーク試験（`//go:build linux && containerd`、`core/node/containerd_linux_test.go`）**：
   - 実コンテナを起動し、コンテナ内部から `/proc/self/status`（`Uid`/`Gid`/`Groups`・`NoNewPrivs: 1`・`CapEff: 0000000000000000`・`Seccomp: 2`）・`/proc/self/attr/apparmor/current`（AppArmor 有効環境）・`/proc/self/limits`（`Max open files` と `Max core file size == 0`）・ルート FS への書き込み `EROFS`・`/dev/shm` の `statfs` 容量を実測検証する。
   - あわせてホスト側の `/sys/fs/cgroup/.../{cpu.weight,cpu.max,memory.low,memory.max,memory.swap.max,pids.max}` を読み取り、宣言値と一致すること、および `ErrSecurityPolicyDenied`・`ErrRootUserDisallowed`（暗黙 `USER root` イメージ含む）でコンテナ・スナップショットが一切生成されないことを検証する。

```sh
test -z "$(gofmt -l .)" && go vet ./... && go test ./...
go test -tags drt ./core/drt/...
go test -tags containerd ./core/node/...
```

## 根拠（調査結果・出典）

1. **内部不変条件**：
   - cgroup v2 専用前提とノード側許可リスト設計：[[0089]]（`CheckCgroupV2`・`runtimes` 許可リストの fail-closed パターン）・[[0077]]（cgroup v2 前提と CDI 最後尾順序不変条件）。
   - `lk-gate` のステートレス関門境界と TOCTOU 排除：[[0109]]。実効 UID の最終判定を `lk-node` の `CreateContainer` に置くことで、外部レジストリ依存を制御面へ持ち込まず、かつ取得済みイメージとノード局所 `securityPolicy` に対して単一の真実で強制できる。
   - 既定値補完と実効既定値単一情報源：[[0027]]・[[0095]]・[[0101]]・[[0102]]。`ErrRecordDefaultNotSupported`（`core/resource/schema.go:20,430-437`）の下で、存在レコード内のスカラー／リスト既定値は LKAL 0.3 スキーマの `default` に置き、省略された親レコードおよび必須 `discriminator` 欄（`seccomp.type`・`appArmor.type`）は単一の純粋ヘルパ `EffectiveContainerSecurity` / `EffectiveContainerResources` で解決することで、API 境界（`WithSpecValidator`）・コントローラ（`TemplateEquivalent`）・`ToNodeUnit`・`core/k8smap` のすべてで同一の不変条件が保たれる。
   - KRM 往復変換の非すり替え原則：[[0047]] 決定 1・2・4。
2. **一次情報（OCI Runtime Spec・Linux カーネル・containerd v2.3・Kubernetes v1.37）**：
   - OCI Runtime Specification `config.md`（`root.readonly`・`process.user`・`process.rlimits`）：https://github.com/opencontainers/runtime-spec/blob/main/config.md
   - OCI Runtime Specification `config-linux.md`（`process.capabilities`・`process.noNewPrivileges`・`process.apparmorProfile`・`linux.seccomp`・`linux.resources`・`unified`・`/dev/shm`）：https://github.com/opencontainers/runtime-spec/blob/main/config-linux.md
   - Linux Kernel cgroup v2 公式仕様（`cpu.weight` `1..10000` 既定 `100`、`cpu.max`、`memory.min` vs `memory.low`、`memory.max`、`memory.swap.max`、`pids.max`）：https://docs.kernel.org/admin-guide/cgroup-v2.html
   - containerd 既定 seccomp / AppArmor `SpecOpts`（`contrib/seccomp.WithDefaultProfile` はケーパビリティ設定後に適用、`contrib/apparmor.WithDefaultProfile`）：https://github.com/containerd/containerd/blob/main/contrib/seccomp/seccomp.go および https://github.com/containerd/containerd/blob/main/contrib/apparmor/apparmor.go
   - Kubernetes v1.37 Pod Security Standards（Restricted プロファイル：`runAsNonRoot`・`allowPrivilegeEscalation: false`・`capabilities.drop: ["ALL"]`・`seccompProfile: RuntimeDefault`）：https://kubernetes.io/docs/concepts/security/pod-security-standards/
   - Kubernetes Security Context / Seccomp / AppArmor：https://kubernetes.io/docs/tasks/configure-pod-container/security-context/、https://kubernetes.io/docs/tutorials/security/seccomp/、https://kubernetes.io/docs/tutorials/security/apparmor/
   - Kubernetes Resource Management & cgroup v2（requests/limits・init コンテナ集計・cgroup v2 写像）：https://kubernetes.io/docs/concepts/configuration/manage-resources-containers/ および https://kubernetes.io/docs/concepts/overview/what-is-cgroup-v2/

## 検討した代替案

1. **Kubernetes の既定挙動に合わせてセキュリティ設定を省略時に非制限（root 可・全既定ケーパビリティ・書き込み可能ルート FS・seccomp なし）とする案**：
   - 不採用理由：Kubernetes の非制限既定値は 2014 年以来の後方互換の産物であり、Kubernetes 自身も Pod Security Standards の Restricted プロファイルで明示的に上書きすることを推奨している。クリーンルーム設計の Nayutar が安全でない既定値を引き継ぐ理由はなく、既定で安全にしつつ `k8smap` で KRM 側の非制限値を明示展開する方が、セキュリティと互換検証の双方を両立できる。
2. **特権制御を `lk-gate` の Cedar 認可だけで行い、ノード側許可リスト（`securityPolicy`）を持たない案**：
   - 不採用理由：[[0089]] の `runtimes` 許可リストと同様に、ノードエージェント自身がホストカーネルの最終防御線（多層防御）となる必要がある。制御面が侵害された場合やスタンドアロン `lk-node -config` 実行時にも、ノード管理者が許可していない root 実行・危険ケーパビリティ・`unconfined` プロファイルをカーネル到達前に拒否できる。
3. **イメージの `USER` 検査（暗黙 root 検出）を `lk-gate` の受理時に行う案**：
   - 不採用理由：`lk-gate`（[[0109]]）へ外部 OCI レジストリ問い合わせとイメージ設定解決を持ち込むことになり、制御面の書き込み可用性が外部レジストリに依存するうえ、名前付き `USER` の `/etc/passwd` 解決やタグ差し替えによる TOCTOU を防げない。受理時は静的矛盾（`runAsNonRoot == true && runAsUser == 0`）だけを拒否し、実効 UID の解決・拒否は `lk-node` の `CreateContainer` で行うのが安全かつ責務境界に一致する。
4. **`requests.cpu` を cgroup v1 互換の `cpu.shares`（`m * 1024 / 1000`）経由で `runc` の二次変換に委ねる案**：
   - 不採用理由：[[0089]] で cgroup v2 専用を確定済みであるにもかかわらず `2..262144` の cgroup v1 スケールを経由すると、1 コアが `cpu.weight = 39` という直感に反する値へ歪み、ランタイム実装差の温床になる。`Unified["cpu.weight"] = clamp(1, 10000, m / 10)` で直接写像すれば 1 コア＝カーネル既定値 `100` の線形・決定論的な契約になる。
5. **`requests.memory` を `memory.low` ではなくハード保護の `memory.min` に写像する案**：
   - 不採用理由：Linux `cgroup-v2.html` が明記するとおり、`memory.min` はいかなるメモリ圧迫下でも回収（reclaim）を禁止するため、ノード全体が逼迫した際に他プロセスの OOM や回収不能デッドロックを招きやすい。優先保護しつつ極限時の回収余地を残す `memory.low` がコンテナ実行基盤として安全である。
6. **包括的な `privileged: true` 欄を導入する案**：
   - 不採用理由：全ケーパビリティ付与・全デバイスアクセス・LSM/seccomp 無効化を 1 ビットで開ける設計は最小権限と監査可能性を破壊する。特権が必要な場合も個別の `capabilities.add`・CDI デバイス（[[0096]]）・ノード許可リストで最小限の権限だけを明示する。

## 影響とトレードオフ

- **得るもの**：
  - 特別な設定を書かなくても Kubernetes Restricted PSS 以上の隔離（非 root・`noNewPrivileges`・全ケーパビリティ剥奪・読み取り専用ルート FS・`RuntimeDefault` seccomp/AppArmor・`RLIMIT_CORE=0`・`/dev/shm` 上限・`pids.max`・スワップ禁止）が既定で強制される。
  - cgroup v2 ネイティブの決定論的な資源隔離と、`lk-scheduler`（[[0121]]）が直接消費する純粋・単一の `EffectiveUnitRequests` 契約。
  - `lk-gate` 受理時の静的矛盾拒否＋`lk-node` `CreateContainer` 時の実効 UID・`securityPolicy` 強制による多層防御と TOCTOU 排除、および実 `containerd` Linux スモーク試験によるカーネル実効値オラクル。
- **失うもの・引き受けるリスク**：
  - 既存の非特権化されていないコンテナイメージ（root 起動やルート FS への書き込みを前提とするイメージ）は、明示的に `readOnlyRootFilesystem = false` や `scratch` マウント（[[0117]]）、またはノード許可付きの `runAsNonRoot = false` を宣言しない限り起動に失敗する。特にイメージ側 `USER` 未宣言による暗黙 root は `lk apply` 時点ではなく `lk-node` の `CreateContainer` 時点で初めて `ErrRootUserDisallowed` として顕在化する。これは安全な既定値および `lk-gate` のレジストリ非依存と引き換えに意図的に引き受ける挙動である。
  - AppArmor LSM を持たない Linux ホスト（一部ディストリビューションや最小コンテナノード）では、ノード設定に `appArmorMode = .bestEffort` を明示する運用判断が要る。
  - Linux User Namespaces（UID 0 の非特権ホスト UID 写像）および稼働中コンテナの in-place 資源リサイズ（[[0077]] 決定 4）は本 ADR の範囲外とし、後続 ADR へ送る。
- **検証ゲート**：G1 に向けて本 ADR のスキーマ・`BuildSpecOpts` ゴールデン試験・`k8smap` DRT・実機 `containerd` スモーク試験、および [[0121]] スケジューラ・[[0122]] E2E オラクルと合わせて検証する。

## 関連ADR

- 前提（`depends-on`）：[[0001]]（動かさない前提・マルチテナント分離）、[[0014]]（CRI 不採用・containerd 直接駆動）、[[0016]]・[[0033]]（テナント別ブリッジ隔離と既定拒否）、[[0027]]（LKAL 種別スキーマと既定値補完）、[[0031]]（`core/node` 3 層構成と `lk-node`）、[[0037]]（`workload`/`unit` 最小スキーマ）、[[0040]]・[[0047]]（KRM ↔ LKAL パス写像と非すり替え原則）、[[0042]]（保護 Lean モデルの推移的閉包）、[[0077]]（G1〜G2 の User Namespaces・in-place 資源更新・CDI 順序方針）、[[0089]]（対等コンテナ・ノード側ランタイム許可リスト・CDI・cgroup v2 起動前検査）、[[0095]]（LKAL 0.3）、[[0096]]（構造化デバイス要求と CDI 写像）、[[0101]]（`WithSpecValidator`）、[[0102]]（既定値補完不変条件）、[[0109]]（`lk-gate` のステートレス関門境界）。
- 関連・連携する兄弟 ADR：[[0112]]（SPIFFE mTLS・Cedar サーバ認可）、[[0114]]（`lk-node` デーモン；スキーマ版上げは本 ADR に従う）、[[0115]]（Service・DNS）、[[0116]]（ホストポート DNAT）、[[0117]]（`volume` 種別と `scratch` 一時ボリューム）、[[0118]]（`tmpfs` Secret/ConfigMap 投影）、[[0119]]（プローブ・init コンテナ・`job`・`dependsOn`；本 ADR の `EffectiveUnitRequests` が `initContainers` を集計し、スキーマ版上げは本 ADR に従う）、[[0121]]（`EffectiveUnitRequests` を消費する `lk-scheduler`）、[[0122]]（E2E オラクル）。
