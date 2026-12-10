---
title: net.nayutar/service・endpoints 種別、endpoints コントローラ、lk-node の egress 連動上流転送・テナント別流量制限付きヘッドレス DNS、および guard_input のポート 53 限定例外を定める
status: proposed
date: 2026-12-08
depends-on: ["0001", "0006", "0007", "0016", "0022", "0023", "0025", "0026", "0027", "0031", "0033", "0034", "0037", "0041", "0042", "0051", "0069", "0088", "0089", "0093", "0098", "0100", "0101", "0107", "0109", "0110", "0111", "0112", "0114", "0120"]
---

# 0115: net.nayutar/service・endpoints 種別、endpoints コントローラ、lk-node の egress 連動上流転送・テナント別流量制限付きヘッドレス DNS、および guard_input のポート 53 限定例外を定める

## コンテキスト

Nayutar は [[0001]] の動かさない前提のもと、テナントを最上位キー空間（`/t/<tenant>/...`、[[0006]]・[[0022]]）に置き、テナント別 Linux ブリッジ（`nbr-<sha256(tenant)[:11]>`）とクラスタ横断の非重複テナント CIDR・ノード別サブネットリース・WireGuard メッシュによるノード間ルーティング（0124）の上で `table inet nayutar` の既定拒否ネットワークポリシーを強制している（[[0016]]・[[0033]]・[[0034]]）。ワークロードは `work.nayutar/workload` と `work.nayutar/unit`（[[0037]]・[[0089]]）として宣言され、`lk-node` デーモン（[[0114]]）が CNI `bridge` + `host-local` で割り当てた IP アドレスを `unit` の `status/ips` に報告し、プローブを含む準備完了状態を `status/condition/Ready`（[[0098]]・0119）へ反映する。

しかし現時点では、同一テナント内で複数ノードにまたがって稼働する `unit` 群を安定した名前で発見する仕組みが存在しない。`unit` の IP アドレスは再配置・再起動・スケールで変化するため、サービス名から準備完了済みバックエンド IP 群を解決する宣言的抽象、バックエンド集合を連続収束するコントローラ、およびコンテナ内から安全に名前解決する DNS 経路が不可欠である。同時に、以下の制約を満たさなければならない。

1. **テナント隔離・egress 連動の外部名前解決・流量隔離**：他テナントのサービス名・存在有無・IP アドレスが DNS 経由で一切漏洩してはならない。さらに、外部 egress を許可しないテナントから DNS トンネリングで外部権威サーバへ情報を持ち出せないよう、ゾーン外の外部ドメイン名は**当該テナントのコンパイル済み `netpol` が外部 egress を許可するときに限り**上流リゾルバへ転送し、それ以外は `REFUSED` を返す。あわせて、全テナントに対し常時テナント別 QPS および同時実行上限を課して他テナントへの資源枯渇影響を防ぐ。
2. **複数ノード横断の到達性**：`endpoints` はクラスタ内複数ノード上の `unit` IP を集約する。別ノード上の `unit` IP への到達性は 0124 の WireGuard メッシュによるノード間テナントルーティングを前提とする。
3. **ホスト入力遮断（[[0034]] 決定 3）との整合**：`core/netpol/nft.go:485-531` の `guard_input` はテナントブリッジ `nbr-*` からホスト宛ての入力を近隣探索・確立済み・自テナント CIDR 宛て ICMP echo 以外すべて `drop` する。コンテナがゲートウェイ上の DNS を引くには、この規則を送信元束縛より後ろで最小限に開く必要がある。
4. **G2 eBPF データプレーン（0080）への前方互換**：G1 では仮想クラスタ IP（VIP）や L4 ロードバランシングを持ち込まず（VIP/L4 は 0080 の G2 eBPF へ送る）、ヘッドレス DNS で直接 `unit` IP を返しつつ、スキーマと `endpoints` 記録は G2 の VIP/L4・L7 拡張へそのまま接続できる形に保つ。
5. **既存内部不変条件の遵守**：namespace をキー構造・DNS 体系に持ち込まない（[[0001]]・[[0006]]）。1 オブジェクトあたりの `.ref` 上限 32（[[0026]]）に抵触しないデータ構造を採る。コントローラの書き込み範囲は `InScope` と `ScopesDisjoint`（[[0051]]）で他の全コントローラおよびノード書込器（[[0098]]）と互いに素にする。

## 決定

### 1. リソース種別 `net.nayutar/service` と `net.nayutar/endpoints` の LKAL v0.3 スキーマ

#### 1.1 `net.nayutar/service`（サービス宣言）

- グループ・種別は `net.nayutar/service`（修飾つき kind `service.net.nayutar`、キー `/t/<tenant>/o/net.nayutar/service/<name>`）とする。ネットワーク宣言を `net.nayutar/networkpolicy`（[[0033]]・[[0100]]）と同じ `net.nayutar` グループに統一し、`core` グループ（最小参照先値袋 `secret`/`configmap`）を肥大化させない。
- 埋め込み LKAL v0.3 スキーマ `core/service/service.schema.lkal`（`id = "nayutar:net.nayutar/service/0.1"`、`version = "0.1.0"`）を `resource.CompileKindSchema`（[[0027]]）と `WithSpecValidator`（[[0101]]）で束縛する。
- **作成経路限定の `meta/name` 制約（[[0088]]）**：サービス名は DNS 単一ラベル `<service>` として使うため、`root` に `field "meta" { open = true, field "name" { min-length = 1, max-length = 63, pattern = "[a-z0-9]([a-z0-9-]*[a-z0-9])?" } }` を宣言し、`.` を含む名前や 64 バイト超の名前を作成時に fail-closed 拒否する。
- `spec`（閉じたレコード、`EntranceSpec`、葉パス所有権対象）：
  - `mode`（`.enum`、`default = .headless`、`values = [.headless]`）：G1 ではヘッドレスのみを受理し、G2（0080）で `.clusterIP` 等を拡張する際の明示的な前方互換フックとする。
  - `selector`（`.map`、`required = true`、`min-entries = 1`、`max-entries = 32`）：キーはラベル名（`1..63` 文字、`[A-Za-z0-9]([A-Za-z0-9._-]*[A-Za-z0-9])?`）、値は `.string`（`0..63` 文字、`[A-Za-z0-9._-]*`）。同一テナント内 `work.nayutar/unit` の `meta/labels` に対する全キー完全一致（論理積）で対象を選択する。
  - `ports`（`.map`、`required = true`、`min-entries = 1`、`max-entries = 64`）：キーは名前付きポート名（RFC 1123 小文字ラベル `1..63` 文字、`[a-z0-9]([a-z0-9-]*[a-z0-9])?`）。値は `def "service-port"` とし、`protocol`（`.enum`、`default = .tcp`、`values = [.tcp, .udp]`）、`port`（`.int`、`required = true`、`min = 1`、`max = 65535`）、任意の `targetPort`（`.int`、`min = 1`、`max = 65535`、省略時は `port` と同値とみなす）を持つ。`WithSpecValidator` で `(protocol, port)` の重複を拒否する。G1 ヘッドレス解決では L4 ポート変換を行わないため、クライアントは解決された IP の `targetPort`（省略時は `port`）へ直接接続する。
  - `publishNotReady`（`.bool`、`default = false`）：`false` のときは `Ready` な `unit` のみを DNS 応答対象とする。`true` のときは非終端相で IP を持つ未準備 `unit` も DNS 応答対象に含める（ステートフルクラスタのピア発見用途）。
- `status`（閉じたレコード、`EntranceStatus`、封筒が `observedGeneration` と `condition` を自動補完）：
  - `readyEndpoints`（`.int`、`min = 0`）、`notReadyEndpoints`（`.int`、`min = 0`）。
  - 封筒 `condition` に `Ready`（`state` は `.true` / `.false`）を記録する。

#### 1.2 `workload` から子 `unit` へのラベル伝播（[[0037]]・[[0051]]・[[0089]] の部分改訂）

