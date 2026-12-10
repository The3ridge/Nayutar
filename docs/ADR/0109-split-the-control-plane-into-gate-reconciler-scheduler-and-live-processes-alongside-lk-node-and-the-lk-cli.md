---
title: 制御面を状態と信頼の関門 lk-gate・lk-reconciler・lk-scheduler・死活集約器 lk-live に分離し、lk-node・lk CLI とともに HTTP/2 mTLS ワイヤ境界と LKAL 設定で配線する
status: proposed
date: 2026-12-08
depends-on: ["0001", "0004", "0006", "0007", "0008", "0012", "0020", "0022", "0023", "0024", "0026", "0027", "0029", "0030", "0031", "0032", "0042", "0051", "0052", "0069", "0092", "0093", "0094", "0095", "0101", "0104"]
---

# 0109: 制御面を状態と信頼の関門 lk-gate・lk-reconciler・lk-scheduler・死活集約器 lk-live に分離し、lk-node・lk CLI とともに HTTP/2 mTLS ワイヤ境界と LKAL 設定で配線する

## コンテキスト

Nayutar は [[0001]] の固定前提のもとで、ストア契約・etcd v3.6 アダプタ（[[0004]]・[[0020]]）、テナント最上位キー空間とフェンス付きテナント登録簿（[[0006]]・[[0022]]）、watch キャッシュ（[[0007]]・[[0023]]）、ノード死活・健全性登録簿（[[0008]]・[[0024]]・[[0091]]・[[0092]]）、リソース封筒・参照検査と逆参照索引・葉パス所有権・`ApplyExact`（[[0025]]–[[0030]]・[[0052]]・[[0094]]・[[0101]]）、HTTP/2 LKAL-JSON ワイヤ層（[[0012]]・[[0029]]）、コントローラ SDK と `RunnerCore`（[[0051]]・[[0069]]）、および単一ユニット起動用の `cmd/lk-node`（[[0031]]・[[0098]]）までをライブラリとして実装済みである。

しかし、制御面を実行するバイナリ群が未配線であり、次の 5 つの構造的欠落が残っている。

1. `core/wire.Handler`（`core/wire/handler.go:54-67`）と `core/wire.ConfigureServer`（`core/wire/http2.go:18`）は試験から呼ばれるライブラリに留まり、etcd へ接続して起動する実行バイナリが無い。また `parseRoute`（`core/wire/handler.go:150-189`）は `/t/<tenant>/o/...` しか処理できず、`/sys/*` 管理ルートを持たない。
2. `core/controller` の `ObjectsBackend`（`core/controller/roc.go:432-445`）はプロセス内の静的テナントマップ上の `*resource.Objects` 専用であり、`WatchSource`（`core/controller/runner.go:153-160`）も `*watchcache.Cache` に直接結合している。[[0051]] 決定 1 が要求する「`core/wire.Client` をつなぐ `Backend` でも同一の契約を保つ」配線が未定義である。
3. [[0008]] が定めた死活集約器（`lk live`）および [[0024]] の `core/liveness.Aggregator` を、ステートレス水平スケールする制御面関門から切り離した独立実行バイナリとしてどう配線するかが未確定である。
4. [[0001]] 前提 3 は人間が書く設定面での YAML 禁止と LKAL 統一を課しており、各プロセスの設定ファイルと LKAL v0.3 スキーマ（[[0095]]）、およびクラスタ共通 `/sys/` キーファミリーの正準一覧（[[0022]]・[[0092]] 改訂）を先に固定する必要がある。
5. 複数サービスのワークロードを実クラスタ上で稼働させ G1 検証ゲートへ進むには、単一バイナリの暫定結合ではなく、Kubernetes の本格的な代替（[[0001]] 前提 1）に耐える役割分離されたプロセス群を最初から定義する必要がある。

本 ADR は、制御面の 4 プロセス（状態と信頼の関門 `lk-gate`・収束コントローラ宿主 `lk-reconciler`・専任スケジューラ `lk-scheduler`・死活集約器 `lk-live`）と `lk-node`・`lk` CLI の 6 バイナリ構成、`lk-gate` の不変条件、全 `/sys/` キーファミリーの正準一覧と保護 Lean 変更、各プロセスの LKAL 設定スキーマ、HTTP/2 mTLS ワイヤ境界、ブートストラップ手順、ヘルス／シャットダウン契約、および検証オラクルを決定する。複製方式とリーダ選出は [[0110]]、組み込み CA と X.509-SVID／join トークンは [[0111]]、mTLS 認証・サーバ側 Cedar 認可・ノード制限・`/sys` ルート／書込主体／Cedar アクション一覧は [[0112]]、`lk` CLI 詳細は [[0113]]、`lk-node` デーモン化と `/sys/node-inventory` は [[0114]]、ホストポート索引と nftables DNAT は [[0116]]、保存時暗号化は [[0118]]、フルスケジューラの Quint/ITF 実現は [[0121]]、ノード間テナント経路制御とサブネットリースは [[0124]] にそれぞれ委譲し、本 ADR では他 ADR 所管の詳細を重複再定義しない。

## 決定

> 本決定は設計（`proposed`）であり、以下に示す `cmd/` バイナリ・設定スキーマ・`WireBackend`・`/sys` ルート・キーファミリー拡張・試験は未実装である。ユーザー所有保護ファイル `spec/Nayutar/Keyspace.lean` の変更はユーザーが適用する（決定 3.3）。

### 1. 状態と信頼の関門 `lk-gate`（核心概念と不変条件）

**合意ストアへ到達するすべてのバイトは、状態と信頼の関門 `lk-gate` を通過する。**

`lk-gate` は [[0007]] 決定 1（および [[0023]]）で暫定呼称していた `API サーバ（lk api）` を実現する実行バイナリ（`cmd/lk-gate`）であり（確定済み ADR 本文は不変のため本項で条項対応を固定する）、単なる API フロントエンドではなく、Nayutar の状態整合性と信頼境界を一元強制する唯一の etcd クライアントである。`lk-gate` は次の 11 の不変条件を単一境界で保証し、他のいかなる製品プロセスにもこれらを分散・重複させない。

1. **唯一の合意ストア窓口と単一コンパクタ（[[0007]] 決定 5 改訂・[[0023]] 決定 9 のプロセス内追いつきバイパス）**：`core/store/etcdstore.New`（`core/store/etcdstore/etcdstore.go:37`）による etcd v3.6 接続を独占する。各レプリカはステートレスであり任意のロードバランサ配下で水平スケールでき、**いずれの `watchcache` を開くよりも先に** `lk-gate` 内部ストア経路から自キー `/sys/gate-replicas/<instance>` を公開し（外部 HTTP 書込ルートは持たない）、その後 `watchcache` 閉じたリビジョン（`watchcache.Manager.CompactBound()`、`core/store/watchcache/manager.go:78-103`；開放キャッシュ 0 件時は `CurrentRev`）を心拍形式で更新し、正常終了時は自キーを削除する。コンパクションは複数 `lk-gate` レプリカ間で選出された単一の `compactor` 役割のみが実行し、Lease なし生存判定窓（設定検証で `replicaStaleTimeoutMs > 3 × replicaPublishIntervalMs` を必須）内に生存が確認された全レプリカの最小閉じたリビジョンを上限として `Store.Compact`（`core/store/store.go:157`）を直接呼び（[[0023]] 決定 9 の `Manager.Compact`［`core/store/watchcache/manager.go:111-167`］プロセス内追いつき待ちをバイパスする）、`replicaStaleTimeoutMs × 3` を超えて陳腐化したレプリカキーを削除する（決定 3.4・[[0110]]）。`Store.Compact` は `Store.Txn`（`core/store/store.go:139`）ではないため、`compactor` は `Store.Compact` 直前に `Store.Txn` で `term` を再検査する（競合窓は狭めるが原子的フェンスではない；コンパクションは冪等かつ単調であり、追い越されたリスト／watch は `store.ErrCompacted`［`core/store/etcdstore/etcdstore.go:265`］と `ErrTooOld` / `410 Gone`［`core/store/watchcache/watch.go:267-278`］で安全に再リストするため破綻しない、[[0023]] 決定 9・[[0110]]）。
2. **TLS 1.3 mTLS 上の HTTP/2 LKAL-JSON ワイヤ層**：外部・内部を問わず全製品リスナーを TLS 1.3 mTLS 上の HTTP/2 LKAL-JSON（[[0012]]・[[0029]]）に統一し、製品経路に平文 HTTP/2（h2c）を一切置かない。未参加ノードの初回ブートストラップのみ専用の `bootstrapListen` に分離する（[[0111]]・[[0112]]）。
3. **種別スキーマ補完・作成時 `meta` 検証・意味検証**：全書き込みで LKAL v0.3 の `schema.Complete`・`Validate`（[[0027]]・[[0095]]）、作成時 `meta` 検証（[[0088]]）、および種別束縛の `SpecValidator`（[[0101]]）を必ず通す。
4. **kisage 葉パス所有権（11 書き込み入口）と `K502`/`ErrReadFailed` 分離**：`core/resource.Objects` の構築を `core/wire/handler.go` の `openWriteObjects` に限定し（`core/boundaries_test.go:1542-1547` の `allowedObjectsConstructions` 契約を維持）、11 書き込み入口（[[0030]]・[[0052]]・[[0094]]）の葉パス所有権 CAS と、`Txn` 障害の結果不明（`503`＋`K502`）対 `Txn` 前読み取り失敗（コードなし `503`・`ErrReadFailed`）の厳格分離（[[0052]]）を一元強制する。
5. **言語レベル `Ref` 検査と同一 `Txn` 逆参照索引**：`Ref` の型・存在・Cedar `Reference` 認可を書き込み時に検証し、`/t/<tenant>/ref/...` 逆参照索引を本体更新と同一の `Store.Txn` で原子維持する（[[0010]]・[[0026]]）。
6. **テナント最上位キー空間と端末 `modRev` フェンス・排出時の `/sys/` 解放（[[0022]] 決定 8・9 改訂）**：`/sys/tenants/<tenant>` 登録簿が発行する端末 `modRev` フェンス（[[0006]]・[[0022]]）を全テナント書き込み `Txn` へ付与し、`.terminating`・削除済みテナントへの遅延書き込みを 0 件に抑止する。さらにテナント削除の `.terminating` 排出フェーズでは、同フェンス下の排出 `Txn` 列を拡張し、`/t/<tenant>/*` とともに当該テナントが保有するクラスタ共通 `/sys/` 状態（`/sys/host-ports/*`・`/sys/subnet-leases/*/<tenant>`・`/sys/tenant-networks/<tenant>`）を解放してから `/sys/tenants/<tenant>` を削除する（決定 3.4）。
7. **Lease なし `term` `modRev` フェンスの強制**：選出必須の制御面主体（`reconciler`・`scheduler`・`compactor`）が発行するすべての `Store.Txn`（`/sys` 書き込みを含む）に対し、`/sys/leaders/<role>/term` の `ModRev` 比較を同一 `Txn` へ組み込む（`compactor` では `/sys/leaders/compactor/*` CAS 書込および `replicaStaleTimeoutMs × 3` 超過の陳腐化 `/sys/gate-replicas/*` 削除に適用し、`Store.Txn` ではない `Store.Compact`［`core/store/store.go:157`］には呼び出し直前の `Store.Txn` による `term` 再検査ガード＋冪等・単調コンパクションと `ErrCompacted` 再リスト契約を適用する、[[0110]]）。
8. **単一ソース `ControllerScope` と Cedar 認可・ノード制限・ノード証明書シリアル照合の AND 合成**：`core/controller` の正準スコープ定義から導出したサーバ側 `InScope`、Cedar ポリシー評価、およびノード制限を不可分の AND 条件で強制する（[[0051]]・[[0112]]）。さらに `lk-gate`（および `lk-live`・`lk-node` 死活リスナー）は自前の `/sys/node-identities` watch キャッシュの初期同期が完了するまで `Nayutar::Node` トラフィックをすべて fail-closed 拒否し、同期後の `Nayutar::Node` 主体からの全要求は非失効（`revoked == false`）レコードの `{activeSerialHex, previousSerialHex}` に証明書シリアルが含まれる場合にのみ受理する（同一 SPIFFE ID を共有する新旧ノード世代は Cedar の `forbid` 単体では区別できないため、このシリアル照合が世代分離と fail-closed 失効を担う、[[0111]]・[[0112]]）。加えて `Nayutar::Node` 主体による**すべての書き込み `Store.Txn`**（`PUT /sys/nodes/{node}`・自己更新 `POST /sys/csr` に加え、`PUT /sys/node-inventory/{node}`・`PATCH /sys/node-health/{node}`・`unit` およびボリュームのノード所有 `PatchStatus` を含む）に、シリアル照合に用いた `/sys/node-identities/<N>` の `ModRev` 比較（`Cmp(ModRev("/sys/node-identities/<N>") == identityRev)`）を同一 `Txn` へ組み込んで失効 TOCTOU を排除し、開放済みの `Nayutar::Node` watch／ストリームは当該ノードが失効するかストリームの証明書シリアルが `{activeSerialHex, previousSerialHex}` から外れた時点で即座に終了する（`ref/` watch 終了機構と同一方針）。クライアント側 `InScope` は協調的防御の第一線に留め、信頼境界は常に `lk-gate` に置く。
9. **組み込み CA・join トークン・CSR 署名と保存時エンベロープ暗号化**：組み込み CA と CSR／ワンタイム join トークン処理（[[0111]]）、および `EncryptedStore`（`NYTRENC1`、[[0118]]）による保存時暗号化（`core/secret` および `/sys/ca/signers/*` の値全体）を `lk-gate` 境界に閉じ込め、他プロセスへ暗号化鍵や CA 秘密鍵を渡さない。
10. **配置 `Txn` 内でのホストポート索引原子維持とテナント排出時解放**：`core/resource.Objects` が `work.nayutar/unit` の `spec/placement` を書き込み・変更・解除または `unit` を削除する**同一 `Store.Txn`** の中で `/sys/host-ports/...` 索引を原子更新する（[[0026]] の `ref/` 索引と同一手法、[[0116]]）。衝突時は競合エラーで失敗させ、外部からの直接書き込みルートや孤立 GC は置かない。ホストポート索引値は所有する `tenant` と `unit` を必ず記録し、テナント削除時の `.terminating` 排出フェーズで当該テナントのエントリを過不足なく解放できるようにする（決定 3.4 の [[0022]] 決定 8・9 条項改訂、[[0116]]）。なおユニット受理時に `lk-gate` が検査するのはテナント級の Cedar `BindHostPort` のみであり、ノード別の `hostPorts.allowedRanges` は検査しない（ノード範囲は `/sys/node-inventory/<node>` を参照する `lk-scheduler` の F-hostPort フィルタと、多層防御としての `lk-node` が強制する、[[0114]]・[[0116]]・[[0121]]）。
11. **watch キャッシュ配信とコンテナログ中継**：テナント×種別ごとの `watchcache.Manager`（[[0007]]・[[0023]]）から一貫読み取り・watch・ブックマークを配信し、利用者からのコンテナログ要求（Cedar アクション `GetLogs`）を `/sys/node-inventory/<node>` の `address`（`logs.advertiseAddr`、非ワイルドカード必須；経路制御用の `underlay` および死活リスナー用の `livenessAddress` とは分離）へ中継する（[[0112]]・[[0113]]・[[0114]]・[[0124]]）。

