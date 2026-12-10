---
title: lk-node を常駐デーモン化し、ノード登録・lk-live への心拍・ノード在庫公開・配置 unit 監視・複数 unit 監督・IP 報告・ログ採取取得・認証付きイメージ取得を統合する
status: proposed
date: 2026-12-08
depends-on: ["0001", "0006", "0008", "0010", "0014", "0015", "0022", "0023", "0024", "0026", "0029", "0031", "0032", "0033", "0034", "0037", "0042", "0071", "0088", "0089", "0091", "0092", "0093", "0097", "0098", "0109", "0111", "0112", "0120"]
---

# 0114: lk-node を常駐デーモン化し、ノード登録・lk-live への心拍・ノード在庫公開・配置 unit 監視・複数 unit 監督・IP 報告・ログ採取取得・認証付きイメージ取得を統合する

## コンテキスト

現行の `cmd/lk-node`（[[0031]]・[[0089]]・[[0097]]・[[0098]]）は、ローカルの `-config <file.lkal>` から単一の `unit` 定義を読み込んで 1 つの `core/node.Runner` を実行する単発プロセスであり、制御面との連携は静的 CLI フラグ 5 点（`-control-plane`・`-node-name`・`-unit-uid`・`-placement-epoch`・`-unit-generation`）による単一 `unit` の `PatchStatus` 書込器に限られる。さらに、次の 7 つの基盤機能が未接続のまま残っている。

1. **ノード登録と `lk-live` への死活心拍・間接確認リスナの欠如**：`core/liveness`（[[0008]]・[[0024]]・[[0091]]）と `core/nodehealth`（[[0092]]）はライブラリとして存在するが、`lk-node` から `lk-gate` 経由で `/sys/nodes/<node>` へ初回登録し、Rendezvous Hashing で選ばれた 3 台の `lk-live` レプリカへ mTLS HTTP/2 でソフトステート心拍を送りつつ、[[0024]] 決定 4 の間接確認（`ping`・`ping-req`・`ack`）を専用リスナで処理する常駐実行ループが無い。
2. **ノード在庫記録の欠如**：スケジューラ（0121）・CSI Node（0117）・`lk-gate` のログプロキシ・`lk-live` のノード発見・ノード間 WireGuard メッシュ（0124）が参照するノード資源容量・デバイス・CSI ドライバ・許可ホストポート範囲（`hostPorts.allowedRanges`）・ログ中継エンドポイント（`address`）・死活確認エンドポイント（`livenessAddress`）・アンダーレイ情報（`underlay {v4, v6, wgPublicKey, wgListenPort, peerStaleTimeoutMs}`）を 1 記録で公開する `/sys/node-inventory/<node>` が未定義である。
3. **配置 `unit` の動的発見と複数監督の欠如**：`lk-node` は `lk-gate`（[[0109]]）上の `work.nayutar/unit` を監視しておらず、複数テナントにまたがる複数 `unit` の同時監督・配置解除時のティアダウン・`410 Gone` からの再同期（relist）を行えない。
4. **ユニット IP の未報告**：`core/node/runner.go:157` は CNI 1.0.0 プラグイン出力 `cniLastResult` を保持するのみで `cni.ParseResult`（`core/node/cni/cni.go:140`）による IP 抽出を行っておらず、`work.nayutar/unit` の `status` にユニット IP が書かれないため、テナント内 DNS（0115）や DNAT ポート公開（0116）へ引き渡せない。
5. **ログ採取・取得経路の欠如**：`core/node/containerd/adapter.go:92` の `IOCreator` 既定値は `cio.NullIO` であり、コンテナの標準出力・標準エラーがすべて破棄される。`lk-gate` 経由の `lk logs`（0113）が参照できるノード側ログ保存・ローテーション・mTLS 取得エンドポイントが存在しない。
6. **認証付きイメージ取得の欠如**：`core/node/containerd/adapter.go:283` の `(*Adapter).EnsureImage` は無認証の `client.Pull` のみを呼び出しており、プライベートレジストリ資格情報（`core/secret` 由来、レジストリ pull 限定方針）を扱えない。また `core/node/containerd/adapter.go:260` に公開メソッド `(*Adapter).Import` が残存しており、単一 containerd 名前空間のままではマルチテナント間でプライベートイメージのローカルキャッシュ越境が起き得る。
7. **デーモン再起動時の状態復旧**：現行の `(*Adapter).ReconcileUnit`（`core/node/containerd/adapter.go:647`、[[0097]]）は単一ユニット起動前に残留タスクを無条件回収する設計であり、常駐デーモンのクラッシュ・再起動時に稼働中ワークロードを殺さず再接続（re-adopt）する契約が定まっていない。

本 ADR は [[0001]] の動かさない前提（LKAL 宣言、CRI 非使用の containerd v2.3.7 直接駆動［[[0014]]］、全外部作用の `Clock`/`Net`/`Disk`/`Rand` 隔離［[[0015]]］）および制御面プロセス構成（`lk-gate`・`lk-reconciler`・`lk-scheduler`・`lk-live`・`lk-node`・`lk`、[[0109]]）・内蔵 CA による SPIFFE X.509 SVID 発行（[[0111]]）・mTLS 認証およびサーバ側 Cedar 認可（[[0112]]）の上で、`cmd/lk-node` を常駐ノードデーモンとして確立する。なお、ノード間 WireGuard メッシュルーティング・テナント CIDR・ノード別サブネットリース・egress SNAT および [[0034]] 決定 6・7 の改訂は後続の 0124 が担い、本 ADR では [[0034]] 決定 6・7 を改訂しない。

## 決定

### 1. 設定スキーマ・CLI 形態・ノード在庫・`unit` スキーマ拡張と書き込み境界