- `service.spec.selector` の照合対象は、ネットワーク名前空間と IP を実際に保持する `work.nayutar/unit` の `meta/labels` に一本化する。
- `workload` 配下の `unit` も単独 `unit` と同じ機構で選択できるよう、`core/work/workload.schema.lkal`（スキーマ版上げは [[0120]] に従う）の `def "unit-template"` に任意の `labels`（`.map`、キー・値文法は `service.spec.selector` と同一、`max-entries = 32`）を追加し、`ReconcileWorkload`（`core/controller/workload.go:40-112`）が `spec/template/labels` を子 `unit` の `meta/labels` へ宣言適用（および差分比較）する。
- これに合わせて `work.WorkloadUnitScope()`（`core/work/schemas.go:159-171` の既存規則群）へ **`meta/labels`** のサブツリー規則 `ownership.NewSubtreeRule(ownership.Path{"meta", "labels"}, ownership.PermRegular)`（`core/resource/ownership/scope.go:62,83` の `MatchSubtree`／Lean 側 `MatchKind.subtree`；既存の `mustSubtree`［`core/work/schemas.go:151`］は `"spec"` を前置するため直接使わず、`meta/labels` の `.subtree` 規則として追加する。`.prefix` は存在しない）を追加する（序数で参照せずパス名で管理し、`spec/imagePullSecrets`［[[0114]]］・`spec/volumes`［0117］・`spec/initContainers`［0119］・`spec/placementGroup`［0121］と合わせて `UnitPlacementControllerScope`・`NodeUnitStatusScope`・後述の `EndpointsControllerScope` との `ScopesDisjoint` を維持する）。
- **`core/controller` の `meta/labels` 配管拡張**：現行の `core/controller` は `EntranceSpec` 書き込みで `spec lkal.Record` のみを運搬し `meta/labels` を扱えないため、次を同時に拡張する：
  - `controller.UnitItem`（`core/controller/reconciler.go:158`）に `Labels map[string]string`（子 `unit` の `meta/labels`）を追加する。
  - `controller.Action`（`core/controller/reconciler.go:49-57`）に任意欄 `Labels map[string]string`（未設定時は省略）を追加し、`Action.ToRequest()`（`reconciler.go:60-104`）と `BuildSpecEnvelope`（`reconciler.go:294-300`）が `meta/labels` を含めた `EntranceSpec` 封筒を組み立てるようにする（`Labels` が空／`nil` のときは従来どおり `meta/labels` を省略して既存契約を保つ）。
  - `ScopedClient.CheckThenApply` / `checkThenApply`（`core/controller/roc.go:823-910`）および `ScopedClient.CheckThenApplyExact` / `checkThenApplyExact`（`core/controller/roc.go:985-1052`）の `compute` 戻り値・封筒生成（および `ExecuteWorkloadReconcile`）を拡張して `spec` と `meta/labels` の双方を `BuildSpecEnvelope`・`c.checkScope`・`c.backend.Apply` / `ApplyExact` へ引き渡す。`ApplyExact` 時、テンプレートから削除された自己 `.created` な `meta/labels/*` 葉は `ownership.PlanApplyExact` により単一 CAS `Txn` で原子的に退役させる。
  - 収束ランクについては、[[0107]] が `WorkloadSpecRank` を `core/resource.PlanApplyExactDocument`（追加予定）に基づく自然数の意味論的ランク `k`（不動点またはブロック状態へ到達するまでの `ok` 計画適用回数として全域定義；葉距離は診断情報のみでランク外）として定義するため、`o/` 文書の一部である `meta/labels` は計画の入力・不動点判定（したがって `k`）に本質的に包含され、ランク側への `meta/labels` 固有の差分加算規則は不要である。

#### 1.3 `net.nayutar/endpoints`（独立したエンドポイント記録種別）

- 解決済みエンドポイント集合は `service.status` に埋め込まず、独立リソース種別 **`net.nayutar/endpoints`**（修飾つき kind `endpoints.net.nayutar`、キー `/t/<tenant>/o/net.nayutar/endpoints/<service-name>`）として格納する。
- 埋め込み LKAL v0.3 スキーマ `core/service/endpoints.schema.lkal`（`id = "nayutar:net.nayutar/endpoints/0.1"`、`version = "0.1.0"`）を定義する。作成経路の `meta/name` 制約は `service` と同一の RFC 1123 1..63 ラベルとする。
- `spec`（閉じたレコード、`EntranceSpec`、`endpoints` コントローラが葉パス所有権を持つ）：
  - `service`（`.ref`、`required = true`、`targets = [&service.net.nayutar]`）：対応する `service` への 1 本のテナント内参照。[[0026]] の書き込み時存在検査・Cedar 認可・逆参照索引の保護を受ける。
  - `publishNotReady`（`.bool`、`required = true`）：`service.spec.publishNotReady` の写し。
  - `ports`（`.map`、`required = true`、`min-entries = 1`、`max-entries = 64`）：`service.spec.ports` の解決済み表（`targetPort` を実体化した `{protocol, port, targetPort}`）。
  - `endpoints`（`.map`、`max-entries = 1000`）：キーは対象 `unit` 名（1〜63 バイトの小文字 DNS サブドメイン、`core/work/bridge.go:21,71-73` の `maxNodeUnitIDLen = 63` と一致）。値は `def "endpoint-entry"` とし、`addresses`（`.list`、`required = true`、`min-items = 1`、`max-items = 2`、`unique = true`、正準 IPv4/IPv6 文字列、アドレス族あたり最大 1 件で [[0114]] の `status/ips` と一致）、`ready`（`.bool`、`required = true`）、`node`（`.string`、`required = true`、RFC 1123 1..63 ラベル）を持つ。
  - **ノード横断の集約**：`endpoints` は同一テナント内で条件を満たす全ノード上の `unit` を 1 つの記録へ集約する。他ノード上の `unit` IP への到達性は 0124 のクラスタ横断テナント CIDR・ノード別サブネットリース・WireGuard メッシュによるノード間ルーティングによって保証される。
  - **[[0026]] 32 参照上限の遵守**：各エンドポイント項目には `.ref` 型を使わず、文字列マップキーで `unit` 名を保持する。これにより 1 サービスあたり 32 台超（最大 1000 台）の `unit` を収容しても `refs.Check` の 32 参照上限に抵触しない。G2 で 1000 台超が必要な場合は `<service>-<shard>` への複数スライス分割へ後方互換に拡張できる。
- `status`：G1 では封筒共通の `observedGeneration` と `condition` のみ（空の閉じたレコード定義）。

### 2. `endpoints` コントローラ（`lk-reconciler` 内）の所有権・スコープ・収束規則

- `endpoints` コントローラは **`lk-reconciler`**（[[0109]]・リーダ役割 `reconciler`［[[0110]]］）内で `core/controller.RunnerCore`（[[0069]]）と `ScopedClient`（[[0051]]）により駆動する。
- **主体と `ActorID`（[[0093]]・[[0111]]・[[0112]]）**：
  - X.509 SVID パスは `spiffe://<trust-domain>/controller/endpoints`（[[0111]]、全 `lk-reconciler` レプリカで共有しリーダ役割 `reconciler` の term フェンス［[[0110]]］に束縛）。
  - `lk-gate` の `ScopeResolver` が写像する葉パス所有権 `ActorID` は **`controller:endpoints`** とする（`spiffe://` 接頭辞の `ActorID` は `core/resource/objects.go:183` により検証済み `unit` 主体専用であり、コントローラには使わない）。
