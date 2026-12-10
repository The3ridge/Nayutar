---
title: unit の配置 Txn 内で Objects が維持する /sys/host-ports 索引と netpol 原子的 nftables バッチでホストポート DNAT/SNAT を生成する
status: accepted
date: 2026-12-08
depends-on: ["0001", "0004", "0006", "0013", "0016", "0022", "0025", "0026", "0027", "0030", "0031", "0033", "0034", "0037", "0041", "0042", "0051", "0089", "0092", "0100", "0101", "0109", "0110", "0112", "0114", "0115", "0120"]
---

# 0116: unit の配置 Txn 内で Objects が維持する /sys/host-ports 索引と netpol 原子的 nftables バッチでホストポート DNAT/SNAT を生成する

## コンテキスト

Nayutar のテナント内ワークロード（`work.nayutar/unit`）はテナント専用 Linux ブリッジ（`nbr-<sha256(tenant)[:11]>`）上の非重複プライベート CIDR へ接続され、`table inet nayutar` の `chain forward`（`policy drop`）および `guard_forward`・`guard_input`（[[0016]]・[[0033]]・[[0034]]）によって既定で外部からの着信が遮断されている。一方、ノード上のエッジプロキシ、開発・検証時のホストからの直接接続、またはノード単位で待ち受けるシステム系ワークロードをホストのネットワークポートへ公開する手段（Kubernetes における `hostPort` 相当）が必要である。

この機能を実現するにあたり、以下の技術的・セキュリティ上の制約を満たさなければならない。

1. **CNI `portmap` プラグインの不採用と単一原子的バッチ強制**：`core/node/cni/cni.go:27-31` は実行可能な CNI プラグインを `loopback`・`bridge`・`host-local` の 3 種に固定しており、`portmap` は許可していない。CNI `portmap` は外部プロセスとして別テーブルへルールを書き込むため、`netpol` の原子的 `nft -f -` 置換と整合せず、またクラスタ横断の所有権調停を持たず、実際に `nftables` バックエンドで非ローカル宛先パケットを誤捕捉する脆弱性（CVE-2025-67499、`containernetworking/plugins` v1.6.0–v1.8.0）を生じた前例がある。ホストポートの DNAT/SNAT と対応する `forward` 転送ディスパッチ（所有テナントの `ingress` ポリシーチェイン評価へ委譲）は、すべて `core/netpol` の単一原子的 `nft -f -` バッチ内で一元生成する。
2. **マルチテナント間でのホストポート競合防止と孤立エントリ排除**：`unit` は `/t/<tenant>/o/work.nayutar/unit/<name>` に分離格納される（[[0006]]）ため、テナント別キー空間だけでは異なる 2 テナントが同一ノードの同一 `(hostIP, hostPort, protocol)` を同時に要求する競合を防げない。さらに、配置書き込みとは別トランザクションの外部登録簿にするとクラッシュ時の孤立エントリ回収（orphan GC）と順序レースが発生する。[[0026]] の逆参照索引（`ref/`）の前例にならい、`lk-gate` 内の `core/resource.Objects` が `unit` の配置・変更・削除 `Txn` と**同一の原子的 etcd `Txn` 内**でクラスタ共通の `/sys/host-ports/` 索引を維持する構造を採る。
3. **最小露出と既定拒否・ホストローカル乗っ取り防止の堅持**：`hostIP` 省略時はループバック限定 **`127.0.0.1`** を既定とするが、`nat_output` DNAT はホストローカルの `127.0.0.1` 宛て通信やノード自身の待ち受けポート（WireGuard UDP ポート等を含む）宛て通信をホスト側待受プロセスより先に奪い得る。ノード設定の任意マップ `hostPorts.allowedRanges`（省略時は全面無効；起動時にノード自身の全待ち受けポートとの同一プロトコル重複を拒否、[[0114]]）および `lk-gate` 入口での必須 Cedar アクション **`BindHostPort`**（[[0112]]）を重ねて強制し、さらに公開対象として宣言された `(unitIP, protocol, containerPort)` 以外のポート侵入および他テナントからの越境迂回を一切許さない。
4. **Kubernetes 代替としての正規の責務分離（[[0001]]・0080・[[0115]]）**：G1 ではクラスタ横断の VIP / L4 ロードバランシングを扱わない（0080 へ送付済み）。ノード局所のポート束縛とクラスタ横断の `NodePort` サービスを混同してはならない。

## 決定

### 1. ホストポートの宣言場所と `hostIP` 既定値 `"127.0.0.1"`（`DIVERGE-SPEC`）

- ホストポートは `net.nayutar/service`（[[0115]]）ではなく、**`work.nayutar/unit` の `spec/containers/<name>/ports`**（および `work.nayutar/workload` の `spec/template/containers/<name>/ports`、`core/node/node.schema.lkal` の `def "container-spec"`）に宣言する。
- **Kubernetes 代替としての設計正当性**：
  1. `hostPort` は単一ノード上の具体的な `(hostIP, hostPort, protocol)` を 1 つの `unit` 実体へ専有束縛する**配置制約（scheduling constraint）**であり、`lk-scheduler`（0121）が配置先ノードの空きポートを判定する入力となる。
  2. G1 の `net.nayutar/service` はヘッドレス DNS のみであり、ノード間 L4 転送や VIP を持たない（0080・[[0115]]）。もし `service` へ `hostPort` を置くと、`replicas > 1` や複数ノード配置時に「どのノードのどの実体へ転送するか」が破綻し、G2 で `service` 上に本来のクラスタ横断 `NodePort` / `ClusterIP` L4 ロードバランシング（0080）を導入する際に意味論が衝突する。
  3. Kubernetes の `Pod.spec.containers[].ports[]`（`containerPort`・`hostPort`・`hostIP`・`protocol`）と 1 対 1 に対応し、`core/k8smap` の変換契約も歪まない。
- **LKAL v0.3 スキーマ拡張（[[0037]]・[[0089]] の部分改訂、スキーマ版上げは [[0120]] に従う）**：`core/work/unit.schema.lkal`・`core/work/workload.schema.lkal`・`core/node/node.schema.lkal` の `def "container-spec"` へ `field "ports"`（`.map`、`max-entries = 32`、キーは RFC 1123 小文字ラベル `1..63` 文字）と `def "container-port"` を追加する。
  - `containerPort`（`.int`、`required = true`、`min = 1`、`max = 65535`）
  - `protocol`（`.enum`、`default = .tcp`、`values = [.tcp, .udp]`）
  - `hostPort`（`.int`、`min = 1`、`max = 65535`、任意。省略時は情報提供・サービス参照用のコンテナポート宣言のみ）
  - `hostIP`（`.string`、任意。`hostPort` 指定時のみ許可。省略時の既定値は **`"127.0.0.1"`**）
- **書き込み時・変換時の不変条件検証（`WithSpecValidator`［[[0101]]］・`ToNodeUnit`）**：
  - `hostPort` 未指定での `hostIP` 指定は fail-closed 拒否する。
  - 1 `unit` 全体の合計 `hostPort` 宣言数は **最大 16 件** に制限する（単一 etcd `Txn` の操作数上限 128 に確実に収めるため、決定 2）。
  - `hostIP` は正準 IPv4 または IPv6 アドレスでなければならず、IPv4 射影 IPv6（`::ffff:0:0/96`、[[0034]]）・マルチキャスト・リンクローカル未指定・**IPv6 ループバック `"::1"`**（決定 6）は拒否する。
  - 同一 `unit` 内の全コンテナ間で、同一 `(protocol, hostPort)` に対する同一アドレス族の重複またはワイルドカード（`0.0.0.0` / `::`）との重なりを拒否する。
  - ノード適用時（`CheckDeployable`、`core/netpol/deploy.go:36`）に、`hostIP` がいずれかのテナント CIDR 内に含まれる構成を拒否する（テナントゲートウェイ IP や他テナント IP の乗っ取りを防止）。
- **`hostIP` 既定値 `"127.0.0.1"` と Kubernetes 差分オラクルの `DIVERGE-SPEC` シナリオ**：
  - Kubernetes は `Pod.spec.containers[].ports[].hostIP` 省略時に `0.0.0.0`（全インターフェース公開）を既定とするが、Nayutar では既定拒否・最小露出の原則（[[0001]]・[[0016]]）に従い **`"127.0.0.1"`（ループバック限定公開）** を既定とする。
  - これにより、`hostPort` を書いただけで公開 NIC や管理・etcd ネットワークへ意図せずポートが開く事故を防ぎ、ホスト上のリバースプロキシやローカル `curl` からのみ到達可能にする。非ループバック IP やワイルドカード（`0.0.0.0`・`::`）の指定には明示的宣言を必須とする。
  - Kubernetes とのこの意図的仕様乖離は、Kubernetes 差分オラクル `core/k8sdiff`（[[0041]]）において **`ClassDivergeSpec`**（`"DIVERGE-SPEC"`、`core/k8sdiff/canonical.go:23`）分類のシナリオとして登録し、**`CompareDivergeSpec`**（`core/k8sdiff/canonical.go:447`）で Kubernetes 側（`hostIP` 省略時に非ループバックノード IP 経由で到達成功）と Nayutar 側（`hostIP` 省略時に `127.0.0.1` 経由で到達成功し、外部 NIC IP 経由は拒否）の双方を独立検証する。
