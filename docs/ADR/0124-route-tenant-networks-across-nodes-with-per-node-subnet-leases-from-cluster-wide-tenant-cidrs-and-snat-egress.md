---
title: クラスタ共通テナント CIDR からのノード別サブネットリース・WireGuard 暗号鍵ルーティングメッシュ・SNAT 外部 egress により複数ノード間テナント通信を実現する
status: proposed
date: 2026-12-08
depends-on: ["0001", "0004", "0016", "0022", "0024", "0033", "0034", "0042", "0092", "0109", "0110", "0111", "0112", "0114", "0115", "0116"]
---

# 0124: クラスタ共通テナント CIDR からのノード別サブネットリース・WireGuard 暗号鍵ルーティングメッシュ・SNAT 外部 egress により複数ノード間テナント通信を実現する

## コンテキスト

[[0016]]・[[0033]]・[[0034]] は、テナント別 Linux ブリッジ `nbr-<sha256(tenant)[:11]>` と非重複テナント CIDR を組み合わせ、`br_netfilter` 非依存で既定拒否のネットワークポリシーを `table inet nayutar`（および `.deny` テナント向け `table bridge nayutar`）で強制する基盤を確立した。しかし [[0034]] 決定 6・7 は単一ノード起動時の静的適用に範囲を限定していた。

- テナントの CIDR はノードの運用者が手書きする束（`netpol.schema.lkal`）にのみ置かれ、クラスタ共通の正準ソースを持たない（[[0034]] 決定 6）。
- ポリシーの適用は `lk-node` の起動時 1 回限りであり、動的更新を扱わない（[[0034]] 決定 7）。
- `guard_forward`・`guard_input`・`table bridge nayutar` はテナントのアドレス全体が自ノードのブリッジ `nbr-<T>` からしか来ない単一ノード前提で書かれており（`core/netpol/nft.go:457-531`）、他ノードから到着した同一テナント・許可済み異テナントのパケットをすべて `drop` する（[[0034]] 決定 7）。

[[0109]]〜[[0116]] によって複数ノード構成の制御面（`lk-gate`・`lk-reconciler`・`lk-scheduler`・`lk-live`）・常駐 `lk-node` デーモン・クラスタ横断のヘッドレス DNS（[[0115]]）・ホストポート DNAT（[[0116]]）が整うにつれ、異なるノード上に配置された `unit` 同士がネイティブ IP で到達し、かつテナント単位の既定拒否と外部 egress 通信を両立する仕組みが不可欠になった。

同時に、Nayutar の既存不変条件と実カーネル検証で判明した脅威境界をすべて満たさなければならない。

1. **ストア契約に Lease / TTL を入れない**（[[0004]]）：期限切れによる暗黙のサブネット回収は禁止し、分断ノードの稼働中ユニットとアドレスが衝突するスプリットブレインを構造的に防ぐ。
2. **制御面障害時のデータプレーン継続性と有界自己フェンス**（[[0114]]）：短時間の `lk-gate` 到達不能（`peerStaleTimeoutMs` 未満）では既存 WireGuard ピア構成・経路・`nftables` 規則・稼働中ユニットを剥がさない。一方、`peerStaleTimeoutMs` 以上 Watch 進捗が途絶した分断ノードはリモート WireGuard ピアおよびリモート `<wgDev>` 経路のみを fail-closed に自己撤去（ローカルユニット・ローカルブリッジ・`nftables` は維持）することで、回収・再割当後のサブネット詐称を構造的に防ぐ（決定 3.4）。
3. **単一アクティブ書込者と任期フェンス**（[[0110]]・[[0112]]）：すべての `/sys` 書込は `lk-gate` を通り、リーダ役割 `reconciler` の `term` `modRev` フェンスを受ける。
4. **既存データプレーン資産を活かし最小構成を保つ**（[[0001]] 前提 4・[[0016]]）：L2 オーバーレイ（VXLAN の内側イーサネットや FDB 同期）やノード内蔵 BGP スピーカを持ち込まず、Linux カーネル組み込みの WireGuard（L3 暗号鍵ルーティング）・専用 `rtproto` の L3 経路表・単一原子的 `nft -f -` バッチ（[[0033]]・[[0116]]）で完結させる。
5. **非信頼アンダーレイ上の送信元詐称の暗号遮断とアンダーレイ前提の可用性限定**：当初検討した非カプセル化 L3 `via` 経路＋L2 `ether saddr` MAC 束縛案は、共有 L2 上の侵害ノードが `ip link set <nic> address <target-mac>` で他ノードの MAC を偽装するだけで `ether saddr` と `fib` の双方をすり抜けて他ノードのリース IP を詐称できることが実カーネル再現（決定 7(c) 3.(ii) に収録した最小再現コマンド列；本 ADR 実装時にコミット済みカーネルオラクル試験として固定化する実装義務付き）で実証された。よってノード間テナント通信には **WireGuard 暗号鍵ルーティングメッシュ** を採用し、ノード公開鍵とノード別サブネットリース（`AllowedIPs`）を暗号的に 1 対 1 束縛することで、MAC 偽装・他ノードリース詐称・盗聴をカーネル内で遮断し、アンダーレイに委ねる前提を**可用性（UDP 到達性）のみ**へ縮減する。

## 決定

> 本決定は設計（`proposed`）であり、以下に示す新設パッケージ（`core/subnetipam` 等）・`/sys` キーファミリーとルート・WireGuard メッシュ構成器・`RenderNft` 拡張・経路マネージャ・Lean モデル・DRT・`clustersim` 試験・実カーネル試験はいずれも未実装である。

複数ノード間のテナント通信は、**WireGuard 暗号鍵ルーティングメッシュ（L3 IP-in-UDP、L2 オーバーレイなし）**、**クラスタ共通テナント CIDR とノード別サブネットリース**、および **`table inet nayutar` の共有 `nat_postrouting` による外部 egress SNAT** で実現する。L2 `ether saddr` MAC 束縛は廃止する。

### 0. 受理済み ADR 0034 の条項レベル改訂・アンダーレイ前提の再定義・所有境界

受理済み [[0034]] の既存ファイルは一切変更せず、本 ADR により次の 2 条項を条項単位で改訂する。

- **[[0034]] 決定 6 の改訂**：「CIDR の割り当てはノードの運用者が書く束（`netpol.schema.lkal`）だけが持つ」を改訂し、クラスタ運用時のテナント CIDR の単一正準ソースをストアの `/sys/tenant-networks/<tenant>` とする。`net.nayutar/networkpolicy` kind に `spec.cidrs` を持たせない点は維持し、`lk-node` はノード制限（[[0112]]）の下で自ノード配置テナントのみの `net.nayutar/networkpolicy` と `/sys/tenants/*`・`/sys/tenant-networks/*` のテナントディレクトリ（および `/sys/subnet-leases/*`）を統合して `core/netpol.CompileWithDirectory` でコンパイルする（スタンドアロン試験向け `netpol.schema.lkal` 束の復号契約と既存 `Compile` はそのまま維持する）。
- **[[0034]] 決定 7（第 2・第 3 箇条書き）の改訂**：
  - 第 2 箇条書き（起動時のみ適用）を改訂し、`lk-node` が Watch 駆動で `nft -f -` 原子的置換・WireGuard ピア集合更新・専用 `rtproto` 経路の差分更新を動的に行う。
  - 第 3 箇条書き（単一ノード前提の入口束縛）を改訂し、`guard_forward`・`guard_input`・`table bridge nayutar` のローカル束縛を自ノードのリースサブネット `localSubnets[T]` へ狭め、リモートリース送信元は **WireGuard デバイス `<wgDev>` からの着信のみ**（WireGuard 暗号鍵ルーティングの `AllowedIPs` 検証通過後、加えて多層防御の `fib` RPF 付き）を受理し、`<wgDev>` 以外のすべてのインターフェースから着信するリモートリース送信元を無条件 `drop` する。
  - [[0034]] 決定 7 の残りの箇条書き（確立済み接続の継続、ガード規則を Lean モデルに含めず実カーネル試験で検証する方針、同一ブリッジ内 ARP/ND 送信者束縛、無テナント間転送の拒否）はそのまま維持する。
- **アンダーレイ前提の再定義（WireGuard が保証する領域 vs アンダーレイに残る領域）**：
  - 旧来の「信頼済み L2 アンダーレイ前提」および L2 隣接性前提を撤廃する。
  - **WireGuard が暗号的に保証する性質（非信頼 L2/L3 アンダーレイ上でも成立）**：
    1. **ピア認証とノード別リースへの送信元束縛**：各ノードの WireGuard 秘密鍵はノード内で生成され決してノード外へ出ない。公開鍵 `underlay.wgPublicKey` はノード制限と証明書シリアル検査（[[0111]]・[[0112]]）の下で当該ノード本人のみが `/sys/node-inventory/<N>` へ書き込む。各ピアの `AllowedIPs` を当該ノードのアクティブなリース集合（IPv4・IPv6 双方）に厳格一致させることで、侵害された別ノードやアンダーレイ上の攻撃者は他ノードのリース IP を送信元として注入できない（MAC 偽装・外側 IP 偽装・正規ピア鍵による他ノードリース詐称・未知鍵はいずれも遮断）。
    2. **ノード間テナント通信の機密性・完全性**：ノード間を流れるすべてのテナント IP パケットは WireGuard セッション上で認証付き暗号化（AEAD）され、アンダーレイ上の盗聴・改ざんから保護される。
    3. **L3 アンダーレイ透過性**：WireGuard は L3 IP パケットを UDP でカプセル化するため、参加ノードが同一 L2 ブロードキャストドメインに属する必要がなく、多ラック L3 ルーティング網をそのまま跨げる。
  - **アンダーレイ網に引き続き依存する性質（可用性のみ）**：
    - アンダーレイ網に求めるのは、ノード間 `underlay.{v4, v6}` の WireGuard UDP ポート（既定 `51820`）および制御面 TLS 1.3 mTLS 接続（`lk-gate`・`lk-live`・死活中継）の**到達性・可用性のみ**である。
    - 敵対的なアンダーレイによる UDP パケット破棄・遅延・帯域枯渇（DoS）および外側パケットのメタデータ（ピア IP・サイズ・タイミング）観測は WireGuard の保護範囲外であるが、送信元詐称・テナント越境注入・ペイロード盗聴は構造的に成立しない。
- **[[0092]]（`/sys/node-health/<node>` スキーマ）の条項レベル拡張**：受理済み [[0092]] の既存ファイルは変更せず、回収フェンス（決定 3）のために `core/nodehealth/nodehealth.schema.lkal`（`:46-71`）へ任意の `network` レコード（`appliedRev`：`.int`、`min = 0`、`max = 9007199254740991`）を追加し、`at-least-one "section"` を `["cordon", "devices", "links", "network"]` へ拡張する（`network` のみが存在する健全ノードの `/sys/node-health/<node>` も空自動削除の対象外となる）。
- **他 ADR が所有する条項改訂・設定定義の委任**：
  - テナント終了ドレイン時に `/t/<tenant>/` 以外のクラスタ共通 `/sys` 状態（`/sys/host-ports`・`/sys/subnet-leases/*/<tenant>`・`/sys/tenant-networks/<tenant>`、および解放済み CIDR の `/sys/cidr-quarantine/<family>/<prefix-key>` 記録）を解放するための **[[0022]] 決定 8 の条項レベル改訂**（現行 `core/store/tenant/registry.go:278` の `drainAndDelete` は `/t/<tenant>/` のみ削除）は **[[0109]]** が所有し、本 ADR はそれに接続する。
  - `node.lkal` の **`network` 設定セクション**（`uplink`・`mtu`・`rtproto`・`snatAddressV4`・`snatAddressV6`・**`wireguard { listenPort, device, peerStaleTimeoutMs }`**）および `/sys/node-inventory/<node>` の **`underlay { v4, v6, wgPublicKey, wgListenPort, peerStaleTimeoutMs }`**（`underlay.peerStaleTimeoutMs` を含む）欄のスキーマ定義は **[[0114]]** が所有し、本 ADR はそれらを参照・消費する（`underlay.mac` および `programViaRoutes` は廃止）。

### 1. データ形状・LKAL v0.3 スキーマ・書込主体・検証規則

`/sys` キーファミリーの完全一覧と `Keyspace.lean` 拡張の正準定義は [[0109]] に、HTTP/2 ルート・書込主体・読取主体・Cedar 認可およびノード制限の正準表は [[0112]] に委ねる。本 ADR は新たに設ける 3 つの `/sys` 記録（`/sys/tenant-networks/<tenant>`・`/sys/subnet-leases/<node>/<tenant>`・`/sys/cidr-quarantine/<family>/<prefix-key>`）のデータ形状・不変条件・スキーマを定める。いずれもリソース封筒ではなく、[[0022]]・[[0092]] と同様に埋め込み LKAL v0.3 スキーマで検証する正準 LKAL-JSON とする。

#### 1.1 クラスタ共通テナントネットワーク記録：`/sys/tenant-networks/<tenant>`

- **キー文法**：`<tenant>` は `keyspace.ValidateTenant`（`core/store/keyspace/validate.go:66-68`、1〜63 バイト小文字 RFC 1123 ラベル）を満たし、かつ `/sys/tenants/<tenant>`（[[0022]]）に `active` として登録済みでなければならない。
- **書込主体**：通常運用ではクラスタ管理者のみが `lk-gate` の管理ルート経由で書き込む（[[0112]]）。テナント終了ドレイン時（`/sys/tenants/<tenant>` が `.terminating` の間）は `lk-gate` がテナントフェンス下のドレイン `Txn` 列で当該テナントの `/sys/subnet-leases/*/<tenant>` を全削除した後に `/sys/tenant-networks/<tenant>` を削除する（[[0022]] 決定 8 の条項レベル改訂は [[0109]] が所有）。`lk-reconciler`・`lk-node` は読み取り・Watch のみ。
- **埋め込み LKAL v0.3 スキーマ（新設予定 `core/subnetipam/tenant_network.schema.lkal`）**：

```lkal
@lkal "0.1"

lkal-schema = "0.3"
id = "nayutar:sys/tenant-network/0.1"
version = "0.1.0"
doc = "Cluster-wide tenant CIDR pool and per-node subnet sizing under /sys/tenant-networks/<tenant>."

root {
  field "cidrs" {
    type = .list
    required = true
    min-items = 1
    max-items = 16
    items {
      type = .string
      min-length = 1
      max-length = 43
    }
  }
  field "shrinkTo" {
    type = .list
    min-items = 1
    max-items = 16
    items {
      type = .string
      min-length = 1
      max-length = 43
    }
  }
  field "nodeMaskV4" {
    type = .int
    default = 24
    min = 1
    max = 30
  }
  field "nodeMaskV6" {
    type = .int
    default = 64
    min = 1
    max = 126
  }
  field "nat66" {
    type = .bool
    default = false
  }
}
```

- **`lk-gate` 書き込み時検証（fail-closed）**：
  1. `cidrs`（および指定時の `shrinkTo`）の全要素が正準 IPv4 または IPv6 プレフィックス（ホストビット 0、`core/netpol/prefix.go:165-172` の `ParsePrefix` 契約）であること。
  2. 全域プレフィックス（`0.0.0.0/0`・`::/0`、`core/netpol/deploy.go:40-45` の `ErrWholeAddressSpaceCIDR` 相当）および IPv4 射影 IPv6（`::ffff:0:0/96` と重なる IPv6 プレフィックス、`core/netpol/deploy.go:32,46-51` の `ErrIPv4MappedCIDR` 相当）を拒否する。ループバック（`127.0.0.0/8`・`::1/128`）・リンクローカル（`169.254.0.0/16`・`fe80::/10`）・マルチキャスト（`224.0.0.0/4`・`ff00::/8`）と重なる CIDR も拒否する。
  3. 同一テナント内、全既存 `/sys/tenant-networks/*`、および未満了の `/sys/cidr-quarantine/<family>/<prefix-key>` 台帳（決定 1.3）との間で **CIDR が一切重複しないこと**（`core/netpol/prefix.go:125-134` の `PrefixesOverlap` で検査）、かつ `netpol.TenantBridgeName`（`core/netpol/netpol.go:218-221`）が既存テナントと衝突しないこと（`core/netpol/deploy.go:53-59` の `ErrBridgeNameCollision` 相当）。
  4. すべての IPv4 CIDR `p` について `p.Bits <= nodeMaskV4 <= 30`、すべての IPv6 CIDR `p` について `p.Bits <= nodeMaskV6 <= 126` であること。
  5. **2 段階のテナント CIDR 縮小（Two-Phase CIDR Shrink）**：既存 `/sys/tenant-networks/<tenant>` の `cidrs` を直接縮小する更新は fail-closed で拒否し、必ず次の 2 段階で縮小する。
     - **第 1 段階（`shrinkTo` 宣言と新規割当停止）**：管理者が `/sys/tenant-networks/<tenant>` に目標 CIDR 集合 `shrinkTo` を書き込む（`shrinkTo` の全要素が現行 `cidrs` に包含され、規則 1〜4 を満たすこと）。`controller:subnet-ipam` は `shrinkTo` を観測次第、`shrinkTo` 外のスロットからの新規リース割当を即座に停止し、`shrinkTo` 外の既存リースは対象ノードの退役・ドレイン（決定 3 の回収手順）完了を待つ（稼働中ノードのリースを強制剥奪しない）。
     - **第 2 段階（全影響リース `ModRev` 比較付き CAS 確定）**：`lk-gate` は当該テナントの全 `/sys/subnet-leases/*/<tenant>` を読み取り、`shrinkTo` 外に存在するリースが 0 件であることを確認したうえで、`/sys/tenant-networks/<tenant>` 自体の `ModRev` および**影響する全リースキーの `ModRev` 比較**を単一 `Store.Txn` の `Cmp` に積んだ CAS で `cidrs = shrinkTo`・`shrinkTo` 削除を原子確定する（並行する `subnet-ipam` 書込や状態変化があれば CAS 失敗として再検証する；第 1 段階の書込により旧 `tenantNetRev` の未完了割当 `Txn` も必ず失敗する）。縮小によって手放された旧 CIDR 範囲は同一 `Store.Txn` で `/sys/cidr-quarantine/<family>/<prefix-key>` 台帳（決定 1.3）へ記録する。
     - テナント終了ドレイン以外の通常管理削除で `/sys/tenant-networks/<tenant>` を削除する場合も、`/sys/subnet-leases/*/<tenant>` が 0 件であることを全リース `ModRev` 比較付きで確認し、解放された CIDR を同一 `Store.Txn` で `/sys/cidr-quarantine/<family>/<prefix-key>`（決定 1.3）へ記録する。