**死活集約器は `lk-gate` の内部に置かない。** ノード心拍はメモリ上のソフトステート（φ 窓・疑いラウンド、[[0008]]・[[0024]]）であり、任意のロードバランサ配下で水平スケールするステートレスな `lk-gate` と責務が衝突するため、独立プロセス `lk-live` に分離する。

### 2. 6 バイナリ構成・単一責務・主体と所有権境界

`cmd/` 配下に次の 6 つの製品バイナリを配置する（開発・CI 補助の `cmd/dev-etcd`・`cmd/check-protected-theorems`・`cmd/k8sdiff-record`・`cmd/nayutar-harness` はそのまま維持する）。ノード側アドオンとして第一者 CSI ドライバ `lk-csi-hostpath`（[[0117]]）を併用する。包括的な制御面主体（特権ワイルドカード型）は置かない。

| バイナリ | 単一責務 | etcd 直接接続 | 通信先 | 主体・`ActorID`・書き込み境界（SVID 表は [[0111]]、認可表は [[0112]]） |
| --- | --- | --- | --- | --- |
| `cmd/lk-gate` | 状態と信頼の関門（決定 1 の全 11 不変条件）。各レプリカが全 `watchcache` 開放前に内部ストア経路で `/sys/gate-replicas/<instance>` を公開・正常終了時削除し、`compactor` 選出レプリカのみがコンパクションと `replicaStaleTimeoutMs × 3` 超過キー削除を実行（[[0110]]）。`/sys/node-identities` watch キャッシュ初期同期完了前の `Nayutar::Node` 通信を fail-closed 拒否し、全ルートのシリアル照合・全 `Nayutar::Node` 書込 `Txn` への `ModRev` 比較・失効／シリアル離脱時の開放済み `Nayutar::Node` watch／ストリーム終了を強制 | **許可（唯一）** | 外部 etcd v3.6 3 メンバークラスタ、`lk-node`（ログ中継のみ） | SVID `/gate/<instance>`。呼び出し元の認証済み主体に代わり `/t/<t>/{o,own,ref}/*`・ホストポート索引・各 `/sys/*` 登録簿を原子更新 |
| `cmd/lk-reconciler` | スケジューリング以外の全収束コントローラ（`workload`・`job`・`endpoints`・`volume`・`subnet-ipam` 等）を単一リーダ役割 `reconciler`（[[0110]]）で実行 | 禁止 | `lk-gate`（HTTP/2 mTLS） | コントローラ別 SVID `/controller/<name>` → `ActorID = controller:<name>`（複数レプリカで共有、すべて役割 `reconciler` に束縛）。宣言済み `ControllerScope` 内のみ書込（例：`workload` は `work.WorkloadUnitScope()` の列挙規則、[[0115]]・[[0117]]・[[0119]]・[[0121]] で拡張；`subnet-ipam` は `/sys/subnet-leases/<node>/<tenant>` および `/sys/cidr-quarantine/<family>/<prefix-key>` [[0124]]） |
| `cmd/lk-scheduler` | 未配置・要退避 `work.nayutar/unit` の配置決定と退避解除の専任プロセス（初期配線は `.minimal`、`ExecutePlacementReconcile`＋`work.SelectPlacementNode`；フルスケジューラ [[0078]]・[[0090]] は [[0121]] で `.full` として同一プロセスに実現） | 禁止 | `lk-gate`（HTTP/2 mTLS） | SVID `/scheduler/default` → 単一 `ActorID = controller:unit-placement`（[[0104]] 不変）、リーダ役割 `scheduler`（[[0110]]）。`spec/placement/**`（`work.PlacementUnitScope()`）と `status/condition/{Scheduled,Evicted}` の**唯一の書込者**（他プロセスによる代替配置経路は一切置かない）。`/sys/tenants/`（`SysTenants`）・`/sys/nodes/`・`/sys/node-health/`・`/sys/node-inventory/`・`/sys/host-ports/`・`/sys/subnet-leases/`（`SysSubnetLeases`、[[0124]]）は読み取り専用 |
| `cmd/lk-live` | [[0008]]（`lk live`）および [[0024]] の死活集約器。心拍をメモリ上のソフトステートとして保持し、確定した状態遷移と退避許可のみを `lk-gate` 経由で CAS 書込する | 禁止 | `lk-gate`（HTTP/2 mTLS）、`lk-node`（mTLS HTTP/2 心拍・間接 ping）、他 `lk-live` ピア（投票・間接確認） | SVID `/live/<instance>`。リーダ選出なし（設定された静的 `peers` 集合上のランデブーハッシュ、[[0024]] 決定 3；gossip メンバーシップは持たず [[0008]] 決定 7 を条項改訂）。`/sys/node-identities` 読取権限を持ち、watch キャッシュ初期同期完了前は全 `Nayutar::Node` トラフィックを fail-closed 拒否し、非失効レコードの `{activeSerialHex, previousSerialHex}` に一致する `Nayutar::Node` 証明書シリアルの心拍のみ受理（[[0111]]・[[0112]]）。書込は `lk-gate` の `POST /sys/nodes/{node}/transition`（確定遷移・退避許可 CAS）のみ |
| `cmd/lk-node` | ワーカーノード上のユニット実行・ノード登録・死活心拍送信・ノード所有ステータス／健全性／インベントリ報告・ログ応答デーモン（詳細は [[0114]]） | 禁止 | `lk-gate`（HTTP/2 mTLS）、設定された `lk-live` 群（mTLS HTTP/2 心拍）、他 `lk-node`（死活リスナー中継 ping）、ローカル containerd・CNI・nftables・CSI | SVID `/node/<node>` → `ActorID = node:<node>`。自ノード登録（`PUT /sys/nodes/{node}`：create-only、自ノード本人のみ、既存時は `ErrExists`→`409 Conflict`、`state`/`since`/`evictable` の直接書換不可）、自ノード `/sys/node-health/<node>`・`/sys/node-inventory/<node>`、自ノード配置済み `unit` のノード所有 9 接頭辞 `status`（[[0098]]・[[0114]]・[[0119]]）およびボリュームのノード所有 `status`（[[0117]]）のみ書込（ノード制限 [[0112]]；全 `Nayutar::Node` 書込 `Txn` で `Cmp(ModRev("/sys/node-identities/<node>") == identityRev)` を原子比較し非失効・シリアル一致の SVID のみ許可）。死活リスナー（中継 ping）でも `/sys/node-identities` watch キャッシュ初期同期完了前は全 `Nayutar::Node` トラフィックを fail-closed 拒否し、同期後は非失効証明書シリアル ∈ `{activeSerialHex, previousSerialHex}` を検証（[[0111]]・[[0114]]） |
| `cmd/lk` | 人間および AI 運用エージェント向けの宣言適用・取得・監視・削除・内省・ログ・管理 CLI（詳細は [[0113]]） | 禁止 | `lk-gate`（HTTP/2 mTLS） | SVID `/user/<user>` → `ActorID = user:<user>` または `user:<user>/<fieldManager>`（URI フラグメント不使用）。Cedar 認可されたテナント・オブジェクト操作・ログ取得（`GetLogs`）・管理操作を実行 |

**`ActorID` と SVID の分離契約**：`lk-gate` の `ScopeResolver` が検証済み mTLS SVID を `(ActorID, Scope)` へ写像する。`spiffe://` 形式の `ActorID` は [[0093]] および `core/resource/objects.go:183` の不変条件に従い `unit` 主体のみに限定し、コントローラ・スケジューラ・ノード・利用者には上記プレフィックス形式（`controller:<name>`・`node:<node>`・`user:<user>` / `user:<user>/<fieldManager>`）を割り当てる（詳細表は [[0111]]）。

### 3. クラスタ `/sys/` キーファミリー全一覧と保護 `Keyspace.lean` 変更（[[0022]] 決定 4・[[0092]] 決定 1 の改訂）

本節を Nayutar の全 `/sys/` キーファミリーの**唯一の正準一覧**とする（[[0022]] 決定 4 および [[0092]] 決定 1 の `/sys/` 配下列挙を本節で包括改訂する；確定済み ADR ファイル自体は編集しない）。各ファミリーに対応する HTTP ルート・許可書込主体・Cedar アクションの正準対応表は [[0112]] が所有し、他の ADR は本節および [[0112]] を参照して重複列挙や序数呼びを行わない。

#### 3.1 全 `/sys/` キーファミリー一覧（計 18 ファミリー：既存 4＋追加 14）

すべての `/sys/` キーファミリーはクラスタ共通キーであり、`Key.Rel()` は `ErrInvalid` で拒否する（`core/store/keyspace/keyspace.go:178-179`）。

