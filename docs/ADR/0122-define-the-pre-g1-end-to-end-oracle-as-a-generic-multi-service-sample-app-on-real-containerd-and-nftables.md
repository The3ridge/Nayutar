---
title: 実 containerd と nftables 上の汎用マルチサービス標本アプリを G1 前の結合オラクルとして定め、外部業務アプリの宣言をリポジトリ外に分離する
status: proposed
date: 2026-12-08
depends-on: ["0001", "0008", "0018", "0024", "0031", "0033", "0034", "0048", "0082", "0092", "0097", "0098", "0109", "0110", "0111", "0112", "0113", "0114", "0115", "0116", "0117", "0118", "0119", "0120", "0121", "0124"]
---

# 0122: 実 containerd と nftables 上の汎用マルチサービス標本アプリを G1 前の結合オラクルとして定め、外部業務アプリの宣言をリポジトリ外に分離する

## コンテキスト

Nayutar の中核ライブラリ（ストア・watch キャッシュ・葉パス所有権・ワイヤ層・死活監視・ノード健全性・containerd 直接駆動・`nftables` 既定拒否・コントローラ SDK）は単体試験・DRT・`clustersim` で個別に検証されている一方、制御面プロセス群（`lk-gate`・`lk-reconciler`・`lk-scheduler`・`lk-live`、[[0109]]・[[0110]]）・常駐ノードデーモン（`lk-node`、[[0114]]）・`lk` CLI（[[0113]]）および DNS（[[0115]]）・ホストポート DNAT（[[0116]]）・CSI ボリュームと `scratch`（[[0117]]）・Secret 投影と保存時暗号化（[[0118]]）・プローブ／ジョブ／依存順序（[[0119]]）・セキュリティコンテキストと cgroup v2 制限（[[0120]]）・スケジューラ（[[0121]]）・2 ノード間の WireGuard メッシュ型テナントネットワーク（[[0124]]）を一気通貫で実 Linux カーネル上に結合して動かす機械判定オラクルがまだ存在しない。

また、[[0001]] の前提 6・7 により、すべての進捗は機械判定可能なオラクルで外から確かめられる形にしなければならず、どの途中段階も製品として完結させない。さらに G0（[[0018]]・[[0048]]）と G1（実機 100 ノード＋模擬 10,000 ノード、[[0082]] の実機物理オラクル）の間にある「実 Linux ホスト上で全プロセス（`lk-gate` 冗長・`lk-live` 3 体・2 論理ノード構成を含む）が実 `containerd` と実 `nftables` を駆動して複数サービスを安全に動かせるか」という垂直統合の成否を、外部の特定製品・業務アプリケーションに引きずられない汎用的な標本で客観判定する必要がある。

## 決定

> 本決定は設計（`proposed`）であり、以下に示す `examples/e2e-sample/` 宣言群・`scripts/e2e/run-sample-app.sh`・専用 CI ワークフロー `.github/workflows/e2e-sample-app.yml`（ジョブ `e2e-sample-app`）はいずれも未実装である。

### 1. 標本アプリケーションのデータ構成・リポジトリ境界・所有主体

1. **汎用マルチサービス標本アプリケーションを Nayutar リポジトリの `examples/e2e-sample/`（新規追加）に LKAL のみで保持する。**
   - すべてのクラスタ構成・ワークロード宣言・ネットワークポリシー・サービス・ボリューム定義は LKAL（`.lkal`）で記述し、人間が書く面に YAML を一切置かない（[[0001]] 前提 3）。全ファイルは埋め込みスキーマおよび `lkal check` / `lkal fmt -l` の検証対象とする。
   - **イメージは公開 OCI レジストリからの pull のみ**（ダイジェスト固定 `sha256:...`）とし、ローカル tarball `Import` や認証付き非公開レジストリ資格情報・プライベートホスト名・秘密鍵をリポジトリ内に一切含めない（レジストリ限定方針および認証付き pull の単体結合検証は [[0114]] に従う）。
   - 標本アプリ内のワークロード・サービス・ボリューム名はすべて汎用名（`db`・`db-data`・`db-migrate`・`api`・`web`・`net-probe`）とし、特定の商用製品・実在アプリケーション名を Nayutar ワークロードとして一切名乗らない。
2. **外部の第三者・業務アプリケーション宣言は Nayutar リポジトリに置かない。**
   - 本オラクルを動機づけた多コンテナ構成の第三者アプリケーション宣言やその固有設定は、そのアプリケーション自身の独立したリポジトリに保持する。Nayutar リポジトリは特定の外部アプリに依存せず、制御面・ノード基盤の機能を網羅する最小の汎用標本アプリだけを所有する。
