---
title: 特定 hostIP の hostPort DNAT 規則へ fib daddr type local を義務づけ、sim.Net 経由のローカルアドレス事前検査を fail-closed に強制する
status: accepted
date: 2026-12-13
depends-on: ["0015", "0032", "0033", "0034", "0116"]
---

# 0128: 特定 hostIP の hostPort DNAT 規則へ fib daddr type local を義務づけ、sim.Net 経由のローカルアドレス事前検査を fail-closed に強制する

## コンテキスト

2026-12-13 のレビューにより、受理済み [[0116]] に基づく `hostPort` の `nftables` DNAT 規則生成とノード側事前検査に、非ローカル宛先トラフィックを捕捉し得る欠陥が見つかった。

1. **データプレーン上の欠陥（`core/netpol/nft.go`・[[0116]] 決定 3.1・3.2）**：
   - `writeNatPrerouting`（`core/netpol/nft.go:527-544`）および `writeNatOutput`（`core/netpol/nft.go:558-575`）は、ワイルドカード `hostIP`（`0.0.0.0`・`::`）には `fib daddr type local` を付与している（`core/netpol/nft.go:529,540,561,563,571`）。
   - しかし、特定 `hostIP` を指定した場合の 4 箇所（`writeNatPrerouting` の IPv4 `core/netpol/nft.go:531`・IPv6 `core/netpol/nft.go:542`、`writeNatOutput` の IPv4 `core/netpol/nft.go:566`・IPv6 `core/netpol/nft.go:573`）には **`fib daddr type local` が付いていない**。受理済み [[0116]] 決定 3.1・3.2 のテンプレート自体も特定 `hostIP` 規則で `fib daddr type local` を欠いている。
   - この状態では、ノードに割り当てられていない任意の IP アドレス（外部サービス IP・他ノード IP・別サブネット宛て IP 等）を `hostIP` として DNAT 規則へ載せると、当該ノードを経由して中継されるトラフィック（`nat_prerouting`）やホスト自身から外部へ発する通信（`nat_output`）が、宛先アドレスの自ノード帰属を検査されないままコンテナの `<unitIP>:<containerPort>` へ横取り（DNAT 捕捉）される。
2. **ノード側事前検査の欠陥（`core/hostport`・`core/netpol`・`cmd/lk-node`）**：
   - 現行の `checkHostIPAddr`（`core/hostport/hostport.go:361-393`）は構文・特殊アドレス族（`::ffff:0:0/96`・マルチキャスト・リンクローカル・`::1`・`127.0.0.1` 以外の `127.0.0.0/8`・予約 `0.0.0.0/8`・ブロードキャスト）のみを純粋検査し、テナント CIDR 除外は `ValidateDeployable`（`core/hostport/hostport.go:606-612`）と `cmd/lk-node` の `preflightHostPorts`（`cmd/lk-node/hostports.go:220-228`）に置かれている。
   - いずれの層にも「特定 `hostIP` が自ノードのローカルネットワークインターフェースに実際に割り当てられていること」を検査する処理が存在しない。結果として、`fib daddr type local` のみを後から足しても、存在しない `hostIP` がノード側で黙って受理され、到達不能な死んだ規則が `table inet nayutar` に残留し、将来その IP が別用途でノードへ付与された瞬間に意図せず有効化する危険が残る。
3. **シミュレーション境界の制約（[[0015]]・[[0032]]・`core/boundaries_test.go`）**：
   - `sim.Net`（`core/sim/interfaces.go:202-205`）は現在 `DialContext` と `Listen` のみを持ち、ローカルインターフェースアドレスの取得手段を持たない。
   - `core/boundaries_test.go:231-243,308-314,889` の AST 境界検査は、`core/sim/interfaces.go` 以外の本番コードによる `net.Interfaces`・`net.InterfaceAddrs` の直接呼び出しを禁止している。したがって、ローカルアドレス検査は [[0015]]・[[0032]] の 4 インターフェース境界を通じて決定論的にテスト可能な形で導入しなければならない。

受理済み [[0116]] は既存行を変更できないため、本 ADR は `depends-on` により [[0116]] の該当条項（決定 1・決定 3［3.1・3.2］・決定 7）および [[0032]] の `sim.Net` 境界（決定 2・決定 4）を条項単位で改訂・拡張する。

## 決定

**すべての特定 `hostIP` 向け `hostPort` DNAT 規則へ `fib daddr type local` を必須付与し、あわせて `sim.Net.InterfaceAddrs()` 経由で取得したローカルインターフェースアドレス集合に対する fail-closed なノード側事前検査・配備検査を導入する。** 次の 5 項目はこの 1 つの決定の構成要素である。

### 1. 特定 `hostIP` 向け DNAT 規則への `fib daddr type local` 必須付与（[[0116]] 決定 3.1・3.2 の条項単位改訂）