- **ホストローカル乗っ取り防止のための 3 層責務分離**：
  - `nat_output` DNAT はホストローカル発の `127.0.0.1:<hostPort>` 通信やノードの待ち受けポート宛て通信をホスト側プロセスより先に奪い得る一方、`lk-gate` は各ノードの待ち受けポート構成を知り得ない。以下の 3 層で責務を分離して強制する：
    1. **`lk-gate` 入口ではテナント水準の Cedar アクション `BindHostPort` のみを検査する（[[0112]]）**：`work.nayutar/unit`・`work.nayutar/workload`（および 0119 の `job`）の `EntranceSpec` 書き込みが 1 件以上の `hostPort` を宣言または変更するとき、`lk-gate` は通常の書き込みアクションに加えて Cedar アクション **`Nayutar::Action::"BindHostPort"`** のみを必須評価する（既定拒否；明示的な `permit` が無ければ `403 Forbidden`）。コンテキスト属性に要求された `(hostIP, hostPort, protocol)` 集合を渡し、ループバック限定・非ループバック・特権ポート（`< 1024`）ごとに認可制御できる構造とする。**`lk-gate` はノード固有の待ち受けポートや `hostPorts.allowedRanges` を一切検査しない**（配置先ノードは配置前は未定であり、ノード待ち受けポート除外とノードレンジ適合は `lk-node` と `lk-scheduler` が担う）。
    2. **`lk-node` 起動時待ち受けポート重複検証・ノード在庫公開と `lk-scheduler` の `F-hostPort` 事前除外（[[0114]]・0121）**：`core/node/node.schema.lkal` の `hostPorts` セクション（[[0114]]）に任意 `.map` 型の **`allowedRanges`** を設ける（キーはレンジ名［1〜63 バイトの RFC 1123 ラベル］、値はレコード `{ min, max, protocols? }`［`1 <= min <= max <= 65535`、`protocols` は列挙 `.tcp`/`.udp` の任意 `.list` で省略時は双方］。LKAL v0.3 はレコードの `.list` を `L601` で拒否するため `.map` とし、**省略時はホストポートを一切許可しない**ため `default = []` は置かない）。`lk-node` は起動時の設定検証で、`hostPorts.allowedRanges` が自ノードの待ち受けポート（`network.wireguard.listenPort`/UDP・`liveness.listenAddr`・`logs.listenAddr`・`healthListen.addr`・テナント別 DNS のポート `53`・その他 [[0114]] が定める全待ち受けポート）と同一プロトコルで重なる場合に fail-closed で起動を拒否する（[[0114]]）。`lk-node` は検証済みの `hostPorts.allowedRanges`（同一の任意 `.map`）を **`/sys/node-inventory/<node>`** に公開し（[[0114]]）、`lk-scheduler`（0121）の `F-hostPort` フィルタは `/sys/node-inventory/<node>` の `hostPorts.allowedRanges` マップ値のみを参照して要求ポートを包含しないノード（未設定・空を含む）を理由 **`HostPortNotAllowed`** で候補から除外する。
    3. **`lk-node` 側の実行時多層防御拒否（[[0114]]）**：`allowedRanges` が省略または空の間はそのノードで一切の `hostPort` 公開を無効とし、運用者が明示的にポート範囲を開いたノードでのみ受理する。万一範囲外の `hostPort` を宣言する `unit` が配置された場合、`lk-node` は多層防御としてコンテナ起動を拒否して `status/condition/Ready = .false`（`reason = "HostPortNotAllowed"`）を報告し（[[0114]] §4.1）、さらに `CheckDeployable`（`core/netpol/deploy.go:36`）でも範囲外を fail-closed 拒否する。

### 2. 配置 `Txn` 内で `Objects` が維持するクラスタ共通 `/sys/host-ports/` 索引（[[0026]] `ref/` の前例と `/sys/` 拡張）

1. **テナント局所ではなくクラスタ共通 `/sys/` キー族とする理由とキー形状**：
   - [[0026]] の逆参照索引 `FamilyBackRef`（`/t/<tenant>/ref/<tQKind>/<tName>/<sQKind>/<sName>`、`core/resource/objects.go:244-251` の `backRefKey`）は、`Ref` がテナントを跨がない（[[0010]]）ためテナント局所の相対キー `ref/...` で完結する。
   - 一方、ホストポートは**ノード全体で全テナントが共有する物理資源**であり、テナント A とテナント B の `unit` が同一ノードへ配置されたときの衝突をテナント局所キーでは調停できない。したがってホストポート索引は、テナント外側の**クラスタ共通 `/sys/` キー族**として配置する。
   - キー族名は **`FamilyHostPort`**（接頭辞 `HostPortsPrefix = "/sys/host-ports/"`）、キー形式は **`/sys/host-ports/<node>/<proto>/<port>`** とする：
     - `<node>`：1〜63 バイト小文字 RFC 1123 ラベル（`keyspace` 層は `ValidateNode`［`core/store/keyspace/validate.go:97-100`］、登録・配置層で 1〜63 バイトを強制［[[0114]]］）
     - `<proto>`：`tcp` または `udp`
     - `<port>`：`1`〜`65535` の先頭ゼロなし十進整数
   - `Key.Rel()` は `FamilyHostPort` をクラスタ共通キーとして `ErrInvalid` で拒否する（`FamilyNode`・`FamilyNodeHealth`・`FamilyEvictionBudget` と同一、`core/store/keyspace/keyspace.go:178-179`）。
   - **キー族登録と認可表の所有境界**：`/sys` キー族の正準一覧および保護対象 `spec/Nayutar/Keyspace.lean`（`Family`）への `FamilyHostPort` 追加は **[[0109]]** が集約所有し、`/sys` ルートと読み取り認可表は **[[0112]]** が所有する。
2. **1 `(node, proto, port)`＝1 キー形状と記録スキーマ**：
   - キー末尾に `<hostIP>` を含めると `0.0.0.0`（ワイルドカード）と `127.0.0.1`（特定 IP）が別キーになり単一キー比較では同族重複を原子的に防げない。`(node, proto, port)` を 1 キーに束ね、値レコード（埋め込み LKAL v0.3 スキーマ `core/hostport/hostport.schema.lkal`、`id = "nayutar:sys/host-port/0.1"`、正準 LKAL-JSON バイト一致検査）に `bindings` マップ（キー＝正準 IPv4/IPv6 `hostIP`、`1..16` 件、値＝`{tenant, unit, unitUID, placementEpoch, containerPort}`）を置くことで、ワイルドカードと特定 IP の排他を 1 キーの `ModRev` 比較で完全に原子化でき、IPv6 コロンのキー符号化問題も回避できる。
3. **外部書き手なし・`core/resource.Objects` が配置 `Txn` 内で直接維持する仕組み**：
   - **`/sys/host-ports/*` に外部書き手は存在しない。** `lk-scheduler`・`lk-node`・利用者のいずれも `/sys/host-ports/*` への書き込みルートや書き込み権限を持たない。
   - 現行の `core/resource.Objects`（`core/resource/objects.go:66-77`）は `tenant.Store`（`core/store/tenant/tenant.go:16-22`）を保持し、`view.Txn`（`core/store/tenant/tenant.go:92-119`）がすべての相対キーへ `/t/<tenant>/` を前置したうえで `/sys/tenants/<tenant>` フェンスを付けて内部ストアの `Txn` を実行し、`buildWriteTxn`（`core/resource/objects.go:517-569`）が `o/`・`own/`・`ref/` の比較と操作を 1 回の `Txn` に束ねる。
   - 本 ADR では、この `Objects` の `Txn` 組み立て層（`buildWriteTxn` および `deleteWithDelta`［`core/resource/objects.go:1749-1773`］）を拡張し、テナントフェンス（`/sys/tenants/<tenant>`）およびリーダ term フェンス（[[0110]]）を維持したまま、同一の内部 `store.Txn` へ絶対キー `/sys/host-ports/<node>/<proto>/<port>` の `store.Cmp`（`ModRev` 一致、不在時は `ModRev == 0`）と `store.Op`（`OpPut` / `OpDelete`）を合流させる（通常の `tenant.View` 呼び出しの相対キー隔離はそのまま保つ）。
   - **更新契機と差分計算（[[0026]] 決定 8・9 と同一の規律）**：
     - 対象は `work.nayutar/unit` の `EntranceSpec` 書き込み（`Create`・`Update`・`Patch`・`Apply`・`ApplyExact`・`Prune`）および `Delete` のみ。`UpdateStatus` / `PatchStatus` は `spec` を変えないため索引に触れない。結果文書が保存済みと `lkal.Equal` なら何も書かない（[[0025]]・[[0026]]）。
     - 保存済み `unit`（`old`）と候補 `unit`（`new`）それぞれについて、`spec/placement` が存在するときに限り `spec/containers/*/ports/*` から `(node, proto, port, hostIP, containerPort)` の要求集合 $B_{\text{old}}$・$B_{\text{new}}$ を抽出する（`spec/placement` 不在または `Delete` 時は空集合）。
     - $B_{\text{old}} = B_{\text{new}}$ なら索引に触れない。差分があるとき、`Objects` は影響する全キー $k \in K$（$B_{\text{old}} \cup B_{\text{new}}$ に現れる `/sys/host-ports/<node>/<proto>/<port>`）を昇順で読み取り、各キーについて純粋核（`core/hostport`）で次を計算する：
       1. 旧 `(tenant, unitName)` に属し $B_{\text{new}}$ に残らないエントリを除去する。
       2. 新規・継続エントリについて、**同族排他**（既存所有者と同一アドレス族で `hostIP` 一致、または一方が同族ワイルドカード `0.0.0.0` / `::`；IPv4 と IPv6 は非競合）のみを検査する。衝突があれば `Txn` を発行せず **`ErrHostPortConflict`**（HTTP `409 Conflict`）で fail-closed 拒否する。`lk-gate` は入口で Cedar アクション `BindHostPort`（[[0112]]）のみを検査し、ノード固有の待ち受けポートや `hostPorts.allowedRanges` は `lk-gate` / `Objects` では検査しない（ノード待ち受けポートの除外は [[0114]] の `lk-node` 起動時設定検証が担い、配置先選定は 0121 の `F-hostPort` が `/sys/node-inventory/<node>` の `hostPorts.allowedRanges` に対して行う）。
       3. 更新後の `bindings` が空になれば空レコードを残さず `OpDelete(k)` を発行し（[[0092]] と同一の自動削除規約）、非空なら `OpPut(k, canonicalJSON)` を発行する。
       4. すべての $k \in K$ の読み取り時 `ModRev` 比較を `unit` の `o/`・`own/`・`ref/` 比較と**同一の `Txn`** に入れて原子実行する。他テナントの並行配置で `ModRev` 比較が失敗した場合は競合（`409 Conflict`）を返し、暗黙の再試行はしない（[[0013]]・[[0025]]・[[0026]]）。
     - **読めない `unit` の `Delete`（`deleteScanningBackRefs`［`core/resource/objects.go:1775-1835`］と同一の退避経路）**：保存済み `unit` が復号可能なら `o/`・`own/`・`ref/`・`/sys/host-ports/` の解放を 1 回の `Txn` で完了する。復号不能な破損文書を削除する場合のみ、`/sys/host-ports/` を走査して当該 `(tenant, unitName)` のエントリを `bodyCmp` 付きで分割削除（`ErrTooLarge` 時はバッチ半減）してから本体を消す。
     - **`Txn` サイズ上限・孤立 GC 不要・テナント削除時の明示スクラブ**：1 `unit` の合計 `hostPort` 宣言上限を 16 件としたため、`o/`・`own/`・最大 32 件の `ref/`・テナントフェンス・リーダ term フェンスを合わせても etcd 既定の 128 操作上限に収まる。通常の配置・変更・退避（`Prune`）・単体 `Delete` はすべて単一原子的 `Txn` で索引と同期するため、**通常運用の孤立 claim バックグラウンド GC は不要**である。
     - **テナント削除ドレインにおける `/sys/host-ports/` スクラブ（恒久リーク防止、受理済み [[0022]] 決定 8・9 の条項レベル改訂）**：受理済み [[0022]] の既存ファイルは変更せず、本条項により [[0022]] 決定 8・9（現行 `core/store/tenant/registry.go:278-319` の `drainAndDelete` は `core/resource.Objects.Delete` を呼ばず生の `r.root.Txn` で `/t/<tenant>/` 配下のキーのみを削除する）を条項単位で改訂する。`/sys/host-ports/<node>/<proto>/<port>` は `/t/<tenant>/` の外側にあり複数テナントで `bindings` マップを共有するため、そのままではテナント削除時に当該テナント所有のポート束縛がクラスタ全体に恒久残留する。したがって `lk-gate` のテナント削除ドレインシーケンス（`/sys/tenants/<tenant>` が `.terminating` であり、`ModRev("/sys/tenants/<tenant>") == termRev` のテナントフェンスが有効な間、かつ登録キー自体を `OpDelete` する完了前；[[0109]]・0124 の `/sys/subnet-leases/*/<tenant>`・`/sys/tenant-networks/<tenant>` 解放と協調）では、`/sys/host-ports/` 配下を走査して各 `bindings` エントリの `tenant`（および `unit`）欄で削除対象 `<tenant>` 所有分を正確に特定し、テナントフェンスと各キーの `ModRev` 比較付き `Store.Txn` で除去する（除去後に `bindings` が空なら `OpDelete`、他テナントのエントリが残る場合は残余のみを `OpPut`；`store.ErrTooLarge` 時はバッチ半減；途中失敗時は再呼び出しで冪等に再開可能）。これによりテナント削除による `/sys/host-ports/` リークを 0 件に保つ。