3. **2 テナント構成と全リソース・主体（`ActorID`）所有権**：
   - 標本オラクルは 2 つの独立したテナントを作成し、各テナントへクラスタ横断 CIDR（`/sys/tenant-networks/<tenant>`、[[0124]]）を割り当てる。
     - **`sample-app`**：標本アプリケーション本体を実行するテナント（`intraTenant = .allow`、外部宛先への明示的 `egress` 許可ルール 1 件、`probe-other` との越境は既定拒否、ホスト公開ポート DNAT 1 件）。
     - **`probe-other`**：テナント間隔離・認可拒否・egress 拒否時 DNS `REFUSED` を実証するための陰性対照テナント（`intraTenant = .allow` のみ、外部 `egress` ルールなし＝egress 既定拒否、`sample-app` との間の許可ルールもなし）。
   - `sample-app` テナント配下に `lk apply`（適用主体 `user:<user>`、[[0111]]・[[0113]]）が宣言する LKAL オブジェクト群は次のとおりとする（各 `unit` の `spec/placement/**` は `lk-scheduler`［`controller:unit-placement`、[[0121]]］、ノード所有の正準 9 ステータスパス［`status/observedGeneration`・`status/phase`・`status/assignedNode`・`status/restartCount`・`status/lastExitCode`・`status/containers`・`status/condition/Ready`・`status/ips`・`status/initContainers`、[[0098]]・[[0114]]・[[0119]]］は `lk-node` が非重複スコープで書き込む）。
     1. **`core/secret`（`db-credentials`）**：実行時にスクリプトが生成する一時テスト用 DB 認証情報を格納する。[[0118]] の `NYTRENC1` 保存時封筒暗号化と Node Restriction（[[0112]]）下の読み取りを経由し、`db` には環境変数、`api` には `tmpfs` 読み取り専用ファイル（例：`/run/secrets/db/password`）として投影する。
     2. **`core/configmap`（`app-config`）**：`api` および `web` が参照する接続先（テナント DNS 名 `db`・`api`、[[0115]]）とポート設定を保持する。
     3. **永続ボリューム（`storage.nayutar/volume` `db-data`、[[0117]]）**：第 1 者ノードアドオン `lk-csi-hostpath` 経由で `db` のデータディレクトリへマウントされ、**`spec/binding/node`** によるノード固定配置（`VolumePinConflict` 保護、[[0117]]）でユニット再起動を跨いでデータを保持する。
     4. **一時ボリューム（`scratch`、[[0117]]）**：`readOnlyRootFilesystem = true`（[[0120]]）の下で一時書き込み先を必要とするコンテナ（`db`・`api`・`web`）には、ユニット削除とともに回収されるノード局所ディレクトリ型の **`scratch`** ボリュームを用いる（Kubernetes の `emptyDir` は持ち込まない）。
     5. **1 回限りマイグレーションジョブ（`work.nayutar/job` `db-migrate`、[[0119]]）**：`spec/dependsOn` で `db`（`kind = .workload`, `condition = .ready`）を待ち、起動時にスキーマ作成と初期行の投入を 1 回だけ実行して **`status/condition/Completed`（`state = .true`, `reason = "CompletionsReached"`；`job` には `status/phase` を持たない）** で終了する。
     6. **3 層ワークロード（`work.nayutar/workload`）と `cordon` 順序制御による配置先決定**：
        - Nayutar の既存 ADR 群にはノードアフィニティが存在しないため、配置先の指定は宣言欄ではなく実行スクリプトによる `/sys/node-health/<node>` の **`cordon` / `uncordon` 順序制御**（`lk node cordon` / `lk node uncordon`、[[0092]]・[[0113]]）で行う。具体的には、(a) `node-2` を `cordon` した状態で `db`（`db-data`）・`db-migrate`・`api` を適用して `node-1` へ配置し（`db-data` の `spec/binding/node` が `"node-1"` に確定）、(b) `node-1` を `cordon`・`node-2` を `uncordon` して `web` を適用し `node-2` へ配置した後、(c) `node-1` を `uncordon` して両ノードを配置可能へ戻す。
        - **`db`**：永続ボリューム `db-data`（`spec/binding/node` ピン留め）、`scratch` 一時領域、`db-credentials` 環境変数投影、netns 固定 `DialContext` 経由の readiness / liveness プローブ（[[0119]]）、既定の非特権セキュリティコンテキスト（非 root・読み取り専用ルート FS・全ケーパビリティ剥奪・seccomp）・cgroup v2 資源上限（[[0120]]）。`cordon` 順序制御により `node-1` へ配置する。
        - **`api`**：`db` および `db-migrate` に対する `spec/dependsOn`（[[0119]]）、事前接続確認を行う通常 `init` コンテナ（[[0119]]）、`db-credentials` の `tmpfs` ファイル投影（[[0118]]）、`scratch` 一時領域、テナント DNS 名による `db` 接続、netns 固定 `DialContext` 経由の readiness / liveness プローブ、HTTP の書き込み（`POST`）と読み出し（`GET`）およびプローブ切替エンドポイントを提供する最小汎用 HTTP API コンテナ。`cordon` 順序制御により `node-1` へ配置する。
        - **`web`**：`api` に対する `spec/dependsOn`、`scratch` 一時領域、テナント DNS 名による `api` への転送、netns 固定 `DialContext` 経由の readiness / liveness プローブ、最小汎用フロントエンド／リバースプロキシ。`spec/template/containers/web/ports` で `hostPort` を宣言し（`hostIP` は省略して既定値 `127.0.0.1` を適用、[[0116]]）、`cordon` 順序制御により `node-2` へ配置することで 2 ノード間の同一テナント通信（`node-2` の `web` → `node-1` の `api`、[[0124]]）を主経路に組み込む。
     7. **サービス（`net.nayutar/service`、[[0115]]）**：`db`・`api`・`web` をテナント内ヘッドレスサービスとして登録し、`lk-node` のテナント別 DNS レスポンダ（`ndots:2`・外部 egress 許可テナントのみ域外上流転送、egress 拒否テナントは `REFUSED`、[[0115]]）からノード横断の `endpoints` IP を解決させる。
     8. **ネットワークポリシー（`net.nayutar/networkpolicy`、[[0033]]・[[0034]]・[[0115]]）**：`sample-app` は `intraTenant = .allow` および外部宛先向け `egress` 許可ルール（`direction = .egress`・`peerCIDR`）を持ち、`probe-other` は `intraTenant = .allow` のみ（外部 `egress` ルールなし＝egress 既定拒否）とし、テナント間通信は双方向とも既定拒否とする。
   - `probe-other` テナント配下には、同一ノードおよびノード横断の越境通信・他テナント DNS 解決・egress 拒否時の域外 DNS `REFUSED`・他テナント `secret` / ログ取得の拒否を検証する軽量プローブ `workload`（`net-probe`）を置き、同じく `cordon` 順序制御で `node-1`・`node-2` の双方へ配置する。

### 2. 単一 Linux ホスト上の 2 論理ノード実行トポロジ・実行スクリプト・CI 運用

