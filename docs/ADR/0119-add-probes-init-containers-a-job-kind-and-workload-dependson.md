---
title: unit のプローブと init コンテナ、work.nayutar/job 種別、および workload・job の dependsOn 起動ゲートを定める
status: proposed
date: 2026-12-08
depends-on: ["0001", "0027", "0032", "0034", "0037", "0039", "0040", "0041", "0042", "0047", "0051", "0052", "0053", "0054", "0055", "0066", "0071", "0088", "0089", "0094", "0095", "0098", "0101", "0102", "0107", "0109", "0110", "0112", "0114", "0115", "0117", "0120", "0121", "0123"]
---

# 0119: unit のプローブと init コンテナ、work.nayutar/job 種別、および workload・job の dependsOn 起動ゲートを定める

## コンテキスト

Nayutar は [[0037]]・[[0089]] により、`work.nayutar/workload` と `work.nayutar/unit` の 2 層スキーマ、1 つの Linux `netns` を共有する対等な複数コンテナ集合 `spec/containers`、および厳密な LIFO 起動・停止状態機械（`core/node/lifecycle`・`spec/Nayutar/Node.lean`）を備えている。また [[0098]] により、`cmd/lk-node` が配置フェンス付き `PatchStatus` でノード所有の 7 ステータスパス（`core/work/nodestatus.go:56-63` の `status/observedGeneration`・`status/phase`・`status/assignedNode`・`status/restartCount`・`status/lastExitCode`・`status/containers`・`status/condition/Ready`）を書き込む契約を定めた。

しかし、実運用ワークロードのライフサイクルと起動依存を制御するために必要な 4 つの機能が未定義である。

1. **コンテナ健全性プローブの欠如**：現行の `ProjectNodeStatus`（`core/work/nodestatus.go:160`）は `lifecycle.PhaseRunning` であることだけをもって `status/condition/Ready = .true` と射影しており、`ReconcileWorkload`（`core/controller/workload.go:109-111`）・`WorkloadStatusBad`（`core/controller/rank.go:361-363`）・保護 Lean モデル `wlReadyCount`（`spec/Nayutar/Esr.lean:1107-1113`）も `status/phase == .running` のみで `readyUnits` を集計している。起動完了待ち・トラフィック受付可否・デッドロック検出を宣言的に表現する手段がない。
2. **初期化コンテナ（init コンテナ）の欠如**：マイグレーション・前処理・サイドカー先行起動をアプリコンテナ開始前に順序実行する手段がなく、対等コンテナ集合 `spec/containers` だけでは「先行完了してから本系を起動する」契約や「本系完了後にサイドカーを逆順停止してユニット全体を正常完了させる」契約を表現できない。
3. **バッチ実行種別（`job`）の欠如**：`work.nayutar/workload` は常駐レプリカ維持（`replicas`）専用であり、規定回数の正常終了（`completions`）・並列度（`parallelism`）・再起動失敗回数上限（`backoffLimit`）・実行期限（`activeDeadlineSeconds`）を管理するバッチ実行リソースが存在しない。
4. **ワークロードおよびジョブ間の宣言的起動順序（`dependsOn`）の欠如**：データベースの準備完了を待ってからマイグレーション `job` を走らせ、さらに `job` 完了を待ってから後続 `workload` の `unit` 作成を開始する要件を、各コンテナの起動スクリプトやポーリング専用 init コンテナへ押し込める設計は宣言的でない。一方で、依存関係の導入は循環依存によるデッドロック・再帰的連鎖停止・[[0054]] の spec rank 単調性および [[0039]]・[[0055]] の ESR 証明を壊してはならない。

本 ADR は、これら 4 つの設計と境界・保護 Lean 定理への影響・検証オラクルを一貫して定める。デーモン本体（[[0114]]）、サービス・DNS による `Ready` 消費（[[0115]]）、制御面プロセス分割と `/sys` ファミリー一覧（[[0109]]）、リーダ選出・term フェンス（[[0110]]）、SPIFFE mTLS・Cedar 認可表（[[0112]]）、セキュリティコンテキスト・資源制限およびスキーマ版上げ（[[0120]]）、スケジューラ（[[0121]]）の詳細は各兄弟 ADR に委ね、重複定義しない。

## 決定

> 本決定は設計（`proposed`）であり、以下に示す LKAL スキーマ更新・Go 実装・Lean モデルおよび保護定理主張・DRT・`clustersim` 試験はいずれも未実装である。保護 Lean ファイルへの変更はユーザーがリポジトリ外パッチとして適用する（決定 2.3）。

### 1. データ構造・スキーマ・キー空間・所有権（`ActorID` / `InScope`）

すべてのスキーマは LKAL 0.3（[[0095]]）で記述し、`core/resource.CompileKindSchema` と `WithSpecValidator`（[[0101]]）で検証・既定値補完（[[0102]]）を行う。`unit`・`workload`・`node` スキーマの版上げは [[0120]] に従う。封筒条件（`status/condition/*`）の `state` はすべて LKAL 列挙値 `.true` / `.false` とする（`core/resource/envelope/validate.go:219`）。

#### 1.1 プローブと init コンテナの LKAL 0.3 スキーマ（`unit`・`workload`・`job`・`node` 共通）

起動・生存確認用の `def "probe-strict"`（`successThreshold` 上限 1）と準備確認用の `def "probe-readiness"` を `discriminator = "type"` の直和として分離し、Kubernetes と同一の制約（`startupProbe` / `livenessProbe` は `successThreshold == 1` 必須）をスキーマ層で強制する。

```lkal
def "probe-http-get" {
  type = .record
  field "path"   { type = .string, default = "/", min-length = 1, max-length = 2048 }
  field "port"   { type = .int, required = true, min = 1, max = 65535 }
  field "scheme" { type = .enum, default = .http, values = [.http, .https] }
  ### 正準 IPv4/IPv6 リテラルのみ許可（ValidateUnitSpec で netip.ParseAddr 検証）
  field "host"   { type = .string, min-length = 1, max-length = 45 }
  field "headers" {
    type = .map
    max-entries = 32
    key   { min-length = 1, max-length = 128, pattern = "[A-Za-z0-9-]+" }
    value { type = .string, max-length = 4096 }
  }
}

def "probe-exec" {
  type = .record
  field "command" {
    type = .list
    required = true
    min-items = 1
    max-items = 64
    items { type = .string }
  }
}

def "probe-tcp-socket" {
  type = .record
  field "port" { type = .int, required = true, min = 1, max = 65535 }
  ### 正準 IPv4/IPv6 リテラルのみ許可（ValidateUnitSpec で netip.ParseAddr 検証）
  field "host" { type = .string, min-length = 1, max-length = 45 }
}

def "probe-grpc" {
  type = .record
  field "port"    { type = .int, required = true, min = 1, max = 65535 }
  field "service" { type = .string, default = "", max-length = 253 }
}

def "probe-strict" {
  type = .record
  discriminator = "type"
  field "type" { type = .enum, required = true, values = [.exec, .httpGet, .tcpSocket, .grpc] }
  variant "exec"      { field "exec"      { required = true, use = &def/probe-exec } }
  variant "httpGet"   { field "httpGet"   { required = true, use = &def/probe-http-get } }
  variant "tcpSocket" { field "tcpSocket" { required = true, use = &def/probe-tcp-socket } }
  variant "grpc"      { field "grpc"      { required = true, use = &def/probe-grpc } }
  field "initialDelaySeconds" { type = .int, default = 0,  min = 0, max = 86400 }
  field "periodSeconds"       { type = .int, default = 10, min = 1, max = 86400 }
  field "timeoutSeconds"      { type = .int, default = 1,  min = 1, max = 3600 }
  field "successThreshold"    { type = .int, default = 1,  min = 1, max = 1 }
  field "failureThreshold"    { type = .int, default = 3,  min = 1, max = 1000 }
}

def "probe-readiness" {
  type = .record
  discriminator = "type"
  field "type" { type = .enum, required = true, values = [.exec, .httpGet, .tcpSocket, .grpc] }
  variant "exec"      { field "exec"      { required = true, use = &def/probe-exec } }
  variant "httpGet"   { field "httpGet"   { required = true, use = &def/probe-http-get } }
  variant "tcpSocket" { field "tcpSocket" { required = true, use = &def/probe-tcp-socket } }
  variant "grpc"      { field "grpc"      { required = true, use = &def/probe-grpc } }
  field "initialDelaySeconds" { type = .int, default = 0,  min = 0, max = 86400 }
  field "periodSeconds"       { type = .int, default = 10, min = 1, max = 86400 }
  field "timeoutSeconds"      { type = .int, default = 1,  min = 1, max = 3600 }
  field "successThreshold"    { type = .int, default = 1,  min = 1, max = 64 }
  field "failureThreshold"    { type = .int, default = 3,  min = 1, max = 1000 }
}
```