4. **読み取り消費者（`lk-scheduler` と `lk-node`）**：
   - **`lk-scheduler`（0121）**：`/sys/host-ports/`（`core/controller` の `ReadOnlySys` へ `SysHostPorts SysResource = "/sys/host-ports/"` を追加、[[0112]]）および `/sys/node-inventory/`（任意 `.map` の `hostPorts.allowedRanges`、[[0114]]）を読み取り専用で一覧・監視し、候補ノード絞り込みに **`F-hostPort` フィルタ**を追加する（ノードの `hostPorts.allowedRanges` マップ値に包含されないポート［未設定・空を含む］は理由 **`HostPortNotAllowed`** で除外し、既占有ポートは衝突除外）。Quint モデルには不変条件 **`InvNoHostPortConflict`** を追加する。万一キャッシュ遅延で衝突配置を試みても `lk-gate` の `Objects` が配置 `Txn` 内で原子的に競合拒否するため二重割当は物理的に成立しない。
   - **`lk-node`（[[0114]]）**：`Objects` が配置 `Txn` 時点でノード内非衝突を保証するため、`lk-node` は `/sys/host-ports/` への読み取り・書き込み権限を必要とせず（[[0112]] のノード制限表と完全整合）、`GET /sys/nodes/{node}/units?watch=true` で受領した自ノード配置済み `work.nayutar/unit` の `spec/containers/*/ports` と確定 `status/ips` からアクティブな `[]HostPortBinding` を導出する。`lk-node` は起動時設定検証で自ノードの全待ち受けポートと重複しないことを検証した `hostPorts.allowedRanges`（任意 `.map`、省略時は公開無効）を `/sys/node-inventory/<node>` に公開するとともに、多層防御として範囲外の `hostPort` を宣言する `unit` を拒否して `status/condition/Ready = .false`（`reason = "HostPortNotAllowed"`）を報告し（[[0114]] §4.1）、さらに `CheckDeployable` でも `hostPorts.allowedRanges` 包含・テナント CIDR 重複・同一ノード内衝突・アドレス族不一致を fail-closed 検査する。

### 3. `table inet nayutar` 原子的バッチ内での DNAT/SNAT 規則生成（[[0033]]・[[0034]] の部分改訂）

- ホストポートの NAT 規則と転送許可規則は、既存の `core/netpol` が生成する **`table inet nayutar`** の**同一の原子的 `nft -f -` バッチ**（先頭の `table`/`delete table` 置換、`core/netpol/nft.go:335-366`、[[0033]] 決定 3）の中へ統合出力する。別テーブルや逐次 `nft add rule` は一切使わない。
- `Enforcer`（`core/netpol/enforcer.go:261`）の適用入力を `PolicyBundle` と現在のアクティブな検証済み `[]HostPortBinding`（各要素：`Tenant`・`UnitIP`・`HostIP`・`HostPort`・`ContainerPort`・`Protocol`）の組へ拡張する（`HostPortBinding` が空のとき、`RenderNft`［`core/netpol/nft.go:327`］の出力は既存実装とバイト単位で完全一致する）。
- **同一ノード配置 `unit` 限定 DNAT の不変条件（0124 決定 5.1 との整合境界）**：`hostPort` の DNAT 宛先 `<unitIP>` は、**当該ノード上に配置され自ノードのテナントブリッジ `nbr-<T>` 配下（複数ノード時は `localSubnets[T]`、単一ノード時は当該テナント CIDR）に属する `unit` のみに厳密限定**する。`lk-node` は `GET /sys/nodes/{node}/units?watch=true` で受領した自ノード配置済み `unit` からのみ `[]HostPortBinding` を導出し、`CheckDeployable`（`core/netpol/deploy.go:36`）でも各バインディングの `<unitIP>` が自ノードのローカルサブネット（`localSubnets[T]`）に属することを fail-closed 検査して他ノード配置 `unit` への DNAT を拒否する。
  - **他ノード `unit` へノード横断 DNAT してはならない理由（0124 決定 5.1）**：外部クライアント（無テナント送信元 `saddr ∉ @all_tenant_cidrs`）からの着信を他ノード上の `unit` へ DNAT すると、無テナント送信元のフローがノード間の WireGuard メッシュデバイス `<wgDev>` を横断することになるが、0124 決定 5.1 は無テナント送信元フローの `<wgDev>` 越境を明確に除外している。仮にノード横断 DNAT を行っても、このフローは二重に破棄される：(1) 送信側ノードの分割強制（0124 決定 5.1 の `forward_wg_out`）は自ノード配置テナント送信元のみを通過させ、無テナント送信元を末尾 `drop` で遮断する、(2) 仮に送信側を通過しても、着信側ノードの WireGuard 暗号鍵ルーティング（`AllowedIPs` = 送信元ピアのアクティブなサブネットリース集合）がリース外の無テナント送信元を持つ内側パケットをすべて破棄する。したがって外部トラフィックが `hostPort` 経由で到達できるのは当該 `unit` を収容する同一ノード上に限られ、ノード横断の外部公開が必要になる場合は G2 の 0080 で扱う。
- アクティブな `HostPortBinding` が 1 件以上あるとき、`table inet nayutar` に 3 つの NAT ベースチェイン（`nat_prerouting`・`nat_output`・`nat_postrouting`）と、モデル化された `chain forward` の外側に置く転送ディスパッチ用ベースチェイン `forward_dispatch`（`hook forward priority 0; policy drop;`）および通常チェイン `hostport_in` を追加する（いずれも `forward`・`guard_forward`・`guard_input`・`tenant_*` と衝突しない固定名。`chain forward` 自体の規則列は一切変更しない、決定 4）。

#### 3.1 `chain nat_prerouting`（`type nat hook prerouting priority dstnat; policy accept;`）

- **外部着信（`iifname != "nbr-*"` かつ `saddr ∉ @all_tenant_cidrs`）**：
  - 0124 の複数ノード環境では、他ノード上のテナントコンテナが非ループバック `hostIP:hostPort` へ接続すると `<uplink>`（`iifname != "nbr-*"`）から到着する。特に IPv6（既定 `nat66 = false`）等の非 SNAT フローでは `saddr` がリモートテナント CIDR のまま届くため、全アクティブテナントのクラスタ CIDR 和集合 `@all_tenant_cidrs`（IPv4 `<all-v4>`・IPv6 `<all-v6>`）を **送信元 `saddr` からも除外**する（なお、IPv4 egress SNAT および IPv6 `nat66 = true` による送信元識別子消去の迂回は、後述の送信元ノード側 0124 `guard_forward` による `@cluster_node_underlay_{v4,v6}` 遮断で塞ぐ。既定 `hostIP = "127.0.0.1"` 方針自体は不変である）。
  - 特定非ループバック IPv4 `hostIP`：
    `iifname != "nbr-*" ip saddr != <all-v4> ip daddr <hostIP> <proto> dport <hostPort> dnat ip to <unitIP>:<containerPort>`
  - ワイルドカード IPv4 `0.0.0.0`（全テナント IPv4 CIDR 集合 `<all-v4>` および `127.0.0.0/8` を宛先から除外し、`saddr` からも `<all-v4>` を除外、`fib daddr type local` でホスト宛てのみ捕捉）：
    `iifname != "nbr-*" ip saddr != <all-v4> fib daddr type local ip daddr != { 127.0.0.0/8, <all-v4> } <proto> dport <hostPort> dnat ip to <unitIP>:<containerPort>`
  - ループバック `hostIP == 127.0.0.1` については `nat_prerouting` 規則を**生成しない**（外部 NIC からの到達経路を一切作らず、後述の `nat_output` のみに限定する）。
  - 特定非ループバック IPv6 `hostIP` およびワイルドカード IPv6 `::`（`saddr` から `<all-v6>`、`daddr` から `::1` と `<all-v6>` を除外）：
    `iifname != "nbr-*" ip6 saddr != <all-v6> ip6 daddr <hostIP> <proto> dport <hostPort> dnat ip6 to [<unitIPv6>]:<containerPort>`
    `iifname != "nbr-*" ip6 saddr != <all-v6> fib daddr type local ip6 daddr != { ::1, <all-v6> } <proto> dport <hostPort> dnat ip6 to [<unitIPv6>]:<containerPort>`
  - （`nat_prerouting` の各規則は `ip daddr` / `ip6 daddr` によりアドレス族が固定されているため、`<all-v4>` または `<all-v6>` が空のアドレス族では対応する `saddr !=` 句のみを省略して既存単一ノード時の構文整合を保つ。一方 `daddr` 条件を持たない `forward_dispatch`［決定 4］では、空集合時にアドレス族条件が消えないよう `meta nfproto ipv6` / `meta nfproto ipv4` を維持する。）