1. **単一 Linux ホスト上の実機 2 ノード・冗長制御面構成**：
   - root 権限・cgroup v2・カーネル WireGuard（`wireguard` モジュール／Netlink UAPI）・実 `containerd v2.3.7`・`runc`・CNI プラグイン（`loopback`・`bridge`・`host-local`）・`nftables`（`nft`）・`etcd v3.6.16`・`lk-csi-hostpath` を備えた単一 Linux ホスト上で、次の全プロセスを実起動する（全リスナ TLS 1.3 mTLS・平文 h2c 不使用、[[0109]]・[[0111]]）。
     - **3 メンバー実 `etcd`**（`cmd/dev-etcd`）
     - **`lk-gate` 2 レプリカ**（ステートレス水平冗長・唯一の etcd クライアント・内蔵 CA と `bootstrapListen` [[0111]]・SPIFFE mTLS 認証＋Cedar 認可＋Node Restriction [[0112]]・`NYTRENC1` 保存時暗号化 [[0118]]・`compactor` リーダ役割 [[0110]]・`GetLogs` ログプロキシ [[0109]]）
     - **`lk-reconciler`**（`reconciler` リーダ役割 [[0110]]；`workload`・`job`・`endpoints`・`volume`・`subnet-ipam` コントローラを収容、[[0109]]・[[0124]]）
     - **`lk-scheduler`**（`scheduler` リーダ役割 [[0110]]；`controller:unit-placement` として `spec/placement/**` を単独書込、[[0109]]・[[0121]]）
     - **`lk-live` 3 レプリカ**（ランデブーハッシュによるソフトステート死活集約器、確定遷移のみ `lk-gate` の `/sys/nodes/{node}/transition` へ CAS 書込、[[0008]]・[[0024]]・[[0109]]）
     - **2 体の論理 `lk-node`（`node-1`・`node-2`）**：単一 Linux ホスト上に分離された 2 つのノードネットワーク環境（veth 対／アップリンクで相互接続；各試験 `netns` で `net.bridge.bridge-nf-call-iptables=0` および `net.bridge.bridge-nf-call-ip6tables=0` を設定）を立て、各ノードがそれぞれ `node.lkal`（`gate` 節・`liveness.listenAddr`・`logs.advertiseAddr`［非ワイルドカード、論理ノードごとに異なるポート］・`network.wireguard { listenPort, device }`［既定 `51820`・`"nayutar-wg0"`］と `network.mtu`［アンダーレイ MTU、テナント MTU = `underlayMTU - 80`］・`dns.upstreams` にハーネス起動の決定論的ローカルスタブ上流 DNS レスポンダ・`node-2` のホストポート許可リスト範囲［[[0116]]］を設定）・`lk-csi-hostpath`・ワンタイム参加トークン（`boundNode` 必須）による SVID 取得・初回作成専用 `PUT /sys/nodes/{node}` による登録・`/sys/node-inventory/<node>` の発行（ログプロキシ用の `address` と、WireGuard メッシュおよびピアアンダーレイ隔離用の `underlay {v4, v6, wgPublicKey, wgListenPort}`［論理ノードごとに異なる非ループバック単播 IP とノードローカル生成の WireGuard 公開鍵・待受ポート］を分離、[[0114]]・[[0124]]）・3 体の `lk-live` への心拍・Watch・複数ユニット監督・`/sys/subnet-leases/<node>/<tenant>` と `/sys/node-inventory/*` に基づくテナント別ブリッジおよび WireGuard メッシュ（`dev <wgDev>` 経路・ピア別 `AllowedIPs`・MTU `underlayMTU - 80`、[[0124]]）・DNS・DNAT・CSI・投影・netns 固定 `DialContext` プローブ（[[0119]]）・`application/x-ndjson` ログ取得エンドポイントを実駆動する（[[0114]]〜[[0120]]・[[0124]]）。
     - **`lk` CLI**（[[0113]]）によるテナント作成（`lk tenant create`）・テナント CIDR 登録（`lk tenant-network put <tenant> -f <file.lkal | ->`、`/sys/tenant-networks/<tenant>`、[[0113]] 決定 3.5）・ノード配置制御と削除（`lk node cordon`・`lk node uncordon`・`lk node delete`、[[0092]]・[[0113]]）・`lk apply`（テスト用主体へ `BindHostPort` を含む認可を付与、[[0112]]）・状態確認（`lk get`）・`lk logs` 実行。
2. **人間が 1 本で実行できる単一スクリプト**：
   - リポジトリに単一の実行エントリ `scripts/e2e/run-sample-app.sh`（新規追加、内部で Go のアサーションランナーを呼び出してもよい）を置く。
   - スクリプトは、(1) 前提バイナリ・カーネル機能（root・cgroup v2・カーネル WireGuard［`wireguard` モジュール／Netlink UAPI］・`containerd`・`runc`・CNI・`nft`・`etcd`）の fail-closed 事前検査（欠落時はスキップせず即非 0 終了）、(2) 隔離された一時状態ディレクトリ・一時シークレット値・ローカルスタブ上流 DNS レスポンダの準備、(3) 全制御面（`lk-gate` 2 体・`lk-reconciler`・`lk-scheduler`・`lk-live` 3 体）と 2 論理ノード（`node-1`・`node-2`）の起動および `.ready` 到達確認、(4) `lk node cordon` / `uncordon` の順序制御を挟んだ `examples/e2e-sample/` の段階的 `lk apply` と決定 3 の全 18 合格基準検証（基準 18 の [[0124]] 決定 7(c) 3 ノード WireGuard 詐称遮断カーネル試験を含む）、(5) 失敗時の各プロセスログ・コンテナログ・`nft list ruleset`・ルーティング表・WireGuard ピア状態の自動採取、(6) `EXIT` トラップによる全プロセス（ローカルスタブ DNS を含む）停止およびコンテナ・`netns`・ブリッジ・veth・WireGuard デバイス・`nftables`・`scratch`／一時ボリュームの完全後始末、を 1 コマンドで完遂する。
3. **CI での実行方式**：
   - GitHub Actions の `ubuntu-24.04` ランナー（既存の `node-containerd`［[[0031]]］・`netpol-nftables`［[[0033]]］ジョブと同一の実カーネル＋`sudo` 環境）上に、既存の `ci.yml` とは独立した**専用ワークフローファイル `.github/workflows/e2e-sample-app.yml`**（ジョブ `e2e-sample-app`、新規追加）を配置し、SHA-256 検証済みの `etcd v3.6.16`・`containerd v2.3.7`・`runc`・`cni-plugins` とビルド済み `lk-*` バイナリ上で `sudo scripts/e2e/run-sample-app.sh` を実行する（`.claude/rules/ci-workflows.md` および `core/ci_test.go` に従い、`ci.yml` 側へ `if:` や `paths:` / `paths-ignore:` / `types:` の条件付きトリガを追加しない）。
   - 専用ワークフロー `.github/workflows/e2e-sample-app.yml` の実行トリガは `main` マージ後・夜間スケジュール・手動 `workflow_dispatch`（および制御面・ノード・`examples/e2e-sample/`・`scripts/e2e/` 変更 PR での実行；ワークフロー自身と検査スクリプトはフィルタから除外しない）とし、判定結果サマリ JSON をジョブ成果物として保存する。前提欠落時の `t.Skip` による偽陽性 PASS は禁止する（[[0048]] と同一規則）。