- **`ControllerScope`（`EndpointsControllerScope(tenants ...string)`）**：
  - `Name = "endpoints"`、`ReadOnlySys = []SysResource{SysTenants}`（[[0112]] §4.1・§5 の全ホスト対象コントローラ共通規則に合わせ、動的テナント監視用の `SysTenants`［`/sys/tenants/`、`core/controller/scope.go` に新規追加］を読取専用で含む）、`RefSourceKinds = nil`。
  - `PrimaryKinds`：`net.nayutar/service`、`net.nayutar/endpoints`、`work.nayutar/unit`（`unit` は読み取り・一覧・watch のみ）。
  - `Writes`：
    - `net.nayutar/endpoints` の `EntranceSpec` に対する `VerbApply`・`VerbApplyExact`・`VerbDelete`（`OwnershipScopes` は `MatchExact("spec", "service")`・`MatchExact("spec", "publishNotReady")`・`MatchSubtree("spec", "ports")`・`MatchSubtree("spec", "endpoints")` の 4 規則）。
    - `net.nayutar/service` の `EntranceStatus` に対する `VerbPatchStatus`（`StatusPrefixes` は `status/observedGeneration`・`status/readyEndpoints`・`status/notReadyEndpoints`・`status/condition/Ready` の 4 接頭辞）。
  - `ScopesDisjoint`：`WorkloadControllerScope`・`UnitPlacementControllerScope`・`NodeUnitStatusScope` のいずれとも書き込み集合が完全に互いに素であることを単体試験で固定する。
- **純粋調整核 `ReconcileEndpoints` の収束規則**：
  - 入力スナップショットはテナント名、対象 `service`（不在可）、既存の対応 `endpoints`（不在可）、およびテナント内の全 `work.nayutar/unit` 一覧。ゴルーチン・時計・網・ディスク・ストア参照を一切持たない（`core/boundaries_test.go` の AST 境界検査対象）。
  - `service` が不在（削除済み）で `endpoints` が存在する場合：`endpoints` へ `ActionDelete`（`ExpectedRev = existing.Revision`）を発行する。
  - `service` が存在する場合：
    1. `meta/labels` が `service.spec.selector` の全組に一致する `unit` を抽出する。
    2. `status/phase` が終端相（`.succeeded`・`.failed`・`.stopped`）の `unit`、または `status/ips`（[[0114]] が CNI `Result.IPs` から書き込む正準 IP リスト）が空・不正（ループバック・リンクローカル・IPv4 射影 IPv6 を除外）な `unit`、あるいは `status/assignedNode` 不在の `unit` はエンドポイントから除外する。
    3. 各候補 `unit` の `ready` は `status/phase == .running && status/condition/Ready.state == .true`（[[0098]]・0119 のプローブ結果を含む）で判定する。
    4. 候補 `unit` を `unit` 名の ASCII 昇順、各 `addresses` を IPv4 → IPv6 の正準順へ整列して目標 `endpoints` spec を決定論的に組み立てる。不在なら `ActionApply`（`CreateOnly: true`）、差分があれば `ActionApplyExact`（`ExpectedRev = existing.Revision`）、一致すれば no-op とする。
    5. `service` の `status` へ `observedGeneration = service.meta.generation`、`readyEndpoints`、`notReadyEndpoints`、および一貫した理由名の `condition/Ready` を最小差分 `PatchStatus` で更新する：
       - `readyEndpoints > 0` → `state = .true`、`reason = "EndpointsReady"`
       - `readyEndpoints == 0 && publishNotReady && notReadyEndpoints > 0` → `state = .true`、`reason = "UnreadyEndpointsPublished"`
       - `readyEndpoints == 0 && !publishNotReady && notReadyEndpoints > 0` → `state = .false`、`reason = "NoReadyEndpoints"`
       - `readyEndpoints == 0 && notReadyEndpoints == 0` → `state = .false`、`reason = "NoEndpoints"`

### 3. `lk-node` による egress 連動上流転送・テナント別流量制限付きヘッドレス DNS 応答器と `/etc/resolv.conf` 注入

#### 3.1 リスナー束縛・設定と名前体系

- `lk-node`（[[0114]]）は [[0112]] のノード制限（自ノードに配置済み `unit` を持つテナントの `net.nayutar/endpoints`・`net.nayutar/service` の Get/Watch）の下で `lk-gate` から対象テナントの `endpoints` を監視する。
- `lk-node` は自ノード上で有効な各テナント $T$ について、テナント別ブリッジ `nbr-<sha256(T)[:11]>` の自ノードサブネットリース（0124）に基づくゲートウェイ IP（CNI `bridge` `isGateway: true` で割り当てた IPv4 および／または IPv6 アドレス）の **UDP 53 と TCP 53** のみに DNS リスナーを束縛する（`0.0.0.0:53`・`[::]:53` には決して束縛しない。Linux では可能なら `SO_BINDTODEVICE` で `nbr-<hash(T)>` へ束縛する）。これにより、受信ソケット自体が問い合わせ元テナント $T$ を L2/L3 境界と 1 対 1 に特定する。
- **`core/node/node.schema.lkal` の `dns` セクション（[[0114]]）**：
  - `zone`（`.string`、既定 `"nayutar.internal"`、RFC 1123 ラベル列、末尾 `.local` は mDNS 衝突回避のため不採用）。
  - `upstreams`（任意 `.list` of `.string`、明示指定時は `min-items = 1` で空配列 `[]` を拒否。上流 DNS リゾルバの `IP` または `IP:port`［ポート省略時 `53`］列）。省略時の既定値はホストの `/etc/resolv.conf` に列挙された `nameserver` 群とし、自身のテナントブリッジゲートウェイ IP は転送ループ防止のため自動的に除外する。明示指定が空または不正形式の場合は起動時に fail-closed 拒否し、既定読込で有効な上流が 0 件となったエアギャップ構成では外部転送実行時に `RCODE=2 (SERVFAIL)` を返す。
  - `staleGraceMs`（`.int`、既定 `30000`［30 秒］）。
  - `upstreamTimeoutMs`（`.int`、既定 `2000`［2 秒］）。
  - `perTenantQPS`（`.int`、既定 `200`、`1..100000`。`sim.Clock` 駆動のテナント別トークンバケット充填率［クエリ/秒］）。
  - `perTenantBurst`（`.int`、既定 `400`、`1..200000`。テナント別トークンバケット容量）。
  - `perTenantMaxInFlight`（`.int`、既定 `64`、`1..4096`。テナントあたりの同時処理・上流転送中クエリ上限）。
- **正準ゾーンと名前形式**：
  - サービス用サブドメインを **`svc.<zone>`**（既定 `svc.nayutar.internal`）とする。
  - **正準サービス FQDN**：`<service>.<tenant>.svc.<zone>.`（例：`db.alpha.svc.nayutar.internal.`）。最大長は `63 + 1 + 63 + 1 + 20 = 148` バイトであり、RFC 1035 の 253 文字／255 オクテット上限に余裕をもって収まる。
  - **正準ユニット個別 FQDN**：`<unit>.<service>.<tenant>.svc.<zone>.`（例：`db-0.db.alpha.svc.nayutar.internal.`）。最大長 `212` バイト。該当 `service` の `endpoints` に含まれ公開条件を満たす特定 `unit` の IP だけを返す（ドット付き `unit` 名は複数ラベルとして同一末尾規則で照合する）。
  - DNS 照合は RFC 1035 §2.3.3 に従い ASCII 大文字小文字を区別しない（受信 QNAME を小文字正規化して照合）。

#### 3.2 応答意味論（A/AAAA・TTL・NXDOMAIN・NODATA・上流転送・失効時動作）