- **同一ノード・同一テナントヘアピン（`iifname "nbr-<sha256(T)[:11]>"`、決定 5）**：
  - 非ループバック `hostIP` かつ所有テナント $T$ 自身のブリッジから到着した場合に限り、同様に `dnat` 規則を出す。**他テナント $U \neq T$ のブリッジ `nbr-<sha256(U)[:11]>` には一切 DNAT 規則を出さない**ため、同一ノード上の他テナントからのパケットは `guard_input` で確実に `drop` される。
- **ノード横断の非ループバック `hostPort` 隔離（0124 との両側防御）**：
  - **着信側（本 ADR）**：上記の `saddr ∉ @all_tenant_cidrs` 除外により、他ノードのコンテナから非 SNAT（IPv6 既定 `nat66 = false` 等）で到着したパケットは DNAT されず、`guard_input`（0124 §5.1.2）で未確立のリモートテナント発ホスト宛て通信として `drop` される。
  - **送信側（0124）**：IPv4 egress SNAT（および `nat66 = true` の IPv6 SNAT）が `saddr` を送信元ノードのアップリンク IP へ書き換えてテナント識別子を消去する迂回経路を塞ぐため、0124 の `guard_forward`（`nat_postrouting` の egress SNAT より前で評価）が `iifname "nbr-*"` からピアノードのアンダーレイ IP 集合 `@cluster_node_underlay_v4` / `@cluster_node_underlay_v6` 宛てのパケットを明示的に `drop` する。これにより、他ノードの非ループバック `hostPort` を経由した異テナント隔離および `intraTenant = .deny` の迂回を IPv4・IPv6 双方で閉じる（マルチホーム構成でアンダーレイ以外の非ループバック `hostIP` を公開する場合は、当該 IP も非露出とするか遮断集合・Cedar 認可で制限する）。

#### 3.2 `chain nat_output`（`type nat hook output priority dstnat; policy accept;`）

- ホストローカルプロセス（例：ホスト上の `curl http://127.0.0.1:<hostPort>` や `curl http://<hostIP>:<hostPort>`）からの接続を捕捉する。
  - `hostIP == 127.0.0.1`：
    `ip daddr 127.0.0.1 <proto> dport <hostPort> dnat ip to <unitIP>:<containerPort>`
  - 特定非ループバック IPv4 / IPv6 `hostIP`：
    `ip daddr <hostIP> <proto> dport <hostPort> dnat ip to <unitIP>:<containerPort>`
    `ip6 daddr <hostIP> <proto> dport <hostPort> dnat ip6 to [<unitIPv6>]:<containerPort>`
  - ワイルドカード IPv4 `0.0.0.0`：
    `fib daddr type local ip daddr != { <all-v4> } <proto> dport <hostPort> dnat ip to <unitIP>:<containerPort>`（`0.0.0.0` 明示時はホスト上の `127.0.0.1` と各 NIC IP の両方から到達可）
  - ワイルドカード IPv6 `::`：
    `fib daddr type local ip6 daddr != { ::1, <all-v6> } <proto> dport <hostPort> dnat ip6 to [<unitIPv6>]:<containerPort>`

#### 3.3 `chain nat_postrouting`（`type nat hook postrouting priority srcnat; policy accept;`）・`route_localnet`・0124 egress SNAT との順序契約

- **`nat_postrouting` の規則順序と単一 `ct status dnat return` ガード（後続の 0124 との統一形式）**：`chain nat_postrouting` は本 ADR の DNAT 向け `masquerade` と後続の 0124 の外部 egress SNAT が共有する単一のベースチェインであり、両 ADR で統一した単一の **`ct status dnat return`** 除外ガード（`ct status != dnat` は nftables の 32 ビットマスク完全一致否定となり壊れるため一切使わない）を用いて規則順を厳格に固定する：
  1. **ローカル `127.0.0.1` DNAT 用 SNAT（先頭、終端 NAT）**：ホスト発 `127.0.0.1` パケットが `nat_output` で `<unitIP>` へ書き換わって `nbr-<T>` へ出たとき、戻り通信がコンテナのループバックへ逃げないよう送信元をブリッジゲートウェイ IP へ書き換える。
     `ip saddr 127.0.0.0/8 oifname "nbr-<sha256(T)[:11]>" ct status dnat masquerade`
  2. **同一テナントヘアピン用 SNAT（2 番目、終端 NAT、決定 5）**：
     `iifname "nbr-<sha256(T)[:11]>" oifname "nbr-<sha256(T)[:11]>" ct status dnat masquerade`
  3. **単一 DNAT 除外ガード（外部 egress SNAT 節の先頭、0124 §6.1 と完全一致）**：上記の DNAT 専用 `masquerade` 2 規則（`ct status dnat return` をこれらより前に置くとローカル `127.0.0.1`・ヘアピン双方の `masquerade` までスキップされて壊れるため、直後に置く）の直後・0124 の外部 egress SNAT 規則群の先頭に **`ct status dnat return`** を 1 行だけ置く。これにより、外部着信ホストポート DNAT フローが外部 egress SNAT に誤捕捉されて二重 NAT やクライアント送信元 IP 喪失を起こす事故を構造的に防ぎ、0124 の各 egress SNAT 規則に個別の `ct status` 条件を書かずに済む。
  4. **外部 egress SNAT（末尾、後続の 0124）**：0124 が出力するテナント外部 egress 向け IPv4 SNAT（および `nat66 = true` 時 IPv6 SNAT）規則群を `ct status dnat return` の後ろに配置する。
- **`route_localnet` の厳格スコープと `guard_input` の `ct direction original` 多層防御ガード**：IPv4 ループバック宛て DNAT（`hostIP == 127.0.0.1` または `0.0.0.0`）がアクティブなテナントブリッジ `nbr-<sha256(T)[:11]>` に**限定して**、`lk-node` は `net.ipv4.conf.<nbr-T>.route_localnet = 1` を設定する（`all`・`default`・物理 NIC には絶対に立てない）。
  - **多層防御としての位置づけと `ct direction original` が必須である理由**：`guard_input` 末尾の `iifname "nbr-*" drop`（`core/netpol/nft.go:529`）自体がすでにコンテナ発のホスト `127.0.0.0/8` 向け SYN をすべて遮断するため、先頭の `iifname "nbr-*" ip daddr 127.0.0.0/8 ct direction original drop` は**多層防御（defence in depth）**の明示ガードである。一方、ホスト発 `127.0.0.1:<ephem> -> 127.0.0.1:<hostPort>` は `nat_output` で `<unitIP>:<containerPort>` へ DNAT され、`nat_postrouting` で `saddr` を `<nbr-T-gw>` へ `masquerade` される。コンテナが返す SYN-ACK 等の応答（`<unitIP>:<containerPort> -> <nbr-T-gw>:<ephem>`）が `iifname "nbr-<sha256(T)[:11]>"` から入ると、Linux netfilter の `NF_INET_PRE_ROUTING` NAT（priority `dstnat` = `-100`）がルーティングおよび **`guard_input`（`NF_INET_LOCAL_IN`, priority `0`）より前に** `daddr` を `127.0.0.1` へ un-SNAT（逆変換）する。そのため先頭ガードに `ct direction original` を付けず無条件の `iifname "nbr-*" ip daddr 127.0.0.0/8 drop` にすると、既定の `hostIP = "127.0.0.1"` 応答が全件破棄される。応答パケットは conntrack 上で `ct direction reply` であるのに対し、コンテナ側からホスト `127.0.0.0/8` へ新規接続を試みるパケットは必ず **`ct direction original`** になるため、**`iifname "nbr-*" ip daddr 127.0.0.0/8 ct direction original drop`** とすることで、先頭の多層防御ガードを維持しつつホスト発 `127.0.0.1:<hostPort>` への un-SNAT 済み応答だけを後続の送信元 CIDR 束縛および `ct state { established, related } accept` へ通過させられる。
  - **`guard_input` 先頭規則**（送信元束縛より前、末尾の `iifname "nbr-*" drop`［`core/netpol/nft.go:529`］と重なる多層防御）：
    - `iifname "nbr-*" ip daddr 127.0.0.0/8 ct direction original drop`
    - `iifname "nbr-*" ip6 daddr ::1 drop`（決定 6 のとおり `hostIP = "::1"` は fail-closed 拒否し `::` も `::1` を除外するため IPv6 ループバックは無条件遮断でよい）
  - **`guard_forward` 先頭規則**（無条件のまま維持）：ホスト発 `127.0.0.1:<hostPort>` 応答は `LOCAL_IN` のみを通り `FORWARD` フックを通らないため、`guard_forward` 先頭では引き続き無条件の `iifname "nbr-*" ip daddr 127.0.0.0/8 drop` および `iifname "nbr-*" ip6 daddr ::1 drop` を置く。

### 4. モデル化済み `chain forward` を改変せずテナント `ingress` ポリシーを強制する転送構造と netfilter 順序証明