- 既定値（`initialDelaySeconds = 0`・`periodSeconds = 10`・`timeoutSeconds = 1`・`successThreshold = 1`・`failureThreshold = 3`）は Kubernetes v1.37 の既定値と一致させる。整数秒で宣言し、`lk-node` 内部では `s * 1000` の整数ミリ秒へ変換して浮動小数点を排する。
- 名前付きポートおよびプローブ個別の `terminationGracePeriodSeconds` は導入しない（ポートは整数 `1..65535` のみ、終了猶予はユニット単位の `stopGraceMs` を用いる）。`httpGet.host` および `tcpSocket.host` は **IP リテラル専用**とし、`ValidateUnitSpec` / `ToNodeUnit` が `netip.ParseAddr` で正準 IPv4/IPv6 リテラル（ゾーン ID なし、IPv4 射影 IPv6 禁止）のみを受理し、ホスト名を fail-closed 拒否する。gRPC プローブは標準の平文 `grpc.health.v1.Health/Check` とし、`service = ""` はサーバ全体の健全性を照会する（接続先は IP リテラル直接指定とし、他プローブと同じ netns 固定ダイヤラを使用する。決定 2.1）。
- **バリアント切替時の空レコード除去（[[0123]] 依存）**：`probe-strict`・`probe-readiness` のバリアント配下には `.defaulted` 葉を持つ子レコード（`httpGet` の `path`/`scheme`、`grpc` の `service`）が含まれるため、`.grpc` / `.httpGet` から `.tcpSocket` / `.exec` へ `type` を切り替える際、`.defaulted` 葉剥がし（`core/resource/defaulted.go`）後に非活性の未所有空レコード（`grpc {}` / `httpGet {}`）が残留して `L503` で拒否される。本 ADR のプローブバリアント切替は [[0123]]（`LKAL v0.4.0` の活性バリアント照会 API による非活性未所有空レコードの除去）の有効化を前提とする。
- `def "container-spec"` に任意の `startupProbe`（`probe-strict`）・`readinessProbe`（`probe-readiness`）・`livenessProbe`（`probe-strict`）を追加する。
- `def "init-container-spec"` は `def "container-spec"` と同一の実行・マウント（`mounts`・[[0117]] `volumeMounts`・[[0118]] `projectedMounts`）・環境（`env`・[[0118]] `envRefs`）・プローブ・[[0120]] セキュリティ／資源欄を持ち、加えて `field "restartPolicy" { type = .enum, default = .never, values = [.never, .always] }` を宣言する。`restartPolicy == .never`（通常の完了型 init コンテナ）では `startupProbe`・`readinessProbe`・`livenessProbe` のいずれかの指定を `ValidateUnitSpec`（`core/work/schemas.go:127`、[[0101]]）で fail-closed 拒否する。`restartPolicy == .always`（ネイティブサイドカー型 init コンテナ）では 3 プローブすべてを許可する。
- `core/work/unit.schema.lkal` の `root/spec`、`core/work/workload.schema.lkal` の `def "unit-template"`、`core/work/job.schema.lkal`（新規追加）の `def "job-unit-template"`、`core/node/node.schema.lkal` の `def "unit"` に、任意の順序付きレコード集合 `field "initContainers"`（`min-entries = 1`・`max-entries = 32`・`unique-by = ["order"]`・キーは小文字 RFC 1123 ラベル `1..63`・値は `use = &def/init-container-spec`）を追加する。
- **`initContainers` の `key-ref` 配置**：`refs` は `root/spec/refs` に属し `def "unit-template"`（`core/work/schemas.go:139,175-220` で単独コンパイルされる）の外側にあるため、`initContainers` の `key-ref` は各クラスタ側スキーマの **`root/spec`** に配置する：
  - `core/work/unit.schema.lkal`（`root/spec`）：`init-container-volume-mounts`（`initContainers/*/volumeMounts/*/volume` → `volumes`）、`init-container-env-refs`（`initContainers/*/envRefs/*/ref` → `refs`）、`init-container-projected-refs`（`initContainers/*/projectedMounts/*/items/*/ref` → `refs`）。
  - `core/work/workload.schema.lkal`（`root/spec`）および `core/work/job.schema.lkal`（`root/spec`、§1.2 参照）：`template/initContainers/*/volumeMounts/*/volume` → `template/volumes`、`template/initContainers/*/envRefs/*/ref` → `refs`、`template/initContainers/*/projectedMounts/*/items/*/ref` → `refs`。
  - `core/node/node.schema.lkal` の `def "unit"` はクラスタ側 `refs` を持たないため、`refs` を指す `key-ref` を一切持たない。
- `initContainers` と `containers` のキー集合は互いに素でなければならず、`ValidateUnitSpec` / `ValidateWorkloadSpec` / `ValidateJobSpec`（新規追加）が重複名を拒否する（`node.ContainerID(unitID, name)` の一意性維持）。`spec/devices` のコンテナ参照先（`key-ref`）は従来どおり `containers` を対象とし、init コンテナへのデバイス割当は対象外とする。
- `core/work/unit.schema.lkal` の `root/spec/owner` の `targets` を `[&workload.work.nayutar, &job.work.nayutar]` へ拡張する。
- `core/work/unit.schema.lkal` の `root/status` を次のように拡張する：
  - `def "container-status"` に `field "ready" { type = .bool }` と `field "started" { type = .bool }` を追加する（`status` は `default` 禁止のため任意宣言とし、`lk-node` が常に明示出力する）。
  - `root/status` に `field "initContainers"`（`status/containers` と同じキー制約・値 `def "container-status"`）を追加する。

#### 1.2 `work.nayutar/job` 種別スキーマとキー空間

- グループ・種別：`work.nayutar` グループの `job`（修飾名 `job.work.nayutar`）、埋め込みスキーマ `core/work/job.schema.lkal`（新規追加、`id = "nayutar:work.nayutar/job/0.1"`, `version = "0.1.0"`）。
- キー空間：`/t/<tenant>/o/work.nayutar/job/<name>`（namespace は持ち込まない、[[0001]]）。
- 作成時 `meta/name` 上限と連番上限：子 `unit` 名は **`<job>-j<seq>`** とし、`seq` は同一テナント内の**所有・非所有を問わない全既存 `unit` 名**のうち `<job>-j<d>`（正規の非負 10 進整数）に一致するものの最大値 `maxExistingSeq` に対して **`seq = maxExistingSeq + 1`**（一致 0 件のときは `0`）で単調採番する。すべての有効な `job` 名で子 `unit` 名が 63 バイト以内に収まるよう **`seq <= 9999`（4 桁上限、`seqCap = 9999`）** を強制し（接頭区切り `-j` は 2 バイト）、[[0071]]・[[0088]] の式 **`63 - 2 - 4 = 57`** に従い、`job.schema.lkal` の `root/meta/name` に **`max-length = 57`** を宣言して作成経路で強制する。

```lkal
def "job-unit-failure" {
  type = .record
  field "restarts"       { type = .int,  required = true, min = 0 }
  field "terminalFailed" { type = .bool, required = true }
}

root {
  field "meta" {
    type = .record
    open = true
    field "name" { type = .string, max-length = 57 }
  }
  field "spec" {
    type = .record
    required = true
    ### restart は [.never, .onFailure], default = .never
    field "template" { required = true, use = &def/job-unit-template }
    field "completions"           { type = .int, default = 1, min = 1, max = 1000 }
    field "parallelism"           { type = .int, default = 1, min = 1, max = 1000 }
    field "backoffLimit"          { type = .int, default = 6, min = 0, max = 100 }
    field "activeDeadlineSeconds" { type = .int, min = 1, max = 2592000 }
    field "dependsOn" {
      type = .map
      min-entries = 1
      max-entries = 16
      key {
        min-length = 1
        max-length = 63
        pattern = "[a-z0-9]([a-z0-9-]*[a-z0-9])?"
      }
      value { use = &def/workload-dependency }
    }
    field "refs" {
      type = .map
      key   { min-length = 1, max-length = 253, pattern = "[A-Za-z0-9._-]+" }
      value { type = .ref, targets = [&secret, &configmap] }
    }
    key-ref "container-volume-mounts" {
      from = "template/containers/*/volumeMounts/*/volume"
      to = "template/volumes"
    }
    key-ref "init-container-volume-mounts" {
      from = "template/initContainers/*/volumeMounts/*/volume"
      to = "template/volumes"
    }
    key-ref "container-env-refs" {
      from = "template/containers/*/envRefs/*/ref"
      to = "refs"
    }
    key-ref "init-container-env-refs" {
      from = "template/initContainers/*/envRefs/*/ref"
      to = "refs"
    }
    key-ref "container-projected-refs" {
      from = "template/containers/*/projectedMounts/*/items/*/ref"
      to = "refs"
    }
    key-ref "init-container-projected-refs" {
      from = "template/initContainers/*/projectedMounts/*/items/*/ref"
      to = "refs"
    }
    key-ref "image-pull-secrets" {
      from = "template/imagePullSecrets"
      to = "refs"
    }
  }
  field "status" {
    type = .record
    field "startTimeMs"      { type = .int, min = 0 }
    field "completionTimeMs" { type = .int, min = 0 }
    field "active"           { type = .int, min = 0 }
    field "succeeded"        { type = .int, min = 0 }
    field "failed"           { type = .int, min = 0 }
    ### 失敗済み・再起動済み子 unit の単調増加台帳（外部削除後も減算しない）
    field "unitFailures" {
      type = .map
      max-entries = 2048
      key {
        min-length = 1
        max-length = 63
        pattern = "[a-z0-9]([a-z0-9-]*[a-z0-9])?"
      }
      value { use = &def/job-unit-failure }
    }
  }
}
```

- **`def "job-unit-template"` のテンプレート対等性**：`def "job-unit-template"` は `workload` の `def "unit-template"` と対等に、`containers`・`initContainers`・`volumes`（[[0117]]）・`imagePullSecrets`（[[0114]]、`.list` of `.string`、`min-items = 1`・`max-items = 16`・`unique = true`；LKAL v0.3 の `.list` 向け `key-ref` 構文に従い `from = "template/imagePullSecrets"` とし `/*` は付けない）・**`labels`**（[[0115]]、`service.spec.selector` と同一文法・`max-entries = 32`、`ReconcileJob` が子 `unit` の `meta/labels` へ伝播）・**`placementGroup`**（[[0121]]、`.ref` `targets = [&placementgroup.work.nayutar]`、子 `unit` の `spec/placementGroup` へ伝播）・`devices`/`deviceTopology`（およびそれらのテンプレート内 `key-ref`）・`runtimeClass`・`stopGraceMs`・`backoff*Ms` を備える。唯一の差分として `job/spec/template/restart` は `[.never, .onFailure]`（既定 `.never`）に制限し、`.always` をスキーマで拒否する（常駐再起動では終端状態に到達しない）。
- `ValidateJobSpec`（[[0101]]）は `template/imagePullSecrets` の各エイリアスが `spec/refs` 上で **`core/secret`** を指すことを検査し、`core/configmap` 参照を fail-closed 拒否する（`ValidateUnitSpec`・`ValidateWorkloadSpec` と同一規則、[[0114]]）。
- **`job` には `status/phase` を持たせない。** 終端および依存状態はすべて封筒管理の `status/condition`（[[0027]]）で表現する：
  - 完了：`status/condition/Completed`（`state = .true` のとき `reason = "CompletionsReached"`）。
  - 失敗：`status/condition/Failed`（`state = .true` のとき `reason = "BackoffLimitExceeded"`・`"DeadlineExceeded"`・`"SeqCapExceeded"` のいずれか）。`Completed` と `Failed` は互いに排他とする。
  - 名前衝突観測（非終端）：テナント内に他主体所有または未所有の `<job>-j<seq>` が存在して連番をスキップした場合は `status/condition/UnitNameCollision`（`state = .true`, `reason = "ForeignUnitNameCollision"`）を記録する。
  - 依存・循環：`dependsOn` 指定時は `status/condition/DependenciesSatisfied` および循環検出時の `status/condition/DependencyCycle` を記録する（決定 2.4）。
  - Nayutar 既存の過去分詞規約（`Scheduled`・`Evicted`）および `dependsOn` の条件名と統一するため `Completed` を正準名とする（Kubernetes `batch/v1` の `Complete` と 1 対 1 対応する）。
- **`backoffLimit` は `job/status/unitFailures` 単調失敗台帳でコンテナ再起動回数と失敗終了を合算する。** 子 `unit` の `restart = .onFailure` 下での `lk-node` による再起動（`unit.status/restartCount`）も、子 `unit` の失敗終了（`status/phase ∈ {.failed, .stopped}` かつ正常完了でないもの）も `job/status/unitFailures` に単調追記して合算し、生存中 `unit` のみからの再計算は一切行わない（外部から失敗済み子 `unit` が削除されても `status/failed` は減少しない。詳細は決定 2.3）。

#### 1.3 `workload/spec/dependsOn` および `job/spec/dependsOn` スキーマ