1. **既存の `core/node/node.schema.lkal` を拡張し、単一の `node.lkal` 設定で `lk-node` 常駐デーモンを駆動する（新規 `daemon.schema.lkal` は作らない）。**
   - `cmd/lk-node` の設定ファイルは `node.lkal` に一本化し、既存の埋め込み LKAL v0.3 スキーマ `core/node/node.schema.lkal` を拡張して検証・既定値補完する（スキーマ版上げは [[0120]] に従う。YAML は使用しない、[[0001]] 前提 3）。
   - **CLI フラグとサブコマンドの固定**：`lk-node` バイナリの通常実行フラグは **`-config`** と **`-version`** のみに限定する。従来の単一ユニット `-config` 起動および [[0098]] の静的 5 フラグ（`-control-plane`・`-node-name`・`-unit-uid`・`-placement-epoch`・`-unit-generation`）は `cmd/lk-node` の本番エントリから廃止し、配置情報と世代はすべて `lk-gate` の Watch 経路から動的に取得する（`core/node/node.schema.lkal` の `def "unit"` は `core/work.ToNodeUnit` と単体・結合試験の契約として維持する）。`lk-node` が持つサブコマンドは、containerd v2.3.7 の `cio.BinaryIO` がシム子プロセスとしてのみ起動する内部サブコマンド **`lk-node _log-sink`** の 1 つに固定し、他の運用サブコマンドは置かない。
   - 既存の `core/node/node.schema.lkal`（`containerd`・`cni`・`runtimes`・`cdi`・`netpol`・`deviceCatalog`・`def "unit"`）に対し、常駐デーモン向けセクションを次のとおり拡張する（既存 `unit`・`cni.ranges`・`netpol.policyFile` は単体／試験ハーネス互換の任意欄とし、デーモン実行時は `node`・`gate`・`liveness`・`logs` を必須とする）：
     - `node`（必須レコード）：
       - `name`（必須 `.string`、1〜63 バイト小文字 RFC 1123 ラベル `[a-z0-9]([a-z0-9-]*[a-z0-9])?`）。内蔵 CA から発行される X.509 SVID の SAN URI `spiffe://<trust-domain>/node/<nodeName>` の `<nodeName>` と完全一致しなければ起動を fail-closed で拒否する（[[0093]]・[[0111]]・[[0112]]）。
       - `topology`（必須 `.list` of `.string`、1〜16 要素、各 1〜63 バイト RFC 1123 ラベル。[[0091]] の `nayutar:sys/node/0.2` と同一文法）。
       - `stateDir`（`.string`、既定 `"/var/lib/nayutar/node"`、正規絶対非ルートパス。すべてのファイル操作を `sim.NewRootedDisk`［`core/sim/interfaces.go:251`、`os.Root`、[[0032]]］経由に閉じ込める）。ユニット別・ノード共通の全ノードローカルパスは後掲の正準パスレイアウト表に従う。
     - `gate`（必須レコード、[[0109]] の `node.lkal` 構成と同一セクション名）：
       - `endpoints`（必須 `.list` of `.string`、1 件以上の `https://` `lk-gate` URL、[[0109]]。全リスナ・接続は TLS 1.3 mTLS とし h2c は一切使わない）。
       - `bootstrapEndpoints`（任意 `.list` of `.string`、初回 join 用の `lk-gate` `bootstrapListen` `https://` URL 列、[[0111]]）。
       - `trustDomain`（必須 `.string`、SPIFFE トラストドメイン、[[0093]]・[[0111]]）。
       - `caBundleFile`（任意 `.string`、クラスタ CA 証明書 PEM パス、[[0111]]）。
       - `caPin`（任意 `.string`、クラスタ CA の SHA-256 SPKI ピン、[[0111]]）。`caBundleFile` と `caPin` の双方に LKAL v0.3 の `at-least-one "trustRoot" = ["caBundleFile", "caPin"]` を課し、少なくとも一方の指定を必須とする。
       - `joinTokenPath`（任意 `.string`、初回ブートストラップ用のワンタイム join token ファイルパス。SVID 取得成功後にメモリから破棄し、既存 SVID がある再起動時は参照しない、[[0111]]）。
     - `liveness`（必須レコード）：
       - `endpoints`（必須 `.list` of `.string`、1 件以上の `https://` **`lk-live`** レプリカ URL、[[0024]]・[[0109]]。集約器集合は設定で与え、gossip メンバーシップは持たない）。
       - `listenAddr`（必須 `.string`、[[0024]] 決定 4 の間接確認 `ping`・`ping-req`・`ack` を受理する専用 TLS 1.3 HTTP/2 mTLS リスナアドレス。ログ取得用の `logs.listenAddr` とは別リスナ・別ポートに分離する）。
       - `advertiseAddr`（必須 `.string`、`required = true`、省略不可・ワイルドカード既定値なし。`/sys/node-inventory/<node>` の `livenessAddress` として公開する非ワイルドカード `host:port` アドレス。`":port"`・`"0.0.0.0:port"`・`"[::]:port"` 等は起動時に fail-closed 拒否する）。
       - `heartbeatIntervalMs`（`.int`、既定 `1000`、`100..60000`、[[0008]]・[[0024]] の初期値）。
     - `supervisor`（任意レコード、既定値補完）：
       - `maxConcurrentUnits`（`.int`、既定 `256`、`1..4096`）。
       - `maxConcurrentOps`（`.int`、既定 `8`、`1..128`。起動・ティアダウンの同時実行上限）。
       - `maxConcurrentPulls`（`.int`、既定 `4`、`1..64`。レジストリ pull の同時実行上限）。
       - `cleanupTimeoutMs`（`.int`、既定 `30000`、`1000..600000`）。
       - `statusCoalesceMs`（`.int`、既定 `250`、`10..5000`、[[0098]]）。
     - `containerd`（既存 `def "containerd"`：`socket` 既定 `"/run/containerd/containerd.sock"`、`namespace` 既定 `"nayutar"`［デーモン時はテナント名前空間接頭辞として使う］、`snapshotter` 既定 `"overlayfs"`）。
     - `cni`（既存 `def "cni"`：`binDir` 既定 `"/opt/cni/bin"`、`netnsDir` 既定 `"/run/netns"`、`dataDir` 省略時は `<stateDir>/cni`、許可プラグインは [[0031]] の `loopback`・`bridge`・`host-local` に固定。テナント別ブリッジ名は常に `netpol.TenantBridgeName(tenant)`［`nbr-<sha256[:11]>`］を導出する、[[0033]]・[[0034]]。マルチノード時のノード別サブネットリースと経路構成は後続の 0124 に従う）。
     - `runtimes`（既存任意マップ、省略時は `{"runc": "io.containerd.runc.v2"}`、未知 `runtimeClass` は `ErrUnknownRuntimeClass` で fail-closed 拒否、[[0089]]）。
     - `cdi`（既存 `def "cdi"`）・`deviceCatalog`（既存任意マップ、[[0089]]）。
     - `netpol`（既存 `def "netpol"`：`nftBin` 既定 `"/usr/sbin/nft"`。デーモン時は `lk-gate` から取得する `net.nayutar/networkpolicy` および後続の 0124 のテナントネットワーク・サブネットリースから原子的 `nft -f -` バッチを組み立てて適用する、[[0033]]・[[0034]]）。
     - `logs`（必須レコード）：
       - `listenAddr`（必須 `.string`、ログ取得 TLS 1.3 HTTP/2 mTLS リスナアドレス、`liveness.listenAddr` とは独立）。
       - `advertiseAddr`（必須 `.string`、`required = true`、省略不可・ワイルドカード既定値なし。`/sys/node-inventory/<node>` の `address`［ログプロキシ接続先エンドポイント］として広告する非ワイルドカード `host:port` アドレス。省略・`":port"`・`"0.0.0.0:port"`・`"[::]:port"` 等は起動時に fail-closed 拒否する。ログプロキシ専用であり、0124 の WireGuard エンドポイントおよびアンダーレイ隔離集合には一切流用しない）。
       - `maxFileBytes`（`.int`、既定 `10485760`［10 MiB］、`65536..1073741824`）。
       - `maxFiles`（`.int`、既定 `5`、`2..32`）。
       - `maxUnitTotalBytes`（`.int`、既定 `268435456`［256 MiB］、`131072..10737418240`）。
       - `retentionAfterExitMs`（`.int`、既定 `86400000`［24 時間］、`0..604800000`）。
     - `healthListen`（任意レコード、既定値補完、[[0109]] §4・§9 と同一形状）：
       - `addr`（任意 `.string`、既定 **`"127.0.0.1:10447"`**；`GET /livez` と `GET /readyz` を公開する管理専用リスナ。`lk-gate` 既定の `"127.0.0.1:10443"`［[[0109]] §4］や他の既定ポート［`10444..10446`・`51820`・`53`・`2379`/`2380`］と衝突しないループバック既定値とする）。
     - `scratch`（任意レコード、既定値補完、0117 の一時 `scratch` ボリューム `medium = .memory` 用）：
       - `maxBytes`（`.int`、既定 `67108864`［64 MiB］、`1048576..1099511627776`；`scratch` ボリュームの `medium = .memory` で `sizeLimit` 省略時の `tmpfs` `size=` 既定上限、かつ単一 `scratch` `tmpfs` のノード側上限。上限超過時は fail-closed 拒否する）。
     - `network`（任意レコード、0124 が参照するマルチノードネットワーク設定。スキーマ定義自体は本 ADR の `core/node/node.schema.lkal` 拡張が所有し、0124 はこれを参照する）：
       - `uplink`（任意 `.string`、1〜15 バイトのアップリンク NIC 名。**省略時はカーネルのデフォルト経路（default route）が指すインターフェースを既定値として採用する**［デフォルト経路が不在または曖昧で解決できない場合は起動時に fail-closed で終了する］。`/sys/node-inventory/<node>.underlay.{v4, v6}` のアドレス取得元、`network.mtu` 省略時のアンダーレイ MTU 自動取得元、および 0124 のトランジット遮断ガード・外部 egress SNAT の基準インターフェースとする）。
       - `mtu`（任意 `.int`、`656..65535`；アンダーレイ MTU。省略時は `uplink` の MTU を自動取得する。0124 に従いテナント側 MTU は `tenantMTU = underlayMTU - 80` として導出し、IPv6 を使用する構成では `underlayMTU >= 1360`［`tenantMTU >= 1280`］、IPv4 専用構成では `underlayMTU >= 656`［`tenantMTU >= 576`］未満を fail-closed で拒否する）。
       - `rtproto`（`.int`、既定 `120`、`100..185`；Linux `rtnetlink(7)` において `RTPROT_STATIC`［`4`］以上の値［`>= RTPROT_STATIC`、カーネルは `> RTPROT_STATIC` を解釈せずユーザーデーモン向けに解放］から `/etc/iproute2/rt_protos` の既存予約と衝突しない範囲を許可する）。
       - `snatAddressV4`（任意 `.string`、外部 IPv4 egress の静的 SNAT 送信元 IPv4；省略時は `masquerade`）。
       - `snatAddressV6`（任意 `.string`、テナント `nat66 = true` 時の静的 IPv6 egress SNAT 送信元 IPv6；省略時は `masquerade`）。
       - `wireguard`（任意レコード、既定値補完、0124 の WireGuard メッシュ設定）：
         - `listenPort`（`.int`、既定 `51820`、`1..65535`；WireGuard UDP 待受ポート。`/sys/node-inventory/<node>.underlay.wgListenPort` として公開する）。
         - `device`（`.string`、既定 `"nayutar-wg0"`、1〜15 バイトの有効な Linux インターフェース名；`"nbr-"` で始まってはならず、`network.uplink` および `"lo"` とも異なることを起動時に fail-closed 検証する）。
         - `peerStaleTimeoutMs`（`.int`、既定 `120000`［2 分］、`min = 5000`［5 秒］・`max = 600000`［10 分］；`lk-gate` 向けネットワーク watch に進捗が無いまま経過したときにノードが自己フェンスを発動して全リモート WireGuard ピアおよびリモート経路を削除する上限時間。実効値を `/sys/node-inventory/<node>.underlay.peerStaleTimeoutMs` として公開する。下限 `5000` ms は `lk-gate` 切替・Watch 再接続・ブックマーク間隔および `liveness.heartbeatIntervalMs`［既定 `1000` ms］を上回り一過性の制御面揺らぎでの誤自己フェンス［クロスノード通信断］を防ぐため、上限 `600000` ms は分断または侵害されたノードが過大値を公開して 0124 の回収フェンス (b) によるサブネットリース回収を無期限阻害するのを防ぎ有界時計レートドリフト誤差を有界に保つために設ける。`subnetReclaimQuarantineMs`［最小隔離遅延］と `driftMargin` は 0124 が所有するクラスタ設定であるため、`lk-node` 起動時の交差検証は行わず、0124 の回収フェンス (b) が各ノード `M` の公開値 `M.peerStaleTimeoutMs + driftMargin` を用いる）。
     - 兄弟 ADR 拡張セクションとして **`dns`**（`upstreams`・テナント別 QPS／同時実行上限を含む、0115）・**`hostPorts`**（任意レコード、0116：任意 `.map` 欄 **`allowedRanges`** を持つ。LKAL v0.3 はレコードの `.list` を `L601` で拒否するため `.map` とし、キーは 1〜63 バイトの RFC 1123 ラベルであるレンジ名、値は `{ min, max, protocols? }` レコード［`1 <= min <= max <= 65535`、`protocols` は列挙 `.tcp`/`.udp` の `.list` で省略時は双方］とする。`default = []` は置かず、未指定［または `hostPorts` 自体省略］時は当該ノードで一切のホストポートを許可しない。`/sys/node-inventory/<node>` に同形の `.map` として公開し、起動時設定検証で**自ノードの全リスナと同一プロトコルで重複する範囲を fail-closed 拒否**する［`network.wireguard.listenPort`/UDP、`liveness.listenAddr`/TCP、`logs.listenAddr`/TCP、`healthListen.addr`/TCP、テナント別 DNS サーバのポート `53`/UDP・TCP、`protocols` 省略時は双方と照合；`lk-gate` 側はノード固有ポートを検査せず Cedar `BindHostPort` のみを検査する］とともに、配置単位でも多層防御で検査する）・**`csi`**（0117）・**`projected`**（0118）・**`securityPolicy`**（[[0120]]）を `core/node/node.schema.lkal` のルート欄に設ける（各欄の意味論は当該 ADR が定める）。
   - **ユニット別およびノード共通の正準パスレイアウト表（本 ADR が単一所有し、0115・0117・0118・0119 は本表を参照する）**：

     | パス（`<stateDir>` 配下） | 単位 | 用途・所有 ADR | 回収タイミング |
     | --- | --- | --- | --- |
     | `<stateDir>/sandboxes/<SandboxID>/logs/` | ユニット別 | コンテナログ（`<containerName>/{current.log,rotated-<seq>.log}`、本 ADR §5） | 終了後も `logs.retentionAfterExitMs` の間保持し、期限経過後に定期スイーパが `logs/` と空になった `<SandboxID>/` を回収 |
     | `<stateDir>/sandboxes/<SandboxID>/resolv.conf` | ユニット別 | コンテナ注入用 `/etc/resolv.conf`（0115） | ユニットの LIFO ティアダウン時に削除 |
     | `<stateDir>/sandboxes/<SandboxID>/projected/` | ユニット別 | Secret / ConfigMap 投影用ユニット専用 `tmpfs`（0118） | ユニットの LIFO ティアダウン時にアンマウント・削除 |
     | `<stateDir>/sandboxes/<SandboxID>/volumes/` | ユニット別 | CSI ボリューム `NodePublishVolume` マウント先（0117） | ユニットの LIFO ティアダウン時にアンマウント・削除 |
     | `<stateDir>/sandboxes/<SandboxID>/scratch/` | ユニット別 | ユニット専用エフェメラル `scratch` ディレクトリ（0117） | ユニットの LIFO ティアダウン時に削除 |
     | `<stateDir>/volumes/{staged,meta}/<volume-uid>` | ノード共通（ボリューム別） | CSI ステージング領域（`staged/<volume-uid>/globalmount`）および初回所有権適用センチネル（`meta/<volume-uid>/ownership-applied`）（0117） | 最後のローカル消費者終了時の `NodeUnstageVolume` 完了後／`DeleteVolume` 完了後に回収 |
     | `<stateDir>/csi/` | ノード共通 | CSI ソケット・ノード共通状態（0117） | ノード存続中維持 |
     | `<stateDir>/pki/` | ノード共通 | ノード X.509 SVID・秘密鍵（[[0111]]） | ノード存続中維持 |
     | `<stateDir>/wireguard/` | ノード共通 | ノードローカル WireGuard 秘密鍵保管領域（ディレクトリ `0700`、`private.key` をモード `0600` で保管しノード外非流出、本 ADR・0124） | ノード存続中維持 |
     | `<stateDir>/wireguard/private.key.next` | ノード共通 | WireGuard 鍵ローテーション用の次期秘密鍵ステージング領域（モード `0600`、ノード外非流出；新公開鍵の `PUT /sys/node-inventory/<node>` コミット成功後にのみ `private.key` へ原子昇格、本 ADR・0124） | `PUT /sys/node-inventory/<node>` コミット後の `private.key` への原子 rename 完了時、または再起動時の整合検査で在庫公開鍵と不一致時に即破棄 |
     | `<stateDir>/cni/` | ノード共通 | CNI IPAM 状態（`cni.dataDir` 省略時の既定） | ノード存続中維持 |