- **ホスト発トラフィック（`hostIP = 127.0.0.1` 等、`nat_output` 経由）はテナントポリシーモデルの対象外**：ホストローカル発（`nat_output`）パケットは `inet` `forward` フックを通らず `output` → `postrouting` でコンテナへ届き、応答は `NF_INET_PRE_ROUTING` で `daddr == 127.0.0.1` へ un-SNAT された後 `ct direction reply` として `guard_input` の `ct state { established, related } accept`（`core/netpol/nft.go:518`）で許可される。既存のホスト→ユニット直接通信と同様、ホスト発トラフィックは `chain forward` / `Evaluate` が定めるテナントポリシーモデルの外側にある。
- **外部着信 DNAT フローも既定拒否および所有テナントの `ingress` ポリシーに服させる（`hostport_in` は `accept` せず `tenant_<T>_in` へ `jump` する）**：
  - `hostport_in` が無条件に `accept` すると、テナントに `ingress` 許可規則が無い（既定拒否の）状態でも外部クライアントが `hostPort` 経由で直接到達でき、テナントの `ingress` ポリシーを迂回してしまう。
  - そこで **`hostport_in` は一切 `accept` を書かず、宣言済みバインディングごとに所有テナント $T$ のコンパイル済み ingress チェイン `tenant_<T>_in`（`TenantInChainName(T)`、`core/netpol/netpol.go:211-214`・`core/netpol/nft.go:191`）へ `jump` し、末尾に fail-closed の `drop` を置く**。
  - `core/netpol/nft.go:82` の `CompileNft(cp)` および `spec/Nayutar/Netpol.lean` が定める `chain forward`・`tenant_<T>`・`tenant_<T>_in` の規則列は一切改変しない。
  - アクティブな `HostPortBinding` が空のとき、`RenderNft` は従来どおり `chain forward { type filter hook forward priority 0; policy drop; ... }` を直接出力し、既存実装とバイト単位で完全一致させる。
  - アクティブな `HostPortBinding` が 1 件以上あるとき、`RenderNft`（[[0034]] 決定 7・`core/netpol/AGENTS.md:7,12` のとおり `Netpol.lean` の外側にあるレンダリング層）は、`guard_forward`（`hook forward priority -10; policy accept;`）の後ろに **単一の `priority 0` ベースチェイン `chain forward_dispatch`** を置き、`hostport_in` と **`CompileNft(cp)` そのままの無改変 `chain forward`** の双方を通常チェインとして呼び出す：
    ```nft
    chain forward_dispatch {
      type filter hook forward priority 0; policy drop;
      ct state invalid drop
      ct state { established, related } accept
      iifname != "nbr-*" ip saddr != <all-v4> ct status dnat jump hostport_in
      iifname != "nbr-*" ip6 saddr != <all-v6> ct status dnat jump hostport_in
      jump forward
    }

    chain hostport_in {
      ip daddr <unitIP> tcp dport <containerPort> jump tenant_<T>_in
      ip6 daddr <unitIPv6> udp dport <containerPort> jump tenant_<T>_in
      drop
    }

    chain forward {
      # CompileNft(cp) が出力する規則列そのまま（hook 宣言なし）
      ...
    }
    ```
    - **空アドレス族集合時のアドレス族一致維持**：`<all-v6>` が空のときに `ip6 saddr != <all-v6>` を単純省略するとアドレス族無指定の規則になって IPv4 パケットまで捕捉してしまう。したがって `<all-v6>` が空のときは `iifname != "nbr-*" meta nfproto ipv6 ct status dnat jump hostport_in` として **`meta nfproto ipv6`** でアドレス族一致を維持する（`<all-v4>` が空のときも対称に **`meta nfproto ipv4`** を維持する；`core/netpol/nft.go:474,502` と同一流儀）。
    - **`Evaluate` との完全一致（既定拒否の維持）**：外部クライアントからの DNAT 後パケット（元の送信元 IP `saddr`・DNAT 後宛先 `unitIP`・プロトコル・`containerPort`）は `hostport_in` で宣言済みバインディングに一致すると `tenant_<T>_in` へ `jump` する。`tenant_<T>_in`（`core/netpol/nft.go:167-193`）はテナント $T$ の `DirectionIngress` 規則群を `(元の送信元 saddr, proto, containerPort)` に対して評価し、一致すれば `accept`、一致しなければ末尾の `drop` で破棄する。すなわち外部 DNAT フローは **`Evaluate` が DNAT 後パケット（元の送信元、ユニット宛先）に与える判定と厳密に一致**し、テナントの `ingress` ポリシーが許可する送信元（例：該当 CIDR を許す `ipBlock` 規則）からのみ `hostPort` に到達できる。
    - **0124 による `<wgDev>` 分岐の追加と同一ノード限定 DNAT 境界**：複数ノード構成では `forward_dispatch` に 0124 決定 5.1 が定める `<wgDev>` 分岐（`oifname "<wgDev>" jump forward_wg_out`・`iifname "<wgDev>" jump forward_wg_in`）が追加されるが、決定 3 のとおり `hostPort` の DNAT 宛先は自ノード配置 `unit` のみに限定されるため、外部 DNAT フローは `<wgDev>` を横断せず常にローカル経路（`oifname != "<wgDev>"` かつ `iifname != "<wgDev>"`）で `hostport_in` へ到達する。したがって本 ADR のホストポート分岐（`hostport_in` への `jump` 条件とチェイン構造）は変更しない。
- **netfilter フック優先度・判定終端性の順序証明と `Netpol.lean` 無変更の理由**：
  1. Linux netfilter / `nftables`（`wiki.nftables.org` *Configuring chains*）では、同一フック（`hook forward`）に複数のベースチェインがぶら下がる場合、優先度昇順に評価され、**あるベースチェインでの `accept`（規則または既定ポリシー）は当該ベースチェインを終了するだけで後続優先度のベースチェイン評価を止めない**。一方 `drop` は即座にフック全体の評価を終了させる。
  2. 上記の `forward_dispatch`（`hook forward priority 0; policy drop;`、唯一の `priority 0` ベースチェイン）＋通常チェイン `hostport_in`＋無改変通常チェイン `forward`・`tenant_<T>_in` の構造では：
     - 優先度 `-10` の `guard_forward` が全パケットの送信元／宛先ブリッジ束縛・ループバック遮断・0124 の `@cluster_node_underlay_{v4,v6}` 遮断を最初に強制する（`drop` は即終端）。
     - 次に唯一の `priority 0` ベースチェイン `forward_dispatch` が、`ct state invalid drop` → `ct state { established, related } accept` を適用したのち、`iifname != "nbr-*"` かつ `saddr ∉ @all_tenant_cidrs` かつ `ct status dnat` の外部 DNAT パケットのみ通常チェイン `hostport_in` へ `jump` する。`hostport_in` は宣言済み `(unitIP, proto, containerPort)` に一致するパケットだけを所有テナントの通常チェイン `tenant_<T>_in` へ `jump` し、未宣言ポートは `hostport_in` 末尾の `drop` で即座に遮断する。**`tenant_<T>_in` 内の `accept` または末尾 `drop` は呼び出し元ベースチェイン `forward_dispatch` の最終 verdict となり**、後続の `hook forward` ベースチェインも存在しないため、そのまま確定する。
     - それ以外の全パケット（全非 DNAT パケット、同一ノードヘアピン `iifname "nbr-<T>"`、リモートテナント発 `saddr ∈ @all_tenant_cidrs`）は `hostport_in` を通過せず `jump forward` へ到達し、`CompileNft(cp)` の無改変規則列を評価したうえでフォールスルーは `forward_dispatch` の `policy drop` で必ず遮断される。
  3. **`spec/Nayutar/Netpol.lean` が無変更で成立する理由**：(a) `nat_*`・`forward_dispatch`・`hostport_in` はすべて `CompileNft(cp)` の外側である `RenderNft` 層（[[0034]] 決定 7・`core/netpol/AGENTS.md:7,12`）に閉じており、`CompileNft` が出力する `forward`・`tenant_<T>`・`tenant_<T>_in` の規則列を一切改変しない。(b) 意味論上も、`hostport_in` が `accept` を持たず所有テナントの `tenant_<T>_in` へ委譲するため、外部 DNAT フローの判定は `Evaluate`（Stage 1 非一致 → Stage 2 の `tenant_<T>_in` 評価）が DNAT 後パケットへ与える判定と完全に一致し、`compiled_nft_matches_evaluate` や `default_deny_cross_tenant_when_no_rules` を含む `spec/Nayutar/Statements/Netpol.lean` の既存 10 定理の意味論も一切逸脱しない。

### 5. ヘアピン（Hairpin）動作

- 同一テナント $T$ 内のコンテナがホストの非ループバック `hostIP:hostPort` 経由で同テナント $T$ 内の `unit`（自分自身を含む）へ接続するヘアピン通信をサポートする。
  1. `nat_prerouting` が `iifname "nbr-<sha256(T)[:11]>"` かつ非ループバック `hostIP` を `<unitIP>:<containerPort>` へ DNAT する。
  2. パケットは `iifname != "nbr-*"` に該当しないため `forward_dispatch` の `hostport_in` 分岐をバイパスして `jump forward` に入り、通常の `chain forward` のテナント $T$ 規則（`tenant_<T>`・`tenant_<T>_in`）を通過する。したがって **`intraTenant == .allow` なら許可され、`intraTenant == .deny` なら明示的な `egress`/`ingress` 許可規則が無い限り拒否される**（ヘアピンが `intraTenant = .deny` を迂回しない）。
  3. `nat_postrouting` の `iifname "nbr-<sha256(T)[:11]>" oifname "nbr-<sha256(T)[:11]>" ct status dnat masquerade` が送信元 IP をゲートウェイ IP へ書き換え、非対称ルーティングを防ぐ。
  4. **`hairpinMode: true` は不要（[[0031]] の部分改訂を行わない）**：`core/netpol.Enforcer` が要求する `net.bridge.bridge-nf-call-iptables=0`（`core/netpol/enforcer.go:284-289`）の下では、同一テナントの別コンテナ宛てヘアピンおよび自分自身宛てのセルフヘアピンのいずれも、ホストが DNAT 後のパケットを L3 でルーティングして折り返す（ブリッジが L2 で入力ポートへ折り返す経路に依存しない）。したがって CNI `bridge` 設定への `"hairpinMode": true` 追加および [[0031]] 決定 3 の改訂は不要であり、CNI プラグイン許可リスト（`loopback`・`bridge`・`host-local`）と `BridgeConfig` を一切変更しない。

### 6. IPv6 の扱い

