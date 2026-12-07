---
title: unit のサンドボックスをノードアダプタ抽象として実現し、対等な複数コンテナ・ノード側ランタイム許可リスト・ノード側 CDI 注入・cgroup v2 起動前検査を導入する
status: proposed
date: 2026-12-06
depends-on: ["0077", "0014", "0027", "0028", "0031", "0032", "0037", "0040", "0042", "0047", "0051", "0052", "0071", "0084", "0088"]
---

# 0089: unit のサンドボックスをノードアダプタ抽象として実現し、対等な複数コンテナ・ノード側ランタイム許可リスト・ノード側 CDI 注入・cgroup v2 起動前検査を導入する

## コンテキスト

[[0077]] は、[[0014]] の CRI 不採用と containerd 2.3 LTS 固定を維持したまま、`core/node` を複数コンテナ共有サンドボックス・`runtimeClass` による Shim v2 選択・CDI デバイス注入・cgroup v2 前提へ拡張する方針を定めた。また [[0031]] は単一 `runc` コンテナの純粋ライフサイクル核（`core/node/lifecycle`・Lean モデル `spec/Nayutar/Node.lean`）・Linux `netns`・CNI 連鎖・`cmd/lk-node` を実現し、[[0037]]・[[0071]]・[[0088]] は `work.nayutar/workload` と `work.nayutar/unit` のスキーマ、部分木所有権分離、および 59 バイト名上限を確立している。

本 ADR の策定に先立ち、現在 `go.mod:9` が固定している `github.com/containerd/containerd/v2 v2.3.7` の実装を精査したところ、[[0077]] 決定 1 の「containerd Go クライアントの `client.NewSandbox` を既定 `runc` 実行境界とする」記述は、CRI プラグインを使わない標準 `runc` 構成ではそのまま実装できないことが判明した。

- containerd の既定サンドボクサは `"shim"` であり（`github.com/containerd/containerd/v2@v2.3.7/defaults/defaults.go:36`）、`"shim"` コントローラは Shim に対して TTRPC の `CreateSandbox` を呼び出す（`plugins/sandbox/controller.go:154-168`）。
- しかし `containerd-shim-runc-v2` が `RegisterTTRPC` で登録するのは Task サービスのみであり、Sandbox サービスを実装していない（`cmd/containerd-shim-runc-v2/task/service.go:290-292`）。
- さらに公開クライアントの `client.NewSandbox` は `SandboxController(sandboxer).Create(ctx, newSandbox)` に `CreateOpt` を一切渡さないため、外部から `netns` パスを引き渡す手段がない（`client/sandbox.go:156`）。
- `runc` 向けに Sandbox 抽象を提供する `"podsandbox"` コントローラは `internal/cri` 配下に閉じており、CRI プラグインの有効化を前提とする（`internal/cri/config/config.go:69-71`、`internal/cri/server/podsandbox/`）。

同時に、現行の `work.nayutar/unit`（[[0037]]）は単一コンテナ前提の `spec/template` 構造を持っており、対等な複数コンテナの起動順・厳密な LIFO 解放・部分失敗ロールバック・コンテナ別終了コード報告・`runtimeClass` 選択をそのままでは表現できない。また、containerd のコンテナ ID 検証器は最大長 76 バイトかつ連続区切り文字禁止（`pkg/identifiers/validate.go:34-43`）を課すため、[[0071]] の 63 バイト `unit` 名と複数コンテナ名の導出規則を衝突なく収める必要がある。

本 ADR は、[[0077]] の決定 1〜4 をノード実行基盤・ワークロード種別スキーマ・コントローラ所有権スコープ・KRM パス写像・形式モデルとオラクルまで一貫して具体化する実現 ADR である。[[0077]] 決定 1 の `client.NewSandbox` 適用範囲については、上の一次コード事実に基づき明示的に読み下げて境界を確定する。NRI は [[0077]] 決定 5 のとおり本 ADR でも対象外とし、Linux User Namespaces・稼働中コンテナの in-place 資源更新・クラスタ側の構造化デバイス要求（[[0078]]）・ノード対応ランタイムの `/sys/nodes/*` への反映はいずれも後続の実現 ADR に送る。

## 決定

### 1. サンドボックスをノードアダプタ抽象として定義し、ADR 0077 決定 1 を明示的に読み下げる

- [[0077]] 決定 1 のうち、標準 `runc`（`io.containerd.runc.v2`）に対する `client.NewSandbox` の直接利用を明示的に読み下げる。
- `runc` における 1 `unit` のサンドボックスは、`lk-node` が作成・CNI 配線する Linux `netns` と、その `netns` に参加する対等なコンテナ群を `containerd` の Container / Task API（`NewContainer`・`NewTask`）で駆動する**ノードアダプタ水準の抽象**とする。
- `client.Client.NewSandbox` / `client.Sandbox` は、TTRPC Sandbox サービスを実際に実装する Shim v2 ランタイム（将来の Kata Containers や `runwasi` 等）向けに予約し、本 ADR では有効化しない。これら異種ランタイムの有効化は [[0077]] 決定 2 に従い、ランタイムごとの個別 ADR と実機 Linux 結合試験・否定試験を経て行う。
- NRI（Node Resource Interface）は [[0077]] 決定 5 のまま不採用を維持する。

### 2. `work.nayutar/unit` と `work.nayutar/workload` のスキーマを対等コンテナ集合 `containers` と `runtimeClass` へ刷新する（`0.2`）

現行実装の互換性を理由にモデルを妥協せず、`work.nayutar/unit` の `spec/template` を廃止し、主コンテナ／サイドカーの非対称性を持たない対等なコンテナ集合 `spec/containers` へ置き換える。あわせて埋め込み LKAL v0.3 スキーマの識別子と版を `0.2`（`0.2.0`）へ引き上げる。

1. **コンテナ単位とユニット単位のフィールド分離**
   - **コンテナ単位（`def "container-spec"`）**：
     - `order`（`.int`、`required = true`、`default` なし）：[[0011]]・[[0028]] の順序付きレコード集合の順序葉。
     - `image`（`.string`、`required = true`、`min-length = 1`）
     - `command`（`.list`、要素 `.string`）
     - `args`（`.list`、要素 `.string`）
     - `env`（`.map`、キー `min-length = 1`・`pattern = "[A-Za-z_][A-Za-z0-9_]*"`、値 `.string`）
     - `mounts`（`.map`、`unique-by = ["destination"]`、キー `min-length = 1`・`max-length = 63`・`pattern = "[A-Za-z0-9._-]+"`、値 `use = &def/mount`）
     - `workingDir`（`.string`、`min-length = 1`）
   - **ユニット単位**（1 サンドボックス＝1 ランタイム＝1 協調ライフサイクルであるためユニット側に属する）：
     - `runtimeClass`（`.string`、`default = "runc"`、`min-length = 1`、`max-length = 63`、`pattern = "[a-z0-9]([a-z0-9-]*[a-z0-9])?"`）
     - `restart`（`.enum`、`default = .onFailure`、`values = [.never, .onFailure, .always]`）
     - `stopGraceMs`（`.int`、`default = 10000`、`min = 0`、`max = 3600000`）
     - `backoffBaseMs`（`.int`、`default = 1000`、`min = 1`、`max = 3600000`）
     - `backoffMaxMs`（`.int`、`default = 300000`、`min = 1`、`max = 86400000`）
     - `backoffResetMs`（`.int`、`default = 60000`、`min = 0`、`max = 86400000`）

2. **`core/work/unit.schema.lkal`（`id = "nayutar:work.nayutar/unit/0.2"`、`version = "0.2.0"`）**
   - `root/spec`（閉じたレコード、`required = true`）：
     - `owner`（`.ref`、任意、`targets = [&workload.work.nayutar]`）
     - `containers`（`.map`、`required = true`、`min-entries = 1`、`max-entries = 32`、`unique-by = ["order"]`、キー `min-length = 1`・`max-length = 63`・`pattern = "[a-z0-9]([a-z0-9-]*[a-z0-9])?"`、値 `use = &def/container-spec`）
     - `runtimeClass`・`restart`・`stopGraceMs`・`backoffBaseMs`・`backoffMaxMs`・`backoffResetMs`（上の定義どおり）
     - `refs`（任意 `.map`、既存どおり `key` `1..253` `[A-Za-z0-9._-]+`、値 `type = .ref, targets = [&secret, &configmap]`）
     - `placement`（任意 `use = &def/placement`、既存どおり）
   - `root/status`（閉じたレコード、`default`・`.ref` 禁止）：
     - 既存の `phase`（`[.pending, .running, .succeeded, .failed, .stopped]`）・`assignedNode`・`restartCount`・`lastExitCode` を維持し、コンテナ別状態マップ `containers` を追加する。
     - `field "containers"`：任意 `.map`、キー `1..63` `[a-z0-9]([a-z0-9-]*[a-z0-9])?`、値 `use = &def/container-status`。
     - `def "container-status"`：`type = .record`、`field "state" { type = .enum, required = true, values = [.pending, .running, .exited] }`、`field "lastExitCode" { type = .int }`。

3. **`core/work/workload.schema.lkal`（`id = "nayutar:work.nayutar/workload/0.2"`、`version = "0.2.0"`）**
   - `root/meta` は [[0088]] の `open = true` かつ `name` の `max-length = 59` をそのまま維持する。
   - `root/spec`（閉じたレコード、`required = true`）：
     - `replicas`（`.int`、`required = true`、`min = 0`、`max = 1000`）
     - `template`（`required = true`、`use = &def/unit-template`）：子 `unit` へ転写するユニットテンプレート。`def "unit-template"` は `containers`（`unit` の `spec/containers` と同一制約）・`runtimeClass`・`restart`・`stopGraceMs`・`backoffBaseMs`・`backoffMaxMs`・`backoffResetMs` を持つ閉じたレコードとする。
     - `refs`（任意 `.map`、既存どおり `spec/refs` の位置を維持し、`unit/spec/refs` へ転写する）。
   - `root/status` は既存（`desiredUnits`・`currentUnits`・`readyUnits`）を維持する。

4. **コンテナ名文法と導出 ID・`netns` 名のバイト上限**
   - **コンテナ名**：小文字 RFC 1123 ラベル `[a-z0-9]([a-z0-9-]*[a-z0-9])?`、長さ `1..63` バイト、1 ユニットあたり `1..32` 個。Kubernetes v1.37 の `Pod.spec.containers[].name` 文法と一致し、かつ `ownership.ValidSeg` を満たす。
   - **ユニット ID と `netns` 名**：[[0071]]・[[0088]] の式 `63 - 1 - 3 = 59`（`workload` 名 59B → 子 `unit` 名最大 63B）を不変のまま維持する。`netns` 名および `CNI_CONTAINERID` は引き続き `unit.id`（1..63 バイト）をそのまま用いる（1 ユニット＝1 `netns`）。
   - **containerd コンテナ ID 導出関数 `node.ContainerID(unitID, containerName string) string`**：
     - containerd は `identifiers.Validate` でコンテナ ID に最大 76 バイトかつ `^[A-Za-z0-9]+(?:[._-](?:[A-Za-z0-9]+))*$`（連続区切り文字禁止）を強制する。`unitID`（最大 63B）と `containerName`（最大 63B）を単純連結すると 76B を超え、また `keyspace.ValidateName` が許す `--` を含む名前や `("a-b","c")` と `("a","b-c")` の境界衝突も起こりうる。
     - そこで決定論的関数 `node.ContainerID(unitID, containerName)` を定義する。`slug(s, maxLen)` を「非英数字の連続を単一の `-` へ畳み、先頭末尾の `-` を除き、最大 `maxLen` バイトに切り詰めて末尾の `-` を除いた文字列」とし、`h = hex(sha256(unitID + "\x00" + containerName))[:16]` とする。
     - 出力は `uSlug + "-" + cSlug + "-" + h`（いずれかの slug が空なら省略し、両方空なら `"c-" + h`）とする。ここで `uSlug = slug(unitID, 20)`、`cSlug = slug(containerName, 16)` とする。
     - 全長は最大 `20 + 1 + 16 + 1 + 16 = 54` バイト（≤ 76 バイト）、必ず英数字で始まり英数字で終わり連続区切り文字を含まず、`\x00` 区切り SHA-256 により任意の 63B×63B 組で衝突を排除する。単一コンテナ・複数コンテナの双方で同一の規則を使い、主／従の非対称を作らない。