- **テナント終了ドレインおよび解放済みテナント CIDR の隔離**：
  - テナント終了時（`/sys/tenants/<tenant>` が `.terminating`）、`lk-gate` はテナントフェンス下のドレイン `Txn` 列で `/sys/host-ports`（[[0116]]）、`/sys/subnet-leases/*/<tenant>`、最後に `/sys/tenant-networks/<tenant>` を順に削除する（[[0022]] 決定 8 の条項レベル改訂は [[0109]] が所有）。
  - テナント削除または 2 段階縮小の第 2 段階で解放されたテナント CIDR は、古い経路・conntrack・DNS キャッシュとの衝突による越境誤配送を防ぐため、削除／縮小と同一の `Store.Txn` で `/sys/cidr-quarantine/<family>/<prefix-key>` 台帳（決定 1.3）へ記録する（`untilMs = nowMs + tenantCidrQuarantineMs`、既定 `300000` ms［5 分］、試験では `sim.Clock` 駆動；キー族の正準登録は [[0109]]・[[0112]] に委ねる）。
  - 隔離期間（`nowMs < untilMs`）が満了するまで、当該 CIDR と重なるいかなるプレフィックスも別テナントへ割り当てられない（規則 3）。期限切れエントリは `controller:subnet-ipam` による掃除または後続の `/sys/tenant-networks` 書込 `Txn` 時に明示削除し、etcd Lease / TTL は一切使わない（[[0004]]）。

#### 1.2 ノード別サブネットリース記録：`/sys/subnet-leases/<node>/<tenant>` と `/sys/node-inventory/<node>` の責務分離

- **キー文法**：`<node>` はノード登録・発行層で 1〜63 バイト小文字 RFC 1123 ラベルを強制し（[[0111]]・[[0114]]）、キー空間コーデック層は `keyspace.ValidateNode`（`core/store/keyspace/validate.go:97-100`）で検査する。`<tenant>` は `keyspace.ValidateTenant` とする。
- **書込主体・読取権限**：
  - 通常運用の割当・更新・ノード退役回収の唯一の書込主体は **`lk-reconciler` 内の `controller:subnet-ipam`**（`lk-gate` 経由、すべての書込 `Txn` にリーダ役割 `reconciler` の `term` `modRev` フェンス必須、[[0109]]・[[0110]]・[[0112]]）とする。
  - **`controller:subnet-ipam` の読取権限（[[0112]] の `/sys` 認可表で許可）**：`controller:subnet-ipam` はテナント活性監視・割当・`underlay` 追従・失効判定・配置監視・回収フェンス確認・隔離掃除のために、**`/sys/tenants/*`**（`SysTenants`）、**`/sys/nodes/*`**、**`/sys/node-health/*`**（[[0092]]・決定 3 の `network.appliedRev` 確認用、[[0112]] の読取行へ追加）、**`/sys/node-inventory/*`**、**`/sys/node-identities/*`**（[[0111]]）、`/sys/tenant-networks/*`、`/sys/subnet-leases/*`、`/sys/cidr-quarantine/*`（決定 1.3）、および既存のテナント横断配置射影ルート **`GET /sys/nodes/{node}/units?watch=true`**（[[0112]] が `controller:subnet-ipam` に読取許可を付与）を読み取り・Watch する。
  - 上記に対する限定的な書込例外は、テナント終了ドレイン時（`.terminating`）に `lk-gate` がテナントフェンス下で `/sys/subnet-leases/*/<tenant>` を削除すること（[[0109]]）の 1 点のみとする。失効・削除対象ノード `N` 自身からの解放確認（`releaseAck`）経路は設けない（一方、残存する非失効ノード `M` の適用進捗は `/sys/node-health/<M>` の `network.appliedRev` で確認する、決定 3）。
  - `lk-node` は全ノード・全テナントの `/sys/tenants/*`・`/sys/tenant-networks/*`・`/sys/subnet-leases/*`・`/sys/node-inventory/*`・`/sys/node-identities/*` を読み取り・Watch のみ許可され（[[0112]]）、`/sys/subnet-leases/*` への書き込みは一切できない（`net.nayutar/networkpolicy` の読取は引き続き自ノードへユニットが配置されたテナントに限定する、決定 5.1）。
- **`/sys/node-inventory/<N>` における `underlay.wgPublicKey` の単独正準所有**：
  - 各ノード `N` の WireGuard 公開鍵 `underlay.wgPublicKey`（および待受ポート `underlay.wgListenPort`［既定 `51820`］とエンドポイント IP `underlay.{v4, v6}`）の単一正準ソースは **`/sys/node-inventory/<N>`**（スキーマ定義は [[0114]] 所有）とする。
  - `PUT /sys/node-inventory/{node}` は [[0111]]・[[0112]] のノード制限（`{node} == N`）および全ルート共通の証明書シリアル・未失効検査（`/sys/node-identities/<N>` が `revoked == false` かつピア証明書シリアル ∈ `{activeSerialHex, previousSerialHex}`）の下で**ノード `N` 本人のみが書き込み可能**であり、他ノードやコントローラが `underlay.wgPublicKey` を書き換えることはできない。
  - `underlay.wgPublicKey` は `/sys/subnet-leases/<N>/<T>` へ重複複製しない。これにより、鍵ローテーション時はノード `N` の `/sys/node-inventory/<N>` 更新 1 回で全ピアへ伝播し、ノード失効時は `lk-gate` が失効と同一 `Txn` で `/sys/node-inventory/<N>` を削除（および `/sys/node-identities/<N>.revoked = true` を記録）した瞬間に全ピアが即座に `N` を WireGuard ピア一覧から排除できる（決定 3.5）。
- **埋め込み LKAL v0.3 スキーマ（新設予定 `core/subnetipam/subnet_lease.schema.lkal`）**：

```lkal
@lkal "0.1"

lkal-schema = "0.3"
id = "nayutar:sys/subnet-lease/0.1"
version = "0.1.0"
doc = "Per-node subnet lease record under /sys/subnet-leases/<node>/<tenant>."

root {
  field "subnets" {
    type = .list
    required = true
    min-items = 1
    max-items = 2
    items {
      type = .string
      min-length = 1
      max-length = 43
    }
  }
  field "underlay" {
    type = .record
    required = true
    field "v4" {
      type = .string
      min-length = 7
      max-length = 15
    }
    field "v6" {
      type = .string
      min-length = 2
      max-length = 39
    }
    at-least-one "family" = ["v4", "v6"]
  }
  field "epoch" {
    type = .int
    required = true
    min = 1
    max = 9007199254740991
  }
  field "state" {
    type = .enum
    required = true
    values = [.active, .reclaiming]
  }
  field "reclaimingSince" {
    type = .string
    min-length = 20
    max-length = 35
  }
}
```

- **各欄の意味と検証**：
  - `subnets`：当該テナントの `cidrs` が持つアドレス族ごとにちょうど 1 つ（IPv4 があれば `/nodeMaskV4`、IPv6 があれば `/nodeMaskV6`、IPv4 → IPv6 順）の正準サブネットプレフィックスを格納する。`/0` および `::ffff:0:0/96` との重複は拒否する。
  - `underlay`：`/sys/node-inventory/<node>` の `underlay { v4, v6, wgPublicKey, wgListenPort }`（[[0114]] が所有）から `v4`・`v6` を複写したアンダーレイ IP スナップショット（旧案の `mac` 欄は削除）。**ログ中継用の `address`（`logs.advertiseAddr`）および死活用の `livenessAddress`（`liveness.advertiseAddr`）はルーティング・WireGuard エンドポイント・アンダーレイ隔離集合に決して流用しない**。
    - `v4`・`v6`：ポートなしの裸の正準ユニキャスト IP（`at-least-one "family" = ["v4", "v6"]` で少なくとも一方を必須とし、ループバック・未指定・マルチキャスト・IPv4 射影 IPv6 は拒否）。WireGuard は IPv4-in-IPv6 および IPv6-in-IPv4 の双方を透過的に運べるため、デュアルスタックテナントであってもノードが `v4` と `v6` の両アンダーレイ IP を同時に持つ必要はない（クラスタ内でピア同士が共通のアンダーレイアドレス族を 1 つ以上共有すれば到達可能）。リースに `underlay.{v4, v6}` を保持し続ける目的は、ノードのアンダーレイ IP 変更・削除・`.reclaiming` 過渡期でも決定 5.1 の `@cluster_node_underlay_{v4,v6}` 隔離集合に旧アンダーレイ IP を確実に残すことである（WireGuard ピアの実際の `Endpoint` と `PublicKey` は常に `/sys/node-inventory/<node>` から直接解決する）。
  - `epoch`：`1` から始まり、リース状態遷移・`underlay` 更新・回収後の再割当のたびに狭義単調増加するフェンス整数。
  - `state`：通常運用中は `.active`。決定 3 の回収前提が成立して削除処理へ入ったリースのみ `.reclaiming` とする。他ノードは `.active` のリースのみを WireGuard `AllowedIPs`・リモート経路・ガード規則へ反映する。
  - `reclaimingSince`：`state == .reclaiming` のときに限り `reclaimingSince`（RFC 3339 UTC タイムスタンプ）を必須とし、`.active` では省略を強制する（決定 3.3）。失効・削除対象ノード自身からの `releaseAck` 欄および更新経路は設けない。

#### 1.3 CIDR 隔離台帳記録：`/sys/cidr-quarantine/<family>/<prefix-key>`

キーファミリー自体の正準登録と `Keyspace.lean` 拡張は [[0109]] に、HTTP ルート・書込主体・読取主体・Cedar アクションの正準表は [[0112]] に委ね、本節はキー符号化規則とレコードのデータ形状・スキーマを定める。

- **キー符号化（正準 CIDR との 1 対 1 写像）**：
  - `<family>`：`v4` または `v6`（ASCII 小文字、これ以外は拒否）。
  - `<prefix-key>`：`/` や `:` を含まず URL パスおよびストアキーの単一セグメントとして一意・可逆な正準 CIDR 表現とする（`/0` および `::ffff:0:0/96` との重複は拒否）。
    - **`v4`**：ホストビットを 0 にした正準 10 進ドット区切り IPv4 ネットワークアドレス（各オクテット `0..255`、先頭ゼロなし）＋ `"_"` ＋ 10 進プレフィックス長（`1..32`、先頭ゼロなし）。例：`10.20.0.0/16` ↔ `/sys/cidr-quarantine/v4/10.20.0.0_16`。
    - **`v6`**：ホストビットを 0 にした 128 ビットネットワークアドレスの完全展開小文字 16 進 32 桁（`[0-9a-f]{32}`、RFC 5952 圧縮表記の揺れと `:` を排除）＋ `"_"` ＋ 10 進プレフィックス長（`1..128`、先頭ゼロなし）。例：`fd00:10::/48` ↔ `/sys/cidr-quarantine/v6/fd000010000000000000000000000000_48`。
  - 大文字・先頭ゼロ・ホストビット非ゼロ・プレフィックス長範囲外・余分な `/`・IPv4 射影 IPv6 はすべて fail-closed で拒否する。
- **書込主体・読取主体（[[0112]] の認可表と整合）**：
  - **書込主体**：外部書込主体は **`controller:subnet-ipam`**（`lk-reconciler` 内、`reconciler` リーダ任期フェンス付き；隔離エントリの書込および期限切れエントリの掃除を行う）。また、テナント終了ドレイン（[[0109]]）・2 段階 CIDR 縮小の第 2 段階・`/sys/tenant-networks/<tenant>` 管理削除では、`lk-gate` が同一 `Store.Txn` 内の内部ストア経路で解放済み CIDR を `/sys/cidr-quarantine/<family>/<prefix-key>` へ原子的書込し、後続の `/sys/tenant-networks` 書込時にも期限切れエントリを掃除できる（解放と隔離の間に無防備窓を作らない）。
  - **読取主体**：`controller:subnet-ipam`（非重複判定・期限切れ掃除）、`cluster-admin`（運用観測）、および `lk-gate` 内部（`/sys/tenant-networks` 書込時の非重複検査）。`lk-node` には読取権限を与えない（[[0112]]）。
- **埋め込み LKAL v0.3 スキーマ（新設予定 `core/subnetipam/cidr_quarantine.schema.lkal`）**：

```lkal
@lkal "0.1"

lkal-schema = "0.3"
id = "nayutar:sys/cidr-quarantine/0.1"
version = "0.1.0"
doc = "Quarantined CIDR ledger entry under /sys/cidr-quarantine/<family>/<prefix-key>."

root {
  field "releasedAt" {
    type = .string
    required = true
    min-length = 20
    max-length = 35
  }
  field "releasedBy" {
    type = .string
    required = true
    min-length = 1
    max-length = 128
  }
  field "untilMs" {
    type = .int
    required = true
    min = 1
    max = 9007199254740991
  }
}
```

- **各欄の意味**：
  - `releasedAt`：当該 CIDR が解放・隔離登録された UTC 時刻（RFC 3339 文字列）。
  - `releasedBy`：解放の契機・書込主体を示す識別子（例：`tenant-drain:<tenant>`、`cidr-shrink:<tenant>`、`tenant-network-delete:<tenant>`、`controller:subnet-ipam`）。
  - `untilMs`：隔離期間満了時刻の Unix エポックミリ秒整数（`nowMs + tenantCidrQuarantineMs`、既定 `tenantCidrQuarantineMs = 300000` ms［5 分］、決定論的試験では `sim.Clock` 駆動）。`nowMs < untilMs` の間は当該プレフィックスと重なる CIDR の新規割当を拒否する。etcd Lease / TTL は使わず（[[0004]]）、期限切れエントリは明示的に削除する。

### 2. サブネット割当アルゴリズムと不変条件

`controller:subnet-ipam` の割当判定は、ゴルーチン・時計・網・ディスク・ストア参照を持たない純粋核（新設予定 `core/subnetipam`、`core/boundaries_test.go` の純粋性検査対象）として実装する。

1. **割当トリガ（オンデマンド・ノード存続中は固定）と `lk-scheduler`（0121）との非デッドロック契約**：
   - `controller:subnet-ipam` は [[0112]] で許可された読み取り権限のもとで `/sys/tenants/*`・`/sys/nodes/*`・`/sys/node-inventory/*`・`/sys/node-identities/*`・`/sys/tenant-networks/*`・`/sys/subnet-leases/*`・`/sys/cidr-quarantine/*` を監視し、各ノード上の配置済み `work.nayutar/unit` は既存のテナント横断配置射影ルート **`GET /sys/nodes/{node}/units?watch=true`**（[[0112]] で `controller:subnet-ipam` に読取許可）を通じて読み取り・Watch する。
   - `/sys/tenants/<tenant>` が存在し **`state == .active` である（`.terminating` でない）**、`/sys/nodes/<node>` が存在し、`/sys/node-identities/<node>` が **`revoked = true` でない**（[[0111]]・[[0112]]）、`/sys/tenant-networks/<tenant>` が存在し、`/sys/node-inventory/<node>.underlay` が有効なユニキャスト IP（`v4` または `v6` の少なくとも一方）と有効な非ゼロ 32 バイト Curve25519 公開鍵 `wgPublicKey`（正準 Base64 44 文字）および有効な `wgListenPort`（`1..65535`）を備えている状態で、`GET /sys/nodes/{node}/units?watch=true` により当該 `<tenant>` の `work.nayutar/unit` が `<node>` へ配置されたことを観測したとき（または既存リースの `underlay.{v4, v6}` が `/sys/node-inventory/<node>.underlay.{v4, v6}` と乖離したとき）、`controller:subnet-ipam` が `/sys/subnet-leases/<node>/<tenant>` を割り当て・更新する。
   - ひとたび割り当てたリースは、一時的に当該ノード上のユニット数が 0 になっても決定 3 の回収条件（ノード削除または失効墓石、かつ配置 0 件）が成立するまで保持し、ブリッジゲートウェイや IPAM 状態の不要な揺らぎと早期再利用による競合を防ぐ。
   - **鶏卵デッドロックを防ぐ `lk-scheduler`（0121）の `F-subnetLease` 境界**：本 ADR は未使用 `(node, tenant)` へのスロット浪費を避けるためオンデマンド割当を維持する（`lk-scheduler` が初回配置前に既存の `.active` リースを要求すると、`unit` 未配置→リース未作成→配置不可のデッドロックが生じる）。そのため `lk-scheduler` は `ReadOnlySys` に `SysSubnetLeases`（`/sys/subnet-leases/`）と既存の `/sys/node-inventory/` を購読し、(1) 既存リース `/sys/subnet-leases/<node>/<tenant>` が **`state == .reclaiming`** のノードは除外し（ノード名再利用時の回収レース防止）、(2) `/sys/node-inventory/<node>.underlay` が空・不正（有効な `v4`/`v6` のいずれも欠落、または有効な `wgPublicKey` 欠落）のノードを除外し、(3) **リース不在のノードは配置候補として通過させる**ことで初回配置が `controller:subnet-ipam` の割当を起動する。
   - **`lk-node` の非終端待機（`AddCNI` 遅延実行）**：`lk-node` は配置された `unit` のテナントに対する自ノードのリース `/sys/subnet-leases/<selfNode>/<tenant>` が `state == .active` であり、かつ自ノードの WireGuard デバイス `<wgDev>` が起動・構成済みであることを観測するまで `AddCNI` へ進まず待機する（fail-closed）。この待機は**恒久失敗（`.failed` や `PhaseTeardownFailed`）へ遷移させず**、`status/phase = .pending`・`status/condition/Ready = .false`（`reason = "WaitingForSubnetLease"`）を報告しながら Watch で `.active` リースを観測次第自動的に `AddCNI` を再試行・続行する（プール枯渇 `SubnetPoolExhausted` や `UnderlayInvalid` 時も同様に非終端で観測可能に保ち、解消または配置解除で回復する）。
2. **決定論的最小空きスロット選択（Lowest Free Slot）**：
   - 対象テナントの割当対象 CIDR 集合（`shrinkTo` が設定されている場合は **`shrinkTo` のみ**、未設定なら `cidrs`）を正準昇順に並べ、必要なアドレス族（IPv4 / IPv6）ごとに各 CIDR 内部の `nodeMaskV4`（または `nodeMaskV6`）境界に整列した候補サブネットを `(Hi, Lo)` 昇順（スロット `0, 1, 2, ...`）に列挙する。
   - 全テナント・全ノードの既存リース（`.active` および `.reclaiming` の両方）が保持するすべてのサブネットと重ならない（`!PrefixesOverlap`）最初の候補を決定論的に選択する。入力マップやリストの順序に一切依存しない。
   - 必要なアドレス族のいずれかで空きスロットが枯渇している場合は部分リースを書かず、fail-closed にエラー（`SubnetPoolExhausted`）を記録してコントローラのバックオフで再投入する。
   - **同一テナント限定のスロット再利用境界**：各テナントの CIDR プールは互いに素（`PrefixesOverlap == false`）であるため、あるリースが回収されて空きプールへ戻ったサブネットスロットは**構造的に同一テナント内でのみ再利用される**。別テナントへ同じアドレス範囲が割り当てられるのは、テナント削除（[[0109]]）または 2 段階縮小（決定 1.1 規則 5）の後に、決定 1.1 の**テナント CIDR 隔離期間**が満了した後に限られる。