- `table inet nayutar` は Linux 5.2 以降の `inet` 族 NAT を用いて IPv4 と IPv6 を単一テーブル・単一原子的バッチで統一処理する。
- **アドレス族の厳密一致**：IPv4 `hostIP`（`127.0.0.1`・非ループバック IPv4・`0.0.0.0`）は当該 `unit` の IPv4 アドレスへ、IPv6 `hostIP`（非ループバック IPv6・`::`）は当該 `unit` の IPv6 アドレスへそれぞれ同族マッピングする。アドレス族が欠落している場合（例：IPv4 のみの `unit` に IPv6 `hostIP` を指定）は `CheckDeployable` で fail-closed 拒否する。IPv4↔IPv6 変換（NAT64 等）は行わない。
- **IPv6 ループバック `"::1"` の G1 fail-closed 拒否**：Linux カーネルは RFC 4291 に従い IPv6 に `route_localnet` 相当のノブを持たず、`output` フックで `saddr = ::1` のパケットを非ループバックインターフェース `nbr-<T>` へ `ip6_route_me_harder` で再ルーティングできない。黙って通信不能にするのを避けるため、G1 の純粋 `nftables` DNAT では `hostIP = "::1"` をスキーマ検証・配備検査の両方で明示的に fail-closed 拒否する（IPv6 ローカル公開が必要な場合はホストの ULA 等の非ループバック IPv6 アドレスを指定し、将来の `::1` 対応が必要なら G2 eBPF `cgroup/connect6`［0080］または別 ADR で扱う）。

### 7. 保護対象 Lean 仕様への影響と検証オラクル

1. **保護対象 Lean 定義・定理への影響（ユーザー適用要件、[[0042]]）**：
   - **`spec/Nayutar/Keyspace.lean`**：`FamilyHostPort`（`/sys/host-ports/<node>/<proto>/<port>`）の `Family` 追加は [[0109]] に集約する。
   - **`spec/Nayutar/Esr.lean`（変更は 0121 が単独所有）**：`lk-scheduler` が `UnitPlacementControllerScope` の `ReadOnlySys` に `SysHostPorts` を追加する変更（`spec/Nayutar/Esr.lean:478-503` の `unitPlacementControllerScope.readOnlySys`、および `spec/Nayutar/Statements/Esr.lean` のスコープ言及 **5 定理**：`workload_guarantee`・`placement_guarantee`・`two_layer_composed_core_esr`・`reconcile_workload_in_scope`・`reconcile_placement_in_scope`）は **0121 が単独所有して宣言**し、本 ADR は 0121 を参照する（重複宣言しない）。なお `spec/containers/**` と `spec/placement/**` の所有規則自体は既存サブツリー規則に包含されるため変更不要である。
   - **`spec/Nayutar/Netpol.lean`・`spec/Nayutar/Statements/Netpol.lean`（変更なし）**：決定 4 のとおり、ホストポートの `forward_dispatch`・`hostport_in`・NAT チェインはいずれも `RenderNft` 層（`CompileNft` の外側）に閉じ、モデル化された `chain forward`・`tenant_<T>`・`tenant_<T>_in` へ一切変更を入れない。さらに `hostport_in` は `accept` を書かず所有テナントの `tenant_<T>_in` へ `jump` するため、外部 DNAT フローの判定は `Evaluate` が DNAT 後パケット（元の送信元・ユニット宛先）に与える判定と完全に一致する。したがって `spec/Nayutar/Netpol.lean` の全定義および `spec/Nayutar/Statements/Netpol.lean` の既存 **10 定理**（`invalid_conn_dropped`・`established_related_accepted`・`compile_tenants_cidrs_disjoint`・`default_deny_cross_tenant_when_no_rules`・`intra_tenant_allow_mode_accepts`・`cross_tenant_requires_mutual_allow`・`external_transit_always_dropped`・`chain_names_disjoint`・`compiled_nft_matches_evaluate`・`compile_order_independent`）は**すべて完全に無変更**のまま成立し続ける。ホストポートの同族排他・許可レンジ判定の純粋核については、独立モジュール `spec/Nayutar/HostPort.lean`（および `nayutar-drt hostport`）として `Netpol.lean` に依存せず形式化し、ユーザー所有の `spec/Nayutar/Statements/` へ `hostport_no_conflict_across_tenants` を追加できる構成とする。
   - **`spec/Nayutar/K8sMap.lean`・`spec/Nayutar/Statements/K8sMap.lean`**：`core/k8smap` へ `ports`（`hostIP` 既定 `"127.0.0.1"` を含む）変換を追加する場合、`spec/Nayutar/Statements/K8sMap.lean` の 5 定理（`k8smap_roundtrip_canonical`・`k8smap_fromKRM_well_formed`・`k8smap_fromKRM_accounts_for_every_leaf`・`k8smap_tenant_no_leak`・`k8smap_deterministic`）のモデル定義に影響する。
   - **ユーザー適用境界**：上記すべての保護対象 Lean ファイルへの変更は、対応する Go/DRT 実装に先立ち**ユーザー自身がリポジトリ外パッチから適用**する。エージェントは保護対象ファイルを一切編集しない。
2. **純粋規則生成器・`Objects` 同一 `Txn` 索引・認可試験**：
   - `core/hostport`・`core/resource`：`hostport.schema.lkal` 検証、正準 LKAL-JSON 往復、同族重複・ワイルドカード重なり（`0.0.0.0` vs `127.0.0.1`、`::` vs `fd00::1`）・異族非競合（`0.0.0.0` vs `::`）・`hostPorts.allowedRanges` 省略時（未設定）拒否および明示マップレンジ許可・ノード待ち受けポート重複の起動時拒否（[[0114]]）・`BindHostPort` Cedar 未許可時の `403 Forbidden`・1 `unit` 16 件上限、`Objects` による配置 `Apply`/`ApplyExact` と `/sys/host-ports/` 索引の同一 `Txn` 原子更新、衝突配置時の `ErrHostPortConflict`（`unit` 未変更）、`Prune`/配置変更/`Delete`（破損文書走査退避を含む）時の同一 `Txn` 解放と最終解放時 `OpDelete`、および**テナント削除ドレイン時の `/sys/host-ports/` スクラブ**（他テナントと共有するキーでは他テナントのバインディングを保持し、空になったキーのみ `OpDelete` すること、途中中断後の冪等再開）（`memstore` および `-tags etcd` 3 メンバー etcd）。
   - `core/netpol`：新設する `RenderNftWithHostPorts` ゴールデン試験（空バインディング時の既存 `RenderNft` とのバイト完全一致、`forward_dispatch`［`hook forward priority 0; policy drop;`］＋通常チェイン `hostport_in`［`accept` ではなく `jump tenant_<T>_in` と末尾 `drop`］＋無改変通常チェイン `forward` の構造、`<all-v6>` または `<all-v4>` が空のときに `forward_dispatch` で `meta nfproto ipv6` / `meta nfproto ipv4` を維持すること、`nat_postrouting` での DNAT/ヘアピン `masquerade`→単一 `ct status dnat return`→0124 egress SNAT の順序［`ct status != dnat` 不在］、`guard_input` 先頭の `iifname "nbr-*" ip daddr 127.0.0.0/8 ct direction original drop` および無条件 IPv6 `::1` 遮断と `guard_forward` の無条件ループバック遮断、`fib daddr type local`、宛先・送信元双方の `@all_tenant_cidrs` 除外、`iifname != "nbr-*"`、`ct status dnat`、宣言済み `unitIP:containerPort` のみ、`masquerade`、`hostPorts.allowedRanges` 外・`::1`・`::ffff:0:0/96`・テナント CIDR 内 `hostIP`・自ノードローカルサブネット外の `<unitIP>`（ノード横断 DNAT）・アドレス族不一致の fail-closed 拒否）。
3. **Kubernetes 差分オラクル（`core/k8sdiff`、`DIVERGE-SPEC`）**：
   - `ClassDivergeSpec`（`core/k8sdiff/canonical.go:23`）と `CompareDivergeSpec`（`core/k8sdiff/canonical.go:447`）で、`hostIP` 省略時の既定公開範囲（Kubernetes：`0.0.0.0`／非ループバック到達可 vs Nayutar：`127.0.0.1`／ループバック到達可かつ外部 NIC 拒否）を独立検証するシナリオを追加する（`core/k8sdiff/AGENTS.md:5` のとおり、実クラスタ CI 通過まで未検証骨格として扱う）。