- **回答集合（クラスタ内ゾーン、ヘッドレス）**：
  - テナント $T$ のリスナーが `<service>.<T>.svc.<zone>.`（または `<unit>.<service>.<T>.svc.<zone>.`）の `A` / `AAAA` 問い合わせを受けると、キャッシュ済み `net.nayutar/endpoints/<service>` から `ready == true || publishNotReady == true` を満たす全ノード分のエンドポイントの IPv4（`A`）または IPv6（`AAAA`）をすべて返す（純粋応答核 `core/dns` は正準 IP 昇順で決定論的に返す）。他ノード上の `unit` IP へは 0124 のルーティングで到達する。
  - 権威応答では `AA=1`、`RA=1`（上流転送対応リゾルバとして再帰利用可能を示す）。
  - **TTL**：正応答の TTL は **`5` 秒**とする（フェイルオーバ時の迅速な切替と、TTL 0 を誤扱うスタブリゾルバ回避の均衡）。負応答（`NXDOMAIN`・`NODATA`）の Authority 節に含める合成 `SOA` レコードの `MINIMUM` TTL も **`5` 秒**とする（RFC 2308 §2.1・§2.2）。
  - **NODATA と NXDOMAIN の厳密区別**：テナント $T$ に `<service>` が存在するが要求 QTYPE のレコードが 0 件（例：IPv4 のみのサービスへの `AAAA` 問い合わせ、または現時点で `Ready` 0 件の既存サービス）の場合は、`RCODE=0 (NOERROR)`・Answer 0 件・Authority 節に SOA を返す（NODATA、RFC 2308 §2.2）。`<service>` 自体が不在（または個別 `<unit>` が当該サービスに不在）の場合は `RCODE=3 (NXDOMAIN)`・Authority 節に SOA を返す。
  - **UDP 切り詰めと TCP フォールバック**：UDP 応答が 512 バイト（EDNS0 OPT RR 受信時はクライアント提示サイズと 1232 バイトの小さい方）を超える場合は `TC=1` を立てて返し、クライアントが同一ゲートウェイ IP の **TCP/53** へ再送して全レコードを取得できるようにする（RFC 1035 §4.2）。
- **他テナント名への `NXDOMAIN`（上流転送しない）**：
  - テナント $T$ のリスナーが `<zone>.` 配下にある別テナント $U \neq T$ の名前（`<service>.<U>.svc.<zone>.`、`<U>.svc.<zone>.` 等）を受けた場合、上流へ転送せず、$U$ や `<service>` の実在有無にかかわらず**常に `RCODE=3 (NXDOMAIN)`**（SOA 付き）を返す。他テナントの存在・サービス名の列挙オラクルを作らない。
- **ゾーン外（外部ドメイン）クエリの egress 連動上流転送と `REFUSED`**：
  - `<zone>.` 外の問い合わせ（例：`api.example.com.`）は、**当該テナント $T$ のコンパイル済み `netpol` が外部 egress を許可するときに限り** `dns.upstreams` へ転送し、それ以外のすべてのテナントには上流へ一切送信せず即座に **`RCODE=5 (REFUSED)`** を返す。
  - **コンパイル済みポリシー（`core/netpol`）からの外部 egress 許可判定**：`core/netpol` の `*CompiledPolicy`（`core/netpol/netpol.go:111-113`）に純粋関数 **`(*CompiledPolicy).PermitsExternalEgress(tenant string) bool`**（新規追加）を定義する。
    1. `cp == nil` または `cp.Tenants` に `tenant` が見つからない場合は `false`（fail-closed）を返す。
    2. `Compile`（`core/netpol/netpol.go:294-311`）により互いに素・正準整列済みの全テナント `CIDRs` 和集合 $U$ に対し、`tp.Rules`（`core/netpol/netpol.go:85-95`）に `r.Direction == DirectionEgress` かつ `r.PeerKind == PeerKindCIDR` であり、かつ `r.PeerCIDR` が $U$ に完全包含されない（すなわち同アドレス族の全テナント CIDR を区間減算した余りが非空であり、少なくとも 1 つのクラスタ外アドレスを含む）規則が 1 件以上存在するときに限り `true` を返す。
    3. `IntraTenant` モード、`PeerKindTenant` 規則（他テナント CIDR のみを展開する）、および自テナント・他テナント CIDR の内側に完全に収まる `PeerKindCIDR` 規則は外部 egress とみなさず `false` を返す。
  - **ポリシー変更の反映タイミング**：`lk-node` は `Enforcer.ApplyCompiled`（`core/netpol/enforcer.go:319`）が `nft -f -` 原子的バッチを適用するのと同一の `*CompiledPolicy` スナップショットから各テナントの `allowExternalForward[T] = cp.PermitsExternalEgress(T)` を算出し、**次の原子的 `nft -f -` 適用が成功した時点で** DNS 応答器のテナント別許可マップを原子的に入れ替える（`nft -f -` 適用失敗時は直前の許可マップを維持する）。
  - **許可時の上流転送**：`allowExternalForward[T] == true` のテナントからのゾーン外クエリは `sim.Net` 経由で `dns.upstreams` へ順に試行し（UDP 要求で上流から `TC=1` が返った場合またはクライアントが TCP 接続の場合は TCP で中継）、応答を `AA=0, RA=1` として返す。有効な上流が 0 件・全上流が到達不能・`dns.upstreamTimeoutMs` 超過の場合は `RCODE=2 (SERVFAIL)` を返す。外部 IP へのデータプレーン接続自体は引き続き `core/netpol` の `chain forward`（[[0033]]・[[0034]]・0124）が強制する。
- **テナント別 QPS および同時実行上限（常時強制）**：
  - ゾーン内応答・ゾーン外転送の別および `PermitsExternalEgress` の真偽にかかわらず、すべてのテナント $T$ に対し `dns.perTenantQPS` / `dns.perTenantBurst`（`sim.Clock` 駆動の独立トークンバケット）および `dns.perTenantMaxInFlight`（同時処理・上流転送中クエリ上限）を常時強制する。
  - トークン枯渇または同時実行上限超過の要求は上流へ送らず即座に **`RCODE=5 (REFUSED)`** を返し、単一テナントのクエリ過負荷や低速上流の占有による他テナントへの遅延波及・ファイルディスクリプタ枯渇を防ぐ。
- **Kubernetes との差分記録（`core/k8sdiff` `DIVERGE-SPEC`、[[0041]]）**：
  - Kubernetes でも CoreDNS への到達可否は `NetworkPolicy` の egress 規則に従う（全 egress 拒否下では CoreDNS にも届かず名前解決不能となる一方、CoreDNS の UDP/TCP 53 のみ開けると外部 IP egress 拒否下でもゾーン外名解決が通る）。Nayutar では自テナント内 `<T>.svc.<zone>.` 解決を `guard_input` 53 番で常に維持しつつゾーン外転送のみ `PermitsExternalEgress(T)` に連動させ未許可時は `REFUSED` とする。この意図的差異を `core/k8sdiff`（[[0041]]）の **`ClassDivergeSpec`**（`core/k8sdiff/canonical.go:23`）・**`CompareDivergeSpec`**（`core/k8sdiff/canonical.go:447`）シナリオとして記録する（実クラスタ CI 通過まで未検証骨格、`core/k8sdiff/AGENTS.md:5`）。
- **`lk-node` のビューが未同期・古い（stale）ときの振る舞い**：
  - **起動直後（初期 `watch list` ブックマーク到達前）**：テナント $T$ の `net.nayutar/endpoints` 初期一覧ブックマーク（[[0007]]・[[0023]]）を受信するまでは、`<T>.svc.<zone>.` 配下の問い合わせに **`RCODE=2 (SERVFAIL)`** を返す（誤った `NXDOMAIN` を返してスタブリゾルバに負キャッシュさせない）。
  - **接続断・再リスト中（猶予窓と fail-closed 切替）**：`lk-gate` との watch ストリーム断や `410 Gone` 再リスト中、`lk-node` は `sim.Clock` で最終正常同期時刻 `lastSyncAt` を追跡し、既定 **`staleGrace = 30s`** の間は最後の確定スナップショットを `TTL=5` で継続配信する（`lk-gate` 短時間再起動での DNS 瞬断を防ぐ）。`now - lastSyncAt > staleGrace` を超えて再同期できない場合は当該テナントのビューを失効扱いとし、`<T>.svc.<zone>.` への問い合わせに **`RCODE=2 (SERVFAIL)`** を返して古い IP（別ワークロードへ再割当済みの恐れがある IP）の配信を止める。他テナント $U \neq T$ への問い合わせは失効中も一貫して **`NXDOMAIN`** を維持し、ゾーン外クエリは直近適用済み `netpol` の `PermitsExternalEgress(T)`（許可時のみ上流転送・未許可時は `REFUSED`）とテナント別 QPS／同時実行上限の下で継続する。