`core/netpol/nft.go` の `writeNatPrerouting`（`L511-549`）および `writeNatOutput`（`L551-579`）が出力する規則テンプレートを次のとおり改訂する。

1. **`chain nat_prerouting` の特定非ループバック `hostIP` 規則（外部着信・同一テナントヘアピン双方）**：
   - 特定 IPv4 `hostIP`（`core/netpol/nft.go:531` の置換）：
     - 外部着信：`iifname != "nbr-*" [ip saddr != <all-v4> ]ip daddr <hostIP> fib daddr type local <proto> dport <hostPort> dnat ip to <unitIP>:<containerPort>`
     - 同一テナントヘアピン：`iifname "nbr-<sha256(T)[:11]>" ip daddr <hostIP> fib daddr type local <proto> dport <hostPort> dnat ip to <unitIP>:<containerPort>`
   - 特定 IPv6 `hostIP`（`core/netpol/nft.go:542` の置換）：
     - 外部着信：`iifname != "nbr-*" [ip6 saddr != <all-v6> ]ip6 daddr <hostIP> fib daddr type local <proto> dport <hostPort> dnat ip6 to [<unitIPv6>]:<containerPort>`
     - 同一テナントヘアピン：`iifname "nbr-<sha256(T)[:11]>" ip6 daddr <hostIP> fib daddr type local <proto> dport <hostPort> dnat ip6 to [<unitIPv6>]:<containerPort>`
2. **`chain nat_output` の特定 `hostIP` 規則（`127.0.0.1` を含む全特定 IPv4・全特定 IPv6）**：
   - 特定 IPv4 `hostIP`（`127.0.0.1` および非ループバック、`core/netpol/nft.go:566` の置換）：
     - `ip daddr <hostIP> fib daddr type local <proto> dport <hostPort> dnat ip to <unitIP>:<containerPort>`
   - 特定 IPv6 `hostIP`（`core/netpol/nft.go:573` の置換）：
     - `ip6 daddr <hostIP> fib daddr type local <proto> dport <hostPort> dnat ip6 to [<unitIPv6>]:<containerPort>`
   - `127.0.0.1` にも例外を設けず `fib daddr type local` を付与することで、「すべての `hostPort` DNAT 規則はカーネル FIB 上で `local` と判定された宛先に限って発火する」という単一の不変条件を保ち、万一 `lo` に `127.0.0.1` が存在しない異常系でも fail-closed に動作させる。
3. **式の評価順序（`ip(6) daddr <hostIP>` の後ろに `fib daddr type local`）**：
   - 特定 `hostIP` 規則では `ip daddr <hostIP>`（または `ip6 daddr <hostIP>`）を `fib daddr type local` より前に置く。これにより、(a) `table inet` 内でアドレス族依存（`meta nfproto`）が先に確定し、(b) 宛先 IP が一致しない大部分のパケットでカーネル FIB 参照を短絡回避できる。
4. **ワイルドカード形式（`0.0.0.0`・`::`）の維持**：
   - `nat_prerouting`・`nat_output` のワイルドカード規則（`core/netpol/nft.go:527-529,538-540,559-564,569-571`）は、すでに `fib daddr type local` とテナント CIDR・ループバック除外集合を備えているため、そのまま維持する。
   - 空の `HostPortBinding` 集合に対する `RenderNftWithHostPorts` の出力は、従来どおり `RenderNft` とバイト単位で完全一致する。

### 2. `sim.Net` 境界への `InterfaceAddrs` 追加（[[0015]]・[[0032]] 決定 2・4 の拡張）

[[0015]] の 4 インターフェース原則（`Clock`・`Net`・`Disk`・`Rand`）を増やさず、ネットワーク層の外界参照を `sim.Net` に一元化する。

1. **インターフェース拡張（`core/sim/interfaces.go:202-205`）**：
   - `sim.Net` に `InterfaceAddrs() ([]netip.Addr, error)` を追加する。未型付けの `[]net.Addr` ではなく、正規化済み（`Unmap()` 済み・ゾーン無し・`netip.Addr.Compare` 昇順・重複除去済み）の `[]netip.Addr` を返す契約とする。
