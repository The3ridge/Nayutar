---
title: ワークロードのマウント種別・オプション・ホストパスをテナント別ノード許可リストと openat2 検証で制限し k8smap の hostPath 写像を廃止する
status: accepted
date: 2026-12-13
depends-on: ["0005", "0006", "0016", "0020", "0022", "0031", "0033", "0037", "0040", "0042", "0047", "0089", "0095", "0101", "0118"]
---

# 0127: ワークロードのマウント種別・オプション・ホストパスをテナント別ノード許可リストと openat2 検証で制限し k8smap の hostPath 写像を廃止する

## コンテキスト

2026-12-13 のレビューにより、Nayutar のワークロードコンテナに指定する `mounts` 欄について、スキーマ・アドミッション・ノード橋渡し・ノード設定・`containerd` アダプタ・`k8smap` の全層で種別・オプション・ホストパスを制限する検査が欠落していることが確認された。

現行実装の具体的な欠落は次の 6 箇所に及ぶ。

1. **埋め込みスキーマの無制限定義**：`core/work/unit.schema.lkal:8-32,193-202`・`core/work/workload.schema.lkal:8-32,193-202`・`core/node/node.schema.lkal:29-53,366-375` の `def "mount"` は `source`・`destination`・`type`・`options` を非空文字列（リスト）としてのみ制約し、`mounts` の件数上限も `options` の項目数上限も持たない。任意のファイルシステム種別（`proc`・`sysfs`・`devtmpfs`・`cgroup2`・`overlay`・`nfs`・`none` 等）や任意のオプション（`suid`・`dev`・`rbind`・`rshared` 等）がスキーマを通過する。
2. **制御面アドミッションの未検査**：`core/work/admission.go:254-272` の `validateContainersAdmission` は `envRefs`・`projectedMounts`・`ports` を検査するが、`mounts` の種別・ソース・宛先・オプションを一切検査しない。
3. **ノード橋渡しの最小検査のみ**：`core/work/bridge.go:116-138` の `ToNodeUnitWithDevices` は `destination` が `/` 以外の正規絶対パスであることと `type == "bind"` の `source` が正規絶対パスであることだけを確かめ、`/` や `/etc`・`/run/containerd/containerd.sock` を含む任意のホストパス、`type`、`options` をそのまま `node.Mount` へ通す。
4. **ノード設定・許可リストの不在**：`core/node/config.go:450-483` の `decodeUnitContainer` も同じ最小パス整形検査のみを行い、`core/node/node.schema.lkal` にはホストバインドの許可リストも `tmpfs` の容量上限も存在しない。
5. **`containerd` アダプタの無検証透過と `Tenant` 欠落**：`core/node/interfaces.go:115-128` の `node.ContainerSpec` は `Tenant` を運ばず、`core/node/runner.go:279-292` も `r.unit.Tenant` を `CreateContainer` へ渡していない。`core/node/containerd/adapter.go:408-423` の `CreateContainer` は `ResolveRuntime` と `precheckCDIDevices` のみを事前検査し、`BuildSpecOpts`（`core/node/containerd/adapter.go:345-360`）が `spec.Mounts` の `Source`・`Destination`・`Type`・`Options` を `oci.WithMounts` へそのまま転送する。
6. **`core/k8smap` による無制限な `hostPath` 往復写像**：`core/k8smap/codec_krm.go:746-798,1340-1413`・`core/k8smap/codec_envelope.go:418-445` および `spec/Nayutar/K8sMap.lean:2276-2340,1399-1413,1803-1807` は、Kubernetes の任意の `spec.volumes[*].hostPath.path` を `mounts` へそのまま写像している。

Nayutar のマルチテナント隔離は、ストアのテナント最上位キー空間（[[0006]]・[[0022]]）、単一クラスタ上のテナント別接頭辞・テナントビュー（[[0005]]・[[0020]]）、およびテナント別 Linux ブリッジと既定拒否 `nftables`（[[0016]]・[[0033]]）によって成り立っている。コンテナ 1 つがホストの `/`・`/etc`・`/run/containerd/containerd.sock`・他テナントのディレクトリや `rshared` マウント伝播を自由に指定できる状態は、これら全層のテナント隔離およびホスト境界を即座に破る。

承認済みの [[0037]]・[[0089]] は `def "mount"` を無制限のまま残し、[[0031]] は `oci.WithMounts` へ透過転送する設計であり、提案中の [[0117]]（`volumeMounts` / `spec/volumes`）および [[0120]]（`securityPolicy`）も低水準 `mounts` の許可リストを持たない。本 ADR は既存 ADR の本文を書き換えず、`depends-on` による条項単位の改定として低水準 `mounts` の許可集合・ノード側テナント別ホストパス許可リスト・fail-closed 再検査・`k8smap` の `hostPath` 扱いを定める。

## 決定

> **注記（実装状況）**：本 ADR は採択（`accepted`）済みであり、決定 1〜5 すべて実装・検証済みである。決定 4・5.3 は `core/k8smap/codec_krm.go`（`:749-763`）・`core/k8smap/codec_envelope.go`（`:392-393`）・`core/k8smap/types.go`・`core/k8smap/validate.go`・`core/k8smap/hostpath_test.go`（`TestADR0127HostPathFromKRM`・`TestADR0127MountsToKRM`）および既存試験（`k8smap_test.go`・`multicontainer_test.go`・`boundary_v03_test.go`）、`spec/Nayutar/K8sMap.lean`（`mountSchemaOk:948`・`hostPath` 分岐 `:2262`）・`spec/Nayutar/Proofs/K8sMap.lean`・`core/drt/k8smap_drt_test.go` を同期更新し、`(cd spec && lake build)` 成功、`go test -tags drt -run K8sMap ./core/drt/` 合格（1000 ケース、壊れた実装 27/27 件を検出）、他 12 DRT スイート合格、`check-protected-theorems` 合格、`(cd spec && lake comparator)` の `"Your solution is okay!"` 出力を確認済みである（`spec/Nayutar/Statements/K8sMap.lean` と `spec/comparator.json` は無変更）。

**コンテナの低水準 `mounts` を `"bind"` と `"tmpfs"` のみに制限し、既定で安全（`nosuid`・`nodev` 強制、既定 `noexec`、バインド既定 `ro`、伝播オプション全面禁止＋非再帰 `"bind"`・`"rprivate"` 合成、コンテナ内 `tmpfs` 合計容量上限）かつホストバインド既定拒否（ノード設定 `mountPolicy.allowedHostPaths` によるテナント別・互いに素なプレフィックス許可リスト＋`openat2` 検証）とし、スキーマ・制御面アドミッション・ノード橋渡し・ノード `CreateContainer` 前の 4 層で fail-closed に強制する。あわせて `core/k8smap` の `hostPath` を [[0047]] の未対応機能 `(b)` へ改める。**