### 3. 機械判定可能な合格基準（Pass Criteria）

全項目の待機は固定 `sleep` ではなく `status/observedGeneration == meta/generation`・`status/condition/Ready`・`status/condition/Completed`・有界タイムアウト付き `Eventually` / `Consistently` で行い、次の 18 基準すべてを満たしたときのみ PASS とする。

1. **依存順序と初期化収束（レジストリ pull 限定）**：
   - すべてのコンテナイメージが公開 OCI レジストリから pull されること（ローカル `Import` 不使用、[[0114]]）。
   - `db` が `status/condition/Ready.state == .true` となり、`db-migrate` ジョブが 1 回限り完了（`status/condition/Completed` が `state = .true`・`reason = "CompletionsReached"`、`job` に `status/phase` 不在、`status/failed == 0`、子 `unit` `db-migrate-j0` の `restartCount == 0`、[[0119]]）した後に、`api` の `init` コンテナ完了（`status/initContainers`）と `api` の `Ready = .true`、さらに `web` の `Ready = .true` へ収束すること。全 `unit` の `status/ips` と `status/containers` が埋まっていること。
2. **ホスト公開ポート DNAT 疎通・`hostIP = 127.0.0.1` 既定値および応答経路（un-SNAT）検証（[[0116]]）**：
   - `web` が `hostIP` を省略して宣言した公開ポートに対し、`node-2` の **`127.0.0.1:<hostPort>`** へ HTTP `POST`（一意なトークン文字列を永続化）と `GET` を送り、HTTP 200 と応答本文の一致が完結すること。これにより往路 DNAT だけでなく、テナントブリッジ `nbr-*` から un-SNAT 後に `127.0.0.1` へ戻る**復路（reply path）が `guard_input` の `iifname "nbr-*" ip daddr 127.0.0.0/8 ct direction original drop`（[[0116]]）によって誤ドロップされず完走すること**を実カーネル上で実証する。
   - 同時に、(a) コンテナ内からホスト `127.0.0.1` 宛てに新規開始（`ct direction original`）した接続が引き続き `guard_input` でドロップされること、および (b) `node-2` の非ループバック IP アドレスの `<hostPort>` への接続が拒否またはドロップされることを検証し、`hostIP` 既定値が `127.0.0.1` であること（Kubernetes の `0.0.0.0` との意図的乖離 `DIVERGE-SPEC`）を実測確認する。
3. **2 ノード間の同一テナント通信（WireGuard メッシュ、[[0124]]・[[0115]]）**：
   - `controller:subnet-ipam` が `/sys/tenant-networks/sample-app` から `node-1`・`node-2` それぞれへ互いに素なサブネットリース（`/sys/subnet-leases/node-1/sample-app`・`/sys/subnet-leases/node-2/sample-app`）を払い出し、両ノードの `/sys/node-inventory/<node>.underlay` が `{v4, v6, wgPublicKey, wgListenPort}` を公開していること。
   - 両ノードの WireGuard デバイス `<wgDev>`（既定 `nayutar-wg0`）上で、(a) リモートリース向け経路が `dev <wgDev> proto <rtproto>` として設定されていること、(b) 各ピアの WireGuard `AllowedIPs` が当該相手ノードのアクティブなサブネットリース集合と厳密一致していること、(c) `<wgDev>`・テナントブリッジ `nbr-*`・コンテナ `veth` の MTU がいずれも **`underlayMTU - 80`**（標準 1500 のとき `1420` バイト）に設定されていること。
   - `node-2` 上の `web` がテナント DNS（[[0115]]）で `api` を解決し、WireGuard メッシュ（L3 IP-in-UDP、L2 オーバーレイなし）経由で `node-1` 上の `api` ユニット IP へ SNAT なしで疎通して基準 2 の `POST` / `GET` を成立させること（`host(127.0.0.1) → DNAT(node-2) → web(node-2) → [DNS + WireGuard mesh (dev <wgDev>)] → api(node-1) → [tmpfs secret + DNS] → db(node-1)` の全経路実証）。
4. **ユニット再起動を跨ぐ永続性と `spec/binding/node` ピン留め（[[0117]]）**：
   - `db-data`（`storage.nayutar/volume`）のノードピンが `spec/binding/node == "node-1"` として記録されていること。
   - `db` ユニットを削除または強制停止して再作成・再起動させ、`db`・`api`・`web` が再び `Ready = .true` に収束した後、再度 `127.0.0.1:<hostPort>` へ `GET` を行い、基準 2 で書き込んだレコードが消失せず一致して返ること（CSI ボリュームと `spec/binding/node` 固定配置の実証、`scratch` 一時ディレクトリは再作成で清浄化）。
5. **プローブ動作と回復（[[0119]]・[[0115]]）**：
   - ユニットの netns 固定 `DialContext` プローブ（[[0119]]）により、`api` の readiness 異常を誘発した際、`status/condition/Ready` が `.false` へ遷移し DNS／`endpoints` から外れること、および回復後に `.true` へ自動復帰すること。加えて、`api` の liveness 異常を誘発して**同一 `unit`（同一 `meta/uid`・同一 `SandboxID`）内での LIFO コンテナ再起動**と `status/restartCount` 増加、および再起動後の `Ready = .true` 回復を確認する（基準 13 の `--previous` ログ検証の前段を兼ねる）。
6. **非 root 実行・既定セキュリティコンテキストと cgroup v2 上限強制（[[0120]]・[[0117]]）**：
   - 稼働中の標本コンテナおよびホスト `/sys/fs/cgroup/...` を照会し、`Uid != 0`（`runAsNonRoot`）・`NoNewPrivs: 1`・`CapEff: 0000000000000000`・`Seccomp: 2`・読み取り専用ルート FS（ルート書込が `EROFS`、`scratch` マウント先のみ書込可）を確認すること。
   - あわせて対象コンテナの cgroup v2 ファイル（`cpu.weight`・`cpu.max`・`memory.low`・`memory.max`・`memory.swap.max == "0"`・`pids.max`）が宣言した資源要求・上限と一致すること。
7. **etcd 保存時封筒暗号化（`NYTRENC1`、[[0118]]・[[0111]]）**：
   - etcd から `/t/sample-app/o/core/secret/db-credentials`（および `/sys/ca/signers/*`）の生値を直接読み取り、保存値が `NYTRENC1` ヘッダで始まる暗号化エンベロープであり、一時生成した平文 DB 認証情報を一切含まないこと。