### 3. 対等コンテナ間の起動順序・厳密 LIFO 解放・部分失敗ロールバック・1 コンテナ終了時の協調意味論

1. **順序表現として順序付きレコード集合（[[0011]]・[[0028]]）を採用する**
   - `spec/containers` は `unique-by = ["order"]` を持つ順序付きレコード集合とする。`core/resource.CompileKindSchema` が双方向スキーマ検査を強制し、消費側（`core/work.ToNodeUnit`・`core/node.DecodeConfig`・`core/k8smap`）は `orderedset.Entries`（`order` 狭義昇順：添字 `0 .. n-1`）で起動順序を、`orderedset.EntriesReverse`（`order` 狭義降順：`n-1 .. 0`）で解放順序を得る。

2. **正順セットアップと厳密 LIFO ロールバック／ティアダウン**
   - **正順セットアップ**（`PhaseStarting`）：
     1. `CreateNetns`（ユニット単位 1 回）
     2. `AddCNI(0 .. cniCount-1)`（既定で `loopback` → `bridge` + `host-local`）
     3. `EnsureImage(0 .. n-1)`（昇順）
     4. `CreateContainer(0 .. n-1)`（昇順、全イメージ準備完了後に実行）
     5. `StartTask(0 .. n-1)`（昇順、全コンテナ作成完了後に実行）
     全 `n` 個のタスクが起動完了した時点で `PhaseRunning` へ遷移し、`StartedAtMs = ev.NowMs`・`ExitRecordedForCycle = false` とする（再起動による復帰、すなわち `RestartCount > 0` のときはこの最終タスク起動完了時に 1 回だけ `BackoffAttempt++` を行う）。なお、ユニット代表の終了記録（`HasExited` / `LastExitCode`）は**実行サイクル単位**とし、`PhaseBackoff` から `CreateContainer(0)` で `PhaseStarting` へ復帰する際に全スロットの `HasExited = false`・`LastExitCode = 0` および `ExitRecordedForCycle = false` とあわせてユニット代表の `HasExited = false`・`LastExitCode = 0` も初期化する（再起動後の新しい実行サイクルはこの時点で始まる。その結果、再起動したユニットの稼働中は `status/lastExitCode` が不在となり、再起動を跨いで直前終了を保持する記録［Kubernetes の `lastState` 相当］は後続 ADR に送る。また再起動サイクルの `PhaseStarting` 中にいずれのタスクも起動する前に `EvStopRequested` が到達した場合は `.stopped` へ射影される）。
   - **部分起動失敗時のロールバック**（`PhaseRollingBack`、`Failed = true`、`DesiredRunning = false`）：
     - `EnsureImage(i)` 失敗時：コンテナは 0 個作成のため、全スロットの `ImageReady` を偽へ戻したうえで `DelCNI(cniAdded-1 .. 0)` → `RemoveNetns` → `PhaseStopped`。
     - `CreateContainer(i)` 失敗時：作成済みコンテナ `i-1 .. 0` を逆順に `DeleteContainer(k)` したのち `DelCNI(cniAdded-1 .. 0)` → `RemoveNetns` → `PhaseStopped`。
     - `StartTask(i)` 失敗時、または `PhaseStarting` 中に既起動コンテナ `j < i` が早期終了したとき（終了コードが `0` か非ゼロかを問わない）：スロット `j` とユニット代表に終了コードを記録したうえで（`HasExited = true`・`LastExitCode = exitCode`・`ExitRecordedForCycle = true`）、起動済みタスクを逆順 `n-1 .. 0` で `TermTask(k)` → `stopGraceMs` 待機 → `KillTask(k)` → 終了待ち → `DeleteTask(k)` し、全タスク削除後に作成済みコンテナを逆順 `n-1 .. 0` で `DeleteContainer(k)` し、続いて `DelCNI(cniAdded-1 .. 0)` → `RemoveNetns` → `PhaseStopped` とする（`Failed = true` のため射影フェーズは `.failed`）。`PhaseStarting` 中の正常終了（`exitCode == 0`）も起動失敗として一律ロールバックする理由は、ユニットが `PhaseRunning` に達するのは全 `n` ピアの起動が揃った時点に限るべきであり、起動中ロールバックと部分正常終了追跡を混在させないことで「`PhaseStarting` 中の既起動スロットはすべて稼働中」という単純な不変条件を保てるためである。
   - **単一コンテナ（`n = 1`）の同一性**：`n = 1` のとき正順・逆順ともに [[0031]] の単一コンテナ列（`CreateNetns` → `AddCNI` → `EnsureImage(0)` → `CreateContainer(0)` → `StartTask(0)` およびその厳密逆順）と完全に一致する。