- **DNS ワイヤ実装**：すでに `go.mod:71` に含まれる Go 公式拡張パッケージ `golang.org/x/net/dns/dnsmessage`（`v0.63.0`、BSD-3-Clause）を用い、純粋応答核 `core/dns`（ゾーン内解決と転送要否の判定を担う純粋関数）と薄い UDP/TCP サーバ＋上流転送外殻（`sim.Net`・`sim.Clock` 経由）に分離する。

#### 3.3 コンテナへの `/etc/resolv.conf` 注入（`unit` 単位の読み取り専用バインドマウント）

- `lk-node` は `AddCNI` 完了後・`CreateContainer` 前に、[[0114]] のユニット別パスレイアウト表に定める **`<stateDir>/sandboxes/<SandboxID>/resolv.conf`**（ディレクトリ `0755`・ファイル `0644`・root 所有、`sim.RootedDisk` 経由で一時ファイルから原子的 `rename`）へ次を生成する。
  ```text
  nameserver <tenant-bridge-gw-v4>
  nameserver <tenant-bridge-gw-v6>
  search <tenant>.svc.<zone>
  options ndots:2
  ```
  （`nameserver` 行は当該テナントに構成されたアドレス族のゲートウェイ IP のみを出力する。）
- `core/node/containerd` は `unit` 内の全コンテナの OCI マウント一覧へ `{Source: <unit-resolv-path>, Destination: "/etc/resolv.conf", Type: "bind", Options: ["rbind", "ro"]}` を自動注入する。`ValidateUnitSpec`（`core/work/admission.go:31`）および `ToNodeUnit`（`core/work/bridge.go:60`）はユーザー宣言の `mounts` が `/etc/resolv.conf` を `destination` に指定することを fail-closed で拒否し、衝突と改ざんを防ぐ。
- **`options ndots:2`**：ドット 0 個のサービス短縮名 `<service>`（例：`db` → `db.<tenant>.svc.<zone>.`）およびドット 1 個のユニット個別短縮名 `<unit>.<service>`（例：`db-0.db` → `db-0.db.<tenant>.svc.<zone>.`）が `search <tenant>.svc.<zone>` で即座に展開される一方、ドット 2 個以上の外部ドメイン名（例：`api.example.com`）や正準 FQDN は不要な検索サフィックス試行を行わず直接解決・上流転送（許可時）または `REFUSED` 応答される。
- ティアダウン時の回収は [[0114]] のユニット別パスレイアウト表に従い、LIFO ティアダウン時に `<stateDir>/sandboxes/<SandboxID>/resolv.conf` を冪等に削除する。

### 4. `netpol` の変更：`guard_input` 内への自テナントゲートウェイ宛て UDP/TCP 53 限定例外（[[0034]] 決定 3 の部分改訂）

- 本決定は [[0034]] 決定 3（`guard_input`）を部分改訂する（[[0034]] の既存行は変更せず、本 ADR の `depends-on: ["0034"]` と本項によって差し替え範囲を限定明示する）。
- `core/netpol` へ新規追加する配備オプション（例：`RenderOptions`）またはテナント配備メタデータに、各テナント $T$ の任意フィールド `DNSGateways []netip.Addr`（IPv4 および／または IPv6 の単一ホストアドレス）を追加する。`CheckDeployable`（`core/netpol/deploy.go:36`）は、すべての `gw ∈ T.DNSGateways` がユニキャストアドレスであり、かつ **$T$ 自身のノードサブネット／`CIDRs` 内に含まれること**（IPv4 射影 IPv6 不可）を検査し、違反時は `DeployError`（`core/netpol/deploy.go:20`）で fail-closed 拒否する。
- `writeGuardInput`（`core/netpol/nft.go:485-531`）の規則順を維持したまま、手順 3・4（`nbr-<T>` からの送信元 CIDR 束縛と送信元詐称遮断）および手順 5（`ct state { established, related } accept`、`core/netpol/nft.go:518`）の**後ろ**、末尾の `iifname "nbr-*" drop`（`core/netpol/nft.go:529`）の**前**に、テナント $T$ ごと・`gw ∈ T.DNSGateways` ごとに次の規則だけを追加する。
  ```nft
  iifname "nbr-<hash(T)>" ip daddr <gw-v4> udp dport 53 accept
  iifname "nbr-<hash(T)>" ip daddr <gw-v4> tcp dport 53 accept
  iifname "nbr-<hash(T)>" ip6 daddr <gw-v6> udp dport 53 accept
  iifname "nbr-<hash(T)>" ip6 daddr <gw-v6> tcp dport 53 accept
  ```
- **不変に保つ部分**：
  - `guard_forward`・`chain forward`・`tenant_<T>`・`tenant_<T>_in`・`table bridge nayutar` の規則と意味論は本 ADR では変更しない。
  - `guard_input` における未知 `nbr-*` 遮断、送信元 CIDR 束縛、他テナントゲートウェイやホスト他ポートへの入力遮断、および `DNSGateways` 未指定時の出力バイト列は完全に不変とする。

### 5. 保護対象 Lean 仕様への影響と検証オラクル