4. **実カーネル `nftables` 結合試験（`//go:build linux && nftables`、新設 `core/netpol/nftables_hostport_linux_test.go`）**：
   - **前提条件**：試験用 `netns` 内で `net.bridge.bridge-nf-call-iptables=0`（および IPv6 時は `net.bridge.bridge-nf-call-ip6tables=0`）を設定する（`core/netpol.CheckBridgeNetfilter`［`core/netpol/enforcer.go:284-289`］の要件；ホスト側で `br_netfilter` がロードされている場合、新規 `netns` の既定値は `1` で開始する）。
   - 実 `netns`・テナント別ブリッジ `nbr-alpha`/`nbr-beta`（`hairpinMode: true` 不使用）・模擬外部クライアント `netns`・実 `nft -f -` 上で、`alpha` コンテナ内に宣言ポート（例：TCP `8080`）と未宣言ポート（例：TCP `8081`）の HTTP サーバを起動し、次を実測検証する：
     1. **既定 `hostIP = 127.0.0.1` + `route_localnet = 1` + `ct direction original` 陽性／陰性・変異回帰ケース**：ホストから `curl -fsS http://127.0.0.1:<hostPort>` が成功し（ホスト発トラフィックは `forward` フックを通らず、`NF_INET_PRE_ROUTING` で un-SNAT された応答が `ct direction reply` として `guard_input` の `iifname "nbr-*" ip daddr 127.0.0.0/8 ct direction original drop` を通過することを確認）、同時に `route_localnet = 1` が立った `nbr-alpha` 上のコンテナからホスト側 `127.0.0.1` の待受サーバ（`<hostPort>` および別ポートの双方）への接続は必ず拒否されることを確認する。あわせて先頭ガードから `ct direction original` を除いた変異バッチでホスト `curl` が失敗することを変異試験で実証する（なお先頭 `127.0.0.0/8` ガード自体は `guard_input` 末尾の `iifname "nbr-*" drop`［`core/netpol/nft.go:529`］と重なる多層防御であり、単独でコンテナ SYN 遮断を決定する規則ではない）。
     2. 模擬外部クライアントからホスト NIC 経由での `127.0.0.1:<hostPort>` 到達および `<hostNIC>:<hostPort>`（`hostIP = 127.0.0.1` 時）到達がいずれも拒否される。
     3. **非ループバック `hostIP = <hostNIC>` 公開時のテナント `ingress` ポリシー強制（既定拒否→`ipBlock` 許可）**：(a) テナント `alpha` に `ingress` 規則が無い既定拒否状態では、模擬外部クライアントから `<hostNIC>:<hostPort>`（→ `:8080`）への到達が `hostport_in` → `tenant_alpha_in` 末尾 `drop` により**拒否**されること、(b) 模擬外部クライアントの CIDR を許可する `ingress` `ipBlock`（`PeerKindCIDR`）規則を適用すると `<hostNIC>:<hostPort>`（→ `:8080`）への到達が**許可**され、同時に同一 `unit` の未宣言ポート `:8081` への到達は引き続き遮断されることを実測検証する。
     4. 同一ノード上の異テナント `nbr-beta` 上のコンテナ、およびアップリンク経由で `saddr ∈ @all_tenant_cidrs` を持つ非 SNAT リモートテナント発パケットから、`alpha` の公開 `<hostNIC>:<hostPort>` へ到達できない（越境・`intraTenant = .deny` 遮断；IPv4 SNAT 経由の 2 ノード遮断は 0124 の結合試験と連動）。
     5. `net.bridge.bridge-nf-call-iptables=0`・`hairpinMode` 無効のまま、同一テナント `nbr-alpha`（`intraTenant = .allow`）の別コンテナおよび自分自身から `<hostNIC>:<hostPort>` へのヘアピン通信がいずれも成功し、`intraTenant = .deny` 時は遮断される。
     6. バインディング削除後の原子的再適用で新規接続が即座に遮断される。
     7. IPv6 非ループバック ULA `hostIP` → IPv6 `unit`（外部クライアント CIDR を許可する IPv6 `ingress` `ipBlock` 規則あり）への `curl -6` が成功し、`ingress` 規則なし時は拒否され、`hostIP = "::1"` は `nft` 実行前に fail-closed 拒否される。

検証コマンド（実装時に通過すべきゲート）：

```sh
lkal schema check core/hostport/hostport.schema.lkal core/work/unit.schema.lkal core/work/workload.schema.lkal core/node/node.schema.lkal
go test ./core/hostport/... ./core/resource/... ./core/netpol/... ./core/work/... ./core/node/... ./core/controller/... ./core/k8sdiff/...
go test -tags etcd ./core/hostport/... ./core/resource/... ./core/controller/...
go test -tags "linux nftables" ./core/netpol/...
go test -tags drt ./core/drt/...
(cd spec && lake build)
go build -o "${TMPDIR:-/tmp}/check-protected-theorems" ./cmd/check-protected-theorems && "${TMPDIR:-/tmp}/check-protected-theorems"
(cd spec && lake comparator)
```

## 根拠（調査結果・出典）

### 内部不変条件

- **CNI プラグイン許可リストと原子的単一バッチ（[[0031]]・[[0033]]・`core/node/cni/cni.go:27-31`・`core/netpol/nft.go:335-366`）**：`cni.go` は `loopback`・`bridge`・`host-local` 以外の実行を禁止し、`netpol` は `table inet nayutar` の原子的置換バッチ（`flush ruleset` 禁止）で全パケットフィルタリングを一元所有している。DNAT/SNAT と `forward_dispatch`/`hostport_in` を同一バッチの `RenderNft` 層に統合しつつ `CompileNft` の `chain forward` を無改変に保つことで、ポリシー更新と公開ポート更新の間に過渡的な開放窓や孤立 NAT ルールを生じさせずに `Netpol.lean` との一致を維持できる。
- **テナント間隔離と送信元束縛（[[0034]]・`core/netpol/nft.go:457-531`）**：`guard_forward` と `guard_input` がテナントブリッジと CIDR を束縛する前提の上で、`nat_prerouting` を `iifname != "nbr-*"` かつ `saddr ∉ @all_tenant_cidrs`（非テナント外部）と所有テナント `iifname "nbr-<T>"`（同一ノードヘアピン）に限定し、`forward_dispatch` から `hostport_in` への分岐も `iifname != "nbr-*"` かつ `saddr ∉ @all_tenant_cidrs` かつ `ct status dnat` に限定し、さらに 0124 の送信元側 `guard_forward` で `@cluster_node_underlay_{v4,v6}` 宛てを遮断することで、同一ノード・ノード横断のいずれでも越境経路を増やさない。
- **`Objects` 同一 `Txn` 索引と単一キー原子的排他（[[0004]]・[[0013]]・[[0026]]・[[0030]]・[[0092]]）**：[[0026]] の `ref/` 逆参照索引と同様に、二次索引（`/sys/host-ports/<node>/<proto>/<port>`）の更新を本体 `o/` の書き込みと同一の etcd `Txn` に封じ込めることで、外部書き手の権限面・部分適用による孤立 claim・orphan GC の複雑さをすべて排除できる。同時に、競合単位である `(node, proto, port)` をクラスタ共通の 1 キーへ集約することで、複数テナント間およびワイルドカード／特定 IP 間の競合を単一キー `ModRev` 比較で漏れなく直列化できる。

### 一次資料（外部仕様）

- Kubernetes API Reference — Pod v1 / `ContainerPort`（`containerPort`・`hostPort`・`hostIP` の定義と配置制約）：https://kubernetes.io/docs/reference/kubernetes-api/workload-resources/pod-v1/
- Kubernetes Documentation — Service（`NodePort` / `LoadBalancer` と `hostPort` の層分離）：https://kubernetes.io/docs/concepts/services-networking/service/
- nftables Wiki — Performing Network Address Translation (NAT)（Linux 5.2+ `inet` 族 NAT、`prerouting`/`output`/`postrouting`、`dstnat`/`srcnat`、`dnat ip to`、`masquerade`、初回パケット評価）：https://wiki.nftables.org/wiki-nftables/index.php/Performing_Network_Address_Translation_(NAT)
- nftables Wiki — Configuring chains（同一フック上の複数ベースチェインにおける優先度順評価、`accept` の非終端性と `drop` の即時終端性）：https://wiki.nftables.org/wiki-nftables/index.php/Configuring_chains
- nftables Wiki — Netfilter hooks（フック実行順と `forward` での `type nat` 不可）：https://wiki.nftables.org/wiki-nftables/index.php/Netfilter_hooks
- Linux Kernel Documentation — IP Sysctl（`route_localnet` の既定値 `0` と `127.0.0.0/8` martian 判定）：https://www.kernel.org/doc/html/latest/networking/ip-sysctl.html
- RFC 4291 — IP Version 6 Addressing Architecture（§2.5.3 ループバックアドレス `::1` の非外部ルーティング規定）：https://www.rfc-editor.org/rfc/rfc4291
- CNI Reference Plugins — `plugins/meta/portmap` および v1.9.0（CVE-2025-67499：`containernetworking/plugins` v1.6.0–v1.8.0 の `nftables` バックエンドにおける非ローカル宛先誤捕捉と `fib daddr type local` による修正）：https://github.com/containernetworking/plugins/tree/main/plugins/meta/portmap および https://github.com/containernetworking/plugins/releases/tag/v1.9.0

## 検討した代替案

1. **`lk-scheduler` 等の外部書き手が配置前に別 `Txn` で `/sys/host-ports/` へ CAS 予約し、クラッシュ時は orphan GC で回収する案（不採用）**
   - `unit` の `spec/placement` 書き込みとは独立した `/sys/host-ports/` 書込ルートと外部書き手を設ける案。
   - **棄却理由**：(a) 予約 `Txn` と `spec/placement` 書き込み `Txn` の間にクラッシュ・リーダ交代・`unit` 削除が挟まると孤立 claim が残留し、非自明な orphan GC とレース対策が必要になる。(b) 外部書き手に `/sys/host-ports/*` の直接書込権限を付与する必要が生じる。`lk-gate` の `Objects` が [[0026]] の `ref/` と同様に配置・削除の同一 `Txn` 内でクラスタ共通 `/sys/host-ports/` 索引を維持すれば、孤立 claim は構造的に発生せず orphan GC も不要になる。
2. **ホストポート索引を `ref/` と同じテナント局所キー `/t/<tenant>/...` に置く案（不採用）**
   - `tenant.View` だけで完結させるためにテナント配下へ索引を置く案。
   - **棄却理由**：ホストのネットワークポートはノード単位で全テナント共有の資源であり、テナント A とテナント B が同一ノードの同一 `(hostIP, hostPort, protocol)` を要求したとき、別テナントのキー空間同士を単一 `Txn` の事前読込だけで漏れなく排他できない。クラスタ共通キー族 `/sys/host-ports/<node>/<proto>/<port>` が必須である。
3. **`hostPort` を `net.nayutar/service` に宣言する案（不採用）**
   - `unit` ではなく `service.spec.ports` に `hostPort` を置く案。
   - **棄却理由**：`hostPort` は単一ノードのポート専有という配置制約であり、`unit` の配置先ノードに強く結び付く。VIP/L4 ロードバランシングを持たない G1（0080・[[0115]]）で `service` に置くと複数レプリカ・ノード移動時の意味論が破綻し、さらに G2 で本来のクラスタ横断 `NodePort` を `service` へ導入する際に API 意味論が衝突する。
4. **CNI `portmap` プラグインを許可リストへ追加して利用する案（不採用）**
   - `core/node/cni/cni.go` に `portmap` を追加してホストポート転送を委譲する案。
   - **棄却理由**：(a) `portmap` は独自テーブルへ非同期にルールを書くため、`core/netpol` の単一原子的 `nft -f -` 置換と整合せず、`forward` 既定拒否との協調やクラッシュ時ロールバックが崩れる。(b) クラスタ横断の `/sys/` 排他調停を持たない（後勝ち上書きになる）。(c) 実際に `nftables` バックエンドで非ローカル宛先を誤捕捉する CVE-2025-67499 が発生しており、Nayutar 固有のテナント CIDR 除外・越境遮断不変条件を外部プラグインに委ねるべきではない。