2. **ノード名の 1〜63 バイト RFC 1123 ラベル制約と強制層の明示。**
   - `core/store/keyspace/validate.go:97-100` の `keyspace.ValidateNode` はキー空間文法として 1〜253 バイトの DNS サブドメインを許すが、実運用のノード名は **1〜63 バイトの小文字 RFC 1123 ラベル**（`[a-z0-9]([a-z0-9-]*[a-z0-9])?`、`.` 不許可）に制限する（`core/work/unit.schema.lkal:120-126`・`core/work/nodestatus.go:83` と一致）。
   - この 1〜63 バイト制約は、`keyspace.ValidateNode` 自体を破壊変更するのではなく、以下の 3 層で強制する：
     1. **join token 発行層**（`lk-gate`、[[0111]]）：`boundNode` に 1〜63 バイト RFC 1123 ラベル以外を拒否する。
     2. **ノード登録層**（`lk-gate` の `PUT /sys/nodes/{node}` ハンドラ）：登録時に 1〜63 バイト RFC 1123 ラベルを検査し違反を `400 Bad Request` で拒否する。
     3. **ノード起動・SVID 照合層**（`lk-node` の `core/node/node.schema.lkal` 検証および X.509 SVID `/node/<node>` 照合）：設定の `node.name` と SVID の `<node>` が 1〜63 バイト RFC 1123 ラベルで一致しなければ起動を拒否する。

3. **ノード在庫記録 `/sys/node-inventory/<node>` を本 ADR が所有する。**
   - `/sys` キー族の一覧および `spec/Nayutar/Keyspace.lean` の変更集約は [[0109]] が、`/sys` ルート・書き手主体・Cedar 認可表は [[0112]] が所有する。本 ADR はその 1 記録である **`/sys/node-inventory/<node>`** のデータ形状と公開契約を定める（独立した `/sys/node-storage` は設けない）。
   - 埋め込み LKAL v0.3 スキーマ `core/node/inventory.schema.lkal`（`id = "nayutar:sys/node-inventory/0.1"`、`version = "0.1.0"`）の閉じたルート欄を次で固定する：
     - `allocatable`（必須レコード：`cpuMillicores`［`.int`、`required = true`、`min = 0`］、`memoryBytes`［`.int`、`required = true`、`min = 0`］）。
     - `devices`（任意マップ、ノードの `deviceCatalog` に基づく利用可能デバイス群）。
     - `csiDrivers`（任意マップ、ノード上に登録された CSI ドライバ名とメタデータ。0117・0121 が消費）。
     - `hostPorts`（任意レコード、0116・0121 が消費）：`allowedRanges`（任意 `.map`、キーは 1〜63 バイトの RFC 1123 ラベル［レンジ名］、値は `{ min, max, protocols? }` レコード［`1 <= min <= max <= 65535`、`protocols` は列挙 `.tcp`/`.udp` の `.list` で省略時は双方］。`default = []` は持たず、`node.lkal` の `hostPorts.allowedRanges` をそのまま同形の `.map` として公開する。未指定時は当該ノードで一切のホストポートを許可しない。`lk-scheduler`［0121］の `F-hostPort` フィルタは本マップの各値を走査し、要求ポートを包含しないノードを理由 `HostPortNotAllowed` で除外する）。
     - `address`（必須 `.string`、`logs.advertiseAddr` の値。`lk-gate` がログプロキシ接続先として解決する `lk-node` の TLS 1.3 mTLS ログエンドポイント。検証済みの非ワイルドカード `host:port` 形式を必須とし、`":port"`・`"0.0.0.0:port"`・`"[::]:port"` は fail-closed 拒否する。0124 の WireGuard エンドポイント・アンダーレイ隔離集合には一切流用しない）。
     - `livenessAddress`（必須 `.string`、`liveness.advertiseAddr` の値。`lk-live` および中継ピア `lk-node` が [[0024]] 決定 4 の直接 `ping`・`ping-req`・中継 `ping` の接続先として解決する専用 TLS 1.3 mTLS 死活リスナエンドポイント。非ワイルドカード `host:port` 必須、`address` とは独立）。
     - `underlay`（必須 `.record`、`at-least-one "family" = ["v4", "v6"]`）：
       - `v4`（任意 `.string`、`min-length = 7`・`max-length = 15`、ポートなしの非ループバック・非リンクローカル・非未指定・非マルチキャストな正準ユニキャスト IPv4）
       - `v6`（任意 `.string`、`min-length = 2`・`max-length = 39`、ポートなしの非ループバック・非リンクローカル・非未指定・非マルチキャスト・非 IPv4 射影 IPv6 な正準ユニキャスト IPv6）
       - **アンダーレイアドレス取得元と fail-closed**：`underlay.v4`・`underlay.v6` は **`network.uplink`（省略時はデフォルト経路のインターフェース）のアドレス族ごとの主グローバルアドレス（primary global unicast address）**から取得する。構成されたアドレス族（IPv4・IPv6、デュアルスタック構成時は双方）について `network.uplink` 上にグローバルアドレスが存在しない場合、`lk-node` はループバックやリンクローカルへフォールバックせず**起動時に fail-closed で終了する**。
       - `wgPublicKey`（必須 `.string`、`required = true`、`min-length = 44`・`max-length = 44`、ノードローカルの `<stateDir>/wireguard/private.key`［`0600`］から導出した 32 バイト Curve25519 公開鍵の正準 Base64 44 バイト文字列；不正長・非正準 Base64・全ゼロ 32 バイト鍵は fail-closed 拒否）
       - `wgListenPort`（任意 `.int`、既定 `51820`、`min = 1`・`max = 65535`、`network.wireguard.listenPort` の WireGuard UDP 待受ポート）
       - `peerStaleTimeoutMs`（必須 `.int`、`required = true`、`min = 5000`［5 秒］・`max = 600000`［10 分］、`node.lkal` の `network.wireguard.peerStaleTimeoutMs` の実効値を公開する。在庫スキーマ側に暗黙既定値を置かず必須とすることで欠落時の短値誤補完による fail-open を防ぐ。下限 `5000` ms は一過性 Watch 断や `lk-gate` 切替での誤自己フェンス防止、上限 `600000` ms は分断・侵害ノードによる過大値公開でのサブネット回収無期限阻害防止と有界時計ドリフト誤差の抑制による。0124 の `controller:subnet-ipam` は回収フェンス (b) で各ノード `M` 自身の公開値 `M.peerStaleTimeoutMs + driftMargin` を用いる）
       - 0124 の WireGuard メッシュにおけるピア公開鍵・エンドポイント（`underlay.{v4, v6}` と `wgListenPort`）・自己フェンス上限（`peerStaleTimeoutMs`）およびピアアンダーレイ隔離集合の単一正準ソースとし、ログ用の `address` および死活用の `livenessAddress` と明確に分離する。
   - `lk-node` は起動時および在庫内容の変化時のみ、`lk-gate` の自ノード限定ルートを通じて `/sys/node-inventory/<node>` を更新する（無変化時は書き込まない）。なおノード失効時（管理者専用ルート `POST /sys/node-identities/{node}/revoke`［Cedar アクション `RevokeNode`］、および失効を包含する管理者専用 `DELETE /sys/nodes/{node}`、[[0111]]・[[0112]]）には、`/sys/nodes/<node>` の有無にかかわらず `revoked = true` 墓石の書き込みと同一の `Txn` 内で `/sys/nodes/<node>`（存在時）・`/sys/node-inventory/<node>`・`/sys/node-health/<node>` が削除される。

4. **`work.nayutar/unit` スキーマの拡張（`status/ips` と `spec/imagePullSecrets`）と所有スコープの拡大。**
   - `core/work/unit.schema.lkal`（スキーマ版上げは [[0120]] に従う）の `status` に任意欄 **`ips`**（`.list` of `.string`、`min-items = 1`、`max-items = 2`、`unique = true`）を追加する。**アドレス族あたりの IP 上限は IPv4 最大 1 件・IPv6 最大 1 件（合計 1〜2 件、同一アドレス族の重複禁止）**に固定し、要素は CIDR プレフィックスを除いた正準 `netip.Addr` 文字列（IPv4 先頭・IPv6 後続）とする。CNI 割り当て前およびティアダウン後は欄自体を省略する。
   - [[0098]] の `NodeUnitStatusScope`（`core/work/nodestatus.go:55-63` の `nodeStatusOwnedPaths` および `core/controller/scope.go:672-682`）に **`status/ips`** を追加する。ノード所有の `unit` ステータスパスの正準列挙集合は、既存パス（`status/observedGeneration`・`status/phase`・`status/assignedNode`・`status/restartCount`・`status/lastExitCode`・`status/containers`・`status/condition/Ready`）に本 ADR の **`status/ips`** および 0119 の `status/initContainers` を加えた一覧とする（序数で参照しない）。`unit-placement` の `status/condition/Scheduled`・`status/condition/Evicted` および `workload` コントローラのスコープとの非重複不変条件（`ScopesDisjoint == true`）を維持する。
   - `core/work/unit.schema.lkal`（`root/spec`）および `core/work/workload.schema.lkal` の `def "unit-template"`（ならびに 0119 の `job.schema.lkal` テンプレート）に任意欄 **`imagePullSecrets`**（`.list` of `.string`、`min-items = 1`、`max-items = 16`、`unique = true`、要素文法は `spec/refs` キーと同一の `1..253` 文字 `[A-Za-z0-9._-]+`）を追加し、`key-ref` で同一オブジェクトの `spec/refs` キーへ束縛する。これにより書き込み時に [[0010]]・[[0026]] の存在確認・Cedar `Reference` 認可・逆参照索引がそのまま強制される。
     - **`key-ref` 配置先と LKAL v0.3 構文**：`core/work/workload.schema.lkal:317-443` では `refs` が `def "unit-template"` の外側（`root/spec/refs`）にあり、`core/work/schemas.go:139,175-220`（`compileUnitTemplateSubschema`）が `def "unit-template"` を単独コンパイルするため、`def "unit-template"` 内には `to = "refs"` の `key-ref` を置かない（`L606` で `init()` が失敗する）。代わりに **`root/spec`** に `key-ref "image-pull-secrets"` を置く（`imagePullSecrets` は `.list` of `.string` であり、LKAL v0.3 では `*` が `.map` 専用のため `/*` を付けると `L606` になることから、`workload.schema.lkal:395-406` と同様に `workload.schema.lkal`・`job.schema.lkal` では `from = "template/imagePullSecrets", to = "refs"`、`unit.schema.lkal` では `from = "imagePullSecrets", to = "refs"` とする）。
     - **参照先 kind の限定検査**：`spec/refs` の `targets` は `[&secret, &configmap]` であり `key-ref` のみでは `&configmap` を排除できないため、`ValidateUnitSpec`・`ValidateWorkloadSpec`（および 0119 の `ValidateJobSpec`）が `imagePullSecrets` の全参照先 kind が `core/secret` であることを fail-closed 検査し、`&configmap` を拒否する。
     - **`core/node/node.schema.lkal`**：ノード設定の `def "unit"` は `refs` 欄を持たないため、`refs` を対象とする `key-ref` を一切含めない。
   - これに合わせ、`work.WorkloadUnitScope()`（`core/work/schemas.go:159-171` の既存 11 規則）へ **`spec/imagePullSecrets`** の所有規則を追加する（序数で参照せずパス名で管理し、0115 の `meta/labels`・0117 の `spec/volumes`・0119 の `spec/initContainers`・0121 の `spec/placementGroup` と合わせて `ScopesDisjoint` を維持する）。