1. **保護対象 Lean 定義・定理への影響（ユーザー適用要件、[[0042]]）**：
   - **`spec/Nayutar/Esr.lean`（変更あり）および `esr` DRT**：`work.WorkloadUnitScope()` の `meta/labels` 追加と `ReconcileWorkload` のラベル伝播に対応し、ユーザー所有の `spec/Nayutar/Esr.lean` で以下を一貫更新する：
     - `workloadControllerScope`（`spec/Nayutar/Esr.lean:443-475`）の `ownershipScopes` に `{ matchKind := .subtree, prefixPath := ["meta", "labels"], allowDelete := true }`（`MatchKind.subtree`、`spec/Nayutar/Esr.lean:205-209`）を追加。
     - `UnitTemplate`（`spec/Nayutar/Esr.lean:569-579`）と `UnitItem`（`spec/Nayutar/Esr.lean:652-659`）に `labels : List (String × String) := []` を追加し、`validUnitTemplate` / `validSpecMapKeys` / `StoreSnapWellFormed`（`spec/Nayutar/Esr.lean:1585`）でラベル文法を検査し、`unitWorkloadSame`（`spec/Nayutar/Esr.lean:1841`）に `u1.labels = u2.labels` を追加。
     - `Action`（`spec/Nayutar/Esr.lean:680-690`）へラベル伝播と `specLeafPaths` の `["meta", "labels", k]` 出力を追加。
     - `reconcileWorkload`（`spec/Nayutar/Esr.lean:1147`）・`wlRecomputeAction`（`spec/Nayutar/Esr.lean:1885`）・`applyWorkloadAction`（`spec/Nayutar/Esr.lean:1455`）で `template.labels` と既存 `UnitItem.labels` を比較・伝播する。なお [[0107]] により `Esr.lean` のランクは文書（`meta/labels` を含む）と `own/` に対する抽象 `applyExactPlan` に基づく自然数の意味論的ランク `k` として定義されるため、本 ADR 独自の `workloadSpecRank` 葉差分加算は行わない。
     - 対応して `nayutar-drt esr`（`core/drt`）のエンコード・照合器を更新し、Go 実装と Lean モデルの 1 対 1 一致を保つ。
     - **意味が変わる `spec/Nayutar/Statements/Esr.lean` の全保護定理（全 19 定理中 15 定理）**：本 ADR 独自のランク非依存変更のうち、`reconcileWorkload`（`:1147`）は `wlStartStep`（`:2007`）・`wlReadUnitsStep`（`:2013`）→ `wlReadStep`（`:2035`）→ `wlOwnStep`（`:2218`）→ `Next`（`:2229`）・`OpenWorkloadNext`（`:2270`）→ `Spec`（`:2437`）・`SpecWF`（`:2455`）・`OpenWorkloadSpec`（`:2413`）・`OpenWorkloadSpecWF`（`:2473`）・`hasCrossControllerStaleCacheCASRetry`（`:2499`）へ推移し、`unitWorkloadSame`（`:1841`）は `UnitsWorkloadSame`（`:1848`）→ `workloadPreserved`（`:1869`）→ `placementGuaranteeStep`（`:2299`）・`PlacementGuarantee`（`:2322`）および `workloadRelyStep`（`:2308`）・`WorkloadRely`（`:2325`）へ推移する。さらに `UnitTemplate`・`UnitItem`・`Action` の `labels` 欄追加と `StoreWellFormed`（`:1597`）・`Init`（`:2399`）の変更が全クラスタ状態型に波及する。したがって `spec/Nayutar/Statements/Esr.lean` で意味が変わる保護定理は以下の **15 定理**である：
       - **本 ADR のランク非依存変更（`reconcileWorkload`・`workloadControllerScope`・`unitWorkloadSame` の推移閉包：`Next`・`OpenWorkloadNext`・`Spec`・`SpecWF`・`OpenWorkloadSpec`・`OpenWorkloadSpecWF`・`PlacementGuarantee`・`WorkloadRely`・`hasCrossControllerStaleCacheCASRetry`）に直接影響を受ける 11 定理**：`workload_guarantee`（`:36`）・`workload_core_esr`（`:42`）・`placement_guarantee`（`:49`）・`two_layer_composed_core_esr`（`:65`）・`spec_is_realizable`（`:80`）・`spec_iff_specWF`（`:98`）・`open_workload_spec_iff`（`:102`）・`spec_machine_closed`（`:110`）・`open_workload_spec_machine_closed`（`:117`）・`esr_spec_witness`（`:139`）・`reconcile_workload_in_scope`（`:153`）。
       - **`UnitTemplate`・`UnitItem`・`Action` の型変更および `StoreWellFormed`・`Init` の整形式性変更を通じて意味が変わる残り 4 定理**：`placement_core_esr`（`:55`）・`open_placement_spec_iff`（`:106`）・`open_placement_spec_machine_closed`（`:128`）・`reconcile_placement_in_scope`（`:161`）。
       - なお [[0107]] の意味論的ランク・`ClusterConfig`・`UnitItem.own`・`applyExactPlan` 等に伴う保護定義変更も同じく上記 **15/19 定理**（純粋時相核 4 定理を除く全非時相定理）に影響するが、それらランク・計画側の保護定義変更は [[0107]] が所有し本 ADR では変更しない。
       - 意味が変わらないのは、状態型 `S` について多相な純粋時相論理の 4 定理（`temporal_wf1`［`:9`］・`temporal_leadsTo_nat_rank`［`:18`］・`temporal_core_composition`［`:24`］・`temporal_machine_closure`［`:84`］）のみである。
       - これらの定義・定理への反映は、対応する Go/DRT 変更に先立ち**ユーザー自身がリポジトリ外パッチから適用**する。エージェントは保護対象ファイルを一切編集しない。
   - **`spec/Nayutar/Netpol.lean` および `spec/Nayutar/Statements/Netpol.lean`（変更なし）**：[[0034]] 決定 7 および `core/netpol/AGENTS.md:7,12` のとおり、`guard_input` は `spec/Nayutar/Netpol.lean` のモデル範囲外であり、`Compile`・`Evaluate`・`CompileNft`・`EvalNft` は本 ADR で変更しない。したがって既存 10 定理（`invalid_conn_dropped`・`established_related_accepted`・`compile_tenants_cidrs_disjoint`・`default_deny_cross_tenant_when_no_rules`・`intra_tenant_allow_mode_accepts`・`cross_tenant_requires_mutual_allow`・`external_transit_always_dropped`・`chain_names_disjoint`・`compiled_nft_matches_evaluate`・`compile_order_independent`）はすべて無変更のまま成立し続ける。
2. **スキーマ・純粋調整核・所有権境界試験**：
   - `lkal schema check` で `core/service/service.schema.lkal`・`core/service/endpoints.schema.lkal` および改訂 `core/work/workload.schema.lkal` を検証し、`core/service` 単体試験で作成時 `meta/name` 63 バイト・`.` 拒否、`(protocol, port)` 重複拒否、`mode` 未知値拒否、`endpoints` 1000 件上限と `.ref` 1 本制限を確認する。
   - `core/controller` で `ReconcileEndpoints` の純粋性（`core/boundaries_test.go`）、`unit` 入力順不変性、セレクタ一致、`Ready` と `publishNotReady` の切替と 4 種の条件理由名、終端相・IP 欠落除外、`service` 削除時の `endpoints` 削除、`ScopesDisjoint`（`workload`・`unit-placement`・`node` 全組）を検証する。
3. **`clustersim` 決定論的収束オラクル（`core/sim/clustersim`）**：
   - `workload` → 子 `unit`（ラベル伝播）→ 複数ノード配置 → `lk-node` による `status/ips`・`Ready` 更新 → `endpoints` コントローラ → `net.nayutar/endpoints` 収束、および `unit` の `Ready=false` 化・退避・`service` 削除でのエンドポイント除去を同一シード `TraceHash` 一致付きで検証する。
4. **DNS 応答器単体・プロトコル試験（`core/dns`・`core/netpol`）**：
   - `core/netpol` 単体試験で `(*CompiledPolicy).PermitsExternalEgress` の厳密性（ルール 0 件→`false`、`PeerKindTenant` のみ→`false`、他テナント CIDR に完全包含される `PeerKindCIDR`→`false`、外部アドレスを含む `DirectionEgress` `PeerKindCIDR`→`true`、IPv4/IPv6 双方の区間差分境界）を検証する。
   - `golang.org/x/net/dns/dnsmessage` で構築した生 DNS パケットおよび Go 標準ライブラリ `net.Resolver`（ローカル UDP/TCP サーバおよび模擬上流 DNS サーバ相手）により、`A`/`AAAA` 解決、個別 `<unit>.<service>` 解決、TTL=5、既存サービスの空族 `NODATA`、不在サービス `NXDOMAIN`、他テナント名の無条件 `NXDOMAIN`（上流へ転送されないことも確認）、ゾーン外ドメインの egress 連動転送（未許可テナントは上流無通信で `REFUSED`、許可テナントは `dns.upstreams` 転送・TCP フォールバック・上流全滅時 `SERVFAIL`、ポリシー変更が次の原子的 `ApplyCompiled` で即時反映されること）、テナント別 QPS トークンバケットと `perTenantMaxInFlight` 超過時の `REFUSED` および他テナント非干渉（`sim.Clock` 駆動）、512 バイト超の `TC=1` → TCP/53 再送、初期未同期 `SERVFAIL`、`sim.Clock` 駆動による `staleGrace`（30 秒）内継続と超過後 `SERVFAIL`、再同期復帰、および生成 `/etc/resolv.conf` の `options ndots:2` を検証する（`t.Skip` 禁止）。
5. **実カーネル `nftables` 試験（`//go:build linux && nftables`）および Kubernetes 差分オラクル（`core/k8sdiff`）**：
   - **前提条件**：試験用 `netns` 内で `net.bridge.bridge-nf-call-iptables=0`（および IPv6 時は `net.bridge.bridge-nf-call-ip6tables=0`）を設定する（`core/netpol.CheckBridgeNetfilter`［`core/netpol/enforcer.go:284-289`］の要件；ホスト側で `br_netfilter` がロードされている場合、新規 `netns` の既定値は `1` で開始する）。
   - `core/netpol/nftables_input_linux_test.go` に追加し、実 `netns`・テナント別ブリッジ `nbr-alpha` / `nbr-beta`・実 `nft -f -`・実 UDP/TCP 53 リスナーを用いて、(a) `alpha` 内コンテナから `alpha` ゲートウェイ IP の UDP/TCP 53 への到達成功、(b) `alpha` ゲートウェイ IP の TCP/UDP 54 や TCP 80 への到達拒否、(c) `alpha` から `beta` ゲートウェイ IP の UDP/TCP 53 への到達拒否、(d) `alpha` からホストの別インターフェース IP の UDP/TCP 53 への到達拒否、(e) `alpha` ブリッジ上で `beta` の送信元 IP を詐称した `alpha` ゲートウェイ 53 宛てパケットの拒否（および規則削除変異で失敗すること）を検証する。
   - `core/k8sdiff`（[[0041]]）へ、外部 egress 拒否下および許可下でのゾーン外名解決とクラスタ内名解決の差異（Kubernetes CoreDNS 到達性 vs Nayutar テナント内維持＋ゾーン外 `REFUSED`/転送切替）を `ClassDivergeSpec`・`CompareDivergeSpec` シナリオとして追加する。