2. **本番実装 `*realNet`（`core/sim/interfaces.go:207-221`）**：
   - `net.Interfaces()` を呼び出し、`ifi.Flags&net.FlagUp != 0` の管理上 UP なインターフェースのみを対象に `ifi.Addrs()` を取得する（DOWN 状態のインターフェース上のアドレスはローカル到達不能であり事前検査を通さない）。
   - `net.Interfaces()` またはいずれかの `ifi.Addrs()` がエラーを返した場合は黙って飛ばさず即座にエラーを返す（fail-closed）。
   - 各要素から `*net.IPNet`・`*net.IPAddr` の `IP` を取り出し、`netip.AddrFromSlice(ip)` の結果を `.Unmap()` して IPv4 射影表現を純粋な IPv4 へ正規化する（無効値は無視）。最後にソートと重複除去を行って返す。
   - `core/boundaries_test.go:889` の `productionEffectAdapters["core/sim/interfaces.go"].keys` にのみ `"net.Interfaces"` を追加する（型名 `net.Interface` を直接参照せず型推論を用いることで `"net.Interface"` 例外を増やさない）。`core/hostport`・`core/netpol`・`core/node`・`cmd/lk-node` からの直接呼び出しは引き続き AST 検査で全面禁止する。なお、`core/sim/sim_test.go` へ `sim.RealNet().InterfaceAddrs()` の通常試験を足すには、`core/boundaries_test.go:298,340,928` の `TestUntaggedTestsAvoidRealSocketsAndRealTime` 契約に従い `realTimeTestFiles["core/sim/sim_test.go"].keys` へ `"core/sim.RealNet"` を追加する（他パッケージの通常試験での `sim.RealNet` 禁止は維持する）。
3. **シミュレーション実装 `*MemNet`・`*memNetEndpoint`（`core/sim/memnet.go:30-82`）**：
   - `NewMemNet` / `NewMemNetWithClock` の既定ローカルアドレス集合は `[127.0.0.1]` とする（`parseListenAddrLocked`［`core/sim/memnet.go:106-112`］の既定ループバック表現と整合）。
   - 試験・シミュレータ用に `SetLocalAddrs(addrs ...netip.Addr)`（空スライス設定によるループバック欠落再現を含む）・`SetEndpointLocalAddrs(localAddr string, addrs ...netip.Addr)`（複数ノード仮想化時のノード別アドレス設定）・`SetInterfaceAddrsErr(err error)`（プローブ障害の fail-closed 注入）を提供する。いずれも入力の無効値を除外し `.WithZone("").Unmap()` で正規化・ソート・重複除去したうえで防御的コピーを返す。`memNetEndpoint.InterfaceAddrs()` は `SetInterfaceAddrsErr` を尊重しつつ、当該 `localAddr` に `SetEndpointLocalAddrs` が設定されていればその集合（明示的空スライスを含む）を返し、未設定時は親 `MemNet` のローカルアドレス集合へフォールバックする。

### 3. ノード側事前検査と配備検査の fail-closed 強制（[[0116]] 決定 1・3 の補完）

1. **専用番兵エラーの新設（`core/hostport/hostport.go:34-48`）**：
   - **`ErrHostIPNotLocal = errors.New("hostport: host IP is not assigned to a local interface")`** を追加する。制御面での構文・特殊アドレス拒否（`ErrInvalidHostIP`）と区別し、「構文上は妥当なユニキャスト IP だが、当該ノードのローカルインターフェースに割り当てられていない」ことを呼び出し側と試験が明確に識別できるようにする。
2. **純粋核 `checkHostIPAddr` と `ValidateDeployable` の責務境界維持（`core/hostport/hostport.go`）**：
   - `checkHostIPAddr`（`core/hostport/hostport.go:361-393`）および `ValidateHostIP`・`ValidateUnitPorts` は、制御面（配置先ノード未確定の書き込み検証）からも呼ばれるためノード非依存のまま変更しない（テナント CIDR 除外が `ValidateDeployable` に置かれているのと同一の設計境界）。
   - `hostport.ValidateDeployable`（`core/hostport/hostport.go:550-635`）に `localAddrs []netip.Addr` 引数を追加し、あわせて `netpol.HostPortConfig`（`core/netpol/deploy.go:45-49`）へ `LocalAddrs []netip.Addr` フィールドを追加する。
   - `ValidateDeployable` は `localAddrs` の各要素を検査（無効値・ゾーン付き・`Is4In6()` は `len(bindings) == 0` でも `ErrInvalidInput` で拒否；既存の `tenantCIDRs`・`localSubnets`・`allowedRanges` 検査と同一規律）したうえで、各バインディングについて次の順序で fail-closed 検査する：
     1. 既存検査（`checkHostIPAddr`・`checkUnitIPAddr`・アドレス族一致・`allowedRanges`・テナント CIDR 除外・`localSubnets` 包含・同族衝突・件数上限）をすべて維持する。
     2. **`!b.HostIP.IsUnspecified()` のとき（`127.0.0.1` を含む全特定 `hostIP`）**：`b.HostIP` が `localAddrs` に含まれていなければ **`ErrHostIPNotLocal`** で拒否する。`localAddrs` が `nil` または空の場合も当然に含まれないため fail-closed で拒否される（呼び出し側が `LocalAddrs` の設定を忘れても検査を素通りしない）。
     3. **`b.HostIP.IsUnspecified()`（`0.0.0.0`・`::`）のとき**：OS インターフェースに未指定アドレスは割り当てられないため完全一致検査は適用せず、データプレーンの `fib daddr type local` とテナント CIDR・ループバック除外集合に委ねる。
     4. **`len(bindings) == 0` のとき**：`localAddrs` は `nil` または空のままでよく、空バインディング時の `RenderNftWithHostPorts`・`Enforcer.ApplyCompiledWithHostPorts` は既存と同一に成功する。
   - `CheckDeployableWithHostPorts`（`core/netpol/deploy.go:118-201`）は `hp.LocalAddrs` を `hostport.ValidateDeployable` へそのまま渡し、`ErrHostIPNotLocal` を `DeployError{Code: ErrInvalidHostPort, Err: hostport.ErrHostIPNotLocal}` として返す。これにより `RenderNftWithHostPorts` と `Enforcer.ApplyCompiledWithHostPorts` の双方が同一の fail-closed 契約を強制する。