5. **ノード制限（Node Restriction）およびノードローカル非衝突識別子（ドット付き `unit` 名の扱いを含む）。**
   - **主体別書き込み・読み取り境界（全表は [[0112]] が所有する）**：
     - `lk-node`（X.509 SVID `spiffe://<trust-domain>/node/<nodeName>`、`lk-gate` の `ScopeResolver` が写像する所有権 `ActorID = "node:<nodeName>"`、[[0093]]・[[0111]]・[[0112]]）が行える操作は [[0112]] のノード制限表の範囲に厳密限定される：
       - **`PUT /sys/nodes/{node}`（作成専用［create-only］、自ノード `{node} == <selfNode>` のみ）**：管理者はノードを直接登録せず、[[0111]] の join token を発行する。登録を含む `Nayutar::Node` 主体の**全書き込み `Txn`**（`PUT /sys/nodes/{node}`・`PUT /sys/node-inventory/{node}`・`PATCH /sys/node-health/{node}`・`work.nayutar/unit` および `storage.nayutar/volume` のノード所有 `PatchStatus`・自己更新 `POST /sys/csr`）は [[0111]]・[[0112]] のブートストラップ束縛（`/sys/node-identities/<node>` が存在し `revoked == false` かつ提示 X.509 証明書シリアルが `{activeSerialHex, previousSerialHex}` に含まれ、`Txn` 自体に `ModRev(/sys/node-identities/<node>)` 比較を含めてシリアル検査と書き込みの間の失効競合を遮断し、失効またはシリアル外れ時は開いている `Nayutar::Node` watch／ストリームも即遮断する）に服する。ノード失効は管理者専用ルート **`POST /sys/node-identities/{node}/revoke`**（Cedar アクション `RevokeNode`；`/sys/nodes/<node>` の有無にかかわらず `revoked = true` 墓石を書き込み、同一 `Txn` で `/sys/nodes/<node>`（存在時）・`/sys/node-inventory/<node>`・`/sys/node-health/<node>` を削除する）で行い、管理者専用の `DELETE /sys/nodes/{node}` も失効を包含する。失効済み識別子は新規 join token 発行まで登録・更新・全ルート利用とも拒否される。`state`・`since`・`evictable`・既存登録の `topology` の変更権限は一切持たず、既存キーへの `PUT` は `409 Conflict`（`liveness.ErrExists`）を返し、他ノード指定は `403 Forbidden` とする。確定遷移は **`lk-live`** のみが `lk-gate` の `/sys/nodes/{node}/transition` 経由で CAS 書き込みする。
       - 自ノードの `/sys/node-health/{node}`（`devices`・`links` の確定遷移および `network.appliedRev` の更新のみ、`cordon` の設定・解除は `403 Forbidden`）および `/sys/node-inventory/{node}` の更新。
       - `GET /sys/nodes/{node}/units?watch=true` による自ノード配置済み `unit` のクロステナント監視、および `GET /sys/nodes/{node}/volumes?watch=true` による自ノード束縛済み `storage.nayutar/volume`（`spec/binding/node == <selfNode>`）のクロステナント監視（アクティブ `unit` 0 件テナントの再起動後 `.releasing` 回収用、0117・[[0112]] §6）。
       - 自ノード配置済み `unit` が `ref/` 逆参照で参照する名前付き `core/secret`・`core/configmap` および **`work.nayutar/placementgroup`**（0121 の Gang 起動ゲート G-3 用、[[0112]] §6 の名前指定 `Get`・単体 `Watch`）、`spec/binding/node == <selfNode>` の `storage.nayutar/volume` の `Get`・ノード限定 `Watch`・ノード所有ステータス `PatchStatus`（0117、[[0112]] §6）、自ノードに配置済み `unit` を持つテナントの `net.nayutar/endpoints`・`net.nayutar/service`・`net.nayutar/networkpolicy` の `Get`/`Watch`、ならびに後続の 0124 が定める `/sys/tenant-networks/*`・`/sys/subnet-leases/*`、読取専用 `/sys/node-inventory/*`（0124 のピアアンダーレイ `underlay.{v4, v6, wgPublicKey, wgListenPort}` 取得および [[0024]] 決定 4 の中継 ping 先 `livenessAddress` 解決）、および死活リスナでのピア証明書シリアル検証に用いる `/sys/node-identities/*`（`lk-gate` の watch キャッシュ由来、[[0112]] 準拠）の読み取り。
       - 自ノード配置済み `unit` のノード所有ステータスパスに対する 4 `OpTest` フェンス付き `PATCH .../status`（[[0098]]）。
       - 上記以外はすべて `403 Forbidden`。
   - **ノードローカル・マルチテナント非衝突識別子とドット付き `unit` 名の検証**：
     - `keyspace.ValidateName`（`core/store/keyspace/validate.go:91-94`）はドットを含む DNS サブドメインを許し、`workload` の `meta/name` は 59 バイト上限（`core/work/workload.schema.lkal:413-416`、[[0071]]・[[0088]]）により導出される全子 `unit` 名 `<workload>-<index>` が 63 バイト以内に収まり、単独 `unit` も `core/work/bridge.go:21,71-73` の `maxNodeUnitIDLen = 63` で 63 バイト以内に制限される（連続ドット `..` は空要素として `ValidateName` が拒否）。
     - 異なるテナントの同名 `unit`、ドット付き `unit` 名（例：`app.v1-0`）、および削除再作成・再配置エポック間の衝突を構造的に防ぐため、デーモン内部のサンドボックス識別子を `SandboxID(tenant, unitName, unitUID, placementEpoch) = "u-" + hex(sha256(tenant + "\x00" + unitName + "\x00" + unitUID + "\x00" + decimal(placementEpoch))[:12])`（26 バイト、小文字英数字と `-` のみでドットを含まない）と定める。
     - `netns` 名（`core/node/netns/validate.go:18-37` の `netns.ValidateName`、1〜63 バイト）、CNI `ContainerID`（CNI `bridge` の `veth` 名生成入力）、`node.ContainerID`（`core/node/interfaces.go:49-64`、54 バイト上限）、および `<stateDir>` 配下の全ユニット別パスはすべて `SandboxID` を使うため、ドット付き `unit` 名であっても `netns`・`veth`・コンテナ ID・ファイルパスと一切衝突しない。
     - containerd 名前空間はテナントごとに `<containerd.namespace>-<hex(sha256(tenant)[:8])>` へ分離する（最大 63 バイト以内）。すべてのコンテナにランタイム非依存ラベル `nayutar.io/managed-by = "nayutar-node"`・`nayutar.io/node-name`・`nayutar.io/tenant`・`nayutar.io/unit-name`・`nayutar.io/unit-uid`・`nayutar.io/placement-epoch`・`nayutar.io/unit-generation`・`nayutar.io/unit-id`（= `SandboxID`）を付与する。

### 2. 起動・登録・`lk-live` への心拍・健全性および在庫報告

1. **起動前検査と SVID ブートストラップ**：
   - `cmd/lk-node` は設定読込および一切のカーネル・ネットワーク副作用の前に `node.CheckCgroupV2(cgroup.OSProbe())`（`cmd/lk-node/main.go:50`）を実行し、失敗時は終了コード `1` で即終了する（[[0089]]）。
   - `core/node/node.schema.lkal` による `node.lkal` 検証（`hostPorts.allowedRanges` と自ノード全リスナ［`network.wireguard.listenPort`/UDP、`liveness.listenAddr`/TCP、`logs.listenAddr`/TCP、`healthListen.addr`/TCP、テナント別 DNS ポート `53`/UDP・TCP］との同プロトコル重複拒否、`network.uplink`［省略時はデフォルト経路インターフェース］上の構成済みアドレス族ごとの主グローバルアドレス検証、`network.wireguard.peerStaleTimeoutMs` の上下限 `5000..600000` 検証を含む；クラスタ設定である `subnetReclaimQuarantineMs`・`driftMargin` との起動時交差検証は行わない；いずれも違反時は終了コード `2` で fail-closed 終了）と `sim.NewRootedDisk(cfg.Node.StateDir)` の初期化後、[[0111]] に従い `<stateDir>/pki/` の既存 X.509 SVID を検証・読み込みするか、不在時に `joinTokenPath` のワンタイムトークンで `lk-gate` の `bootstrapListen`（`/sys/bootstrap/node`）から内蔵 CA 発行の初回 SVID を取得してバックグラウンド自動ローテーションを開始する。SVID の `<nodeName>` と `cfg.Node.Name` の不一致は起動エラーで拒否する。