3. **割当の 3 不変条件**：
   - **テナント・ノード横断非重複（Disjointness）**：異なる組 `(node1, tenant1) != (node2, tenant2)` の任意 2 リースが保持するサブネットは一切重複しない。この不変条件により、全ノードの WireGuard `AllowedIPs` 集合がピア間で構造的に一切重複しないことが保証される。
   - **テナント CIDR 包含（Subset）**：`/sys/subnet-leases/<node>/<tenant>` のすべてのサブネット `s` は、`/sys/tenant-networks/<tenant>` のいずれかの CIDR `c` に包含され（`c.ContainsPrefix(s)`、`core/netpol/prefix.go:117-123`）、プレフィックス長は `nodeMaskV4` / `nodeMaskV6` に一致する。
   - **単一 `Txn` CAS・テナント活性フェンス・リーダ任期フェンス**：
     - 新規割当は、`/sys/tenants/<tenant>` が `state == .active`（`.terminating` でない）かつ `ModRev == activeRev`（非 0）であることを確認したうえで、`lk-gate` 経由の **1 回の `Store.Txn`**（[[0004]]）で実行する。`Cmp` に以下をすべて積む：
       1. `ModRev("/sys/leaders/reconciler/term") == termRev`（[[0110]] の任期フェンス）
       2. `ModRev("/sys/tenants/<tenant>") == activeRev`（`/sys/tenants/<tenant>` が `.active` であることのテナント活性フェンス；`.terminating` 遷移後のドレイン中に陳腐化した `controller:subnet-ipam` が新規リースを割り当てられないようにする、[[0022]]・[[0109]]）
       3. `ModRev("/sys/tenant-networks/<tenant>") == tenantNetRev`（テナント CIDR 変更・`shrinkTo` 遷移の検知）
       4. `ModRev("/sys/nodes/<node>") == nodeRev`（非 0、ノード存続確認）
       5. `ModRev("/sys/node-identities/<node>") == identityRev`（`revoked == false` の世代確認、[[0111]]）
       6. `ModRev("/sys/subnet-leases/<node>/<tenant>") == 0`（CreateOnly）
     - `Op` は `Put("/sys/subnet-leases/<node>/<tenant>", canonicalLKALJSON)` とする。
     - `controller:subnet-ipam` は `/sys/subnet-leases/*/*` の通常運用における唯一の書込者であり、かつ新リーダは [[0110]] の追いつき障壁（`cacheRev >= acquireRev`）通過後にのみ書き込みを開始するため、全リース横断の非重複性は単一アクティブリーダ＋任期フェンス＋テナント活性フェンス＋テナント設定 CAS により保たれる。`staleTerm`（HTTP 412）受信時は [[0110]] に従い 0 回再試行・再投入なしでステップダウンフックを呼ぶ。
     - `underlay`（`v4`・`v6`）変更時の更新も同様に、`/sys/tenants/<tenant>` が `state == .active` であることを要求し、`termRev`・**`ModRev("/sys/tenants/<tenant>") == activeRev`**・`ModRev(lease) == leaseRev` を比較する単一 CAS `Txn` で行い、`epoch` を `+1` する（有効な `v4`/`v6` のいずれも欠落または `wgPublicKey` 不正の更新は `UnderlayInvalid` で fail-closed 拒否し、テナントが `.terminating` へ遷移していれば CAS 失敗で更新を抑止する）。

### 3. 回収フェンス・制御面障害時の有界自己フェンス・ノード失効時の即時ピア排除

1. **回収の必要十分条件（厳格な 4 条件論理積）とすべてのリース移動への適用**：
   - Watch が遅延または分断した残存ノード `M` は、失効済みノード `N` の WireGuard ピアを保持し続けるため、その状態でサブネット `S` を回収して別ノード `K` へ再リースすると、`N` が `M` に対して `S` を送信元詐称できる。この穴を閉じるため、リース `/sys/subnet-leases/<node>/<tenant>` の `.reclaiming` 遷移は同一のストア観測リビジョン上で次の (1) と (2) が同時に成立したときのみ許可し、最終削除（スロット返却）はさらに (3) と **(4) 全非失効ノードに対する回収フェンス** の双方の成立を必須とする（**失効・削除対象ノード `N` 自身からの `releaseAck` 経路は設けない**）。
     1. **`/sys/nodes/<node>` が削除済み（ストアに不在）、または `/sys/node-identities/<node>` が `revoked = true` の失効墓石（[[0111]]・[[0112]]）であること**。失効済みノード主体は回収判定上「不在」と同等に扱う。[[0111]]・[[0112]] により失効済み主体は新たな参加トークンなしに `/sys/nodes/<node>` の再登録・`/sys/node-inventory/<node>` 書込・SVID 更新のいずれもできないため、ノード削除後に旧 SVID で再侵入する fail-open 経路を構造的に閉じる。
     2. **当該ノードへ配置されている `work.nayutar/unit`（`spec/placement/node == <node>`）が 0 件**であること（`controller:subnet-ipam` が [[0112]] の許可下で読む `GET /sys/nodes/{node}/units?watch=true` および回収時の同ルート確認による）。
     3. **最低隔離期間（`subnetReclaimQuarantineMs`）の満了**：`.reclaiming` 遷移時刻 `reclaimingSince` から `subnetReclaimQuarantineMs`（最低待機時間［minimum delay］のみを定める）が経過していること。
     4. **全非失効ノード `M` に対する回収フェンス（(a) 適用リビジョン確認 OR (b) タイムアウト自己フェンス）**：ストア上に存在し `/sys/node-identities/<M>` が `revoked = true` でない**すべての**非失効ノード `M` について、次の (a) または (b) の少なくとも一方が成立していること。`R_revoke` は `N` の失効・削除および `.reclaiming` 遷移が可視化されたストアリビジョン（`max(R_revoke_or_delete, R_reclaiming)`）とする。
        - **(a) 適用確認（Ack）**：`M` が自身の `/sys/node-health/<M>`（ノード制限＋シリアル検査下で `M` 本人のみ書込可、[[0092]]・[[0112]]・[[0114]]；決定 0 のスキーマ拡張）へ公開する **`network.appliedRev`**（`M` がリース・インベントリ・ノード失効の変更を自ノードの WireGuard ピア表・カーネル経路・`nftables` 状態のすべてへ反映完了したストアリビジョン）が **`network.appliedRev >= R_revoke`** を満たすこと。
        - **(b) タイムアウトによる自己フェンス**：`M` が `lk-live` から連続して到達不能（`/sys/nodes/<M>` が `state == .notready` であることを `controller:subnet-ipam` が自身の単調時計で観測し続けており、かつ直近の `ModRev` 変化がない状態）である継続時間が、**`M` 自身が `/sys/node-inventory/<M>` に公開する `underlay.peerStaleTimeoutMs`**（以下 **`M.peerStaleTimeoutMs`**；ノード制限＋シリアル検査下で `M` 本人のみ書込可、[[0112]]・[[0114]]）を用いて **`M.peerStaleTimeoutMs + driftMargin`** 以上であること。`/sys/node-inventory/<M>` が不在または有効な `underlay.peerStaleTimeoutMs` を欠く非失効ノード `M` に対しては fail-closed で (b) を不成立とする（インベントリ公開または `RevokeNode` で解消する）。`M` が最後に制御面と正常通信できた時刻は `lk-live` が `M` の到達不能を観測した時刻より前であるため、後述の有界時計レートドリフト仮定の下で、(b) の成立は `M` が既に自身の `M.peerStaleTimeoutMs` 超過により全リモート WireGuard ピアを自己撤去済みであることを含意する。
   - **すべてのリース移動への一律適用**：上記の回収フェンス（全非失効ノード `M` に対する (a) `network.appliedRev >= R_revoke` または (b) `M.peerStaleTimeoutMs + driftMargin` 以上の連続到達不能）は、ノード失効時に限らず、**サブネットリース `S` がノード `N` から別ノード `K` へ移動するあらゆる経路（ノード削除後の再割当・回収と再リース・リース移管のすべて）に例外なく適用する**（非失効移動時の基準リビジョンも `S` が `N` のアクティブリースから外れた `.reclaiming` 遷移リビジョンとする）。
   - **有界時計レートドリフト仮定（[[0024]] の時刻仮定と並置）**：
     - [[0024]] が各プロセスの単調時計（`CLOCK_MONOTONIC`）と `livesim` の壁時計ずれ（±500 ms）を明示的に前提としているのと並び、本回収フェンス (b) は **「すべての残存ノード `lk-node` および `lk-live`／`controller:subnet-ipam` の単調時計の、物理実時間に対するレートドリフトが既知の有界値 `ρ` 以内（`|rate - 1| <= ρ`）である」** ことを明示的な運用仮定として置く。
     - `driftMargin` は各ノード `M` の `M.peerStaleTimeoutMs`（[[0114]] のスキーマ上限値 `maxPeerStaleTimeoutMs` 以下）に対する最悪相対レートドリフト分（`2ρ · maxPeerStaleTimeoutMs / (1 - ρ)`）に、`lk-live` の検知・確定遅延および `lk-node` 側のローカル自己フェンス実行時間を加えた安全マージン以上とする（通常の NTP 統制・水晶発振器では `ρ <= 10⁻⁴`［100 ppm］だが、保守的初期値として `driftMargin = 30000` ms［30 秒］を採る）。この仮定を超える時計停止・逸脱（例：単調時計が進まないまま `driftMargin` を超える VM ライブマイグレーション凍結）では (b) の時間境界は保証されない（[[0024]] と同一の運用仮定境界）。
   - **クラスタ側設定検証と `subnetReclaimQuarantineMs` の位置づけ（fail-closed）**：
     - `network.wireguard.peerStaleTimeoutMs` はノードごとの `node.lkal` 設定（[[0114]]）であり、`subnetReclaimQuarantineMs` と `driftMargin` は本 ADR が所有するクラスタ側設定であるため、**大域不等式 `peerStaleTimeoutMs + driftMargin < subnetReclaimQuarantineMs` はノード起動時検証から撤去する**。`lk-node` は自身の `network.wireguard.peerStaleTimeoutMs` が [[0114]] のスキーマ上下限内であることのみを起動時に検証し、その値を `/sys/node-inventory/<node>` の `underlay.peerStaleTimeoutMs` へ公開する。
     - `lk-reconciler`（クラスタ側設定検証）は自身が所有するクラスタ設定についてのみ起動時に fail-closed 検証する：`driftMargin > 0`（保守的初期値 `30000` ms［30 秒］）、`subnetReclaimQuarantineMs > 0`（初期値 `300000` ms［5 分］）、および `subnetReclaimQuarantineMs > driftMargin`（さらに `driftMargin` が [[0114]] のスキーマ上限 `maxPeerStaleTimeoutMs` に対する有界ドリフト下限を満たすこと）。
     - **`subnetReclaimQuarantineMs` は最低待機時間（minimum delay）のみを定める**。ある分断ノード `M` の公開値が `M.peerStaleTimeoutMs + driftMargin > subnetReclaimQuarantineMs` であっても、条件 (3) と条件 (4) の論理積により回収は `max(subnetReclaimQuarantineMs, M.peerStaleTimeoutMs + driftMargin)` 経過（または `M` の復帰・`appliedRev >= R_revoke` 公開）まで待機するため、ノードごとの設定差によって詐称窓が開くことはない。
2. **単独では決して回収しない状態（[[0024]]・[[0092]] との明確な境界）**：
   - **配置ユニット数 0 件のみ（`/sys/nodes/<node>` 存続かつ未失効）**：一時的なスケールインや退避直後であっても、`/sys/nodes/<node>` が存在し失効していない限り**絶対にリースを回収しない**。
   - `/sys/node-health/<node>` の **`cordon`**（[[0092]]）：新規配置の抑止のみであり、既存ユニットは稼働し続けるため**絶対にリースを回収しない**。
   - `/sys/nodes/<node>` の **`state == .notready`**（[[0024]]）：一過性の分断や障害検知直後のノード上ではユニットが稼働を継続しているため**絶対にリースを回収しない**。
   - `/sys/nodes/<node>` の **`evictable == true`**（[[0024]]）：スケジューラ／退避コントローラへの退避許可に過ぎず、配置解除と `/sys/nodes/<node>` 削除（または失効）が完了するまでは**絶対にリースを回収しない**。
3. **2 段階のフェンス付き回収と隔離期間待機（`.active` → `.reclaiming` → 隔離期間満了＋全ノードフェンス成立 → 削除）**：
   - **第 1 段階（`.reclaiming` 遷移）**：上記条件 (1) と (2) が同時に成立したとき、`controller:subnet-ipam` は `termRev`・ノード不在または失効墓石の `ModRev`（`ModRev("/sys/nodes/<node>") == 0` または `revoked = true` の `ModRev("/sys/node-identities/<node>") == identityRev`）・`ModRev(lease) == activeRev` を比較する単一 CAS `Txn` で `state = .reclaiming`・`reclaimingSince = now`・`epoch = epoch + 1` へ遷移させる。`.reclaiming` の間もスロットは空きプールへ戻さず、他ノードは Watch で `.reclaiming` を観測して当該サブネットを `AllowedIPs`・リモート経路・`remoteSubnets[T]` から撤去したのち（残存アクティブリースが 0 件になったピアはピア一覧から削除）、`/sys/node-health/<M>` の `network.appliedRev` を更新する。
   - **第 2 段階（最低隔離期間満了かつ全非失効ノードフェンス成立後の削除；対象ノード `N` の `releaseAck` 経路なし）**：失効・削除対象ノード `N` からの解放確認（`releaseAck`）による短縮経路は一切設けない。`controller:subnet-ipam` は `reclaimingSince` から最低待機時間 **`subnetReclaimQuarantineMs`**（初期値 `300000` ms［5 分］、[[0024]] と同じく検証ゲートで調整、決定論的試験では `sim.Clock` で駆動）が経過し、かつ条件 (4)（全非失効ノード `M` について (a) `/sys/node-health/<M>.network.appliedRev >= R_revoke` または (b) `/sys/node-inventory/<M>` 公開値に基づく `M.peerStaleTimeoutMs + driftMargin` 以上の連続到達不能）が成立した後に、条件 (1)（ノード不在または `revoked = true`）・条件 (2)（`GET /sys/nodes/{node}/units` で配置ユニット 0 件）および `ModRev(lease) == reclaimingRev` を再検証したうえで、`termRev` フェンス付き単一 CAS `Txn` により `/sys/subnet-leases/<node>/<tenant>` を `Delete` し、スロットを同一テナントの空きプールへ返却する。なお、この隔離待機とフェンス確認は etcd Lease / TTL による自動期限切れ削除ではなく明示的な削除・失効後の安全待機であり、[[0004]] に反しない。
4. **制御面障害時の `lk-node` の振る舞いと有界自己フェンス（[[0114]] との整合）**：
   - `lk-node` は `lk-gate` との正常な Watch（または `410 Gone` 後の正常な全件 `List`）によって変更・削除を積極的に観測（positively observe）し、WireGuard・経路・`nftables` への反映を完了するたびに、その観測リビジョンを `/sys/node-health/<selfNode>` の `network.appliedRev` へ書き込む（連続変化時はコアレスしてよいが、失効・`.reclaiming`・リース変更を観測したリビジョンは遅延なく公開する）。
   - **短時間の制御面障害（`< network.wireguard.peerStaleTimeoutMs`）**：`lk-gate` の到達不能・TLS/HTTP2 切断・一時タイムアウトを直ちにリース削除と解釈せず、既に適用済みの WireGuard デバイス・ピア一覧・経路・テナントブリッジ・`nftables` 規則・稼働中ユニットをすべて維持しながら（[[0114]]）、有界バックオフで Watch 再接続を続ける。
   - **長期分断時の fail-closed 自己フェンス（`>= network.wireguard.peerStaleTimeoutMs`）**：`lk-node` が自身の単調時計で **`network.wireguard.peerStaleTimeoutMs`**（[[0114]] の `node.lkal` 設定、初期値 `120000` ms）以上、連続して `lk-gate` からの正常な Watch 進捗（イベント・進捗通知・または正常な全件再同期）を得られなかった場合、`lk-node` は **fail-closed で自己フェンスを発動**し、決定 4.5 の削除順に従って **すべてのリモート `<wgDev>` 経路（`dev <wgDev> proto <rtproto>`）およびすべてのリモート WireGuard ピア（`ReplacePeers: true`・空ピア一覧）を撤去**する（自ノードの稼働中ユニット・ローカルテナントブリッジ・`nftables`・自ノードリース宛てローカル通信は維持する）。リモートピアおよびリモート `<wgDev>` 経路を再追加してよいのは、`lk-gate` との接続が復旧し、`/sys/node-identities/*`・`/sys/node-inventory/*`・`/sys/tenant-networks/*`・`/sys/subnet-leases/*` の**全件再同期（full resync）を完了**した後のみであり、再適用完了後に最新の `network.appliedRev` を `/sys/node-health/<selfNode>` へ公開する。
5. **ノード失効（Revoke）時の全ピア一覧からの即時排除**：
   - 管理者が `POST /sys/node-identities/{node}/revoke`（Cedar `RevokeNode`）または `DELETE /sys/nodes/{node}`（失効を包含）を実行すると、`lk-gate` は同一 `Store.Txn` で `/sys/node-identities/<N>` に `revoked = true` 墓石を書き込み、`/sys/node-inventory/<N>`・`/sys/node-health/<N>`（および存在すれば `/sys/nodes/<N>`）を原子削除する（[[0109]]・[[0111]]・[[0112]]）。
   - 全ピア `lk-node` は `/sys/node-identities/*` および `/sys/node-inventory/*` を Watch しており（[[0112]] §6）、**`/sys/node-identities/<N>.revoked == true` または `/sys/node-inventory/<N>` の削除を観測した瞬間に、`controller:subnet-ipam` の `.reclaiming` 遷移やユニット退避の完了を待たずに即座に**以下を決定 4.5 の削除順で実行し、完了後に `/sys/node-health/<selfNode>` の `network.appliedRev` を当該リビジョン以上へ進める：
     1. `N` の全リース向け `dev <wgDev> proto <rtproto>` 経路を削除する（以後 `N` 宛てトラフィックは即座にテナント `blackhole` 経路へ落ちて遮断される）。
     2. `wgctrl` で `N` の公開鍵を `<wgDev>` のピア一覧から削除する（`PeerConfig{PublicKey: pub[N], Remove: true}`）。これにより `N` が旧秘密鍵で送出するすべての WireGuard パケット・ハンドシェイクが即座にカーネル内で拒否される。
     3. `nft -f -` を再適用し、`N` のリースを `remoteSubnets[T]` から除外する（なお `@cluster_node_underlay_{v4,v6}` はリースが回収削除されるまで `.active`/`.reclaiming` リース側の `underlay.{v4, v6}` 和集合により `N` の旧アンダーレイ IP を遮断し続ける）。

### 4. `lk-node` による WireGuard メッシュ構成・鍵管理とカーネル経路プログラミング

`lk-node` の `node.lkal` における **`network` セクション**（`uplink`・`mtu`・`rtproto`［既定 `120`］・`snatAddressV4`・`snatAddressV6`・**`wireguard { listenPort, device, peerStaleTimeoutMs }`**）のスキーマ定義は **[[0114]]**（`core/node/node.schema.lkal` 拡張）が所有し、本節はその設定値を用いる WireGuard メッシュと経路制御の振る舞いを定める。