3. **稼働中に 1 コンテナが終了したときの協調ライフサイクル（失敗だけ運命共有）**
   - 対等ピアコンテナ群の稼働中（`PhaseRunning`）には **「失敗だけ運命共有」** を採用する。`PhaseRunning` 中に任意の稼働中スロット `k` で `EvTaskExited(k, exitCode)` が観測されたとき、まずスロット `k` を `TaskRunning = false`・`HasExited = true`・`LastExitCode = exitCode` に更新し、次の規則で分岐する：
     1. **再起動ポリシーが再起動を命じる終了（運命共有・ユニット全体再起動）**：`DesiredRunning && ShouldRestart(RestartPolicy, exitCode)` が真（`.always` の任意の終了コード、または `.onFailure` の非ゼロ終了コード）のとき：
        - ユニット代表を `HasExited = true`・`LastExitCode = exitCode`・`ExitRecordedForCycle = true` で確定する。
        - `graceElapsed(nowMs, StartedAtMs, BackoffResetMs)` が真なら `BackoffAttempt = 0` に戻したうえで、`NextStartAtMs = nowMs + BackoffMs(BackoffBaseMs, BackoffMaxMs, BackoffAttempt)`、`RestartCount++`（ユニット再起動 1 回につき 1 加算）、**`PhaseBackoff`** へ遷移する。
        - `PhaseBackoff` では、`netns`・CNI・全スロットの `ImageReady` を保持したまま、残存稼働中ピアを厳密逆順 `n-1 .. 0` で停止（`TermTask` → `stopGraceMs` 待機 → `KillTask`；既に正常終了して `TaskRunning = false` のスロットは信号送信をスキップする）、全タスクを厳密逆順 `n-1 .. 0` で `DeleteTask`、全コンテナを厳密逆順 `n-1 .. 0` で `DeleteContainer` し、`nowMs >= NextStartAtMs` まで待機したのち、全スロットおよびユニット代表の `HasExited = false`・`LastExitCode = 0` と `ExitRecordedForCycle = false` を初期化して `CreateContainer(0)` から `PhaseStarting` へ復帰し、**先に正常終了していたピアを含む全 `n` コンテナ**を正順で再作成・再起動する。
     2. **再起動しない失敗終了（運命共有・ユニット全体停止・`.failed`）**：`DesiredRunning && ShouldRestart(RestartPolicy, exitCode)` が偽かつ `exitCode != 0`（すなわち `.never` での非ゼロ終了）のとき：
        - ユニット代表を `HasExited = true`・`LastExitCode = exitCode`・`ExitRecordedForCycle = true` で確定し、`DesiredRunning = false`、**`PhaseStopping`** へ遷移する。
        - 残存稼働中ピアを厳密逆順 `n-1 .. 0` で停止し、全タスクを厳密逆順 `n-1 .. 0` で削除、全コンテナを厳密逆順 `n-1 .. 0` で削除、`DelCNI(cniAdded-1 .. 0)`、`RemoveNetns` を完遂して `PhaseStopped` へ入る（射影フェーズは `.failed`）。
     3. **再起動しない正常終了（他ピアを止めず継続・全ピア正常終了で `.succeeded` 完了）**：`.never` または `.onFailure` の下で `exitCode == 0` のとき：
        - 他ピアは停止しない。スロット `k` のタスク・コンテナ資源（`TaskCreated`・`ContainerCreated`）は後続の一括逆順解放まで保持し、`TaskRunning = false`・`HasExited = true`・`LastExitCode = 0` のみを記録する。
        - **他に稼働中ピアが 1 つ以上残っている間**（`∃ j ≠ k, TaskRunning == true`）：ユニットは **`PhaseRunning` に留まる**。ユニット代表の `HasExited`・`LastExitCode`・`ExitRecordedForCycle`、`StartedAtMs`、`BackoffAttempt`、`RestartCount` はいずれも変更しない。
        - **最後の稼働中ピアがこの形で正常終了したとき**（全スロットが `TaskRunning == false ∧ HasExited == true ∧ LastExitCode == 0`）：ユニット完了として `HasExited = true`・`LastExitCode = 0`・`ExitRecordedForCycle = true`・`DesiredRunning = false`、**`PhaseStopping`** へ遷移する。残存稼働タスクは 0 件のため即座に全タスク逆順削除 `DeleteTask(n-1 .. 0)` → 全コンテナ逆順削除 `DeleteContainer(n-1 .. 0)` → `DelCNI(cniAdded-1 .. 0)` → `RemoveNetns` → `PhaseStopped` を完遂する（射影フェーズは `.succeeded`）。
     4. **全コンテナ正常終了のみが `.succeeded`**：ユニットが `.succeeded` となるのは、**すべてのコンテナが終了コード `0` で終了したときのみ**である。一部のピアが先に `0` で正常終了して `PhaseRunning` に留まった後、残るピアが非ゼロで失敗した時点で上記 1 または 2 がユニット全体に発動する（`.onFailure` では先に正常終了していたピアを含めユニット全体を再起動する）。
   - **根拠と厳密 LIFO の維持**：対等ピアコンテナ群には「主コンテナ」の区別がないため、ユニット成功は全ピアの成功を意味しなければならず、最初の 1 終了でユニット全体を決める規則では一方の正常終了（`0`）の直後に他方が `SIGTERM` の `143` で強制終了されても `.succeeded` と誤報してしまう。正常終了側では、本規則は Kubernetes の Pod フェーズ（全コンテナが `0` で終了したときのみ `Succeeded`、一部コンテナが `0` で終了しても残存コンテナが稼働中なら `Running`）とも一致する。また再起動とティアダウンは引き続きユニット全体の操作であるため厳密 LIFO がそのまま成り立つ（正常終了済みスロットは逆順ティアダウン到達時に稼働タスクが無いだけである）。他方、バッチ処理ピアと常駐補助コンテナを同居させたユニットは補助コンテナが残る限り自動完了しないというトレードオフがあり、常駐補助コンテナの明示印は init コンテナやコンテナ単位の独立再起動と同じく後続 ADR に送る。
   - **バックオフリセット（`BackoffResetMs` / `graceElapsed`）の評価時点**：`StartedAtMs` は全 `n` コンテナが起動完了して `PhaseRunning` へ入った時刻に固定し、非最終の正常終了では更新しない。`graceElapsed(nowMs, StartedAtMs, BackoffResetMs)` は **`PhaseRunning` から再起動を契機づける終了（規則 1）が起きた時点でのみ**評価して `BackoffAttempt = 0` に戻す。非最終の正常終了では評価せず（後続の失敗が健全稼働窓の経過後に発生すればその時点でリセットされる）、`PhaseBackoff`・`PhaseStopping`・`PhaseRollingBack` 中の他ピア後始末終了でもリセットしない（早期クラッシュ直後に他ピアの停止が長引いて指数バックオフを無効化する不具合を防ぐため）。
   - **一部スロット正常終了済みの `PhaseRunning` に `EvStopRequested` が到達した場合**：`DesiredRunning = false`・`PhaseStopping` へ遷移する（`ExitRecordedForCycle` は `false` のまま）。逆順ティアダウンでは既に `TaskRunning = false` のスロットへの `SIGTERM`/`SIGKILL` をスキップし、残存稼働中ピアのみを逆順停止したうえで、全スロット `n-1 .. 0` の `DeleteTask`・`DeleteContainer`・`DelCNI`・`RemoveNetns` を完遂して `PhaseStopped` へ入る。
   - **ユニット代表 `HasExited` / `LastExitCode`、`ExitRecordedForCycle`、および後始末中の後続コンテナ終了の扱い**：
     - ユニット代表 `HasExited` / `LastExitCode` は**実行サイクル単位**の代表値であり、`PhaseBackoff` から `PhaseStarting` への復帰時に `HasExited = false`・`LastExitCode = 0` へ初期化される（したがって再起動後の稼働中は `status/lastExitCode` が不在となり、再起動を跨いで直前終了を保持する記録［Kubernetes の `lastState` 相当］は後続 ADR に送る。また再起動サイクルの `PhaseStarting` 中にタスク未起動のまま `EvStopRequested` が到達した場合は `.stopped` へ射影される）。当該サイクル内では、(i) 失敗による運命共有停止・再起動時は**その停止・再起動を契機づけたコンテナの終了コード**、(ii) 全ピア正常完了時は **`0`**、(iii) 外部停止（`EvStopRequested`）時は後始末中に観測された**最初の非ゼロ終了コード**（全ピアが `0` で終了したときのみ `0`）、(iv) `PhaseStarting` 中の早期終了ロールバック時はその早期終了コードを表す。
     - `ExitRecordedForCycle` は「当該実行サイクルの決定的な代表終了コードが確定済みであり、後続の付随的な後始末終了で上書きしてはならないこと」を示すフラグ（`PhaseBackoff` から `PhaseStarting` へ復帰する時点に全スロットおよびユニット代表の `HasExited = false`・`LastExitCode = 0` とあわせて `false` へ初期化し、`PhaseRunning` 突入時にも `false` とする）である。規則 1・2（失敗・再起動契機）、規則 3 の全完了、`PhaseStarting` 早期終了、および外部停止後 `PhaseStopping` で最初の非ゼロ終了を観測したときに `true` とする。非最終の正常終了では `false` のまま保ち、外部停止後 `PhaseStopping` で `exitCode == 0` を観測した場合も暫定的に `HasExited = true`・`LastExitCode = 0` を記録しつつ `ExitRecordedForCycle = false` を維持し、後続ピアが非ゼロ終了したときにそのコードで上書き確定できるようにする。
     - `PhaseStopping`・`PhaseRollingBack`・`PhaseBackoff` 中に他のピアコンテナ `j` が終了したときは、スロット `j` の `HasExited = true`・`LastExitCode = exitCode` を必ず記録し、`ExitRecordedForCycle == true` であればユニット代表は上書きしない。
     - **具体例**：
       - **全ピア正常完了**：`.never` の 2 コンテナ A（`order=10`）・B（`order=20`）で A が `0` で終了してもユニットは `PhaseRunning`（`status/containers/a = {.exited, 0}`、`status/containers/b = {.running}`）を保ち、続いて B も `0` で終了した時点で初めて全タスク逆順削除（B → A）・全コンテナ逆順削除（B → A）・`DelCNI`・`RemoveNetns` を経て `.succeeded`（代表終了コード `0`）となる。
       - **一部正常終了後の他ピア失敗と付随終了**：`.never` の 3 コンテナ A・B・C で A が `0` で正常終了して `PhaseRunning` に留まった後、B が `2` で失敗すると運命共有停止が発動してユニット代表が `2`（`ExitRecordedForCycle = true`）で確定し、残存する C が `SIGTERM` で `143` 終了しても `status/containers/c/lastExitCode = 143` を記録しつつユニット代表は `2`・射影フェーズは `.failed` を保つ。また `.onFailure` の 2 コンテナ A・B で A が `0` で正常終了した後に B が `1` で失敗すると、先に正常終了していた A を含めユニット全体が `PhaseBackoff` を経て再起動される（`RestartCount = 1`）。
       - **一部正常終了後の外部停止**：A が `0` で正常終了し B が稼働中のまま `EvStopRequested` が到達して B が `SIGTERM` で `143` 終了した場合、ユニット代表は `143`・射影フェーズは `.failed` となる（B も `SIGTERM` を捕捉して `0` で終了した場合に限り全コンテナ `0` のため `.succeeded`）。
   - **`core/work` の状態射影**：
     - `ProjectLifecyclePhase(st)` は 5 値（`.pending`・`.running`・`.succeeded`・`.failed`・`.stopped`）への決定論的射影を維持し、`PhaseInit`・`PhaseStarting`・`PhaseBackoff` を `.pending`、`PhaseRunning`（一部ピア正常終了済みでも稼働中ピアが残る間を含む）を `.running`、`PhaseRollingBack` を `.failed` とする。`PhaseStopping`・`PhaseStopped` では、(1) `st.Failed` なら `.failed`、(2) 全スロット（`len(st.Containers) > 0`）が `!TaskRunning && HasExited && LastExitCode == 0` なら `.succeeded`、(3) いずれかのスロットが `!TaskRunning && HasExited && LastExitCode != 0`（または `st.HasExited && st.LastExitCode != 0`）なら `.failed`、(4) それ以外（タスク未起動の外部停止、または外部停止後の残存タスク終了待ち）は `.stopped` へ射影する。これにより「全コンテナが `0` で終了したときのみ `.succeeded`」が状態射影でも保証される。
     - 新関数 `ProjectContainerStatuses(st lifecycle.State, names []string) map[string]ContainerStatus` は各スロットの `TaskRunning`・`HasExited`・`LastExitCode` を、`TaskRunning` → `{State: .running, LastExitCode: nil}`、`!TaskRunning && HasExited` → `{State: .exited, LastExitCode: &LastExitCode}`、それ以外 → `{State: .pending, LastExitCode: nil}` へ決定論的に射影し、`status/containers/<name>` へ写す。ユニット水準の `status/lastExitCode` は `st.HasExited` が真のとき代表終了コード `st.LastExitCode` を、`status/restartCount` はユニット全体の `st.RestartCount` を写す。

### 4. 所有権スコープ・コントローラ調整核・ESR モデル・CreateOnly／不変条件

1. **`core/work` と `core/controller` の所有権スコープ**
   - `work.WorkloadUnitScope()`（`core/work/schemas.go:110-122`）を次の 9 規則（いずれも `ownership.PermRegular` = `Set | Delete | Own`）へ更新する：
     - `Exact`: `spec/owner`
     - `Subtree`: `spec/containers`（`spec/containers/**`）
     - `Exact`: `spec/runtimeClass`
     - `Exact`: `spec/restart`
     - `Exact`: `spec/stopGraceMs`
     - `Exact`: `spec/backoffBaseMs`
     - `Exact`: `spec/backoffMaxMs`
     - `Exact`: `spec/backoffResetMs`
     - `Subtree`: `spec/refs`（`spec/refs/**`）
   - `work.PlacementUnitScope()` は `Subtree("spec", "placement")` のまま不変とする。両スコープの規則は第 2 セグメントが完全に非交であるため、`controller.ScopesDisjoint(WorkloadControllerScope, UnitPlacementControllerScope) == true` が引き続き成立する。
   - `core/controller/workload.go` および `core/controller/rank.go` は `UnitTemplate`（`Containers`・`RuntimeClass`・`Restart`・`StopGraceMs`・`BackoffBaseMs`・`BackoffMaxMs`・`BackoffResetMs`）を比較・転写するよう更新する。`hasRetiredUnitOwnedFields` は、既存 `unit` にあって目標に無いコンテナキー、コンテナ内の退役した `command`・`args`・`env` キー・`mounts` キー・`mount.options`・`workingDir`、および退役した `refs` キーを検出し、該当時は `ActionPrune` を発行する。

2. **強化 ESR モデル（`spec/Nayutar/Esr.lean`）への影響とユーザー適用パッチ**
   - `spec/Nayutar/Esr.lean` は `spec/Nayutar/Statements/Esr.lean` から import されているため [[0042]] によりユーザー所有ファイルである。現行 `Esr.lean` は `workloadControllerScope` の `["spec", "template"]`（`:424`）、`ContainerTemplate`（`:477-510`）、`unitOwnedLeafPaths`（`:745-780`）、`apply/prune` ヘルパ（`:1181-1258`）で `spec/template` を直接参照しているため、ユーザー適用パッチで `UnitTemplate`・`ContainerSpec`・9 規則の `workloadControllerScope`・`["spec", "containers", ...]` および `["spec", "runtimeClass"]` 等の葉パスへ同期更新する。
   - `spec/Nayutar/Statements/Esr.lean` の 19 定理主張自体は `template` を直接名指ししないため主張文の変更は不要であり、パッチ適用後にエージェントが `spec/Nayutar/Proofs/Esr.lean`・`spec/Nayutar/Drt/Esr.lean`・`core/drt/esr_drt_test.go` を追従させ、既知モデル乖離 0 件を維持する。

3. **`CreateOnly` とコンテナ集合の可変性／不変性**
   - `Objects.Apply` の `ApplyOptions{CreateOnly: true}`（[[0052]] 決定 3）は、不在 `unit` の初回作成における暗黙上書き防止の契約として変更せず維持する。
   - 制御面（`work.nayutar/unit`）では、`spec/containers/**` と `spec/runtimeClass` は所有者（`WorkloadUnitScope`）による `Apply` / `Prune` で更新可能とする。`Prune` で全コンテナを削除して空集合にする操作は、`unit.schema.lkal` の `min-entries = 1` および `ownership` の入れ子空レコード禁止（`K102`）により fail-closed で拒否される。既知の制限として、現行の 2 入口分離（`Apply` / `Prune`）の下では、部分的な追加・削除・改名は収束する一方、既存コンテナ集合の**全置換**（例：`{a}` → `{c}`、`{a}` → `{c, d}`）はこの fail-closed 拒否により停滞し、[[0094]] が定める原子的 apply-and-prune 入口が実装されるまで解消されない。
   - 一方、ノード実行面（`core/node.Runner`）では `UnitSpec` を起動時の**不変スナップショット**として実行する。稼働中コンテナの追加・削除・設定変更やランタイム切替・資源の in-place 更新は行わず（[[0077]] 決定 4 の in-place 更新は後続 ADR に送る）、仕様変更の反映は既存ユニットの厳密 LIFO 停止と新仕様での再起動で行う。