2. **ノード登録（作成専用・ブートストラップ束縛）・`lk-live` へのソフトステート心拍・専用死活リスナ・健全性／在庫報告**：
   - **作成専用ノード登録（`PUT /sys/nodes/{node}`）**：管理者はノードを登録せず join token を発行するのみとする（[[0111]]）。`lk-gate` の `PUT /sys/nodes/{node}` は自ノード `Nayutar::Node` のみ・作成専用（create-only）とし、かつ [[0111]]・[[0112]] に従い `/sys/node-identities/<node>` が未失効（`revoked == false`）で提示証明書シリアルが `{activeSerialHex, previousSerialHex}` に一致することを検査したうえで、**登録 `Txn` 自体に `ModRev(/sys/node-identities/<node>)` 比較を含めて**検査と作成の間の失効競合を遮断する。失効は管理者専用ルート `POST /sys/node-identities/{node}/revoke`（Cedar `RevokeNode`；`/sys/nodes/<node>` の有無を問わず墓石を書き、同一 `Txn` で `/sys/nodes/<node>`（存在時）・`/sys/node-inventory/<node>`・`/sys/node-health/<node>` を削除する。管理者専用の `DELETE /sys/nodes/{node}` も失効を包含する）で行われ、失効済み識別子は新規 join token 発行まで登録・自己更新・全ルート利用とも拒否される。mTLS 接続確立後、再起動時の冪等性を保つため `lk-node` はまず **`GET /sys/nodes/{node}`** を呼び出す。`404 Not Found` であれば **`PUT /sys/nodes/{node}`** で初回登録する（`lk-gate` が `core/liveness.Registry.Register`［`core/liveness/registry.go:65-96`］の `ModRev == 0` 比較付き `Txn` に上記 `ModRev(/sys/node-identities/<node>)` 比較を加えて `state = .pending`・`evictable = false`・`topology`・`since` を作成する）。`200 OK` であれば取得済み `topology` と `cfg.Node.Topology` を比較し、一致していれば登録済みとして先へ進み、不一致なら起動エラーで fail-closed 停止する。初回競合や異なる `topology` での再登録試行等により既存キーに対して `PUT /sys/nodes/{node}` が到達した場合、`core/liveness.Registry.Register` は `liveness.ErrInvalidTopology` ではなく **`liveness.ErrExists`**（`core/liveness/registry.go:91-92`、定義は `core/liveness/record.go:62`）を返し、`lk-gate` は既存レコードを一切変更せず **`409 Conflict`** で拒否する（`409` を受けた `lk-node` は `GET /sys/nodes/{node}` で再読込し、`topology` が一致すれば継続、不一致なら fail-closed 停止する。他ノード宛ては [[0112]] §6 で `403 Forbidden`）。
   - **専用死活リスナ（`liveness.listenAddr`、TLS 1.3 HTTP/2 mTLS）と心拍・間接確認（[[0024]] 決定 4）**：
     - 登録完了直後に `<stateDir>/wireguard/private.key`（モード `0600`、不在時はノードローカルで生成・秘密鍵はノード外非流出、0124）から公開鍵を導出して `/sys/node-inventory/<node>`（`hostPorts.allowedRanges`・`address`・`livenessAddress`・`underlay {v4, v6, wgPublicKey, wgListenPort, peerStaleTimeoutMs}` を含む）を公開し、ログ取得用の `logs.listenAddr` とは独立した**専用死活リスナ `liveness.listenAddr`** を **TLS 1.3 + HTTP/2 mTLS**（`core/wire.ConfigureServer(srv, false)`、h2c 禁止）で起動する。
     - **WireGuard 鍵ローテーションのコミット後昇格と再起動時整合（0124）**：鍵ローテーション時は新秘密鍵をまず `sim.RootedDisk` 経由で `<stateDir>/wireguard/private.key.next`（モード `0600`、`fsync` 済み）へ書き出し、対応する新公開鍵を含む **`PUT /sys/node-inventory/<node>` のコミット成功後にのみ** `private.key.next` を `private.key` へ原子 rename（親ディレクトリ `fsync` 込み）で昇格させる。起動・再起動時に `<stateDir>/wireguard/private.key.next` が残存している場合、`lk-node` は `GET /sys/node-inventory/<node>` の `underlay.wgPublicKey` と `private.key.next` の公開鍵を比較し、**一致すれば `private.key` へ昇格して適用し、不一致または在庫不在であれば `private.key.next` を破棄**する。
     - 死活リスナが受理するピア主体は **`Nayutar::Live`**（`spiffe://<trust-domain>/live/<instance>`：`ping-req` および直接 `ping`）と **`Nayutar::Node`**（`spiffe://<trust-domain>/node/<peer>`：ノード間の中継 `ping` および `ack`）の 2 主体型に厳格限定し、利用者・`lk-gate`・コントローラ・スケジューラ・`unit` を含む他の一切の主体を fail-closed（`403 Forbidden`／TLS 検証拒否）で遮断する。
     - **失効済みノード世代の fail-closed 遮断（シリアル検査・初回同期ゲート）**：再登録されたノード世代は同一の SPIFFE ID `spiffe://<trust-domain>/node/<peer>` を共有するため、Cedar の `forbid` だけでは世代を区別できない。そのため `lk-node` の死活リスナ（`liveness.listenAddr`）は、**`/sys/node-identities` watch キャッシュの初回同期（`sendInitialEvents` ブックマーク完了）が終わるまで一切の `Nayutar::Node` トラフィック（中継 `ping`・`ack`）を fail-closed で拒否する**（`lk-gate`・`lk-live` と同一の初回同期ゲート、[[0111]]・[[0112]]）。初回同期完了後も、`Nayutar::Node` ピアからの要求は、**ピアの X.509 証明書シリアルが `/sys/node-identities` watch キャッシュ上の未失効（`revoked == false`）の `/sys/node-identities/<peer>` 記録の `{activeSerialHex, previousSerialHex}` に一致する場合に限り**受理する（記録不在・`revoked == true`・シリアル不一致はいずれも fail-closed 拒否）。
     - ワイヤ上のメッセージ集合は **`ping`**（`core/liveness.MsgPing`、`core/liveness/engine.go:35`）・**`ping-req`**（`core/liveness.MsgProbeRequest`、`core/liveness/engine.go:31`）・**`ack`**（`core/liveness.MsgAck`、`core/liveness/engine.go:37`）とし、すべて `core/liveness.NodeEngine.Handle`（`core/liveness/engine.go:349-360`）へ接続する。`lk-live`（および `ping-req` を受けて対象ノードへ中継 `ping` を送る `lk-node`）は [[0112]] の許可下で `/sys/node-inventory/*`（`livenessAddress` 等）を読み取って対象ノードの死活リスナアドレスを解決し、中継結果（`MsgProbeResult`、`core/liveness/engine.go:33`）を要求元 `lk-live` へ返す。
     - あわせて `core/liveness.Node`（`core/liveness/node.go:25`・`core/liveness/agent`）により、設定 `liveness.endpoints` に列挙された **`lk-live` レプリカ群のうち Rendezvous Hashing（[[0024]] 決定 3）で選定された 3 台へ**、`heartbeatIntervalMs`（初期値 1 秒）間隔で **TLS 1.3 mTLS HTTP/2** の心拍（`MsgHeartbeat`、`core/liveness/engine.go:25`）を送る（心拍は決して `lk-gate` へ送らない）。
   - **健全性報告と `network.appliedRev` 公開（[[0092]] 決定 2 の条項改訂）**：
     - デバイス・リンク監視プローブが確定遷移を検知したときのみ、`core/nodehealth.Patch`（`core/nodehealth/record.go:96`）の `devices` / `links` 差分を `lk-gate` 経由で `/sys/node-health/<node>` へ送信する（無変化時は送信しない、[[0092]]）。
     - あわせて、[[0092]] 決定 2 の条項改訂として `core/nodehealth/nodehealth.schema.lkal` の `root` に任意レコード **`network`**（`appliedRev`：必須 `.int`、`min = 0`・`max = 9007199254740991`）を追加し、`at-least-one "section"` を `["cordon", "devices", "links", "network"]` へ拡張する（`core/nodehealth.Record`［`core/nodehealth/record.go:79`］および `core/nodehealth.Patch`［`core/nodehealth/record.go:96`］へ `Network` / `SetNetwork` を追加予定；`cordon` は引き続き管理者専有でノードからは `403 Forbidden`）。`lk-node` は `/sys/subnet-leases/*`・`/sys/node-inventory/*`・`/sys/node-identities/*` の変更をローカルの WireGuard ピア・経路および `nftables` 原子的バッチへ完全に適用した直後に、その適用済みストアリビジョンを自ノードの `/sys/node-health/<node>` の **`network.appliedRev`** へ単調非減少で公開する（0124 のサブネットリース回収フェンス条件 (a) の根拠）。
   - **WireGuard ピア・経路の自己フェンス（Self-fence、0124 回収フェンス条件 (b)）**：
     - `lk-node` の `lk-gate` 向けネットワーク watch（`/sys/subnet-leases/*`・`/sys/node-inventory/*`・`/sys/node-identities/*`）で、`sim.Clock` の単調時計上 **`network.wireguard.peerStaleTimeoutMs`** のあいだ正常な watch 進捗（イベントまたはブックマーク、[[0023]]）を一度も観測できなかった場合、`lk-node` は **fail-closed で全リモート WireGuard ピアおよび全リモートリース経路（`dev <wgDev>`）を即座に削除**する（自ノード上の稼働中コンテナとローカルブリッジ通信は維持する）。
     - 自己フェンス発動後は、**`lk-gate` への再接続と `/sys/subnet-leases/*`・`/sys/node-inventory/*`・`/sys/node-identities/*` の完全な再同期（full resync）を完了して最新スナップショットを適用した後のみ**、リモート WireGuard ピアとリモート経路を再追加し、適用完了後の `network.appliedRev` を `/sys/node-health/<node>` へ公開する。二重条件回収フェンス全体（各ノード `M` が `/sys/node-inventory/<M>.underlay.peerStaleTimeoutMs` に公開した値を用いるフェンス (b) の `M.peerStaleTimeoutMs + driftMargin` 判定、最小隔離遅延としての `subnetReclaimQuarantineMs`、および [[0024]] のタイミング仮定に並ぶ有界クロックレートドリフト仮定）は 0124 が所有する。

### 3. 配置 `unit` の監視（Watch）・`410 Gone` 再同期・配置エポックフェンス

1. **mTLS フィルタ付き Watch**：
   - `lk-node` は `lk-gate` のノード配置投影エンドポイント `GET /sys/nodes/{node}/units`（および `?watch=true&fromRev=<rev>&sendInitialEvents=true`、mTLS SVID の `<node>` とパスの一致を [[0112]] で強制）を通じて、全テナントのうち `spec/placement/node == <selfNode>` を満たす `work.nayutar/unit` のみを取得・監視する。ノードに全テナント一覧や他ノード配置 `unit` を列挙させない。
   - サーバ側で対象 `unit` の `spec/placement/node` が他ノードへ移るか `spec/placement` が `Prune` されたとき、当該ノード向けストリームには合成 `DELETE` イベントが配信され、ノードは即座に配置外れを検知する。
2. **`410 Gone` 時の非破壊リリスト（Relist）**：
   - Watch が `410 Gone`（watch キャッシュのコンパクション超過、[[0023]]・[[0029]]）またはストリーム終端エラーを返した場合、稼働中 `unit` を無条件停止せず、一時通信断なら `lastRev + 1` から有界ジッタ付き指数バックオフ（`sim.Clock` + `sim.Rand`）で再接続し、`410 Gone` なら新鮮なスナップショットリビジョン $R_1$ で全件 `List` をやり直す。
   - リリスト結果の配置集合とローカル監督テーブルの差分のみを適用する（継続配置中かつ `(meta/uid, spec/placement/epoch, meta/generation)` 一致の `unit` は一切中断しない）。
3. **配置エポックフェンスと世代更新の直列化**：
   - 監督テーブルの鍵は `(tenant, unitName)` とし、各エントリは現行フェンス `(meta/uid, spec/placement/epoch, meta/generation)` を保持する。
   - 同一 `(tenant, unitName)` で `(meta/uid, spec/placement/epoch)` が変わった場合、または同一配置のまま `meta/generation` が進んだ場合（コンテナの in-place 更新は [[0014]] 決定 5 で行わない）、旧 `Runner` の厳密 LIFO ティアダウン完了を待ってから新フェンスの `Runner` を起動する。
   - `NodeStatusWriter` が `409 Conflict`（非 `meta/revision` の `OpTest` 不一致）・`404 NotFound`・再読込時 `work.ErrNodePlacementLost`（`core/work/nodestatus.go:52`）を受信した場合は、[[0098]] どおり 0 回再試行で即座に当該 `Runner` の LIFO ティアダウンを起動する。

### 4. 複数 `unit` 監督・CNI IP 抽出・ステータス報告

1. **1 `unit` 1 `Runner` と有界並行性**：
   - 配置中の `(tenant, unitName)` ごとに 1 つの `core/node.Runner` と 1 つの `NodeStatusWriter`（`core/work/nodestatus.go` 純粋核＋[[0098]] の 250ms 合流・トークンバケット・RoC 再試行外殻）を起動する。
   - 同時監督数は `supervisor.maxConcurrentUnits` で上限管理し、超過配置はログ警告と `status/condition/Ready = .false`（`reason = "NodeCapacityExceeded"`）を報告する。起動／ティアダウン処理は `supervisor.maxConcurrentOps`、イメージ取得は `supervisor.maxConcurrentPulls` のセマフォで並列度を制限し、バースト起動時にも `lk-live` への心拍ループを飢餓させない。
   - 各 `unit` はコンテナ起動前のゲート手順として次を順に完了する：(a) **ホストポート許可レンジの多層防御検査（0116）**：`spec/containers/*/ports` に `hostPort` が宣言されている場合、`lk-node` は `node.lkal` の `hostPorts.allowedRanges`（任意 `.map`、未指定時は全拒否；起動時に自ノード全リスナとの同プロトコル重複を排除済み）の値群にすべての要求 `(hostPort, protocol)` が包含されることを検査し、1 件でも範囲外であればコンテナを起動せず fail-closed で拒否し `status/condition/Ready = .false`（`reason = "HostPortNotAllowed"`）を `PatchStatus` で報告する（`lk-scheduler`［0121］の `F-hostPort` 事前除外に対する多層防御）、(b) **Gang 起動ゲート G-3（0121）**：`spec/placementGroup` を持つ場合は [[0112]] §6 のノード制限（自ノード配置 `unit` が参照する `work.nayutar/placementgroup` の名前指定 `Get`/`Watch`）の下で対象グループを監視し、**`status/phase == .scheduled` が観測されるまでコンテナを起動しない**（未達の間は `status/phase = .pending`・`status/condition/Ready = .false`［`reason = "WaitingForPlacementGroup"`］の非終端状態のまま待機し、起動前に配置解除・グループ削除・`.rollingBack` 遷移を観測した場合は起動せず即撤去する）、(c) 当該テナントの `nbr-<sha256[:11]>` ブリッジと最新 `netpol` 原子的バッチ（[[0033]]・[[0034]]、および後続の 0124 の WireGuard デバイス構成・`.active` サブネットリース・`dev <wgDev>` 経路設定）が適用済みであることを確認し、`work.ToNodeUnitWithDevices`（`core/work/bridge.go:64`）で変換した `UnitSpec` の `ID` に `SandboxID` を割り当てて実行する。