1. **WireGuard デバイスと Netlink 構成 API**：
   - 各 `lk-node` は起動時に Linux カーネルの L3 WireGuard インターフェース（`type wireguard`、インターフェース名 `network.wireguard.device`［既定 `"nayutar-wg0"`、1〜15 バイトの有効な Linux インターフェース名、`nbr-` で始まってはならず `network.uplink`・`"lo"` とも異なること］）を 1 つ作成・管理し、MTU を **`underlayMTU - 80`**（決定 6.3）へ設定して `UP` にする。`<wgDev>` 自身にはテナント IP アドレスを割り当てない。
   - 待受 UDP ポートは `network.wireguard.listenPort`（既定 `51820`、`1..65535`）とする。
   - デバイスおよびピアの照会・構成は、Linux カーネルの WireGuard Generic Netlink UAPI（`include/uapi/linux/wireguard.h`、`WG_CMD_GET_DEVICE`・`WG_CMD_SET_DEVICE`・`WGDEVICE_F_REPLACE_PEERS`・`WGPEER_F_REMOVE_ME`・`WGPEER_F_REPLACE_ALLOWEDIPS`、`kernel.org`）を直接話す Go ライブラリ **`golang.zx2c4.com/wireguard/wgctrl`**（`Client.ConfigureDevice`・`wgtypes.Config`・`wgtypes.PeerConfig`、`pkg.go.dev`）で行う（外部 `wg` CLI のシェル起動には依存しない）。
2. **ピア集合・`AllowedIPs`・エンドポイント解決**：
   - `selfNode` が `<wgDev>` へ登録するピア集合は、次の条件をすべて満たすリモートノード `N != selfNode` のみとする：
     1. `/sys/node-identities/<N>` が `revoked == true` でないこと。
     2. `/sys/node-inventory/<N>` が存在し、有効な非ゼロ 32 バイト Curve25519 公開鍵 `underlay.wgPublicKey`・有効な `underlay.wgListenPort`（既定 `51820`）・および `selfNode` と共通のアンダーレイアドレス族（IPv4 または IPv6）の有効なユニキャスト IP を持つこと。
     3. `/sys/subnet-leases/<N>/*` に `state == .active` のリースが 1 件以上存在すること。
   - 各適格ピア `N` の `wgtypes.PeerConfig` は次で決定論的に組み立てる：
     - **`PublicKey`**：`/sys/node-inventory/<N>.underlay.wgPublicKey`。
     - **`Endpoint`**：`selfNode` と `N` の双方が `underlay.v4` を持つ場合は `(<N.underlay.v4>, <N.underlay.wgListenPort>)`、そうでなく双方が `underlay.v6` を持つ場合は `(<N.underlay.v6>, <N.underlay.wgListenPort>)` を選択する（共通アンダーレイ族が存在しない場合はピアを追加せず fail-closed で警告・メトリクスを記録する）。
     - **`AllowedIPs`**（`ReplaceAllowedIPs: true`）：全テナント `T` にわたる `N` の `state == .active` リース `/sys/subnet-leases/<N>/<T>` の `subnets`（IPv4・IPv6 双方）を正準昇順に並べた**厳密な和集合**。`.reclaiming` リースや自ノードリースは決して含めない。決定 2.3 の `leases_disjoint` により、異なる 2 ピアの `AllowedIPs` が重複することは構造的に起きない。
   - 上記条件を満たさなくなったノード（失効・インベントリ削除・アクティブリース 0 件）は `wgtypes.PeerConfig{PublicKey: oldKey, Remove: true}` で即座にピア一覧から削除する。起動時・`410 Gone` 再同期時には現在のカーネル側ピア一覧との厳密差分を適用（または `ReplacePeers: true` で原子置換）し、クラッシュ残留ピアを残さない。
3. **鍵生成・保管と鍵ローテーション（切替窓の明示）**：
   - **ノードローカル鍵生成と非流出不変条件**：初回起動時、`lk-node` は `sim.RootedDisk`（`core/sim/interfaces.go:251`）経由で `<stateDir>/wireguard/private.key`（ディレクトリ `0700`・鍵ファイル `0600`、所有 [[0114]]）の有無を確認し、不在なら `wgtypes.GeneratePrivateKey()`（CSPRNG）で 32 バイト Curve25519 秘密鍵を生成して原子保存する。**秘密鍵はノード外へ一切送信せず**、etcd・`lk-gate`・監査ログ・`/sys/node-inventory/<N>` にも一切現れない。通常再起動時は同ファイルから既存秘密鍵を再読込し、公開鍵を変えずにセッションを維持する。
   - **公開鍵の公開**：秘密鍵から導出した 32 バイト公開鍵を正準 Base64（44 文字）として `/sys/node-inventory/<N>` の `underlay.wgPublicKey` へ書き込む（ノード `N` のみが書込可能、決定 1.2）。
   - **鍵ローテーション手順（`private.key.next` コミット後昇格・再起動時調整）と有界切替断絶窓の明示**：
     - Linux カーネルの WireGuard Netlink UAPI（`include/uapi/linux/wireguard.h`：`WGPEER_A_PUBLIC_KEY`・`WGPEER_A_ALLOWEDIPS`、`kernel.org`）および `wgctrl`（`wgtypes.PeerConfig`、`pkg.go.dev`）では、各ピアは**単一の 32 バイト公開鍵**で識別され、1 つの WireGuard デバイス内の暗号鍵ルーティング表は各 `AllowedIPs` プレフィックスを高々 1 ピアへ写像する。したがって、同一 `<wgDev>` 上で同一ノードのリース（`AllowedIPs`）に対して旧鍵と新鍵の 2 ピアを同時に有効化することはできない（後から追加したピアが同一プレフィックスを奪う）。
     - このため、単一デバイス運用における長期静的鍵ローテーションは **`private.key.next` への先行永続化＋`PUT` コミット後昇格（promote-on-commit）＋再起動時整合回復（restart reconcile）** とする（なお WireGuard のデータセッション対称鍵自体はプロトコル内部で自動再鍵交換されるため、長期鍵ローテーションは運用上の定期更新に限り、**秘密鍵漏えいが疑われる場合はローテーションではなく決定 3.5 のノード失効＋新規参加トークン再参加**を使う）：
       1. 対象ノード `N` が新鍵ペア `(priv_new, pub_new)` をローカル生成し、既存の `<stateDir>/wireguard/private.key` を無変更のまま残して、**`<stateDir>/wireguard/private.key.next`**（権限 `0600`、`fsync` 済み）へ `priv_new` を原子保存する。
       2. `N` は `PUT /sys/node-inventory/<N>` により `underlay.wgPublicKey = pub_new` を公開する。
       3. **コミット後昇格（promote-on-commit）**：`PUT /sys/node-inventory/<N>` がストアへコミット（成功応答）した**後に限り**、`N` は `<stateDir>/wireguard/private.key.next` を `<stateDir>/wireguard/private.key` へ原子リネーム（親ディレクトリ `fsync` 含む）して昇格させ、直後に自ノード `<wgDev>` の `PrivateKey` を `ConfigureDevice` で `priv_new` へ切り替える（時刻 `t_N`）。`PUT` が失敗した場合は `private.key.next` を破棄し、旧 `private.key` を維持する。
       4. **再起動時整合回復（restart reconcile）**：`lk-node` 起動時に `<stateDir>/wireguard/private.key.next` が残存している場合、`lk-node` は `lk-gate` から `/sys/node-inventory/<N>` を読み取り、インベントリ上の `underlay.wgPublicKey` が `private.key.next` から導出した公開鍵と一致すれば `private.key.next` を `private.key` へ原子昇格して新鍵を採用し、一致しなければ（`PUT` 未コミットと判定して）`private.key.next` を破棄して既存 `private.key` を継続使用する。
       5. 各ピア `P` は `/sys/node-inventory/*` の Watch で `pub_new` を観測次第、単一の `ConfigureDevice` 呼び出しで `{PublicKey: pub_old, Remove: true}` と `{PublicKey: pub_new, Endpoint: ..., ReplaceAllowedIPs: true, AllowedIPs: leases(N)}` を投入する（時刻 `t_P`）。
       6. 後続パケット送信時に WireGuard が 1-RTT ハンドシェイクを実行し通信を再開する。
     - **切替断絶窓の上界**：Watch が健全な場合のピア `P` とノード `N` 間の最大断絶窓は **`|t_P - t_N| + REKEY_TIMEOUT (5 s) + jitter (≤ 333 ms) + 1 RTT`** である（Watch 切断時は再同期完了までの時間を加算）。理由：`t_N` と `t_P` の不一致窓 `|t_P - t_N|` の間にいずれかの側がハンドシェイク開始（Handshake Initiation）を送出すると相手鍵不一致で無応答破棄され、WireGuard プロトコル仕様（`wireguard.com/protocol/`）に従い開始側は **`REKEY-TIMEOUT`（5 秒固定）＋ランダムジッタ（0〜333 ms）** 経過するまで次のハンドシェイク開始を送出しないため、再送後の 1-RTT ハンドシェイク完了まで最大で上記の上界となる（サブ秒の切替窓は保証されない）。無断（make-before-break）の鍵ローテーションにはノードあたり二重の WireGuard デバイス・二重ポート・二重経路切替が要るため、G1 では単一デバイスの簡潔さを優先してこの有界切替窓を引き受ける。
4. **専用 `rtproto` 番号による経路所有権の隔離と `dev <wgDev>` 経路集合**：
   - Linux `rtnetlink(7)`（`man7.org`）において、`RTPROT_STATIC`（`4`）以上（`>= RTPROT_STATIC`）の `rtm_protocol` 値は管理者・ユーザー空間デーモン向けの経路所有権識別領域として開放されている（`RTPROT_STATIC` 自体は管理者設定、それを超える値はカーネルが解釈せずユーザー空間デーモン間の識別子として透過的に保持する）。`/etc/iproute2/rt_protos`（`ip-route(8)`、`man7.org`）の既定予約（`0..4`, `8..18`, `42` babel, `84` ovn, `99` openr, `186..192` bgp/isis/ospf/rip/eigrp、および FRR の `194` sharp）と衝突しない空き番号として **`rtproto = 120`** を既定値に採用する（[[0114]] の `network.rtproto` で `100..185` 内の任意値へ変更可、`0..4` および既知予約値は拒否）。
   - `lk-node` は**自設定の `rtproto` が付いたメイン経路表の経路だけ**を追加・置換・削除し、`proto kernel`・`proto boot`・`proto static`・`proto dhcp` や他ルーティングデーモンの経路には一切触れない。起動時・再同期時には `proto <rtproto>` の既存経路を列挙し、目標経路集合との厳密差分だけを適用する（クラッシュ残留経路の冪等な収束）。
   - **各ノードが設定する経路集合**：
     - **テナント CIDR ごとの `blackhole` 経路**：アクティブな全 `/sys/tenant-networks/<tenant>` の全 CIDR に対し、`blackhole <tenant-cidr> proto <rtproto>`（IPv4・IPv6 双方）を設定する。最長一致（LPM）により、自ノードのリースサブネットは CNI `bridge` が作る `nbr-<T>` の `proto kernel` 直結経路へ、他ノードのアクティブリースは下述の `<wgDev>` 経路へ振り分けられ、**未割当・`.reclaiming`・失効済み・回収済みのテナント領域宛てパケットはホストの既定経路へ漏れず確実に破棄される**（ルーティングループおよび意図しない外部 SNAT を防止）。
     - **リモートアクティブリースごとの `dev <wgDev>` 直接経路（IPv4・IPv6 双方）**：決定 4.2 の適格ピア `N != selfNode` が持つすべての `state == .active` リースについて、IPv4 サブネットには `<subnet-v4> dev <wgDev> proto <rtproto>`、IPv6 サブネットには `<subnet-v6> dev <wgDev> proto <rtproto>` を設定する（L3 WireGuard デバイスへの直接経路のため `via` ネクストホップは不要であり、送信先ピア選択は WireGuard ドライバが内側宛先 IP と `AllowedIPs` の最長一致で行い、外側 UDP を当該ピアの `Endpoint` へ送出する。自ノード自身のリースサブネットは `nbr-<T>` の `proto kernel` 経路が担うため `<wgDev>` 経路は作らない）。
5. **fail-closed な適用順序（`nftables`・WireGuard ピア・経路の前後関係）**：
   - **追加・更新時（新規テナント CIDR・新規リモートリース・自ノードリース有効化）**：**先に `nft -f -` 原子的バッチを適用し、成功した後に `wgctrl` で WireGuard ピア／`AllowedIPs` を更新し、最後に `dev <wgDev> proto <rtproto>` 経路を追加・置換する**。これにより、経路が開通した瞬間に既に `guard_forward`・`forward`・`nat_postrouting` と WireGuard 暗号鍵束縛の双方が最新状態であり、無防備な転送窓や誤 SNAT 窓を作らない。前段が失敗した場合は後段を実行しない。
   - **削除・失効時（ノード失効、リモートリースの `.reclaiming` 遷移／削除、テナント削除）**：**先にリモート `dev <wgDev>` 経路を削除し、直後に `wgctrl` で WireGuard ピア削除／`AllowedIPs` 縮小を行い、その後に `nft -f -` 原子的バッチを更新する**。経路を先に外すことで対象サブネット宛て通信は直ちにテナント `blackhole` 経路へ落ちて外部 SNAT へ漏れず、直後のピア削除により着信側の暗号受理も即座に遮断される。テナントネットワーク自体を削除するときは、全リモート `dev <wgDev>` 経路削除 → WireGuard `AllowedIPs` 縮小 → `nft -f -` 更新 → ローカルユニット／ブリッジ撤去後の `blackhole` 経路削除の順とする。

### 5. `netpol` 規則の分割強制（ノード制限との両立）と Lean モデルの保護境界

#### 5.1 ノード間フローの分割強制・`forward_dispatch`・部分的 `CompileWithDirectory`・ガードチェイン

- **`Evaluate` が「送信元テナント egress ∧ 宛先テナント ingress」に厳密分解できることのコード検証**：
  - `spec/Nayutar/Netpol.lean:378-396`（`evaluate`）・`core/netpol/netpol.go:391-430`（`Evaluate`）において、`connState == .invalid` は `.drop`、`.established | .related` は `.accept`、`.new` で送信元・宛先がそれぞれテナント `srcT`・`dstT` に属するとき、`srcT.tenant == dstT.tenant && srcT.intraTenant == .allow` なら `.accept`、それ以外は `matchesTenantRules cp srcT .egress pkt && matchesTenantRules cp dstT .ingress pkt` で判定される。
  - 各ルールのピア照合（`spec/Nayutar/Netpol.lean:355-361` `matchesPeer`・`:451-457` `rulePeerPrefixes`、`core/netpol/nft.go:202-215` `expandPeerPrefixes`）が相手テナントから参照するのは **`peer.cidrs` のみ**であり、相手テナントの `rules` や `intraTenant` は一切参照しない。
  - `compile_tenants_cidrs_disjoint`（`spec/Nayutar/Statements/Netpol.lean:17-24`）により異テナント間 CIDR は互いに素であるため、送信元・宛先の双方がテナントに属する全ノード間フロー（同一テナント `.allow`・`.deny` 双方および異テナント）について、送信元側の単体述語 `evalSourceEgress(dir, srcT, pkt)`（`srcT.intraTenant == .allow ∧ dst ∈ srcT` または `matchesTenantRules dir srcT .egress pkt`）と宛先側の単体述語 `evalDestIngress(dir, dstT, pkt)`（`dstT.intraTenant == .allow ∧ src ∈ dstT` または `matchesTenantRules dir dstT .ingress pkt`）の論理積は **`evaluate cp pkt` と厳密に同値**である（非テナント端点を含む `<wgDev>` 越境フローは後述のモデル外除外として常に `.drop` とする）。
  - 一方、`CompileNft` の 3 段階構造（`core/netpol/nft.go:98-129`、`spec/Nayutar/Netpol.lean:488-528`）を確認すると、Stage 1 の `tenant_<T>`（`nft.go:139-170`・`Netpol.lean:488-496`）には `intraTenant == .allow` 向け `intraRules`（`daddr ∈ T.cidrs → accept`）が含まれるのに対し、Stage 2 の `tenant_<U>_in`（`nft.go:172-193`・`Netpol.lean:498-502`）は単一ノード前提（Stage 1 が先に通る前提）で `intraRules` を含まない。したがって、`CompileNft`（`chain forward`・`tenant_<T>`・`tenant_<T>_in`）を一切変えずに着信側分割強制を `evalDestIngress` と完全一致させるには、着信側ディスパッチチェイン `forward_wg_in` で `tenant_<U>_in` へ飛ぶ直前に `U.intraTenant == .allow` 向け同一テナント許可規則を置く必要がある。
- **ノード制限を保った部分ポリシーコンパイル（`CompileWithDirectory`）**：
  - [[0112]]・[[0114]] のノード制限（最小権限）を変更せず維持し、`lk-node` は引き続き**自ノードにユニットが配置されているテナントの `net.nayutar/networkpolicy` のみ**を読み取る。
  - 現行 `Compile(PolicyBundle)`（`core/netpol/netpol.go:224-388`、Pass 4 の `:355-361`）は `PeerKindTenant` を `b.Tenants` 内のポリシー集合からしか引けないため、リモートにのみ存在する相手テナントを参照すると `ErrUnknownPeerTenant` になる。そこで、`/sys/tenants/*`（活性テナント集合）と `/sys/tenant-networks/*`（クラスタ CIDR）から組み立てるテナントディレクトリ **`TenantDirectory`**（`{Tenant, CIDRs}` の集合）を受け取る入口 **`CompileWithDirectory(localBundle PolicyBundle, dir TenantDirectory) (*CompiledPolicy, *CompileError)`** を追加する（既存 `Compile(b)` は `dir` を `b.Tenants` から導出して委譲する後方互換入口として維持）。
  - `CompileWithDirectory` は (1) `dir` 全体のテナント名・重複・CIDR 有効性・テナント内／テナント間 CIDR 非重複（Pass 1〜3 相当）を検証し、(2) `localBundle.Tenants` の各テナントが `dir` に存在し CIDR が一致することを検証したうえで、(3) Pass 4 の `PeerKindTenant` 検証および `expandPeerPrefixes`（`core/netpol/nft.go:202-215`）の相手テナント CIDR 展開を **`dir` に対して解決**する（`dir` に存在しない相手テナントのみ fail-closed で `ErrUnknownPeerTenant` を返す）。`CompileNft` は `localBundle.Tenants`（自ノード配置テナント）のみに対して `tenant_<T>`・`tenant_<T>_in`・`forward` を生成する。