3. **`cmd/lk-node` の起動前事前検査と適用直前再取得（`cmd/lk-node/main.go`・`cmd/lk-node/hostports.go`）**：
   - `defaultDeps()`（`cmd/lk-node/main.go:50-66`）に `net: sim.RealNet()` を設定し、`runFile` で `d.net == nil` の場合も `sim.RealNet()` を既定とする（`disk`・`clock` と同一流儀）。単体試験は `d.net` に `*sim.MemNet` を注入し、実ホストのネットワークインターフェースを一切参照しない。
   - `cfg.Netpol != nil` の経路において `cfg.Unit.Tenant != ""` かつ `hasActiveHostPorts(portSpecs)` が真のとき、`runFile` は `enforcer.ApplyCompiled`（`cmd/lk-node/main.go:309`）および `buildAdapters`（`L319`、`netns`・CNI・コンテナ作成）より前の `preflightHostPorts`（`cmd/lk-node/main.go:283`、`cmd/lk-node/hostports.go:169-231`）の直前で `netImpl.InterfaceAddrs()` を呼び出す（`cfg.Netpol == nil` の `L315` は従来どおり `netpol` 必須エラーで即終了し不要なプローブを行わない）。取得失敗時は即座に fail-closed 終了する。
   - `preflightHostPorts` は既存の純粋・ポリシー検査（`allowedRanges`・`ValidateHostIP`・アドレス族一致・テナント CIDR 除外）を通過した各アクティブ `hostPort` について、正規化後 `hostIP`（空文字列は既定 `"127.0.0.1"`）のうち `!hostIP.IsUnspecified()` なものが取得済み `localAddrs` にすべて含まれることを検査し、欠落時は `HostIPNotLocal: %w`（`hostport.ErrHostIPNotLocal`）で起動を拒否する（これにより `HostPortNotAllowed` や `ErrInvalidHostIP` が `ErrHostIPNotLocal` で覆い隠されない）。
   - さらに `hostPortCNIRunner.Add`（`cmd/lk-node/hostports.go:342-387`）は、`Enforcer.ApplyCompiledWithHostPorts` を呼ぶ直前に `netImpl.InterfaceAddrs()` を再取得して `hpCfg.LocalAddrs` へ渡す。これにより、事前検査から CNI 完了までの TOCTOU 窓でアドレスが消えた場合にも fail-closed で適用を止められる。

### 4. 適用後にローカルアドレスが消失した場合の挙動

1. **データプレーンの即時停止（捕捉窓ゼロ）**：
   - 適用後に `ip addr del`・DHCP リース失効・VIP フェイルオーバー・インターフェース削除（`NETDEV_UNREGISTER`）・IPv6 リンクダウン等で `<hostIP>` が全ローカルインターフェースから消えると、Linux カーネルは FIB の `local` テーブルから該当 `RTN_LOCAL` エントリを即座に削除する（なお Linux の IPv4 弱ホストモデルでは、アドレスを削除しない単なる管理上 `ip link set <dev> down`［`NETDEV_DOWN`］の間は `RTN_LOCAL` が残るが、次回の事前検査・再適用では `net.FlagUp` 検査が fail-closed で拒否する）。
   - FIB から `RTN_LOCAL` が消えた直後の新規パケットから `nat_prerouting`・`nat_output` の `fib daddr type local` が偽となるため、ポーリング遅延や netlink 競合窓なしに DNAT 捕捉が即時停止する。既存の確立済みフローは conntrack エントリに従い接続終了またはタイムアウトまで処理される。
2. **稼働中ユニットの非停止と `rtnetlink` 監視の非導入**：
   - 一過性のリンクフラップ等で稼働中コンテナを連鎖停止させないため、また `core/sim` の外へ OS 固有の常駐 `rtnetlink` 監視スレッドを持ち込まないため、アドレス消失だけで稼働中ユニットを即座に強制終了する機構は導入しない。安全性（非ローカル宛先の非捕捉）はカーネルの `fib daddr type local` が連続的に保証する。