### 5. ノード側の設定・Go 型・ライフサイクル核・`nodesim`・containerd アダプタ（ランタイム許可リストと CDI 注入）

1. **`core/node/node.schema.lkal`（`id = "nayutar:node/config/0.2"`、`version = "0.2.0"`）**
   - **`root` への追加欄**：
     - `field "runtimes"`（任意 `.map`、`min-entries = 1`、キー `1..63` `[a-z0-9]([a-z0-9-]*[a-z0-9])?`、値 `.string` `1..128` `[a-z0-9]([a-z0-9._-]*[a-z0-9])?`）：ノード側の `runtimeClass` → containerd Shim v2 ランタイム名の許可リスト。`runtimes` ブロックを省略したときは既定許可リスト `{"runc": "io.containerd.runc.v2"}` を適用する。明示宣言したときは宣言したエントリのみを許可し、`"runc"` を暗黙補完しない。
     - `field "cdi"`（任意 `use = &def/cdi`）：`def "cdi"` は `field "specDirs" { type = .list, min-items = 1, items { type = .string, min-length = 1 } }` を持つ閉じたレコード。省略時は CNCF CDI 既定ディレクトリ（`/etc/cdi`, `/var/run/cdi`）を使う。`DecodeConfig` は各要素が正規の絶対パスであることを検証する。
   - **`def "container-spec"`**：`core/work` の `def "container-spec"`（`order`・`image`・`command`・`args`・`env`・`mounts`・`workingDir`）と同一の制約に加え、**ノード側限定の任意欄 `cdiDevices`** を持つ：
     ```lkal
     field "cdiDevices" {
       type = .list
       unique = true
       items {
         type = .string
         min-length = 1
         max-length = 253
       }
     }
     ```
     `DecodeConfig` は各要素が CNCF CDI 仕様の完全修飾デバイス名（`<vendor>/<class>=<name>`）の文法を満たすことをローカル関数で検証し、不正書式を拒否する（上流 `tags.cncf.io/container-device-interface` v1.1.0 の `parser.IsQualifiedName` は 1 文字の vendor または class 名［例：`"a/b=c"` が `name[1:0]` を添字参照］でパニックするためであり、上流関数に対する 500,000 文字列の差分試験でそれ以外の差異が無いことを確認している）。クラスタの `work.nayutar/unit`・`work.nayutar/workload` スキーマには `cdiDevices` を置かない（構造化デバイス要求は [[0078]] で扱う）。
   - **`def "unit"`**：`id`・`tenant`・`runtimeClass`（既定 `"runc"`）・`containers`（`required = true`、`min-entries = 1`、`max-entries = 32`、`unique-by = ["order"]`、値 `use = &def/container-spec`）・`restart`・`stopGraceMs`・`backoffBaseMs`・`backoffMaxMs`・`backoffResetMs`。既存の `tenant`・`netpol`・テナント別ブリッジ検査（[[0033]]）は不変のまま維持する。

2. **Go 型と番兵エラー（`core/node`）**
   - 定数：`DefaultRuntimeClass = "runc"`、`DefaultRuntimeShim = "io.containerd.runc.v2"`、`MaxContainers = 32`。
   - 番兵エラー：
     - `ErrUnknownRuntimeClass = errors.New("node: unknown runtimeClass")`
     - `ErrCDIDeviceUnresolved = errors.New("node: cdi device unresolved")`
     - `ErrCgroupV2Required = errors.New("node: cgroup v2 unified hierarchy required")`
   - 型：
     - `UnitContainerSpec`：`Name string`, `Order int64`, `Image string`, `Command []string`, `Args []string`, `Env []string`, `Mounts []Mount`, `WorkingDir string`, `CDIDevices []string`。
     - `UnitSpec`：`ID string`, `Tenant string`, `RuntimeClass string`, `Containers []UnitContainerSpec`（`order` 昇順）, `Lifecycle lifecycle.Spec`。
     - `ContainerSpec`：`ID string`（`ContainerID(unit.ID, c.Name)`）, `UnitID string`, `Name string`, `RuntimeClass string`, `Image string`, `Command []string`, `Args []string`, `Env []string`, `Mounts []Mount`, `NetnsPath string`, `WorkingDir string`, `CDIDevices []string`。
     - `Config`：`Containerd`, `CNI`, `Runtimes map[string]string`, `CDISpecDirs []string`, `Unit UnitSpec`, `Netpol *NetpolConfig`。
   - `ResolveRuntime(allowlist map[string]string, runtimeClass string) (string, error)`：許可リストに無い（または空の）`runtimeClass` に対し `fmt.Errorf("%w: %q", ErrUnknownRuntimeClass, runtimeClass)` を返す。`runc` への暗黙フォールバックは一切行わない。`DecodeConfig` と `containerd.Adapter.CreateContainer` の双方で呼ぶ。
   - `cmd/lk-node` の標準出力サマリは既存の `unit=<id> phase=<phase> restarts=<n> exited=<bool> exitCode=<code>` 行（[[0084]] S30 の `parseLKNodeSummary` が参照）を維持し、続けてコンテナ別の `container=<name> exited=<bool> exitCode=<code>` 行を `order` 昇順に出力する。

3. **純粋ライフサイクル核（`core/node/lifecycle`）と `Runner`（`core/node/runner.go`）**
   - `lifecycle.Spec` に `ContainerCount int` を追加し、`Validate()` で `1 <= ContainerCount <= 32` を必須とする。
   - `lifecycle.ContainerSlot` に per-container 状態（`ImageReady`, `ContainerCreated`, `TaskCreated`, `TaskRunning`, `StopSent`, `KillSent`, `HasExited`, `LastExitCode`, `StopSentAtMs`）をまとめ、`lifecycle.State` は `NetnsCreated bool`, `CNIAdded int`, `Containers []ContainerSlot`, `ExitRecordedForCycle bool`（および既存の `Phase`, `DesiredRunning`, `Failed`, `CleanupErrors`, `RestartCount`, `BackoffAttempt`, `HasExited`, `LastExitCode`, `StartedAtMs`, `NextStartAtMs`）を保持する。
   - `InitState(containerCount int) State` が長さ `containerCount` の空スロット列で初期化する。
   - `Action` と `Event` の種類集合（13 種・19 種）は変えず、`ContainerIndex int` を追加する。
   - `Runner.Run` は複数タスクの `exitCh` を単一のバッファ付き `chan indexedExit` へ転送して多重化し、`ActionWait` の `select` およびループ先頭ドレインで任意コンテナの終了イベントを `testing/synctest` 互換のまま取り込む。

4. **シミュレータ（`core/node/nodesim`）**
   - `World` はコンテナとタスクを導出 ID（`spec.ID`）で管理しつつ `containerUnit[spec.ID] = spec.UnitID` を保持し、`Del(cni)` と `Remove(netns)` で当該 `unitID` に属するコンテナとタスクが **0 件**であることを不変条件検査する。
   - `World` は `Runtimes map[string]string`（既定 `{"runc": "io.containerd.runc.v2"}`）を保持し、`CreateContainer` で未許可 `RuntimeClass` を `node.ErrUnknownRuntimeClass` で拒否する。
   - `Faults` にコンテナ添字指定の障害注入（`FailEnsureImageIndex`, `FailCreateContainerIndex`, `FailStartTaskIndex`, `FailDeleteTaskIndex`, `FailDeleteContainerIndex`；負値で無効）を追加し、`RunSeed` は 1〜4 コンテナの複数コンテナユニットを生成して単一シード再現性（`TraceHash` 一致）とリーク不在を検証する。

5. **containerd アダプタ（`core/node/containerd`）**
   - **依存追加**：`go.mod` に `tags.cncf.io/container-device-interface v1.1.0`（`github.com/containerd/containerd/v2@v2.3.7/go.mod:94` と同一固定版）を追加する。
   - **`Config`**：単一 `RuntimeName` を廃止し、`Runtimes map[string]string`（`nil` 時は `{"runc": "io.containerd.runc.v2"}`、空非 `nil` マップや空値はエラー）と `CDISpecDirs []string` を持つ。`New` / `NewWithClient` は `len(cfg.CDISpecDirs) > 0` のとき `cdi.Configure(cdi.WithSpecDirs(cfg.CDISpecDirs...))` を呼ぶ。
   - **`netns` 共有と Shim グルーピング**：
     - 全ピアコンテナは同一の `spec.NetnsPath` を `oci.WithLinuxNamespace(specs.LinuxNamespace{Type: specs.NetworkNamespace, Path: spec.NetnsPath})` で共有する。
     - 解決済みランタイムが `"io.containerd.runc.v2"` かつ `spec.UnitID != ""` のとき、OCI アノテーション `io.containerd.runc.v2.group = spec.UnitID` を付与する。`containerd-shim-runc-v2` は CRI 依存なしにこのアノテーションでユニット内コンテナを 1 つの Shim プロセスへ集約し（`cmd/containerd-shim-runc-v2/manager/manager_linux.go:67-70,206-231`）、最終コンテナ削除まで Shim を生存維持する（`cmd/containerd-shim-runc-v2/task/service.go:366,612-615`）。他ランタイムには付与しない。
   - **`BuildSpecOpts` の厳密な適用順序（CDI 最後尾不変条件）**：
     1. `oci.WithImageConfig(img)`
     2. `oci.WithProcessArgs(args...)`（`Command` / `Args` 非空時）
     3. `oci.WithEnv(slices.Clone(spec.Env))`（`Env` 非空時）
     4. `oci.WithProcessCwd(spec.WorkingDir)`（`WorkingDir` 非空時）
     5. `oci.WithMounts(mounts)`（`Mounts` 非空時）
     6. `oci.WithLinuxNamespace(specs.LinuxNamespace{Type: specs.NetworkNamespace, Path: spec.NetnsPath})`（`NetnsPath` 非空時）
     7. `oci.WithAnnotations(map[string]string{"io.containerd.runc.v2.group": spec.UnitID})`（`shimRuntime == "io.containerd.runc.v2"` かつ `spec.UnitID != ""` のとき）
     8. **最後尾**：`withCDIDevices(spec.CDIDevices)`（`CDIDevices` 非空時）— 内部で `github.com/containerd/containerd/v2/pkg/cdi.WithCDIDevices(spec.CDIDevices...)` を呼び、失敗時は `fmt.Errorf("%w: %w", node.ErrCDIDeviceUnresolved, err)` で包む。これにより後続の `oci.SpecOpts` が CDI 注入した環境変数・マウント・フックを上書きまたは初期化しない順序不変条件を構造的に保証する。
   - **`CreateContainer` のエラー表面化と CDI 事前解決**：
     - 許可リストに無い `spec.RuntimeClass`：`node.ErrUnknownRuntimeClass` をラップして即座に返す（GC リース取得・containerd RPC の前に拒否）。
     - 要求された `spec.CDIDevices` は、スナップショットやコンテナ作成などの副作用を起こす**前**に CDI レジストリに対して事前解決し、未解決デバイスがあれば `node.ErrCDIDeviceUnresolved` をラップして何も残さず即座に返す。OCI Spec への実注入（`withCDIDevices`）自体は引き続き `BuildSpecOpts` の最後尾に置く。

### 6. KRM パス写像（`core/k8smap` と `spec/Nayutar/K8sMap.lean`）