`core/work/workload.schema.lkal` および `core/work/job.schema.lkal` の `root/spec` に共通の任意欄 `dependsOn` を追加する。`discriminator = "kind"` により `(kind, condition)` の正当な組だけをスキーマで受理し、`tenant` 欄を持たないことで同一テナント限定を構造的に固定する。

```lkal
def "workload-dependency" {
  type = .record
  discriminator = "kind"
  field "kind" { type = .enum, required = true, values = [.workload, .job] }
  field "name" {
    type = .string
    required = true
    min-length = 1
    max-length = 59
    pattern = "[a-z0-9]([a-z0-9-]*[a-z0-9])?"
  }
  variant "workload" {
    field "condition" { type = .enum, default = .ready, values = [.ready] }
  }
  variant "job" {
    field "condition" { type = .enum, default = .completed, values = [.completed] }
  }
}
```

- LKAL v0.3 は `.list` の要素型をスカラーに限定する（レコード要素の `.list` は `L601` 拒否）ため、`workload.schema.lkal` と `job.schema.lkal` の `root/spec` には `field "dependsOn" { type = .map, min-entries = 1, max-entries = 16, key { min-length = 1, max-length = 63, pattern = "[a-z0-9]([a-z0-9-]*[a-z0-9])?" }, value { use = &def/workload-dependency } }` を置く。
- `ValidateWorkloadSpec` / `ValidateJobSpec`（[[0101]]）は単一文書内の静的検査として `(kind, name, condition)` の重複、自己参照（`workload` における `kind == .workload && name == meta/name`、`job` における `kind == .job && name == meta/name`）、および `kind == .job` における `len(name) > 57` を拒否する。複数オブジェクトに跨る循環依存の検出はコントローラ側で行う（決定 2.4）。

#### 1.4 書き込み主体（`ActorID`）・葉パス所有権・`InScope` 分離

ルート・書込主体・Cedar 認可表の単一情報源は [[0112]]、`/sys` ファミリー一覧は [[0109]] に置く。本 ADR が関係する主体とスコープ境界は次のとおりとする。

| 主体（`ActorID` / 実行プロセス） | 対象種別・入口 | 許可される書き込み範囲 | 読み取り・Watch |
| --- | --- | --- | --- |
| `controller:workload`（`lk-reconciler`・`reconciler` リーダ役割、[[0109]]・[[0110]]） | `work.nayutar/workload` `EntranceStatus`<br>`work.nayutar/unit` `EntranceSpec` | `workload` の `UpdateStatus`/`PatchStatus`<br>`ownerKind = workload.work.nayutar` の `unit` に対する `WorkloadUnitScope`（既存 `core/work/schemas.go:159-171` の 11 規則に `Subtree("spec/initContainers")` を追加；他兄弟 ADR の正準追加パスと併せて単一列挙集合を構成）の `Apply`/`ApplyExact`/`Delete` | `work.nayutar/workload`・`work.nayutar/unit`・`work.nayutar/job`（`dependsOn`・循環検出用の読み取り専用）・`refs` 参照先 |
| `controller:job`（`lk-reconciler`・`reconciler` リーダ役割、[[0109]]・[[0110]]） | `work.nayutar/job` `EntranceStatus`<br>`work.nayutar/unit` `EntranceSpec` | `job` の `UpdateStatus`/`PatchStatus`<br>`ownerKind = job.work.nayutar` の `unit` に対する同一の親所有 `WorkloadUnitScope` パス集合の `Apply`(`CreateOnly`) / `Delete` | `work.nayutar/job`・`work.nayutar/unit`・`work.nayutar/workload`（`dependsOn`・循環検出用の読み取り専用）・`refs` 参照先（`/sys/` なし） |
| `controller:unit-placement`（`lk-scheduler`・`scheduler` リーダ役割、[[0109]]・[[0110]]・[[0121]]） | `work.nayutar/unit` `EntranceSpec` & `EntranceStatus` | `spec/placement/**` および `status/condition/Scheduled`・`status/condition/Evicted`（不変） | `work.nayutar/unit`、読み取り専用 `/sys/nodes/`・`/sys/node-health/`（ほか [[0121]] 所定の読み取り） |
| `node:<nodeName>`（`cmd/lk-node`, [[0098]]・[[0114]]） | `work.nayutar/unit` `EntranceStatus`（`PatchStatus` のみ） | `NodeUnitStatusScope` の正準ノード所有パス集合（`core/work/nodestatus.go:56-63` の既存 7 パスに [[0114]] の `status/ips` と本 ADR の `status/initContainers` を加えた 9 パス；配置フェンス 4 `OpTest` 必須） | `work.nayutar/unit`（ほか [[0112]] ノード制限表に従う） |

- **`work.nayutar/job` の `PrimaryKinds` 登録と Cedar 認可**：`JobControllerScope`（新規追加）は `PrimaryKinds` に `work.nayutar/job` と `work.nayutar/unit` を含め、`lk-reconciler` 上で SVID `/controller/job`（`ActorID = controller:job`）として稼働する。対応する Cedar 認可規則は [[0112]] の認可表に定義する。
- `ControllerScope`（`core/controller/scope.go`）の `WritePerm` に任意の `OwnerKindFilter`（新規追加）を導入し、`controller:workload` は `workload.work.nayutar` 所有 `unit` のみ、`controller:job` は `job.work.nayutar` 所有 `unit` のみに閉じる。さらに葉パス所有権（`ActorID` による `K202` 拒否）が実行時にも相互書換を禁止する。**本文を持たない `DELETE /t/{tenant}/o/work.nayutar/unit/{name}?rev=<rev>`（`core/wire/client.go:325-338`・`core/wire/handler.go:1185-1193`）および既存 `unit` への `Apply`/`ApplyExact` では、`lk-gate`（[[0112]]）が保存済み `unit` の `spec/owner` 参照先修飾 kind を読み取り、期待する `meta/revision` の CAS 事前条件と同一の `Store.Txn` 内で束縛して検証することを必須とする**（`spec/owner` 不在または `OwnerKindFilter` 不一致時は HTTP `403 Forbidden`、`meta/revision` 競合時は HTTP `409 Conflict`）。クライアント側でも `CheckThenDelete`（`core/controller/roc.go:1261-1268`）が取得済み `latest` の所有者 kind を `Request` に渡して事前検査する。これにより、`controller:workload` と `controller:job` が互いの `unit` を削除・上書きすることは構造上不可能となり、`ScopesDisjoint` は 3 コントローラ（`workload`・`job`・`unit-placement`）および `node:<nodeName>` の全対で真となる。

---

### 2. 振る舞いの契約

#### 2.1 プローブ実行・時計・ステータス反映・再起動

1. **実行主体と時計**：すべてのプローブは当該 `unit` を実行中の `cmd/lk-node`（[[0114]]）がローカルに実行する。タイマーとタイムアウトはすべて `core/sim.Clock`（[[0032]]）上の整数ミリ秒で駆動し、プローブ判定の状態遷移自体は純粋パッケージ `core/node/probe`（新規追加）に分離して `core/boundaries_test.go` と `testing/synctest` の決定論性を保つ。
2. **ハンドラ実行境界（netns 固定 `DialContext` による接続と SSRF 防止）**：
   - **素朴な「`setns` 後に標準 `net/http` / gRPC で接続する」実装は禁止する。** Go の `net/http`（`http.Transport`）・`grpc`・および pure-Go DNS リゾルバは新規ゴルーチン上で接続・名前解決を行うため、Go スケジューラによりホスト `netns` に属する別 OS スレッドへ移ってしまい、プローブからホスト `netns` 専用リスナへ到達できる SSRF が生じる。
   - **共通の netns 固定 `DialContext`（`core/node/netns` 新規追加）**：`httpGet`・`tcpSocket`・`grpc` のすべてのネットワークプローブは同一の netns 固定 `DialContext(ctx, network, addr)` を通す。この `DialContext` は専用ゴルーチン上で `runtime.LockOSThread()` を呼んで OS スレッドを固定し、元の netns FD を退避したうえで `unix.Setns(unitNetnsFD, unix.CLONE_NEWNET)` でユニット `netns` へ入り、その中でソケットを生成（`unix.Socket` + `SOCK_NONBLOCK | SOCK_CLOEXEC`）して非ブロッキング `connect`（`ctx` 期限監視付き）を実行し、確立したソケット FD を **`net.FileConn`** で `net.Conn` へ包んで返す。`defer` で必ず元のホスト `netns` へ `setns` 復元してから `runtime.UnlockOSThread()` する（復元失敗時はスレッドをアンロックせず終了させ、汚染スレッドを Go ランタイムへ戻さない）。カーネル上でユニット `netns` に束縛されたソケットは以後の任意ゴルーチン・OS スレッドからの `Read`/`Write` でもユニット `netns` を離れない。
   - **接続先 `host` の IP 専用化と名前解決禁止**：`host` 省略時は `127.0.0.1`（ユニット `netns` 内ループバック）またはユニット CNI IP、明示時は **`ValidateUnitSpec` / `ToNodeUnit` で正準 IPv4/IPv6 リテラルに限定**し、プローブ経路で DNS 名前解決を一切行わない（ホスト `/etc/resolv.conf` への漏洩と pure-Go リゾルバの別ゴルーチン実行を根絶する。将来の ADR でホスト名を許可する場合でも、Go 標準リゾルバは禁止し、ソケットを同じくユニット `netns` 内で生成して `net.FileConn` で包む専用リゾルバ＋ユニット `resolv.conf` を必須とする）。これにより `127.0.0.1` にのみ bind したコンテナリスナも安全にプローブでき、ホスト側の `nftables` `guard_input`/`guard_forward` に特例穴を開けずに済む。
   - **`httpGet`・`tcpSocket`・`grpc` の個別契約**：
     - `httpGet`：ユニットごとに独立した `http.Transport` へ上記 netns 固定 `DialContext` を設定し、`DisableKeepAlives: true`（プール済みソケットが旧 `netns` をピン留めして解放を妨げるのを防ぐためアイドル接続プールを無効化）、`Proxy: nil`（ホスト環境変数プロキシ無効化）、かつリダイレクト非追従（`CheckRedirect` で `http.ErrUseLastResponse` を返し HTTP `200..399` を成功とする）とする。
     - `tcpSocket`：上記 netns 固定 `DialContext` で TCP 接続を確立し、成功直後にクローズする。
     - `grpc`：`grpc.WithContextDialer` へ同一の netns 固定 `DialContext` を渡し、IP リテラル直接指定の `passthrough:///127.0.0.1:<port>`（またはユニット CNI IP）で平文 `grpc.health.v1.Health/Check` を実行する（外部 DNS リゾルバを呼ばない）。
   - `exec` は `containerd` の `task.Exec` により対象コンテナ内で直接プロセスを実行し、終了コード `0` を成功、非ゼロまたは `timeoutSeconds` 超過（SIGKILL 後始末）を失敗とする。