| キー形 | `keyspace.Family` | セグメント文法・書込者／維持方式 | 所管 ADR |
| --- | --- | --- | --- |
| `/sys/tenants/<tenant>` | `FamilyTenant`（既存） | `<tenant>`: RFC 1123 ラベル 1..63B。管理者操作で `tenant.Registry` が書込 | [[0022]] |
| `/sys/nodes/<node>` | `FamilyNode`（既存） | `<node>`: `ValidateNode`（キー空間 1..253B；join トークン発行とノード登録層で RFC 1123 ラベル 1..63B を強制 [[0111]]・[[0114]]）。登録（`PUT /sys/nodes/{node}`：create-only、同一 `Store.Txn` で `Cmp(ModRev("/sys/node-identities/<node>") == identityRev)` を比較）は**自ノードのみ**（管理者はノード登録を行わず join トークンのみ発行、[[0111]]・[[0112]]）、管理者専用 `DELETE /sys/nodes/{node}` は失効を包含、確定遷移は `lk-live` のみ | [[0024]]・[[0091]] |
| `/sys/liveness/evictions` | `FamilyEvictionBudget`（既存） | 単一キー。退避許可予算（`lk-live` の遷移ルート経由で `liveness.Registry` が CAS 更新） | [[0024]] |
| `/sys/node-health/<node>` | `FamilyNodeHealth`（既存） | `<node>`: `ValidateNode`。`cordon` は管理者、`devices`/`links`/`network.appliedRev`（WireGuard・nft 適用済みストアリビジョン、[[0124]]）は自ノード（全 `Nayutar::Node` 書込 `Txn` 共通の `/sys/node-identities/<node>` `ModRev` 比較付き、ノード失効時は同一 `Txn` で削除）。`controller:subnet-ipam`（リース回収フェンス判定、[[0124]]）・`lk-scheduler`・自ノード・管理者が読取 | [[0092]]・[[0124]] |
| `/sys/leaders/<role>/<slot>` | `FamilyLeader`（追加） | `<role>`: RFC 1123 ラベル（初期役割 `reconciler`・`scheduler`・`compactor`）、`<slot>`: `heartbeat` \| `term`。各役割主体が自役割のみ CAS | [[0110]] |
| `/sys/gate-replicas/<instance>` | `FamilyGateReplica`（追加） | `<instance>`: RFC 1123 ラベル 1..63B。各 `lk-gate` レプリカ自身が**全 `watchcache` を開く前に** `lk-gate` 内部ストア経路から書き込む（外部 HTTP 書込ルートなし）。`GET` は管理者および `compactor` 向け。レプリカは正常終了時に自キーを削除し、`replicaStaleTimeoutMs × 3` を超えて陳腐化したキーは `compactor` リーダが削除する（[[0007]] 決定 5 改訂・[[0023]] 決定 9 参照） | [[0109]]・[[0110]] |
| `/sys/ca/bundle` | `FamilyCABundle`（追加） | 単一キー。公開トラストバンドル（`roots`・`activeIntermediates` 等、`lk-gate` CA 初期化・ローテーション時のみ書込） | [[0111]] |
| `/sys/ca/signers/<id>` | `FamilyCASigner`（追加） | `<id>`: RFC 1123 ラベル。値全体を [[0118]] の `NYTRENC1` `EncryptedStore` で暗号化（HTTP 非公開；旧案 `/sys/ca/keys/` は廃止） | [[0111]]・[[0118]] |
| `/sys/csr/<id>` | `FamilyCSR`（追加） | `<id>`: RFC 1123 ラベル。CSR 申請・承認・発行・却下状態 | [[0111]] |
| `/sys/join-tokens/<tokenId>` | `FamilyJoinToken`（追加） | `<tokenId>`: `[a-z0-9]{6}`。`boundNode`（1..63B ラベル）必須、ハッシュのみ保存 | [[0111]] |
| `/sys/node-identities/<node>` | `FamilyNodeIdentity`（追加） | `<node>`: `ValidateNode`（登録層で 1..63B ラベル強制）。`activeSerialHex`・`previousSerialHex`・更新 `generation`・失効トゥームストーン（`revoked=true`）を保持。`lk-gate` がブートストラップ・更新・管理者専用 `POST /sys/node-identities/{node}/revoke`（Cedar `RevokeNode`：`/sys/nodes/<node>` の有無を問わず既存主体へトゥームストーン書込＋同一 `Txn` で `/sys/nodes/<node>`［存在時］・`/sys/node-inventory/<node>`・`/sys/node-health/<node>` を削除）・`DELETE /sys/nodes/{node}`（失効包含）で維持。`PUT /sys/nodes/{node}`・自己更新 `POST /sys/csr`・`/sys/node-inventory/<node>`・`/sys/node-health/<node>`・`unit`/ボリュームのノード所有 `PatchStatus` を含む**すべての `Nayutar::Node` 書込 `Txn`**がシリアル照合時の本キー `ModRev` を同一 `Txn` で比較する。`lk-gate`（全ルート・watch キャッシュ）・`lk-live`（心拍・同ファミリー読取可）・`lk-node` 死活リスナー（中継 ping・同ファミリー読取可）はいずれも `/sys/node-identities` watch キャッシュの初期同期完了まで全 `Nayutar::Node` トラフィックを fail-closed 拒否し、同期後は `Nayutar::Node` 証明書シリアル ∈ `{activeSerialHex, previousSerialHex}` かつ `revoked=false` を強制する（Cedar `forbid` 単体では同一 SPIFFE ID の世代区別ができないためシリアル照合が世代分離を担う）。さらに `lk-gate` は失効またはシリアル離脱時に開放済み `Nayutar::Node` watch／ストリームを即座に終了する | [[0111]]・[[0112]]・[[0114]]・[[0124]] |
| `/sys/policies/<name>` | `FamilyPolicy`（追加） | `<name>`: RFC 1123 ラベル。クラスタ Cedar ポリシー文書（管理者のみ書込） | [[0112]] |
| `/sys/policy-entities/<name>` | `FamilyPolicyEntity`（追加） | `<name>`: RFC 1123 ラベル。静的 Cedar エンティティ定義（管理者のみ書込） | [[0112]] |
| `/sys/node-inventory/<node>` | `FamilyNodeInventory`（追加） | `<node>`: `ValidateNode`。`allocatable.{cpuMillicores,memoryBytes}`・`devices`・`csiDrivers`・`address`（ログ中継先、必須・非ワイルドカード）・`livenessAddress`（`lk-live`・他ノードからの死活／中継 ping 先）・`underlay`（`{v4, v6, wgPublicKey, wgListenPort, peerStaleTimeoutMs}`；`underlay.peerStaleTimeoutMs` は当該ノードの WireGuard ピア自己フェンス上限時間・[[0124]] の回収フェンス (b) 判定用）・`hostPorts.allowedRanges`（ノード許可ホストポート範囲；`lk-scheduler` の F-hostPort フィルタが判定し、`lk-gate` はユニット受理時にテナント級 Cedar `BindHostPort` のみ検査、`lk-node` が多層防御として範囲外ユニットを拒否）を保持し自ノードが報告（旧案 `/sys/node-storage` は廃止；ノード失効時は同一 `Txn` で削除） | [[0114]]・[[0116]]・[[0117]]・[[0121]]・[[0124]] |
| `/sys/host-ports/<node>/<proto>/<port>` | `FamilyHostPort`（追加） | `<node>`: `ValidateNode`、`<proto>`: `tcp`\|`udp`、`<port>`: `1..65535`。値に所有 `tenant`・`unit` を記録。外部書込ルートなし。`Objects` が `spec/placement` 更新・解除・`unit` 削除と同一 `Store.Txn` で維持し、テナント排出時に解放 | [[0116]] |
| `/sys/tenant-networks/<tenant>` | `FamilyTenantNetwork`（追加） | `<tenant>`: `ValidateTenant`（1..63B ラベル）。クラスタ全体のテナント CIDR。`lk-gate` 管理者ルートで書込 | [[0124]] |
| `/sys/subnet-leases/<node>/<tenant>` | `FamilySubnetLease`（追加） | `<node>`: `ValidateNode`、`<tenant>`: `ValidateTenant`。ノード別サブネットリース。`lk-reconciler` 内の `controller:subnet-ipam` が `lk-gate` 経由で書込 | [[0124]] |
| `/sys/cidr-quarantine/<family>/<prefix-key>` | `FamilyCIDRQuarantine`（追加） | `<family>`: `v4` \| `v6`、`<prefix-key>`: マスク済み正規プレフィックスの `<addr>_<bits>` 単一セグメント符号化（`v4` は正規ドット 10 進＋`_`＋`1..32`［例 `10.20.0.0_16`］、`v6` は完全展開小文字 16 進 32 桁（`[0-9a-f]{32}`）＋`_`＋`1..128`［例 `fd000000000000000000000000000000_48`］；`/0`・先頭ゼロ・ホストビット非ゼロは拒否）。値 `{releasedAt, releasedBy, untilMs}`。書込者は `controller:subnet-ipam`（`lk-gate` 経由・`reconciler` `term` フェンス付き；リース回収時の隔離記録と満了後削除）およびテナント削除ドレイン・2 段階 CIDR 縮小確定・`/sys/tenant-networks/<tenant>` 管理削除時の `lk-gate` 内部 `Txn`（外部ルートなし）；読取者は `lk-gate`（CIDR 重複・隔離検査）・管理者・`controller:subnet-ipam` | [[0124]] |

#### 3.2 `/sys/` 以外の扱いと不採用キーファミリーの明記

- **ホストポート索引が `/sys/` ファミリーである理由**：ワーカーノード上の `(hostIP, hostPort, protocol)` は**全テナントが共有する物理ポート空間**であり、テナント配下 `/t/<tenant>/...` の索引では異テナント間のポート衝突を単一 `Txn` で検出できない。したがってクラスタ共通キー `/sys/host-ports/<node>/<proto>/<port>` を用い、[[0026]] の `ref/` 逆参照索引と同じく `core/resource.Objects` が `unit` の配置・解除・削除 `Txn` の内部で原子的に維持する（外部書込ルートは置かない）。
- **保存時暗号化（[[0118]]）**：保存時暗号化用の `/sys/` キーファミリーは存在しない。暗号化鍵リングは `lk-gate` ローカルの `0600` LKAL ファイルで管理し、各暗号文は自己記述バイナリ形式 `NYTRENC1` に鍵識別子・ラップ済み DEK・ナンスを内蔵するため、ストア上に暗号化メタデータ用 `/sys/` キーを置かない。
- **その他**：`dependsOn` の循環検出はコントローラ内で行うため専用キーファミリーを持たない（[[0119]]）。テナント委任ポリシー（`auth.nayutar/policy`）は現行スコープ外として延期する（[[0112]]）。

#### 3.3 ユーザー所有保護 Lean モデル `spec/Nayutar/Keyspace.lean` の変更宣言

`spec/Nayutar/Keyspace.lean` は `spec/Nayutar/Envelope.lean`（`Keyspace.rel`）・`spec/Nayutar/Refs.lean`（`Keyspace.parseRel`）・`spec/Nayutar/K8sMap.lean`（`Keyspace.encode`）から直接 `import` され、さらに `spec/Nayutar/Envelope.lean` を経由して `spec/Nayutar/OrderedSet.lean`・`spec/Nayutar/Ownership.lean`・`spec/Nayutar/Patch.lean`（`OrderedSet` も併用）へ推移的に到達するため、これら 6 つの `Statements/*.lean` ファイルの推移的 import 閉包に属する**ユーザー所有保護ファイル**である（[[0042]]）。

- **変更対象となる保護定義（`spec/Nayutar/Keyspace.lean`）**：
  - `inductive Nayutar.Keyspace.Family`：上記追加 14 ファミリーのコンストラクタ（`leader`・`gateReplica`・`caBundle`・`caSigner`・`csr`・`joinToken`・`nodeIdentity`・`policy`・`policyEntity`・`nodeInventory`・`hostPort`・`tenantNetwork`・`subnetLease`・`cidrQuarantine`）を追加する。
  - `structure Nayutar.Keyspace.Key`：追加ファミリーに必要なセグメント欄（`role`, `leaderSlot`, `instance`, `id`, `tokenId`, `name`, `proto`, `port`, `ipFamily`, `prefixKey` 等；`nodeIdentity` は既存の `node` 欄を共有し、未使用欄は空文字・0 を強制）を追加する。
  - `Nayutar.Keyspace.rel`・`Nayutar.Keyspace.encode`・`Nayutar.Keyspace.parse`：全追加 14 ファミリーに対し `rel = none` と正規絶対キーの往復 `encode` / `parse` を実装する。
- **推移的 import により `lake comparator` の再検証対象となる保護定理主張（6 ファイル・計 58 定理、主張文面の変更は不要）**：
  - `spec/Nayutar/Statements/Envelope.lean`（10 定理：`create_is_stored`〜`stale_revision_is_rejected`）
  - `spec/Nayutar/Statements/Refs.lean`（8 定理：`accepted_refs_well_placed`〜`delete_clears_index`）
  - `spec/Nayutar/Statements/K8sMap.lean`（5 定理：`k8smap_roundtrip_canonical`〜`k8smap_deterministic`）
  - `spec/Nayutar/Statements/OrderedSet.lean`（9 定理：`entries_strictly_sorted`〜`renumber_preserves_order`）
  - `spec/Nayutar/Statements/Ownership.lean`（16 定理：`plan_scope_and_frame`〜`cas_atomic_pair`）
  - `spec/Nayutar/Statements/Patch.lean`（10 定理：`apply_empty`〜`patchStatus_is_stored`）
- **適用境界**：コーディングエージェントは保護ファイルを編集してはならない。対応する Go (`core/store/keyspace`) および DRT (`nayutar-drt keyspace`) の変更より前に、**ユーザーがリポジトリ外パッチとして `spec/Nayutar/Keyspace.lean` を適用する**。

#### 3.4 受理済み ADR の条項レベル改訂（[[0022]] 決定 8・9 および [[0007]] 決定 5）

受理済み ADR ファイル自体は一切編集せず、本 ADR により次の 2 条項を条項単位で改訂する。