検証コマンド（実装時に通過すべきゲート）：

```sh
lkal schema check core/service/service.schema.lkal core/service/endpoints.schema.lkal core/work/workload.schema.lkal
go test ./core/service/... ./core/dns/... ./core/controller/... ./core/netpol/... ./core/work/... ./core/sim/clustersim/... ./core/k8sdiff/...
go test -tags etcd ./core/controller/...
go test -tags "linux nftables" ./core/netpol/...
go test -tags drt ./core/drt/...
(cd spec && lake build)
go build -o "${TMPDIR:-/tmp}/check-protected-theorems" ./cmd/check-protected-theorems && "${TMPDIR:-/tmp}/check-protected-theorems"
(cd spec && lake comparator)
```

## 根拠（調査結果・出典）

### 内部不変条件

- **テナント最上位キー空間と namespace 不在（[[0001]]・[[0006]]・[[0022]]）**：すべてのオブジェクトは `/t/<tenant>/o/<group>/<kind>/<name>` に属し、テナント名は 1〜63 バイトの RFC 1123 ラベルで固定されている。DNS 階層に `<namespace>` を持ち込まず `<service>.<tenant>.svc.<zone>.` とすることで、キー空間と DNS 空間の 1 対 1 対応が崩れない。
- **32 参照上限（[[0026]]）**：`core/resource/refs` は 1 オブジェクトの `spec` 内 `.ref` 参照先を 32 件に制限する。`endpoints` が各 `unit` を `.ref` で指すと 32 レプリカ超のサービスを表現不能になるため、親 `service` への 1 本だけを `.ref` とし、`unit` 一覧は文字列マップキーとする必要がある。
- **既定拒否と送信元束縛の順序（[[0034]]、`core/netpol/nft.go:485-531`）**：`guard_input` は手順 3・4 で `nbr-<T>` からの送信元 IP をテナント $T$ の CIDR へ束縛したあとに許可規則を置く設計である。ポート 53 例外をその直後に配置し、かつ宛先を単一ゲートウェイ IP `<gw>` のみに絞ることで、送信元詐称・他テナントゲートウェイへの越境・ホスト他サービス露出をすべて防げる。
- **書き込み範囲の非重複性（[[0051]]・[[0098]]、`core/controller/scope.go`）**：`unit` の書き込みは `workload`（親所有 spec + `meta/labels`）・`unit-placement`（`spec/placement` + `Scheduled`/`Evicted`）・`lk-node`（[[0114]]・0119 のノード所有ステータスパス群）で分割されている。`endpoints` コントローラを `unit` 読み取り専用かつ `endpoints` spec＋`service` status 専用に閉じることで、既存コントローラ群との競合・破壊を構造的に排除できる。

### 一次資料（外部仕様）

- Kubernetes Documentation — Service（Headless Service・`publishNotReadyAddresses`・Kubernetes v1.37 準拠）：https://kubernetes.io/docs/concepts/services-networking/service/
- Kubernetes Documentation — DNS for Services and Pods（`search`・`ndots`・Headless A/AAAA レコード）：https://kubernetes.io/docs/concepts/services-networking/dns-pod-service/
- Kubernetes Documentation — EndpointSlices（`conditions.ready` による準備状態分離と大規模エンドポイント設計）：https://kubernetes.io/docs/concepts/services-networking/endpoint-slices/
- RFC 1035 — Domain Names - Implementation and Specification（§2.3.4 ラベル 63 オクテット・全体 255 オクテット・TTL 32 ビット正整数、§4.2 TCP フォールバック）：https://www.rfc-editor.org/rfc/rfc1035
- RFC 2181 — Clarifications to the DNS Specification（§8 TTL 範囲・§11 名前構文）：https://www.rfc-editor.org/rfc/rfc2181
- RFC 2308 — Negative Caching of DNS Queries（§2.1 NXDOMAIN・§2.2 NODATA と Authority SOA）：https://www.rfc-editor.org/rfc/rfc2308
- RFC 8499 — DNS Terminology（権威サーバ・NXDOMAIN・NODATA・TTL の正準定義）：https://www.rfc-editor.org/rfc/rfc8499
- Go Extended Library `golang.org/x/net/dns/dnsmessage`（`go.mod:71` 既存依存 `v0.63.0`、RFC 1035 ワイヤパーサ／ビルダー）：https://pkg.go.dev/golang.org/x/net/dns/dnsmessage

## 検討した代替案

1. **エンドポイント集合を `net.nayutar/service` の `status/endpoints` に埋め込む案（不採用）**
   - 独立した `net.nayutar/endpoints` 種別を設ける代わりに `service` の `status` へ全バックエンド IP を書き込む案。
   - **棄却理由**：(a) `unit` の IP/Ready 変動のたびに `service` 本体の `mod_revision` が更新され、人間の `service` 更新や将来のコントローラと CAS 競合する。(b) `lk-node` や将来の G2 eBPF データプレーン（0080）へ `service` 全体の読み取り権限を与える必要が生じ、最小権限（[[0051]]・[[0112]]）に反する。(c) 将来の大規模エンドポイント分割（EndpointSlice 相当）やセレクタ無し手動エンドポイントへ拡張する余地を塞ぐ。
2. **クラスタ共通の集中 DNS ポッド（CoreDNS 相当）を 1 テナントまたはシステム空間で立てる案（不採用）**
   - Kubernetes と同様にクラスタ内へ集中 DNS ワークロードを配備し、全テナントからそこへルーティングする案。
   - **棄却理由**：(a) G1 には VIP/L4 ロードバランシングが無い（0080 へ送付済み）ため、集中 DNS 自身の可用性・固定 IP 到達性が鶏卵問題になる。(b) 全テナントから共通 DNS へ `forward` 越境許可を開くと、テナント間通信遮断モデル（[[0033]]）に特例を増やし、単一マルチテナント DNS サーバ上で送信元 IP ベースのテナント識別ミスによる情報漏洩リスクを生む。(c) `lk-node` が各テナントブリッジのゲートウェイ IP ごとに専用ソケットで直接応答すれば、L2/L3 隔離がそのまま DNS のテナント境界になり、単一障害点も無い。
3. **ゾーン外（外部ドメイン）クエリを `netpol` の egress 許可と無関係に常時上流転送する案（不採用）**
   - 外部 egress を許可していないテナントであってもゾーン外クエリを常に上流リゾルバへ転送する案。
   - **棄却理由**：外部 IP 通信を既定拒否で遮断しているテナント内の悪意あるコンテナが、DNS クエリ名に秘密データをエンコードして外部権威サーバへ送信する DNS トンネリングによるデータ持ち出し経路を常に開いてしまう。コンパイル済み `netpol` の `PermitsExternalEgress(tenant)` と連動して外部 egress 許可テナントのみ転送し、未許可テナントには `REFUSED` を返すことで、外部通信を行うワークロードの実用性と既定拒否テナントの持ち出し防止を両立できる。
4. **`/etc/resolv.conf` に `options ndots:5`（Kubernetes 既定）または `options ndots:1` を採用する案（不採用）**
   - `ndots:5` は外部ドメイン（例：`api.example.com`、ドット 2 個）のたびに不要な検索パス問い合わせを増幅する。一方 `ndots:1` ではドット 1 個のユニット個別短縮名 `<unit>.<service>`（例：`db-0.db`）が検索展開されない。`options ndots:2` とすることで、`<service>` と `<unit>.<service>` の両方を 1 回の検索で解決しつつ、2 ドット以上の外部ドメインや正準 FQDN への無駄な検索増幅を防げる。