8. **参加トークン再利用の拒否と第 2 ノードによる他ノード Secret 読み取り `403`（[[0111]]・[[0112]]・[[0118]]）**：
   - `node-1` の参加完了後に同一の使用済みワンタイム参加トークンを `lk-gate` の `bootstrapListen`（`/sys/bootstrap/node`）へ再送し、再利用が確実に拒否され新規 SVID が発行されないこと。
   - `db-credentials` を参照するユニットが `node-1` にのみ配置され `node-2` 上に参照ユニットが存在しない状態で、`node-2` の X.509-SVID で `lk-gate` へ `GET /t/sample-app/o/core/secret/db-credentials` を送信し、Node Restriction により `403 Forbidden` で拒否されること。
9. **テナント間隔離と認可拒否（陰性対照、[[0034]]・[[0112]]・[[0115]]・[[0118]]・[[0124]]）**：
   - `probe-other` の `net-probe` コンテナ（同一ノードおよび `node-2`→`node-1` のノード横断経路の双方）から `sample-app` の `db`・`api`・`web` 各ユニット IP へ TCP 接続を試み、`Consistently` 安定窓のあいだ 100% 拒否（ドロップ）されること。
   - `probe-other` 内から `sample-app` のサービス DNS 名が解決できないこと。
   - `probe-other` の主体で `sample-app` の `core/secret`（`db-credentials`）読み取りおよび `lk logs` 実行を試み、いずれも `403 Forbidden` で拒否されること。
10. **`lk-node` 再起動時のユニット保持・`GET` 確認後の心拍再開と作成専用登録契約（[[0109]]・[[0112]]・[[0114]]・[[0097]]）**：
    - `node-1` の `lk-node` プロセスを停止（`SIGTERM`）し、同一の `node.lkal` と `<stateDir>` で再起動した際、`GET /sys/nodes/node-1` が `200 OK` を返し、`lk-node` が `PUT /sys/nodes/node-1` を一切送出せずに `lk-live` への心拍を再開すること（`state`・`since`・`evictable` は変更されない）。
    - あわせて、登録 API が作成専用（create-only）であることを直接確認するため、既存の `/sys/nodes/node-1` キーに対して `PUT /sys/nodes/node-1` を送信した際に `409 Conflict` で拒否されることを検証する。
    - 配置済みユニット（`db`・`api`）が不要に削除・再作成されずに維持され、`127.0.0.1:<hostPort>` への `GET` が継続成功すること。
11. **`lk-gate` レプリカ喪失耐性（2 レプリカ中 1 体停止、[[0109]]・[[0110]]）**：
    - 稼働中の 2 体の `lk-gate` レプリカのうち 1 体を強制停止（`SIGKILL`）しても、残存 1 体経由で `lk` CLI の読み書き（`lk get`・`lk apply`・`lk logs`）・`lk-reconciler`・`lk-scheduler`・`lk-live`・`lk-node` の Watch と応答が継続し、サービス疎通が維持されること。
12. **`lk-live` フェイルオーバ耐性（3 レプリカ中 1 体停止後の `NotReady` 確定、[[0008]]・[[0024]]・[[0109]]）**：
    - 3 体の `lk-live` レプリカのうち 1 体を強制停止した状態で `node-2` の心拍を遮断（または `node-2` を停止）したとき、残存 2 体の `lk-live` が φ 判定でノード障害を確定し `lk-gate` の `/sys/nodes/node-2/transition` へ CAS 書込を行って `/sys/nodes/node-2` が `.notready` へ遷移すること（および `node-2` 再開後に `.ready` へ回復すること）。
13. **ログ採取と `lk-gate` `application/x-ndjson` プロキシ経由 `lk logs` 取得（[[0109]]・[[0112]]・[[0113]]・[[0114]]・[[0119]]）**：
    - `lk logs`（`lk-gate` の `GET /t/{tenant}/o/work.nayutar/unit/{name}/logs` が配置先ノードの `/sys/node-inventory/<node>` の `address` へ中継し `application/x-ndjson`［`{timestamp, stream, partialFlag, message}`］を透過ストリームする `GetLogs` プロキシ）により、`web`・`api`・`db`・`db-migrate` のログ（および `--timestamps` 付与）が取得でき、基準 2 の HTTP リクエスト処理記録が確認できること。
    - `spec/containers` が単一のユニットでは `-c` 省略時にそのコンテナが選択され、`api` の `init` コンテナは `-c <initName>` の明示指定で取得できること（複数アプリコンテナを持つユニットでは `-c` 省略を拒否し明示指定を必須とする契約に整合）。さらに基準 5 の**同一 `unit` 内コンテナ再起動（同一 `meta/uid`・同一 `SandboxID` での liveness 失敗 LIFO 再起動）**の後に、`api` の `--previous` ログが再起動前コンテナの出力として取得できること（基準 4 のような `unit` 削除・再作成は新規 `meta/uid`・新規 `SandboxID` を割り当てるため `--previous` の対象ではない、[[0114]]）。
14. **削除後のリソース完全回収（[[0031]]・[[0116]]・[[0117]]・[[0118]]・[[0124]]）**：
    - `examples/e2e-sample/` のリソース削除後、両ノードにおいて管理対象 containerd タスク・コンテナ・Linux `netns`・CNI IPAM リース・`scratch` ディレクトリ・`tmpfs` 投影マウント・DNAT ルールの残留が 0 件であることを実カーネルおよび containerd 照会で検証する。
15. **外部 egress ポリシーに応じた域外 DNS 上流転送と `REFUSED` 制御（[[0115]]、基準 14 のリソース削除前に実行）**：
    - テストハーネスが起動する決定論的なローカルスタブ上流 DNS レスポンダを両ノードの `dns.upstreams` に設定した状態で（外部インターネット依存による CI フレークを排除）、次の 2 系統を検証する：
      - **外部 egress 許可テナント（`sample-app`）**：`sample-app` 内のコンテナから `.nayutar.internal.` 域外のテスト用ドメイン名（例：`external-check.example.`）を解決したとき、`lk-node` が `dns.upstreams` へ転送し、スタブ側でのクエリ受信観測および期待 A/AAAA 応答と一致すること。
      - **外部 egress 拒否テナント（`probe-other`）**：外部 egress ルールを持たない（egress 既定拒否の）`probe-other` 内の `net-probe` コンテナから同じ域外ドメイン名（`external-check.example.`）を問い合わせたとき、`lk-node` が上流転送を行わず **`REFUSED`**（RCODE 5）を返し、ローカルスタブ上流 DNS レスポンダへクエリが一切到達しないこと。