[[0040]]・[[0047]] の「暗黙の破棄・置換・再解釈を禁じる」原則を維持したまま、複数ピアコンテナと `runtimeClass` に対応する。

1. **新たに受理・双方向写像する項目**
   - **`Pod.spec.containers` / `ReplicaSet.spec.template.spec.containers`（`1..32` 個）**：
     - 従来の `len(containers) == 1`・名前 `"main"` 固定の制約を撤廃する。各コンテナは一意な小文字 RFC 1123 ラベル `name`（1..63 バイト）を持つ。
     - `FromKRM` は KRM 配列の要素順を保ち、`orderedset.FromKeyedSlice`（`Step = 10`：`order = 10, 20, 30, ...`）で `spec/containers`（`workload` は `spec/template/containers`）へ写像する。
     - `ToKRM` は `orderedset.Entries` で `order` 昇順に整列し、正規間隔 `10 * (i + 1)` を検査したうえで、各コンテナの実名 `name` をそのまま KRM `containers[]` 配列へ出力する。
   - **複数コンテナ間の共有 `hostPath` ボリューム**：`Pod.spec.volumes` の 1 つの `hostPath` を複数コンテナの `volumeMounts` から参照できる。`ToKRM` は全コンテナの `mounts` をキー名で統合して `Pod.spec.volumes` を生成する。
   - **`spec.runtimeClassName` ↔ `runtimeClass`**：
     - `krmDefaults` 規則を追加し、KRM の `runtimeClassName` 不在を Nayutar の `runtimeClass = "runc"` と等価とする。
     - `ToKRM` は `runtimeClass == "runc"` のとき `runtimeClassName` を出力せず（標準 `kind` クラスタに `"runc"` の `RuntimeClass` オブジェクトが無いことによる Admission 拒否を防ぐ）、`"runc"` 以外の RFC 1123 ラベルのときのみ `spec.runtimeClassName` を出力する。
     - `FromKRM` は `runtimeClassName` 不在を `"runc"` へ、`"runc"` 以外の単一 RFC 1123 ラベルをそのまま `runtimeClass` へ写像する。KRM 側の `runtimeClassName` は Kubernetes では DNS サブドメインであるため、有効な DNS サブドメインでない値は `ErrMalformed`（パス `<prefix>.runtimeClassName`）とし、有効な DNS サブドメインだが単一 RFC 1123 ラベルでない値（ドットを含む値）は [[0047]] のドット付き `nodeName` と同様に `ModeStrict` で `ErrUnsupportedFeature`、`ModeOracleProject` で `DroppedFields` へ記録して破棄する。また明示的な `runtimeClassName: "runc"` は不在と往復区別できないため、`ModeStrict` では `ErrUnsupportedFeature`（パス `<prefix>.runtimeClassName`）、`ModeOracleProject` では `DroppedFields` とする。
   - **複数 `Pod.status.containerStatuses` ↔ `unit.status.containers`**：
     - `FromKRM` は `1..32` 個の `containerStatuses`（一意な RFC 1123 `name`）を受理し、各要素の `state`（`running`→`.running`、`terminated`→`.exited`＋`lastExitCode`、`waiting`/空→`.pending`＋必要に応じ `lastState.terminated.exitCode`）を `status/containers/<name>` へ写像する。失敗だけ運命共有の下では、`Running` 中に一部コンテナが `terminated (exitCode = 0)` で他コンテナが `running` という混在状態、および全コンテナが `terminated (exitCode = 0)` のときのみ `Succeeded` となる規則の双方が Kubernetes Pod と一致するため、`status/phase` と `status/containers/<name>` が自然に往復する。単一コンテナ時は既存の `status/lastExitCode`・`status/restartCount` 写像を維持し、複数コンテナで全要素が `terminated (exitCode = 0)` の `Succeeded` 時はユニット代表 `status/lastExitCode = 0` とも整合させる。また再起動はユニット単位で全コンテナ一斉に行うため、複数コンテナで全要素の `restartCount` が一致するときは `status/restartCount` へ写像し（`ToKRM` はユニットの `status/restartCount` を全コンテナ要素へ展開する）、Kubernetes のコンテナ単位独立再起動に由来するコンテナ間の異なる `restartCount` は `ModeStrict` で `ErrUnsupportedFeature`、`ModeOracleProject` で `DroppedFields` に記録する。

2. **引き続き拒否（または `ModeOracleProject` で `DroppedFields` 記録）する項目とエラー種別**
   - `containers` が空（`len == 0`）または重複コンテナ名・不正名：`ErrMalformed`（パス `<prefix>.containers`）。
   - `containers` が 32 個超：`ErrUnsupportedFeature`（パス `<prefix>.containers`）。
   - `initContainers`（非空、または `ModeStrict` で存在）：`ErrUnsupportedFeature`（パス `<prefix>.initContainers`）。
   - `ephemeralContainers`（非空、または `ModeStrict` で存在）：`ErrUnsupportedFeature`（パス `<prefix>.ephemeralContainers`）。
   - `shareProcessNamespace`・`hostNetwork`・`hostPID`・`hostIPC`・`hostUsers`：`ModeStrict` で `ErrUnsupportedFeature`、`ModeOracleProject` で `DroppedFields`（パス `<prefix>.<field>`）。
   - コンテナ内の未対応欄（`lifecycle`・`ports`・`resources`・`securityContext`・`resizePolicy`・コンテナ単位 `restartPolicy` 等）：`ModeStrict` で `ErrUnsupportedFeature`、`ModeOracleProject` で `DroppedFields`。
   - 複数コンテナ（`len(containers) > 1`）における `env[].valueFrom` / `envFrom`（`FromKRM`）および `spec/refs` 非空（`ToKRM`）：ユニット単位 `spec/refs` はコンテナ別環境変数割当を表現できないため、`ToKRM` は `ErrUnsupportedFeature`（パス `spec/refs`）、`FromKRM` は Kubernetes API サーバが受理する**任意の形の `envFrom` / `env[].valueFrom`（`prefix` 無しの `envFrom`、`fieldRef`、`resourceFieldRef` 等を含む）**を `ModeStrict` で `ErrUnsupportedFeature`、`ModeOracleProject` で `DroppedFields` とする（単一コンテナでは従来どおり無損失往復を維持する）。
   - `ToKRM` で `spec/containers/<name>/order` が正規列 `10 * (i + 1)` に一致しない場合：`ErrUnsupportedFeature`（パス `spec/containers/<name>/order`）。
   - `ToKRM` で 2 コンテナが同一マウントキーに異なる `source` パスを持つ場合：`ErrUnsupportedFeature`（パス `spec/containers/<name>/mounts/<key>/source`）。

3. **Lean モデル同期**：`spec/Nayutar/K8sMap.lean`（[[0042]] によりユーザー所有）を上記規則へ更新するユーザー適用パッチを用意する。`spec/refs` の位置が変わらないため `spec/Nayutar/Statements/K8sMap.lean` の 5 保護定理の主張は変更不要であり、`Proofs/K8sMap.lean` と `k8smap` DRT を追従させる。

### 7. cgroup v2 起動前検査の境界・検査項目・失敗メッセージ

1. **検査項目（Linux）**：既定マウント点 `DefaultCgroupMount = "/sys/fs/cgroup"` に対し、次の 2 条件を両方満たすこと。
   - `unix.Statfs("/sys/fs/cgroup", &st)` が成功し、`st.Type == unix.CGROUP2_SUPER_MAGIC`（`0x63677270`）であること（legacy cgroup v1 および `/sys/fs/cgroup` が `tmpfs` になる hybrid v1+v2 の双方を確実に拒否する）。
   - `/sys/fs/cgroup/cgroup.controllers` が読み取り可能であり、空白除去後に空でないこと。
   - 非 Linux プラットフォームでは `ErrCgroupV2Required`（`unsupported platform`）を返す。

2. **`core/boundaries_test.go` と `core/sim` の境界設計**：
   - `core/node/cgroup.go` に純粋関数 `CheckCgroupV2(probe CgroupProbe) error` とインターフェース `CgroupProbe { StatfsMagic(path string) (int64, error); ReadControllers(path string) ([]byte, error) }` を置く（OS import なし、`core/node` の通常試験は偽プローブのみで完結する）。
   - 実 OS アダプタを専用パッケージ `core/node/cgroup`（`cgroup_linux.go` / `cgroup_other.go`）へ隔離する。`cgroup_linux.go` は `unix.Statfs` と `sim.OSDisk().ReadFile` を使い、`core/boundaries_test.go` の `productionEffectAdapters` へ `names("import:golang.org/x/sys/unix")` の最小例外 1 件のみを追加する（`core/node/netns/netns_linux.go` と同じ隔離構造）。
   - `cmd/lk-node/main.go` の `runtimeDeps` に `checkCgroupV2 func() error`（既定 `func() error { return node.CheckCgroupV2(cgroup.OSProbe()) }`）を追加し、`runFile` の先頭（設定読込・`netpol` 適用・アダプタ生成の前）で実行する。

3. **失敗時の挙動とメッセージ**：
   - 失敗時は即座に終了コード `1` で終了し、`netpol` 適用・`containerd` 接続・`netns` 作成を一切行わない。
   - `stderr` 出力形式：
     - `statfs` 失敗：`lk-node: node: cgroup v2 unified hierarchy required: statfs /sys/fs/cgroup: <err>`
     - マジック不一致：`lk-node: node: cgroup v2 unified hierarchy required: /sys/fs/cgroup has filesystem magic 0x<hex>, want cgroup2 (0x63677270)`
     - `cgroup.controllers` 読取失敗／空：`lk-node: node: cgroup v2 unified hierarchy required: read /sys/fs/cgroup/cgroup.controllers: <err>` または `/sys/fs/cgroup/cgroup.controllers is empty`

### 8. オラクル・保護定理・検証ゲート