5. **`hostIP` 省略時の既定値を Kubernetes と同じ `"0.0.0.0"` にする案（不採用）**
   - 互換性優先で `hostIP` 未指定を全インターフェース公開とする案。
   - **棄却理由**：Nayutar の既定拒否・最小露出原則に反し、開発・検証用やローカルプロキシ背後のワークロードが誤って公開 NIC や管理網へ露出するリスクが高い。既定を `"127.0.0.1"` に固定して `core/k8sdiff` の `DIVERGE-SPEC` で明示検証し、外部公開が必要な場合だけ明示的 IP または `"0.0.0.0"` / `"::"` を書かせる方が安全かつ監査可能である。
6. **ユーザー空間 TCP/UDP プロキシ（`lk-node` がソケットを `bind` して中継する）を主経路にする案（不採用）**
   - カーネル DNAT の代わりに `lk-node` がホストポートを `listen` し、コンテナ IP へプロキシ転送する案。
   - **棄却理由**：(a) すべてのデータプレーン通信がユーザー空間コピーと `lk-node` のファイルディスクリプタ上限を経由し、性能とレイテンシが劣化する。(b) `lk-node` の再起動・クラッシュで全公開接続が即座に切断される（カーネル `nf_conntrack` 上の DNAT はプロセス再起動中も確立済み接続を維持できる）。(c) クライアント送信元 IP が失われ、`netpol` による単一原子的データプレーン強制にも反する。
7. **索引キーを `/sys/host-ports/<node>/<proto>/<port>/<hostIP>` の 4 段キーにする案（不採用）**
   - `hostIP` までキーに含めて 1 バインディング＝1 キーとする案。
   - **棄却理由**：`0.0.0.0` と `127.0.0.1` が別キーになるため、並行配置時に片方が `0.0.0.0`、もう片方が `127.0.0.1` を同時に確保してしまう競合を単一キー比較で防げず、全プレフィックス走査＋複数キー `Txn` 比較が必要になる。また IPv6 アドレスの `:` をキーセグメント文法へ組み込む複雑さが増す。`(node, proto, port)` の 3 段キー＋値内 `bindings` マップが原子性・簡潔性ともに優れる。
8. **IPv6 `"::1"` を暗黙のユーザー空間プロキシで補完する案（不採用）**
   - IPv4 は `nftables` DNAT、IPv6 `::1` だけ裏で別機構のユーザー空間プロキシを混ぜる案。
   - **棄却理由**：同一の `hostPort` 宣言に対して 2 系統の異なる障害特性・権限モデル・性能特性が混在し、`nftables` 単一原子的バッチと検証オラクルの一貫性を損なう。Linux カーネルの制約上できない `::1` は G1 では fail-closed で明示拒否し、非ループバック IPv6 を正規に扱う。

## 影響とトレードオフ

- **得るもの**：
  - テナント隔離・既定拒否 `forward`（外部 DNAT も所有テナントの `ingress` ポリシーに従う）・原子的 `nft -f -` バッチを保ったまま、ホストローカルおよび `ingress` 許可済み外部送信元から宣言済みバックエンドポートだけへ安全に到達できる。
  - `Objects` が配置・削除の同一 `Txn` で `/sys/host-ports/<node>/<proto>/<port>` を維持するため、複数テナント間・ワイルドカード／特定 IP 間のポート乗っ取りと二重割当を構造的に防止でき、孤立 claim や orphan GC も発生しない。
  - `hostIP` 既定 `"127.0.0.1"`（`core/k8sdiff` `DIVERGE-SPEC` で検証）・`lk-gate` のテナント水準 Cedar アクション `BindHostPort`（[[0112]]）・`lk-node` 起動時設定検証による自ノード全待ち受けポートの重複除外と `/sys/node-inventory/<node>` に公開する任意マップ `hostPorts.allowedRanges`（省略時は無効、[[0114]]）による `lk-scheduler` `F-hostPort` 除外（`HostPortNotAllowed`、0121）および `lk-node` 多層防御拒否により、誤設定による外部露出やホストローカル／ノード待ち受けポート乗っ取りを防げる。
- **失うもの・制約**：
  - `hostPort` は単一ノード局所の束縛であり、ノード障害時に他ノードへ移動しても元のノード IP からは自動転送されない（クラスタ横断の `NodePort` / `LoadBalancer` は G2 0080 の範囲）。
  - 1 `unit` あたりの合計 `hostPort` 宣言数は 16 件を上限とする（単一 etcd `Txn` の 128 操作制限内に収めるための設計制約）。
  - IPv6 ループバック `"::1"` の `hostIP` 指定は G1 では利用できない（非ループバック IPv6 または IPv4 `127.0.0.1` を使用する）。
  - Kubernetes の `hostIP` 既定 `0.0.0.0` とは意図的に異なるため、KRM 取り込み（`core/k8smap`）では明示的な変換規則・警告を定める必要がある。
- **引き受けるリスクと緩和策**：
  - ホスト上の非 Nayutar プロセスが直接 `bind` しているポートと `hostPort` が重なると、`nat_prerouting`/`nat_output` がホスト側プロセスより先にパケットを奪い得る。省略時無効のノード許可レンジマップ `hostPorts.allowedRanges`（起動時にノード自身の全待ち受けポート重複を拒否し、運用者が明示した安全な範囲のみ解放、[[0114]]）・必須 Cedar アクション `BindHostPort`（[[0112]]）・既定 `127.0.0.1` の多層防御で乗っ取りリスクを抑える。
  - `net.ipv4.conf.<nbr-T>.route_localnet = 1` の有効化は、誤った `guard_input`/`guard_forward` 変更時にホスト `127.0.0.1` 露出または `127.0.0.1:<hostPort>` 応答の自己ロックアウトを招き得る。有効化をループバック公開中のテナントブリッジ `nbr-<T>` のみに絞り、`guard_input` 末尾の `iifname "nbr-*" drop` に重ねた先頭多層防御ガード `iifname "nbr-*" ip daddr 127.0.0.0/8 ct direction original drop`（IPv6 `::1` は無条件 `drop`）・`guard_forward` 先頭の無条件 `drop` 規則と実カーネル `nftables` 陽性／陰性・変異試験で継続検証する。
- **今後の検証ゲート**：
  - 保護対象 Lean パッチのユーザー適用後、`core/hostport`・`core/resource`・`core/netpol`・`core/work`・`core/node`・`core/controller`・`core/k8sdiff` の実装、ゴールデン試験、実カーネル `nftables` 試験（`curl` 含む）、`lake comparator`、および G1 前結合オラクル（0122）通過をもって実現を確認する。

## 関連ADR

- [[0001]]：動かさない前提（Kubernetes 代替・既定拒否・オラクル先行）
- [[0004]]・[[0006]]・[[0022]]：etcd `Txn` 契約・テナント最上位キー空間・`/sys/` キー族とキーコーデック（本 ADR で [[0022]] 決定 8・9 のテナント削除ドレインを条項改訂し `/sys/host-ports/` スクラブを追加）
- [[0013]]・[[0025]]・[[0026]]・[[0027]]・[[0030]]・[[0101]]：封筒・葉パス所有権・`Objects` 同一 `Txn` の `ref/` 逆参照索引（本 ADR の `/sys/host-ports/` 索引の前例）・LKAL スキーマ・`WithSpecValidator`
- [[0016]]・[[0033]]・[[0034]]：既定拒否 `nftables` ネットワークポリシー・テナント別ブリッジ・原子的バッチ・`guard_forward`/`guard_input`（本 ADR で `table inet nayutar` の `RenderNft` 層に NAT チェインと `forward_dispatch`/`hostport_in` を統合し、`CompileNft` の `chain forward` と `Netpol.lean` は無変更に保つ）
- [[0031]]・[[0089]]：`core/node`・CNI 許可リスト（`loopback`・`bridge`・`host-local` 不変；`net.bridge.bridge-nf-call-iptables=0` 下で L3 折り返しによりヘアピンが成立するため `hairpinMode: true` 追加および [[0031]] 改訂は不要）
- [[0037]]：`workload`/`unit` スキーマ（本 ADR で `container-spec` に `ports` を追加）
- [[0041]]：Kubernetes 差分オラクル（`ClassDivergeSpec`・`CompareDivergeSpec` による `hostIP` 既定 `127.0.0.1` 検証）
- [[0042]]：保護対象 Lean モデルの推移的閉包保護とユーザー適用手順
- [[0051]]・[[0092]]：コントローラ SDK `InScope`（`ReadOnlySys` の `SysHostPorts`）と `/sys/node-health/` の自動削除規約
- [[0100]]：`net.nayutar/networkpolicy` 境界一本化
- [[0109]]・[[0110]]・[[0112]]：制御面プロセス構成（`lk-gate`・`lk-scheduler`）・`/sys` キー族一覧（`FamilyHostPort` 集約）・リーダ term フェンス・Cedar 認可（必須アクション `BindHostPort` と `/sys/host-ports/` 読み取り専用境界）
- [[0114]]：`lk-node` デーモン（`hostPorts.allowedRanges` 任意マップ［省略時無効・起動時待ち受けポート重複検証］・`unit` IP 取得・`route_localnet` 設定・原子的バッチ再適用）
- [[0115]]：`net.nayutar/service`・`endpoints`・テナント別 DNS（`service` と `unit` の責務分離およびテナント DNS 待ち受けポート 53 の `lk-node` 起動時重複除外）
- [[0120]]：`unit`/`workload`/`node` スキーマ版上げ
- 後続・兄弟 ADR：0080（G2 `cilium/ebpf` データプレーン・`NodePort`/VIP・将来の IPv6 `::1`）、0121（`lk-scheduler` の `F-hostPort` フィルタと `InvNoHostPortConflict`）、0122（G1 前結合オラクル）、後続の 0124（0124 が本 ADR に依存するため `depends-on` 辺は張らない；決定 5.1 の無テナント送信元 `<wgDev>` 越境除外および `forward_dispatch` の `<wgDev>` 分岐と本 ADR の同一ノード限定 DNAT 境界、`nat_postrouting` の DNAT/ヘアピン規則→`ct status dnat return`→外部 egress SNAT の順序契約、および送信元側 `guard_forward` での `@cluster_node_underlay_{v4,v6}` 遮断によるノード横断非ループバック `hostPort` 隔離）