16. **削除済みノードの旧 SVID 拒否および WireGuard ピア即時排除（[[0109]]・[[0111]]・[[0112]]・[[0113]]・[[0114]]・[[0124]]、基準 14 のリソース削除後に実行）**：
    - `lk node delete node-2`（[[0113]]、`DELETE /sys/nodes/node-2` は失効を包含、[[0111]]・[[0112]]）を実行すると、`/sys/nodes/node-2`・`/sys/node-inventory/node-2`・`/sys/node-health/node-2` が削除され、`/sys/node-identities/node-2` に失効トゥームストーン（`revoked = true`）が書き込まれること。
    - 削除前に `node-2` が保持していた**旧 X.509-SVID**（その証明書シリアル番号が非失効レコードの `{activeSerialHex, previousSerialHex}` に含まれない）および**旧 WireGuard 秘密鍵**に対して次を試み、いずれも fail-closed で拒否・排除されること：
      1. **`lk-gate` への要求拒否**：`PUT /sys/nodes/node-2`（ノード再登録）・`/sys/csr`（自己更新）・`GET /sys/nodes/node-2/units` 等の `lk-gate` ルートへの要求がすべて拒否（`403 Forbidden`）され、`/sys/nodes/node-2` が再作成されず新 SVID も発行されないこと。
      2. **`lk-live` への心拍拒否**：旧 X.509-SVID で `lk-live` へ心拍を送信した際、`/sys/node-identities` に基づく証明書シリアル・失効検査によって心拍が拒否され、`/sys/nodes/node-2` の状態遷移が発生しないこと（新規参加トークンの再発行なしに再参加・心拍復帰できないことの実証）。
      3. **全ピアからの WireGuard ピア即時排除と旧鍵拒否（[[0124]] 決定 3.5・4.5）**：残存する全ピア（`node-1`）が `/sys/node-identities/node-2` の `revoked = true` または `/sys/node-inventory/node-2` の削除を観測した直後に、`node-2` 向けの `dev <wgDev> proto <rtproto>` 経路と `<wgDev>` 上の `node-2` ピア（旧 `underlay.wgPublicKey`）を即座に削除していること。あわせて、失効前の旧 WireGuard 秘密鍵で `node-1` の WireGuard 待受ポートへ送出したハンドシェイク・パケットがカーネルにより拒否されること。
17. **非ループバック `hostPort` に対するテナント ingress ポリシー既定拒否と `ipBlock` 許可（[[0034]]・[[0116]]、基準 14 のリソース削除前に実行）**：
    - `hostIP = 127.0.0.1` のホスト発着経路は `inet forward` フックを通らないためテナントポリシーモデル外であるが、外部クライアントから非ループバック `hostIP` の `hostPort` へ到達する DNAT 経路は `hostport_in` から所有テナントの ingress チェーンへ遷移する（[[0116]]）。これを実カーネル上で検証するため、`node-2` の非ループバック単播 IP に `hostPort` を公開した状態で以下を確認する：
      1. 外部クライアント CIDR を許可するテナント `ingress` ルールが存在しない状態では、外部クライアントから `<nonLoopbackHostIP>:<hostPort>` への接続が既定拒否によりドロップされ到達しないこと（`hostPort` がテナントの ingress ポリシーを迂回しないことの実証）。
      2. 当該外部クライアント CIDR を許可する `ingress` `ipBlock` ルールを `sample-app` の `net.nayutar/networkpolicy` に追加した後、同一の `<nonLoopbackHostIP>:<hostPort>` への接続が HTTP 200 で許可されること。
18. **WireGuard 暗号鍵ルーティングおよび送信元詐称遮断の 4 実カーネル検証（[[0124]] 決定 7(c)）**：
    - 2 論理ノード構成では「正規ピアによる第 3 ノードリース詐称」を再現できないため、本オラクルは [[0124]] 決定 7(c) の 3 ノード実カーネル試験（`//go:build linux && nftables`、共有 L2 アンダーレイ上の `node1`・`node2`・`node3`）を必須ゲートとして同時実行し、次の 4 項目すべてが実 Linux カーネル上で成立することを機械判定する（前提欠落時の `t.Skip` は禁止）：
      1. **自ノードリース送信元の通過（own-lease source passes）**：自ノードのアクティブリース送信元 IP を持つパケットが WireGuard メッシュ経由で相手ノードの同一テナントユニットへ SNAT なしで通過すること（基準 3 でも 2 ノード実結合で検証）。
      2. **MAC 偽装によるアンダーレイ生パケット注入の遮断（MAC-forging spoof dropped）**：共有 L2 上で別ノードの MAC アドレスを偽装し、他ノードのリース IP を送信元とする生パケットを `<uplink>` へ送出しても、`guard_forward`／`guard_input` の `iifname != "<wgDev>"` 規則によりドロップされること（同規則を外した変異対照で到達することも検証）。
      3. **正規ピアによる他ノードリース送信元詐称の `AllowedIPs` 遮断（valid peer spoofing another node's lease dropped by AllowedIPs）**：正規登録された有効鍵を持つ第 3 ピアが、正当な WireGuard セッションの内側で別ノードのリース IP を送信元として送出しても、カーネル WireGuard の `AllowedIPs` 暗号鍵ルーティングが復号直後にドロップすること。
      4. **未知の公開鍵を持つピアの拒否（unknown key rejected）**：ピア一覧に未登録の公開鍵ペアを持つ送信元が WireGuard 待受ポートへ送出したハンドシェイク・パケットがカーネルにより無応答で拒否されること。

### 4. 検証ゲート（G0〜G4）および既存オラクルとの関係

1. **マイルストーンオラクルであり、新たなゲートではない（[[0001]] 決定 7）**：
   - G0〜G4 の検証ゲート体系に中間ゲート（G0.5 等）や製品完了段階を新設しない。本オラクルは G1 へ進む前に実カーネル上の垂直統合を機械判定する **G1 前結合オラクル（pre-G1 end-to-end oracle）** として位置づける。