本決定は、[[0037]] 決定 2・3、[[0089]] 決定 2・5・6、[[0031]] 決定 3、[[0040]] 決定 2、および [[0047]] 決定 1・2 を条項単位で改定し、[[0118]] 決定 1 の宛先重複検査を `mounts` との接頭辞非重複へ強化する。

### 1. 許可するマウント種別・オプション集合・強制既定値・禁止伝播

1. **許可するマウント種別は `"bind"` と `"tmpfs"` の 2 種のみとする。**
   - 永続ストレージおよび一時ディスク／メモリボリュームは [[0117]] の `spec/volumes`＋`volumeMounts` 経路で扱い、Secret／ConfigMap のファイル射影は [[0118]] の `projectedMounts` 経路で扱う。低水準 `mounts` に `proc`・`sysfs`・`devtmpfs`・`cgroup`・`cgroup2`・`overlay`・`bpf`・`debugfs`・`tracefs`・`securityfs`・`nfs`・`fuse`・`none` ほか一切のファイルシステム種別を許可しない。
   - LKAL-JSON ワイヤ表現およびスキーマ既定値との整合のため、`def "mount"` の `type` は `.string`（`default = "bind"`）を維持し、LKAL v0.3 の `pattern = "bind|tmpfs"` で 2 値に閉じる（[[0095]]）。
2. **ワークロードが宣言できる `options` は閉じた許可集合に限定し、禁止オプションと全伝播オプションを全面拒否する。**
   - **共通で無条件に禁止するオプション**：`suid`・`dev`・`rbind`・`bind`・`shared`・`rshared`・`slave`・`rslave`・`unbindable`・`runbindable`・`private`・`rprivate`・`remount`・`move`、および下記の許可集合に含まれないすべての文字列（伝播モードはワークロードに選ばせず、ノードが常に `"rprivate"` を強制合成する）。
   - **`type = "bind"` の宣言可能オプション許可集合**：`{"ro", "rw", "noexec", "exec", "nosuid", "nodev"}`。
     - 排他対 `("ro", "rw")`・`("noexec", "exec")` の同時指定は拒否する。
     - **強制既定値と緩和条件**：
       - `nosuid`・`nodev` は全バインドマウントに**無条件強制**する。
       - `ro`（読み取り専用）を**既定**とする（`"ro"`・`"rw"` 省略時は `"ro"` を適用）。`"rw"` の指定は、一致したノード側許可エントリが `readOnly = false` を明示している場合に限り許可する。
       - `noexec` を**既定**とする（`"noexec"`・`"exec"` 省略時は `"noexec"` を適用）。`"exec"` の指定は、一致したノード側許可エントリが `allowExec = true` を明示している場合に限り許可する。
     - **OCI への正規化合成**：ノードはワークロードの `options` 文字列列をそのまま転送せず、検査通過後に新規スライスとして `["bind", "rprivate", "nosuid", "nodev", (<noexec または exec>), (<ro または rw>)]` を合成する。非再帰 `"bind"`（`"rbind"` 不使用）により許可ディレクトリ配下のサブマウント露出を防ぎ、`"rprivate"` によりホストおよび他コンテナとのマウント伝播を完全に遮断する。
   - **`type = "tmpfs"` の宣言可能オプション許可集合**：`{"ro", "rw", "noexec", "exec", "nosuid", "nodev"}` に加え、最大 1 件ずつの `size=<正の10進バイト整数>`（先頭 `0`・符号禁止の `[1-9][0-9]*`、`1048576`［1 MiB］〜`68719476736`［64 GiB］）および `mode=0[0-7]{3}`（setuid/setgid/sticky ビット不可）。値が異なる複数の `size=` または `mode=` の重複指定も拒否する。
     - `source` は定数 `"tmpfs"` のみを許可する（ホストパスの偽装を拒否）。
     - 排他対 `("ro", "rw")`・`("noexec", "exec")` の同時指定は拒否する。
     - **強制既定値と緩和条件**：`mountPolicy.allowTmpfs == false` のときはすべての `tmpfs` マウントを `ErrMountPolicyDenied` で拒否する。許可時は `nosuid`・`nodev` を無条件強制、`noexec` を既定（`"exec"` はノード設定 `mountPolicy.allowTmpfsExec == true` のときのみ許可）、アクセス権は既定 `"rw"`（`"ro"` 指定可）、`mode` 省略時は `mode=0755`、`size` 省略時は `mountPolicy.defaultTmpfsSizeBytes`（既定 64 MiB）を補う。**単一 `tmpfs` の `size` および同一コンテナ内全 `tmpfs` の実効サイズ合計**が `mountPolicy.maxTmpfsSizeBytes`（既定 256 MiB）を超える場合はオーバーフロー安全加算で検出し、`ErrMountPolicyDenied` で拒否する（1 コンテナ最大 32 件の `tmpfs` によるメモリ増幅を防ぐ）。
     - **OCI への正規化合成**：`["nosuid", "nodev", (<noexec または exec>), (<ro または rw>), "size=<bytes>", "mode=<mode>"]` を合成して `oci.WithMounts` へ渡す。
3. **宛先 `destination` とソース `source` の静的制約**
   - `destination` は NUL バイトを含まない正規絶対パス（`path.Clean(d) == d`、`strings.HasPrefix(d, "/")`、`d != "/"`、長さ `1..4096`）とし、さらにコンテナ内カーネル／ランタイム擬似ツリー `/proc`・`/sys`・`/dev`（完全一致および `/proc/`・`/sys/`・`/dev/` 接頭辞配下）を無条件拒否する。
   - **宛先の接頭辞非重複（[[0118]] 決定 1 の強化）**：同一コンテナ内の任意の 2 つの `mounts` 間、および `mounts` と `projectedMounts`（[[0118]]、`core/work/admission.go:299-365`）・`volumeMounts`（[[0117]]）の間では、完全一致だけでなく**パス境界上の親子包含（`a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")`）をすべて拒否する**（書き込み可能バインドマウント配下への入れ子マウントによるホスト側ディレクトリ生成・シンボリックリンク干渉および順序依存シャドーイングを防ぐ。`projectedMounts` 同士の入れ子は [[0118]] のまま維持する）。この規則は制御面（`core/work/admission.go`）とノード純粋評価核（`core/node/mounts.go`）の双方で強制する。
   - `type = "bind"` の `source` は NUL バイトを含まない正規絶対パス（`path.Clean(s) == s`、`s != "/"`、長さ `1..4096`）とし、静的禁止ホストシステム領域（`/`、および完全一致・配下の `/proc`・`/sys`・`/dev`・`/etc`・`/run`・`/var/run`・`/boot`・`/root`・`/usr`・`/bin`・`/sbin`・`/lib`・`/lib64`・`/var/lib/containerd`・`/var/lib/nayutar`・`/var/lib/etcd`）を全層で無条件拒否する。