- **`forward_dispatch`（[[0116]]）によるノード間分割強制とローカル 3 段階の共存**：
  - **`chain forward`・`tenant_<T>`・`tenant_<T>_in`（`CompileNft`、`core/netpol/nft.go:82`）は変更しない**。
  - 単一ノードかつ `HostPortBinding` 空のときは既存 `RenderNft` とバイト完全一致を維持する。複数ノードルーティング文脈（`wgDev != ""`）またはアクティブな `HostPortBinding`（[[0116]]）があるとき、`RenderNft` は `guard_forward`（priority `-10`）の後ろに単一の `priority 0` ベースチェイン **`chain forward_dispatch`**（[[0116]] と共有）を出力し、WireGuard 越境パケットを片側ステージ専用チェインへ振り分ける（`TenantChainName(T)` = `tenant_<T>`・`TenantInChainName(T)` = `tenant_<T>_in`、`core/netpol/netpol.go:208-215`、ハッシュ接尾辞なし）：
    ```nft
    chain forward_dispatch {
      type filter hook forward priority 0; policy drop;
      ct state invalid drop
      ct state { established, related } accept
      oifname "<wgDev>" jump forward_wg_out
      iifname "<wgDev>" jump forward_wg_in
      # (0116 hostport_in 分岐：HostPortBinding 非空時のみ、宣言済み宛先を tenant_<T>_in へ jump)
      jump forward
    }

    chain forward_wg_out {
      # 送信側ノード：送信元テナント T（自ノード配置テナント）の egress ステージのみ（Stage 1 + Stage 3）
      # 各ローカルテナント T と c ∈ T.CIDRs について Stage 1:
      ip saddr <c_v4> jump tenant_<T>
      ip6 saddr <c_v6> jump tenant_<T>
      # Stage 1 から egress 一致で return したパケットの完了（Stage 3）:
      ip saddr <c_v4> accept
      ip6 saddr <c_v6> accept
      drop
    }

    chain forward_wg_in {
      # 着信側ノード：宛先テナント U（自ノード配置テナント）の ingress ステージのみ（intra-allow + Stage 2）
      # U.intraTenant == .allow のローカルテナント U と同族 CIDR 対 (c1, c2) について:
      ip saddr <c1_v4> ip daddr <c2_v4> accept
      ip6 saddr <c1_v6> ip6 daddr <c2_v6> accept
      # 各ローカルテナント U と c ∈ U.CIDRs について Stage 2:
      ip daddr <c_v4> jump tenant_<U>_in
      ip6 daddr <c_v6> jump tenant_<U>_in
      drop
    }
    ```
  - **各経路の網羅性**：
    - **送信側ノードから `<wgDev>` へ出るノード間フロー（`oifname "<wgDev>"`）**：`forward_wg_out` で送信元テナントの Stage 1（`tenant_<T>`）＋Stage 3 のみ評価する（`intraTenant == .allow` の同一テナント宛ては `tenant_<T>` 内で即 `accept`、egress 許可一致時は `return` 後に Stage 3 で `accept`、不一致・未登録送信元は `drop`）。
    - **着信側ノードへ `<wgDev>` から入るノード間フロー（`iifname "<wgDev>"`）**：`forward_wg_in` で宛先ローカルテナントの `intraTenant == .allow`（同一テナント）または Stage 2（`tenant_<U>_in`）のみ評価する（不一致および自ノード非配置テナント宛ては末尾 `drop`）。なお `iifname "<wgDev>" oifname "<wgDev>"` は優先度 `-10` の `guard_forward` が先に `drop` するため二重一致しない。
    - **ノード内フローおよび外部フロー（`oifname != "<wgDev>"` かつ `iifname != "<wgDev>"`）**：従来どおり [[0116]] の `hostport_in`（外部 DNAT 時）および無改変の `jump forward`（Stage 1 + Stage 2 + Stage 3 の両ステージ評価）を通る。
  - **非テナント端点を含む `<wgDev>` 越境フローのモデル外除外と `Evaluate` との明示的乖離**：
    - 送信元・宛先の**少なくとも一方が非テナント（untenanted）**である `.new` パケットが `<wgDev>` を跨ぐ経路については、分割強制は `Evaluate`（`spec/Nayutar/Netpol.lean:378-396`・`core/netpol/netpol.go:391-430`）より**厳格（常に `.drop`）**であり、これを**意図的なモデル外除外（model-external exclusion）**として明示する：
      1. **非テナント送信元 → リモートノード上のテナントユニット（`srcT = none, dstT = some U`）**：`Evaluate`（`spec/Nayutar/Netpol.lean:393-394`・`core/netpol/netpol.go:423-427`）は `matchesTenantRules cp U .ingress pkt` で判定して `.accept` し得るが、分割強制では送信側の `forward_wg_out`（ローカルテナント CIDR に一致しないため末尾 `drop`）および `evalSplitWgOut` が常に `.drop` とする。
      2. **テナント送信元 → `<wgDev>` 経由でルーティングされる外部（非テナント）宛先（`srcT = some T, dstT = none`）**：`Evaluate`（`spec/Nayutar/Netpol.lean:391-392`・`core/netpol/netpol.go:418-422`）は `matchesTenantRules cp T .egress pkt` で判定して `.accept` し得るが、分割強制では着信側の `forward_wg_in`（ローカルテナント CIDR に一致しないため末尾 `drop`）および `evalSplitWgIn` が常に `.drop` とする。
      3. （双方非テナント `srcT = none, dstT = none` は `Evaluate`・分割強制ともに `.drop` で一致、`spec/Nayutar/Netpol.lean:395-396`・`core/netpol/netpol.go:428-430`。）
    - **これらのフローがノード間（`<wgDev>`）を跨ぎ得ないデータプレーン上の理由**：
      - **着信側 WireGuard `AllowedIPs`（暗号鍵ルーティング）**：着信側ノードの WireGuard ピア `AllowedIPs` は送信側ノードが保有するアクティブなテナントサブネットリース集合のみであるため、非テナント送信元 IP を内側送信元とするパケットは復号直後にカーネルの WireGuard 暗号鍵ルーティングによって無条件ドロップされる。送信側 `forward_wg_out` の `drop` は暗号層と整合した明確な早期遮断である。
      - **外部 egress はホストノードのローカル `<uplink>`＋SNAT から直接送出**：テナントユニット発の外部宛てパケットは `<wgDev>` へルーティングされず（`dev <wgDev>` 経路はリモートテナントサブネットリースのみであり、`0.0.0.0/0`・`::/0` は `AllowedIPs` に置かず、`guard_forward` も `iifname "<wgDev>" oifname "<uplink>" drop` で中継を遮断）、ホストノード自身のローカル `<uplink>` から SNAT（決定 6）を経て送出されるため、ホストノード上の無改変 `jump forward` が `Evaluate` 通りに判定する。
      - **[[0116]] の `hostPort` DNAT は同一ノード限定（local-only）**：外部トラフィックがユニットへ到達するのは当該ユニットをホストするノード上のローカル `hostPort` DNAT（[[0116]]）のみであり、他ノードへ `<wgDev>` 経由で転送されない（`guard_forward` も `iifname "<uplink>" oifname "<wgDev>" drop` で外部着信の `<wgDev>` 転送を禁止）。ホストノード上では `forward_dispatch` の `hostport_in`／無改変 `jump forward` が `Evaluate` 通りに宛先テナントの ingress 規則を評価する。
    - **形式仕様および差分オラクルでの位置づけ**：双方テナント所属を前提とする `Nayutar.Netpol.split_enforcement_matches_evaluate` を維持したまま、決定 5.2 に 2 つ目のユーザー適用保護定理 **`Nayutar.Netpol.split_enforcement_drops_untenanted_across_wg`**（非テナント端点を持つ `.new` フローは `<wgDev>` 越境の分割強制で決して `.accept` されない）を宣言する。`Evaluate` との上記 2 方向の乖離はモデル外除外であり、外部送信元から他ノード上ユニットへのノード横断転送等を扱う Kubernetes シナリオが `core/k8sdiff` に含まれる場合は **`DIVERGE-SPEC`** として記録する。
  - **ガード 3 箇所（`RenderNft` 層、`core/netpol/nft.go:327-531`）の複数ノード化**：
  - `RenderNft` にノード固有のルーティング文脈（WireGuard デバイス名 `wgDev`、アップリンク名 `uplink`、テナントごとの `localSubnets[T]`、および適格な未失効リモートピアが保持するアクティブなリモートサブネット和集合 `remoteSubnets[T]`）を渡す拡張入口を設ける（旧案の `mac[N]` 引数は廃止）。ルーティング文脈が空（単一ノード互換モード）のときは既存 `RenderNft` とバイト完全一致を維持する。
  - すべての `localSubnets[T]`・`remoteSubnets[T]` は配備前検査（`CheckDeployable`、`core/netpol/deploy.go:36-63`）で、対応する `t.CIDRs` の部分集合であること・互いに非重複であること・`/0` や `::ffff:0:0/96` を含まないことを fail-closed 検証し、`wgDev` は非空・15 バイト以内・`nbr-` 非接頭辞・`wgDev != uplink` を検証する。
  1. **`guard_forward`（`core/netpol/nft.go:457-483`、priority `-10`）**：
     - 未知 `nbr-*` 遮断と [[0116]] の無条件ループバック遮断（`127.0.0.0/8`・`::1`）は維持する。
     - **ピアノードのアンダーレイ IP 宛てテナント発通信の遮断（`nat_postrouting` の egress SNAT より前で評価、[[0116]] クロスノード隔離）**：
       ```nft
       iifname "nbr-*" ip daddr @cluster_node_underlay_v4 drop
       iifname "nbr-*" ip6 daddr @cluster_node_underlay_v6 drop
       ```
       - `@cluster_node_underlay_v4`・`@cluster_node_underlay_v6` は、ピアノード（`remoteNode != selfNode`）について `/sys/node-inventory/*`（[[0112]] の読取専用許可下で監視する `underlay.{v4, v6}`；`address`・`livenessAddress` は決して使わない）と、更新・失効過渡期の隙間を無くすため **必須で** 和集合をとる `/sys/subnet-leases/*` 上の `state ∈ {.active, .reclaiming}` リモート `underlay.{v4, v6}` から組み立てるアンダーレイ IP 集合とする。要素が 0 件のアドレス族は**規則を出力省略する**（または要素なしの名前付き `set` を宣言し、構文エラーとなるインライン匿名 `{ }` は決して出力しない；`core/netpol/nft.go:473,501` と同規約）。
       - なお WireGuard の外側 UDP パケットはホスト自身の `output` フックから送出されるため、`iifname "nbr-*"` に一致せず本規則に阻害されない。本規則はテナントコンテナが egress SNAT 経由で送信元 IP を自ノードのアップリンク IP へ書き換えて他ノードの非ループバック `hostPort`（[[0116]]）へ到達する迂回経路を塞ぐ（同一ノード・同一テナントのヘアピン通信は `nat_prerouting` で `daddr` が `<unitIP>` へ書き換わってから `guard_forward` に入るため阻害されない）。
     - **ローカル入口の送信元束縛を `localSubnets[T]` へ狭める**：`iifname "nbr-<T>" <ip> saddr != <localSubnets[T]> drop`（当該族の自ノードリースが無い場合は `iifname "nbr-<T>" meta nfproto <proto> drop`）。これによりローカルコンテナが同テナントの他ノードサブネットを詐称できない。
     - **リモートリース送信元の `<wgDev>` インターフェース限定ガード（`ether saddr` MAC 束縛を完全置換）**：
       - `remoteSubnets[T]` が非空のとき、次を出力する：
         ```nft
         iifname != "<wgDev>" <ip> saddr <remoteSubnets[T]> drop
         iifname "<wgDev>" <ip> saddr <remoteSubnets[T]> fib saddr . iif oif missing drop
         iifname != "nbr-<T>" <ip> saddr <t.CIDRs> <ip> saddr != <remoteSubnets[T]> drop
         ```
       - `remoteSubnets[T]` が空のときは既存どおり `iifname != "nbr-<T>" <ip> saddr <t.CIDRs> drop` を出力する。
       - これにより、(a) **リモートリース送信元を名乗るパケットが `<wgDev>` 以外の任意のインターフェース（`<uplink>`・`nbr-*` その他）から着信した場合は無条件 `drop`**（共有 L2 上での MAC 偽装生パケット注入を完全遮断）、(b) `<wgDev>` から着信したパケットは事前にカーネル WireGuard の暗号鍵ルーティングが「正当なピア公開鍵かつ当該ピアの `AllowedIPs` に含まれる送信元」であることを検証済みであり、さらに `fib saddr . iif oif missing drop` が削除過渡期の多層防御として働く、(c) 自ノードの `localSubnets[T]` や未割当・`.reclaiming` スロットを名乗るパケットは `<wgDev>` 経由であっても第 3 規則で必ず `drop` される。
     - **出口束縛（`oifname`）とトランジット転送禁止**：
       - `oifname != "nbr-<T>" <ip> daddr <localSubnets[T]> drop`（`localSubnets[T]` 非空時）
       - `remoteSubnets[T]` が非空なら `oifname != "<wgDev>" <ip> daddr <remoteSubnets[T]> drop` および `oifname != "nbr-<T>" <ip> daddr <t.CIDRs> <ip> daddr != <remoteSubnets[T]> drop`（空なら既存の `oifname != "nbr-<T>" <ip> daddr <t.CIDRs> drop`）。
       - ノードはフルメッシュの端点であり他ノードの中継・出口ルータにならないため、`iifname "<wgDev>" oifname "<wgDev>" drop`、`iifname "<uplink>" oifname "<wgDev>" drop`、`iifname "<wgDev>" oifname "<uplink>" drop`、`iifname "<uplink>" oifname "<uplink>" drop` を置く。
  2. **`guard_input`（`core/netpol/nft.go:485-531`、priority `0`）**：
     - 未知 `nbr-*` 遮断、近隣探索、[[0115]] の自テナントゲートウェイ宛て UDP/TCP 53 例外、echo-request の `nbr-<T>` 限定は維持しつつ、`nbr-<T>` のローカル送信元束縛を `t.CIDRs` から **`localSubnets[T]`** へ狭める。
     - なお [[0115]] のテナント別 DNS は、当該テナントのコンパイル済みネットワークポリシー（`core/netpol`）が外部 egress を許可しているときに限りゾーン外照会を上流へ転送し、外部 egress 未許可テナントのゾーン外照会には `REFUSED` を返す（テナント別 QPS・同時実行数制限は常に適用）。したがって `guard_input` の UDP/TCP 53 例外が外部 egress 未許可テナントの迂回経路になることはない。
     - `saddr ∈ localSubnets[T]` を名乗る非 `nbr-<T>`・非 `lo` 入力、および未割当／`.reclaiming` スロットを名乗る入力は無条件 `drop` とする。
     - `saddr ∈ remoteSubnets[T]` の入力は、**`iifname != "<wgDev>" <ip> saddr <remoteSubnets[T]> drop`**（`<wgDev>` 以外のインターフェースからのリモートリース送信元を無条件遮断）および `iifname "<wgDev>" <ip> saddr <remoteSubnets[T]> fib saddr . iif oif missing drop` を通過し、かつ `ct state { established, related }` に一致する応答パケットのみ通過させる。末尾に **`iifname "<wgDev>" drop`** を置き、リモートノードのユニットから自ホストのプロセス（`lk-gate`・ログ API・死活リスナ等）への新規着信をすべて `drop` する（なお WireGuard 外側 UDP パケットは外側送信元 IP がピアのアンダーレイ IP でありテナント CIDR 外のため、`<uplink>` からの着信が阻害されることはない）。
  3. **`table bridge nayutar`（`writeBridgeForward`、`core/netpol/nft.go:389-427`）**：
     - `intraTenant == .deny` テナントについて、`bridge forward` を通過するのは同一ブリッジ `nbr-<T>` 内のローカルコンテナ間 L2 フレームのみである（ホスト L3 ルーティングへ向かうフレームは `bridge input` を通る）。したがって `meta ibrname "nbr-<T>"` の `saddr`・`daddr` 束縛を `t.CIDRs` から **`localSubnets[T]`** へ狭める。
  4. **IPv4 `rp_filter` sysctl や `ether saddr` ではなく WireGuard 暗号鍵ルーティング＋`<wgDev>` ガードを中核とする理由**：
     - Linux の `rp_filter`（`docs.kernel.org` `ip-sysctl`：`0`=無効、`1`=RFC 3704 厳格、`2`=緩やか、`max(all, interface)` で適用）は IPv4 専用であり IPv6 に同等の sysctl が無く、共有 L2 上の隣接ノード詐称を区別できない。また L2 `ether saddr` 束縛は MAC 偽装で破られる（決定 7(c) 3.(ii) および代替案 2 の最小カーネル再現手順）。WireGuard の `AllowedIPs` による暗号的な送信元リース検証と、`table inet nayutar` の `iifname != "<wgDev>"` ガード（＋`fib` RPF）の二段構成により、IPv4・IPv6 双方で偽装不可能な送信元検証が成立する。

#### 5.2 保護対象 Lean ファイルへの影響とユーザー適用セットの完全宣言（`Netpol.lean`・`Keyspace.lean`・`SubnetIpam.lean`）

- **保護対象 `spec/Nayutar/Netpol.lean`・`spec/Nayutar/Statements/Netpol.lean` への追記（既存定義・既存 10 定理は完全不変、ユーザー適用）**：
  - `spec/Nayutar/Netpol.lean` の既存定義（`Prefix`・`Rule`・`TenantPolicy`・`PolicyBundle`・`CompiledPolicy`・`Packet`・`compile`・`evaluate`・`NftRule`・`NftChain`・`NftTable`・`compileNft`・`evalNft`）および `spec/Nayutar/Statements/Netpol.lean`（`:7-85`）の既存保護対象 **10 定理**（`invalid_conn_dropped`・`established_related_accepted`・`compile_tenants_cidrs_disjoint`・`default_deny_cross_tenant_when_no_rules`・`intra_tenant_allow_mode_accepts`・`cross_tenant_requires_mutual_allow`・`external_transit_always_dropped`・`chain_names_disjoint`・`compiled_nft_matches_evaluate`・`compile_order_independent`）は**一切変更しない**（`guard_forward`・`guard_input`・`table bridge nayutar`・`nat_postrouting` は引き続き `RenderNft` 層に属しモデル外）。
  - 決定 5.1 の分割強制が `evaluate` と厳密に等価であることを機械検証するため、`spec/Nayutar/Netpol.lean` は既に `Statements/Netpol.lean` の推移的閉包（`.claude/settings.json:34` の `"Edit(spec/Nayutar/Netpol.lean)"`）としてユーザー所有保護ファイルであるため、以下の**追記のみ**を対応 Go/DRT 実装より前に**ユーザーがリポジトリ外パッチから適用**する（エージェントは一切編集しない）：
    1. **`spec/Nayutar/Netpol.lean`（末尾追記のみ、既存定義不変）**：`TenantCIDRs`・`TenantDirectory`・`directoryOf`・`compilePartial`・`evalSourceEgress`・`evalDestIngress`・`combineSplitVerdict`・`evalSplitWgOut`・`evalSplitWgIn` を追加する。
    2. **`spec/Nayutar/Statements/Netpol.lean`（既存 10 定理不変のまま 11 番目・12 番目の 2 定理を末尾追記）**：
       - **11 番目：`Nayutar.Netpol.split_enforcement_matches_evaluate`**（双方テナント所属の前提を維持）。主張：`compile bundle = .ok cp`、`srcT ∈ cp.tenants`、`dstT ∈ cp.tenants`、`tenantContains srcT pkt.family pkt.srcAddr = true`、`tenantContains dstT pkt.family pkt.dstAddr = true` の下で `dir := directoryOf cp` とするとき、`combineSplitVerdict (evalSourceEgress dir srcT pkt) (evalDestIngress dir dstT pkt) = evaluate cp pkt` かつ `combineSplitVerdict (evalSplitWgOut (compilePartial { tenants := [srcT] } dir) pkt) (evalSplitWgIn (compilePartial { tenants := [dstT] } dir) pkt) = evaluate cp pkt`。
       - **12 番目：`Nayutar.Netpol.split_enforcement_drops_untenanted_across_wg`**（非テナント端点を持つフローが `<wgDev>` を跨いで決して受理されないこと）。主張：`compile bundle = .ok cp`、`dir := directoryOf cp`、`srcLocal ⊆ cp.tenants`、`dstLocal ⊆ cp.tenants`、`compilePartial { tenants := srcLocal } dir = .ok cpSrc`、`compilePartial { tenants := dstLocal } dir = .ok cpDst`、`pkt.connState = .new`、かつ `findTenant cp pkt.family pkt.srcAddr = none ∨ findTenant cp pkt.family pkt.dstAddr = none` の下で、`combineSplitVerdict (evalSplitWgOut cpSrc pkt) (evalSplitWgIn cpDst pkt) = .drop`（`.invalid` も `.drop` であり、新規接続が遮断されるため conntrack の `.established`/`.related` 状態も成立しない）。
    3. **`spec/comparator.json`**：`theorem_names` 配列へ **`"Nayutar.Netpol.split_enforcement_matches_evaluate"`** および **`"Nayutar.Netpol.split_enforcement_drops_untenanted_across_wg"`** の 2 件を追加する（既存 10 エントリは不変）。