2. **G0 合格条件（[[0018]]・[[0048]]）との独立性**：
   - 本オラクルは [[0018]] の G0 合格条件（`core/k8sdiff` 30 シナリオ以上、ストア／所有権 DRT 1,000 ケース、watchcache・ownership・ESR の Lean 証明、決定論的シミュレータ）を変更・代替・緩和せず、G0 へ遡及追加もしない。
3. **[[0082]]（G1〜G4 実機物理オラクル、proposed）との関係**：
   - [[0082]] 決定 1 が G1〜G4 に要求する 3 種の物理オラクルのうち、第 1 類「実カーネル・実ランタイム結合試験（否定試験を含む）」の最初の全プロセス垂直統合オラクルを構成する。
   - 本オラクルの合格は「単一ホスト上の 2 論理ノード・冗長制御面で全プロセスとデータプレーンが安全に噛み合うこと」を証明し、G1 で別途必須となる第 2 類（マルチホスト実クラスタ障害注入）と第 3 類（実機 100 ノード＋模擬 10,000 ノードの物理性能計測）を代替しない。

### 5. 検証コマンドと Lean 仕様との境界

- **宣言構文・スキーマ検査**（通常 CI で毎回実行）：
  ```sh
  lkal check examples/e2e-sample/*.lkal
  lkal fmt -l examples/e2e-sample/*.lkal
  docdag validate && docdag lint --strict
  ```
- **実機結合オラクル実行**（root 権限付き Linux ホストおよび専用 CI ワークフロー `.github/workflows/e2e-sample-app.yml` の `e2e-sample-app` ジョブ）：
  ```sh
  sudo scripts/e2e/run-sample-app.sh
  ```
- **Lean 仕様との境界**：本オラクルは実カーネル・実ランタイムに対する外部物理オラクルであり、`spec/Nayutar/Statements/` 配下のユーザー所有定理主張は一切変更しない。

## 根拠（調査結果・出典）

1. **内部不変条件**：
   - **機械判定オラクル先行と非製品段階（[[0001]] 決定 6・7）**：単体・模擬試験だけでは実カーネルの `netns`・CNI・`nftables` DNAT・`guard_input`・2 ノード間ルーティング・CSI マウント・`scratch`・`tmpfs` 投影・cgroup v2・mTLS 証明書連鎖・`NYTRENC1` 暗号化・`lk-gate`/`lk-live` 障害時の噛み合わせ不整合を検出できない。汎用標本に対する自動合否判定を先に固定することで、制御面・ノード機能群の実装完了を客観検証できる。
   - **論理オラクルの死角補完（[[0082]]）**：Lean 証明・DRT・`clustersim` はモデル化された状態機械の整合を保証するが、実 `containerd`・実 `nftables`・実カーネルネットワークと実プロセス障害耐性は実機結合と陰性対照（越境拒否・第 2 ノード `403`・参加トークン再利用拒否・非ループバック `hostPort` 遮断）で直接検証する必要がある。
   - **リポジトリの汎用性と秘密情報非混入**：特定の外部業務アプリ宣言や実在製品名を本体リポジトリへ取り込むと、無関係な業務ドメイン変更・非公開イメージ・環境固有設定がオラクルを壊す原因となる。標本アプリを最小汎用構成かつ公開レジストリ限定（pull のみ）に保つことで、再現性と保守性を担保する。
2. **一次情報（実ランタイム・ネットワーク仕様）**：
   - **CNI Specification v1.0.0**（実機 CNI `bridge` / `host-local` 割り当てと `Result` 契約）：`https://github.com/containernetworking/cni/blob/spec-v1.0.0/SPEC.md`
   - **containerd v2.3.7**（実コンテナ・タスク・I/O 実行基盤）：`https://github.com/containerd/containerd/blob/v2.3.7/pkg/cio/io.go`
   - **Kubernetes Logging Architecture / Node Authorization**（ログ取得とノード最小権限境界の比較対象）：`https://kubernetes.io/docs/concepts/cluster-administration/logging/` および `https://kubernetes.io/docs/reference/access-authn-authz/node/`

## 検討した代替案

1. **本オラクルを動機づけた外部の多コンテナ業務アプリケーション宣言をそのまま Nayutar リポジトリ内の E2E テストにする案**
   - **棄却理由**：外部アプリ固有の非公開イメージ・業務設定・頻繁な更新サイクルが Nayutar の中核検証へ混入し、誰でも単一スクリプトや公開 CI で再現できる自己完結オラクルにならなくなる。外部アプリ宣言は当該アプリ自身のリポジトリに置き、Nayutar には全機能を過不足なく踏む最小汎用標本だけを置く。
2. **単一 `lk-node`・単一 `lk-gate`・単一 `lk-live` のみでオラクルを組み、2 ノード横断通信やレプリカ喪失を G1 本番まで先送りする案**
   - **棄却理由**：単一ノードでは第 2 ノードからの他ノード Secret `403`（Node Restriction、[[0112]]・[[0118]]）および 2 ノード間同一テナントルーティング（[[0124]]）が検証できず、単一レプリカでは `lk-gate` 冗長継続性（[[0109]]・[[0110]]）と `lk-live` 3 体中 1 体喪失後の `NotReady` 確定（[[0008]]・[[0024]]）が未検証のまま残る。単一 Linux ホスト上の 2 論理ノード＋冗長プロセス構成なら既存 CI ランナーのままこれらを毎回機械判定できる。
3. **`clustersim` のみのシミュレーション結合で済ませ、実 `containerd`・実 `nftables` の垂直結合オラクルを G1 本番まで先送りする案**
   - **棄却理由**：`clustersim` は偽ランタイムと仮想ネットワーク上で動くため、実 `nftables` の `guard_input` と DNS（[[0115]]）／DNAT（[[0116]]）／ルーティング（[[0124]]）の相互作用、`tmpfs` マウント権限（[[0118]]）、cgroup v2 実効値（[[0120]]）、CSI マウント伝播（[[0117]]）、実 mTLS 証明書チェーン（[[0111]]・[[0112]]）の実装バグを検出できない。実カーネル上の垂直結合を早期に回す方が設計欠陥の検出精度が高い。
4. **本オラクルを新たな検証ゲート「G0.5」として公式ゲート体系へ追加する案**
   - **棄却理由**：[[0001]] 決定 7 が定めた G0〜G4 の検証ゲート体系と [[0018]] の G0 合格条件を不必要に複雑化し、途中段階が独立した製品マイルストーン化する恐れがある。あくまで G1 に入るための前提マイルストーンオラクルとして位置づけるのが正しい。