3. **次回再適用での fail-closed 収束と [[0114]] への接続方針**：
   - 現行の単一ユニット版 `cmd/lk-node` では、ユニット再起動や CNI 再実行時に `InterfaceAddrs()` を再取得するため、消失したままの `hostIP` は `ErrHostIPNotLocal` で fail-closed 拒否される。
   - 後続の常駐複数ユニット版 `lk-node`（`proposed` の [[0114]] 側で具体化）では、調整ごとに `sim.Net.InterfaceAddrs()` の最新スナップショットを取得してユニット単位で特定 `hostIP` のローカル存在を検査し、消失ユニットのバインディングのみをノード全体バッチから除外して他ユニットの適用を阻害せず `HostIPNotLocal` として状態報告する接続方針とする。

### 5. 保護対象 Lean ファイルへの影響と検証オラクル（[[0116]] 決定 7 の補完）

1. **ユーザー所有保護ファイルへの影響：なし**：
   - 本 ADR の実装は、ユーザー所有ファイル（`spec/Nayutar/Statements.lean`・`spec/Nayutar/Statements/*`・`spec/Nayutar/Fixture*`・`spec/comparator.json`・`spec/Nayutar/Netpol.lean` ほか `Statements` 推移的 import 閉包内の保護 Lean モデル）を**一切変更しない**。
   - 理由：(a) `spec/Nayutar/Netpol.lean` および `spec/Nayutar/Statements/Netpol.lean`（10 定理）は `Compile`・`Evaluate`・`CompileNft`・`EvalNft` のみをモデル化し、`RenderNft`・NAT チェイン・`CheckDeployable` を範囲外としている（[[0034]] 決定 7・[[0116]] 決定 4・7.1、`core/netpol/AGENTS.md:7,12`）。(b) [[0116]] 決定 7.1 が言及する独立モジュール `spec/Nayutar/HostPort.lean` は現時点で `spec/Nayutar/` に未作成であり、将来の `HostPort.lean`・`Statements/HostPort.lean`・`comparator.json` 追加は [[0116]] 決定 7.1 のユーザー適用範囲に留まる（将来 `validateDeployable` をモデル化する際に `localAddrs` 帰属述語を含めれば整合する）。