3. **評価順序と閾値**：
   - コンテナ起動後、`startupProbe` が宣言されていれば最初に `startupProbe` のみを `initialDelaySeconds` 後に `periodSeconds` 間隔で実行する。この間 `readinessProbe` と `livenessProbe` は抑止され、コンテナの `started = false`・`ready = false` とする。
   - `startupProbe` が 1 回成功（`successThreshold == 1`）すると `started = true` となり、以降の同一実行サイクルでは `startupProbe` を停止して `readinessProbe`・`livenessProbe` を開始する。`startupProbe` が未宣言のコンテナはタスク起動直後に `started = true` とする。
   - `readinessProbe` が未宣言のコンテナは `started == true` かつ `TaskRunning == true` で直ちに `ready = true` とする。宣言時は初期 `ready = false` から `successThreshold` 回連続成功で `true`、`failureThreshold` 回連続失敗で `false` へ遷移する。
   - `livenessProbe` または `startupProbe` が `failureThreshold` 回連続失敗すると、`Runner` は `core/node/lifecycle` へ決定論イベント `EvProbeLivenessFailed{ContainerIndex, NowMs}`（新規追加）を投入する。
4. **liveness 失敗時の再起動・`PhaseBackoff` と [[0089]] との整合**：
   - `EvProbeLivenessFailed` は [[0089]] の「失敗だけ運命共有」原則に従い、当該ユニット全体を統一 LIFO 順序（`StopProbes` → `StopAppContainers`［`stopGraceMs` 猶予の SIGTERM → SIGKILL → [[0097]] の追跡 `ActionDeleteTask` 再試行 → `ActionDeleteContainer`］ → `StopSidecarContainers`/`CleanupInitContainers` → `CleanupProjections`［[[0118]]］ → `UnpublishVolumes`［[[0117]]：`NodeUnpublishVolume`＋`scratch` 破棄］ → `DelCNI` → `RemoveNetns`）で停止し、ユニットの `spec/restart` 規則を適用する：`.always` または `.onFailure` では `PhaseBackoff`（`restartCount++`；サンドボックス単位の完全 LIFO 解放により `tmpfs` 機密を破棄しつつノード大域の `NodeStageVolume` のみステージ済み維持、指数バックオフ後に統一起動順序の先頭から再起動）、`.never` では `PhaseStopped`（最後のローカル消費者終了時は `NodeUnstageVolume` も完遂、`status/phase = .failed`、理由 `LivenessProbeFailed`）へ遷移する。
5. **ステータス射影と [[0098]] への統合**：
   - `ProjectNodeStatus`（`core/work/nodestatus.go:160`）は `lifecycle.State` とプローブ状態を受け取り、`status/initContainers/<name>`・`status/containers/<name>` の `{state, ready, started, lastExitCode}` を出力する。
   - `status/condition/Ready` は、`lifecycle.Phase == PhaseRunning` かつ全通常 init コンテナが正常完了済み、かつ全サイドカー init コンテナおよび全アプリコンテナ（`spec/containers`）が `TaskRunning && ready == true` であるときに限り `state = .true, reason = "Ready"` とする。それ以外は `state = .false` とし、init 実行中は `Initializing`、稼働中でいずれかのコンテナが未準備のときは `ContainersNotReady` を設定する。
   - `IsUrgentNodeStatusTransition`（`core/work/nodestatus.go:234`）は `Ready` 条件の `.true` ↔ `.false` 反転を緊急遷移に追加し、250ms 合流窓をバイパスして直ちに `PatchStatus` することで、サービス基盤（[[0115]]）および `dependsOn` ゲートへの反映遅延を抑える。
   - **準備完了集計の 3 箇所同時変更（Go・rank・Lean モデル）**：準備完了はプローブ由来の `status/condition/Ready` から定めるため、次の 3 箇所をすべて同時に `unitOwnedSpecMatches` かつ `status/phase == .running` かつ **`status/condition/Ready.state == .true`** へ厳格化する（§2.3.3(2) のユーザー適用保護パッチ対象）：
     - `ReconcileWorkload` の `readyUnits` 集計（`core/controller/workload.go:109-111`：`existing.Status.Phase == work.PhaseRunning && existing.Status.Conditions[work.ConditionReady].State == "true"`）。
     - `WorkloadStatusBad`（`core/controller/rank.go:361-363`：同一条件へ変更）。
     - 保護 Lean モデル `wlReadyCount`（`spec/Nayutar/Esr.lean:1107-1113`：`existing.status.phase == .running` に加え `assocLast "Ready" existing.status.conditions` が `some c` かつ `c.state == "true"` であることを要求；併せて `unitWorkloadSame`［`spec/Nayutar/Esr.lean:1841-1846`］に `"Ready"` 条件保存を追加）。
     - **DRT 帰結**：上記 3 箇所は `esr` DRT（`reconcile_workload`・`workload_rank`・`projected_workload_matched`）で 1 対 1 照合されるため、片側だけの変更は `esr` DRT 不一致となる。ユーザーが `spec/Nayutar/Esr.lean` の保護パッチを適用した後に Go 側 2 箇所を同期更新し、`go test -tags drt ./core/drt/...` の `esr` スイートを実行して一致を検証する。

#### 2.2 init コンテナの実行順序・再起動・対等コンテナとの相互作用

1. **統一起動順序（`core/node/lifecycle`）**：(1) `PrepareNetns`（`ActionCreateNetns`）→ `AddCNI`（`ActionAddCNI`、`resolv.conf` および活性サブネットリースを含む）→ (2) `StageAndPublishVolumes`（[[0117]]：未ステージなら `NodeStageVolume`＋`NodePublishVolume`＋`scratch`）→ (3) `PrepareProjections`（[[0118]]：`tmpfs` マウント＋原子的ファイル生成）→ (4) **`RunInitContainers` / サイドカー init**（本 ADR、`PhaseInitializing` として `spec/initContainers` を `order` 狭義昇順に 1 つずつ直列実行）→ (5) `StartAppContainers`（[[0089]]・[[0120]]：`ActionEnsureImage` → `ActionCreateContainer` → `ActionStartTask`）→ (6) `StartProbes`（本 ADR）。
   - **通常 init コンテナ（`restartPolicy = .never`）**：`ActionEnsureImage` → `ActionCreateContainer` → `ActionStartTask` を実行し、終了を待つ。終了コード `0` で終了したら直ちに `ActionDeleteTask` → `ActionDeleteContainer` でコンテナ資源を解放（同一サンドボックスサイクル内の共有 `scratch`／公開ボリューム／`projectedMounts` は保持）し、次の init コンテナへ進む。非ゼロ終了時は、すでに起動済みのサイドカープローブ・サイドカー init コンテナ・`CleanupProjections`（[[0118]]）・`UnpublishVolumes`（[[0117]]）・`DelCNI`・`RemoveNetns` を厳密な LIFO で解放し、ユニットの `spec/restart`（`.always`/`.onFailure` → `PhaseBackoff`［ノード大域 `NodeStageVolume` は維持し、バックオフ後に統一起動順序の先頭から全再実行］、`.never` → `PhaseStopped` / `.failed`［最後のローカル消費者終了時は `NodeUnstageVolume` も実行］）に従う。
   - **サイドカー init コンテナ（`restartPolicy = .always`）**：`ActionEnsureImage` → `ActionCreateContainer` → `ActionStartTask` を実行し、タスク起動（`startupProbe` 宣言時はその成功）を確認したら**稼働したまま**次の init コンテナへ進む。
2. **対等アプリコンテナ（[[0089]]）との相互作用と統一 LIFO 停止順序**：
   - すべての init コンテナが通過（通常型は `exitCode == 0` で終了・解放、サイドカー型は起動・`startupProbe` 通過）した後にのみ、`StartAppContainers` で `spec/containers` の対等アプリコンテナ群を `order` 昇順に起動し、続いて `StartProbes` を開始する。
   - 稼働中にサイドカー init コンテナが異常終了または `livenessProbe` 失敗した場合は、対等コンテナの失敗と同様にユニット全体の運命共有 LIFO 停止・再起動規則を適用する。
   - **バッチ完了との整合**：ユニットの `spec/restart` が `.never` または `.onFailure` で、すべてのアプリコンテナ（`spec/containers`）が `exitCode == 0` で正常終了した場合、稼働中のサイドカー init コンテナはユニット完了を阻害しない。`lifecycle` は `StopProbes` → 完了済みアプリコンテナの解放 → `StopSidecarContainers`/`CleanupInitContainers`（`order` 降順に SIGTERM → `stopGraceMs` → SIGKILL → [[0097]] 追跡 `ActionDeleteTask` 再試行 → `ActionDeleteContainer`）→ `CleanupProjections`（[[0118]]）→ `UnpublishVolumes`（[[0117]]：`NodeUnpublishVolume`＋`scratch` 破棄；最後のローカル消費者終了時のみ `NodeUnstageVolume`）→ `DelCNI` → `RemoveNetns` を完遂し、ユニットの `status/phase` を `.succeeded` と射影する。
   - **完全ティアダウン順序（厳密な LIFO）**：外部停止・失敗・完了いずれのティアダウンでも、`StopProbes` → `StopAppContainers`（`order` 降順 `n-1..0`、[[0097]] の追跡 `ActionDeleteTask` 再試行付き）→ `StopSidecarContainers`/`CleanupInitContainers`（`order` 降順 `m-1..0`）→ `CleanupProjections`（[[0118]]）→ `UnpublishVolumes`（[[0117]]：`NodeUnpublishVolume`＋`scratch` 破棄；最後のローカル消費者終了時のみ `NodeUnstageVolume`）→ `DelCNI`（`ActionDelCNI`）→ `RemoveNetns`（`ActionRemoveNetns`）を守る。`PhaseBackoff` 再起動時も同一のサンドボックス単位完全 LIFO 解放を実行し、ノード大域の `NodeStageVolume` のみステージ済み状態を維持する。
3. **ログ取得時の既定コンテナ選択とノード側パス配置（[[0113]]・[[0114]] との整合）**：
   - ユニット単位のノード側ファイル配置（`<stateDir>/sandboxes/<SandboxID>/{logs,resolv.conf,projected,volumes,scratch}`）は [[0114]] の単一表に従う。
   - `spec/initContainers`（通常型またはサイドカー型）を持つ `unit` に対して `-c` / `container` クエリを省略した場合、既定コンテナは **`spec/containers` がちょうど 1 件のときにその唯一のアプリコンテナ** を選択する（`spec/initContainers` は既定候補に含めない）。`len(spec/containers) > 1` で `-c` / `container` を省略した場合は HTTP `400 Bad Request` で拒否する。明示的な `-c <initName>`（完了済み通常 init または稼働中サイドカーを含む）は許可する（`initContainers` と `containers` のキー集合は互いに素）。

#### 2.3 `job` コントローラ・ESR rank・保護 Lean 仕様への影響