### 2. ノード側ホストパス許可リスト・テナント分離・`openat2` によるパス解決

1. **ノード設定 `core/node/node.schema.lkal` への `mountPolicy` 追加（既定でホストバインド全面拒否）**
   - [[0089]] の `runtimes` 許可リストと同じ設計原則に従い、`core/node/node.schema.lkal` の `root` に任意の `field "mountPolicy" { use = &def/mount-policy }` を追加する（`unit`・`workload`・`node` の 3 スキーマは既存の `0.3` / `0.3.0` のまま更新し、`0.4` / `0.4.0` への版上げは [[0120]] に委ねる）。
   ```lkal
   def "allowed-host-path" {
     type = .record
     field "pathPrefix" {
       type = .string
       required = true
       min-length = 2
       max-length = 4096
     }
     field "tenant" {
       type = .string
       required = true
       min-length = 1
       max-length = 63
       pattern = "[a-z0-9]([a-z0-9-]*[a-z0-9])?"
     }
     field "readOnly" {
       type = .bool
       default = true
     }
     field "allowExec" {
       type = .bool
       default = false
     }
   }

   def "mount-policy" {
     type = .record
     field "allowedHostPaths" {
       type = .map
       min-entries = 1
       max-entries = 64
       key {
         min-length = 1
         max-length = 63
         pattern = "[a-z0-9]([a-z0-9-]*[a-z0-9])?"
       }
       value { use = &def/allowed-host-path }
     }
     field "allowTmpfs" {
       type = .bool
       default = true
     }
     field "allowTmpfsExec" {
       type = .bool
       default = false
     }
     field "defaultTmpfsSizeBytes" {
       type = .int
       default = 67108864
       min = 1048576
       max = 1073741824
     }
     field "maxTmpfsSizeBytes" {
       type = .int
       default = 268435456
       min = 1048576
       max = 68719476736
     }
     non-decreasing "tmpfs-size" = ["defaultTmpfsSizeBytes", "maxTmpfsSizeBytes"]
   }
   ```
   - `mountPolicy` 省略時（LKAL v0.3 の `schema.Complete` は省略親レコードを生成しない）のノード実効既定値は、**`allowedHostPaths` 空（全ホストバインド拒否）**、`allowTmpfs = true`、`allowTmpfsExec = false`、`defaultTmpfsSizeBytes = 64 MiB`、`maxTmpfsSizeBytes = 256 MiB` とする。Go 型（`node.Config.MountPolicy`・`containerd.Config.MountPolicy`）はポインタ `*node.MountPolicy`（`nil` 時に `DefaultMountPolicy()` を適用し、明示指定時の `AllowTmpfs = false` と区別する）とし、構造体ゼロ値による意図せぬ既定値崩れを防ぐ。
2. **テナント別スコープと異テナント間プレフィックス完全非重複**
   - `node.ContainerSpec`（`core/node/interfaces.go:115-128`）に **`Tenant string`** 欄を追加し、`Runner.Run`（`core/node/runner.go:279-292`）が `r.unit.Tenant` を必ず設定する。また `cmd/lk-node/main.go:92-98`（`buildRealAdapters`）は `cfg.MountPolicy` を必ず `containerd.Config` へ渡し、`core/node/nodesim.World`（`core/node/nodesim/sim.go:420-460`）も `MountPolicy` を保持して `CreateContainer` で `node.EvaluateMounts` を強制する。
   - `allowedHostPaths` の各エントリは単一の有効なテナント名（`keyspace.ValidateTenant`、[[0022]]）へ束縛する（ワイルドカード `"*"` は設けない）。
   - `unit.Tenant == ""`（スタンドアロン無テナント実行、または `Tenant` 欠落）のコンテナは、いかなる `bind` マウントも `ErrMountPolicyDenied` で fail-closed 拒否する。これにより `Tenant` の伝達漏れが許可リスト迂回へ転じる経路を型水準で断つ。
   - **異テナント間の非重複不変条件およびノード基盤ディレクトリ除外**：`DecodeConfig` および `containerd.NewWithClient`（`containerd.New` から呼ばれる共通入口）は、異なるテナント `t1 != t2` に属する任意の 2 エントリ `P1`, `P2` について、`P1 == P2` または一方が他方のパス境界上の祖先（`strings.HasPrefix(P2, P1+"/")` 等）である場合、fail-closed でエラーを返す（[[0033]] のテナント間 CIDR 非重複不変条件と同一の隔離原則）。また各 `pathPrefix` 自身も決定 1.3 の静的禁止ホストシステム領域に該当してはならず、`DecodeConfig` ではノード設定自身の `containerd.socket` 親ディレクトリ・`cni.{binDir,netnsDir,dataDir}`・`cdi.specDirs` とのパス境界重複も拒否する。
   - 同一テナントに複数エントリが一致する場合はパス境界一致（`source == prefix || strings.HasPrefix(source, prefix+"/")`；単純接頭辞 `/srv/a` が `/srv/ab` に一致する誤判定を禁止）のうち最長一致エントリを決定論的に選択する。