2. **必須検証試験・オラクル**：
   - **レンダリングゴールデン・配備検査試験（`core/netpol/hostport_render_test.go`）**：
     - `TestRenderNftWithHostPortsGoldenDualStack` および `TestRenderNftWithHostPortsGoldenSingleFamilyEmptyPeerSet`（IPv4 のみ・IPv6 のみの 2 ケース）を更新し、`nat_prerouting`（外部着信・同一テナントヘアピン双方の IPv4/IPv6）と `nat_output`（`127.0.0.1`・非ループバック IPv4・IPv6）の全特定 `hostIP` 規則に `ip daddr <hostIP> fib daddr type local` / `ip6 daddr <hostIP> fib daddr type local` が出力され、ワイルドカード規則の `fib daddr type local` が維持されることをゴールデン一致で検証する。あわせて `TestRenderNftWithHostPortsDeterministicUnderShuffle`・`TestRenderNftWithHostPortsDeduplicatesHostPortIn`・`TestHostPortDeployableFailClosed`・`TestEnforcerHostPortsAndRouteLocalnet` へ `LocalAddrs` を補う。
     - `LocalAddrs` 未設定（`nil`/空）または特定 `hostIP` 非含有時に `CheckDeployableWithHostPorts`・`RenderNftWithHostPorts`・`Enforcer.ApplyCompiledWithHostPorts` が `DeployError{Code: ErrInvalidHostPort, Err: hostport.ErrHostIPNotLocal}` で fail-closed 拒否し、`NftRunner.ExecBatch` を呼ばないことを検証する。
     - 空バインディング時の `RenderNftWithHostPorts` が `LocalAddrs` なしで `RenderNft` とバイト完全一致することを維持検証する。
   - **純粋核単体試験（`core/hostport/hostport_test.go`）**：
     - `TestValidateDeployable` の既存呼び出し（16 件／17 件境界ケースを含む）へ `localAddrs` を補い、ローカル割り当て済み IPv4/IPv6/`127.0.0.1` の受理、未割り当て IPv4/IPv6/`127.0.0.1` の `ErrHostIPNotLocal` 拒否、ワイルドカード `0.0.0.0`/`::` の受理、`localAddrs` 内不正値（ゾーン付き・`::ffff:0:0/96`・ゼロ値）の `ErrInvalidInput` 拒否（空バインディング時を含む）、およびテナント CIDR 内 IP が `localAddrs` に含まれていても引き続き `ErrInvalidHostIP` で拒否されることを検証する。
   - **シミュレーション境界・AST 境界試験（`core/sim/sim_test.go`・`core/boundaries_test.go`）**：
     - `MemNet.InterfaceAddrs`（既定 `[127.0.0.1]`・`SetLocalAddrs` のソート／重複除去／`Unmap`／ゾーン除去・`SetEndpointLocalAddrs` と未設定時フォールバック・`SetInterfaceAddrsErr` の fail-closed）および `RealNet().InterfaceAddrs`（`realTimeTestFiles["core/sim/sim_test.go"].keys` へ `"core/sim.RealNet"` を追加）の単体試験を追加する。
     - `core/boundaries_test.go` の `TestCoreRoutesExternalEffectsThroughSimInterfaces`・`TestUntaggedTestsAvoidRealSocketsAndRealTime`・`TestEffectCheckClassifiesSnippets` で、`core/sim/interfaces.go` 以外の本番ファイルによる `net.Interfaces`・`net.InterfaceAddrs` 直接呼び出しが拒否されることを検証する。
   - **ノード事前検査・TOCTOU 試験（`cmd/lk-node/hostports_test.go`）**：
     - 既存の非ループバック `hostIP`（`192.0.2.10`）試験（`TestRunMainHostPortsFromWorkUnitSchemaAndRouteLocalnet`・`TestRunMainHostPortsLoopbackAndNonLoopback`）へ `MemNet.SetLocalAddrs` を設定し、`TestRunMainHostPortsFromWorkUnitSchemaAndRouteLocalnet`・`TestRunMainHostPortsSourcePolicy` の DNAT 規則検証文字列を `fib daddr type local` 付きへ更新する。
     - `sim.MemNet` 注入下の `preflightHostPorts`・`runFile` 試験で、(a) 非ローカル `hostIP` が `netpol` 適用・`netns`/CNI/コンテナ作成前に `ErrHostIPNotLocal` で拒否されること、(b) `SetInterfaceAddrsErr` 注入時に fail-closed 拒否されること、(c) 事前検査通過後に `SetLocalAddrs` でアドレスを消すと `hostPortCNIRunner.Add` の再取得で `ApplyCompiledWithHostPorts` が拒否され DNAT バッチが適用されないこと、を検証する。
   - **実カーネル `nftables` 結合試験（`core/netpol/nftables_hostport_linux_test.go`、`//go:build linux && nftables`）**：
     - 実 `netns` 上で `sim.RealNet().InterfaceAddrs()` 相当のローカルアドレスを `HostPortConfig.LocalAddrs` に渡して特定 `hostIP` を適用し、(a) アドレス存在中は到達成功すること、(b) 適用後に `ip addr del` で当該 `hostIP` をインターフェースから削除すると、同じ宛先・ポートへのホスト発／中継トラフィックが即座に DNAT 捕捉されなくなることを実測検証する。
   - 既存の `go test ./...`・`go test -tags "linux nftables" ./core/netpol/...` および回帰ゲートとしての `(cd spec && lake build && lake comparator)` 通過を完了条件とする（`clustersim` は `nftables` を実行せず本変更の影響を受けない）。

## 根拠（調査結果・出典）

- **リポジトリ内の検証済み事実**：
  - `core/netpol/nft.go:527-544,558-575`：ワイルドカード `0.0.0.0`・`::` には `fib daddr type local` が付与されているが、特定 `hostIP` の 4 箇所（`L531,542,566,573`）には欠落している。
  - `core/hostport/hostport.go:361-393,550-635`：`checkHostIPAddr` は純粋なアドレス文法・特殊範囲検査のみを担い、テナント CIDR 除外は `ValidateDeployable`（`L606-612`）および `cmd/lk-node/hostports.go:220-228` の `preflightHostPorts` にある。どちらにもローカルインターフェース帰属検査はない。
  - `core/netpol/deploy.go:45-49,118-201`：`HostPortConfig` はノード局所の制約（`LocalSubnets`・`AllowedRanges`）を受け取る構造であり、`CheckDeployableWithHostPorts` を経由して `RenderNftWithHostPorts`（`core/netpol/nft.go:346`）と `Enforcer.ApplyCompiledWithHostPorts`（`core/netpol/enforcer.go:396`）の双方から呼ばれる。
  - `core/sim/interfaces.go:202-221`・`core/sim/memnet.go:30-112`：`sim.Net` の実装は `*realNet`・`*MemNet`・`*memNetEndpoint` のみであり、`InterfaceAddrs` を未実装。`core/boundaries_test.go:231-243,298,308-314,340,889,928` により `net.Interfaces`・`net.InterfaceAddrs` は `core/sim/interfaces.go` 外の本番コードで禁止され、`sim.RealNet` も通常試験で禁止されている。
  - `spec/Nayutar/Statements.lean:1-12`・`spec/Nayutar/Statements/Netpol.lean:1-87`・`spec/comparator.json:1-129`：`spec/Nayutar/HostPort.lean` は未存在であり、`Netpol` の 10 定理は `RenderNft`・NAT 規則・`CheckDeployable` を含まない。