1. **[[0022]] 決定 8（および 2 段階削除の決定 9）の改訂 — テナント排出時のクラスタ共通 `/sys/` 状態解放**：
   - 現行の `core/store/tenant/registry.go:278-325`（`drainAndDelete`）は、`/sys/tenants/<tenant>` が `.terminating` の `termRev` フェンス下で `/t/<tenant>/*` のみを生の `store.OpDelete` で削除するため、`Objects.Delete` が呼ばれず、当該テナントがクラスタ共通 `/sys/` 空間に保有するエントリが残留する。
   - 本改訂により、テナントが `.terminating` にある間の排出 `Store.Txn` 列は、同一のテナントフェンス `Cmp(ModRev("/sys/tenants/<tenant>") == termRev)` の下で `/t/<tenant>/*` の削除に加えて次の順序でクラスタ共通 `/sys/` 状態を解放し、すべて完了した後に `/sys/tenants/<tenant>` を削除する：
     1. 当該 `<tenant>` に属する `/sys/host-ports/<node>/<proto>/<port>` の全エントリ（共有レコード内の該当要素を含む；ホストポート索引値は所有する `tenant` と `unit` を記録し、正確な解放を保証する、[[0116]]）。
     2. 全ノード上の `/sys/subnet-leases/<node>/<tenant>`（[[0124]]）。
     3. 最後に `/sys/tenant-networks/<tenant>` を削除し、同一 `Txn` で解放済み CIDR を `/sys/cidr-quarantine/<family>/<prefix-key>` へ記録する（隔離期間と解除規則は [[0124]] に従う）。
2. **[[0007]] 決定 5 の改訂および [[0023]] 決定 9 のプロセス内追いつきバイパス — 複数 `lk-gate` レプリカ横断のコンパクション**：
   - 受理済み [[0007]] 決定 5 は単一プロセス内のキャッシュのみを前提に「全キャッシュが変更を受け取り終えたリビジョンまで `Compact` する」と定めており、受理済み [[0023]] 決定 9 はプロセス内の `Manager.Compact`（`core/store/watchcache/manager.go:111-167`）による最大 3 秒の追いつき待ちを定めていた（複数 API サーバ横断の境界集約は後続 ADR へ委譲）。
   - 本改訂（および [[0110]] 決定 1.1）により、各 `lk-gate` レプリカは**いずれの `watchcache` を開くよりも先に** `lk-gate` 内部ストア経路から `/sys/gate-replicas/<instance>` を公開し（外部 HTTP 書込ルートなし；`GET` は管理者および `compactor` 向け）、`replicaPublishIntervalMs` ごとに `watchcache.Manager.CompactBound()`（`core/store/watchcache/manager.go:78-103`；開放キャッシュ 0 件時は `CurrentRev`）を更新し、正常終了時に自キーを削除する。設定検証では **`replicaStaleTimeoutMs > 3 × replicaPublishIntervalMs`** を必須とする（既定 `15000 > 3 × 2000 = 6000`）。
   - `compactor` リーダは Lease なし生存判定窓（既定 `compaction.replicaStaleTimeoutMs = 15000`）内に生存が確認された全レプリカの最小閉じたリビジョンを上限として `Store.Compact` を直接呼び出し（追加保護幅 `compaction.minRetainedRevisions` を設定する場合はそれを差し引く）、`replicaStaleTimeoutMs × 3` を超えて陳腐化したレプリカキーを削除する。
   - **[[0023]] 決定 9 の `Manager.Compact` 追いつき待ちをバイパスしても安全である理由**：レプリカ横断コンパクションでは `compactor` が他レプリカのローカル `Manager.Compact` 追いつき待ちを経由せず `Store.Compact` を直接呼ぶ。コンパクションに追い越されたリストまたは watch（初期リスト中の未準備キャッシュ・陳腐化除外後に復帰したレプリカ・交代直後の遅延 `Compact` による追い越しを含む）は、`etcdstore.Store.Watch` が `store.ErrCompacted`（`core/store/etcdstore/etcdstore.go:265`）で上流 watch を閉じ、`watchcache` が全件再リスト（`core/store/watchcache/watchcache.go:473-529`）を行い、影響を受けた下流 watch を `ErrTooOld` / `410 Gone`（`core/store/watchcache/watch.go:267-278`）で終了させてクライアントへクリーンな再リストを促すため安全である（[[0023]] 決定 9 の「初期状態を読み終えていないキャッシュは読み込みがコンパクションに追い越されたら読み直す」契約と整合する）。

### 4. 各プロセスの LKAL 設定ファイル・LKAL v0.3 スキーマ・CLI フラグ契約

[[0001]] 前提 3 および `cmd/dev-etcd`（`config/dev.lkal`・`config/dev.schema.lkal`、`cmd/dev-etcd/main.go:82-90`、[[0027]]・[[0095]]）にならい、すべてのバイナリは **YAML を一切受け付けず、1 バイナリにつき 1 設定ファイル（`.lkal`）で構成する**。

- **デーモン専用 CLI フラグ規則（`lk` CLI は [[0113]] 所管）**：`-config <path.lkal>` と `-version` のみに限定するフラグ規則は **5 つの常駐デーモン**（`lk-gate`・`lk-reconciler`・`lk-scheduler`・`lk-live`・`lk-node`）専用であり、対話・運用 CLI の `cmd/lk` のフラグ・サブコマンド体系は [[0113]] が定義する。常駐バイナリの運用サブコマンド（例：`lk-gate init` [[0111]]、`lk-gate re-encrypt` [[0118]]）は許可するが、その入力も LKAL ファイルから読み込む。スキーマ違反・未知欄・ファイル欠落はいずれも何も起動せず終了コード `2` で fail-closed 終了する。
- **製品経路の h2c 禁止**：すべての製品リスナー・クライアントは **TLS 1.3 mTLS のみ**とし、設定スキーマに `allowInsecureH2C` 欄を置かない（`wire.ConfigureServer` の `allowH2C = true` や `wire.NewH2CClient` は `core/wire` 内部テスト専用に封じ込める）。

各常駐制御面スキーマは `core/controlplane/config/`（`lk-node` は既存 `core/node/node.schema.lkal` の拡張 [[0114]]、`lk` は `cmd/lk/config.schema.lkal` [[0113]]）に埋め込む。

1. **`gate.lkal` / `gate.schema.lkal`（`id = "nayutar:config/gate/0.1"`）**：
   - `trustDomain`（必須文字列、`identity.ParseTrustDomain` 適合）、`instanceId`（必須 RFC 1123 ラベル；SVID `/gate/<instance>` および `/sys/gate-replicas/<instance>` キーと一致）。
   - `listen`（必須レコード）：`addr`（必須 `host:port`）、`tls`（`certFile`・`keyFile`・`clientCAFile`；TLS 1.3 mTLS 必須）。
   - `bootstrapListen`（必須レコード）：未参加ノードの `POST /sys/bootstrap/node` と `GET /sys/ca/bundle` 専用リスナー（`addr`・サーバ TLS 1.3 設定、クライアント証明書は要求しない）。
   - `healthListen`（必須レコード）：`addr`（既定 `"127.0.0.1:10443"` 等の管理専用リスナー）。
   - `etcd`（必須レコード）：`endpoints`（文字列リスト 1〜7 件、本番は `https://`＋mTLS、ループバック開発クラスタのみ `http://` 可）、`dialTimeoutMs`（既定 `5000`）。
   - `watchCache`（任意レコード）：`capacity`（既定 `10000`）・`windowSec`（既定 `150`）・`maxCapacity`（既定 `102400`）・`readWaitMs`（既定 `3000`）・`bookmarkIntervalSec`（既定 `60`）（[[0007]]・[[0023]] の既定値）。
   - `limits`（任意レコード）：`maxBodyBytes`（既定 `1048576`［`1 << 20` = 1 MiB；[[0029]] および `core/wire/handler.go:32` の `wire.DefaultMaxBodyBytes` をそのまま維持する］）・`maxListLimit`（既定 `1000`）（`core/wire/handler.go:31-34`）。
   - `shutdown`（任意レコード）：`drainDelayMs`（既定 `5000`）・`gracePeriodMs`（既定 `30000`）。
   - 拡張サブレコード：`compaction`（`replicaPublishIntervalMs`［既定 `2000`］・`replicaStaleTimeoutMs`［既定 `15000`、Lease なし生存判定窓；起動時設定検証で **`replicaStaleTimeoutMs > 3 × replicaPublishIntervalMs`** を必須とし、違反時は終了コード `2` で fail-closed 終了。`replicaStaleTimeoutMs × 3` 超過キーを `compactor` が削除］・`minRetainedRevisions`［任意追加保持幅］および `replication` 含む `compactor` 役割設定 [[0110]]）・`ca`（[[0111]]）・`authz`（[[0112]]）・`encryption`（[[0118]]）。（死活集約設定は `live.lkal` へ分離するため持たない。）
2. **`reconciler.lkal` / `reconciler.schema.lkal`（`id = "nayutar:config/reconciler/0.1"`）**：
   - `trustDomain`（必須）、`gate`（必須：`url`（`https://` のみ）・`caFile`・`certDir` またはコントローラ別 SVID 鍵設定）。
   - `controllers`（必須レコード）：`enabled`（文字列リスト、初期値 `["workload"]`；後続 ADR の `job`・`endpoints`・`volume`・`subnet-ipam` 等をここに追加）、`resyncIntervalMs`（既定 `30000`）・`requeueBaseMs`（既定 `20`）・`requeueMaxMs`（既定 `5000`）・`watchBackoffMs`（既定 `10`）（`core/controller/runner.go:20-27`）。
   - `healthListen`（必須）、`shutdown`（任意：`gracePeriodMs` 既定 `30000`）、`replication`（[[0110]] `reconciler` 役割設定）。
3. **`scheduler.lkal` / `scheduler.schema.lkal`（`id = "nayutar:config/scheduler/0.1"`）**：
   - `trustDomain`（必須）、`gate`（必須：`url`・`caFile`・`certFile`・`keyFile`）。
   - `scheduler`（必須レコード）：`mode`（列挙 `.minimal` | `.full`、既定は [[0121]] 実装までは `.minimal`、実装後は `.full` へ切替可能）、`resyncIntervalMs`・`requeueBaseMs`・`requeueMaxMs`・`watchBackoffMs`。
   - `healthListen`（必須）、`shutdown`（任意：`gracePeriodMs` 既定 `30000`）、`replication`（[[0110]] `scheduler` 役割設定）。
4. **`live.lkal` / `live.schema.lkal`（`id = "nayutar:config/live/0.1"`）**：
   - `trustDomain`（必須）、`instanceId`（必須 RFC 1123 ラベル）。
   - `gate`（必須：`url`・`caFile`・`certFile`・`keyFile`；`/sys/nodes` watch・`/sys/node-identities` watch［`Nayutar::Node` 心拍のシリアル照合用］・`/sys/nodes/{node}/transition` 用）。
   - `listen`（必須：`addr`・TLS 1.3 mTLS 鍵設定；`lk-node` 心拍と `lk-live` ピア間投票・間接確認の受付用）。
   - `peers`（必須リスト：構成された全 `lk-live` レプリカの `{id, endpoint}` 一覧；[[0024]] 決定 3 のランデブーハッシュ入力。静的設定とし gossip メンバーシップは持たないため、[[0008]] 決定 7［集約器間 SWIM gossip］を本条項で改訂する）。
   - `liveness`（任意レコード：`core/liveness.AggregatorConfig` の `Engine`・`TickInterval`・`StoreTimeout` 項目、`core/liveness/aggregator.go:36-43`）。
   - `healthListen`（必須）、`shutdown`（任意：`gracePeriodMs` 既定 `30000`）。（`lk-live` はリーダなしのため `replication` 欄を持たない。）
5. **`node.lkal`（`core/node/node.schema.lkal` 拡張）および `lk` CLI 設定**：
   - `node.lkal` は既存の `core/node/node.schema.lkal` を拡張し、`gate`（信頼ルート欄は `caBundleFile`・`caPin`、初回ブートストラップ時はいずれか必須の `at-least-one` 制約、[[0111]]）・`liveness`（`lk-live` エンドポイント一覧）・`dns`・`csi`・`projected`・`securityPolicy`・`network`（[[0124]]）・`healthListen` サブレコードを収容する（詳細は [[0114]]）。`lk` CLI 設定は [[0113]] が定める。

### 5. 既存ライブラリの配線

各バイナリは既存の検証済みライブラリをそのまま組み合わせ、純粋核や不変条件の重複実装を行わない。