3. **ノードでの `openat2` によるシンボリックリンク・`..`・クロスデバイス・特殊ファイル検証**
   - 文字列の `filepath.Clean` や `filepath.EvalSymlinks` のみの検査は、中間ディレクトリのシンボリックリンクや `/proc` マジックリンク・マウント境界越えに対する耐性が弱い。
   - `core/node/interfaces.go` に純粋インターフェース `HostPathVerifier`（`VerifyHostPath(allowedRoot, sourcePath string) (string, error)`；実環境実装は `Close() error` も備える）と番兵エラー `ErrMountPolicyDenied`・`ErrMountSourceEscape` を追加し、第 2 層 `core/node` の OS 非依存境界（`core/boundaries_test.go`）を維持する。
   - `containerd.Config` の `HostPathVerifier` が `nil` の場合、`NewWithClient`（および `New`）は Linux では既定の `openat2` 検証器を必ず構築し、非 Linux では `bind` マウントを常に `ErrMountSourceEscape` で拒否する fail-closed 検証器を設定する。さらに `CreateContainer` 自身も検証器が `nil` のまま `bind` マウントが来た場合は即座に fail-closed で拒否し、テスト以外の経路でノード検証が一切スキップできないようにする。
   - 第 3 層 `core/node/containerd/mountpath_linux.go`（Linux 実装、`core/boundaries_test.go` の層 3 `productionEffectAdapters` 許可表に明記）は次をカーネル呼び出しで検証する：
     1. `containerd.NewWithClient` 時に（実 `openat2` 検証器使用時）各 `pathPrefix` を `unix.Openat2(unix.AT_FDCWD, pathPrefix, &unix.OpenHow{Flags: unix.O_PATH | unix.O_DIRECTORY | unix.O_CLOEXEC, Resolve: unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS})` で開いて `rootFD` を保持し（エラー時および `Adapter.Close()` 時に全 `rootFD` を確実にクローズする）、`pathPrefix` 自体にシンボリックリンクを含まない実在ディレクトリであること、および各 `rootFD` の `unix.Fstat` による `(Dev, Ino)` が異なるテナント間で一致しないこと（ホスト側バインドマウント別名による異テナント共有の防止）を確認する。
     2. `CreateContainer` 時の各 `bind` マウントに対し、決定論的相対パス `rel`（`source == pathPrefix` なら `"."`、それ以外は `strings.TrimPrefix(source, pathPrefix+"/")`；先頭 `/` や `.`・`..` セグメントがあれば即拒否）を算出し、`rootFD` 基準で **`unix.Openat2(rootFD, rel, &unix.OpenHow{Flags: unix.O_PATH | unix.O_CLOEXEC, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS | unix.RESOLVE_NO_XDEV})`** を実行する（`..` 脱出・任意経路のシンボリックリンク・マジックリンク・サブマウント越えをカーネル側で拒否）。
     3. 得られた `targetFD` に対して `unix.Fstat` を行い、通常ディレクトリ（`S_IFDIR`）または通常ファイル（`S_IFREG`）のみを許可し、キャラクタ／ブロックデバイス・FIFO・Unix ドメインソケット（`S_IFSOCK`、例：許可ディレクトリ内に置かれたソケット）を `ErrMountSourceEscape` で拒否する。
     4. `/proc/self/fd/<targetFD>` を `unix.Readlink` して得た正準パスが `allowedRoot` 境界内かつ要求 `source` と完全一致することを検証し、不一致・`ELOOP`・`EXDEV`・`ENOENT` はすべて `ErrMountSourceEscape` で fail-closed 拒否する。

### 3. 各検査の配置層（多層防御とノード非信頼原則）

ノードは制御面（`lk-gate` やコントローラ）の検証結果だけを信頼してはならない。各層の責務を次のとおり重複配置する。

| 層 | 配置箇所 | 強制する検査 | 失敗時の振る舞い |
| --- | --- | --- | --- |
| 1. スキーマ | `core/work/unit.schema.lkal`・`workload.schema.lkal`・`core/node/node.schema.lkal` | `def "mount"` の `type` (`pattern = "bind\|tmpfs"`)、`source`/`destination` 長 `1..4096`、`options` `max-items = 16, unique = true` 各 `1..64`、`mounts` `min-entries = 1, max-entries = 32, unique-by = ["destination"]`、`node.schema.lkal` の `mountPolicy` 文法と `non-decreasing` | `ValidateValue` 拒否（`lk-gate` は 422、`lk-node` は起動前終了コード 1） |
| 2. 制御面アドミッション＆橋渡し | `core/work/admission.go`（`WithSpecValidator`、[[0101]]）・`core/work/bridge.go`（`ToNodeUnitWithDevices`） | 全 `spec` 変更入口（`Create`/`Update`/`Patch`/`Apply`/`ApplyExact`/`Prune`）の `containers`（および将来の `initContainers`）で種別・宛先（`/` と `/proc`/`/sys`/`/dev` 禁止、`mounts` 同士および `projectedMounts`/`volumeMounts` との接頭辞非重複）・`bind` ソース（正規絶対パス＋禁止ホストシステム領域）・`tmpfs` ソース（`"tmpfs"` 固定）・閉じたオプション許可集合・排他対・全伝播オプション禁止を検査（ノード局所許可リストには依存しない） | `ErrInvalidMountSpec` → `*envelope.Error{Kind: ErrMalformed}`（HTTP 422）；`ToNodeUnitWithDevices` も `ValidateUnitSpec` 経由で同一規則を強制 |
| 3. ノード設定復号＆純粋評価核 | `core/node/config.go`（`DecodeConfig`）・`core/node/mounts.go`（`EvaluateMounts`）・`core/node/nodesim/sim.go` | `mountPolicy` の各 `pathPrefix` 禁止領域検査・ノード基盤ディレクトリ除外・テナント文法検査・異テナント間プレフィックス非重複検査；`DecodeConfig` 時点で `unit.containers.*.mounts` に対しても `EvaluateMounts`（宛先接頭辞非重複・コンテナ内 `tmpfs` 合計上限含む）を事前実行；`nodesim.World.CreateContainer` も同一評価核を強制 | 設定読込エラー（`lk-node` はコンテナ起動前に終了コード 1） |
| 4. ノード実行直前 fail-closed 再検査 | `core/node/containerd/adapter.go`（`NewWithClient`・`CreateContainer`）・`mountpath_linux.go`・`cmd/lk-node/main.go` | リース取得・スナップショット作成・`NewContainer` の**前**（`ResolveRuntime`・`precheckCDIDevices` と同位置）で、制御面の検査結果に依拠せず `node.EvaluateMounts(a.cfg.MountPolicy, spec.Tenant, spec.Mounts)` を必ず再実行し、全 `bind` に対し `HostPathVerifier.VerifyHostPath`（Linux `openat2`＋`fstat`＋`readlink`、`nil` 検証器は fail-closed）を実行したうえで、**正規化済みマウントのみ**を `BuildSpecOpts` へ渡す（`BuildSpecOpts` の空 `Type` 暗黙 `"bind"` 補完も廃止） | `ErrMountPolicyDenied` / `ErrMountSourceEscape` でコンテナ作成を拒否（コンテナ・スナップショットを一切残さない） |

### 4. `core/k8smap` における `hostPath` の扱いと保護 Lean ファイルへの影響