5. **標本アプリのイメージをローカルビルドまたはローカル tarball `Import` で供給する案**
   - **棄却理由**：レジストリ pull 限定方針（[[0114]]）の実経路をバイパスしてしまい、実運用で必須となる OCI レジストリ解決・展開・スナップショット作成の結合検証が抜ける。公開レジストリからの pull のみを用いることで本番と同一のイメージ取得経路を検証する。

## 影響とトレードオフ

- **得るもの**：
  - 制御面分割と冗長化（[[0109]]〜[[0112]]）・`lk` CLI（[[0113]]）・`lk-node` デーモン（[[0114]]）・DNS/DNAT/CSI・`scratch`/Secret 暗号化投影/プローブ・init・Job・`dependsOn`/セキュリティコンテキスト・cgroup v2/スケジューラ/2 ノード間 WireGuard メッシュ（[[0115]]〜[[0121]]・[[0124]]）のすべてが実カーネル上で噛み合っているかを 1 コマンドで客観判定できる。
  - 陽性対照（`cordon` 順序制御による 2 ノード配置・WireGuard メッシュ［`dev <wgDev>` 経路・`AllowedIPs`・MTU `underlayMTU - 80`］経由の 2 ノード横断 HTTP 疎通・自ノードリース送信元通過・`127.0.0.1` DNAT 往路と un-SNAT 復路の完走・非ループバック `hostPort` の `ingress` `ipBlock` 許可後疎通・外部 egress 許可テナントの域外上流 DNS 転送・再起動永続性・プローブ回復・非 root と cgroup v2 実効値・`NYTRENC1` 生値・`lk-node` 再起動時のユニット保持と `GET /sys/nodes/<N>` `200 OK`［`PUT` 非送出］および心拍再開・`lk-gate` / `lk-live` 障害耐性・`application/x-ndjson` ログ取得と `-c` 指定および同一ユニット内再起動後の `--previous` ログ）と陰性対照（越境通信拒否・越境 DNS 拒否・外部 egress 拒否テナントの域外 DNS `REFUSED`・MAC 偽装生パケット遮断・正規ピアによる他ノードリース詐称の `AllowedIPs` 遮断・未知 WireGuard 公開鍵拒否・非ループバック `hostPort` のテナント `ingress` ルール不在時ドロップ・コンテナ発 `127.0.0.0/8` 遮断・第 2 ノード Secret `403`・他テナント Secret／ログ `403`・参加トークン再利用拒否・削除済みノードの旧 SVID による `lk-gate` 全要求および `lk-live` 心拍拒否・失効ノードの WireGuard ピア即時排除と旧鍵拒否・既定 `hostIP` 下での非ループバック `hostPort` 遮断・既存キーへの作成専用 `PUT /sys/nodes/<N>` `409 Conflict` 拒否・完全後始末）を毎回同時に検査できる。
- **失うもの・引き受けるリスク**：
  - 公開レジストリからの pull を行うため、CI 実行時は外部レジストリの可用性やレート制限の影響を受ける（ダイジェスト固定とランナー内キャッシュ／ミラー設定、および失敗時の明示エラー報告で緩和する）。
  - 単一ホスト上で 2 論理ノード・冗長制御面・実コンテナを動かすため、root 権限と Linux カーネル（cgroup v2・`wireguard`・`nftables`・`netns`）を要求し、開発者の非 Linux 端末や権限なしコンテナ内では直接実行できない（CI の `ubuntu-24.04` ジョブおよび Linux 開発機で実行する）。
- **今後の検証ゲート**：
  - 本オラクルの全 18 基準通過を土台として、G1 合格条件 ADR におけるマルチホスト障害注入および 100 実機ノード＋10,000 模擬ノードの物理性能オラクル（[[0082]]）へ進む。

## 関連ADR

- [[0001]]：動かさない前提（LKAL・機械判定オラクル先行・G0〜G4 検証ゲート体系）
- [[0008]]・[[0024]]：ソフトステート死活監視と `lk-live` のランデブーハッシュ集約・フェイルオーバ
- [[0018]]・[[0048]]：G0 合格条件および実クラスタ未検証オラクルの扱い（`t.Skip` 禁止）
- [[0031]]・[[0033]]・[[0034]]：実 `containerd` 直接駆動、テナント別ブリッジ、`nftables` 既定拒否とホストガード
- [[0082]]：G1〜G4 の実機物理オラクル要件（本 ADR はその第 1 類の垂直統合インスタンス）
- [[0092]]：`/sys/node-health/<node>` による `cordon` / `uncordon`（本オラクルで 2 ノード配置先を制御する手段）
- [[0097]]・[[0098]]：containerd タスク削除と起動時照合、および `lk-node` 配置フェンス付きノード所有ステータス
- [[0109]]・[[0110]]・[[0111]]・[[0112]]・[[0113]]：制御面プロセス分割（`lk-gate`・`lk-reconciler`・`lk-scheduler`・`lk-live`）、Lease なしリーダ選出と冗長化、内蔵 CA・ワンタイム参加トークン・`/sys/node-identities/<node>` 失効トゥームストーン、SPIFFE mTLS＋Cedar 認可・Node Restriction、`lk` CLI
- [[0114]]：`lk-node` 常駐デーモン（登録・心拍・Watch・複数監督・レジストリ pull 限定・再起動保持・`SandboxID` 単位ログ採取）
- [[0115]]・[[0116]]・[[0117]]・[[0118]]・[[0119]]・[[0120]]・[[0121]]：標本アプリが網羅的に検証する DNS（外部 egress 許可時のみ上流転送・非許可時 `REFUSED`）・`hostIP = 127.0.0.1` 既定 DNAT と応答経路保護・CSI ボリューム（`spec/binding/node` ピン・`scratch`）・`NYTRENC1` 保存時暗号化と Secret/ConfigMap 投影・netns 固定 `DialContext` プローブ／init／Job（`Completed` 条件）／`dependsOn`・非 root セキュリティコンテキストと cgroup v2 制限・`lk-scheduler`
- [[0124]]：クラスタ横断テナント CIDR・ノード別サブネットリース・WireGuard 暗号鍵ルーティングメッシュによる 2 ノード間同一テナント通信および egress SNAT