- **一次資料**：
  - nftables 公式 Wiki *Matching routing information*（`fib` 式によりカーネルの FIB を照会し、`fib daddr type local` で宛先 IP が自ホスト割り当てのローカルアドレスか判定できること、Linux 4.10+ / nftables v0.7+ 対応）：https://wiki.nftables.org/wiki-nftables/index.php/Matching_routing_information
  - Linux カーネル `nft_fib`・FIB 実装（`net/netfilter/nft_fib_inet.c`・`net/ipv4/netfilter/nft_fib_ipv4.c`・`net/ipv6/netfilter/nft_fib_ipv6.c`・`net/ipv4/fib_frontend.c`：`table inet` の `prerouting`/`output` フックで `fib daddr type local` が `iif` 指定なしに IPv4/IPv6 双方の `RTN_LOCAL` を照合すること、および IPv4 のアドレス削除・`NETDEV_UNREGISTER` と単なる管理上 `NETDEV_DOWN` における `RTN_LOCAL` 挙動の差異）：https://git.kernel.org/pub/scm/linux/kernel/git/torvalds/linux.git/tree/net/netfilter/nft_fib_inet.c
  - Go 標準ライブラリ `net.Interfaces`・`net.InterfaceAddrs`（`InterfaceAddrs` はインターフェース帰属・状態フラグを区別しないのに対し、`Interfaces()` + `Interface.Addrs()` はインターフェースごとの `Flags`［`FlagUp` 等］とアドレス一覧を取得できること）：https://pkg.go.dev/net#Interfaces ・ https://pkg.go.dev/net#InterfaceAddrs
  - Go 標準ライブラリ `net/netip.AddrFromSlice`・`Addr.Unmap`（16 バイトの IPv4 射影 `net.IP` スライスは `AddrFromSlice` だけでは IPv6 扱いとなるため、`.Unmap()` で純粋な IPv4 `netip.Addr` へ正規化する必要があること）：https://pkg.go.dev/net/netip#Addr.Unmap

## 検討した代替案

1. **`fib daddr type local` のみ追加し、ノード側のローカルアドレス事前検査を行わない**
   - **不採用の理由**：データプレーン上の非ローカル捕捉は防げるが、誤記や他ノード IP を指定した `unit` がエラーにならず起動し続け、到達不能な死んだ DNAT 規則が `table inet nayutar` に残留する。fail-closed 原則に反し、将来その IP が別用途で当該ノードに付与された瞬間に休眠規則が突然有効化するリスクを残す。
2. **ノード側事前検査のみ行い、`nftables` 規則には `fib daddr type local` を入れない**
   - **不採用の理由**：事前検査から `nft` 適用までの TOCTOU 窓、および適用後に DHCP 失効・VIP フェイルオーバー・NIC 削除等でアドレスが消失した直後から次回再適用までの間に、非ローカル宛先トラフィックを DNAT 捕捉してしまう。カーネル FIB と直結する `fib daddr type local` がなければ捕捉窓をゼロにできない。
3. **`fib daddr type local` の代わりに `fib daddr . iif type local` を使う**
   - **不採用の理由**：`nat_output` フックには受信インターフェース `iif` が存在せず `fib daddr . iif` を統一適用できない。また `nat_prerouting` の同一テナントヘアピン通信は物理 NIC ではなく `iif = nbr-<T>` から到着するため、受信インターフェース固定の条件はヘアピンおよびマルチホーム構成と噛み合わない。`fib daddr type local` は [[0116]] 決定 3.1・3.2 のワイルドカード規則と同一の式であり、`prerouting`・`output` 双方で一貫動作する。
4. **`sim.Net` を拡張せず、`core/netpol` や `cmd/lk-node` で直接 `net.InterfaceAddrs()` を呼ぶか、5 番目の `core/sim` 境界インターフェースを新設する**
   - **不採用の理由**：直接呼び出しは [[0015]]・[[0032]] および `core/boundaries_test.go` の境界強制に反し、単体試験が実行ホストの実 NIC 構成に依存して決定論性を失う。また 5 番目の境界インターフェース新設は [[0015]] 決定 1 の 4 インターフェース構成を不必要に増やす（`sim.Net` の実装は `*realNet`・`*MemNet`・`*memNetEndpoint` のみであり、`InterfaceAddrs()` の追加は既存コードへの破壊的影響が最小である）。
5. **`net.Interfaces()` ではなく `net.InterfaceAddrs()` で実装する**
   - **不採用の理由**：`net.InterfaceAddrs()` はインターフェースごとの `net.FlagUp` 状態を判別できないため、管理上 DOWN 状態のインターフェースに残るアドレスまで「ローカル有効」と誤認し得る。`net.Interfaces()` で `FlagUp` を確認してから `ifi.Addrs()` を集める方がカーネル FIB の実態に近い。