1. **純粋調整核 `ReconcileJob(snap JobSnapshot) ([]Action, error)`（新規追加）**：
   - `JobSnapshot` は `{Tenant, Job, Units, Dependencies, DependencyGraph, NowUnixMs, SpecFailureReasons}` を取り、時計・ストア・ゴルーチンに直接触れない（`core/boundaries_test.go` 準拠）。`Units` は同一テナント内の全 `work.nayutar/unit`（本 `job` の所有か他主体所有・未所有かを問わない）を含む。
   - `spec/owner == [&job.work.nayutar, job.Name]` に一致する所有子 `unit` を `succeeded`（`status/phase == .succeeded`）・`failedUnits`（`status/phase ∈ {.failed, .stopped}` かつ正常完了でないもの）・`active`（それ以外）に分類する。
   - **`job/status/unitFailures` 単調失敗台帳と `backoffLimit` カウント**：
     - 失敗試行回数は生存中 `unit` のみから再計算せず、`job/status/unitFailures`（子 `unit` 名 → `{restarts, terminalFailed}`）に単調増加台帳として永続化する。
     - 既存の `job.Status.UnitFailures` エントリは、対応する `unit` が外部から削除されても一切削除・減算しない。現在生存する各所有子 `unit` `u` について `nextRestarts = max(prev.restarts, u.status/restartCount)` および `nextTerminalFailed = prev.terminalFailed || isFailedUnit(u)` を計算し、`nextRestarts > 0 || nextTerminalFailed` なら台帳へ記録する。
     - 総失敗試行回数 `failedAttempts` を
       `failedAttempts = max(job.Status.Failed, Σ_{e ∈ nextUnitFailures} (e.restarts + (1 if e.terminalFailed else 0)))`
       と定義し、`job/status/failed` へ記録する。`restart == .never` では `restartCount == 0` のため失敗子 `unit` 1 件につき 1 増え、`restart == .onFailure` では `lk-node` がコンテナを再起動するたびに `restartCount` が 1 増え、外部削除を経ても `failedAttempts` は厳密に非減少となる。
   - **全既存 `unit` 名走査による連番決定・他主体衝突スキップ・`seqCap` 上限**：
     - テナント内の全 `unit`（所有・非所有を問わない）から、名前が `<job>-j<d>`（`<d>` は先頭 0 を持たない正規の非負 10 進整数 `0|[1-9][0-9]*`）に一致するものを走査し、最大値 `maxExistingSeq` を求める（一致 0 件なら `-1`；`<d>` が `9999` を超えるか整数表現を超える場合は `seqCap + 1 = 10000` に飽和させる）。
     - `<job>-j<d>` に一致しつつ `spec/owner != [&job.work.nayutar, job.Name]` である**他主体所有または未所有の `unit`（foreign unit）**が 1 件でも存在する場合、その名前を上書き・奪取しようとせずスキップし、非終端条件 **`status/condition/UnitNameCollision = {state: .true, reason: "ForeignUnitNameCollision"}`** を記録する（該当なしなら `state = .false, reason = "NoCollision"`）。古いキャッシュにより他主体 `unit` と衝突して `ActionApply(CreateOnly: true)` が `ErrExists` になった場合も、同一連番を無限再試行せず、次回スナップショットで当該 foreign unit を観測して `maxExistingSeq` を進め、その名前をスキップする。
     - **63 バイト上限のための `seq` 上限（`seqCap = 9999`）**：すべての有効な `job` 名（`max-length = 57`）で `<job>-j<seq>` が `57 + 2 + 4 = 63` バイト以下に収まるよう、採番上限を **`seq <= 9999`** に固定する。次候補 `nextSeq = maxExistingSeq + 1` が `seqCap` を超える場合（`nextSeq > 9999`）、不正な 64 バイト以上の名前を発行したり無限ループに陥ったりせず、fail-closed に終端失敗 `Failed = {state: .true, reason: "SeqCapExceeded"}` へ遷移する。
   - **依存起動ゲート（`job/spec/dependsOn`）**：`spec/dependsOn` が非空かつ `len(owned) == 0` のとき、決定 2.4 と同一の循環検出・依存充足判定を行う。循環検出時は `status/condition/DependencyCycle = {state: .true, reason: "DependencyCycleDetected"}`、未充足時は `DependenciesSatisfied = {state: .false, reason: "WaitingForDependencies"}` を記録し、子 `unit` を 1 件も作成せず `startTimeMs` も未設定のまま待機する。ゲート通過後に `startTimeMs` を初回記録する。
   - **終端判定とラッチ**：
     - すでに `job.Status.Condition[Completed].State == .true` または `Failed.State == .true` が保存されている場合、新たな子 `unit` は一切作成しない。残存する `active` な所有子 `unit` があれば名前昇順に `ActionDelete` を発行する。
     - `succeeded >= job.Spec.Completions` → 終端 `Completed = {state: .true, reason: "CompletionsReached"}`・`Failed = {state: .false, reason: "CompletionsReached"}`・`completionTimeMs = NowUnixMs` を書く（2 段目として余剰 `active` 子 `unit` を削除）。
     - `failedAttempts > job.Spec.BackoffLimit` → 終端 `Failed = {state: .true, reason: "BackoffLimitExceeded"}`・`Completed = {state: .false, reason: "BackoffLimitExceeded"}`・`completionTimeMs = NowUnixMs` を書く（残存 `active` 子 `unit` を削除）。
     - `activeDeadlineSeconds != nil` かつ `startTimeMs` 設定済みかつ `NowUnixMs - startTimeMs >= activeDeadlineSeconds * 1000` → 終端 `Failed = {state: .true, reason: "DeadlineExceeded"}`・`Completed = {state: .false, reason: "DeadlineExceeded"}`・`completionTimeMs = NowUnixMs` を書く（残存 `active` 子 `unit` を削除）。
     - 非終端かつ `toCreate > 0`（後述）であり、`maxExistingSeq + 1 > 9999`（採番可能連番が残っていない）→ 終端 `Failed = {state: .true, reason: "SeqCapExceeded"}`・`Completed = {state: .false, reason: "SeqCapExceeded"}`・`completionTimeMs = NowUnixMs` を書く（残存 `active` 子 `unit` を削除）。
   - **非終端時の子 `unit` 作成**：
     - `remaining = completions - succeeded`、`desiredActive = min(parallelism, remaining)`、`toCreate = max(0, desiredActive - active)` とする。
     - `nextSeq = maxExistingSeq + 1` から `endSeq = min(maxExistingSeq + toCreate, 9999)` までの **`seq = nextSeq .. endSeq`** について **`ActionApply`（`CreateOnly: true`, [[0052]] D3）** で `<job>-j<seq>` を作成する（`maxExistingSeq + toCreate > 9999` の場合は `9999` まで作成後の次回調停で `nextSeq > 9999` となり `SeqCapExceeded` で終端する）。非終端中は完了済み・失敗済みの所有子 `unit` を自動削除せず、万一外部削除があっても単調台帳 `unitFailures` と全既存名走査により失敗予算の巻き戻しと名前衝突の双方を防ぐ。
     - 古いキャッシュが作成済みの子 `unit` を見落として同一 `seq` を再作成しようとしても、`CreateOnly: true` により `ErrExists` でストア無変更の失敗に終わるため、過剰作成や [[0054]] の単調性違反は起こらない。
2. **ESR rank（`JobSpecRank`、新規追加）**：
   - `ReconcileJob` は既存の `active` 子 `unit` へ `ApplyExact` を発行せず、子 `unit` の新規作成（`ActionApply(CreateOnly: true)`）と終端時の残存 `active` 子 `unit` 削除（`ActionDelete`）のみを行う。したがって `JobSpecRank ∈ ℕ` は子 `unit` に対する自然数カウントとして定義する（`WorkloadSpecRank` は引き続き [[0107]] の自然数ランク `k` を用いる）：
     - 終端状態（`Completed` または `Failed`、および `SeqCapExceeded`）では `JobSpecRank = surplusActive`（残存 `active` 所有子 `unit` の `ActionDelete` コミットごとに 1 減少し `0` に収束）。
     - `len(owned) == 0` かつゲート閉鎖中（未充足または循環検出）、または非終端・ゲート開放中かつ `nextSeq > 9999`（spec 操作 0 件で終端 `Failed(SeqCapExceeded)` へ status 遷移）では `JobSpecRank = 0`。
     - それ以外（非終端・ゲート開放中かつ `nextSeq <= 9999`）では `JobSpecRank = creatable = min(toCreate, 9999 - maxExistingSeq)`。子 `unit` の終端結果・単調失敗台帳（`succeeded`/`failedAttempts` は非減少）・他主体 `unit` 集合・依存充足状態・および `job.Spec` が安定した回復フェーズにおいて、コミットされた `ActionApply(CreateOnly)` または終端 `ActionDelete` 1 回ごとに `JobSpecRank` が厳密に 1 減少する。