1. **Kubernetes `hostPath` の未対応機能 `(b)` 化（[[0040]] 決定 2・[[0047]] 決定 1・2・[[0089]] 決定 6 の条項単位改定）**
   - Kubernetes の `spec.volumes[*].hostPath` は、任意のホストパスを既定で読み書き可・`nosuid`/`nodev`/`noexec` 無強制でマウントする意味論を持つ（かつ Kubernetes Pod Security Standards の Baseline / Restricted の双方で禁止されている）。これを Nayutar の「ノード側テナント別許可リスト必須・`nosuid`/`nodev` 強制・既定 `noexec`/`ro`」の `mounts` へ写像すると、[[0047]] 決定 1 が禁じる「意味が変わる再解釈」になる。
   - したがって `core/k8smap` と `spec/Nayutar/K8sMap.lean` を同期更新し、次を固定する：
     - **`FromKRM`**（`core/k8smap/codec_krm.go:746-798,1340-1413`・`spec/Nayutar/K8sMap.lean:2276-2340`）：`volumes[*]` の `hostPath` を他の未対応ボリューム種別（`emptyDir`・`projected` 等）および `hostNetwork`/`hostPID`/`hostIPC`/`hostUsers` と同じ未対応機能 **`(b)`** として扱う。構造的に不正な `volumes` / `hostPath`（`name` 欠落・非オブジェクト `hostPath`・非文字列／空 `hostPath.path` 等）は引き続き `ErrMalformed`（既存の PARITY-2 契約を維持）とし、整形式の `hostPath` は **`ModeStrict` で `ErrUnsupportedFeature` 拒否**、**`ModeOracleProject` で `<prefix>.volumes.<name>` と参照元 `<prefix>.containers[i].volumeMounts.<name>` を `DroppedFields` へ記録して `mounts` を一切生成しない**。
     - **`ToKRM`**（`core/k8smap/codec_envelope.go:393-445`・`core/k8smap/codec_krm.go:2489-2510,2606-2625`・`spec/Nayutar/K8sMap.lean:940-965,1399-1425,3343-3365`）：`validateKindSchema`（Lean では `mountSchemaOk`・`mountsSchemaOkAux`）に違反する `mounts` は引き続き **`ErrMalformed`** を先行して返し、スキーマ妥当な `mounts` を 1 件以上宣言する `workload` / `unit` 封筒は、KRM 側に等価な安全マウント表現がないため **`ErrUnsupportedFeature`** で拒否する。
2. **ユーザー所有保護 Lean ファイルへの影響（[[0042]]）**
   - **変更が必須となるユーザー所有保護ファイル**：`spec/Nayutar/K8sMap.lean` のみ（`spec/Nayutar/Statements/K8sMap.lean:1` が直接 `import Nayutar.K8sMap` するため [[0042]] の推移的 import 閉包に属する）。Go/DRT 変更に先立ちユーザーがリポジトリ外パッチとして次を同期更新する：
     - スキーマ照合部：`mountSchemaOk`・`mountsSchemaOkAux`（`spec/Nayutar/K8sMap.lean:940-965`）を新 `def "mount"`・`field "mounts"`（`type ∈ {"bind", "tmpfs"}`、`source`/`destination` 1..4096 バイト、`options` 最大 16 件・一意・各 1..64 バイト、`mounts` 1..32 件・`unique-by = ["destination"]`）へ同期し、`ToKRM` の `ErrMalformed` 対 `ErrUnsupportedFeature` 優先順を Go の `validateKindSchema` と一致させる。
     - 変換部：`decodeKrmVolumesAux`・`decodeKrmVolumeMountsAux`・`checkUnmountedVolumes`・`extractCompletedMount`・`extractCompletedMountsWithVols`・`mountToFields`/`mountsToFields`・`completeMountFields`・`stripMountDefaults`・`mountToKrmVolumeMount`/`volKVToKrmVolume`/`collectMountsVolumes`/`collectContainersVolumes`・`encodeKrmPodSpec`・`encodeKrmContainer`・`normKrmVolMountElem`/`normKrmVolMountsArray`（`krmNormalize` 経由）。
   - **`spec/Nayutar/Statements/K8sMap.lean` と `spec/comparator.json` は変更しない**：既存 5 定理（`k8smap_roundtrip_canonical`・`k8smap_fromKRM_well_formed`・`k8smap_fromKRM_accounts_for_every_leaf`・`k8smap_tenant_no_leak`・`k8smap_deterministic`）の主張文言は `toKRM`・`fromKRM`・`complete`・`krmNormalize` を通じて定量化しており `hostPath` / `mounts` を名指ししていないため、字面変更なしで `import Nayutar.K8sMap` を通じて更新後の意味論に対して再証明・保護検査される。新規独立定理の追加は本 ADR の範囲外とする。
   - **変更不要な保護ファイル**：マウント検査は `CreateContainer` 前の事前検査（失敗時は既存イベント `EvContainerCreateFailed`）および既存 `spec/containers/**` 部分木に収まるため、`spec/Nayutar/Node.lean`・`spec/Nayutar/Esr.lean`・`spec/Nayutar/Statements/Node.lean`・`spec/Nayutar/Statements/Esr.lean` は変更しない。
   - 証明ファイル `spec/Nayutar/Proofs/K8sMap.lean`（エージェント編集可）および `core/drt/k8smap_drt_test.go` は保護モデル更新に合わせて同期する。

### 5. 検証オラクルと合格条件

実装完了時に以下すべてが `t.Skip` なしで通過することを合格条件とする。

1. **スキーマ・アドミッション・橋渡し Go 単体試験（`core/work`）**：
   - `lkal schema check` と `TestMountSchemaBounds`：`type` の `"bind"` / `"tmpfs"` 以外（`proc`・`sysfs`・`overlay`・`none` 等）拒否、`mounts` の 0 件および 33 件拒否、`options` の重複・17 件超拒否。
   - `TestValidateUnitAndWorkloadMounts`（`core/work/admission_test.go`、`Objects` 全 `spec` 変更入口経由）：禁止宛先（`/`・`/proc`・`/proc/foo`・`/sys`・`/dev`・`mounts` 同士の親子包含・`projectedMounts` との完全一致および親子包含；`projectedMounts` 同士の入れ子は引き続き許可）、禁止ホストソース（`/`・`/etc`・`/run/containerd/containerd.sock`・`/var/lib/containerd/...`・`/var/lib/nayutar/...`・`/var/lib/etcd/...`・相対パス・`..`・NUL）、禁止オプション・全伝播オプション（`suid`・`dev`・`rbind`・`bind`・`shared`・`rshared`・`slave`・`rslave`・`unbindable`・`runbindable`・`private`・`rprivate`・`remount`・`move`）、排他対（`ro`+`rw`、`noexec`+`exec`）、`tmpfs` の非 `"tmpfs"` ソースおよび不正／重複 `size=`（先頭 `0`・複数指定含む）/`mode=`（`04755`・複数指定等）の fail-closed 拒否、ならびに `ToNodeUnitWithDevices` での同一検証を確認。