1. **`cmd/lk-gate`**：
   - etcd v3.6 クライアント（`*clientv3.Client`）を生成して `etcdstore.New(client)`（`core/store/etcdstore/etcdstore.go:37`）へ渡し、[[0118]] の `EncryptedStore` ラッパを被せて単一の `store.Store` ルートを得る。
   - `tenant.NewRegistry(root)`（`core/store/tenant/registry.go:71`）、`liveness.NewRegistryWithClock(root, clk)`（`core/liveness/registry.go:45`）、`nodehealth.NewRegistryWithClock(root, clk)`（`core/nodehealth/registry.go:33`）、`watchcache.NewManager(root, wcCfg)`（`core/store/watchcache/manager.go:32`）、および `core/leader`（[[0110]]）・CA（[[0111]]）・Cedar 認可器（[[0112]]）を構築する。
   - 種別スキーマ表 `resource.Schemas` を構築し、`work.Schemas()`（`workload`/`unit` は `ValidateWorkloadSpec` [`core/work/admission.go:47`]・`ValidateUnitSpec` [`core/work/admission.go:31`] 束縛済み、[[0101]]）と `netpol` スキーマおよび後続 ADR の種別スキーマをすべて登録する。
   - `wire.New(wire.Config{Registry, Caches, TrustDomain, Schemas, Authorizer, ScopeResolver, Authenticate, ...})`（`core/wire/handler.go:38-70`）を構築し、`/sys` ハンドラおよび [[0111]]・[[0112]] の認証・認可ミドルウェアを接続して `wire.ConfigureServer(srv, false)`（`core/wire/http2.go:18`、h2c 常に無効）で TLS 1.3 `h2` サーバと `bootstrapListen` を起動する。**製品起動時は `Authenticate != nil` と `DefaultPrincipal == (identity.Principal{})` を必須とし、未設定は起動失敗させる**（`core/wire/handler.go:339-343` の暫定フォールバックを製品経路から除去する、[[0112]]）。
   - 各 `lk-gate` レプリカは起動時に**いずれの `watchcache` を開くよりも先に**内部ストア経路で `/sys/gate-replicas/<instance>` を公開し（外部 HTTP 書込ルートなし）、以降 `compaction.replicaPublishIntervalMs` ごとに自レプリカの閉じたリビジョン（`watchcache.Manager.CompactBound()`、`core/store/watchcache/manager.go:78-103`；開放キャッシュ 0 件時は `CurrentRev`）を更新し、正常終了時に自キーを削除する（設定検証で `replicaStaleTimeoutMs > 3 × replicaPublishIntervalMs` を強制）。`compactor` リーダ選出ループ（[[0110]]）は選出中レプリカのみがコンパクションを実行し、Lease なし生存判定窓（`compaction.replicaStaleTimeoutMs`）内に生存が確認された全 `/sys/gate-replicas/*` の最小閉じたリビジョン `minLiveClosedRev`（追加保護幅を設定時は `max(0, minLiveClosedRev - compaction.minRetainedRevisions)`）を上限として決定し、`replicaStaleTimeoutMs × 3` を超えて陳腐化したレプリカキーを `term`＋`ModRev` CAS `Store.Txn` で削除する。レプリカ横断コンパクションは [[0023]] 決定 9 の `Manager.Compact`（`core/store/watchcache/manager.go:111-167`）プロセス内追いつき待ちをバイパスして `Store.Compact`（`core/store/store.go:157`）を直接呼ぶ（決定 3.4）。`Store.Compact` は `Store.Txn` ではないため、`compactor` は呼び出し直前に `Cmp(ModRev("/sys/leaders/compactor/term") == termRev)` を確認する `Store.Txn` ガードを実行して競合窓を狭めた上で `Store.Compact` を呼ぶ（原子的フェンスにはならないが、コンパクションは冪等かつ単調であり、追い越されたリスト／watch は `store.ErrCompacted`［`core/store/etcdstore/etcdstore.go:265`］と `ErrTooOld` / `410 Gone`［`core/store/watchcache/watch.go:267-278`］で安全に再リストする、[[0023]] 決定 9・[[0110]]）。
2. **`cmd/lk-reconciler`**：
   - `wire.NewTLSClientWithNet`（`core/wire/http2.go:70`、`sim.Net` 注入可能）で `lk-gate` に接続し、決定 6 の `WireBackend` と HTTP/2 `WatchBackend` を構築する。
   - [[0110]] の `reconciler` リーダ選出とキャッチアップバリアを完了したアクティブレプリカのみが、有効なコントローラ群（初期は `WorkloadControllerScope(tenant)` [`core/controller/scope.go:605`] 上の `RunnerCore`＋`ExecuteWorkloadReconcile`＋`ReconcileWorkload`）を起動する。`GET /sys/tenants?watch=true` を監視し、`.active` テナントのコントローラを起動し、`.terminating` または削除でコンテキストをキャンセルして停止する。
3. **`cmd/lk-scheduler`**：
   - `wire.NewTLSClientWithNet` と `WireBackend` を構築し、`GET /sys/tenants?watch=true`（`SysTenants`）・各テナントの `work.nayutar/unit` watch・`/sys/nodes?watch=true`・`/sys/node-health?watch=true`・`/sys/node-inventory?watch=true`・`/sys/host-ports?watch=true`・`/sys/subnet-leases?watch=true`（`SysSubnetLeases`、[[0121]]・[[0124]]）を購読する。
   - [[0110]] の `scheduler` リーダ選出とキャッチアップバリアを完了したアクティブレプリカのみが配置書き込みを発行する。初期モード（`.minimal`）では既存の `controller.UnitPlacementControllerScope`（`core/controller/scope.go:631`）上で `ExecutePlacementReconcile`＋`ReconcilePlacement`＋`work.SelectPlacementNode`（`core/work/bridge.go:570`）を駆動し、[[0121]] の `.full` モードでも同一の `UnitPlacementControllerScope`・同一の `ActorID = controller:unit-placement`（[[0104]]）・同一の `WireBackend` 上で Quint/ITF 検証済みスケジューラ核を駆動する。
4. **`cmd/lk-live`**：
   - `core/liveness.Aggregator`（`core/liveness/aggregator.go:36-60`）のストア依存（現行 `AggregatorConfig.Store`）を `lk-gate` 向け HTTP/2 mTLS クライアント（`GET /sys/nodes?watch=true`・`GET /sys/node-identities?watch=true` および `POST /sys/nodes/{node}/transition`）へ適合させ、`core/liveness` の純粋判定核（`phi`・`hrw`・`budget`・`relay`・`detector`、[[0024]]）を無変更で駆動する。
   - `lk-node` からの心拍および `lk-live` ピア間の投票・間接確認を `live.lkal` の mTLS HTTP/2 `listen` 上で受け、`/sys/node-identities` watch キャッシュの初期同期完了前は全 `Nayutar::Node` トラフィックを fail-closed 拒否し、同期後はすべての `Nayutar::Node` 心拍について `/sys/node-identities/<node>` の非失効レコードの `{activeSerialHex, previousSerialHex}` と証明書シリアルを照合して不一致・失効を fail-closed 拒否したうえで、確定遷移のみを `lk-gate` へ CAS 送信する（[[0111]]・[[0112]]）。

### 6. `wire.Client` 上のコントローラ `Backend` と HTTP/2 越しの失敗契約

[[0051]] 決定 1 に従い、`core/controller` に `WireBackend`（`controller.Backend` 実装、`core/controller/roc.go:411-423`）と HTTP/2 watch アダプタを追加する。`RunnerCore` の同期契約（[[0069]]）・`InScope` 検査（[[0051]] 決定 2）・純粋調整核（`workload.go`・`placement.go`）は変更しない。

1. **Watch 抽象の一般化**：
   - `core/controller/runner.go:153-160` の `WatchSource`（現行は `*watchcache.Cache` 直接参照）を、`Watch(ctx, fromRev, sendInitialEvents)` と `List(ctx)` を持つ最小インターフェース `WatchBackend` へ抽象化する。既存の `*watchcache.Cache` アダプタをそのまま残して既存試験と `clustersim` の後方互換を保ちつつ、`wire.Client.Watch`（`core/wire/client.go:501-542`）を実装する `WireWatchBackend` を追加する。
2. **`HasBackRef`・`ListNodes`・`ListNodeHealth` の HTTP/2 対応**：
   - `WireBackend.HasBackRef` は `GET /t/{tenant}/ref/{targetQKind}/{targetName}/{sourceQKind}/{sourceName}` を呼ぶ（`200 OK` → `true`、`404 Not Found` → `false`）。
   - `WireBackend.ListNodes` は `GET /sys/nodes` を呼び、応答の `revision`（スナップショット版）と `[]liveness.Record` を返す。
   - `WireBackend.ListNodeHealth(ctx, atRev)` は `GET /sys/node-health?atRev=<atRev>` を呼び、`ListNodes` と同一スナップショット版で `[]nodehealth.Record` を取得する（[[0092]] の同一版読み取り契約を HTTP/2 越しに厳密保存する）。破損レコード検知時は HTTP `422`（`kind = "unprocessable"`, `path = "node-health/<node>"`）で返し、`WireBackend` が非再投入の `nodehealth.ErrCorruptRecord` へ復元する（`ErrReadFailed` と混同させない）。
3. **HTTP/2 越しの失敗分類写像（`K502`・`ErrReadFailed`・版競合・`staleTerm`・`ErrGone`）**：

   `core/wire/errors.go:497-775`（サーバ側 `mapBackendError`）と `core/controller/roc.go:113-263`（クライアント側 `ClassifyWriteError`・`IsReadFailure`・`ShouldRequeueError`）を次の表のとおり 1 対 1 で結ぶ。

| 発生条件（サーバ応答または HTTP/2 輸送障害） | `WireBackend` が返す Go エラー | `core/controller` の分類 | 動作（[[0051]]・[[0052]]・[[0069]]・[[0094]]・[[0110]]） |
| --- | --- | --- | --- |
| 書き込み応答が HTTP `503`・`code == "K502"` | `*wire.Error`（`Status: 503, Code: K502`） | `DispositionReReadOnIndeterminate` | 盲目再送せず即座に手順 1 の最新再読込＋純粋核再評価へ戻る。上限超過で再投入 |
| **書き込み要求**（`Apply`/`ApplyExact`/`Prune`/`Delete`/`UpdateStatus`/`PatchStatus`）中の HTTP/2 接続断・ストリームリセット・応答未達・`ctx` 期限切れ | `ownership.CodeIndeterminateOutcome`（`K502`）で原因を包んだエラー | `DispositionReReadOnIndeterminate` | サーバ側 `Store.Txn` の成否が不明なため結果不明に倒す（[[0052]] D1 のワイヤ拡張） |
| 読み取り応答が HTTP `503`・`code == ""`（`ErrReadFailed`・`watchcache.ErrNotReady`・`watchcache.ErrClosed`） | `*wire.Error`（`Status: 503, Code: ""`） | `IsReadFailure == true` | その場で再試行せず、`RunnerCore` が指数バックオフで再投入 |
| **読み取り要求**（`Get`/`List`/`HasBackRef`/`ListNodes`/`ListNodeHealth`）中の HTTP/2 接続断・タイムアウト・応答読取失敗 | `fmt.Errorf("%w: %w", resource.ErrReadFailed, err)` | `IsReadFailure == true` | 副作用なしのため `K502` にせず読み取り失敗として再投入 |
| 書き込み応答が HTTP `409`・`kind == "casConflict"`・`code == ""`（`meta/revision` 不一致・版付き操作の対象不在・`CreateOnly` 既存衝突） | `*wire.Error`（`Kind: KindCasConflict`） | `DispositionRetryCAS` | 有界ジッタ付きバックオフで手順 1 へ戻る。上限超過で `ErrConflictBudgetExhausted`→再投入 |
| 書き込み応答が HTTP `412`・`kind == "staleTerm"`（[[0110]]） | `leader.ErrStaleTerm` | `DispositionFailClosed`（再試行 0・再投入なし）＋降格フック | `Runner` のステップダウンフックで即座にアクティブリーダ権を放棄してスタンバイへ戻る（[[0110]] 決定 3.4） |
| 応答が HTTP `409`（`K201`–`K206`・`kind == "conflict"`・`ErrTerminating`・`ErrFenced`）、または `400`/`401`/`403`/`404`/`413`/`415`/`422` | `*wire.Error`（そのまま返却。`Get` の `404` のみ `found=false, err=nil`） | `DispositionFailClosed` | 0 回で即返却し `SpecFailureReasons` に記録。再投入しない |
| Watch 開始前の HTTP `410 Gone`、または配信開始後の終端 `.error` イベント（`kind = .gone, status = 410`） | `*wire.Error`（`errors.Is(err, wire.ErrGone)`） | Watch 再リスト契機 | `Controller.Run` が `RelistCount` を増やし、全件再リスト＋新リビジョンから watch 再開 |
| `ListNodeHealth` で `atRev` がコンパクション済み（HTTP `410 Gone`） | `fmt.Errorf("%w: %w", resource.ErrReadFailed, err)` | `IsReadFailure == true` | `ExecutePlacementReconcile` の内部スナップショット取り直し契機として再投入（`core/controller/roc.go:130-136` の既存契約と一致） |