3. **保護 Lean ファイルへの変更範囲と適用責任（[[0042]]・`spec/AGENTS.md`）**：
   - **保護ファイルの変更はすべてユーザー（リポジトリ所有者）がリポジトリ外パッチとして先行適用する。エージェントは保護 Lean ファイルおよび `spec/comparator.json` を一切編集しない。** 対応する Go 実装および DRT 変更は、ユーザーによる保護パッチ適用後に進める。
   - 本 ADR が触れる各 `spec/Nayutar/Statements/*.lean` の既存保護定理数（`grep -n "^theorem"` による実測）と、定義変更により意味が変わる保護定理の正確な一覧は次のとおりとする：
     1. **`spec/Nayutar/Node.lean`・`spec/Nayutar/Statements/Node.lean`（[[0117]] 決定 10.5 が所有する単一統合ユーザーパッチを参照）**：
        - 本 ADR が `core/node/lifecycle` へ追加する `PhaseInitializing`・`RunInitContainers`・サイドカー・`StartProbes` / `StopProbes`・`probeLivenessFailed`・`PhaseBackoff` 全サンドボックス LIFO 解放、および新規保護定理 2 件（`init_containers_complete_before_apps`・`liveness_failure_triggers_restart_policy`）は、[[0117]]・[[0118]]・本 ADR の 1 回の統合ユーザーパッチとして適用する。
        - 変更対象となる `spec/Nayutar/Node.lean` 定義の和集合および意味が変化する既存保護定理 14 件（`backoff_bounded_and_monotone` のみ不変）の正本一覧は [[0117]] 決定 10.5 に従う。
     2. **`spec/Nayutar/Esr.lean`・`spec/Nayutar/Statements/Esr.lean`（既存保護定理 19 件のうち 14 件の意味が変化）**：
        - 変更される保護モデル定義（`spec/Nayutar/Esr.lean`、ユーザー適用パッチ対象）：
          - 既存スコープ定義：`WritePerm`（`OwnerKindFilter`）・`inScope`・`scopesDisjoint`・`workloadControllerScope`（`spec/initContainers` および `job` 読み取り追加）・`nodeUnitStatusScope`（`status/initContainers` 追加）。**なお `nodeUnitStatusScope` は `spec/Nayutar/Statements/Esr.lean` のどの既存保護定理からも参照されておらず、`spec/Nayutar/Proofs/` と `spec/Nayutar/Drt/` のみが使用する。**
          - 既存準備完了集計・フレーム関係定義（§2.1.5 と同期）：`wlReadyCount`（`spec/Nayutar/Esr.lean:1107-1113`、`existing.status.phase == .running` に加えて `assocLast "Ready" existing.status.conditions` が `some c` かつ `c.state == "true"` であることを要求；`core/controller/workload.go:109-111` の `readyUnits` および `core/controller/rank.go:361-363` の `WorkloadStatusBad` と同時に変更）および `unitWorkloadSame`（`spec/Nayutar/Esr.lean:1841-1846`、`spec/Nayutar/Proofs/Esr/Base.lean:1227` の `unitsWorkloadSame_wlReadyCount` と `workloadPreserved_workloadRank` を維持するため `assocLast "Ready" u1.status.conditions = assocLast "Ready" u2.status.conditions` を追加；`applyPlacementAction` は `"Scheduled"`・`"Evicted"` のみを更新するため `placementGuaranteeStep` は引き続き成立する）。
          - `job`・`dependsOn`・`Ready` の 3 層拡張は既存の 2 層 `ClusterState` / `Next` / `Spec` の型定義を変更せず、独立した新規定義（`JobSpec`・`JobItem`・`jobControllerScope`・`reconcileJob`・`jobSpecRank`・`jobMatched`・`JobGuarantee`・`JobRely`・`gatedWorkloadSpecRank`・3 層 `ThreeLayerState` / `ThreeLayerNext` / `ThreeLayerSpec`）として追加する。
        - `wlReadyCount` からの推移的依存経路：
          - `wlReadyCount` → `wlDesiredStatus` → `wlStatusActs` → `reconcileWorkload`（→ `wlStartStep` / `wlReadUnitsStep` → `wlReadStep` → `wlOwnStep` → `Next` / `OpenWorkloadNext` → `Spec` / `SpecWF` / `OpenWorkloadSpec` / `OpenWorkloadSpecWF`、および `wlReadUnitsStep` → `hasCrossControllerStaleCacheCASRetry`）。
          - `wlStatusActs` → `workloadStatusSettled` → `wlStatusBad` → `workloadRank` → `workloadMatched`（→ `workloadGuaranteeStep` → `WorkloadGuarantee`、および `placementRelyStep` → `PlacementRely`）。
          - `unitWorkloadSame` → `UnitsWorkloadSame` → `workloadPreserved`（→ `placementGuaranteeStep` → `PlacementGuarantee`、および `workloadRelyStep` → `WorkloadRely`）。
        - 意味が変化する既存保護定理（全 19 件中 14 件；`wlReadyCount` 推移影響 13 件［うちスコープ重複 4 件・`unitWorkloadSame` 重複 4 件］＋スコープのみ 1 件）：
          1. `workload_guarantee`（L36：スコープ＋`wlReadyCount`）
          2. `workload_core_esr`（L42：`wlReadyCount`＋`unitWorkloadSame`）
          3. `placement_guarantee`（L49：スコープ＋`wlReadyCount`＋`unitWorkloadSame`）
          4. `placement_core_esr`（L55：`wlReadyCount`）
          5. `two_layer_composed_core_esr`（L65：スコープ＋`wlReadyCount`＋`unitWorkloadSame`）
          6. `spec_is_realizable`（L80：`wlReadyCount`）
          7. `spec_iff_specWF`（L98：`wlReadyCount`）
          8. `open_workload_spec_iff`（L102：`wlReadyCount`）
          9. `spec_machine_closed`（L110：`wlReadyCount`）
          10. `open_workload_spec_machine_closed`（L117：`wlReadyCount`＋`unitWorkloadSame`）
          11. `open_placement_spec_machine_closed`（L128：`wlReadyCount`）
          12. `esr_spec_witness`（L139：`wlReadyCount`）
          13. `reconcile_workload_in_scope`（L153：スコープ＋`wlReadyCount`）
          14. `reconcile_placement_in_scope`（L161：スコープのみ、`wlReadyCount` は無関係）
          （残る 5 件：`temporal_wf1`・`temporal_leadsTo_nat_rank`・`temporal_core_composition`・`temporal_machine_closure`・`open_placement_spec_iff` は不変であり、`nodeUnitStatusScope` の変更による影響対象も 0 件である。）
        - ユーザー追加予定の新規保護定理（5 件）：`reconcile_job_in_scope`・`job_guarantee`・`job_core_esr`・`three_layer_composed_core_esr`・`dag_workload_dependson_esr`。
        - **DRT 帰結**：ユーザーが上記 `spec/Nayutar/Esr.lean`（`wlReadyCount`・`unitWorkloadSame`・スコープ変更）・`spec/Nayutar/Statements/Esr.lean`・`spec/comparator.json` へのリポジトリ外パッチを適用し、対応する Go 変更（`core/controller/workload.go:109-111`・`core/controller/rank.go:361-363`）と `spec/Nayutar/Proofs/Esr/` の証明更新を行った後、**`go test -tags drt ./core/drt/...` の `esr` スイート（`reconcile_workload`・`workload_rank`・`projected_workload_matched`）を実行して Go 実装と Lean モデルの一致を検証することが必須**である。
     3. **`spec/Nayutar/Statements/K8sMap.lean`（全 5 保護定理、全 5 件の意味が変化）**：
        - 変更される保護モデル定義（`spec/Nayutar/K8sMap.lean`）：`ResourceKind`・`ContainerSpecIR`・`UnitTemplateIR`・`WorkloadSpecIR`・`UnitStatusIR`・`decodeKRM`・`encodeKRM`・`toKRM`・`fromKRM`・`complete`・`krmNormalize`。
        - 意味が変化する既存保護定理（5 件すべて；特に `k8smap_tenant_no_leak` L60 は `o.keys = ["spec", "owner"]` の `t.qkind` 制約へ `"job.work.nayutar"` を含める場合は明示更新対象）：
          1. `k8smap_roundtrip_canonical`
          2. `k8smap_fromKRM_well_formed`
          3. `k8smap_fromKRM_accounts_for_every_leaf`
          4. `k8smap_tenant_no_leak`
          5. `k8smap_deterministic`
     4. **`spec/comparator.json`**：上記新規保護定理の登録（ユーザー適用）。
   - **エージェント作成可能ファイル**：
     - `spec/Nayutar/Proofs/Esr.lean`・`spec/Nayutar/Proofs/Esr/`・`spec/Nayutar/Proofs/Node.lean`・`spec/Nayutar/Proofs/K8sMap.lean` への証明実装。
     - `core/drt/` の `esr`・`node`・`k8smap` DRT スイートへの照合追加。
     - `core/sim/clustersim/` における回復フェーズの `JobSpecRank` 実行時監視（[[0066]]）と 3 コントローラ結合故障試験。

#### 2.4 `workload`・`job` の `dependsOn` 起動ゲート・コントローラ側循環検出・後退時挙動・ESR / 0054 への影響

1. **コントローラ側での循環依存検出（テナント専用キーファミリーなし）**：
   - `dependsOn` の循環検査のためにテナント配下へ専用キーファミリー（依存グラフ版キー等）を一切新設せず、`lk-gate` の受理 `Txn` にテナント横断ロックを持ち込まない。依存先が未作成の時点での宣言および任意の適用順を許可する（不在対象は未充足 `DependencyNotFound` として待機する）。
   - **`controller:workload`（`ReconcileWorkload`）および `controller:job`（`ReconcileJob`）が、同一テナント内の全 `work.nayutar/workload` と `work.nayutar/job` の `spec/dependsOn` から有向グラフを構築し、対象オブジェクトから到達可能な循環（`workload ↔ workload`・`job ↔ job`・`workload ↔ job` のすべて）を決定論的 DFS で検出する。**
   - 循環が検出された場合、当該オブジェクトが未起動（`len(owned) == 0`）であればゲートを閉じたまま子 `unit` 作成 `ActionApply` を一切発行せず、`status/condition/DependencyCycle = {state: .true, reason: "DependencyCycleDetected"}` および `status/condition/DependenciesSatisfied = {state: .false, reason: "DependencyCycle"}`（`workload` では加えて `Ready = .false`・`Progressing = .false`）を記録する。利用者が `dependsOn` を更新して循環を解消した時点で `DependencyCycle = .false` へ戻り、通常の依存充足判定へ進む。
   - 単一文書内の明らかな自己参照（`kind == selfKind && name == meta/name`）だけは追加のストア読み取りを要しないため、引き続き `ValidateWorkloadSpec` / `ValidateJobSpec` で即時拒否してよい。
2. **起動時ゲーティング**：
   - `ReconcileWorkload` と `ReconcileJob` のスナップショットに同一テナント内の依存対象状態と依存グラフを含める。
   - `spec/dependsOn` が非空かつ**既存所有 `unit` 数が 0（`len(owned) == 0`）**のとき、循環検出またはいずれか 1 件以上の条件未充足（`workload` の `status/condition/Ready.state != .true`、または `job` の `status/condition/Completed.state != .true`、あるいは対象不在）があれば、子 `unit` の作成 `ActionApply` を一切発行せず、`status/condition/DependenciesSatisfied = {state: .false, reason: "WaitingForDependencies"}`（循環時は `reason: "DependencyCycle"`）を記録する（`workload` では `Ready = .false`・`Progressing = .true`［循環時は `.false`］も記録）。
   - 循環がなく全依存条件が充足された時点でゲートが開き、通常の子 `unit` 作成・収束へ進む（`condition/DependenciesSatisfied = {state: .true, reason: "AllDependenciesMet"}`・`condition/DependencyCycle = {state: .false, reason: "NoCycle"}`）。
3. **起動後に依存先が後退した場合の挙動（Start-Only ゲート）**：
   - **決定**：一度ゲートが開いて所有 `unit` が 1 つ以上存在している状態（`len(owned) > 0`）になった後に、依存先 `workload` の `Ready` が `.true` → `.false` へ後退（あるいは後から循環辺が書き込まれ）しても、**稼働中の子 `unit` の削除・スケールダウン・テンプレート収束停止は行わない**。観測用条件 `status/condition/DependenciesDegraded = {state: .true, reason: "DependencyRegressed"}`（循環追加時は `DependencyCycle = .true`）を記録するにとどめる。オペレータが明示的に `workload` を `replicas = 0` へスケールダウンして `len(owned) == 0` になった場合のみ、次回スケールアップ時にゲートが再武装される。
   - **正当化**：
     1. 運用安全性：上流データベースの一時的な readiness プローブ失敗やローリング更新で下流の全サービス `unit` を強制削除すると、単一障害がクラスタ全体の連鎖停止（cascading teardown）と再起動ストームへ増幅される。接続再試行やサーキットブレーカはアプリケーション層が担うべき責務であり、オーケストレータが既存レプリカを破壊してはならない。
     2. [[0054]] の spec rank 単調性維持：他オブジェクトの揮発的な `status`（`Ready`）の後退で `ActionDelete` を発行すると、古いキャッシュ観測が既存 `unit` を削除して `WorkloadSpecRank` を増大させる反例が生じる。`len(owned) > 0` で `dependsOn` による破壊的削除を禁止することで、[[0054]] の単調性契約を厳密に保持できる。