2. **ノード設定・純粋評価・fail-closed 再検査 Go 単体試験（`core/node`・`core/node/nodesim`・`core/node/containerd`・`cmd/lk-node`）**：
   - `TestDecodeConfigMountPolicy`（`core/node/config_test.go`）：`mountPolicy` 省略時の全バインド拒否、異テナント間 `pathPrefix` 一致／親子包含の拒否、禁止ホストシステム領域および `cni`/`cdi`/`containerd.socket` 重複の `pathPrefix` 拒否、`/srv/a` と `/srv/ab` の非誤一致、無テナント unit の `bind` 拒否、`defaultTmpfsSizeBytes > maxTmpfsSizeBytes` 拒否、`mounts` 同士の宛先接頭辞重複拒否。
   - `TestEvaluateMountsNormalization`（`core/node/mounts_test.go`）：`bind` 既定（`bind,rprivate,nosuid,nodev,noexec,ro`）、`readOnly = false` 時の `rw` 許可と `readOnly = true` 時の `rw` 拒否、`allowExec` 制御、`allowTmpfs = false` 時の全 `tmpfs` 拒否、`tmpfs` 既定（`nosuid,nodev,noexec,rw,size=67108864,mode=0755`）、単一 `tmpfs` およびコンテナ内複数 `tmpfs` 合算の `maxTmpfsSizeBytes` 超過拒否。
   - **ノード fail-closed 再検査試験 `TestCreateContainerMountFailClosed`（`core/node/containerd/adapter_test.go`）および `nodesim` / `cmd/lk-node` 試験**：制御面・`DecodeConfig` を迂回して不正な `ContainerSpec`（未許可ホストパス、他テナント宛のパス、`Tenant == ""`、`type = "proc"`、`options = ["rshared"]`、`options = ["rw"]` on `readOnly = true`、`allowTmpfs = false` 時の `tmpfs`、コンテナ内 `tmpfs` 合計上限超過、`HostPathVerifier == nil` での `bind`、`HostPathVerifier` が `ErrMountSourceEscape` を返すシンボリックリンク脱出ケース）を直接 `Adapter.CreateContainer`（および `nodesim.World.CreateContainer`）へ渡したとき、`createContainerFn`／`NewContainer` が一度も呼ばれず `ErrMountPolicyDenied` または `ErrMountSourceEscape` で失敗すること、正常通過時に `BuildSpecOpts` が合成済みの `nosuid,nodev,noexec,ro,bind,rprivate` だけを OCI `specs.Mount` へ出力すること、および `cmd/lk-node` が `cfg.MountPolicy` をアダプタへ伝達することを確認。
   - **`openat2` 実カーネル単体試験 `TestOpenat2HostPathVerifier`（`core/node/containerd/mountpath_linux_test.go`、`filepath.EvalSymlinks(t.TempDir())` 上で実行）**：許可ディレクトリ配下の通常ディレクトリ／通常ファイルの通過、中間および末尾シンボリックリンクによる許可ルート外／内参照の `ELOOP` 拒否、`..` 含有経路の拒否、Unix ドメインソケット（`S_IFSOCK`）および FIFO（`S_IFIFO`）の拒否、`pathPrefix` 自体がシンボリックリンクである場合の `NewWithClient` 起動時拒否、ならびに `Adapter.Close()` 時の `rootFD` 解放を検証。
   - **実 `containerd` Linux 結合試験（`//go:build linux && containerd`、`core/node/containerd_linux_test.go`）**：許可済みホストディレクトリをマウントした実コンテナ内部から `/proc/self/mountinfo` を読み取り、当該マウントの mount options 欄（第 6 欄）に `ro`・`nosuid`・`nodev`・`noexec` が掛かり optional fields に `shared:` ピアグループを持たないことを実測検証。
3. **KRM ↔ LKAL DRT および Lean 保護定理オラクル（`core/k8smap`・`core/drt`・`spec/`）**：
   - `go test ./core/k8smap/...`：`FromKRM(ModeStrict)` が整形式 `hostPath` を `ErrUnsupportedFeature`、非オブジェクト `hostPath` や不正 `path` を `ErrMalformed` で拒否し、`FromKRM(ModeOracleProject)` が `volumes.<v>` と `volumeMounts.<v>` を `DroppedFields` に記録して `mounts` を出力しないこと、および `ToKRM` がスキーマ不正 `mounts` を `ErrMalformed`・スキーマ妥当な `mounts` 付き封筒を `ErrUnsupportedFeature` で拒否することを検証。
   - ユーザーによる `spec/Nayutar/K8sMap.lean` パッチ適用後、`(cd spec && lake build)`・`(cd spec && lake comparator)`・`go test -tags drt ./core/drt/...`（`k8smap` スイート）が全緑であることを検証。
4. **境界検査（`core/boundaries_test.go`）**：`go test ./core/...` により第 2 層 `core/node` に OS 呼び出しが漏れず、`mountpath_linux.go` の `unix.Openat2` 等が層 3 `productionEffectAdapters` 許可表内に、また `mountpath_linux_test.go` の `t.TempDir()` 実ファイル操作が `realTimeTestFiles` 許可表内に閉じることを検証。

## 根拠（調査結果・出典）

### 内部不変条件とコード上の事実

- **マルチテナント隔離の前提**：Nayutar はテナント単位のキー空間分離（[[0006]]・[[0022]]）、単一クラスタ上のテナントビュー分離（[[0005]]・[[0020]]）、およびテナント別ブリッジ・互いに素なテナント CIDR・既定拒否 `nftables`（[[0016]]・[[0033]]）を隔離境界とする。ノード上のファイルシステム境界が既定拒否・テナント別非重複でなければ、同一ノードへ相乗りする異テナントのワークロードおよびホスト実行基盤（`containerd` ソケット・`lk-node` 状態・`/etc`・`/proc`）に対する隔離が成立しない。
- **現行コードの無制限実装**：
  - スキーマ：`core/work/unit.schema.lkal:8-32,193-202`、`core/work/workload.schema.lkal:8-32,193-202`、`core/node/node.schema.lkal:29-53,366-375`
  - アドミッション未検査：`core/work/admission.go:254-272`
  - 橋渡し透過：`core/work/bridge.go:116-138`
  - ノード設定透過：`core/node/config.go:450-483`
  - `ContainerSpec` の `Tenant` 欠落およびアダプタ無検証透過：`core/node/interfaces.go:115-128`、`core/node/runner.go:279-292`、`core/node/containerd/adapter.go:345-360,408-423`
  - `k8smap` の `hostPath` 無制限写像：`core/k8smap/codec_krm.go:746-798,1340-1413`、`core/k8smap/codec_envelope.go:418-445`、`spec/Nayutar/K8sMap.lean:2276-2340,1399-1413,1803-1807`
- **既存ノード許可リストおよび `SpecValidator` パターンとの一貫性**：`core/node/interfaces.go:36-45` の `ResolveRuntime`（未知の `runtimeClass` を `ErrUnknownRuntimeClass` で fail-closed 拒否）および `core/node/containerd/adapter.go:412-418` の事前検査位置、`core/work/schemas.go:115-146` の `WithSpecValidator` 不可分束縛（[[0101]]）、`core/boundaries_test.go:885-888` の層 3 システムコール隔離規則に揃えることで、新旧のノード防御線が一貫する。

### 一次資料（外部仕様・文書）

- **OCI Runtime Specification（`mounts`・`bind`/`rbind`・`nosuid`/`nodev`/`noexec`・`rshared`/`rprivate`）**：バインドマウントは `bind`/`rbind` オプションで指定され、`nosuid`・`nodev`・`noexec` による実行・デバイス・setuid 制限、および `rshared`（ピアグループ間双方向伝播）と `rprivate`（伝播なし）の伝播モードが定義されている。
  - https://github.com/opencontainers/runtime-spec/blob/main/config.md