1. **Lean 4 保護定理（`spec/Nayutar/Node.lean`・`spec/Nayutar/Statements/Node.lean`・`spec/comparator.json`：ユーザー適用パッチ）**
   既存の 9 定理のうち 8 定理を複数コンテナへ一般化し（`backoff_bounded_and_monotone` は不変）、さらに 3 定理（正順起動・逆順解放・非空虚証人）を追加して計 12 定理を保護する。
   - **更新する 8 定理**：
     1. `step_preserves_hierarchy`：任意の `spec`（`containerCount ≥ 1`）・`s`・`ev` に対し、`WellFormed spec s`（`s.containers.length = spec.containerCount`、各スロットの資源階層 `killSent → stopSent → taskCreated → containerCreated → imageReady → netnsCreated ∧ cniAdded = cniCount`、およびフェーズ整合：特に `.running` では少なくとも 1 スロットが `taskRunning = true` かつ全スロットが `taskCreated = true ∧ (taskRunning = false → hasExited = true ∧ lastExitCode = 0)`、`.starting` では既起動スロットがすべて `taskRunning = true ∧ hasExited = false`、`.backoff` では `desiredRunning = true` かつ全スロットが `imageReady = true`）から `WellFormed spec (applyEvent spec s ev)` を結論する。
     2. `delete_container_requires_task_stopped`：任意の `spec, s, nowMs, idx, ev` に対し、(a) `nextStep = .deleteTask idx` なら全スロットが `taskRunning = false`、スロット `idx` が `taskCreated = true`、かつ全 `j > idx` で `taskCreated = false`、(b) `nextStep = .deleteContainer idx` ならスロット `idx` が `containerCreated = true`、全スロットで `taskRunning = false ∧ taskCreated = false`、かつ全 `j > idx` で `containerCreated = false`、(c) `ev.kind = .taskDeleted` でいずれかのスロットが `taskRunning = true`、対象スロットが `taskCreated = false`、または上位スロット `j > ev.containerIndex` に `taskCreated = true` が存在すれば無変化、(d) `ev.kind = .containerDeleted` でいずれかのスロットに `taskRunning = true ∨ taskCreated = true` が存在するか上位スロット `j > ev.containerIndex` に `containerCreated = true` が存在すれば無変化、を結論する。いずれも、一部スロットが既に正常終了して稼働タスクを持たない（`taskRunning = false`）場合や、ロールバックによりそもそもタスク未作成（`taskCreated = false`）のスロットが混在する場合にもそのまま成立する。
     3. `del_cni_reverse_and_safe`：任意の `spec, s, nowMs, idx, ev` に対し、`nextStep = .delCNI idx` なら全コンテナスロットで `taskRunning = false ∧ taskCreated = false ∧ containerCreated = false` かつ `idx = cniAdded - 1`；`ev.kind = .cniDeleted` が状態を変化させたなら全コンテナスロットが `resourcesEmpty = true` かつ `cniAdded` が 1 減ることを結論する。
     4. `remove_netns_requires_clean_stack`：任意の `spec, s, nowMs, ev` に対し、`nextStep = .removeNetns` なら全コンテナスロットで `taskRunning = false ∧ taskCreated = false ∧ containerCreated = false` かつ `cniAdded = 0 ∧ netnsCreated = true`；`ev.kind = .netnsRemoved` が状態を変化させたなら全コンテナスロットが `resourcesEmpty = true`、`cniAdded = 0`、`netnsCreated = true`、遷移後に `resourcesEmpty = true ∧ phase = .stopped` となることを結論する。**コンテナが残存したまま `netns` を解放する誤ったモデルでは `applyEvent spec s ev ≠ s` かつ `resourcesEmpty = false` となり本定理が直ちに反証される。**
     5. `stopped_has_no_leaks`：任意の `spec` とイベント列 `evs : List Event` に対し、`(run spec evs).phase = .stopped` ならば `netnsCreated = false`・`cniAdded = 0`・全スロット `c ∈ (run spec evs).containers` で `c.resourcesEmpty = true` を結論する。
     6. `kill_requires_grace_elapsed`：任意の `spec, s, nowMs, idx, ev` に対し、`nextStep = .killTask idx` および状態変化を起こす `ev.kind = .killSent` の双方で、対象スロットが `taskRunning = true ∧ stopSent = true ∧ killSent = false ∧ stopSentAtMs + spec.stopGraceMs ≤ nowMs` を満たすことを結論する。
     7. `restart_policy_sound`：`WellFormed spec s`・`s.phase = .running`・対象スロット `k = ev.containerIndex` が `taskRunning = true`・`ev.kind = .taskExited` の下で、次の 5 分岐をすべて結論する：
        - `spec.restartPolicy = .always ∧ s.desiredRunning = true` → `phase = .backoff`、`restartCount = s.restartCount + 1`、`hasExited = true`、`lastExitCode = ev.exitCode`、対象スロット `k` が `taskRunning = false ∧ hasExited = true ∧ lastExitCode = ev.exitCode`。
        - `spec.restartPolicy = .onFailure ∧ ev.exitCode ≠ 0 ∧ s.desiredRunning = true` → `phase = .backoff`、`restartCount = s.restartCount + 1`、`hasExited = true`、`lastExitCode = ev.exitCode`、対象スロット `k` が `taskRunning = false ∧ hasExited = true ∧ lastExitCode = ev.exitCode`。
        - `spec.restartPolicy = .never ∧ ev.exitCode ≠ 0` → `phase = .stopping`、`desiredRunning = false`、`restartCount = s.restartCount`、`hasExited = true`、`lastExitCode = ev.exitCode`、対象スロット `k` が `taskRunning = false ∧ hasExited = true ∧ lastExitCode = ev.exitCode`（`.failed` へ射影される）。
        - `(spec.restartPolicy = .never ∨ spec.restartPolicy = .onFailure) ∧ ev.exitCode = 0` かつ他に `taskRunning = true` なスロット `j ≠ k` が存在する → `phase = .running` に留まり、`restartCount`・ユニット代表 `hasExited` / `lastExitCode` / `exitRecordedForCycle`・`backoffAttempt`・他スロットがすべて不変で、対象スロット `k` のみが `taskRunning = false ∧ hasExited = true ∧ lastExitCode = 0` へ変化する。
        - `(spec.restartPolicy = .never ∨ spec.restartPolicy = .onFailure) ∧ ev.exitCode = 0` かつ全 `j ≠ k` が `taskRunning = false`（`WellFormed` より全スロットが終了コード `0` で終了した最後の稼働タスク）→ `phase = .stopping`、`desiredRunning = false`、`restartCount = s.restartCount`、`hasExited = true`、`lastExitCode = 0`、全スロットが `taskRunning = false ∧ hasExited = true ∧ lastExitCode = 0`（`.succeeded` へ射影され、完全逆順解放を経て `.stopped` へ到達する）。
     8. `backoff_resets_after_healthy_run`：`s.phase = .running`・対象スロット `ev.containerIndex` が `taskRunning = true`・`ev.kind = .taskExited`・`s.desiredRunning = true`・`shouldRestart spec.restartPolicy ev.exitCode = true`（再起動を契機づける終了）・`s.startedAtMs + spec.backoffResetMs ≤ ev.nowMs` の下で、`backoffAttempt = 0` および `nextStartAtMs = ev.nowMs + backoffMs spec.backoffBaseMs spec.backoffMaxMs 0` を結論する（非最終の正常終了で `PhaseRunning` に留まる場合、および `PhaseBackoff`・`PhaseStopping`・`PhaseRollingBack` 中の他ピア後始末終了では `backoffAttempt` をリセットしない）。
   - **不変の 1 定理**：`backoff_bounded_and_monotone`。
   - **新設する 3 定理**：
     10. `multi_container_forward_order`：`WellFormed spec s` の下で、`nextStep = .ensureImage idx` なら全 `j < idx` が `imageReady = true`、`nextStep = .createContainer idx` なら全スロットが `imageReady = true` かつ全 `j < idx` が `containerCreated = true`、`nextStep = .startTask idx` なら全スロットが `containerCreated = true` かつ全 `j < idx` が `taskCreated = true` であることを結論する。
     11. `multi_container_reverse_teardown_order`：`WellFormed spec s` かつ `s.phase ∈ {.stopping, .rollingBack, .backoff}` の下で、`nextStep = .termTask idx ∨ .killTask idx` なら全 `j > idx` が `taskRunning = false`、`nextStep = .deleteTask idx` なら全スロットが `taskRunning = false` かつ全 `j > idx` が `taskCreated = false`、`nextStep = .deleteContainer idx` なら全スロットが `taskCreated = false` かつ全 `j > idx` が `containerCreated = false` であることを結論する。一部スロットが既に正常終了して稼働タスクを持たない（`taskRunning = false`）場合や、ロールバックにより一部スロットがタスク未作成（`taskCreated = false`）の場合も、当該スロットが自然にスキップされたうえで本定理がそのまま成立する。
     12. `multi_container_lifecycle_witness`（**非空虚証人定理**）：具体的イベント列を構成し、(a) `containerCount = 2, cniCount = 2` の 2 コンテナ正常起動 → `PhaseRunning` → `EvStopRequested` → `removeNetns` の非自明発火（`applyEvent ≠ s`）→ `PhaseStopped`、(b) コンテナ 0 起動後にコンテナ 1 が `taskStartFailed` → `PhaseRollingBack` → 厳密逆順（`termTask 0` → `deleteTask 0` → `deleteContainer 1` → `deleteContainer 0` → `delCNI 1` → `delCNI 0` → `removeNetns`）→ `PhaseStopped`、(c) `containerCount = 1` の正常起動・停止列、(d) `.never`（または `.onFailure`）の 2 コンテナでコンテナ 0 が `exitCode = 0` で終了した直後に `phase = .running` かつコンテナ 1 が `taskRunning = true` を保ち、続いてコンテナ 1 が `exitCode = 0` で終了すると完全逆順解放（`deleteTask 1` → `deleteTask 0` → `deleteContainer 1` → `deleteContainer 0` → `delCNI 1` → `delCNI 0` → `removeNetns`）を経てリークなしの `PhaseStopped`（`hasExited = true ∧ lastExitCode = 0`）へ到達する列、および (e) `.onFailure` の 2 コンテナでコンテナ 0 が `exitCode = 0` で終了して `phase = .running` に留まった後にコンテナ 1 が非ゼロ（`exitCode = 1`）で終了すると `phase = .backoff`（`restartCount = 1`）へ遷移し、逆順削除とバックオフ待機を経てコンテナ 0 を含む両コンテナが `createContainer 0` → `createContainer 1` → `startTask 0` → `startTask 1` で再起動され `phase = .running`（両スロット `taskRunning = true`）へ復帰する列、のすべてが到達可能であることを証明し、全状態遷移が自明な無変化に退化していないことを機械的に保証する。