- **保護対象 `spec/Nayutar/Keyspace.lean` の変更（[[0109]] を通じてユーザー適用）**：
  - `spec/Nayutar/Keyspace.lean` は `Envelope.lean`（および `Envelope.lean` を import する `OrderedSet.lean`・`Ownership.lean`・`Patch.lean`）・`Refs.lean`・`K8sMap.lean` から推移的に import される保護モデルファイルであり（[[0042]]）、その保護閉包は **6 ファイル・計 58 定理**である：
    - `spec/Nayutar/Statements/Envelope.lean`（10 定理）
    - `spec/Nayutar/Statements/Refs.lean`（8 定理）
    - `spec/Nayutar/Statements/K8sMap.lean`（5 定理）
    - `spec/Nayutar/Statements/OrderedSet.lean`（9 定理）
    - `spec/Nayutar/Statements/Ownership.lean`（16 定理）
    - `spec/Nayutar/Statements/Patch.lean`（10 定理）
  - 本 ADR の 3 ファミリー（`/sys/tenant-networks/<tenant>`・`/sys/subnet-leases/<node>/<tenant>`・`/sys/cidr-quarantine/<family>/<prefix-key>`）の `Keyspace.lean` 変更は **[[0109]] を通じて集約適用**する：
    - `inductive Family`（`spec/Nayutar/Keyspace.lean:3-13`）：`tenantNetwork`・`subnetLease`・`cidrQuarantine` を追加。
    - `relBody`（`spec/Nayutar/Keyspace.lean:116-145`）：`.tenantNetwork`・`.subnetLease`・`.cidrQuarantine` はクラスタ共通キーとして `none` を返す。
    - `encode`（`spec/Nayutar/Keyspace.lean:151-181`）：`.tenantNetwork` を `"/sys/tenant-networks/{k.tenant}"`（`isLabel k.tenant`、未使用欄空）、`.subnetLease` を `"/sys/subnet-leases/{k.node}/{k.tenant}"`（`isSubdomain k.node && isLabel k.tenant`、未使用欄空）、`.cidrQuarantine` を `"/sys/cidr-quarantine/{k.cidrFamily}/{k.prefixKey}"`（決定 1.3 の正準 `<family>`・`<prefix-key>` 検証、未使用欄空）へ符号化する。
    - `parse`（`spec/Nayutar/Keyspace.lean:246-308`）：`["", "sys", "tenant-networks", tenant]`・`["", "sys", "subnet-leases", node, tenant]`・`["", "sys", "cidr-quarantine", family, prefixKey]` の解析を追加。
  - 上記 58 定理の主張テキスト自体は `.object`・`ref/`・所有権・Patch 等のモデルを扱うため変更不要である。
- **新規保護モデル・定理主張のユーザー適用フルセット（[[0042]]・`core/theoremguard.go:578-583, 724-760`）**：
  - 決定 7(a) の新規保護定理主張と新設モデル `spec/Nayutar/SubnetIpam.lean` を導入する際は、対応する Go/DRT 実装より前に**ユーザーがリポジトリ外パッチから以下の全ファイルを一括適用する**（エージェントは保護ファイル・設定を一切編集しない）：
    1. **`spec/Nayutar/SubnetIpam.lean`**：純粋割当・回収・隔離核の Lean 4 モデル本体（`Statements/SubnetIpam.lean` の推移的 import 閉包に入るため、配置後はユーザー所有保護モデルとなる）。
    2. **`spec/Nayutar/Statements/SubnetIpam.lean`**：決定 7(a) の新規保護定理主張 5 件。
    3. **`spec/Nayutar/Statements.lean`**：`import Nayutar.Statements.SubnetIpam` の 1 行を追加。
    4. **`spec/comparator.json`**：`theorem_names` 配列へ 5 定理の完全修飾名（`Nayutar.SubnetIpam.leases_disjoint`・`Nayutar.SubnetIpam.lease_subset_of_tenant_cidr`・`Nayutar.SubnetIpam.reclaim_requires_node_absent_and_no_units`・`Nayutar.SubnetIpam.epoch_strictly_monotone`・`Nayutar.SubnetIpam.allocate_deterministic_lowest_slot`）を追加。
    5. **`.claude/settings.json`**：`core/theoremguard.go:578-583`（`checkProtectedModelsSynced`）および `core/theoremguard.go:724-760`（`CheckClaudeSettingsProtectionBytes`）は、`Statements/` の推移的 import 閉包に属するすべてのモデルファイルが `.claude/settings.json` の `permissions.deny` 配列内の `Edit(...)` ルールで網羅されることを機械強制する（[[0042]]）。したがって `permissions.deny` へ次の厳密なルール文字列を追加する：
       - **`"Edit(spec/Nayutar/SubnetIpam.lean)"`**
       - （実装時に `spec/Nayutar/SubnetIpam.lean` が別の新設モデルファイルを補助的に import する場合は、その各ファイルについても同一形式で `"Edit(spec/Nayutar/<NewModel>.lean)"` を `permissions.deny` へ追加する。既存の `spec/Nayutar/Keyspace.lean`・`spec/Nayutar/Netpol.lean` は既に `.claude/settings.json:32,34` に `"Edit(spec/Nayutar/Keyspace.lean)"`・`"Edit(spec/Nayutar/Netpol.lean)"` を持ち、`.github/CODEOWNERS:4` の `/spec/ @Kaikei-e` および `scripts/agent-harness/guard_protected_paths.py` の動的閉包検査は新設ファイルを自動網羅する。）

### 6. 共有 `nat_postrouting` による外部 egress SNAT・IPv6・CNI `ipMasq`・MTU 算術

1. **[[0116]] と共有する `chain nat_postrouting`（`table inet nayutar`）**：
   - Linux 5.2 以降の `inet` 族 NAT を用い、`table inet nayutar` 内に単一の `chain nat_postrouting { type nat hook postrouting priority srcnat; policy accept; }` を置き（`wiki.nftables.org`）、[[0116]] のホストポート用 SNAT と本 ADR の外部 egress SNAT を**同一の原子的 `nft -f -` バッチ**で生成する。
   - NAT 規則は conntrack フローの初回パケットのみ評価され、後続パケットと戻り通信は conntrack の NAT 束縛が自動変換する（`wiki.nftables.org`）。
   - **チェイン内の厳格な規則順序（単一の `ct status dnat return` 形式へ統一）**：
     1. **[[0116]] のホストポート用 SNAT 規則群**：`127.0.0.0/8` ローカル DNAT 向け `masquerade` および同一テナントヘアピン向け `masquerade`（いずれも `ct status dnat` 条件付き、一致時は終端評価）。
     2. **単一の DNAT 除外ガード（[[0116]] と統一）**：egress SNAT 規則群の先頭に **`ct status dnat return`** をちょうど 1 行だけ置く。個別の egress SNAT 規則には `ct status != dnat` 等の条件を重複記述せず、[[0116]]・本 ADR の双方で単一の `ct status dnat return` 形式に統一することで、ホストポート DNAT フローが外部 egress SNAT に誤捕捉される二重 NAT を構造的に防ぐ。
     3. **外部宛て IPv4 egress SNAT**：全アクティブテナントの IPv4 クラスタ CIDR 和集合を `<all-tenant-v4>` として、自ノードに IPv4 リース `localV4[T]` を持つテナントごとに次を出力する（既定は `masquerade`、[[0114]] が所有する `node.lkal` の `network.snatAddressV4` 指定時は `snat ip to <snatAddressV4>`）：
        ```nft
        ip saddr <localV4[T]> ip daddr != <all-tenant-v4> oifname != "nbr-*" oifname != "<wgDev>" masquerade
        ```
        - **ノード間テナント通信は絶対に SNAT しない**：同一テナント・異テナントを問わず、他ノード上のユニット宛てパケットは `ip daddr` が `<all-tenant-v4>` に含まれかつ出口が `<wgDev>` であるため上記規則に一致せず、元のユニット送信元 IP を保ったまま WireGuard 経由で他ノードへ届く。これにより着信側ノードの WireGuard `AllowedIPs`・`guard_forward`・`forward` が正確な送信元テナントとリースを識別できる。
        - なお外部宛て通信自体が許可されるか否かは、直前の `chain forward`（`policy drop`）のテナント `egress` 許可ルール（[[0033]]）が先に判定するため、外部 egress 未許可のテナントは `nat_postrouting` に到達しない（同様に [[0115]] のテナント別 DNS のゾーン外上流転送も、外部 egress を許可するネットワークポリシーに従い未許可テナントには `REFUSED` を返す）。
     4. **IPv6 egress（既定で NAT66 無効、`nat66 = true` のみオプトイン）**：
        - `/sys/tenant-networks/<tenant>` の `nat66` は既定 `false` とし、IPv6 に対する SNAT / masquerade 規則を出力しない（RFC 4864 に従い、セキュリティは `forward` のステートフルフィルタで担保しエンドツーエンド到達性を保つ。RFC 6296 NPTv6 も導入しない）。
        - ULA（RFC 4193 `fc00::/7`）等の非グローバル IPv6 テナント CIDR から外部 IPv6 網へ出る必要があり、テナント設定で `nat66 = true` を明示したテナントに限り、`<all-tenant-v6>` を除外して次を出力する（[[0114]] の `network.snatAddressV6` 指定時は `snat ip6 to <snatAddressV6>`）：
          ```nft
          ip6 saddr <localV6[T]> ip6 daddr != <all-tenant-v6> oifname != "nbr-*" oifname != "<wgDev>" masquerade
          ```
2. **CNI `bridge` の `ipMasq` は常に `false` を維持する**：
   - `core/node/cni/cni.go:100,247`（`BridgeConfig.IPMasq` → `"ipMasq": cfg.IPMasq`、CNI `bridge` プラグイン既定値 `false`、`github.com/containernetworking/plugins`）は常に `false` とする。
   - `ipMasq: true` にすると CNI プラグインが `table inet nayutar` の外に管理外 NAT 規則を差し込み、ノード間テナント通信まで送信元書き換えして WireGuard `AllowedIPs` およびポリシー評価を破壊し、原子的撤去や [[0116]] DNAT とも競合するためである。
3. **MTU 算術（IPv6 外側最悪値 `underlayMTU - 80`）**：
   - WireGuard は内側 IP パケットを直接 UDP と外側 IP ヘッダで包む（内側イーサネットヘッダなし）。固定オーバーヘッドの内訳は次のとおりである：
     - **WireGuard トランスポートデータヘッダ＋認証タグ：32 バイト**（メッセージ種別・予約 4B ＋ 受信者インデックス 4B ＋ ナンス 8B ＋ Poly1305 AEAD タグ 16B）
     - **UDP ヘッダ：8 バイト**
     - **外側 IP ヘッダ**：IPv4（オプションなし）**20 バイト**、IPv6（基本ヘッダ）**40 バイト**
     - **合計オーバーヘッド**：IPv4 外側時 `20 + 8 + 32 = 60` バイト、**IPv6 外側時（最悪値）`40 + 8 + 32 = 80` バイト**。
   - ピアごとの外側アドレス族差による PMTUD 破綻や IPv6 外側での断片化を防ぐため、**テナント側 MTU は一律で `tenantMTU = underlayMTU - 80`** とし、WireGuard デバイス `<wgDev>`、全テナントブリッジ `nbr-<T>`、およびコンテナ `veth`（`BridgeConfig.MTU`、`core/node/cni/cni.go:101,250-252`）のすべてへ同一の `tenantMTU` を適用する（標準 Ethernet `underlayMTU = 1500` のとき **`1420` バイト**、ジャンボフレーム `9000` のとき `8920` バイト）。
   - `underlayMTU` は [[0114]] の `network.mtu` 指定時はその値、省略時は `network.uplink` のカーネル MTU を自動取得する。
   - **下限 fail-closed 検証**：IPv6 を持つテナントが存在する（または IPv6 テナントを許容する）構成では、RFC 8200 §5 の IPv6 最小リンク MTU **1280 オクテット** を満たすため `tenantMTU >= 1280`（すなわち **`underlayMTU >= 1360`**）を必須とし、未満は起動時・適用時に fail-closed 拒否する。IPv4 専用構成でも `tenantMTU >= 576`（`underlayMTU >= 656`）未満を fail-closed 拒否する。

### 7. オラクルと検証計画

[[0001]] 前提 6 に従い、機械判定可能な 3 層のオラクルで正しさを保証する。

1. **(a) 純粋割当核＋Lean 4 モデル＋DRT（`core/subnetipam`・`spec/Nayutar/SubnetIpam.lean`・`nayutar-drt subnetipam` および `nayutar-drt netpol` 分割強制拡張）**：
   - Go の純粋核 `core/subnetipam` と同一の意味論を `spec/Nayutar/SubnetIpam.lean` に記述し、`nayutar-drt subnetipam` でテナント登録・`.active`/`.terminating` 遷移・2 段階 CIDR 縮小（`shrinkTo`）・`/sys/cidr-quarantine/<family>/<prefix-key>` 隔離台帳・ノード参加・失効墓石（`revoked = true`）・割当・`underlay {v4, v6}` 更新（および `wgPublicKey` 検証）・`UnderlayInvalid`・`.reclaiming` 遷移・回収フェンス（全非失効ノード `M` の `appliedRev >= R_revoke` または `/sys/node-inventory/<M>` 公開値に基づく `M.peerStaleTimeoutMs + driftMargin` 超過）・最低隔離期間満了後の削除・異常入力のランダム列を 1 対 1 照合する。
   - 併せて `nayutar-drt netpol` へ **`CompileWithDirectory` と分割強制（`evalSplitWgOut` / `evalSplitWgIn`）の DRT ケース**を追加し、ローカルテナントのみを含む部分 `PolicyBundle` と `/sys/tenants`・`/sys/tenant-networks` 由来の `TenantDirectory` に対するコンパイル受理／`ErrUnknownPeerTenant` 拒否、双方テナント所属フローでの送信側 egress と着信側 ingress の合成判定が全テナント `Evaluate`（同一テナント `.allow`/`.deny`、異テナント相互許可・片側許可・無規則）と 1 対 1 一致すること、ならびに少なくとも一方の端点が非テナントである `.new` フローが `<wgDev>` 越境の分割強制で常に `.drop` となることを Go・Lean 間で照合する。
   - 以下の 5 定理（`SubnetIpam.lean`）および 2 定理（`Statements/Netpol.lean` への追記 `Nayutar.Netpol.split_enforcement_matches_evaluate`・`Nayutar.Netpol.split_enforcement_drops_untenanted_across_wg`、既存 10 定理不変）を新規保護定理として設計し、決定 5.2 に列挙したユーザー適用フルセット（`spec/Nayutar/Netpol.lean` 追記・`spec/Nayutar/Statements/Netpol.lean` 追記・`spec/Nayutar/SubnetIpam.lean`・`spec/Nayutar/Statements/SubnetIpam.lean`・`spec/Nayutar/Statements.lean`・`spec/comparator.json`・`.claude/settings.json` の `"Edit(spec/Nayutar/SubnetIpam.lean)"`）のリポジトリ外パッチを実装時にユーザーへ提示する：
     - `leases_disjoint`：全テナント・全ノードの任意 2 リース間でサブネットが非重複であること（全ピアの WireGuard `AllowedIPs` 非重複の根拠）。
     - `lease_subset_of_tenant_cidr`：すべてのリースサブネットが自テナント CIDR に包含され、`nodeMaskV4` / `nodeMaskV6` 長を持つこと（`shrinkTo` 設定後の新規割当は `shrinkTo` 内に限られること）。
     - `reclaim_requires_node_absent_and_no_units`：`.reclaiming` 遷移は `/sys/nodes/<node>` 不在（または `/sys/node-identities/<node>` が `revoked = true`）かつ配置ユニット 0 件のときにのみ受理され（`cordon`・`NotReady`・`evictable` 単独では常に拒否）、削除および別ノードへの移動はさらに最低隔離期間（`subnetReclaimQuarantineMs`）の満了および全非失効ノード `M` に対する回収フェンス（`appliedRev >= R_revoke` または `/sys/node-inventory/<M>` 公開の `M.peerStaleTimeoutMs + driftMargin` 以上の連続到達不能）の成立を要すること（対象ノード `N` 自身の `releaseAck` 経路なし）。
     - `epoch_strictly_monotone`：リースの更新・再発行ごとに `epoch` が狭義単調増加すること。
     - `allocate_deterministic_lowest_slot`：割当結果が入力順序に依存せず、同一テナント CIDR 内の最小の非重複整列スロットを選ぶこと。
2. **(b) `clustersim` チャーン試験（`core/sim/clustersim`）**：
   - 複数ノード・複数テナント上で、ノード参加・退役、ノード失効墓石（[[0111]]：失効済み主体は再登録・`/sys/node-inventory` 書込・SVID 更新不可であり、全ピア `lk-node` が即座に WireGuard ピア一覧と経路から排除して `/sys/node-health/<M>.network.appliedRev` を更新することを確認）、**分断ノード `M` に対する回収フェンス試験（Watch 停止中の `M` が `R_revoke` を未確認の間は `max(subnetReclaimQuarantineMs, M.peerStaleTimeoutMs + driftMargin)` 満了まで `S` の回収・再リースがブロックされること［ノードごとに異なる `/sys/node-inventory/<M>.underlay.peerStaleTimeoutMs` が使われ、`M.peerStaleTimeoutMs + driftMargin > subnetReclaimQuarantineMs` の場合も早期回収しないことを含む］、`M` は自身の `M.peerStaleTimeoutMs` 超過で全リモートピア・`<wgDev>` 経路を自己撤去し、`S` が `K` へ再リースされた後に失効済み `N` が `M` へ送る `S` 詐称パケットが一切受理されず、`M` 復帰後は全件再同期により `K` のみが登録されること）**、WireGuard 鍵ローテーション（`private.key.next` 保存→`PUT /sys/node-inventory/<N>` コミット後昇格・`PUT` 前後でのクラッシュ再起動整合回復・全ピア再構成収束）、短時間制御面分断（`< M.peerStaleTimeoutMs` の間は既存ユニット・WireGuard ピア・経路・規則を保持することを確認、[[0114]]）、`cordon`（[[0092]]）、`NotReady`＋`evictable`（[[0024]]）、`lk-reconciler` リーダ切替と旧リーダの `staleTerm` 拒否（[[0110]]）、ユニット退避、`GET /sys/nodes/{node}/units?watch=true` 経由の配置監視とノード削除／失効後の 2 段階回収（`.reclaiming` 遷移および最低隔離期間＋回収フェンス成立後の削除；対象ノード `N` の `releaseAck` なし）、2 段階 CIDR 縮小（`shrinkTo`→ドレイン→CAS 確定）、テナント終了ドレインによる `/sys/subnet-leases/*/<tenant>`・`/sys/tenant-networks/<tenant>` 解放（[[0109]]）・`/sys/cidr-quarantine/<family>/<prefix-key>` への原子書込・ドレイン中の陳腐化した `controller:subnet-ipam` 割当／`underlay` 更新の `ModRev("/sys/tenants/<tenant>") == activeRev` フェンス拒否を一貫して駆動する。
   - **全イベントステップ**で「全アクティブ／`.reclaiming` リースおよび稼働中ノードブリッジ間のサブネット重複 0 件」「全ピアの WireGuard `AllowedIPs` 重複 0 件」「失効済みノードのピア残留 0 件（回収完了時点で全残存ピアまたは自己フェンス済み）」「分断ノードへの回収後サブネット詐称到達 0 件」「前提未達時の回収 0 件」「隔離期間中の CIDR 再割当 0 件」および同一シードでの `TraceHash` 完全一致を検証する（`t.Skip` 禁止）。