- **Linux カーネル文書（Shared Subtrees：`MS_SHARED`・`MS_PRIVATE`・`MS_SLAVE`・`MS_UNBINDABLE`）**：`MS_SHARED`（`shared`/`rshared`）は同一ピアグループ内の全マウント点へマウント／アンマウント事象を双方向伝播させるため、コンテナからホストや他コンテナの名前空間へマウント操作が波及し得る一方、`MS_PRIVATE`（`private`/`rprivate`）はピアグループに属さず伝播を遮断する。
  - https://docs.kernel.org/filesystems/sharedsubtree.html
- **Linux `openat2(2)` マニュアル（`RESOLVE_BENEATH`・`RESOLVE_NO_SYMLINKS`・`RESOLVE_NO_MAGICLINKS`）**：`RESOLVE_BENEATH` は `dirfd` 配下からの `..` および絶対パス脱出をカーネル内で拒否し、`RESOLVE_NO_SYMLINKS` は中間を含む全経路要素のシンボリックリンク解決を `ELOOP` で拒否し、`RESOLVE_NO_MAGICLINKS` は `/proc/<pid>/fd/*` 等のマジックリンク解決を遮断する。
  - https://man7.org/linux/man-pages/man2/openat2.2.html
- **Go 標準ライブラリ `os.Root` 設計解説（`openat2` と `RESOLVE_BENEATH` によるトラバーサル防止）**：文字列の接頭辞一致や `EvalSymlinks`＋後続オープンの組合せでは境界バイパスやシンボリックリンク競合を防げず、Linux では `openat2`＋`RESOLVE_BENEATH` によるカーネル強制解決が不可欠である。
  - https://go.dev/blog/osroot
- **Kubernetes Pod Security Standards（Baseline / Restricted における `hostPath` 禁止）**：`spec.volumes[*].hostPath` はホストファイルシステムへの直接アクセスと特権昇格経路になるため、Baseline・Restricted の両プロファイルで全面禁止（`Undefined / nil` のみ許可）と定められている。
  - https://kubernetes.io/docs/concepts/security/pod-security-standards/

## 検討した代替案

1. **制御面（スキーマと `ValidateUnitSpec`）だけで制限し、ノード側再検査と許可リストを置かない案**
   - **棄却理由**：ホストのディレクトリ構成とテナント割当はノード局所の事実であり制御面の静的検証だけでは判定できない。さらに制御面のバグ・設定不整合・侵害、あるいはスタンドアロン `lk-node -config` 経路から不正マウントが到達した際に、ノードがホストカーネルの最終防御線として fail-closed に遮断できない。
2. **`mounts` を全面廃止し、すべてのマウントを [[0117]] の `volumeMounts` と [[0118]] の `projectedMounts` のみに一本化する案**
   - **棄却理由**：[[0117]] は `proposed` かつ CSI ドライバ常駐を前提とするため、現時点で `mounts` を全面削除すると承認済みの [[0037]]・[[0089]] に基づくノード実行基盤から一時 `tmpfs` や管理者が明示許可したノード局所読み取り専用データセットのバインド手段が即座に失われる。本 ADR で既定拒否＋許可リスト＋強制安全オプションを導入したうえで、永続・`scratch` ボリュームは [[0117]] へ誘導する方が段階移行と安全性の両立に優れる。
3. **`core/k8smap` に `hostPath` 写像を残し、危険パス拒否だけを足す案**
   - **棄却理由**：Kubernetes の `hostPath` は既定で読み書き可・`noexec` なし・ノード許可リスト前提なしであるのに対し、Nayutar の `mounts` は `nosuid`/`nodev` 強制・既定 `noexec`/`ro`・ノード側テナント許可リスト必須となる。写像を残すと [[0047]] 決定 1 が禁じる暗黙の意味変更（再解釈）が生じるうえ、KRM 取り込み経路からホストバインド要求を持ち込む攻撃面が残り、Kubernetes Pod Security Standards（Baseline/Restricted の `hostPath` 禁止）とも乖離する。
4. **ノードの許可リストで複数テナントによる同一 `pathPrefix` 共有（または読み取り専用共有）を許す案**
   - **棄却理由**：読み取り専用エントリであっても、他テナントまたはホスト側が書き込めるディレクトリを共有するとテナント間データ漏洩やキャッシュ／メタデータ経由の越境が生じる。[[0033]] のテナント間 CIDR 非重複と同じく、許可リスト段階で異テナント間のプレフィックス包含を全面禁止した方が、隔離不変条件を機械的に検査しやすい（共有データが必要な場合はテナント別パス配置または [[0117]] の `.readOnlyMany` CSI ボリュームを用いる）。
5. **`lk-node` 側で `open_tree` / `move_mount` による root 所有ステージングディレクトリへの事前バインドを即座に組み込む案**
   - **棄却理由**：コンテナ停止・ロールバック・起動時照合時にステージングマウントを厳密な LIFO でアンマウントする新アクションが `core/node/lifecycle` と保護モデル `spec/Nayutar/Node.lean` へ波及する。既定（`readOnly = true`・書き込み可能な祖先エントリ不在）ではテナントコンテナから許可ディレクトリ内を書き換えられず、`openat2`（`RESOLVE_BENEATH | RESOLVE_NO_SYMLINKS | RESOLVE_NO_MAGICLINKS | RESOLVE_NO_XDEV`）＋`fstat`＋非再帰 `bind` により直ちに対処できる範囲が大きい。残余 TOCTOU の完全閉塞は [[0117]] の `StageAndPublishVolumes` / `UnpublishVolumes` 段階または後続 ADR で扱う。

## 影響とトレードオフ

- **得るもの**：
  - ワークロードからの任意ホストパス・任意ファイルシステム種別・特権オプション（`suid`・`dev`・`rbind`）・マウント伝播（`shared`/`rshared`/`slave`/`rslave`）によるコンテナ脱出およびテナント越境を、4 層（スキーマ・アドミッション／橋渡し・ノード設定・`containerd` 実行直前）で fail-closed に遮断できる。
  - 既定設定（`mountPolicy` 省略）のまま運用してもホストバインドは全面拒否され、テナント間でホストディレクトリが誤共有されない。
  - `k8smap` の `FromKRM` 経由で `hostPath` が密輸される経路を閉じつつ、[[0047]] の意味一致原則を保てる。