6. **適用後のアドレス消失を検知するために常駐 `rtnetlink` 監視ゴルーチンを導入して稼働中ユニットを即座に停止する**
   - **不採用の理由**：Linux 固有の `rtnetlink` 監視は `core/sim` 境界の複雑化を招くうえ、一過性の NIC フラップで正常稼働中のコンテナ群を連鎖停止させる可用性リスクがある。データプレーン安全性は `fib daddr type local` が即時保証するため、アドレス消失の可視化と規則除去は [[0114]] の定期・イベント駆動調整へ委ねる方が安全かつ簡潔である。

## 影響とトレードオフ

- **得るもの**：
  - 特定 `hostIP` に対する非ローカル宛先トラフィック（中継トラフィック・ホスト発外部通信）の DNAT 横取りを、カーネル FIB 照合（`fib daddr type local`）とノード側 fail-closed 事前／配備検査の二層防御で完全に塞ぐ。
  - アドレスが適用後に消失しても、ポーリング遅延ゼロで DNAT が自動無効化される。
  - ローカルインターフェースアドレス参照が `sim.Net` に閉じるため、単体試験とシミュレーションの決定論性および `core/boundaries_test.go` の AST 強制が完全に保たれる。
  - 既存の保護対象 Lean ファイル（`Statements`・`comparator.json`・`Netpol.lean`）を一切変更せずに実装・検証できる。
- **失うもの・引き受けるリスク**：
  - `netpol.HostPortConfig` に `LocalAddrs`、および `hostport.ValidateDeployable` に `localAddrs` 引数が加わるため、既存のテスト・呼び出し元（`core/netpol/hostport_render_test.go` の 2 本のゴールデン試験と配備・Enforcer 試験、`core/netpol/nftables_hostport_linux_test.go`、`core/hostport/hostport_test.go`、`cmd/lk-node/hostports_test.go` の非ループバック `hostIP` 試験と規則文字列検証）を更新する必要がある。
  - `sim.Net.InterfaceAddrs()` は管理上 UP なインターフェースへ明示割り当てされたアドレスのみを返すため、インターフェース未割り当ての AnyIP ローカル経路（`ip route add local ...`）上の特定 `hostIP` は事前検査で fail-closed 拒否される（明示割り当てアドレスに限定する意図的トレードオフ）。
  - `nat_prerouting`・`nat_output` の特定 `hostIP` 一致パケットごとにカーネル FIB 参照が 1 回増えるが、`ip(6) daddr <hostIP>` の後ろに配置するため非一致トラフィックへの追加コストは発生しない。
  - 現行の単一ユニット版 `cmd/lk-node`（常駐調整ループ導入前）では、適用後に `hostIP` が消失しても `fib daddr type local` により横取りは起きない一方、ユニット終了または再起動まで休眠状態の規則が `table inet nayutar` に残る。仮に稼働中に同一 IP が自ノードへ再付与された場合は再び有効になる（同一ノードのリンクフラップ復旧としては許容され、当該 `(hostIP, hostPort, proto)` 自体は Cedar `BindHostPort`・`allowedRanges`・`/sys/host-ports` で認可済みである）。常駐デーモン版 [[0114]] のユニット別除外調整で休眠規則の残留も解消する。
  - `lk-scheduler`（配置選定）は各ノードの個別割り当て IP 一覧を `/sys/node-inventory/` にまだ持たないため、非ローカル特定 `hostIP` の最終拒否点は引き続きノード側事前検査である。将来スケジューラ側でも事前除外が必要になった場合は別 ADR で `/sys/node-inventory/` スキーマを拡張する。

## 関連ADR

- [[0116]]：`hostPort` の `nftables` DNAT 規則テンプレートとノード配備検査を定めた受理済み ADR（本 ADR が `depends-on` により決定 1・決定 3［3.1・3.2］・決定 7 を条項単位で改訂する）。
- [[0015]]：すべての外界作用を 4 インターフェース（`Clock`・`Net`・`Disk`・`Rand`）経由に限定する原則（`depends-on` 対象）。
- [[0032]]：`core/sim` の `Net` インターフェース・`MemNet` および `core/boundaries_test.go` による AST 境界強制を定めた ADR（本 ADR で `sim.Net.InterfaceAddrs` を拡張、`depends-on` 対象）。
- [[0033]]：`core/netpol` の原子的 `nft -f -` バッチ適用と `Enforcer` を定めた ADR（`depends-on` 対象）。
- [[0034]]：`core/netpol` の `CheckDeployable` および `Netpol.lean` 外側の `RenderNft` 層を定めた ADR（`depends-on` 対象）。
- [[0114]]：常駐複数ユニット版 `lk-node` デーモン（適用後アドレス消失時のユニット別バインディング除外と `Ready = .false` / `reason = "HostIPNotLocal"` 報告の接続先。`proposed` のため `depends-on` には含めず本文参照のみ）。