2. **CNI 1.0.0 結果からのユニット IP 抽出と報告**：
   - `core/node/runner.go` の `RunnerConfig`（`core/node/runner.go:22-31`）へネットワーク準備完了通知コールバック **`OnNetworkReady`**（新規追加）を導入する。
   - `core/node.Runner` は最終 `CNI ADD` の出力 `cniLastResult`（`core/node/runner.go:157`）を `cni.ParseResult`（`core/node/cni/cni.go:140`）で復号し、CNI Spec v1.0.0 に従い `interfaces[ip.Interface].sandbox != ""`（コンテナ `netns` 側インターフェース）に紐づく `ips[].address` を `netip.ParsePrefix` で解析してプレフィックス長を除去・`Unmap()` 正規化する。アドレス族あたり最大 1 件（IPv4 先頭・IPv6 後続、同一アドレス族の重複は fail-closed エラー）へ正規化した 1〜2 件の IP 列を新設の `RunnerConfig.OnNetworkReady` 経由で `NodeStatusWriter` へ渡し、`status/ips` を含むノード所有ステータスパスを 4 `OpTest` フェンス付き `PatchStatus` で報告する。`CNI DEL` 完了後または `PhaseStopped` 到達時は `status/ips` を `OpDel` で消去する。
3. **配置解除時のティアダウン**：
   - Watch の `DELETE` または配置フェンス喪失を受けた `unit` は即座に `Runner` をキャンセルし、[[0031]]・[[0097]] の厳密 LIFO（逆順 `TermTask` → `stopGraceMs` → `KillTask` → 有界再試行付き `DeleteTask` → `DeleteContainer` → 逆順 `DelCNI` → `RemoveNetns`）を完遂する。`PhaseTeardownFailed` に到達した場合は当該 `(tenant, unitName)` を隔離状態として保持し、衝突する再起動を fail-closed で抑止する。

### 5. ログ採取・ローテーション・保持と `lk-gate` 専用 mTLS ログ取得エンドポイント

1. **シム分離型ログシンカによる採取と `cio.NullIO` の置換**：
   - `core/node/containerd/adapter.go:92` の既定 `cio.NullIO` を廃止し、`lk-node` 自身の内部サブコマンド `lk-node _log-sink` を containerd v2.3.7 の `cio.BinaryIO`（`binary://` URI）としてタスクへ接続する。ログシンカは containerd シムの子プロセスとして動作するため、`lk-node` デーモン本体のクラッシュ・再起動中も FIFO 読み取りが途切れず、稼働中コンテナへ `EPIPE` を返さずにログ採取を継続できる。
   - ログ書き込み・ローテーション核は独立パッケージ `core/node/logstore` として実装し、全ファイル I/O を `sim.RootedDisk` と `sim.Clock` 経由で行うことで、単体試験・`nodesim` ではサブプロセスを起動せず決定論的に検証可能とする。
   - 保存パスは決定 1.1 のユニット別パスレイアウト表に従い `<stateDir>/sandboxes/<SandboxID>/logs/<containerName>/` 配下の `current.log` およびローテート済み `rotated-<seq>.log`（単調増加整数）とし、各行は `{timestamp, stream, partialFlag, message}`（RFC 3339 ナノ秒 UTC タイムスタンプ・ストリーム種別 `stdout`/`stderr`・部分行フラグ `F` 完行 / `P` 64 KiB 境界分割・本文文字列）を持つ構造化 NDJSON 行として記録する。
   - **ローテーションと保持**：`current.log` が `logs.maxFileBytes`（既定 10 MiB）に達した時点で原子的に `rotated-<seq>.log` へリネームして新 `current.log` を開き、保持ファイル数が `logs.maxFiles`（既定 5）またはユニット合計サイズが `logs.maxUnitTotalBytes`（既定 256 MiB）を超える場合は最古のローテートファイルから削除する。終了・配置解除済み `unit` はティアダウン時に `resolv.conf`・`projected/`・`volumes/`・`scratch/` を即座に回収する一方、`<stateDir>/sandboxes/<SandboxID>/logs/` のみを `logs.retentionAfterExitMs`（既定 24 時間）の間保持し、期限経過後に定期スイーパが `logs/` と空になった `<stateDir>/sandboxes/<SandboxID>/` を削除する。
2. **ノード上ログ取得エンドポイント（`lk-gate` SVID 限定 mTLS）**：
   - `lk-node` は `logs.listenAddr` に TLS 1.3 + HTTP/2 の mTLS 必須エンドポイント（`core/wire.ConfigureServer(srv, false)`、`core/wire/http2.go:18`、h2c 禁止、`liveness.listenAddr` とは独立）を開き、必須設定 `logs.advertiseAddr`（非ワイルドカード `host:port`）を `/sys/node-inventory/<node>` の **`address`** として公開する。
   - ルート：`GET /v1/t/{tenant}/units/{unit}/containers/{container}/logs`（`{container}` は当該 `unit` の `spec/containers` と `spec/initContainers`［0119］の双方のコンテナ名を受理する）
     - クエリ：`follow`（bool、既定 `false`）・`tailLines`（int `>= 0`、上限 `10000`）・`sinceTime`（RFC 3339 ナノ秒 UTC）・`previous`（bool、直前のコンテナ実行試行ログを読む）・`limitBytes`（int `> 0`、既定 4 MiB、上限 16 MiB）。
     - レスポンス：`application/x-ndjson`（各行 `{timestamp, stream, partialFlag, message}`）。
   - **認証・認可境界および `lk-gate` プロキシ契約（[[0109]]・[[0112]]・0113）**：利用者はログへ直接 `lk-node` に接続せず、常に **`lk-gate` の外部ルート `GET /t/{tenant}/o/work.nayutar/unit/{name}/logs`** を通る。`lk-gate` は利用者に対する Cedar アクション **`GetLogs`**（[[0112]]）を認可し、クエリ `container` が省略された場合は `spec/containers` がちょうど 1 件のときのみそのコンテナ名を既定解決（複数ある場合は `400 Bad Request`；`spec/initContainers` 名は明示指定時に受理）したうえで、`/sys/node-inventory/<node>` の **`address`** へ接続し、`application/x-ndjson` ストリームをそのまま `lk logs`（0113）へパススルー転送する。`lk-node` のログエンドポイントは **`lk-gate` の X.509 SVID（`/gate/<instance>`、[[0111]]）からの要求のみ**を受理し、利用者や他ノードを含む他のすべての主体を `403 Forbidden` で拒否する。パス要素の文法検証と `SandboxID` 解決・`os.Root` によりディレクトリトラバーサルを構造的に遮断する。

### 6. 認証付きイメージ取得（レジストリ pull 限定）とクラッシュ／再起動リカバリ

1. **レジストリ pull 限定、`(*Adapter).Import` の廃止、および Node Restriction 下の資格情報解決**：
   - すべてのコンテナイメージはレジストリからの pull のみを行い、ノードローカルの tarball 取り込みやビルド経路を持たない。
   - **`(*Adapter).Import` の変更**：現行の `core/node/containerd/adapter.go:260` に公開メソッド `func (a *Adapter) Import(ctx context.Context, r io.Reader, opts ...client.ImportOpt) ([]string, error)` が存在し、呼び出し元は実機試験 `core/node/containerd_linux_test.go:497` のみである。レジストリ pull 限定方針に従い、`(*Adapter).Import` を本番パッケージの公開 API から削除（非公開化または削除）し、テスト側のアーカイブ取り込み依存もテスト専用ヘルパまたはローカル試験レジストリからの pull へ移行することで、本番バイナリからローカルアーカイブ取り込み経路を完全に除去する。
   - `unit` の `spec/imagePullSecrets` に参照された `core/secret` は、`lk-node` が自ノード mTLS 主体で `lk-gate` から `GET` する。`lk-gate` は [[0112]]（および 0118）の Node Restriction により「自ノードに現在配置中の `unit` が `spec/refs` で参照する `secret` のみ」読み取りを許可する。
   - 取得した資格情報（ホスト別 `{username, password}` またはベアラートークン）はディスクに一切書かずメモリ上でのみ保持し、containerd v2.3.7 の `docker.NewResolver(docker.ResolverOptions{Hosts: docker.ConfigureDefaultRegistries(docker.WithAuthorizer(docker.NewDockerAuthorizer(docker.WithAuthCreds(...))))})` を `client.WithResolver` として `client.Pull` へ渡し、pull 完了・失敗後に即座にメモリ参照を破棄する。
   - イメージ pull はテナント専用 containerd 名前空間（決定 1.5）へ行うため、他テナントが認証付きで取得したプライベートイメージを無認証で相乗り起動する経路を構造的に遮断する。エラーメッセージおよびログには資格情報を一切出力しない。
2. **デーモン再起動時の containerd 状態からのリカバリ**：
   - 起動時、`lk-node` は `nayutar.io/managed-by = "nayutar-node"` かつ `nayutar.io/node-name == <selfNode>` のラベルを持つ全管理対象テナント名前空間のコンテナ・タスクと、`cni.netnsDir` 配下の管理対象 `netns` を列挙し、`lk-gate` から自ノードの初期配置スナップショット（$R_0$）を取得する。あわせて `<stateDir>/wireguard/private.key.next` が残存していれば、決定 2 の規則どおり `GET /sys/node-inventory/<node>` の公開鍵と照合して一致時は `private.key` へ昇格、不一致時は破棄する。
   - `lk-gate` が一時到達不能なあいだは稼働中コンテナを停止せずバックオフ再接続する（制御面障害でデータプレーンを道連れにしない）。
   - スナップショット取得後、既存サンドボックス `SandboxID` を次の 2 類に分けて処理する。
     1. **配置継続かつ一致**：`(tenant, unitName, unitUID, placementEpoch, unitGeneration)` がスナップショットと完全一致し、全コンテナタスクが `RUNNING` かつ `netns` が存在する場合は、コンテナを停止せず `ctr.Task(ctx, cio.Load(...))`＋`task.Wait` で再接続（re-adopt）し、現在の CNI IP（保存済みまたは netns 照会）とともに監督テーブルへ組み込む。
     2. **配置外れ・不一致・部分作成・ラベル欠損**：[[0097]] の有界再試行付き LIFO 回収（`DeleteTask(WithProcessKill)` → `DeleteContainer(WithSnapshotCleanup)` → 逆順 `DelCNI` → `RemoveNetns`）を実行し、上限超過時は fail-closed に隔離する。