4. **ESR 証明（[[0039]]・[[0055]]）と [[0054]] rank 引数への影響**：
   - `[[0054]]` への影響：`ReconcileWorkload` / `ReconcileJob` の「外から書かれる入力が現在と一致する」前提に、`len(owned) == 0` のときのゲート開放ビット `depsSatisfied`（非循環かつ全依存充足）を加える。`WorkloadSpecRank` は [[0107]] の自然数ランク `k`、`JobSpecRank` は決定 2.3.2 の自然数カウントを用い、上流が収束して `depsSatisfied == true` で安定した状態では、古いキャッシュが `depsSatisfied == false` を観測しても出力は spec 操作 0 件（ランク不変・非増加）であり、`depsSatisfied == true` を観測すれば `ReconcileWorkload` では計画コミット（`Apply(CreateOnly)`・`ApplyExact`・`Delete`）1 回ごとに `k` が 1 減少し、`ReconcileJob` ではコミットされた `Apply(CreateOnly)` または終端 `Delete` 1 回ごとに `JobSpecRank` が厳密に 1 減少する。`depsSatisfied == false`（未充足または循環）で安定した状態では、ゲート適用下の測度 `gatedWorkloadSpecRank` / `gatedJobSpecRank` が `0` で不変となる。
   - 合成 CORE / ESR 証明への影響：対象オブジェクトから到達可能な依存部分グラフが有限 DAG であるとき、多段の `workload`・`job` 群の ESR 収束は **DAG のトポロジカル深さ `depth(v)` に関する帰納法**で合成できる。基底（`depth = 0`：`dependsOn` 空の `job` および `workload`）は `job_core_esr` / `workload_core_esr` とノード実行の仮定から `Completed`/`Ready` へ収束し、帰納段（`depth = k + 1`）は深さ `≤ k` の全依存先の終端・準備完了状態を外部安定前提（`placement_core_esr` における `nodesStable ns` と同型）として受け取り、[[0053]] のキャッシュ同期弱公平性から `depsSatisfied = true` 観測→rank 降下→収束へ至る。循環に含まれるオブジェクトは `DependencyCycle = .true`・ゲート閉鎖（spec 操作 0 件）に安全に静止する。

#### 2.5 Kubernetes との比較および差分オラクル（`core/k8smap`・`core/k8sdiff`）

- **プローブ**：Kubernetes v1.37 の 3 種プローブ（`startupProbe`・`readinessProbe`・`livenessProbe`）、4 ハンドラ（`exec`・`httpGet`・`tcpSocket`・`grpc`）、および既定パラメータと一致させる。`core/k8smap` で双方向損失なし写像し、名前付きポート・非 IP リテラルの `httpGet.host`/`tcpSocket.host` ホスト名・プローブ個別 `terminationGracePeriodSeconds` は `ErrUnsupportedFeature`（`ModeStrict`）／`DroppedFields`（`ModeOracleProject`）とする（[[0047]]）。liveness 失敗時の再起動単位は、Kubernetes の単一コンテナ再起動ではなく [[0089]] のユニット全体 LIFO 再起動とする（差分オラクルでは単一コンテナ `unit` に対しては `EQUIV`、複数コンテナ時のピア再起動は `DIVERGE-SPEC`）。
- **init コンテナ**：Kubernetes v1.37 の `initContainers`（通常型および v1.33 以降 GA のネイティブサイドカー `restartPolicy: Always`）と意味を一致させ、`core/k8smap/codec_krm.go:576-584` の `initContainers` 拒否を解除して `orderedset` による双方向損失なし写像へ昇格させる（`status.initContainerStatuses` ↔ `status/initContainers` も同期）。
- **Job**：Kubernetes v1.37 `batch/v1` `Job` の基本契約（`completions`・`parallelism`・`backoffLimit`・`activeDeadlineSeconds`・`restart ∈ {.never, .onFailure}`・排他的終端条件 `Complete`↔`Completed` / `Failed`）に準拠する。Indexed 完了モード・`podFailurePolicy`・`ttlSecondsAfterFinished`・`suspend` は後続 ADR とし、`k8smap` 拡張時は fail-closed 拒否とする。
- **`workload/spec/dependsOn`・`job/spec/dependsOn` の `DIVERGE-SPEC` 分類（[[0041]]）**：Kubernetes `apps/v1` `ReplicaSet` / `Deployment` および `batch/v1` `Job` にはリソース間 `dependsOn` が存在せず、利用者は init コンテナ内の待機スクリプトや外部ツールに頼る必要がある。Nayutar は [[0001]] の宣言的オーケストレーション原則に基づき制御面で起動ゲートを原生提供するため、`core/k8smap` の `ToKRM` は非空 `dependsOn` を `ErrUnsupportedFeature` で拒否し、`core/k8sdiff`（[[0041]]）では `dependsOn` シナリオを **`DIVERGE-SPEC`** として登録・検証する。

---

### 3. オラクルと検証コマンド

実装完了時にすべて緑であることを合格条件とする（`t.Skip` 禁止）：

1. **LKAL スキーマ・境界・純粋単体試験**：
   - `lkal schema check`（`unit`・`workload`・`job`・`node` スキーマ）および `core/work` の `job` `meta/name` 57B 式連動試験（`<job>-j<seq>`、`seqCap = 9999`）・プローブ（IP リテラル限定 `host` 検証を含む）／init／`dependsOn` 検証試験・`ValidateWorkloadSpec` / `ValidateJobSpec` 自己参照／重複拒否試験。
   - `core/node/lifecycle`・`core/node/probe`（新規追加）・`core/node/nodesim` の `testing/synctest` 決定論試験（startup→readiness→liveness 順序、liveness 失敗→LIFO 再起動、`initContainers` 直列完了・サイドカー先行起動と本系完了後の逆順停止）。
   - `core/controller` の `ReconcileJob`（`dependsOn`・全既存 `unit` 名走査による `<job>-j<seq>` 採番・他主体 `unit` 衝突スキップと `UnitNameCollision` 条件［無限再試行しないこと］・`seqCap = 9999` 超過時の `Failed(SeqCapExceeded)`・`status/unitFailures` 単調失敗台帳が外部削除後も巻き戻らないこと・`backoffLimit` コンテナ再起動合算・`Completed`/`Failed` 条件と `status/phase` 不在）・`ReconcileWorkload(dependsOn)`・コントローラ側循環検出（`DependencyCycle` 条件とゲート閉鎖）・`JobSpecRank` 単調性性質試験・`ScopesDisjoint` 3 コントローラ＋ノード書込器試験。
   - `core/k8smap` のプローブ・`initContainers` 双方向往復試験および `dependsOn` / 非 IP プローブ `host` の `ErrUnsupportedFeature` 試験。
2. **Lean 4・DRT・`clustersim` オラクル**：
   - ユーザーによる `spec/Nayutar/{Node,Esr,K8sMap}.lean`（`Esr.lean` の `wlReadyCount`・`unitWorkloadSame`・スコープ変更を含む）・`spec/Nayutar/Statements/{Node,Esr,K8sMap}.lean`・`spec/comparator.json` のリポジトリ外パッチ適用および Go 側同期変更（`core/controller/workload.go:109-111`・`core/controller/rank.go:361-363` ほか）の後、`(cd spec && lake build)`・`check-protected-theorems`・`(cd spec && lake comparator)`・`go test -tags drt ./core/drt/...`（`node`・`esr`［`reconcile_workload`・`workload_rank`・`projected_workload_matched` を含む］・`k8smap` スイート）を実行して一致を検証する。
   - `core/sim/clustersim/` による `JobSpecRank`・`gatedWorkloadSpecRank` 実行時監視と DAG 多段起動シナリオ（`workload(db) → job(db-migrate) → workload(api)`）および循環依存安全静止シナリオ。
3. **実機 containerd・3 メンバー etcd・K8s 差分オラクル**：
   - `go test -tags etcd ./core/resource/... ./core/controller/...`（`job` コントローラ・`dependsOn` ゲートの実 etcd 結合試験）。
   - `go test -tags containerd ./core/node/...`（実 `runc` 上の netns 固定 `DialContext` 経由 `httpGet`/`tcpSocket`/`grpc` および `exec` プローブ、init・サイドカーライフサイクル、ならびに **SSRF 防止否定オラクル**：ホスト `netns` の `127.0.0.1:<port>` およびホスト非ループバック IP にのみリスナを立て、ユニット `netns` には同ポートのリスナがない状態で `httpGet`・`tcpSocket`・`grpc` の全プローブがホスト側リスナへ一切到達できず失敗し、ホスト側リスナの受理数が 0 件であることを機械検証する）。
   - `core/k8sdiff`（[[0041]]）：プローブ・init コンテナ・Job の `EQUIV` シナリオ、および `dependsOn` の `DIVERGE-SPEC` シナリオ。

```sh
test -z "$(gofmt -l .)" && go vet ./... && go test ./...
go test -tags etcd ./core/resource/... ./core/controller/...
go test -tags drt ./core/drt/...
(cd spec && lake build) && (cd spec && lake comparator)
```

## 根拠（調査結果・出典）

1. **内部不変条件**：
   - 厳密な LIFO 資源解放と「失敗だけ運命共有」：[[0089]]・`core/node/lifecycle/lifecycle.go`・`spec/Nayutar/Statements/Node.lean`（`stopped_has_no_leaks`・`restart_policy_sound` ほか全 15 保護定理）。liveness 失敗をユニット全体 LIFO 再起動とし、通常 init コンテナを完了時に解放、サイドカー init コンテナをアプリ停止後に逆順解放することで、資源リークゼロ不変条件を維持できる。
   - ノードステータス所有権分離：[[0098]]・`core/work/nodestatus.go`・`core/controller/scope.go`（`NodeUnitStatusScope` と `UnitPlacementControllerScope` の非重複）。
   - spec rank 単調性と弱公平 ESR 合成：[[0052]]（`CreateOnly: true`）・[[0053]]（閉じたリビジョンキャッシュ）・[[0054]]（単調性）・[[0055]]（弱公平段連鎖）。`job` の `status/unitFailures` 単調失敗台帳、全既存 `unit` 名走査による `maxExistingSeq + 1`（`seqCap = 9999`）採番と他主体衝突スキップ（`UnitNameCollision`）、および `dependsOn` の start-only ゲート＋コントローラ側循環検出は、これらすべての前提を壊さずかつ `/sys` やテナント配下に余分なキーファミリーを増やさずに拡張するための設計である。
   - 名前長上限の式連動：[[0071]]・[[0088]]（63B ノード `unit` ID 上限から `-j` 2B と 4 桁添字 `0..9999` を差し引く `63 - 2 - 4 = 57` バイト規約）。
   - netns 固定 `DialContext`（ロック済み OS スレッド内ソケット生成＋`net.FileConn`）と IP 専用 `host`：`guard_input`・`guard_forward`（[[0034]]）にホスト発トラフィック特例を足さず、`127.0.0.1` リスナを含めてユニット視点の到達性を検証しつつ、Go ランタイムのゴルーチン移送および pure-Go リゾルバに起因するホスト `netns` への SSRF を構造的に遮断する。