- **失うもの・既存試験への影響**：
  - 以下の既存試験は無制限の `bind` マウント、`rbind` オプション、無テナント実行、または `hostPath` 往復を前提としており、実装時に許可リスト・テナント付き試験および否定試験へ更新する必要がある：
    - `core/node/containerd_linux_test.go`（`:606,620,731,740,802,816,1258,1316,1379` の 9 箇所が `Tenant: ""`・`MountPolicy: nil`・`Options: ["rbind", "rw"]` で `t.TempDir()` をマウントしている）
    - `core/node/config_test.go`（`:255-259` の `rbind`・無テナント・`mountPolicy` 不在）・`core/node/boundary_v03_test.go`（`:130` の無テナント `mounts`）・`core/node/containerd/adapter_test.go`（`:175,302` の `rbind`）
    - `core/work/work_test.go`（`:1438` の `node.DecodeConfig` 対照；`:1986` の `/etc/cfg` は純粋コーデック往復のため `Objects` 経由へ拡張する場合は要更新）
    - `core/k8smap/*_test.go`（`k8smap_test.go`・`multicontainer_test.go`・`boundary_v03_test.go`）および `core/drt/k8smap_drt_test.go`（`valid/toKRM-shared-hostPath`・`valid/fromKRM-shared-hostPath` 等）
  - 一方、`config/dev.lkal`（`etcd` 宣言のみ）・`core/sim/clustersim`・`core/node/nodesim`・`core/k8sdiff`（S30 を含め `hostPath` 未使用）は既定拒否の影響を受けない。
  - 無テナント（`unit.tenant` 未指定）のスタンドアロン `lk-node -config` ではホスト `bind` マウントが使えなくなる（必要な場合は `unit.tenant`・`netpol`・`mountPolicy` を明示するか、`tmpfs` を用いる）。
- **引き受ける残余リスクと境界**：
  - `containerd` は別デーモンとして `specs.Mount.Source` を文字列パスで受け取るため、**要求 `source` の真の祖先に同一テナント向けの書き込み可能（`readOnly = false`）許可エントリが存在する場合（対象マウント自身に `readOnly = true` が掛かっていても）、またはホスト側プロセスが `source` を並行変更する場合**には、`lk-node` の `openat2` 検証から `runc` の `mount(2)` 実行までの極めて短い間にサブディレクトリ／ファイルを差し替える TOCTOU 競合の余地が理論上残る（他テナントからは隔離され、当該テナントに書き込み可能な祖先エントリがなく `source == pathPrefix` である構成ではコンテナ起因の TOCTOU は発生しない）。この残余窓まで閉じるには、将来 `open_tree`＋`mount_setattr`＋`move_mount` による root 専用 `0700` ステージング（[[0117]] の `StageAndPublishVolumes` と統合）を導入する。
  - `tmpfs` のメモリ消費はコンテナの cgroup v2 `memory.max` にも算入されるため、本 ADR のコンテナ内合計 `maxTmpfsSizeBytes` 上限に加え、[[0120]] 実装後はユニット内複数コンテナの `tmpfs` 合計と `resources.limits.memory` の関係もノード側またはアドミッション側で整合させるのが望ましい。
- **実装状況・ユーザー所有保護ファイルと今後の検証ゲート**：
  - 採択時点で決定 1〜3（`unit`/`workload`/`node` スキーマ、`core/work` アドミッション・橋渡し、`core/node` の `mountPolicy`/`EvaluateMounts`/`nodesim`、`core/node/containerd` の `openat2` 検証器・`CreateContainer` 再検査、`cmd/lk-node` 配線）および決定 5.1・5.2・5.4 の試験は実装済みである。
  - 決定 4 および決定 5.3 も実装・検証済みであり、本 ADR の決定 1〜5 はすべて完了している。`core/k8smap`（`codec_krm.go:749-763`・`codec_envelope.go:392-393`・`types.go`・`validate.go`・`hostpath_test.go`・`k8smap_test.go`・`multicontainer_test.go`・`boundary_v03_test.go`）、`spec/Nayutar/K8sMap.lean`（`mountSchemaOk:948`・`hostPath` 分岐 `:2262`）、`spec/Nayutar/Proofs/K8sMap.lean`、および `core/drt/k8smap_drt_test.go` を同期更新し、`(cd spec && lake build)` 成功、`go test -tags drt -run K8sMap ./core/drt/` 合格（1000 ケース、壊れた実装 27/27 件を検出）、他 12 DRT スイート合格、`check-protected-theorems` 合格、および `(cd spec && lake comparator)` の `"Your solution is okay!"` 出力を確認した（`spec/Nayutar/Statements/K8sMap.lean` と `spec/comparator.json` は無変更）。
  - 提案中の [[0117]]（`volumeMounts` / `scratch`）および [[0120]]（`securityPolicy`・スキーマ `0.4` 版上げ）とは責務が直交しており、実装順序にかかわらず共存できる。

## 関連ADR

- [[0005]]・[[0020]]：単一 etcd クラスタ上のテナント接頭辞とテナントビュー（マルチテナント隔離の基盤）
- [[0006]]・[[0022]]：テナント最上位キー空間と厳格なテナント名文法（`mountPolicy` のテナント束縛の根拠）
- [[0016]]・[[0033]]：テナント別ブリッジ・非重複 CIDR・既定拒否 `nftables`（異テナント間プレフィックス非重複隔離の対応原則）
- [[0031]]：`core/node` と `containerd` アダプタの実現（本 ADR で決定 3 の `oci.WithMounts` 透過を条項単位で改定）
- [[0037]]・[[0089]]：`workload`/`unit`/`node` スキーマ・ノードアダプタ・`k8smap` 共有 `hostPath`（本 ADR で [[0037]] 決定 2・3 および [[0089]] 決定 2・5・6 を条項単位で改定）
- [[0040]]・[[0047]]：`core/k8smap` の KRM 写像と意味非改変規則（本 ADR で `hostPath` を `(b)` へ条項単位で改定）
- [[0042]]：`Statements` 推移的 import 閉包の保護規則（`spec/Nayutar/K8sMap.lean` がユーザー所有保護ファイルである根拠）
- [[0095]]：LKAL スキーマ言語 0.3（`pattern`・`min-entries`/`max-entries`・`unique`・`non-decreasing` の利用）
- [[0101]]：`KindSchema` への `SpecValidator` 不可分束縛（全 `spec` 変更入口でのマウントアドミッション強制）
- [[0118]]：`projectedMounts` による Secret/ConfigMap 射影（本 ADR で決定 1 の宛先重複検査を `mounts` との接頭辞非重複へ強化）
- [[0117]]（`proposed`）：`storage.nayutar/volume`・一時 `scratch` ボリューム・CSI Node クライアント（永続・一時ストレージの正規経路；低水準 `mounts` と直交）
- [[0120]]（`proposed`）：コンテナセキュリティコンテキスト・cgroup v2 資源制限・ノード側 `securityPolicy`（スキーマ `0.4` 版上げとノード側特権許可リストの調整対象）