### 7. 兄弟 ADR へのハンドオフ境界

`lk-node` 監督器は各 `Runner` のライフサイクル前後に型付きフック境界のみを提供し、機能本体の設計・スキーマ詳細は各兄弟 ADR へ委ねる（重複定義しない）。

- **0115（テナント別 DNS レスポンダ）**：`lk-node` が報告する `status/ips` を制御面エンドポイント計算の入力とし、`node.lkal` の `dns` 設定に基づいてコンテナ作成フックでテナント別ブリッジのゲートウェイ IP と `options ndots:2` を持つ `/etc/resolv.conf`（決定 1.1 のパスレイアウト表の `resolv.conf`）を注入する。
- **0116（DNAT ポート公開）**：`node.lkal` の `hostPorts.allowedRanges`（任意 `.map`、未指定時は全拒否；起動時に自ノード全リスナとの同プロトコル重複を排除）を `/sys/node-inventory/<node>` へ同形で公開するとともに、範囲外の `hostPort` を持つ `unit` を多層防御で拒否（`status/condition/Ready = .false`、`reason = "HostPortNotAllowed"`）し、`status/ips` 確定および配置解除の通知を `netpol` の原子的 `nft -f -` バッチ生成へ引き渡す。
- **0117（CSI Node クライアント）**：セットアップの `AddCNI` 後・`CreateContainer` 前に `NodeStageVolume` / `NodePublishVolume`（マウント先は決定 1.1 のパスレイアウト表の `volumes/`・`scratch/` およびノード共通の `<stateDir>/volumes/{staged,meta}/<volume-uid>`；`scratch` の `medium = .memory` には `scratch.maxBytes` 上限を適用）、ティアダウンの `DeleteContainer` 後・`DelCNI` 前に `NodeUnpublishVolume` / `NodeUnstageVolume` を差し込むボリュームフックを提供し、`<stateDir>/csi/` と `/sys/node-inventory/<node>` の `csiDrivers` を接続する。
- **0118（Secret / ConfigMap 投影）**：`CreateContainer` 前に決定 1.1 のパスレイアウト表の `projected/` へユニット専用 `tmpfs` をマウントし、Node Restriction 下で取得したファイル・環境変数を投影してティアダウン時にアンマウント・消去する。
- **0119（Probes / Init Containers）**：`Runner` のコンテナ起動前に init コンテナ順次完了フェーズを差し込み、稼働中コンテナに対する readiness / liveness / startup プローブ（ユニット `netns` 内部からの接続）結果を `NodeStatusWriter` の `status/condition/Ready` 射影とコンテナ再起動トリガへ接続する。
- **[[0120]]（SecurityContext / 資源上限）**：`node.lkal` の `securityPolicy` 許可リストと `unit` の cgroup v2 資源要求・上限を `CreateContainer` 時の OCI スペック生成へ適用する。
- **0121（`lk-scheduler` Gang 起動ゲート G-3）**：`spec/placementGroup` を持つ `unit` について、[[0112]] §6 の `ref/` 逆参照スコープ下で `work.nayutar/placementgroup` を単体 `Get`/`Watch` し、`status/phase == .scheduled` が観測されるまでコンテナ起動を抑止する。
- **後続の 0124（ノード間テナントネットワーク）**：本 ADR が所有する `node.lkal` の `network` セクション（`uplink`［デフォルト経路既定］・`wireguard {listenPort, device, peerStaleTimeoutMs}` を含む）・`<stateDir>/wireguard/{private.key, private.key.next}`（モード `0600`、コミット後昇格と再起動時整合）・`/sys/node-inventory/<node>.underlay`（`{v4, v6, wgPublicKey, wgListenPort, peerStaleTimeoutMs}`）・`/sys/node-health/<node>.network.appliedRev` 公開および `peerStaleTimeoutMs` 自己フェンスを接続し、`/sys/tenant-networks/*`・`/sys/subnet-leases/*`・`/sys/node-inventory/*`・`/sys/node-identities/*` の読み取り結果からノード側テナント別ブリッジ・サブネット・WireGuard メッシュ（ピア別 `AllowedIPs`・`dev <wgDev>` 経路・MTU `underlayMTU - 80`）・`<wgDev>` 入口ガード・ピアアンダーレイ遮断・egress SNAT を構成する。

### 8. 保護対象 Lean 仕様への影響と検証オラクル

1. **保護対象 Lean 定義・定理への影響（ユーザー適用要件、[[0042]]）**：
   - **`spec/Nayutar/Esr.lean`（変更あり）**：
     - `nodeUnitStatusScope`（`spec/Nayutar/Esr.lean:507-530`）の `statusPrefixes` に `["status", "ips"]` を追加する。`nodeUnitStatusScope` は `spec/Nayutar/Statements/Esr.lean` のどの保護定理からも参照されず、`spec/Nayutar/Proofs/` および `spec/Nayutar/Drt/Esr.lean:21` のみが使用する。
     - `workloadControllerScope`（`spec/Nayutar/Esr.lean:443-475`）の `ownershipScopes` に `spec/imagePullSecrets` の所有規則を追加する。
     - `spec/Nayutar/Esr.lean` は `spec/Nayutar/Statements/Esr.lean` から推移的に import される保護対象ファイルであり、スコープ定義の変更が影響する保護定理は `spec/Nayutar/Statements/Esr.lean` のうちスコープに言及する次の **5 定理**である：`workload_guarantee`・`placement_guarantee`・`two_layer_composed_core_esr`・`reconcile_workload_in_scope`・`reconcile_placement_in_scope`。
   - **`spec/Nayutar/Keyspace.lean`**：`/sys/node-inventory/<node>` を含む `/sys` キー族 `Family` の変更は [[0109]] に集約する。
   - **`spec/Nayutar/Node.lean` および `spec/Nayutar/Statements/Node.lean`（変更なし）**：本 ADR は `core/node/lifecycle` に新フェーズ・新アクションを追加せず、CNI IP 抽出とデーモン監督を `Runner` 外殻層に閉じるため、`spec/Nayutar/Statements/Node.lean:7-311` の既存 **15 定理**はすべて無変更である。
   - **ユーザー適用境界**：保護対象 Lean ファイル（`spec/Nayutar/Esr.lean`・`spec/Nayutar/Keyspace.lean`・`spec/Nayutar/Statements/`・`spec/comparator.json`）への変更はすべて、対応する Go/DRT 実装に先立ち**ユーザー自身がリポジトリ外パッチから適用**する。エージェントは保護対象ファイルを一切編集しない。
2. **決定論的シミュレーション（`nodesim` + `core/sim/clustersim`）**：
   - `core/node/nodesim` で複数 `Runner` 並行監督・`supervisor.maxConcurrentOps` / `maxConcurrentPulls` 制限・`logstore` ローテーションおよび保持スイープ・再起動時 re-adopt と孤立回収・起動時設定検証（`hostPorts.allowedRanges` と自ノード全リスナ［`network.wireguard.listenPort`/UDP、`liveness.listenAddr`/TCP、`logs.listenAddr`/TCP、`healthListen.addr`/TCP、DNS `53`/UDP・TCP］の同プロトコル重複拒否、`uplink` グローバルアドレス不在時の fail-closed 拒否、`network.wireguard.peerStaleTimeoutMs` の範囲外［`< 5000` または `> 600000`］拒否）・`private.key.next` コミット後昇格および再起動時整合・`peerStaleTimeoutMs` 超過時の自己フェンス（全リモート WireGuard ピア・経路削除と完全再同期後のみの再追加）の障害注入を検証する。
   - `core/sim/clustersim` に常駐 `lk-node` 監督器を統合し、複数テナント複数ユニットの同時収束、`410 Gone` relist 時の非破壊継続、配置エポック更新・削除再作成時の直列ティアダウン、フェンス喪失時の即座停止、ノード再起動時の稼働中ユニット非中断、分断ノードの自己フェンスと `network.appliedRev` 収束、および同一シード 100 回実行の `TraceHash` 完全一致を検証する（`t.Skip` 禁止）。
3. **実 etcd 結合試験（`-tags etcd`）**：
   - 3 メンバー etcd + `lk-gate`（`wire.Handler`）+ `lk-live` 上で `lk-node` が作成専用登録（重複・`topology` 不一致時の `liveness.ErrExists` / `409 Conflict`、`Nayutar::Node` 全書き込み `Txn` での `ModRev(/sys/node-identities/<node>)` 比較、`POST /sys/node-identities/{node}/revoke` による `/sys/nodes/<node>`（存在時）・`/sys/node-inventory/<node>`・`/sys/node-health/<node>` 同時削除と失効墓石拒否を含む）→在庫公開（`hostPorts.allowedRanges` マップ・`address`・`livenessAddress`・`underlay {v4, v6, wgPublicKey, wgListenPort, peerStaleTimeoutMs}`）→`/sys/node-health/<node>` への `network.appliedRev` 公開→`lk-live` への心拍および専用死活リスナでの `ping`/`ping-req`/`ack` 中継（`/sys/node-identities` watch キャッシュ初回同期完了前の `Nayutar::Node` トラフィック fail-closed 拒否、非 `Live`/`Node` 主体拒否、および失効済み／シリアル不一致の `Nayutar::Node` ピア拒否を含む）→Watch→`hostPorts.allowedRanges` 外 `unit` の多層防御拒否（`reason = "HostPortNotAllowed"`）→Gang G-3 起動ゲート（`placementGroup` `status/phase == .scheduled` までコンテナ未起動）→偽ランタイム起動→CNI `Result` パース→`PatchStatus`（`status/ips`・`status/containers`・`status/condition/Ready`）まで収束し、配置解除・エポック変更・`410 Gone`・他ノード偽装拒否・63 バイト超ノード名拒否を検証する。
4. **実 `containerd` 結合試験（`-tags containerd`）**：
   - 前提条件：試験用 `netns` で `net.bridge.bridge-nf-call-iptables=0`（IPv6 時は `net.bridge.bridge-nf-call-ip6tables=0`、`core/netpol.CheckBridgeNetfilter`［`core/netpol/enforcer.go:284-289`］の要件；ホスト側で `br_netfilter` がロードされていると新規 `netns` は `1` で開始する）を設定する。Linux root + 実 `containerd v2.3.7` + `runc` + CNI 上で複数テナント複数ユニットの同時起動、ドット付き `unit` 名、テナント別 containerd 名前空間分離（他テナントへのイメージ不可視を含む）、`cio.BinaryIO` ログ採取・サイズローテーション・`lk-gate` SVID 限定 mTLS ログ取得エンドポイント、および `lk-node` 再起動時の稼働中タスク re-adopt と孤立タスク回収を検証する。
5. **検証コマンド**：
   ```sh
   lkal schema check core/node/node.schema.lkal core/node/inventory.schema.lkal core/nodehealth/nodehealth.schema.lkal core/work/unit.schema.lkal core/work/workload.schema.lkal
   docdag validate && docdag lint --strict
   go test -race ./...
   go test -tags etcd ./core/node/... ./core/wire/... ./core/liveness/... ./core/nodehealth/...
   go test -tags containerd ./core/node/...
   go test ./core/sim/clustersim/...
   (cd spec && lake build)
   go build -o "${TMPDIR:-/tmp}/check-protected-theorems" ./cmd/check-protected-theorems && "${TMPDIR:-/tmp}/check-protected-theorems"
   (cd spec && lake comparator)
   ```