2. **一次情報（Kubernetes v1.37 参照基準・gRPC 仕様）**：
   - Kubernetes Probes（`startupProbe` / `readinessProbe` / `livenessProbe`、`exec` / `httpGet` / `tcpSocket` / `grpc`、既定値 `initialDelaySeconds=0`・`periodSeconds=10`・`timeoutSeconds=1`・`successThreshold=1`・`failureThreshold=3`）：https://kubernetes.io/docs/tasks/configure-pod-container/configure-liveness-readiness-startup-probes/
   - Kubernetes Init Containers（順次完了・失敗時再起動・プローブ不可）：https://kubernetes.io/docs/concepts/workloads/pods/init-containers/
   - Kubernetes Sidecar Containers（`initContainers[].restartPolicy: Always`、v1.33+ GA、起動順序・プローブ対応・逆順終了・Job 完了非阻害）：https://kubernetes.io/docs/concepts/workloads/pods/sidecar-containers/
   - Kubernetes Jobs（`batch/v1`、`completions`・`parallelism`・`backoffLimit=6`・`activeDeadlineSeconds`・排他的 `Complete`/`Failed` 条件）：https://kubernetes.io/docs/concepts/workloads/controllers/job/
   - gRPC Health Checking Protocol（`grpc.health.v1.Health/Check`）：https://github.com/grpc/grpc/blob/master/doc/health-checking.spec.md

## 検討した代替案

1. **liveness 失敗時に単一コンテナだけを `netns` 維持のままインプレース再起動する案**：
   - 不採用理由：[[0089]] は複数対等コンテナ間での「失敗だけ運命共有」と厳密な LIFO 解放を `spec/Nayutar/Statements/Node.lean` の保護定理群（全 15 件のうち [[0117]] 決定 10.5 の統合パッチで影響を受ける 14 件）の前提としている。単一コンテナ再起動を許すと、他ピアコンテナが古い状態や壊れたソケットを抱えたまま残存する部分障害状態が生じ、また `delete_container_requires_task_stopped` の全コンテナ停止前提と矛盾する。
2. **`dependsOn` で起動後に依存先が後退したとき、従属 `workload` の稼働中 `unit` を自動削除（スケールダウン）する案**：
   - 不採用理由：上流の一過性 readiness 低下で下流サービス全体を強制停止する連鎖障害を引き起こすうえ、他オブジェクトの揮発的 `status` によって `ActionDelete` が誘発されるため [[0054]] の spec rank 単調性が破綻する。起動ゲートと実行時障害耐性を分離する start-only ゲートが設計上正しい。
3. **`dependsOn` を `workload`・`job` に持たせず、Kubernetes 同様にポーリング用 init コンテナだけで賄う案**：
   - 不採用理由：起動順序という制御面の宣言的事実がコンテナイメージ内のシェルスクリプトやネットワークポーリングへ隠蔽され、循環依存の宣言的検出（`DependencyCycle`）・スケジューラへの未起動ユニット抑止（無駄な配置・イメージ取得の回避）・制御面での統一的な状態可視化（`DependenciesSatisfied`）が失われる。
4. **`job` コントローラで失敗済み・完了済み子 `unit` を即座に削除する案、または生存中 `unit` のみから失敗回数を毎回再計算する案**：
   - 不採用理由：子 `unit` を即座に削除すると `status` 更新前のクラッシュや古い watch キャッシュの下で実行事実が失われ過剰実行が起きる。逆に生存中 `unit` のみから失敗回数を再計算すると、外部から失敗済み子 `unit` が削除された際に失敗回数が減少して `backoffLimit` を無限に突破できてしまう。非終端中の所有子 `unit` を保持しつつ、失敗回数を `job/status/unitFailures` 単調台帳に永続化し、連番を全既存 `unit` 名に対する `maxExistingSeq + 1`（`seqCap = 9999`）＋`CreateOnly` とする設計だけが、重複・過剰実行・外部削除による失敗予算巻き戻し・他主体名前衝突による無限再試行のすべてを原理的に防げる。
5. **`dependsOn` の循環検査を `lk-gate` 受理時の全件走査とテナント専用依存版キー（`/t/<tenant>/sys/...`）の直列化 `Txn` で行う案**：
   - 不採用理由：テナント配下へ新たな内部キーファミリーを持ち込む必要が生じ、`lk-gate` の単一オブジェクト書き込み経路にテナント全 `workload`・`job` 走査と直列化競合を注入する。循環依存はコントローラ側（`lk-reconciler`）で決定論的 DFS により検出し、`DependencyCycle` 条件を掲げて起動ゲートを閉じたまま安全に静止させる方が、キー空間・`lk-gate` 書き込み経路を簡潔に保てる。
6. **プローブ実行で単純に `setns` した直後に標準 `net/http` / gRPC / pure-Go リゾルバで接続する案、またはプローブ `host` に任意の DNS ホスト名を許す案**：
   - 不採用理由：Go の `net/http`・gRPC・pure-Go リゾルバは新規ゴルーチンで接続や名前解決を行うため、呼び出し元の OS スレッドに施した `setns` を引き継がずホスト `netns` 上でソケットを開いてしまい、ホスト `127.0.0.1` 等の内部サービスへの SSRF 脆弱性となる。ロック済み OS スレッドのユニット `netns` 内で生成したソケットを `net.FileConn` で包む共通 `DialContext` を `httpGet`・`tcpSocket`・`grpc` のすべてに適用し、`host` を IP リテラル専用に限定することで SSRF とホスト DNS 漏洩を同時に排除できる。

## 影響とトレードオフ

- **得るもの**：
  - `lk-node` 決定論時計上での netns 固定 `DialContext`（SSRF 防止・IP 専用 `host`）による 4 種プローブと `Ready` 条件の正確な伝播（[[0115]] のサービス疎通やローリング運用の基盤）。
  - 通常 init コンテナとネイティブサイドカーの双方を厳密な LIFO・資源リークゼロのまま統合。
  - `work.nayutar/job` による宣言的バッチ実行（`dependsOn`・全既存名走査 `<job>-j<seq>` と `seqCap = 9999`・他主体衝突スキップ `UnitNameCollision`・単調台帳 `status/unitFailures` による再起動合算 `backoffLimit`・`Completed`/`Failed` 条件）と、ESR rank・3 層 CORE 合成可能なコントローラ契約。
  - テナント専用キーファミリーを増やさないコントローラ側循環検出（`DependencyCycle`）と、連鎖停止しない start-only `dependsOn` 起動ゲート。
- **失うもの・引き受けるリスク**：
  - liveness 失敗時に複数コンテナ `unit` 全体が再起動されるため、単一コンテナの軽量再起動より復旧時間が長くなる場合がある。
  - `job` が非終端中に全試行の子 `unit` を保持するため、`completions + backoffLimit` の上限（合計最大 1100 件）に応じたキー空間・一覧コストを負う（終端後の手動削除または将来の TTL GC により回収する）。
  - 複数オブジェクトに跨る `dependsOn` 循環は `lk apply` 時点の同期 HTTP 422 ではなく、`lk-reconciler` による非同期の `status/condition/DependencyCycle = .true` とゲート閉鎖として報告される（単一文書の自己参照は引き続き受理時に即時拒否する）。
  - `spec/Nayutar/{Node,Esr,K8sMap}.lean` および `Statements/` の保護ファイル更新はユーザーによるリポジトリ外パッチ先行適用が必須となる。
- **検証ゲート**：G1 に向けて本 ADR のスキーマ・`core/node`・`core/controller`・`core/k8smap`・Lean/DRT/`clustersim` および [[0122]] の E2E オラクルで検証する。

## 関連ADR

- 前提（`depends-on`）：[[0001]]（動かさない前提・namespace 不採用）、[[0027]]（LKAL 種別スキーマ・封筒条件）、[[0032]]（`core/sim.Clock` 決定論シミュレーション境界）、[[0034]]（`guard_input`・`guard_forward` とホスト発トラフィック境界）、[[0037]]（`workload`/`unit` 最小スキーマ）、[[0039]]（Lean 4 時相核と ESR/CORE）、[[0040]]・[[0047]]（KRM ↔ LKAL パス写像）、[[0041]]（K8s 差分オラクル `EQUIV`/`DIVERGE-SPEC`）、[[0042]]（保護 Lean モデルの推移的閉包）、[[0051]]（コントローラ SDK・`InScope`）、[[0052]]（`CreateOnly` と結果不明）、[[0053]]（閉じたリビジョンキャッシュ）、[[0054]]（spec rank 単調性）、[[0055]]（弱公平段連鎖収束）、[[0066]]（`clustersim` 実行時 rank 監視）、[[0071]]・[[0088]]（作成時 `meta/name` 上限式）、[[0089]]（対等コンテナ・LIFO サンドボックス）、[[0094]]（`ApplyExact`）、[[0095]]（LKAL 0.3）、[[0098]]（`lk-node` 配置フェンス付き `PatchStatus`）、[[0101]]（`WithSpecValidator`）、[[0102]]（既定値補完不変条件）、[[0107]]（`PlanApplyExactDocument` に基づく自然数の意味論的収束ランク `k` と配置退役；`WorkloadSpecRank` が使用）、[[0109]]（`lk-gate`・`lk-reconciler`・`lk-scheduler`・`lk-live` 分割と `/sys` ファミリー一覧）、[[0110]]（`reconciler`・`scheduler` リーダ役割と term フェンス）、[[0112]]（SPIFFE mTLS・Cedar 認可表・`controller:job` 認可規則・`OwnerKindFilter` の同一 `Txn` CAS 検証）、[[0114]]（`lk-node` デーモンによるプローブ駆動・`status/ips`・`imagePullSecrets`・ログ取得）、[[0115]]（`template/labels` 伝播契約および `status/condition/Ready` を消費する Service・DNS）、[[0117]]（`spec/volumes`・`volumeMounts`・統合 `Node.lean` ユーザーパッチの所有者）、[[0120]]（コンテナのセキュリティコンテキスト・資源制限および本バッチの `unit`/`workload`/`node` スキーマ版上げ所有）、[[0121]]（`lk-scheduler` と `template/placementGroup` 参照欄）、[[0123]]（プローブのバリアント切替で `.defaulted` 葉剥がし後に残留する非活性未所有空レコードの除去）。
- 関連・連携する兄弟 ADR：[[0077]]（G1 以降のサンドボックス拡張方針）、[[0097]]（追跡 `DeleteTask` 再試行と `PhaseTeardownFailed`）、[[0106]]（[[0094]] の SDK 契約改訂）、[[0113]]（`lk logs` の既定 `-c` 動作）、[[0118]]（`envRefs`・`projectedMounts`・統合 `Node.lean` LIFO）、[[0122]]（E2E オラクル）。