3. **(c) 実カーネル 3 ノード Linux 結合試験（`//go:build linux && nftables`）**：
   - **前提条件**：すべての試験 `netns` で `net.bridge.bridge-nf-call-iptables=0` および `net.bridge.bridge-nf-call-ip6tables=0` を設定する（`core/netpol.Enforcer` の必須要件）。ホストカーネルの `wireguard`・`nftables` 欠落時は fail-closed 失敗とし `t.Skip` を禁止する。
   - 共有 L2 アンダーレイブリッジ上の 3 つの模擬ノード `netns`（`node1`・`node2`・`node3`）と外部ピア `netns`、各ノードの WireGuard デバイス（`nayutar-wg0`、MTU = `underlayMTU - 80 = 1420`、`wgctrl` 構成）、2 テナント（`alpha`［デュアルスタック含む］・`beta`）のブリッジ（`nbr-<alpha>`・`nbr-<beta>`、MTU = `1420`）、実 `ip route`（`proto 120`・`blackhole`・`dev nayutar-wg0`）、実 `nft -f -` により次を実測検証する（規則削除変異で陰性試験が落ちることも確認）：
     1. **自ノードリース送信元の通過（own-lease source passes）・SNAT なし・デュアルスタック・MTU 1420**：`node1` の `alpha` ユニット（`node1` の自リース）から `node2` の `alpha` ユニットへ WireGuard メッシュ経由で IPv4・IPv6 双方で到達でき、`node2` 側で観測される送信元 IP が `node1` ユニットの元 IP と完全一致すること、および MTU `1420` バイト（DF ビット付き）のパケットが断片化なしで通ること。
     2. **ノード制限下での分割強制（異テナント既定拒否および同一テナント `.allow`/`.deny`）**：`node1` には `alpha` の `networkpolicy` のみ（`beta` 不在）、`node2` には `beta` の `networkpolicy` のみ（`alpha` 不在）、双方に `/sys/tenants`・`/sys/tenant-networks` 由来の `TenantDirectory` を与えて `CompileWithDirectory`＋`forward_dispatch`（`forward_wg_out`・`forward_wg_in`）を適用する。(i) `alpha` egress 許可・`beta` ingress 拒否のとき `node2` の `forward_wg_in`（`tenant_beta_in`）でドロップ、(ii) `alpha` egress 拒否・`beta` ingress 許可のとき `node1` の `forward_wg_out`（`tenant_alpha`）でドロップ、(iii) 双方許可のときのみ `<wgDev>` 経由で通過、(iv) 同一テナント `alpha` のノード間通信は `intraTenant = .allow` かつ規則空のとき通過（`forward_wg_out` の `tenant_alpha` および `forward_wg_in` の同一テナント許可規則）、`intraTenant = .deny` かつ規則空のときドロップされること。
     3. **4 種の詐称・未認可送信元の遮断（陰性試験および変異対照）**：
        - (i) **ローカルユニットによる他ノードリース詐称**：`node1` の `alpha` ユニットが `node2` の `alpha` サブネット IP を詐称しても `node1` の `guard_forward` で遮断。
        - (ii) **MAC 偽装によるアンダーレイ生パケット注入の遮断（MAC-forging spoof is dropped）および実装義務**：共有 L2 アンダーレイ上の侵害ノード `node3` が `node2` の MAC アドレスを偽装して `node2` のリースサブネット内 IP を送信元とする生パケットを `node1` へ送出しても、`node1` の `guard_forward`（および `guard_input`）の `iifname != "nayutar-wg0" <ip> saddr <remoteSubnets[alpha]> drop` により確実にドロップされ、`node1` の `alpha` ユニット受信カウンタが `0` であることを検証する。さらに同ガード規則を外した変異試験で詐称パケットが到達する（陰性対照が落ちる）ことを確認する。棄却した旧 L2 `ether saddr` 束縛案が突破される根拠となった最小実カーネル再現手順（外部ファイル非依存）は次のとおりであり、**本 ADR の実装時にこの再現ケースをコミット済みの `//go:build linux && nftables` カーネルオラクル試験としてリポジトリへ組み込むことを実装義務とする**：
          ```sh
          # 前提: 4 netns (sw, node2, node3, unit) + ホスト (node1), bridge-nf-call-ip{,6}tables=0, ip_forward=1
          # 共有 L2 (sw/br0) へ node1(up0=192.168.50.1/24), node2(eth0=192.168.50.2/24, MAC=M2), node3(eth0=192.168.50.3/24, MAC=M3) を接続
          # node1 に nbr-a(10.20.1.1/24) と unit(vu=10.20.1.2/24, default via 10.20.1.1) を接続し、
          #   ip route add blackhole 10.20.0.0/16 proto 120
          #   ip route add 10.20.2.0/24 via 192.168.50.2 dev up0 proto 120
          # node2 に lo=10.20.2.5/32 (正当リース)、node3 に lo=10.20.2.66/32 (詐称元) と各 via 192.168.50.1 経路を設定
          # unit 側に saddr 10.20.2.5 ("legit") / 10.20.2.66 ("spoof") の ICMP echo-request カウンタを設置
          # 旧案の guard_forward:
          #   iifname "up0" ip saddr 10.20.2.0/24 ether saddr != $M2 counter drop
          #   iifname "up0" ip saddr 10.20.2.0/24 fib saddr . iif oif missing counter drop
          # 1) 元 MAC M3 のまま送出 -> ether saddr 規則で drop (unit spoof=0):
          ip netns exec node3 ping -c2 -W1 -I 10.20.2.66 10.20.1.2
          # 2) node3 が node2 の MAC へ偽装して再送 -> ether saddr・fib の双方を突破 (旧案では unit spoof=2;
          #    本 ADR の iifname != "nayutar-wg0" ガード下では unit spoof=0、ガード削除変異でのみ到達):
          ip -n node3 link set eth0 address "$M2"
          ip netns exec node3 ping -c2 -W1 -I 10.20.2.66 10.20.1.2
          # 3) 副次的検証 (node2 NIC 交換): MAC 変更 + 近隣キャッシュ消去で旧規則下の正当通信が断絶:
          ip -n node2 link set eth0 address 02:00:00:00:02:99
          ip neigh flush dev up0
          ip netns exec node2 ping -c1 -W1 -I 10.20.2.5 10.20.1.2
          ```
        - (iii) **正当な WireGuard ピアによる他ノードリース送信元詐称の `AllowedIPs` 遮断（foreign lease source from a valid peer is dropped by AllowedIPs）**：`node1` に正規登録された有効な公開鍵を持つ `node3` が、自身と `node1` 間の正当な WireGuard セッション経由で `node2` のリースサブネット内 IP を内側送信元として送出しても、`node1` の WireGuard 暗号鍵ルーティング（`node3` の `AllowedIPs` に `node2` のサブネットが含まれない）が復号直後にドロップし、`node1` のユニット受信カウンタが `0` であること（同時に `node3` 自身のリース送信元は通過することを確認）。
        - (iv) **未知の公開鍵を持つピアの拒否（unknown key is rejected）**：`node1` のピア一覧に未登録の公開鍵ペアを持つ送信元が `node1` の WireGuard `listenPort` へハンドシェイク開始とパケットを送出しても、WireGuard が無応答で拒否しハンドシェイク不成立・ユニット受信カウンタ `0` であること。
        - (v) **未割当・`.reclaiming` 送信元および `blackhole` 経路**：未割当／`.reclaiming` スロットを名乗る送信元は `<wgDev>`・`<uplink>` いずれでも遮断され、未割当テナント IP 宛てパケットは `blackhole` 経路で落ち外部へ漏れないこと。
     4. **ノード失効時の即時ピア排除・分断ノードの回収後自己フェンス・鍵ローテーション**：
        - `node2` 失効後、`node1` から `node2` 向け `proto 120` の `dev nayutar-wg0` 経路と WireGuard ピア（`node2` の公開鍵）が即座に削除され（無関係な `proto static` / `proto kernel` 経路は不変）、`node2` が旧鍵で送るパケットが拒否され、`node1` からの旧サブネット宛て通信が `blackhole` で落ちること。
        - **分断ノード `M`（`node1`）の自己フェンスと回収後詐称遮断**：`node1` が制御面から分断し自身が `/sys/node-inventory/node1` へ公開した `underlay.peerStaleTimeoutMs`（`M.peerStaleTimeoutMs`）経過により全リモート WireGuard ピアおよびリモート `<wgDev>` 経路を自己撤去したのち、`node2` の旧サブネット `S` が回収されて `node3` へ再リースされた状況で、失効済み `node2` が旧鍵またはアンダーレイ経由で `S` を送信元として `node1` へパケットを送出しても、`node1` は一切受理せずユニット受信カウンタが `0` であること（同時に `node1` 内のローカルユニット間通信は継続していること）。
        - `node2` が `private.key.next` → `PUT /sys/node-inventory/node2` コミット後昇格により新鍵ペアへローテーションした際（および `PUT` コミット前／後での再起動整合回復後）、`node1` が旧鍵ピアを削除し新鍵ピア（同一 `AllowedIPs`）へ差し替えた後に `node1`↔`node2` 通信が再確立すること。
     5. **外部 egress SNAT と戻り経路**：`node1` の `alpha` ユニット（外部 egress 許可済み）から外部ピアへ到達し、外部ピアが `node1` のアップリンク IP を観測し、応答パケットが conntrack 経由でユニットへ戻る（`oifname != "nbr-*" oifname != "nayutar-wg0"` によりノード間通信は SNAT されない）。IPv6 は `nat66 = false` で非 NAT、`nat66 = true` で masquerade される。
     6. **[[0116]] ホストポート DNAT との無干渉およびノード横断隔離**：共有 `nat_postrouting` 上で外部→`hostPort` DNAT および同一テナントヘアピンと外部 egress SNAT が互いに干渉せず同時成立すること（単一の `ct status dnat return` により二重 NAT が起きないこと）、および `node1` の異テナント `beta`（さらに `intraTenant = .deny` 下の `alpha`）が `node2` の非ループバック `hostPort`（`<node2-underlay-ip>:<hostPort>`）へ IPv4（`node1` `guard_forward` の `@cluster_node_underlay_v4` で egress SNAT 前に遮断）・IPv6（`node1` の `@cluster_node_underlay_v6` と `node2` の `@all_tenant_cidrs` 除外の双方で遮断）のいずれでも到達できないこと。

## 根拠（調査結果・出典）

1. **内部不変条件および実カーネル反例からの必然性**：
   - `Store` に Lease/TTL が無いこと（[[0004]]）、有界時計仮定下の死活監視（[[0024]]）、短時間制御面障害での継続性と長期分断時の安全自己フェンス（[[0114]]）、`cordon` および `/sys/node-health/<node>`（[[0092]]）、ノード失効墓石（[[0111]]）、ノード制限と証明書シリアル検査（[[0112]]）、テナント終了ドレイン（[[0109]]）、`core/netpol` の `Evaluate` が双方テナント所属フローについて送信元 egress と宛先 ingress の論理積へ分解できる性質（`spec/Nayutar/Netpol.lean:378-396`・`core/netpol/netpol.go:391-430`）および `forward_dispatch`・共有 `nat_postrouting`（[[0033]]・[[0034]]・[[0116]]）の組合わせに加え、決定 7(c) 3.(ii)・代替案 2 に記した最小カーネル再現手順による L2 MAC 偽装バイパス実証（実装時にコミット済みカーネルオラクル試験として固定化する実装義務付き）から、「ノードローカル秘密鍵（`private.key.next` コミット後昇格）＋`/sys/node-inventory/<N>.underlay.wgPublicKey`」「ピア `AllowedIPs` = 当該ノードのアクティブリース集合（IPv4/IPv6）」「`<wgDev>` 直接経路＋`iifname != "<wgDev>"` ガード」「全非失効ノード `M` の `network.appliedRev >= R_revoke` または `/sys/node-inventory/<M>` 公開の `M.peerStaleTimeoutMs + driftMargin` 自己フェンス」「`forward_dispatch` の `oifname`/`iifname <wgDev>` 分割強制＋`CompileWithDirectory`（非テナント端点 `<wgDev>` 越境のモデル外除外）」「`underlayMTU - 80` 一律 MTU」「テナント CIDR・`<wgDev>` 除外＋単一 `ct status dnat return` の egress SNAT」が一意に導かれる。
2. **先行実装・標準仕様の一次資料（クリーンルーム参照・設計比較）**：
   - **WireGuard プロトコル仕様（ハンドシェイク再送タイマ）**（`https://www.wireguard.com/protocol/`、`wireguard.com`）：WireGuard の標準プロトコル定数 `REKEY-TIMEOUT`（`REKEY_TIMEOUT`）は **5 秒** 固定であり、ハンドシェイク開始（Handshake Initiation）への応答が得られない場合、開始側は **`REKEY-TIMEOUT`（5 秒）＋ランダムジッタ（0〜333 ms）** 経過後に新しいエフェメラル鍵で再送する（いかなる場合も `REKEY-TIMEOUT` より短い間隔でハンドシェイク開始を送出しない）。したがって単一デバイス鍵ローテーション時の健全 Watch 下での断絶窓上界は `|t_P - t_N| + REKEY_TIMEOUT (5 s) + jitter (≤ 333 ms) + 1 RTT` となる。
   - **Linux カーネル WireGuard Generic Netlink UAPI（`include/uapi/linux/wireguard.h`）**（`kernel.org`・`zx2c4.com`）：Generic Netlink 族 `"wireguard"` の `WG_CMD_SET_DEVICE` において、`WGDEVICE_F_REPLACE_PEERS`（既存ピア全置換）・`WGPEER_F_REMOVE_ME`（個別ピア削除）・`WGPEER_F_REPLACE_ALLOWEDIPS`（当該ピアの `AllowedIPs` 全置換）・`WGPEER_A_PUBLIC_KEY`（32 バイト公開鍵 1 件でピア識別）・`WGPEER_A_ALLOWEDIPS` を規定する。これにより、外部 CLI なしで冪等なピア集合・`AllowedIPs` 更新、失効時即時削除、および自己フェンス時の全リモートピア一括撤去が行える一方、単一デバイス上で同一 `AllowedIPs` に 2 つの公開鍵を同時割当できないことが構造的に定まる。
   - **`golang.zx2c4.com/wireguard/wgctrl`（および `wgtypes`）**（`pkg.go.dev`）：`func (c *Client) ConfigureDevice(name string, cfg wgtypes.Config) error` および `wgtypes.PeerConfig`（`PublicKey`・`Remove`・`UpdateOnly`・`Endpoint`・`PersistentKeepaliveInterval`・`ReplaceAllowedIPs`・`AllowedIPs`）により、Go プロセスから Linux WireGuard Netlink UAPI を直接・型安全に制御できる。
   - **WireGuard パケットヘッダ算術と MTU**：L3 IP パケットを UDP（8 バイト）と WireGuard トランスポートデータヘッダ＋Poly1305 タグ（4 + 4 + 8 + 16 = 32 バイト）でカプセル化するため、固定オーバーヘッドは IPv4 外側（20 バイト）で 60 バイト、IPv6 外側（40 バイト）で 80 バイトとなる。IPv6 外側の最悪値 80 バイトを差し引く `tenantMTU = underlayMTU - 80`（標準 Ethernet 1500 で 1420）により、外側アドレス族によらず断片化を防ぎつつ RFC 8200 §5（IPv6 最小リンク MTU 1280 オクテット、`ietf.org`）を `underlayMTU >= 1360` で保証できる。
   - **Linux `ip-route(8)`・`rtnetlink(7)`**（`man7.org`）：`ip route` の `proto` は `/etc/iproute2/rt_protos`（`0` unspec〜`4` static、`8..18`、`42` babel、`84` ovn、`99` openr、`186..192` bgp/isis/ospf/rip/eigrp）を参照し、省略時は `boot` となる。`rtnetlink(7)` では `RTPROT_STATIC`（`4`）以上（`>= RTPROT_STATIC`）が管理者・ユーザー空間デーモン向けの所有権識別領域であり、特に `RTPROT_STATIC` より大きい `rtm_protocol` 値はカーネルが解釈せずユーザー空間デーモン識別用に透過保持すると規定している。これにより `rtproto = 120` による安全な経路所有権分離が成立する。
   - **Linux `ip-sysctl` `rp_filter`**（`docs.kernel.org`）：IPv4 の `rp_filter` は `0`（無効）・`1`（RFC 3704 厳格モード）・`2`（緩やかモード）を採り、`max(all, interface)` が適用される。IPv6 には同等 sysctl が存在せず、同一 L2 隣接ノード間の送信元詐称も防げないため、双族統一の検証は WireGuard `AllowedIPs` と `nftables` の `iifname != "<wgDev>"` ガード（＋`fib` RPF）で行う。
   - **`nftables` `fib` RPF および NAT 意味論**（`wiki.nftables.org`）：`table inet` の `guard_forward`・`guard_input` における `iifname != "<wgDev>"` ガードと `fib saddr . iif oif missing drop` により、非 WireGuard 着信および逆経路不在送信元を IPv4/IPv6 共通に遮断できる。NAT は `nf_conntrack` 上のフロー初回パケットのみで規則評価され、`type nat hook postrouting priority srcnat` において `masquerade` または静的 `snat to <addr>` を `inet` 族（Linux 5.2 以降）で統一記述できる。
   - **CNI `bridge` プラグイン `ipMasq`**（`github.com/containernetworking/plugins`）：`bridge` プラグインの `ipMasq` パラメータは既定 `false` であり、有効化するとプラグイン側が独自 NAT 規則を投入する。Nayutar では `core/node/cni/cni.go:247` を `false` に保ち、`table inet nayutar` の単一原子的バッチへ NAT 制御を一元化する。
   - **Kubernetes ノード IPAM（対比対象）**（`kubernetes.io`）：Kubernetes の `kube-controller-manager` は `--allocate-node-cidrs`・`--cluster-cidr`・`--node-cidr-mask-size-ipv4`（既定 `24`）・`--node-cidr-mask-size-ipv6`（既定 `64`）でノード単位の Pod CIDR を割り当てる。Nayutar は同じ既定マスク長（`24` / `64`）を採りつつ、単一クラスタプールではなくテナント最上位隔離（[[0022]]・[[0033]]）に合わせてテナント CIDR プール×ノード単位でリースする。
   - **Flannel・Cilium・Calico との対比**：Flannel（`github.com/flannel-io/flannel`）の etcd Lease TTL 回収は [[0004]] と分断安全性の観点から不採用とする。Cilium（`docs.cilium.io`）および Calico（`docs.tigera.io`）の送信側 egress・着信側 ingress 分割強制と同じく、Nayutar も `Evaluate` の論理積分解に基づきノード間フローを送信側と着信側で分割強制することでノード制限（最小権限）を維持する一方、IPAM は Calico の `strictAffinity: false` による `/32` ブロック借用を採らず厳格な非重複サブネット固定（`strictAffinity: true` 相当）を WireGuard `AllowedIPs` と直接結び付けることで経路増殖と詐称の双方を防ぐ。
   - **IPv6 関連 RFC**：RFC 4193（ULA `fc00::/7`、`rfc-editor.org`）、RFC 4864（IPv6 ローカルネットワーク保護：NAT ではなくステートフルフィルタで保護、`rfc-editor.org`）、RFC 6296（実験的 NPTv6、`rfc-editor.org`）、RFC 8200 §5（IPv6 最小リンク MTU 1280 オクテット、`ietf.org`）。