## 根拠（調査結果・出典）

1. **内部不変条件**：
   - **死活ソフトステート原則（[[0008]]・[[0024]]）**：心拍は `lk-live` のメモリ上ソフトステートに留め、`lk-gate` へ送らず、`lk-node` に `/sys/nodes/<node>` の `state` / `evictable` 書込権を与えないことで、ノード自身による `.ready` 偽装と `lk-gate`・ストアへの書き込み増幅を構造的に排除できる。
   - **健全性と死活と在庫の `ModRev` 非結合（[[0092]]）**：`/sys/node-health/<node>` は `devices`/`links` の確定遷移と `network.appliedRev`、`/sys/node-inventory/<node>` は容量・デバイス・CSI・許可ホストポート範囲（`hostPorts.allowedRanges` マップ）・ログ接続エンドポイント（`address`）・専用死活確認エンドポイント（`livenessAddress`）・アンダーレイ情報（`underlay {v4, v6, wgPublicKey, wgListenPort, peerStaleTimeoutMs}`）に分離し、`cordon` を管理者専有とすることで、死活監視への干渉と自己 uncordon を防ぐ。
   - **非重複スコープと 4 `OpTest` 配置フェンス（[[0098]]）**：`status/ips` を加えたノード所有ステータスパス群は `unit-placement` の `Scheduled`/`Evicted` と互いに素であり、`meta/uid`・`spec/placement/node`・`spec/placement/epoch` の原子的検査により、分断・遅延ノードからの古いステータス上書きを防げる。
   - **テナント最上位隔離（[[0006]]・[[0033]]・[[0034]]）**：ドットを含まない 26 バイトの `SandboxID` による `netns` / CNI / コンテナ ID / `<stateDir>` パス隔離とテナント別 containerd 名前空間により、同名・ドット付きユニット衝突およびプライベートイメージキャッシュのテナント間漏洩を構造で防ぐ。
2. **一次情報（外部仕様・実装）**：
   - **containerd v2.3.7 `pkg/cio`**（`BinaryIO` によるシム子プロセスへのログ転送と、`Load` によるコピー起動なしの既存タスク IO 読み込み）：`https://github.com/containerd/containerd/blob/v2.3.7/pkg/cio/io.go`
   - **containerd v2.3.7 `core/remotes/docker`**（`NewResolver`・`ConfigureDefaultRegistries`・`NewDockerAuthorizer`・`WithAuthCreds` によるレジストリ認証付き pull）：`https://github.com/containerd/containerd/blob/v2.3.7/core/remotes/docker/resolver.go` および `https://github.com/containerd/containerd/blob/v2.3.7/core/remotes/docker/authorizer.go`
   - **CNI Specification v1.0.0**（`Result` JSON における `interfaces[].sandbox` と `ips[].address` / `ips[].interface` の対応規約）：`https://github.com/containernetworking/cni/blob/spec-v1.0.0/SPEC.md`
   - **Kubernetes Logging Architecture**（ノードローカルでのサイズ上限・世代上限によるログローテーションとディスク枯渇防止の設計根拠）：`https://kubernetes.io/docs/concepts/cluster-administration/logging/`
   - **Linux `rtnetlink(7)`**（`rtm_protocol` において `RTPROT_STATIC` 超過値がカーネル非解釈でユーザーデーモン向けに解放される規定）：`https://man7.org/linux/man-pages/man7/rtnetlink.7.html`
   - **Kubernetes Node Authorization / NodeRestriction**（ノード主体が自ノード配置ワークロードの参照する `Secret` のみを読み取れる最小権限原則）：`https://kubernetes.io/docs/reference/access-authn-authz/node/` および `https://kubernetes.io/docs/reference/access-authn-authz/admission-controllers/#noderestriction`

## 検討した代替案

1. **`lk-node` から `lk-gate` へ心拍を送る案、または `/sys/nodes/<node>` へ `.ready` を直接書き込む案**
   - **棄却理由**：[[0008]]・[[0024]]・[[0109]] の不変条件（心拍を合意ストアに書かず、`lk-live` のソフトステートに留め、`lk-gate` を水平スケール可能なステートレスな状態・信頼ゲートに保つ）に反するうえ、侵害・分断されたノードが自身を `.ready` や `evictable = false` に書き換えられる権限過剰を招く。
2. **別スキーマ `core/node/daemon.schema.lkal` を新設し、単一ユニット設定と 2 本立てにする案**
   - **棄却理由**：`containerd`・`cni`・`runtimes`・`cdi`・`deviceCatalog`・`netpol` の定義が二重管理になり、兄弟 ADR（`dns`・`csi`・`projected`・`securityPolicy`・`network`）の拡張先が分裂する。既存の `core/node/node.schema.lkal` を拡張して単一の `node.lkal` に統合することで設定体系とスキーマ版管理（[[0120]]）を一元化できる。
3. **利用者が直接 `lk-node` のログエンドポイントへ接続して `lk-node` 側で Cedar を評価する案**
   - **棄却理由**：全ノードへ Cedar ポリシー集合と利用者エンティティを配布する必要が生じ、最小権限と攻撃面縮小に反する。利用者に対する `GetLogs` 認可は `lk-gate` に一本化し、`lk-node` は `lk-gate` の SVID のみを受理してプロキシ応答に徹する方が単純かつ安全である。
4. **`cio.LogFile(path)` または `lk-node` インプロセス FIFO 読み取りでログを採取する案**
   - **棄却理由**：`cio.LogFile` は単一ファイルへ無制限追記するだけで `stdout`/`stderr` 分離やサイズベースローテーションを行えず、ノードのディスク枯渇を招く。一方、`lk-node` プロセス内で直接 FIFO を読む方式は、`lk-node` のクラッシュ・再起動瞬間に FIFO の読み手が消滅して稼働中コンテナへ `EPIPE` を発生させるため、無停止リカバリ要件と両立しない。シム分離型の `cio.BinaryIO`（`lk-node _log-sink`）により、ローテーション・ストリーム識別・デーモン再起動耐性を同時に満たす。
5. **単一 containerd 名前空間を全テナントで共有し、起動時のみ `imagePullSecrets` を検証する案**
   - **棄却理由**：テナント A がプライベート認証で pull したイメージが同一名前空間に残ると、テナント B が認証なしで同一タグ／ダイジェストを参照した際にキャッシュ相乗り（Kubernetes で `AlwaysPullImages` を要する既知問題）が起きる。テナント別 containerd 名前空間分離により、テナント間漏洩の遮断とテナント内キャッシュ再利用を両立する。
6. **`lk-node` デーモン再起動時に全既存コンテナを無条件で `ReconcileUnit` 削除して再起動する案**
   - **棄却理由**：ノードエージェントのパッチ更新や一過性クラッシュのたびにステートフルなワークロードが全停止してしまい、運用上の可用性要件を満たせない。ラベル照合と `cio.Load` による一致ユニットの re-adopt と、不一致・孤立ユニットの厳密 LIFO 回収を分離するのが設計上正しい。

## 影響とトレードオフ

- **得るもの**：
  - `lk-node` が単一の `node.lkal` 設定と 1 プロセスで、ノード登録・`lk-live` への心拍・`/sys/node-inventory/<node>` 公開・健全性報告・mTLS フィルタ付き Watch・複数テナント複数ユニット監督・ユニット IP 報告・ローテーション付きログ採取と `lk-gate` 専用 mTLS ログ取得エンドポイント・認証付きイメージ pull・無停止再起動リカバリまでを一貫して担える。
  - DNS（0115）・DNAT（0116）・CSI（0117）・投影（0118）・プローブ／init（0119）・セキュリティコンテキスト／資源上限（[[0120]]）・ノード間ルーティング（後続の 0124）が差し込む明確なライフサイクルおよび設定境界が確定する。
- **失うもの・引き受けるリスク**：
  - コンテナ 1 本ごとに `cio.BinaryIO` ログシンカプロセス（軽量な `lk-node _log-sink`）がシム配下に常駐するため、高密度ノードではプロセス数とメモリ消費を計測・抑制する必要がある（将来の G1 物理性能計測［0082］でオーバーヘッドを実測する）。
  - テナント別 containerd 名前空間により、異なるテナントが同一の公開イメージを使う場合に名前空間ごとの展開スナップショットが独立してディスクを消費する（マルチテナント安全境界を優先する意図的なトレードオフ）。
  - 既存の単一ユニット `-config` 起動に依存する結合試験（`core/k8sdiff` S30 等）および `(*Adapter).Import` を使う実機試験（`core/node/containerd_linux_test.go:497`）は、デーモンモードまたはテスト用レジストリ pull へ移行する作業が発生する。
- **今後の検証ゲート**：
  - 本 ADR の実装は保護対象 Lean パッチのユーザー適用後に `nodesim`・`clustersim`・`-tags etcd`・`-tags containerd` で単体・結合検証したうえで、G1 前結合オラクル（0122）および G1 実機物理オラクル（0082）の前提基盤となる。

## 関連ADR

- [[0001]]：動かさない前提（LKAL・CRI 非使用・検証ゲート）
- [[0006]]・[[0022]]：テナント最上位キー空間・`/sys/` キー空間・`ValidateNode` 文法
- [[0008]]・[[0024]]・[[0091]]：ソフトステート死活監視（`lk-live`）、`/sys/nodes/<node>` 登録簿、階層 `topology`
- [[0010]]・[[0026]]：テナント内 `Ref` 検証と逆参照索引（`imagePullSecrets` の `key-ref` 束縛）
- [[0014]]・[[0031]]・[[0089]]・[[0097]]：containerd v2.3 直接駆動、複数コンテナサンドボックス、cgroup v2 起動前検査、fail-closed ティアダウン
- [[0015]]・[[0032]]：シミュレーション境界 4 IF（`Clock`/`Net`/`Disk`/`Rand`）と `os.Root`（`sim.NewRootedDisk`）
- [[0023]]・[[0029]]：watch キャッシュ（`410 Gone`）・HTTP/2 LKAL-JSON ワイヤ層（`wire.ConfigureServer`）
- [[0033]]・[[0034]]：テナント別ブリッジ、`nftables` 既定拒否とホストガード（[[0034]] 決定 6・7 の改訂は後続の 0124）
- [[0037]]・[[0071]]・[[0088]]・[[0098]]：`work.nayutar/unit`、59 バイト名上限、配置フェンス付き `PatchStatus` と `NodeUnitStatusScope`
- [[0042]]：保護対象 Lean モデルの推移的閉包保護とユーザー適用手順
- [[0092]]：`/sys/node-health/<node>` デバイス・リンク健全性と `cordon`（本 ADR で [[0092]] 決定 2 を条項改訂し任意欄 `network.appliedRev` を追加）
- [[0093]]・[[0109]]・[[0111]]・[[0112]]：SPIFFE 主体・`ActorID` 分離、制御面プロセス構成（`lk-gate`・`lk-live` 等）と `/sys` キー族一覧、内蔵 CA による SVID 発行、mTLS 認証・Cedar 認可（Node Restriction・`GetLogs`）
- [[0120]]：`unit`/`workload`/`node` スキーマ版上げと `securityPolicy`・資源上限
- 後続・兄弟 ADR：0113（`lk logs`）、0115（DNS）、0116（DNAT）、0117（CSI）、0118（投影）、0119（プローブ／init）、0121（`lk-scheduler`）、0122（G1 前結合オラクル）、後続の 0124（ノード間 WireGuard メッシュ・サブネットリース・egress SNAT）