### 7. `lk-gate` の HTTP/2 ルート群と全ルート認証・認可境界

`core/wire.Handler` のルーティング（`core/wire/handler.go:150-189`）を拡張し、既存の `/t/{tenant}/o/...`（応答ヘッダ `Nayutar-Owner-Revision` [`core/wire/codec.go:23`] を含む所有権サブリソース）に加えて次のルート群を HTTP/2 LKAL-JSON（メディアタイプ `application/vnd.nayutar.lkal+json`、watch は NDJSON；コンテナログ `/logs` のみ `application/x-ndjson` 透過）で提供する。各 `/sys` ファミリーに対するルート・許可書込主体・Cedar アクションの正準一覧は [[0112]] が所有する。

- **テナント・ノード・死活・健全性・インベントリ**：
  - `/sys/tenants`（`GET` `?watch=true`・`POST`）、`/sys/tenants/{tenant}`（`GET`/`DELETE`；`DELETE` は決定 3.4 の [[0022]] 決定 8・9 条項改訂に従い、`.terminating` の `termRev` フェンス下で `/t/<tenant>/*`・当該テナントの `/sys/host-ports/*`・`/sys/subnet-leases/*/<tenant>`・`/sys/tenant-networks/<tenant>`［解放 CIDR を同一 `Txn` で `/sys/cidr-quarantine/<family>/<prefix-key>` へ記録］を順に解放してから `/sys/tenants/{tenant}` を削除する）
  - `/sys/nodes`（`GET` `?watch=true`）、`/sys/nodes/{node}`（`GET`・`PUT`［**create-only・自ノード本人のみ**、`core/liveness/registry.go:65-96` の `Cmp(ModRev("/sys/nodes/<node>") == 0)` に加え、全 `Nayutar::Node` 書込 `Txn` 共通の **`Cmp(ModRev("/sys/node-identities/<node>") == identityRev)`** を同一 `Store.Txn` で原子比較して主体検査と作成の間の失効競合を排除し、`revoked=false` かつ証明書シリアル ∈ `{activeSerialHex, previousSerialHex}` を必須検証。既存時は `ErrExists` → `409 Conflict`；管理者はノード登録を行わず join トークンのみ発行；`lk-node` は再起動時に `GET /sys/nodes/{node}` で既存登録と `topology` を照合する、[[0111]]・[[0112]]・[[0114]]］・`DELETE`［管理者専用、失効を包含：同一 `Txn` で `/sys/nodes/{node}` 削除・`/sys/node-identities/<node>` へ `revoked=true` トゥームストーン書込・`/sys/node-inventory/<node>` と `/sys/node-health/<node>` 削除、[[0111]]・[[0112]]］）、`/sys/nodes/{node}/transition`（`POST`：`lk-live` からの確定状態遷移・退避許可 CAS 専用；心拍は `lk-gate` で受けず `lk-live` が受ける）、`/sys/nodes/{node}/units`（`GET` `?watch=true`：指定ノード配置済み `unit` のクロステナント配置フィルタ watch；読み手は自ノード `lk-node`［`{node} == N` のみ］・`controller:subnet-ipam`［任意ノードの配置済み `unit` 0 件確認によるリース回収判定、[[0124]]］・管理者、[[0112]]・[[0114]]）、`/sys/nodes/{node}/volumes`（`GET` `?watch=true`：自ノード束縛済み `storage.nayutar/volume`［`spec/binding/node == {node}`］のクロステナント束縛フィルタ watch；アクティブ `unit` 0 件テナントでの再起動後 `.releasing` 回収用、[[0112]]・[[0117]]）
  - `/sys/liveness/evictions`（`GET`：退避レート制限予算参照、`lk-live`・管理者向け；外部単独書込ルートなし、`POST /sys/nodes/{node}/transition` と同一 `Txn` で `lk-gate` が原子更新、[[0024]]・[[0112]]）
  - `/sys/node-health`（`GET` `?atRev=<rev>`・`?watch=true`）、`/sys/node-health/{node}`（`GET`/`PATCH`/`DELETE`：自ノードが `devices`/`links`/`network.appliedRev` を `PATCH`［`cordon` 厳禁、全 `Nayutar::Node` 書込 `Txn` 共通の `ModRev("/sys/node-identities/<node>")` 比較付き］、管理者が `cordon` `PATCH`・`DELETE`；読み手は `lk-scheduler`・自ノード `lk-node`・`controller:subnet-ipam`［リース回収フェンスの `network.appliedRev` 確認、[[0124]]］・管理者、[[0092]]・[[0112]]・[[0124]]）
  - `/sys/node-inventory`（`GET` `?watch=true`）、`/sys/node-inventory/{node}`（`GET`/`PUT`［自ノード書込は全 `Nayutar::Node` 書込 `Txn` 共通の `ModRev("/sys/node-identities/<node>")` 比較付き］、[[0114]]）
- **リーダ選出・関門レプリカ進捗・ホストポート索引（読取専用）・ネットワーク**：
  - `/sys/leaders/{role}`（`GET` `?watch=true`）、`/sys/leaders/{role}/{acquire,renew,resign}`（`POST`、[[0110]]）
  - `/sys/gate-replicas`・`/sys/gate-replicas/{instance}`（`GET` のみ・管理者および `compactor` 向け；外部 HTTP 書込ルートなし。各レプリカが全 `watchcache` 開放前に `lk-gate` 内部ストア経路から自キーを書き、正常終了時に自キーを削除し、`replicaStaleTimeoutMs × 3` 超過の陳腐化キーを `compactor` リーダが削除する、[[0110]]・[[0112]]）
  - `/sys/host-ports`（`GET` `?watch=true`；書込ルートなし、決定 1.10・[[0116]]）
  - `/sys/tenant-networks`・`/sys/tenant-networks/{tenant}`（管理者ルート、[[0124]]）、`/sys/subnet-leases`・`/sys/subnet-leases/{node}/{tenant}`（`controller:subnet-ipam` 書込／`lk-node`・`lk-scheduler` 読取、[[0124]]）、`/sys/cidr-quarantine`（`GET` `?watch=true`）、`/sys/cidr-quarantine/{family}/{prefixKey}`（`GET`/`PUT`/`DELETE`：読取は管理者・`controller:subnet-ipam`、書込／満了掃除は `controller:subnet-ipam`、テナント削除・縮小時の隔離記録は `lk-gate` 内部 `Txn` で書込、[[0112]]・[[0124]]）
- **CA・ブートストラップ・ノード主体・認可・スキーマ内省**：
  - `/sys/bootstrap/node`（`POST`：`bootstrapListen` 上のワンタイム join トークン初回参加、[[0111]]）
  - `/sys/ca/bundle`（`GET` `?watch=true`：通常リスナーおよび `bootstrapListen`）
  - `/sys/csr`（`POST`）、`/sys/csr/{id}`（`GET`）、`/sys/csr/{id}/{approve,deny}`（`POST`、[[0111]]）
  - `/sys/join-tokens`（`GET` 一覧・`POST` `boundNode` 必須発行）、`/sys/join-tokens/{tokenId}`（`GET`［メタデータのみ、秘密非返却］・`DELETE`、[[0111]]・[[0112]]）
  - `/sys/node-identities`（`GET` `?watch=true`）・`/sys/node-identities/{node}`（`GET`）：管理者・`lk-live`・`lk-node`（読取専用：死活リスナーのピア中継 `ping`/`ack` シリアル検査［[[0111]]］および失効ノードの WireGuard ピア即時排除［[[0124]]］、公開メタデータのみ）・`controller:subnet-ipam`（`revoked == true` を不在扱いにするリース回収判定、[[0124]]）向け。`lk-gate` 自身も watch キャッシュを保持し、初期同期完了前は全 `Nayutar::Node` トラフィックを fail-closed 拒否、同期後は全ルートで `Nayutar::Node` 証明書シリアル ∈ `{activeSerialHex, previousSerialHex}` かつ非失効を検証し、すべての `Nayutar::Node` 書込 `Txn`（`PUT /sys/nodes/{node}`・自己更新 `POST /sys/csr`・`/sys/node-inventory/{node}`・`/sys/node-health/{node}`・`unit`/ボリュームのノード所有 `PatchStatus`）へ `ModRev("/sys/node-identities/<node>")` 比較を組み込み、失効またはシリアル離脱時に開放済み `Nayutar::Node` watch／ストリームを即座に終了する（Cedar `forbid` 単体では同一 SPIFFE ID を共有する新旧世代を区別できず、シリアル照合が世代分離を担う）。`POST /sys/node-identities/{node}/revoke`（管理者専用、Cedar アクション `RevokeNode`：`/sys/nodes/<node>` の有無を問わず `/sys/node-identities/<node>` が存在すれば `revoked=true` トゥームストーンを書き、同一 `Txn` で `/sys/nodes/<node>`［存在時］・`/sys/node-inventory/<node>`・`/sys/node-health/<node>` を削除する、[[0111]]・[[0112]]）
  - `/sys/policies`・`/sys/policies/{name}`、`/sys/policy-entities`・`/sys/policy-entities/{name}`（[[0112]]）
  - `/sys/schemas`・`/sys/schemas/{group}/{kind}`（`GET`、[[0081]]）
- **テナント補助・ドライラン・ログ中継**：
  - `/t/{tenant}/ref/{targetQKind}/{targetName}/{sourceQKind}/{sourceName}`（`GET`、`WireBackend.HasBackRef` 用）
  - `/t/{tenant}/o/{group}/{kind}/{name}/{apply,apply-exact}?dryRun=true`（`PUT`、`lk plan`/`lk diff` 用、[[0081]]・[[0113]]）
  - `/t/{tenant}/o/work.nayutar/unit/{name}/logs`（`GET`、Cedar `GetLogs`、`core/wire/handler.go:263,288` の `application/vnd.nayutar.lkal+json` `Accept` 検査と既定クエリ検査を明示バイパスする。許可クエリは `container`［任意；省略時 `spec/containers` が 1 件なら `lk-gate` が自動選択、2 件以上は `400`、`spec/initContainers` 名は明示指定で受理］・`follow`［`bool`］・`tailLines`［`int >= 0`］・`sinceTime`［RFC 3339 nano UTC］・`previous`［`bool`］・`limitBytes`［`int > 0`］のみ。`/sys/node-inventory/<node>` の `address` へ mTLS 中継し、`lk-node` の `GET /v1/t/{tenant}/units/{unit}/containers/{container}/logs` が返す **`application/x-ndjson`**［`{timestamp, stream, partialFlag, message}`］を透過ストリーム返却する、[[0112]]・[[0113]]・[[0114]]）

**全ルート認証・認可の不変条件**：`bootstrapListen` 上の `POST /sys/bootstrap/node`・`GET /sys/ca/bundle` と、管理専用リスナー `healthListen` 上の `/livez`・`/readyz` を除く**すべての `/t/*` および `/sys/*` ルート**は、ディスパッチ前に [[0112]] の TLS 1.3 SPIFFE mTLS 認証とサーバ側 Cedar 認可（および `ControllerScope`・ノード制限、さらに `Nayutar::Node` 主体に対する `/sys/node-identities` watch キャッシュ初期同期完了前の fail-closed 拒否・非失効 `{activeSerialHex, previousSerialHex}` 証明書シリアル照合・全 `Nayutar::Node` 書込 `Txn` での `ModRev("/sys/node-identities/<node>")` 比較・失効またはシリアル離脱時の開放済み `Nayutar::Node` watch／ストリーム終了）を通過しなければならない。

### 8. 空の etcd から稼働ノードまでのブートストラップ手順

空の etcd クラスタから最初のワークロードが稼働するまでの手順を、決定論的かつ冪等に再実行可能な 6 段階で固定する。