2. **DRT・シミュレータ・契約試験・実環境結合試験・差分オラクル**
   - **`node` DRT**（`core/drt/node_drt_test.go`・`spec/Nayutar/Drt/Node.lean`）：ワイヤ形式へ `container_count`・`container_index`・`containers[]` を追加し、1〜4 コンテナの部分失敗、非最終ピアの正常終了（`exitCode = 0` で `PhaseRunning` 維持）、全ピア順次正常終了による完了と逆順解放、一部ピア正常終了後の他ピア失敗による全体再起動（`.onFailure`）および失敗停止（`.never`）、一部ピア正常終了後の `EvStopRequested`、`PhaseBackoff` 中の残存ピア遅延終了で `backoffAttempt` がリセットされないこと、逆順違反イベント、および変異フック（`removeNetnsBeforeContainerClean`・`deleteContainerForwardOrder`・`deleteTaskForwardOrder`・`startTaskOutOfOrder`）の検出を検証する。
   - **`esr` DRT・`k8smap` DRT**：新スキーマと複数コンテナ写像に同期し、既知乖離 0 件を維持する。
   - **`nodesim` 障害注入試験**（`core/node/nodesim`）：2〜4 コンテナの各段部分失敗、`VanishNetnsAfterStart`、非最終ピア正常終了中の継続稼働と全ピア正常終了完了（`.succeeded`）、一部ピア正常終了後の他ピア非ゼロ終了による全コンテナ再起動（`.onFailure`）および失敗停止（`.never`）、一部ピア正常終了後の外部停止要求（`EvStopRequested`）による逆順解放とリーク不在、未許可 `runtimeClass` 拒否、および同一シード 100 回実行での `TraceHash` 完全一致。
   - **CDI 順序契約試験**（`core/node/containerd/adapter_test.go`、通常 `go test ./...` で毎回実行）：`t.TempDir()` に模擬 CDI JSON 仕様（環境変数・マウント・OCI フックを注入するデバイス `nayutar.test/gpu=dev0`）を配置し、`cdi.Configure(cdi.WithSpecDirs(dir))` の下で `BuildSpecOpts` を適用した結果に CDI 由来の環境変数・マウント・フックがすべて残存すること、および未登録デバイスが `node.ErrCDIDeviceUnresolved` で拒否されることを検証する。
   - **実 containerd 結合試験**（`//go:build linux && containerd`、`core/node/containerd_linux_test.go`）：2 コンテナ（`server` `order=10` と `client` `order=20`、`restart = .never`）を同一ユニットで起動し、`server` が `127.0.0.1` で待受、`client` が `127.0.0.1` 経由で接続成功・同一 `eth0` IP を確認して終了コード `0` で終了した時点でもユニットが停止せず `PhaseRunning`（`client` は `.exited` 終了コード `0`、`server` は稼働継続）を維持することを確認したうえで、テストが停止要求（`EvStopRequested`）を発行し、残存する `server` が `SIGTERM` で停止した後に全導出 ID のタスク・コンテナが逆順（`client` → `server`）で削除されスナップショット・IPAM・`netns` が完全解放されることを検証する。あわせて 2 コンテナ双方が `0` で終了して `.succeeded` で完全解放される経路と、後続ピアの非ゼロ終了で稼働中ピアが逆順停止される失敗運命共有経路、ならびに未許可 `runtimeClass` 拒否と実ホスト cgroup v2 検査通過を検証する。
   - **スキーマ・所有権・コントローラ・`k8sdiff` S30**：全 `.schema.lkal` の `lkal schema check`、59B 式連動試験、`ContainerID` 長さ・文字種・衝突耐性試験、`WorkloadUnitScope` / `PlacementUnitScope` 非交・`K201` 試験、`core/sim/clustersim` コントローラ回帰、および `core/k8sdiff` の S30（`unit-lifecycle`）が新スキーマと `ContainerID` で引き続き通ること。
   - **CI 実行まで未検証のまま残る項目**：ユーザーによる保護 Lean ファイルへのパッチ適用後の `lake build`・`check-protected-theorems`・`lake comparator`・`test-comparator-rejections.sh`、CI の `drt.yml`（`node`・`esr`・`k8smap` の 1,000 / 10,000 ケース）、CI の `node-containerd` ジョブ（実 root + `containerd v2.3.7` + 2 コンテナ `127.0.0.1` 疎通）、`govulncheck`（新依存 `tags.cncf.io/container-device-interface v1.1.0` を含む）、および CI 実 `kind` クラスタでの `k8s-diff.yml` S30 実行（[[0048]]）。

### 9. 移行とスキーマ版の扱い

- 本番データおよび永続済みの運用クラスタは存在しないため、旧 `spec/template` に対する二重スキーマ互換層や自動変換シムは設けない。
- `config/dev.lkal` と `config/dev.schema.lkal` は開発用 3 ノード `etcd` 宣言のみを含むため変更不要である（`config/dev.lkal:1-11`）。
- リポジトリ内の開発・試験フィクスチャ、`core/work`・`core/controller`・`core/wire`・`core/k8smap`・`core/sim/clustersim`・`core/node`・`cmd/lk-node`・`core/k8sdiff`（S30 を含む）は実装ストリーム単位で一括移行する。
- [[0027]] 決定 5 および [[0088]] に従い、`unit.schema.lkal`・`workload.schema.lkal`・`node.schema.lkal` はいずれも `0.2`（`0.2.0`）へ版上げする。`Objects` の `Get` / `Delete` はスキーマに依存しないため、仮に開発用 `etcd` に旧 `0.1` 形式の残存オブジェクトがあっても読み出し・削除が可能であり、`Create` / `Update` / `Patch` / `Apply` / `Prune` は新 `0.2` スキーマで fail-closed 検証する。

## 根拠（調査結果・出典）

1. **containerd v2.3.7 モジュールキャッシュの一次コード事実**（`go.mod:9` の `github.com/containerd/containerd/v2 v2.3.7`）：
   - `github.com/containerd/containerd/v2@v2.3.7/defaults/defaults.go:36`：`DefaultSandboxer = "shim"`。
   - `github.com/containerd/containerd/v2@v2.3.7/plugins/sandbox/controller.go:154-168`：`"shim"` コントローラは Shim クライアントに `svc.CreateSandbox` を呼ぶ。
   - `github.com/containerd/containerd/v2@v2.3.7/cmd/containerd-shim-runc-v2/task/service.go:290-292`：`containerd-shim-runc-v2` の `RegisterTTRPC` は `taskAPI.RegisterTTRPCTaskService` のみを登録し、Sandbox サービスを持たない。
   - `github.com/containerd/containerd/v2@v2.3.7/client/sandbox.go:156`：`Client.NewSandbox` は `CreateOpt` なしで `SandboxController(sandboxer).Create(ctx, newSandbox)` を呼ぶため、`NetNSPath` を渡せない。
   - `github.com/containerd/containerd/v2@v2.3.7/internal/cri/config/config.go:69-71`：`"podsandbox"` コントローラは `internal/cri` 配下であり CRI プラグインを要する。
   - `github.com/containerd/containerd/v2@v2.3.7/cmd/containerd-shim-runc-v2/manager/manager_linux.go:67-70,206-231` および `cmd/containerd-shim-runc-v2/task/service.go:366,608-622`・`core/runtime/v2/shim.go:502-531`：`io.containerd.runc.v2.group` アノテーションは CRI 非依存で同一ユニットのコンテナを 1 つの `containerd-shim-runc-v2` へ集約でき、`len(s.containers) > 0` の間は `Shutdown` が Shim を終了させず、各コンテナが独立した TTRPC クライアントとバンドルを安全に解放できる。
   - `github.com/containerd/containerd/v2@v2.3.7/pkg/identifiers/validate.go:34-43`・`core/metadata/containers.go:324`・`core/runtime/v2/bundle.go:51`：containerd のコンテナ ID は最大 76 バイトかつ `^[A-Za-z0-9]+(?:[._-](?:[A-Za-z0-9]+))*$`（連続区切り文字不可）を強制する。
   - `github.com/containerd/containerd/v2@v2.3.7/pkg/cdi/oci_opt.go:31-55` および `go.mod:94`：`WithCDIDevices` は `tags.cncf.io/container-device-interface v1.1.0` の `cdi.Refresh()`・`cdi.InjectDevices(s, devices...)` を呼び、後続の `oci.SpecOpts` が環境変数・マウント・フックを初期化・上書きしないことを明示的に要求している。
   - `github.com/containerd/cgroups/v3@v3.1.3/utils.go:37,54-75`（`go.mod:25` の間接依存）：unified cgroup v2 の判定は `unix.Statfs("/sys/fs/cgroup", &st)` の `st.Type == unix.CGROUP2_SUPER_MAGIC` で行う。

2. **リポジトリ内の一次コード事実**：
   - 現行スキーマと所有権：`core/work/unit.schema.lkal:4,34-164`、`core/work/workload.schema.lkal:4,34-152`、`core/work/schemas.go:110-128,236-289`、`core/work/bridge.go:18-173`、`core/work/workload_name_bound_test.go:86-93`（59B 式）。
   - 名前の文法：`core/store/keyspace/validate.go:23-63`（要素内の `--` を許容）、`core/node/netns/validate.go:18-37`（`netns` 名 1..63 バイト）。
   - ノード実行系：`core/node/node.schema.lkal:4,134-229`、`core/node/config.go:69-87,173-281`、`core/node/interfaces.go:28-67`、`core/node/runner.go:212-328`、`core/node/lifecycle/lifecycle.go:45-217,279-690`、`core/node/containerd/adapter.go:40-49,206-283`、`core/node/nodesim/sim.go:32-92,226-333,352-521`、`cmd/lk-node/main.go:21-42,109-221`。
   - コントローラと保護 Lean モデル：`core/controller/scope.go:551-600`、`core/controller/workload.go:44-252`、`core/controller/rank.go:49-347`、`spec/Nayutar/Node.lean:1-409`、`spec/Nayutar/Statements/Node.lean:1-104`、`spec/Nayutar/Esr.lean:424,477-510,636-780,1181-1258,1379-1411`、`spec/Nayutar/Statements/Esr.lean:1-170`、`spec/Nayutar/Statements/K8sMap.lean:1-76`、`spec/comparator.json:74-117`。
   - KRM 変換と S30：`core/k8smap/codec_krm.go:525-655,729-822,1610-1699,1998-2154,2280-2325`、`core/k8smap/codec_envelope.go:210-430`、`core/k8smap/validate.go:41-46,702-732`、`core/k8sdiff/lknode_k8sdiff_test.go:74-120,315-416,442-481`、`core/k8sdiff/scenarios_k8sdiff_test.go:3631-3682`。
   - 効果境界：`core/boundaries_test.go:200-213,302-350,876-940`（`golang.org/x/sys/unix` 禁止と `productionEffectAdapters` 隔離、および `core/node/netns/netns_linux.go:887` の先例）。
   - LKAL v0.2 メタスキーマ：`github.com/Kaikei-e/LKAL@v0.2.0/schema/meta.lkal:83,95-102`（`.map` の `min-entries`・`max-entries`・`unique-by`、`.list` の `unique`）。
   - 開発環境設定：`config/dev.lkal:1-11`（`etcd` 宣言のみ）。

3. **外部一次資料（Web 検証済み）**：
   - CNCF Container Device Interface（`tags.cncf.io/container-device-interface/pkg/cdi`、`cdi.Configure`・`cdi.WithSpecDirs`・`cdi.InjectDevices`、および v1.1.0 で 1 文字 vendor/class `"a/b=c"` の `name[1:0]` 添字参照パニックを回避しつつ 500,000 文字列差分で一致確認した `parser.IsQualifiedName` 相当文法）：`https://pkg.go.dev/tags.cncf.io/container-device-interface/pkg/cdi` および `https://github.com/cncf-tags/container-device-interface`（2026-12-06 確認）。
   - Linux カーネル公式 cgroup v2 ドキュメント（単一統合階層、`cgroup2` マジック番号 `0x63677270`、`cgroup.controllers` インタフェースファイル）：`https://docs.kernel.org/admin-guide/cgroup-v2.html`（2026-12-06 確認）。

## 検討した代替案

1. **`work.nayutar/unit` に `spec/template` を残し、別欄としてサイドカーマップ（`spec/sidecars` 等）を追加する案（棄却）**
   - 既存テストと `Esr.lean` の書き換え量を減らせるが、主コンテナとサイドカーという不要な非対称性を中核データモデルへ固定し、[[0001]]・本 ADR の「対等な複数コンテナ」原則に反する。また `Pod.spec.containers` の対等な配列との 1 対 1 写像も歪むため棄却した。

2. **`runc` 向けに TTRPC Sandbox サービスを実装する独自 Shim を自作・保守する案（棄却）**
   - containerd の `client.NewSandbox` を `runc` で強制的に通せるが、[[0001]] 前提 4（既存データプレーン資産を活用し作り直さない）に反し、`runc` アップストリームと乖離した独自 Shim バイナリの保守・セキュリティ追従負担を抱え込むため棄却した。

3. **containerd の CRI プラグインと `podsandbox` コントローラを有効化して利用する案（棄却）**
   - [[0014]] で退けた CRI と `PodSandbox` 抽象への回帰であり、`internal/cri` の内部実装に結合することになるため棄却した。

4. **CDI デバイス名文字列（`vendor/class=name`）をクラスタの `work.nayutar/unit` スキーマへ直接追加する案（棄却）**
   - クラスタ API へノード局所の物理デバイス名（例：`nvidia.com/gpu=0`）が漏れ出し、[[0078]] が定める構造化デバイス要求とスケジューラによる割当・CDI 写像の責務境界を破壊するため棄却した。CDI 名はノード側（`node.schema.lkal` と `core/node.ContainerSpec`）に限定する。