5. **DNS ワイヤ層に `github.com/miekg/dns` を新規依存として導入する案（不採用）**
   - 高機能なサードパーティ DNS ライブラリ `github.com/miekg/dns` を `go.mod` へ追加する案。
   - **棄却理由**：`lk-node` のテナント別 DNS は権威応答（`A`/`AAAA`/`SOA`/`OPT` と `NXDOMAIN`/`NODATA`/`SERVFAIL`）と生パケットの単純上流転送に閉じており、ゾーンファイル解析・DNSSEC 署名・TSIG・AXFR を必要としない。既に `go.mod:71` に存在する `golang.org/x/net/dns/dnsmessage` を使えば新規サードパーティ依存と脆弱性面を増やさず、外部作用ゼロの純粋核 `core/dns` を簡潔に保てる。
6. **他テナント名への問い合わせに `REFUSED` を返す案（不採用）**
   - 異テナント名を受けたとき `NXDOMAIN` ではなく `REFUSED` を返す案。
   - **棄却理由**：`REFUSED` は「このゾーン構造に別テナントが存在し権限で拒否した」情報を返し得るとともに、スタブリゾルバによっては次段 nameserver へのフォールバックやリトライを誘発する。存在有無を問わず一貫して `NXDOMAIN` を返すことで、テナント存在列挙を完全に封じ、隔離を単純明快にできる。
7. **`service.spec.selector` で `work.nayutar/workload` を直接選択する案（不採用）**
   - `unit` ではなく `workload` のラベルを照合し、コントローラが `workload` 経由で配下 `unit` を辿る案。
   - **棄却理由**：IP アドレスと `Ready` 状態を持つ実体は `unit` であり、単独 `unit`（`workload` を持たない `unit` や `job` 由来 `unit`［0119］）を統一的に扱えない。Kubernetes でも `Service` は `Deployment` ではなく `Pod` のラベルを選択する。`workload` から子 `unit` へ `spec/template/labels` を伝播し、`service` は常に `unit.meta.labels` だけを選択する構造が正規である。

## 影響とトレードオフ

- **得るもの**：
  - テナント隔離・既定拒否 `netpol`・送信元詐称防止を一切緩めることなく、同一テナント内で複数ノードに分散した `unit` 間のサービス発見（0124 の WireGuard メッシュ上）と、外部 egress 許可テナントに対する外部ドメイン名前解決を G1 から安定運用できる。
  - テナント別ゲートウェイ IP 束縛・異テナント `NXDOMAIN`・外部 egress 未許可テナントへの `REFUSED`・テナント別 QPS／同時実行上限により、マルチテナント DNS の情報漏洩面・DNS トンネリング経路・ノイジーネイバー負荷・単一障害点を同時に排除できる。
  - `net.nayutar/service` と `net.nayutar/endpoints` の分離により、G2 の eBPF VIP/L4 データプレーン（0080）や L7 Endpoint Picker へ破壊的スキーマ変更なしで接続できる。
- **失うもの・制約**：
  - G1 では仮想クラスタ IP（VIP）・L4 ポート変換（`port != targetPort` の自動変換）・セッションアフィニティは提供しない（クライアントはヘッドレス A/AAAA で得た IP 群の `targetPort` へ直接接続する。VIP/L4 は 0080 の G2 範囲）。
  - テナント越境サービス発見（Export/`Binding` 経由のクロステナント DNS）は本 ADR の範囲外であり、Export/`Binding` ADR で別途拡張する。
- **引き受けるリスクと緩和策**：
  - 外部 egress 許可テナントであっても、特定 CIDR（例：自社 API 網）だけへの egress 規則しか持たない場合に DNS クエリ自体は `dns.upstreams` 経由で外部権威サーバへ到達し得る。厳格なドメイン単位制御が必要な環境では、運用者が `dns.upstreams` に内部フィルタリングリゾルバを指定する。
  - `lk-node` と `lk-gate` の長期分断時、`staleGrace`（30 秒）超過後は自テナントゾーンが `SERVFAIL` となり新規クラスタ内解決が止まる（稼働中の既存 TCP 接続は影響を受けない）。古い IP への誤配信より fail-closed を優先する意図的トレードオフであり、`dns.staleGraceMs` で調整可能とする。
  - `guard_input` のポート 53 例外は Lean モデル外であるため、規則順の退行（送信元束縛より前に置かれる等）は実カーネル `//go:build linux && nftables` 試験とゴールデン試験で継続的に検知する。
- **今後の検証ゲート**：
  - 保護対象 `spec/Nayutar/Esr.lean` パッチのユーザー適用後、`core/service`・`core/dns`・`core/controller`・`core/netpol`・`core/node` の実装と上記オラクル通過、および E2E 検証オラクル（0122）でのサービス名解決・ノード横断疎通確認をもって本 ADR の実現を確認する。

## 関連ADR

- [[0001]]：動かさない前提（namespace 非導入・Kubernetes 代替・オラクル先行）
- [[0006]]・[[0022]]：テナント最上位キー空間と RFC 1123 テナント名文法
- [[0007]]・[[0023]]：watch キャッシュと初期一覧ブックマーク
- [[0016]]・[[0033]]・[[0034]]：既定拒否 `nftables` ネットワークポリシー・テナント別ブリッジ・`guard_input`（本 ADR で [[0034]] 決定 3 を部分改訂）
- [[0025]]・[[0026]]・[[0027]]・[[0088]]・[[0101]]：封筒・`.ref` 32 上限と逆参照索引・LKAL スキーマ・作成時 `meta` 制約・`WithSpecValidator`
- [[0031]]・[[0089]]・[[0098]]・[[0114]]：`lk-node` 実行基盤・複数コンテナ・ノード側ステータス書込器・`unit` IP 報告と `node.schema.lkal` の `dns` 枠
- [[0037]]・[[0051]]・[[0069]]：`workload`/`unit` 種別・コントローラ SDK `InScope`/`ScopesDisjoint`・`RunnerCore`（本 ADR で `workload` テンプレートラベル伝播と `WorkloadUnitScope` へ `meta/labels` を追加）
- [[0041]]：Kubernetes 差分オラクル（`ClassDivergeSpec`・`CompareDivergeSpec` による egress 連動 DNS 転送の差分記録）
- [[0042]]：保護対象 Lean モデルの推移的閉包保護とユーザー適用手順
- [[0093]]・[[0109]]・[[0110]]・[[0111]]・[[0112]]：SPIFFE ID・`ActorID` 分離、制御面プロセス構成（`lk-gate`・`lk-reconciler`）、`reconciler` リーダ選出、内蔵 CA、mTLS とサーバ側 Cedar 認可（Node Restriction）
- [[0100]]：`net.nayutar/networkpolicy` の `KindSchema` / `DecodeBundle` 一本化
- [[0107]]：`PlanApplyExactDocument` に基づく自然数の意味論的収束ランク `k`（不動点またはブロック状態へ到達するまでの `ok` 計画適用回数として全域定義、`meta/labels` を文書の一部として本質的に包含）と `Esr.lean` の 15/19 保護定理へ影響するランク・計画側変更の所有
- [[0120]]：`workload`/`node` スキーマ版上げ
- 後続の 0124（0124 が本 ADR に依存するため `depends-on` 辺は張らない）：クラスタ横断テナント CIDR・ノード別サブネットリース・WireGuard メッシュによるノード間ルーティング（複数ノードにまたがるエンドポイント IP 到達性を実現する）
- 後続・兄弟 ADR：0080（G2 eBPF VIP/L4）、0083（K8s 差分オラクル `netpol`）、0116（ホストポート公開）、0119（プローブによる `unit` の `status/condition/Ready` 生成元）、0122（G1 前結合オラクル）