1. **ストア起動**：3 メンバー etcd v3.6 クラスタを起動する（ローカル開発は `cmd/dev-etcd -config config/dev.lkal`、[[0020]]）。
2. **CA・初期 SVID・暗号化鍵の初期化**：`lk-gate init`（[[0111]]）および保存時暗号化鍵リング配置（[[0118]]）により、ルート／中間 CA、トラストバンドル、`lk-gate`（`/gate/<instance>`）・`lk-reconciler`（`/controller/<name>`）・`lk-scheduler`（`/scheduler/default`）・`lk-live`（`/live/<instance>`）・初期管理者（`/user/admin`）の各 SVID を生成・配置する。
3. **`lk-gate` 起動**：`lk-gate -config gate.lkal` を起動する。設定検証（`replicaStaleTimeoutMs > 3 × replicaPublishIntervalMs` を含む）と `etcdstore.New`＋`EncryptedStore` による定足数疎通（`CurrentRev`）を確認し、**いずれの `watchcache` を開くよりも先に**内部ストア経路で `/sys/gate-replicas/<instance>` を公開した後、埋め込みスキーマ・登録簿・`watchcache.Manager`・CA／Cedar 認可器・`compactor` 選出ループを初期化し、通常 mTLS リスナー・`bootstrapListen`・`healthListen` を開始する。`/readyz` が `200 OK` を返すことを確認する。
4. **`lk-live`・`lk-reconciler`・`lk-scheduler` 起動**：構成済みピア集合を持つ `lk-live -config live.lkal` 群、および `lk-reconciler -config reconciler.lkal`・`lk-scheduler -config scheduler.lkal` を起動し、それぞれ mTLS で `lk-gate` へ接続する。各プロセスの `/readyz` が `200 OK` を返すことを確認する。
5. **テナント登録とノード参加**：管理者が `lk`（[[0113]]）で `POST /sys/tenants` によりテナントを登録し（および `lk tenant-network put` で [[0124]] のテナント CIDR を設定）、`POST /sys/join-tokens`（`boundNode` 必須、[[0111]]）でワンタイム join トークンを発行する（管理者はノード登録を行わない）。ワーカーノード上で `lk-node -config node.lkal`（[[0114]]）を起動し、`bootstrapListen` の `POST /sys/bootstrap/node` で `/node/<node>` SVID を取得（`/sys/node-identities/<node>` へ `activeSerialHex` を記録） → 初回は自ノード自身が `PUT /sys/nodes/{node}`（create-only、同一 `Txn` で `ModRev("/sys/node-identities/<node>")` を比較）で登録し、再起動時は `GET /sys/nodes/{node}` で既存登録と `topology` を照合 → `/sys/node-inventory/<node>`（`address`・`livenessAddress`・`underlay`・`hostPorts.allowedRanges` 等）報告 → ランデブーハッシュで決まる 3 台の `lk-live` へ mTLS 心拍送信 → `lk-live` が `POST /sys/nodes/{node}/transition` で `.ready` へ遷移させる。
6. **ワークロード適用から稼働**：利用者が `lk apply -f workload.lkal` を実行 → `lk-gate` が補完・検証・所有権記録して etcd へ保存 → `lk-reconciler` が子 `unit` を作成 → `lk-scheduler` が `spec/placement` を `.ready` かつ未 cordon ノードへ書込（ホストポート宣言時は `lk-gate` の `Objects` が同一 `Txn` で `/sys/host-ports/...` を原子更新） → `lk-node` が `GET /sys/nodes/{node}/units?watch=true` で検知して containerd で起動し、ノード所有 9 接頭辞 `status` を `PatchStatus` で書き戻す。

### 9. ヘルス／レディネスエンドポイント・グレースフルシャットダウン・複製境界

1. **ヘルス／レディネスエンドポイント**：
   - 全 5 常駐プロセス（`lk-gate`・`lk-reconciler`・`lk-scheduler`・`lk-live`・`lk-node`）は、それぞれの `healthListen.addr`（既定ループバック）上に `GET /livez` と `GET /readyz` を公開する（統合 `/healthz` は置かない）。
   - 機械判定は HTTP ステータスコード（`200 OK` / `503 Service Unavailable`）のみに依存させ、`?verbose` クエリ時はサブチェック別結果を返す。
   - `/readyz` の合格条件：`lk-gate` は etcd 定足数疎通・`watchcache` 準備完了（`/sys/node-identities` 含む）、`lk-reconciler` と `lk-scheduler` は上流 `lk-gate` 疎通と初期同期完了、`lk-live` は `lk-gate` の `/sys/nodes` および `/sys/node-identities` 初期同期完了、`lk-node` は [[0114]] のノード準備完了。
2. **グレースフルシャットダウン（`SIGINT` / `SIGTERM`）**：
   - **`lk-gate`**：(a) `/readyz` を即座に `503` へ反転し、`shutdown.drainDelayMs` のあいだ待機してロードバランサから切り離す → (b) `compactor` リーダ保持中なら `resign`（[[0110]]）し、自身の `/sys/gate-replicas/<instance>` を削除して他レプリカのコンパクション停滞を防ぎつつ、新規書き込みを `503`（`KindUnavailable`）で拒否して `(*http.Server).Shutdown(graceCtx)` で進行中ストリームを完遂させ watch を閉じる → (c) `watchcache.Manager.Close()`（`core/store/watchcache/manager.go:171`）と etcd クライアントを閉じて終了コード `0` で終了する。
   - **`lk-reconciler`・`lk-scheduler`**：(a) `/readyz` を `503` へ反転し watch と再同期を停止 → (b) 処理中の `RunnerCore.ProcessKey`（`core/controller/runner.go:301`）を `gracePeriodMs` 上限で完了待ち → (c) リーダ保持中なら `POST /sys/leaders/{role}/resign`（[[0110]]） → (d) `WorkQueue.ShutDown()` と `wire.Client.CloseIdleConnections()`（`core/wire/client.go:63`）を呼んで終了コード `0` で終了する。
   - **`lk-live`**：(a) `/readyz` を `503` へ反転し新規心拍受付を停止 → (b) 進行中の確定遷移 `POST /sys/nodes/{node}/transition` を `gracePeriodMs` 上限で完遂 → (c) `CloseIdleConnections()` を呼んで終了する。
   - **`lk-node`**：制御面 watch・心拍・status 最終フラッシュを停止する（稼働中コンテナの維持ポリシーは [[0114]]）。
3. **複製の参照境界**：`lk-reconciler`（役割 `reconciler`）・`lk-scheduler`（役割 `scheduler`）・`lk-gate` コンパクタ（役割 `compactor`）の Lease なしリーダ選出と `term` `modRev` フェンス、および `lk-live` のリーダなし運用は **[[0110]] で決定する**。

### 10. 検証オラクル・検証コマンド

本 ADR の実装完了は、次の 3 層の機械判定オラクルがすべて緑になることで判定する。

1. **プロセス内マルチプロセス決定論シミュレーション（`core/sim.MemNet`）**：
   - 各 `cmd/` の実行本体をライブラリパッケージ（`core/controlplane/{gate,reconciler,scheduler,live}`）へ切り出し、`sim.Clock`・`sim.Net`・`sim.Disk`・`sim.Rand` を注入可能にする（`cmd/lk-node/main.go:31-45` の `runtimeDeps` パターンと同一）。
   - `testing/synctest` バブル内で `sim.MemNet` 上に `lk-gate`・`lk-reconciler`・`lk-scheduler`・`lk-live` を同時起動し、次を検証する：
     - `WireBackend` の全失敗写像（`503`＋`K502`→結果不明、書き込み接続断→`K502`、読み取り接続断→`ErrReadFailed`、`409 casConflict`→CAS バックオフ、`412 staleTerm`→fail-closed＋ステップダウン、`409 K201`–`K206`→fail-closed、`410 Gone`→自動再リスト、`node-health` 破損→`nodehealth.ErrCorruptRecord` で配置停止）。
     - `lk-live` が心拍をソフトステートで処理し確定遷移のみを `POST /sys/nodes/{node}/transition` で書くこと。
     - `/sys/tenants` 動的追加・`.terminating` 時のコントローラ自動開始／停止および決定 3.4 のクラスタ共通 `/sys/` 排出（`/sys/host-ports/*`・`/sys/subnet-leases/*/<tenant>`・`/sys/tenant-networks/<tenant>` 解放と `/sys/cidr-quarantine/<family>/<prefix-key>` 記録）、複数 `lk-gate` レプリカ下での全 `watchcache` 開放前 `/sys/gate-replicas/*` 公開・最小閉じたリビジョンによるコンパクション・`replicaStaleTimeoutMs × 3` 超過キー削除・陳腐化レプリカの除外／復帰時再リスト、`POST /sys/node-identities/{node}/revoke`（存在時の `/sys/nodes/<node>` 同時削除含む）と全 `Nayutar::Node` 書込 `Txn` の `ModRev` 比較・失効／シリアル離脱時の開放済み `Nayutar::Node` watch／ストリーム終了および `lk-gate`/`lk-live`/`lk-node` での `/sys/node-identities` 初期同期完了前 fail-closed 拒否・非失効シリアル照合、`/livez`・`/readyz` 状態遷移、`SIGTERM` 排出、および無認証／h2c／`DefaultPrincipal` 起動の fail-closed 拒否。
2. **実 3 メンバー etcd 結合 E2E 試験（`-tags etcd`）**：
   - `etcdtest.Start`（3 メンバー etcd v3.6）の上に `lk-gate`・`lk-reconciler`・`lk-scheduler`・`lk-live` を起動し、空の etcd からブートストラップ → テナント登録 → ノード参加・`lk-live` 経由 `.ready` 化 → `workload` 適用 → 子 `unit` 作成 → `spec/placement` 配置完了までを一気通貫で検証する。
3. **AST 境界検査・スキーマ検査・Keyspace DRT**：
   - `core/boundaries_test.go` を拡張し、`core/store/etcdstore` を import できる製品 `cmd/` が `cmd/lk-gate` のみであること、および `allowedObjectsConstructions`（`core/boundaries_test.go:1542-1547`）に `cmd/lk-reconciler`・`cmd/lk-scheduler`・`cmd/lk-live`・`cmd/lk-node`・`cmd/lk` が含まれないことを機械検査する。
   - 全 `.schema.lkal` とサンプル `.lkal` に対し `lkal schema check` と `lkal check --schema` を通す。
   - ユーザーによる `spec/Nayutar/Keyspace.lean` 適用後、`lake build`・`lake comparator`・`go test -tags drt ./core/drt/...`（`keyspace` スイート含む）を通す。

検証コマンド：

```sh
lkal schema check core/controlplane/config/*.schema.lkal
go test ./core/... ./cmd/...
go test -tags drt ./core/drt/...
go test -tags etcd ./core/controlplane/... ./cmd/...
```

## 根拠（調査結果・出典）

### 内部不変条件・既存実装の検証

- **`lk-gate` の単一関門不変条件**：`core/boundaries_test.go:1542-1547` の `allowedObjectsConstructions` が `resource.NewObjects`（`core/resource/objects.go:80`）の非テスト構築箇所を `core/wire/handler.go` の `openWriteObjects` とシミュレーションハーネスに限定している。全バイトが `lk-gate` を通過することで、11 入口所有権・`Ref` 逆参照索引・テナントフェンス・`term` フェンス・単一ソース `ControllerScope`＋Cedar・`NYTRENC1` 暗号化・ホストポート索引原子維持を 1 箇所で破綻なく強制できる。
- **ワイヤ層とコントローラ SDK の既存基盤**：`core/wire/handler.go:31-67, 150-189, 339-381`、`core/wire/errors.go:497-775`（`mapBackendError`）、`core/wire/codec.go:23`（応答ヘッダ `HeaderOwnerRevision`）、`core/wire/http2.go:18-70`（`ConfigureServer`・`NewTLSClientWithNet`）、`core/controller/roc.go:113-263, 411-445`（`ClassifyWriteError`・`IsReadFailure`・`ShouldRequeueError`・`Backend`）、`core/controller/scope.go:605-665`（`WorkloadControllerScope`・`UnitPlacementControllerScope`・`NodeUnitStatusScope`）、および `core/controller/runner.go:20-27, 153-160` はすでに HTTP/2 越しの同一契約を受け入れる構造になっている。
- **死活集約器の独立性**：`core/liveness/aggregator.go:36-60` と [[0008]]・[[0024]] 決定 3 は、設定された集約器集合へのランデブーハッシュとソフトステート心拍＋確定遷移 CAS を前提としており、ステートレス水平スケールする `lk-gate` から分離して `lk-live` とすることで両者の不変条件が衝突しない。
- **設定検証とシミュレーション境界**：`cmd/dev-etcd/main.go:82-90`（`decodeClusterConfig`）と `cmd/lk-node/main.go:31-45`（`runtimeDeps`）が、埋め込み LKAL v0.3 スキーマ検証と `core/sim` 注入の参照実装となっている。

### 一次資料（外部出典）

- Go 標準ライブラリドキュメント（Go 1.27.3 基準、`go.mod:3`）「`net/http`」：`http.Protocols` および `(*http.Server).Shutdown(ctx)` の排出契約。
  - https://pkg.go.dev/net/http
- Kubernetes 公式ドキュメント「Kubernetes Components」（対比参照）：`kube-apiserver` を制御面のフロントエンドとし etcd 窓口を単一化する構成。
  - https://kubernetes.io/docs/concepts/overview/components/
- Kubernetes 公式ドキュメント「Kubernetes API Health Endpoints」：`/livez`・`/readyz` と `?verbose` の分離原則。
  - https://kubernetes.io/docs/reference/using-api/health-checks/