## 検討した代替案

1. **WireGuard 暗号鍵ルーティングメッシュ（採用）**：
   - Linux カーネル組み込みの L3 暗号鍵ルーティングを `wgctrl`（Generic Netlink）で駆動し、各ピアの公開鍵（`/sys/node-inventory/<N>.underlay.wgPublicKey`）とノード別サブネットリース（`AllowedIPs`）を 1 対 1 に束縛する。L2 オーバーレイや外部鍵交換デーモンを持たず、80 バイトの固定 MTU オーバーヘッドと単一デバイス鍵ローテーション時の有界切替窓（`|t_P - t_N| + REKEY_TIMEOUT (5 s) + jitter (≤ 333 ms) + 1 RTT`）を引き受けるだけで、非信頼 L2/L3 アンダーレイ上での送信元リース暗号検証・暗号化・L3 透過性を同時に達成できるため採用した（二重 WireGuard デバイスによる無断ローテーションは G1 の複雑性に対し過剰と判断し見送った）。
2. **非カプセル化ネイティブ L3 `via` 経路＋L2 `ether saddr` MAC 束縛（棄却）**：
   - **棄却理由**：決定 7(c) 3.(ii) に収録した最小実カーネル再現手順（共有 L2 ブリッジ `sw/br0` 上で `node1` に `ip route add 10.20.2.0/24 via 192.168.50.2 dev up0 proto 120` と `guard_forward` の `iifname "up0" ip saddr 10.20.2.0/24 ether saddr != $M2 drop`・`fib saddr . iif oif missing drop` を置いた構成）により、共有 L2 セグメント上の別ノード（`node3`、root 権限）が `ip -n node3 link set eth0 address $M2` で正当ノード `node2` の MAC アドレスを偽装した直後に `ip netns exec node3 ping -c2 -W1 -I 10.20.2.66 10.20.1.2` を送出するだけで、`ether saddr != $M2` および `fib saddr . iif oif missing` の双方を突破して `node1` 上のユニットへ到達すること（受信カウンタが 2 になること）が実証された（さらに `node2` の NIC 交換 `ip -n node2 link set eth0 address 02:00:00:00:02:99`＋`ip neigh flush dev up0` で `node1` 再描画まで正当通信が断絶することも露呈した；本再現は実装時にコミット済みカーネルオラクル試験として固定化する実装義務を持つ）。L2 MAC アドレスは暗号的アイデンティティではなく、侵害ノードによる他ノードリース詐称を防げないため棄却した。
3. **VXLAN / Geneve L2 オーバーレイ（棄却）**：
   - **棄却理由**：VNI・FDB 同期・ARP/ND プロキシ・内側イーサネットヘッダという L2 抽象とデータプレーン複雑性を持ち込むにもかかわらず、**ピア認証も暗号化も送信元リースの暗号束縛も提供しない**ため、ノードによる他ノードリース詐称・盗聴を防げない。Nayutar のテナント別 L3 サブネットリース構造には L2 オーバーレイ自体が不要であり棄却した。
4. **IPsec / IKEv2（strongSwan・XFRM SPD/SAD）（棄却）**：
   - **棄却理由**：IKEv2 ネゴシエーション用の外部常駐デーモン（strongSwan 等）・証明書／SA ライフサイクル状態機械・多数の XFRM ポリシー（SPD/SAD）と `nftables`（`meta ipsec` 等）の複雑な相互作用をノード実行基盤へ抱え込む必要がある。WireGuard の「公開鍵 ↔ `AllowedIPs`」単一表による冪等な Netlink 構成と決定論的な障害切り分けに比べ、[[0001]] 前提 4 の最小構成・検証可能性の原則に劣るため棄却した。
5. **`lk-node` への BGP スピーカ内蔵（棄却）**：
   - **棄却理由**：BGP 状態機械・タイマ・ルートリフレクション・ピア認証・経路フィルタを `lk-node` に内蔵すると、ノード実行デーモンの単一責務（[[0109]]・[[0114]]）と検証可能性を損なう。WireGuard メッシュは L3 アンダーレイをそのまま透過できるためノード内蔵 BGP は不要である。
6. **Calico 型の IPAM ブロック借用（`strictAffinity: false` 相当）（棄却）**：
   - **棄却理由**：他ノードのサブネットから単一 `/32`・`/128` アドレスを借用すると、ノード単位の連続プレフィックスが崩れ、全ノードの経路表および WireGuard `AllowedIPs` に `/32` ホスト経路が大量発生する。さらに `guard_forward`・`guard_input`・`table bridge nayutar` の送信元束縛をサブネット単位で表現できなくなり、ユニット起動・停止のたびに全ノードの `nftables` と WireGuard ピア構成を書き換える必要が生じて形式検証・スケーラビリティの双方を悪化させる。
7. **TTL 期限切れによるサブネットリース回収（Flannel の etcd Lease 方式）（棄却）**：
   - **棄却理由**：[[0004]] が `Store` 契約から Lease / TTL を明示的に除外している。加えて TTL 期限切れ回収は、制御面から分断されたが生存してユニットを稼働させ続けているノードのサブネットを別ノードへ再割当してしまい、分断復旧時に同一 IP 衝突と `AllowedIPs` 衝突を引き起こす。明示的ノード削除／失効＋配置 0 件＋隔離期間＋全非失効ノード回収フェンスの AND 契約と相容れない。
8. **運用者がノード別サブネット計画を手書きする静的構成（[[0034]] 決定 6 の延長）（棄却）**：
   - **棄却理由**：ノード増減やテナント追加のたびに全ノード×全テナントの非重複計画を手動更新・再配布する必要があり、人為的重複ミスと運用コストが $O(N \times T)$ で増大する。単一の正準ソースをストアに置く [[0109]] の設計とも矛盾する。
9. **全ノードへ全テナントの `net.nayutar/networkpolicy` を配布して片側で両ステージ評価する方式（棄却）**：
   - **棄却理由**：[[0112]]・[[0114]] のノード制限（最小権限：ローカルユニットが存在しないテナントのポリシーを読ませない）を破り、侵害ノードにクラスタ全テナントの通信許可規則を露出させる。決定 5.1 のとおり、双方テナント所属のノード間フローについて `Evaluate` は送信側 egress と着信側 ingress の論理積に厳密分解でき（非テナント端点フローは `<wgDev>` を跨がないモデル外除外）、`TenantDirectory`（`/sys/tenants`・`/sys/tenant-networks`）と `forward_dispatch` 分割強制によりノード制限を崩さず実現できる。

## 影響とトレードオフ

- **得るもの**：
  - 複数ノード上の同一テナント `unit` 同士（および [[0115]] のヘッドレス DNS が返す他ノードエンドポイント）が、SNAT による送信元喪失なしで通信でき、かつ非信頼 L2/L3 アンダーレイ上でも WireGuard 暗号鍵ルーティングによりピア認証・リース送信元束縛・通信暗号化が保証される。
  - 共有 L2 上での MAC 偽装バイパス（決定 7(c) 3.(ii) の最小カーネル再現手順；本 ADR 実装時にコミット済み試験化する実装義務付き）および分断ノード `M` に対する回収後サブネット詐称の双方を構造的に閉じ、アンダーレイ前提を可用性（UDP 到達性）のみへ縮減しつつ、多ラック L3 アンダーレイもそのまま跨げる。
  - [[0033]]・[[0034]] の既定拒否・双方向許可・送信元詐称遮断を、`CompileNft` と既存保護対象 10 定理を一切崩さず（分割強制に関する 2 定理を追記し、非テナント端点 `<wgDev>` 越境はモデル外除外として明文化）、かつ [[0112]] のノード制限（最小権限）を維持したまま複数ノードへ拡張できる。
  - [[0004]]（Lease 不使用）・[[0024]]（死活判定と有界時計仮定）・[[0092]]（`/sys/node-health/<node>`）・[[0110]]（任期フェンス）・[[0111]]（ノード失効）・[[0114]]（短時間障害の継続性と長期分断の自己フェンス）・[[0116]]（`forward_dispatch` とホストポート DNAT）と完全に整合した単一データプレーンになる。
- **失うもの・引き受ける制約**：
  - **80 バイトの固定 MTU オーバーヘッド**：IPv6 外側最悪値に合わせて `tenantMTU = underlayMTU - 80`（標準 Ethernet 1500 で 1420）へ縮小し、IPv6 テナント構成では `underlayMTU >= 1360` を必須とする。
  - **単一デバイス鍵ローテーション時の有界切替窓**：WireGuard は単一デバイス上で同一 `AllowedIPs` に 2 公開鍵を同時割当できず、不一致窓中のハンドシェイク失敗時は `REKEY_TIMEOUT` により再送待機が入るため、健全 Watch 下でも最大 **`|t_P - t_N| + REKEY_TIMEOUT (5 s) + jitter (≤ 333 ms) + 1 RTT`** のパケット損失が生じる（`private.key.next` コミット後昇格＋再起動整合回復により鍵喪失は防止；侵害時はローテーションではなくノード失効を用いる）。
  - **長期制御面分断時のクロスノード通信停止（自己フェンス）と有界時計レートドリフト仮定**：`lk-gate` との Watch 進捗が `peerStaleTimeoutMs` 以上連続途絶したノードは全リモート WireGuard ピア・経路を fail-closed 撤去するため、長期制御面分断中はノード間テナント通信が止まる（自ノード内のユニット・ローカル通信は継続）。また回収フェンス (b) の安全性は [[0024]] と並置した有界単調時計レートドリフト仮定（`driftMargin` 内）に依存する。
  - **フルメッシュのピア数 $O(N)$ とカーネル `wireguard` 依存**：各ノードはアクティブリースを持つ他ノード数に比例した WireGuard ピアを保持し、ホストカーネルの `wireguard` 機能を前提とする（G2 の大規模ノード試験でオンデマンドピア刈り込みや eBPF との比較を再評価する）。
  - **アドレス空間の断片化（ノード固定マスク）**：ノードごとに `/24`（IPv4）や `/64`（IPv6）を割り当てるため、小規模ユニット数しか置かないノードでも 1 スロットを消費する（ただしオンデマンド割当により、ユニットを一度も配置していない `(node, tenant)` にはスロットを消費しない）。
  - **ノード削除／失効・最低隔離期間・全非失効ノード回収フェンスまでのスロット保持**：`NotReady`・`evictable`・`cordon` だけではサブネットが戻らず、回収・リース移動時には最低隔離期間（`subnetReclaimQuarantineMs`）および全非失効ノード `M` の `network.appliedRev >= R_revoke` または `/sys/node-inventory/<M>` 公開の `M.peerStaleTimeoutMs + driftMargin` 連続到達不能を待つ（対象ノード `N` からの `releaseAck` 短縮なし；ただし失効時の WireGuard ピア排除は即時実行）。テナント削除・CIDR 縮小で解放されたテナント CIDR も `/sys/cidr-quarantine/<family>/<prefix-key>` の隔離期間を経るまで他テナントへ再割当できない。
  - **保護 Lean ファイルおよび設定のユーザー適用待ち**：`spec/Nayutar/Netpol.lean`（分割強制定義の追記）・`spec/Nayutar/Statements/Netpol.lean`（11 番目の定理 `split_enforcement_matches_evaluate` および 12 番目の定理 `split_enforcement_drops_untenanted_across_wg` を追記、既存 10 定理不変）・`spec/Nayutar/Keyspace.lean`（[[0109]] 集約、推移的閉包 58 定理）および新設 `spec/Nayutar/SubnetIpam.lean`・`spec/Nayutar/Statements/SubnetIpam.lean`・`spec/Nayutar/Statements.lean`・`spec/comparator.json`・`.claude/settings.json`（`"Edit(spec/Nayutar/SubnetIpam.lean)"` 追加、[[0042]]）は、ユーザーによるパッチ適用が実装完了の前提になる。
- **今後の検証ゲート**：
  - G1 までに、決定 7 の 3 オラクル（`core/subnetipam`＋`core/netpol` 分割強制の Lean/DRT、`clustersim` チャーン＋分断自己フェンス試験、実カーネル 3 ノード WireGuard＋`nftables` 試験）をすべて通過させる。G2 では [[0016]] に従い `cilium/ebpf` との比較および大規模ノード環境における WireGuard ピア数のスケーリングを再評価する。

## 関連ADR

- [[0001]]：動かさない前提（既存データプレーン資産の活用、YAML 排除、機械判定オラクル優先；本 ADR は WireGuard によりアンダーレイ前提を可用性のみへ限定する）
- [[0004]]：Lease・TTL を含めない `Store` 契約（TTL リース回収を不採用とし CAS `Txn` と明示的回収・隔離待機・回収フェンスのみで管理する根拠）
- [[0016]]：G1 までの `nftables` による既定拒否強制方針と G2 での eBPF 比較
- [[0022]]：キー空間のセグメント文法・コーデック・`/sys/tenants/<tenant>` 登録簿（テナント終了ドレインにおける決定 8 の条項レベル改訂は [[0109]] が所有；`lk-node` は `TenantDirectory` 構築に `/sys/tenants/*` を参照）
- [[0024]]：ノード死活監視 `/sys/nodes/<node>`（`NotReady`・`evictable` がリース回収トリガでないことの境界、および回収フェンス (b) で並置する有界単調時計レートドリフト仮定の参照先）
- [[0033]]：純粋ポリシー核・テナント別ブリッジ・原子的 `nft -f -` バッチ（`CompileNft` と `Statements/Netpol.lean` の既存 10 定理は不変；本 ADR で分割強制の 2 定理を追記）
- [[0034]]：データプレーン上の穴を塞ぐガード規則（本 ADR で決定 6 および決定 7 の第 2・第 3 箇条書きを条項レベル改訂）
- [[0042]]：`Statements/` の推移的 import 閉包に属する製品 Lean モデルの保護同期（`core/theoremguard.go` および `.claude/settings.json` の `"Edit(spec/Nayutar/SubnetIpam.lean)"` 拒否ルール追加要件、ならびに既存保護 `spec/Nayutar/Netpol.lean` 追記のユーザー適用要件）
- [[0092]]：`/sys/node-health/<node>` キーファミリー（`cordon` がリース回収トリガでないことの境界、および本 ADR の条項レベル拡張で `network.appliedRev` を追加して回収フェンス (a) の適用確認先とする）
- [[0109]]：制御面プロセス分離（`lk-gate`・`lk-reconciler`・`lk-node`）、全 `/sys` キーファミリー一覧（`/sys/cidr-quarantine/<family>/<prefix-key>`・`/sys/node-inventory/<node>` を含む）、`Keyspace.lean`（58 定理閉包）拡張の正準集約先、およびテナント終了ドレイン（[[0022]] 決定 8 改訂）の所有者
- [[0110]]：`lk-reconciler` のリーダ選出（`reconciler` 役割）・`term` `modRev` フェンス・追いつき障壁・`staleTerm` fail-closed 処理
- [[0111]]：ノード参加ブートストラップ束縛・証明書シリアル検査と `/sys/node-identities/<node>` の失効墓石（`revoked = true` 時に全ピアの WireGuard ピア一覧から即時排除し、回収判定上「不在」と同等に扱う）
- [[0112]]：全 `/sys` ルート・書込主体・読取主体（ノード `N` 限定の `/sys/node-inventory/<N>`・`/sys/node-health/<N>` 書込＋証明書シリアル検査、全ノードへの `/sys/tenants/*`・`/sys/node-inventory/*`・`/sys/node-identities/*`・`/sys/tenant-networks/*`・`/sys/subnet-leases/*` 読取許可、`controller:subnet-ipam` への `/sys/tenants/*`・`/sys/nodes/*`・`/sys/node-health/*`・`/sys/node-inventory/*`・`/sys/node-identities/*`・`/sys/cidr-quarantine/*` および `GET /sys/nodes/{node}/units?watch=true` 読取許可、ならびに `/sys/cidr-quarantine/<family>/<prefix-key>` 書込許可；対象ノード `N` の `releaseAck` 経路なし；`lk-node` の `net.nayutar/networkpolicy` ノード制限は不変）・Cedar 認可・ノード制限の正準表
- [[0114]]：`lk-node` 常駐デーモン、`/sys/node-inventory/<node>` の `underlay { v4, v6, wgPublicKey, wgListenPort, peerStaleTimeoutMs }` 欄（`address`・`livenessAddress` と完全分離；`underlay.peerStaleTimeoutMs` を含む）、`node.lkal` の `network` セクション（`wireguard { listenPort, device, peerStaleTimeoutMs }` を含む；`lk-node` 起動時はスキーマ上下限のみ検証）、`<stateDir>/wireguard/{private.key,private.key.next}` パス所有、`/sys/node-health/<node>.network.appliedRev` 書込、および短時間制御面障害時の稼働継続性と `peerStaleTimeoutMs` 超過時の自己フェンス
- [[0115]]：複数ノードに跨る `net.nayutar/endpoints` とテナント別ヘッドレス DNS（本 ADR の WireGuard ノード間ルーティングが到達性を提供；ゾーン外上流転送はテナントの外部 egress ポリシーに従い未許可時は `REFUSED`）
- [[0116]]：ホストポート DNAT（同一ノード配置ユニット限定［local-only］であり `<wgDev>` を跨がない）、`forward_dispatch`（本 ADR の `oifname`/`iifname <wgDev>` 分割強制と協調し、チェイン名は `TenantInChainName(T)` = `tenant_<T>_in` に統一）、共有 `nat_postrouting` チェイン（単一の `ct status dnat return` 形式で協調）、およびノード横断非ループバック `hostPort` 隔離（送信元側 `@cluster_node_underlay_{v4,v6}` 遮断＋着信側 `@all_tenant_cidrs` 除外）
- 兄弟 ADR：0121（0121 が本 ADR に依存するため `depends-on` 辺は張らない；`lk-scheduler` の `SysSubnetLeases` と `F-subnetLease` による非デッドロック協調）