5. **コンテナ起動順をコンテナ名の辞書順または LKAL リストで表す案（棄却）**
   - 辞書順では利用者が起動・停止順序を制御できず、KRM `Pod.spec.containers` の配列順も往復保存できない。LKAL リストはスカラー専用でありレコード要素を持てない。したがって既存の [[0011]]・[[0028]] 順序付きレコード集合（`unique-by = ["order"]`）を採用した。

6. **稼働中ピアコンテナの終了時ライフサイクル候補の比較（3 案を比較し (b) を採用）**
   - **(a) 最初に終了した 1 コンテナでユニット全体を決める案（旧草案・棄却）**：正常終了（`0`）でも即座に他ピアを停止してユニット全体を終了する案は、対等なピア間に「主コンテナ」が無いにもかかわらず最初に終了した 1 つの結果でユニット全体の成否を決めてしまう。結果として、コンテナ A が `0` で終了した直後にコンテナ B が `SIGTERM` の `143` で強制終了されてもユニットが `.succeeded` と報告される不自然な挙動を生み、また 1 回限りで終了するピアと同居する稼働ピアも道連れに止められてしまうため棄却した。
   - **(b) 失敗だけ運命共有する案（採用）**：再起動対象の終了と非ゼロ失敗終了のみをユニット全体で運命共有し、再起動しない正常終了（`.never` / `.onFailure` の `0`）では他ピアを止めず全ピアが `0` で終了したときのみ `.succeeded` とする。対等ピアの成功定義と Kubernetes Pod の正常終了フェーズに一致し、再起動・ティアダウンをユニット単位に保つことで厳密な正順起動・逆順解放（LIFO）も維持できる。
   - **(c) Kubernetes と同じくコンテナごとに独立再起動する案（棄却）**：1 コンテナ終了時に他コンテナを止めず当該コンテナのみを個別バックオフで再起動する案は、稼働中に複数コンテナの起動と停止が任意に交錯するため、「正順起動・逆順解放」という厳密 LIFO 契約がユニットの初回起動時と最終終了時にしか成立しなくなるという設計上の理由により棄却した（個別コンテナ独立再起動・init コンテナ・常駐補助コンテナ印が必要になった場合は後続 ADR で扱う）。

7. **`work.nayutar/workload` で `spec/template` を廃止し `spec/containers`・`spec/runtimeClass` を `workload/spec` 直下へ平坦化する案（棄却）**
   - ワークロード固有の制御欄（`replicas`）と各子 `unit` へ転写される実行仕様が混在し、将来のテンプレート差分管理やテンプレート単位のメタデータ拡張を阻害する。`workload/spec/template` を `def "unit-template"` として残し、子 `unit` 側では `spec/containers`・`spec/runtimeClass` 等へ展開する形がモデル上もっとも自然である。

8. **containerd コンテナ ID を `<unitID>-<containerName>` の単純連結にする案（棄却）**
   - 63B＋1B＋63B＝127B で containerd の 76B 上限（`pkg/identifiers/validate.go:35`）を超過し、`--` を含む `unitID` で正規表現違反となり、`("a-b","c")` と `("a","b-c")` の衝突も生じる。`slug + sha256(unitID + "\x00" + containerName)[:16]` により最大 54B・文法保証・無衝突を満たす。

9. **`io.containerd.runc.v2.group` を使わずコンテナごとに独立 Shim プロセスを起動する案（棄却）**
   - コンテナ数に比例して `containerd-shim-runc-v2` プロセスと常駐メモリが増える。`io.containerd.runc.v2.group` は containerd 標準の非 CRI 機能であり、部分削除時も残存コンテナがある間は Shim が維持されるため、`io.containerd.runc.v2` 実行時に限って採用した。

10. **cgroup v2 起動前検査を `/sys/fs/cgroup/cgroup.controllers` の存在確認のみで行う案（棄却）**
    - ファイル存在確認だけでは hybrid 構成や偽ディレクトリと真の `cgroup2` 統合階層を確実に区別できない。`unix.Statfs` の `CGROUP2_SUPER_MAGIC` 検査と `cgroup.controllers` 読取検査の二段を専用アダプタ `core/node/cgroup` 経由で行うことで確実性と `core/boundaries_test.go` 境界の両方を満たす。

## 影響とトレードオフ

- **得るもの**：
  - CRI を持ち込まずに、1 `unit`＝1 共有 `netns`・対等な複数ピアコンテナ・厳密な LIFO 起動／部分失敗ロールバック／終了・ノード側 `runtimeClass` 許可リスト・ノード側 CDI 注入・cgroup v2 起動前検査を一貫した設計とオラクル（Lean 4・DRT・`nodesim`・CDI 契約試験・実 `containerd` 結合試験）の下で実現できる。
  - `work.nayutar/unit` から単一コンテナ前提と主／従非対称が消え、`core/k8smap` でも複数コンテナの `Pod` / `ReplicaSet` と `runtimeClassName` を無損失で往復できるようになる。
  - `node.ContainerID` により、[[0071]] の 59B / 63B 境界を保ったまま containerd の 76B・連続区切り禁止制約と衝突耐性を同時に満たせる。

- **失うもの・書き換えコスト**：
  - `spec/template` の廃止と `0.2` スキーマ化により、`core/work`・`core/controller`・`core/wire`・`core/k8smap`・`core/sim/clustersim`・`core/node`・`cmd/lk-node`・`core/k8sdiff`（S30 を含む）の既存コードと試験フィクスチャを広く更新するコストが発生する。
  - ユーザー所有の Lean ファイル 5 本（`spec/Nayutar/Node.lean`・`spec/Nayutar/Statements/Node.lean`・`spec/comparator.json`・`spec/Nayutar/Esr.lean`・`spec/Nayutar/K8sMap.lean`）に対して、エージェントが準備するリポジトリ外パッチのユーザーレビュー・適用作業が必要になる。
  - `go.mod` に外部依存 `tags.cncf.io/container-device-interface v1.1.0` が 1 モジュール増える（`govulncheck` 対象）。
  - 失敗だけ運命共有とするユニット単位再起動モデルの採用により、単一ユニット内で片方のコンテナだけを生かしたまま他方を独立再起動する用途に加え、バッチ処理ピアと常駐補助コンテナ（プロキシ・ログ転送等）を同居させてバッチ終了だけでユニットを自動完了させる用途は本 ADR の範囲外となる（常駐補助コンテナが稼働し続ける限りユニットは `PhaseRunning` に留まり自動完了しない）。常駐補助コンテナの明示印、init コンテナ、およびコンテナ単位の独立再起動はいずれも後続 ADR で扱う。

- **引き受けるリスクと後続への先送り**：
  - Linux User Namespaces と稼働中コンテナの in-place 資源更新（[[0077]] 決定 4）、非 `runc` の `client.NewSandbox` 対応 Shim v2 ランタイム（[[0077]] 決定 2）、クラスタ側の構造化デバイス要求とスケジューラ連携（[[0078]]）、ノード対応ランタイムの `/sys/nodes/*` への反映、ならびに常駐補助コンテナ印・init コンテナ・コンテナ単位独立再起動はいずれも本 ADR の範囲外とし、後続の実現 ADR で扱う。
  - `core/k8smap` ではユニット単位 `spec/refs` の制約上、複数コンテナ時の `env[].valueFrom` / `envFrom` は `ErrUnsupportedFeature` となる。コンテナ別 `refs` が必要になった場合は別 ADR で拡張する。
  - `cdi.Configure(cdi.WithSpecDirs(...))` は CNCF CDI パッケージ既定のグローバルレジストリを変更するため、並列実行する CDI 契約試験ではシリアライズまたは独立キャッシュ方針に留意する必要がある。

- **今後の検証ゲート**：
  - 本 ADR 承認後の実装では、各ストリームで `lkal schema check`、`go vet ./...`、`go test -race ./...`（`core/boundaries_test.go`・CDI 順序契約試験・`nodesim` 100 回再現・`clustersim` を含む）、ユーザーパッチ適用後の `(cd spec && lake build)`・`check-protected-theorems`・`(cd spec && lake comparator)`・`test-comparator-rejections.sh`、CI の `drt.yml`（`node`・`esr`・`k8smap`）、CI の `node-containerd`（2 コンテナ `127.0.0.1` 疎通と完全解放）、`govulncheck`、および CI 実クラスタでの `k8s-diff.yml` S30 を通過させる。

## 関連ADR

- [[0077]]：本 ADR が実現する上位の設計決定。決定 1 の `client.NewSandbox` を `runc` 向けにノードアダプタ抽象へ明示的に読み下げ、決定 2〜4 の第 1 段階を実現し、決定 5（NRI 不採用）を維持する。
- [[0014]]：CRI 非経由と containerd 2.3 LTS 固定の前提をそのまま維持する。
- [[0031]]：単一コンテナの 3 層 `core/node`・純粋ライフサイクル核・実 containerd 結合試験の実現を、対等な複数コンテナ・ランタイム許可リスト・CDI・cgroup v2 検査へ拡張する。
- [[0037]]：`work.nayutar/workload` と `work.nayutar/unit` の最小スキーマと部分木分離を、対等コンテナ集合 `spec/containers` と `0.2` スキーマへ更新する。
- [[0027]]：LKAL v0.2 スキーマの検証・既定値補完・`KindSchema` 契約および `Get`/`Delete` 非依存の運用規則に従う。
- [[0028]]：`spec/containers` の順序表現として順序付きレコード集合（`unique-by = ["order"]`・`orderedset.Entries` / `FromKeyedSlice`）を用いる。
- [[0051]]：コントローラ SDK の `InScope` と `WorkloadControllerScope` / `UnitPlacementControllerScope` の非交所有権契約を 9 規則の `WorkloadUnitScope` へ更新して維持する。
- [[0052]]：`Objects.Apply` の `CreateOnly: true` 前提条件を新 `unit` スキーマでもそのまま維持する。
- [[0071]]・[[0088]]：`workload` 名の 59 バイト上限と子 `unit` 名・`netns` 名の 63 バイト上限の式を不変のまま維持し、`node.ContainerID` で containerd 76 バイト上限へ収める。
- [[0040]]・[[0047]]：KRM ↔ LKAL パス写像の無損失／明示拒否・`krmDefaults` 原則を複数コンテナと `runtimeClassName` へ拡張する。
- [[0042]]：`Statements` から推移的に import される `Node.lean`・`Esr.lean`・`K8sMap.lean` のユーザー所有保護とパッチ適用手順に従う。
- [[0032]]：cgroup v2 起動前検査の OS 境界隔離（`core/node/cgroup` と `core/boundaries_test.go`）の基盤である。
- [[0084]]：Kubernetes 差分オラクルの S30（`lk-node` 実 containerd 実行）を新スキーマ・新 `ContainerID` で維持する。
- 関連する後続・周辺 ADR（本 ADR の `depends-on` ではない）：[[0094]]（全コンテナ集合置換の停滞を解消する原子的 apply-and-prune 入口）、[[0078]]（クラスタ側構造化デバイス要求とスケジューラからの CDI 写像）、[[0033]]・[[0034]]（`node.schema.lkal` の `tenant`/`netpol` 検証を維持）、[[0048]]（`k8s-diff.yml` 実クラスタ未検証の扱い）。