- 先行クラスタ管理システムの一次資料（代替案の比較参照、クリーンルーム設計参照のみ）：
  - Borg：Abhishek Verma et al., *Large-scale cluster management at Google with Borg* (EuroSys 2015) — https://research.google/pubs/large-scale-cluster-management-at-google-with-borg/
  - Omega：Malte Schwarzkopf et al., *Omega: flexible, scalable schedulers for large compute clusters* (EuroSys 2013) — https://research.google/pubs/omega-flexible-scalable-schedulers-for-large-compute-clusters/
  - HashiCorp Nomad Architecture（BSL-1.1 のため概念比較のみ、コード・依存非採用）— https://developer.hashicorp.com/nomad/docs/concepts/architecture
  - Apache Mesos Architecture — https://mesos.apache.org/documentation/latest/architecture/
  - Twine：Chunqiang Tang et al., *Twine: A Unified Cluster Management System for Shared Infrastructure* (USENIX OSDI 2020) — https://www.usenix.org/conference/osdi20/presentation/tang
  - HashiCorp Consul Architecture（BSL-1.1 のため概念比較のみ、コード・依存非採用）— https://developer.hashicorp.com/consul/docs/architecture

## 検討した代替案

### 1. 先行クラスタ管理アーキテクチャとの対比

1. **Borg 型モノリシック制御面（Borgmaster 統合）**：Paxos 冗長化された Borgmaster 内に RPC 窓口・状態機械・非同期スケジューラを同居させ、Borglet をポーリングする構成（Verma et al., EuroSys 2015）。Nayutar では状態・信頼の関門（`lk-gate`）とスケジューラ・コントローラ・死活集約器をプロセス分離し、最小権限（etcd 鍵・KEK・CA 鍵の隔離）とスケジューラ独立差し替え（[[0121]]）を優先するため不採用。
2. **Omega 型ロックフリー共有状態マルチスケジューラ**：複数スケジューラが共有セル状態へロックフリー楽観的トランザクションを直接発行する構成（Schwarzkopf et al., EuroSys 2013）。Nayutar の「全バイトが `lk-gate` を通過する」不変条件と単一 `ActorID` 専有（[[0104]]）・Gang 二重割当防止（[[0110]]）に反するため不採用。
3. **Nomad 型サーバ統合（Raft・状態ストア・Evaluation Broker・Plan Applier 統合）**：サーバプロセスに合意・状態保存・評価分配・計画適用を統合し、クライアントエージェントと対にする構成（HashiCorp Nomad）。Nayutar は外部合意ストア契約（[[0004]]）とステートレスな `lk-gate` の独立水平スケールを採るため不採用。
4. **Apache Mesos 型二層リソースオファー**：プラガブルな Allocator を持つ Master がフレームワークへリソースオファーを出す構成（Apache Mesos）。大域的トポロジ最適化・Gang 全数配置・優先度プリエンプション（[[0078]]・[[0121]]）で資源断片化とオファー飢餓を招くため不採用。
5. **Twine 型リージョン統合制御面＋アプリケーション TaskController**：統合制御面と TaskControl API 越しのアプリケーション固有 TaskController でライフサイクルを協調する構成（USENIX OSDI 2020）。Nayutar は Kubernetes 本格代替（[[0001]]）として汎用宣言型コントローラ群を `lk-reconciler` に分離する。
6. **Consul 型サーバ＋クライアント gossip 構成**：Raft 状態ストアを持つサーバエージェントと、Serf ベース LAN/WAN gossip メンバーシップに参加するクライアントエージェントの構成（HashiCorp Consul）。Nayutar は [[0024]] 決定 3 のとおり大規模クラスタでの gossip メンバーシップを採用せず、設定された `lk-live` 集合へのランデブーハッシュで死活を集約する。
7. **Kubernetes `kube-apiserver` 型「API フロントエンド」位置づけとの対比**：`kube-apiserver` が制御面のフロントエンドとして etcd 窓口を単一化する点は共通する一方、Nayutar の `lk-gate` は Kubernetes に存在しない固有の不変条件（11 入口の kisage 葉パス所有権、言語レベル `Ref` と同一 `Txn` 逆参照索引、端末 `modRev` フェンス付きテナント最上位キー空間、Lease なし `term` `modRev` フェンス、単一ソース `ControllerScope`＋Cedar の AND 合成、`K502`/`ErrReadFailed` の厳格分離）を一元強制する「状態と信頼の関門」として設計する。

### 2. 棄却した内部プロセス分割案

1. **純粋台帳（ledger）と独立 CA（`lk-ca`）の分離案**：
   - **不採用理由**：CA を `lk-gate` から独立プロセス `lk-ca` へ切り出すと、`/sys/ca/signers/*` の読み書きのために第 2 の etcd クライアントと第 2 の保存時暗号化 KEK 境界（[[0118]]）が必要になり、「合意ストアへの唯一の関門」不変条件と単一 `EncryptedStore` 境界が破れる。逆に `lk-ca` が `lk-gate` 経由で秘密鍵を読む構成では秘密鍵が結局 `lk-gate` を通過し、分離のセキュリティ利得が無い。
2. **死活集約を中央関門に同居させるオールインワンハブ案**：
   - **不採用理由**：`lk-live` のソフトステート心拍（φ 窓・疑いラウンド）を `lk-gate` に同居させると、ステートレスな `lk-gate` の任意ロードバランサ振り分けと水平スケールが、[[0024]] 決定 3 のランデブーハッシュ固定 3 台担当と衝突し、心拍スパイクが状態・信頼関門の API レイテンシへ波及する。また「ハブ」という呼称は「全バイトが通過する関門」という不変条件を曖昧にする。
3. **単一統合バイナリ案およびコントローラ／スケジューラ／`lk-live` の直接 etcd 接続案**：
   - **不採用理由**：最小権限・障害隔離・独立差し替えを満たさず、スキーマ補完・所有権 CAS・`Ref` 検査・Cedar 認可・保存時暗号化・`term` フェンスを複数プロセスに重複させるか、信頼境界を破ることになる。
4. **YAML 設定や大量 CLI フラグ、または制御面内部専用プロトコル（独自 gRPC 等）の導入案**：
   - **不採用理由**：YAML は [[0001]] 前提 3 に違反し、大量フラグは `lkal schema check` による静的全項目検証を失う。内部別プロトコルは既存の HTTP/2 LKAL-JSON（[[0012]]・[[0029]]）と二重の認可・エラー写像を生むだけである。

## 影響とトレードオフ

- **得るもの**：
  - 最小権限と信頼境界の明確化（etcd 資格情報・CA 秘密鍵・保存時暗号化 KEK を `lk-gate` に閉じ込め、`lk-reconciler`・`lk-scheduler`・`lk-live`・`lk-node`・`lk` を独立した SPIFFE 主体として Cedar と `ControllerScope` で統制できる）。
  - ステートレスな状態・信頼関門（`lk-gate`）とソフトステート死活集約器（`lk-live`）の分離による独立スケールと障害隔離。
  - 全 `/sys/` キーファミリーの単一正準一覧と、本番と同一の HTTP/2 mTLS 経路を `sim.MemNet` で決定論的に検証できるオラクル構造。
- **失うもの・コスト**：
  - 単一プロセス直結に比べ、各制御面操作に HTTP/2 mTLS の 1 ホップと LKAL-JSON 符号化／復号が加わる。
  - ローカル開発や E2E 試験で 4 制御面プロセス＋`lk-node`＋3 メンバー etcd の起動オーケストレーションが必要になる（[[0122]] の E2E ハーネスと LKAL 設定で定型化する）。
- **引き受けるリスクと今後の検証ゲート**：
  - 動的テナント数増加時の `lk-reconciler` / `lk-scheduler` のテナント別 watch ストリーム多重化負荷は G1 規模試験（[[0082]]）で計測し、必要なら複数テナント集約 watch 拡張を後続 ADR で検討する。
  - ユーザー所有保護ファイル `spec/Nayutar/Keyspace.lean` の更新を実装前にユーザーへ依頼する手順が生じる（決定 3.3）。

## 関連ADR

- [[0001]]：動かさない前提（Kubernetes 本格代替・LKAL 統一・YAML 禁止・オラクル先行ゲート）
- [[0004]]・[[0020]]：Lease なしのストア契約と 3 メンバー etcd v3.6 クラスタ
- [[0006]]・[[0007]]・[[0022]]・[[0023]]：テナント最上位キー空間、テナント登録簿、watch キャッシュ（本 ADR 決定 1 で [[0007]] 決定 1 の `API サーバ（lk api）` を `cmd/lk-gate` へ対応付け、決定 3.4・[[0110]] で [[0007]] 決定 5 のコンパクション境界を複数 `lk-gate` レプリカの `/sys/gate-replicas/<instance>` 最小閉じたリビジョンへ条項改訂し、[[0023]] 決定 9 の `Manager.Compact` プロセス内追いつき待ちをバイパスする根拠と再リスト安全性を明記；決定 3.1 で [[0022]] 決定 4 の `/sys/` 一覧を全 18 ファミリーへ拡張し、決定 3.4 で [[0022]] 決定 8・9 のテナント排出手順を `/sys/host-ports/*`・`/sys/subnet-leases/*/<tenant>`・`/sys/tenant-networks/<tenant>` 解放および `/sys/cidr-quarantine/<family>/<prefix-key>` 記録へ条項改訂）
- [[0008]]・[[0024]]・[[0091]]・[[0092]]：ソフトステート死活監視（`lk-live`）・ノードトポロジ・ノード健全性（本 ADR 決定 2・4 で静的 `peers` により [[0008]] 決定 7 の集約器間 gossip を条項改訂し、決定 3 で [[0092]] 決定 1 を引き継ぎ `/sys/` 一覧を統合）
- [[0010]]・[[0025]]・[[0026]]・[[0027]]・[[0088]]・[[0095]]・[[0101]]：封筒・`Ref` 検査と逆参照索引・LKAL v0.3 スキーマ・作成時 `meta` 検証・`SpecValidator` 束縛と `NewObjects` 境界検査
- [[0012]]・[[0029]]・[[0030]]・[[0052]]・[[0094]]：HTTP/2 LKAL-JSON ワイヤ層、葉パス所有権、全入口 `K502`/`ErrReadFailed`/版競合契約、`ApplyExact`
- [[0031]]・[[0032]]・[[0098]]：`cmd/lk-node`、`core/sim`（`MemNet`）、ノード所有ステータス `PatchStatus`
- [[0042]]：ユーザー所有保護 Lean モデル（`spec/Nayutar/Keyspace.lean`）の保護境界
- [[0051]]・[[0069]]・[[0104]]：コントローラ SDK 契約（`Backend`・`InScope`・RoC）、`RunnerCore`、スケジューラ単一 `ActorID`（`controller:unit-placement`）
- [[0078]]・[[0081]]・[[0082]]・[[0090]]・[[0093]]：G1 フルスケジューラ方針、低トークン内省、規模試験、Quint/ITF 検証、SPIFFE ID↔Cedar 主体
- [[0110]]：Lease なしでの `reconciler`・`scheduler`・`compactor` リーダ選出と `term` フェンス、`lk-live` のリーダなし運用
- [[0111]]：組み込み CA・X.509-SVID 発行・ワンタイムノード join トークン・SVID→`(ActorID, role)` 表
- [[0112]]：TLS 1.3 SPIFFE mTLS 認証・サーバ側 Cedar 認可・ノード制限・`/sys` ルート／書込主体／Cedar アクション一覧
- [[0113]]：クラスタ操作 CLI `lk` の仕様
- [[0114]]：`lk-node` デーモンモード・`/sys/node-inventory/<node>`・ノード所有ステータス拡張
- [[0115]]・[[0117]]・[[0119]]：`lk-reconciler` 上の後続コントローラ群（`endpoints`・`volume`・`job`）と CSI アドオン `lk-csi-hostpath`
- [[0116]]：ホストポート索引 `/sys/host-ports/...` の配置 `Txn` 内維持と nftables DNAT
- [[0118]]：Secret/ConfigMap 投影と `lk-gate` 保存時エンベロープ暗号化（`NYTRENC1`）
- [[0121]]：`lk-scheduler` への Quint/ITF フルスケジューラ実装
- [[0122]]：汎用マルチサービス標本アプリを用いた G1 前 E2E オラクル
- [[0124]]：ノード間テナント経路制御と `/sys/tenant-networks/<tenant>`・`/sys/subnet-leases/<node>/<tenant>`・`/sys/cidr-quarantine/<family>/<prefix-key>`（[[0124]] が本 ADR に依存するため、循環回避のため本 ADR から 0124 への `depends-on` 辺は張らない）
