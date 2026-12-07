---
title: デバイス・リンク健全性と新規配置除外（cordon）を死活記録から分離した /sys/node-health/<node> キーファミリーに記録する
status: proposed
date: 2026-12-06
depends-on: ["0078", "0024", "0022", "0008", "0027", "0037", "0039", "0042", "0051", "0073", "0077"]
---

# 0092: デバイス・リンク健全性と新規配置除外（cordon）を死活記録から分離した /sys/node-health/<node> キーファミリーに記録する

## コンテキスト

[[0078]] の決定 4 は、G1 のノード状態にデバイス単位・リンク単位の健全性シグナルと新規配置除外（cordon 相当）の拡張点を設け、将来の G3 でハードウェア監視エージェントによる自動隔離とウォームスペア置換を接続できるようにする方針を置いた。その際、[[0008]]・[[0024]] のノード死活判定（φ accrual と過半数ラウンド確定）および退避レート制限（`/sys/liveness/evictions`）の契約を変えないこと、ならびに高頻度の状態書き込みによるストア書き込み嵐を避けてソフトステート原則を徹底することを前提にしている。

[[0078]] 決定 4 の文面は字義どおりには「`/sys/nodes/<node>` に」と記しているが、現行の死活監視実装と Lean 4 モデルを照合すると、`/sys/nodes/<node>` の同一キー・同一 LKAL-JSON 記録へデバイス健全性や cordon 欄を同居させる設計は次の 3 つの不変条件を壊す。

1. **書き手の分離と CAS 競合の回避**：`/sys/nodes/<node>` の書き手は死活集約器（`core/liveness.Aggregator`）とノード登録管理であるのに対し、デバイス・リンク健全性と cordon の書き手は運用者（保守作業）および将来のハードウェア監視エージェントである。同一キーに同居させると、異種の書き手が単一キーの `ModRev` CAS で競合する。
2. **死活判定の意味境界の保護**：`/sys/nodes/<node>` はノードの到達可能性と退避許可（`state`・`since`・`rack`［後続でトポロジパス］・`evictable`）だけを表す記録であり、デバイス部分障害や保守除外はノードの生死ではない。キー境界で分けることで意味の混線を防ぐ。
3. **`ModRev` 結合によるラウンド中断と猶予リセットの防止**：現行の死活判定核は、`/sys/nodes/<node>` の `ModRev` が変化しただけで進行中の疑いラウンドを即座に破棄し（`core/liveness/detector/detector.go:443-445`、`spec/Nayutar/Liveness.lean:337-339`）、さらに `NotReady` ノードの `ModRev` が変化すると退避猶予タイマ `notReadySince` と連続心拍数 `streak` をやり直す（`core/liveness/detector/detector.go:446-449`、`spec/Nayutar/Liveness.lean:342-352`、保護定理 `Nayutar.Liveness.notready_observation_restarts_grace`）。デバイス健全性や cordon の書き込みが `/sys/nodes/<node>` の `ModRev` を進めると、死活判定のラウンド完遂と退避猶予が外部から妨害される。

本 ADR は、[[0078]] 決定 4 を「`/sys/` 配下のノード単位の状態」と解釈して字義どおりの `/sys/nodes/<node>` から明示的に離れ、独立したキーファミリー `/sys/node-health/<node>`・埋め込み LKAL v0.3 スキーマ・書き込み規律・新規配置適格性への作用・モデルと検証ゲートを確定する。

本 ADR の**範囲外**（後続 ADR の責務）：
- ハードウェア監視エージェントによる自動隔離およびウォームスペア置換（[[0078]] の G3）。
- LKAL 原生の構造化デバイス要求と G1 フルスケジューラによるデバイス単位の選定（[[0078]] 決定 1・3・5）。
- HTTP/2 ワイヤ層（`core/wire`）への `/sys/node-health/` エンドポイント公開とサーバ側認証・RBAC（[[0051]] 決定 2 の認証 ADR）。

## 決定

### 1. キーファミリーと文法（`core/store/keyspace`・`spec/Nayutar/Keyspace.lean`）

1. **9 番目の正規キーファミリーとして `/sys/node-health/<node>` を追加する（1 ノード 1 キー）。**
   - `core/store/keyspace` に次を追加する（[[0022]] 決定 4 の `/sys/` 配下を本ファミリー分だけ拡張する）。
     - 接頭辞定数：`NodeHealthPrefix = "/sys/node-health/"`
     - `Family` 定数：`FamilyNodeHealth`（`FamilyEvictionBudget` の次、9 番目）
   - `<node>` の文法は `FamilyNode` と同一の `ValidateNode`（1〜253 バイトの ASCII 小文字 DNS サブドメイン、`core/store/keyspace/validate.go:96-100`）とする。
   - `Key.Encode()` は `Family == FamilyNodeHealth` のとき、`Node` のみを非空（`Tenant == ""`・`Object == (Object{})`・`Source == (Object{})`・`IdentityHash == ""`・`Version == ""`）かつ `ValidateNode(k.Node) == nil` である場合に限り `"/sys/node-health/" + k.Node` を返し、それ以外は `ErrInvalid` を返す。
   - `Key.Rel()` は `FamilyNodeHealth` をクラスタ共通キーとして `ErrInvalid` で拒否する（`FamilyNode`・`FamilyEvictionBudget` と同一、`core/store/keyspace/keyspace.go:165-166`）。
   - `Parse(key)` は `strings.HasPrefix(key, NodeHealthPrefix)` かつ残余が `ValidateNode` を満たす場合に限り `Key{Family: FamilyNodeHealth, Node: node}` を返す。余分な `/`（サブキー）や末尾 `/` は `ValidateNode` が拒否する。
2. **1 ノード 1 キーを採る理由**：
   - デバイス識別子に用いる CDI 完全修飾名（`vendor.com/class=name`）は大文字・`/`・`=`・`_`・`:` を含み、[[0022]] の厳格な ASCII 小文字キーセグメント文法と両立しない。レコード内のマップキーに置くことでエスケープ層を持ち込まずに単一正準表現を保てる。
   - 50,000 ノード規模（G2）でもキー数は最大 $N$ 件（`/sys/nodes/` と同数）に抑えられ、単一のページング `Range("/sys/node-health/", ...)` で全ノード分を一括取得できる。デバイス・リンク数倍（10〜64 倍）のキー増殖と watch ファンアウト増を避ける。
   - `cordon`・`devices`・`links` を同一キーに置くことで、将来の G3 自動隔離において「デバイス `failed` 記録＋`cordon` 設定」を単一 `Txn` で原子的に遷移でき、配置経路の読み取りでもノード単位の引き裂き（tearing）が起きない。書き手は確定遷移時のみ書く（決定 3）ため、単一ノード内の `cordon` とデバイス健全性の CAS 競合は稀かつ即座に解消する。

### 2. LKAL v0.3 スキーマとレコード表現（新設パッケージ `core/nodehealth`）

1. **新設パッケージ `core/nodehealth`** を設け、`core/liveness` とは Go パッケージ境界でも分離する（`core/nodehealth` は `core/liveness` を import しない）。埋め込み LKAL v0.3 スキーマを `core/nodehealth/nodehealth.schema.lkal` に置き、`//go:embed` と `init()` 内の `schema.Compile` で検証する（[[0027]] 決定 3、`core/liveness/record.go:17-40` と同一方式）。本記録は [[0009]] のリソース封筒ではない。
2. **`core/nodehealth/nodehealth.schema.lkal` の全定義を次に固定する**：
   ```lkal
   @lkal "0.1"

   lkal-schema = "0.3"
   id = "nayutar:sys/node-health/0.1"
   version = "0.1.0"
   doc = "Schema for node device/link health and placement cordon records under /sys/node-health/<node>."

   def "cordon" {
     type = .record
     field "reason" {
       type = .string
       required = true
       min-length = 1
       max-length = 256
       pattern = "[^\\x00-\\x1f\\x7f]*[^\\x00-\\x20\\x7f][^\\x00-\\x1f\\x7f]*"
     }
     field "since" {
       type = .int
       required = true
       min = 0
       max = 9007199254740991
     }
   }

   def "health-entry" {
     type = .record
     field "reason" {
       type = .string
       min-length = 1
       max-length = 256
       pattern = "[^\\x00-\\x1f\\x7f]*[^\\x00-\\x20\\x7f][^\\x00-\\x1f\\x7f]*"
     }
     field "since" {
       type = .int
       required = true
       min = 0
       max = 9007199254740991
     }
     field "state" {
       type = .enum
       required = true
       values = [.healthy, .degraded, .failed]
     }
   }

   root {
     field "cordon" { use = &def/cordon }
     field "devices" {
       type = .map
       min-entries = 1
       max-entries = 256
       key {
         min-length = 5
         max-length = 253
         pattern = "[A-Za-z]([A-Za-z0-9_.-]*[A-Za-z0-9])?/[A-Za-z]([A-Za-z0-9_.-]*[A-Za-z0-9])?=[A-Za-z0-9]([A-Za-z0-9_.:-]*[A-Za-z0-9])?"
       }
       value { use = &def/health-entry }
     }
     field "links" {
       type = .map
       min-entries = 1
       max-entries = 256
       key {
         min-length = 3
         max-length = 128
         pattern = "[a-z]([a-z0-9-]{0,29}[a-z0-9])?/[A-Za-z0-9]([A-Za-z0-9_.:-]*[A-Za-z0-9])?"
       }
       value { use = &def/health-entry }
     }
     at-least-one "section" = ["cordon", "devices", "links"]
   }
   ```
3. **各要素の意味と設計理由**：
   - **`cordon`（任意レコード `{ reason, since }`）**：真偽値ではなく `reason`・`since` を必須とする閉じたレコードとする。`cordon` 欄の**不在＝未 cordon**、**存在＝cordon 中**を表す。これにより「cordon 中のときだけ理由と開始時刻が必須」という不変条件を LKAL v0.3 の構造だけで表現でき、運用・将来の G3 自動隔離の監査性も保てる。
   - **健全性状態（`State`：`StateHealthy = "healthy"`・`StateDegraded = "degraded"`・`StateFailed = "failed"` の 3 値）**：`.unknown` は置かない。
     - `.healthy`：正常稼働が確認済み（将来のデバイス要求割当対象。回復時に項目を消さず `.healthy` と `since` を残すことで、バーンイン期間判定や「未監視」との区別を可能にする）。
     - `.degraded`：部分劣化が確認済み（例：訂正可能 ECC 閾値超過、サーマルスロットリング、リンク帯域縮退・フラップ）。
     - `.failed`：故障・使用不能が確認済み（例：訂正不能 ECC / 致命 Xid、バス脱落、リンクダウン）。
     - **項目の不在**：「そのデバイス／リンクの健全性報告がまだ無い（未観測／監視対象外）」を意味する（`.unknown` を別 enum として重複定義せず、起動直後の空書きも防ぐ）。物理撤去時だけ `DeleteDeviceHealth` / `DeleteLinkHealth` で項目を削除する。
   - **デバイス識別子（`devices` マップキー）**：[[0077]] 決定 3・[[0078]] 決定 3 で統一した CNCF CDI（Container Device Interface）完全修飾名 `<vendor>/<class>=<name>`（例：`nvidia.com/gpu=0`、`nvidia.com/gpu=0:0`、`amd.com/gpu=card0`、`intel.com/gaudi=accel0`）をそのままキーに採る。後続の構造化デバイス要求 ADR と `core/node` の CDI 注入は文字列完全一致でそのまま結合できる。`core/nodehealth` 自体は CDI 外部ライブラリへの依存を `go.mod` に追加せず、正規表現と純粋 Go 検査で同文法を検証する。
   - **リンク識別子（`links` マップキー）**：`<kind>/<id>`（`<kind>` は 1〜31 バイトの ASCII 小文字ラベル：例 `nvlink`・`infiniband`・`roce`・`nic`・`pcie`・`cxl`・`ualink`、`<id>` はノード内リンク識別子：例 `0`・`gpu0-link3`・`mlx5_0:1`・`eth0`・`0000:01:00.0`）。閉じた enum にしないことで新インターコネクト追加時のスキーマ破壊を避けつつ、ファブリック種別間の名前空間衝突を防ぐ。
   - **時刻（`since`）**：UNIX 壁時計ミリ秒、許容範囲 `[0, 2^53)`（`0..9007199254740991`）。`/sys/nodes/<node>` の `since`（`core/liveness/node.schema.lkal:20-25`、`core/liveness/record.go:49,65-70`）と同一の表現・検証規則を採り、表示・監査用途であって死活タイマには一切使わない。
   - **上限とバイト境界**：
     - `MaxDevices = 256`、`MaxLinks = 256`（高密度 8 GPU ノードの MIG スライスや 144 本規模の NVLink＋IB＋NIC を収容しつつ肥大を防ぐ）。
     - `MaxReasonRunes = 256`、`MaxReasonBytes = 256`（UTF-8 バイト上限）。
     - `MaxRecordBytes = 65536`（64 KiB。コンパクト LKAL-JSON 符号化後の総バイト数上限。`etcdstore` の 2 MiB `maxTxnRequestBytes`［`core/store/etcdstore/etcdstore.go:26`］に対し十分な余裕を持ち、50,000 ノードでもメモリ総量を有界に保つ）。
     - **領域別符号化バイト予算**（`MaxCordonBytes = 2048`・`MaxDevicesBytes = 31720`・`MaxLinksBytes = 31720`）：ルート封筒オーバーヘッド 45 バイト（`{"$lkal":"0.1","cordon":,"devices":,"links":}`）と合算して `45 + 2048 + 31720 + 31720 = 65533 <= MaxRecordBytes` を満たし、`MaxCordonBytes` は最大 256 バイトの `reason`（最悪 JSON エスケープ含む）と最大 `since` の `cordon` を常に収容する。これにより、ある領域への正当な書き込み列が他領域への正当な書き込みをサイズ超過で失敗させない不変条件を保証する（予算超過パッチはストア呼び出し前に `ErrRecordTooLarge` を返す）。`MaxRecordBytes` は外側上限として引き続き強制する。
4. **LKAL v0.3 スキーマの表現限界（回避策を作らずギャップとして明示する）**：
   - 次の 3 点は LKAL v0.3 スキーマ単体では表現できない。スキーマ側で不自然な回避策を作らず、Go コーデック（`core/nodehealth/record.go`）で補完検証する（なお、ルート空レコード `{}` の拒否は LKAL v0.3 の `at-least-one "section"` でスキーマ側へ移し、`rec.IsEmpty()` は `Registry.ApplyPatch` の自動削除判定用に維持する）。
     1. **UTF-8 バイト長制約（`max-bytes`）の不在**：LKAL v0.3 の `max-length` は Unicode ルーン数（`utf8.RuneCountInString`）を測る。ASCII 限定の `devices`/`links` キーではルーン数＝バイト数だが、UTF-8 を許す `reason` の 256 バイト上限は Go 側で `len(reason) <= MaxReasonBytes` として強制する。
     2. **レコード全体および領域別の符号化バイト上限の不在**：`MaxRecordBytes = 65536` と領域別予算（`MaxCordonBytes`・`MaxDevicesBytes`・`MaxLinksBytes`）は Go 側の `encodeRecord` / `DecodeRecord` で強制する（書き込み時は `ErrRecordTooLarge`、読み取り時は `ErrCorruptRecord`）。
     3. **空白なし・キー昇順の正準バイト列一致**：`core/liveness/record.go:217-220`（[[0027]] 決定 3）と同じく、`DecodeRecord` は `nodeHealthSchema.Validate` の後に再符号化結果との `bytes.Equal(canonical, value)` を検証し、非正準バイト列を `ErrCorruptRecord` で拒否する。
5. **Go 型とエラー識別子（`core/nodehealth`）**：
   - 型：`State`（`StateHealthy`, `StateDegraded`, `StateFailed`）、`Cordon{Reason string, Since int64}`、`Entry{State State, Reason string, Since int64}`、`Record{Node string, Cordon *Cordon, Devices map[string]Entry, Links map[string]Entry, ModRev store.Rev}`、`Patch`（`SetCordon *string`、`ClearCordon bool`、`SetDevices map[string]EntryInput`、`DeleteDevices []string`、`SetLinks map[string]EntryInput`、`DeleteLinks []string`）、`EntryInput{State State, Reason string}`、`Outcome`（`Committed`, `Conflict`, `Unchanged`）。
   - エラー識別子：
     - `ErrNodeNotRegistered = errors.New("nodehealth: node not registered")`
     - `ErrCorruptRecord = errors.New("nodehealth: unreadable record")`
     - `ErrInvalidInput = errors.New("nodehealth: invalid input")`（不正ノード名・不正 CDI デバイス ID・不正リンク ID・不正状態・不正 `reason`・矛盾したパッチ［同一パッチ内の `SetCordon` と `ClearCordon` 同時指定など］・上限超過）
     - `ErrInvalidTime = errors.New("nodehealth: invalid wall time")`
     - `ErrRecordTooLarge = errors.New("nodehealth: record exceeds maximum byte size")`

### 3. 書き手と書き込み規律（`core/nodehealth.Registry`・`core/liveness.Registry.Delete`）

1. **書き手の分離と API 構造**：
   - `/sys/node-health/<node>` への書き込みは `core/nodehealth.Registry`（`NewRegistry(root store.Store)`・`NewRegistryWithClock(root store.Store, clock sim.Clock)`）に一本化する。死活集約器（`core/liveness`）およびコントローラ（`workload`・`unit-placement`）は一切書き込まない（コントローラは `InScope` が `/sys/` 書き込みを拒否する）。
   - 2 種の論理書き手（cordon 書き手＝運用者／将来の自動隔離、デバイス・リンク健全性書き手＝将来のハードウェア監視エージェント）は、互いに他領域を上書きしない部分更新メソッドを使う。
     - 読み取り：`Get(ctx, node) (Record, bool, error)`（不在時は `(Record{Node: node}, false, nil)`）、`List(ctx) ([]Record, store.Rev, error)`、`ListAt(ctx, atRev store.Rev) ([]Record, error)`（単一スナップショット `atRev` でページング読み取り、`listPage = 64`、不正キー・不正値は `strict` に `ErrCorruptRecord` で fail-closed）。
     - 書き込み（単発 CAS、すべて `(Record, Outcome, error)` を返す）：
       - 汎用原子パッチ：`ApplyPatch(ctx, cur Record, p Patch, wall int64) (Record, Outcome, error)`（複数デバイス・リンク遷移と cordon 遷移を 1 回の `Txn` で原子適用可能）。
       - cordon 領域向け：`SetCordon(ctx, cur Record, reason string, wall int64)`、`ClearCordon(ctx, cur Record)`。
       - デバイス・リンク領域向け：`SetDeviceHealth(ctx, cur Record, deviceID string, state State, reason string, wall int64)`、`DeleteDeviceHealth(ctx, cur Record, deviceID string)`、`SetLinkHealth(ctx, cur Record, linkID string, state State, reason string, wall int64)`、`DeleteLinkHealth(ctx, cur Record, linkID string)`。
     - 管理用削除：`Delete(ctx, node string) error`（`ModRev` compare-and-delete ループ、対象不在なら `nil` で冪等終了。孤立レコードの回収にも使えるよう `/sys/nodes/<node>` の存在を要求しない）。
   - 認証・サーバ側 RBAC 導入（[[0051]] 決定 2 の認証 ADR）までは、cordon 書き手とデバイス健全性書き手の区分はセクション単位の API 規律として保ち、同時競合時は CAS の `Conflict` で再読込・再適用する。
2. **CAS 規則と未登録ノードへの書き込み拒否**：
   - `ApplyPatch` はまず入力検証（`ValidateNode`・`wall`・パッチ文法・上限）を行い、不正ならストアを呼ばずに `ErrInvalidInput` / `ErrInvalidTime` / `ErrRecordTooLarge` を返す。
   - **ソフトステート・確定遷移限定規則（周期リフレッシュ禁止・冪等性）**：`cur` にパッチを適用した候補 `next` が意味的に `cur` と同一のとき（`cordon` の有無と `Reason`、および各 `devices` / `links` 項目の存在・`State`・`Reason` が完全に一致するとき）は、**`since` を更新せず、書き込み（`Txn` / `Put`）は行わずに `/sys/node-health/<node>` の線形化読み取り（`Get`）で `cur` の最新性（不在レコードは `ModRev == 0` に対応）を確認し、一致するときだけ `(cur, Unchanged, nil)` を返し、食い違っていれば古い `cur` として CAS 失敗と同じ `(Record{}, Conflict, nil)` を返す**。これにより [[0008]]・[[0078]] が警告した定期再書き込みによるストア書き込み嵐を防ぎつつ、古い `cur` に対する無言の `Unchanged` を排除する。
   - **空になったレコードの自動削除**：`next.IsEmpty()`（`cordon == nil && len(devices) == 0 && len(links) == 0`）になったときは、空 JSON を書かずに `Txn(cmps: [{healthKey, CmpEqual, cur.ModRev}], ops: [{OpDelete, healthKey}])` を実行する。成功時は `(Record{Node: cur.Node}, Committed, nil)`、比較失敗時は `(Record{}, Conflict, nil)` を返す。
   - **非空レコードの書き込みとノード存在前提**：`!next.IsEmpty()` のときは次を 1 回の `Txn` で実行する。
     - `cmps`: `[{Key: "/sys/nodes/" + node, Op: store.CmpNotEqual, ModRev: 0}, {Key: "/sys/node-health/" + node, Op: store.CmpEqual, ModRev: cur.ModRev}]`
     - `ops`: `[{Type: store.OpPut, Key: "/sys/node-health/" + node, Value: encoded}]`
     - `/sys/nodes/<node>` に対する `CmpNotEqual 0` は読み取り専用の存在検査であり、`/sys/nodes/<node>` を一切変更せず `ModRev` も進めない。`Txn` が `ok == false` を返したときは `r.root.Get(ctx, nodeKey, 0)` で不在を確認し、`store.ErrNotFound` なら `ErrNodeNotRegistered`、存在していれば `Conflict` を返す（`tenant.Registry` の `ErrFenced` 判別［[[0022]] 決定 8］と同一パターン）。
3. **ノード削除時の原子連動削除と未登録ノード向け健全性レコードの意味**：
   - `core/liveness.Registry.Delete(ctx, node)`（`core/liveness/registry.go:163-187`）の削除 `Txn` に `{Type: store.OpDelete, Key: healthKey}`（`healthKey` は `keyspace.Key{Family: keyspace.FamilyNodeHealth, Node: node}.Encode()` で生成するため `core/liveness` は `core/nodehealth` に依存しない）を追加し、`/sys/nodes/<node>` と `/sys/node-health/<node>` を同一 `Txn` で原子削除する（`core/store/store.go:136` により `/sys/node-health/<node>` が不在でも無害な no-op）。
   - 上記の `CmpNotEqual 0` と原子削除の組合せにより、正規の書き手（`liveness.Registry`・`nodehealth.Registry`）だけを通る限り、未登録ノードに対する孤立 `/sys/node-health/<node>` は生成も残留もしない（削除と並行した健全性書き込みが削除より先に線形化すれば同時削除され、後に線形化すれば `CmpNotEqual 0` で拒否される）。
   - 仮に直接のストア操作等で未登録ノードの `/sys/node-health/<node>` が存在した場合でも、配置経路（決定 4）は `/sys/nodes/*` を基準に左外部結合するため配置候補には一切現れず、管理者は `nodehealth.Registry.Delete` で回収できる（ただしその孤立レコード自体が破損 JSON の場合は `ListAt` が fail-closed で `ErrCorruptRecord` を返し、データ破損を黙殺しない）。

### 4. 新規配置適格性と配置経路の一貫読み取り（`core/work`・`core/controller`）

1. **配置適格性述語（`core/work/bridge.go`）**：
   - `work.NodeCandidate`（`core/work/bridge.go:23-27`）に `Cordoned bool` を追加する。
   - `work.NodeCandidateFromRecord(rec liveness.Record)` を `work.NodeCandidateFromRecords(rec liveness.Record, health *nodehealth.Record) NodeCandidate`（`Cordoned: health != nil && health.Cordon != nil`）に置き換える。旧関数は残さず、全呼び出し元（`core/controller/roc.go`・`core/sim/clustersim/ctrl_gates.go`・試験）を新関数へ更新する。健全性を読まずに候補を作る入口を残すと、cordon を無視した配置候補が作れてしまうためである。
   - `work.IsPlacementEligible(c NodeCandidate) bool`（`core/work/bridge.go:177-179`）を次へ改める：
     ```go
     return c.State == detector.StateReady && !c.Evictable && !c.Cordoned && isValidPlacementNodeName(c.Name)
     ```
   - `work.ShouldEvictPlacement(nodeName string, nodes []NodeCandidate) bool`（`core/work/bridge.go:185-195`）は**一切変更しない**。`Cordoned == true` は既存配置の退避を絶対に誘発しない。
   - **`devices`・`links` の状態は本 ADR 時点では `IsPlacementEligible` に影響させない**。現行の `work.nayutar/unit` には構造化デバイス要求がまだ存在しないため、GPU 1 基が `.failed` の 8 GPU ノードでも CPU ワークロードや他 GPU を受ける余地を残すべきであり、ノード全体を新規配置から外す判断は明示的な `cordon` のみが担う。デバイス単位のフィルタは後続の構造化デバイス要求・G1 スケジューラ ADR が `devices` / `links` を読んで行う。
2. **`InScope` と `Backend` 拡張（`core/controller/scope.go`・`core/controller/roc.go`）**：
   - `SysNodeHealth SysResource = "/sys/node-health/"` を `core/controller/scope.go:96-99` に追加し、`UnitPlacementControllerScope` の `ReadOnlySys` を `[]SysResource{SysNodes, SysNodeHealth}` に広げる（`WorkloadControllerScope` は変更せず `ReadOnlySys` 空のまま）。
   - `controller.Backend`（`core/controller/roc.go:341-351`）に `ListNodeHealth(ctx context.Context, atRev store.Rev) ([]nodehealth.Record, error)` を追加する。
   - `ObjectsBackend` は `*nodehealth.Registry` を保持し（`NewObjectsBackend(tenants map[string]TenantObjects, nodes *liveness.Registry, health *nodehealth.Registry)`、または `health == nil` 時は `ListNodeHealth` 呼び出し時に fail-closed エラー `"controller: node health registry unavailable"` を返す；`nodes == nil` の `core/controller/roc.go:432-437` と対称）。
   - `ScopedClient.ListNodeHealth(ctx context.Context, atRev store.Rev)` は `InScope` で `{SysResource: SysNodeHealth, Entrance: EntranceNone, Verb: VerbList}` を検査したうえで `backend.ListNodeHealth(ctx, atRev)` を呼び、失敗時は `wrapReadFailure(false, err)` で包む。
   - `hasReadFailureExclusion`（`core/controller/roc.go:126-145`）に `errors.Is(err, nodehealth.ErrCorruptRecord)` を追加し、`liveness.ErrCorruptRecord` と同じく再投入対象の読み取り失敗から除外する。
3. **同一スナップショット読み取り・不在時・読み取り不能時の振る舞い**：
   - `listNodeCandidates(ctx, client)`（`core/controller/roc.go:1230-1240`）は次の 2 段階を**同一ストアリビジョン**で行う。
     1. `nodeRecs, snapRev, err := client.ListNodes(ctx)` で `/sys/nodes/` をスナップショット版 `snapRev` で一覧する。
     2. `healthRecs, err := client.ListNodeHealth(ctx, snapRev)` で `/sys/node-health/` を**同一の `snapRev`**（`store.Store.Range` の `atRev = snapRev`）で一覧する。
     3. `healthRecs` をノード名で索引化し、`nodeRecs` の各要素を `work.NodeCandidateFromRecords(r, healthByNode[r.Node])` で結合する。
   - **配置 `Txn` に `/sys/node-health/<node>` の比較（`Cmp`）は入れない**。テナントオブジェクトの書き込みはテナントビュー（`/t/<tenant>/...`）上で動き、クラスタ共通の `/sys/` キーを比較に含められない（[[0006]]・[[0022]]）ほか、無関係なデバイス・リンク健全性の更新で配置 `Txn` が競合失敗するのを防ぐためである（`/sys/nodes/<node>` とも対称であり、配置と cordon が数ミリ秒差で競合しても cordon は既存配置を退避しないため安全である）。
   - **健全性レコードが不在のノード**：`healthByNode[r.Node] == nil` → `Cordoned = false`（適格）。不在は正常・未 cordon の既定状態である。
   - **健全性レコードが読み取り不能な場合（fail-closed）**：
     - ストア障害・分断・2 回目の `Range` までの間に `snapRev` がコンパクションされた場合（`store.ErrCompacted`）：`wrapReadFailure(false, err)` が `resource.ErrReadFailed` で包み、`ExecutePlacementReconcile` は配置を一切書かずに中断し、`RunnerCore` がバックオフ付きで再投入する（`ListNodes` のページ間コンパクション競合［`core/controller/scope_roc_runner_test.go:1711-1820`］と同一契約）。
     - 破損キー／破損 LKAL-JSON（`nodehealth.ErrCorruptRecord`）：fail-closed で配置を一切書かず、再投入せず `OnError` に通知する（`liveness.ErrCorruptRecord` と同一契約。修復後は定期再同期で回復する）。
     - fail-open にしない理由：`/sys/node-health/` を読めない状態で配置を続行すると、cordon 済みノード（保守中・障害隔離中）へ新規 `unit` を誤配置し得るためである。

### 5. Lean 4 モデル・証明・DRT・ユーザー所有ファイルへの影響

1. **`spec/Nayutar/Liveness.lean`・`spec/Nayutar/Statements/Liveness.lean`・`spec/Nayutar/Proofs/Liveness.lean` は一切変更しない。**
   - `/sys/node-health/<node>` は `/sys/nodes/<node>` と完全に非交な接頭辞であり、`core/liveness/aggregator.go:337` の watch にも `detector.Core` にも一切流入しない。9 つの死活安全性定理（`spec/comparator.json:12-20`）と `nayutar-drt liveness` は無変更でそのまま成立する。
2. **ユーザー所有ファイル（[[0042]] の保護閉包）でパッチ適用が要る 2 ファイル**：
   - `spec/Nayutar/Statements.lean`、`spec/Nayutar/Statements/*.lean`、`spec/comparator.json` は**変更不要**である（全保護定理の主張シグネチャは不変）。
   - 一方で、`Statements` から推移的に import される次の 2 モデルファイルはユーザー所有（`.claude/settings.json:32,47`）であり、実装エージェントがパッチを用意してユーザーが適用する。
     1. **`spec/Nayutar/Keyspace.lean`**（`Envelope.lean`・`Refs.lean`・`K8sMap.lean` が import）：
        - `inductive Family` に `| nodeHealth` を追加。
        - `relBody` に `| .nodeHealth => none` を追加。
        - `encode` に `| .nodeHealth => if isSubdomain k.node && ... then some s!"/sys/node-health/{k.node}" else none` を追加。
        - `parse` に `| ["", "sys", "node-health", node] => if isSubdomain node then some { family := .nodeHealth, ..., node := node } else none` を追加。
     2. **`spec/Nayutar/Esr.lean`**（`Statements/Esr.lean` が import）：
        - `def sysNodeHealth : String := "/sys/node-health/"` を追加（`spec/Nayutar/Esr.lean:21` 付近）。
        - `unitPlacementControllerScope`（`spec/Nayutar/Esr.lean:432-456`）の `readOnlySys` を `[sysNodes, sysNodeHealth]` に更新。
        - `structure NodeCandidate`（`spec/Nayutar/Esr.lean:535-539`）に `cordoned : Bool := false` を追加。
        - `isPlacementEligible`（`spec/Nayutar/Esr.lean:725-726`）を `c.state == .ready && !c.evictable && !c.cordoned && isLabel c.name` に更新。`shouldEvictPlacement`（`spec/Nayutar/Esr.lean:728-734`）は無変更。
        - `initState`（`spec/Nayutar/Esr.lean:2047-2049`）の初期 `NodeCandidate` に `cordoned := false` を明記。
        - なお `StoreSnap.nodes`・`nodesStable`・`placementRank`・`placementMatched` は既に `List NodeCandidate` を運ぶため追加変更は不要である。
3. **エージェント編集可能な証明・DRT の同期**：
   - `spec/Nayutar/Proofs/Esr/Guarantee.lean:367-368`（`selectPlacementNode_not_evict` の `hcElig.1.2` → `hcElig.1.1.2` へ 1 行更新）および `spec/Nayutar/Proofs/Esr/MachineClosure.lean:834-835`（`wNode` に `cordoned := false` 明記）。
   - `spec/Nayutar/Drt/Keyspace.lean` と `core/drt/keyspace_drt_test.go` に `"node_health"` / `.nodeHealth`・`"node-health"` セグメントを追加し、`nayutar-drt keyspace` で Go–Lean 一致を検証する。
   - `spec/Nayutar/Drt/Esr.lean`（`parseNodeCandidate` の `cordoned`）と `core/drt/esr_drt_test.go`（`esrNodeCandidateWire.Cordoned`、乱数生成、変異検査、`SysNodeHealth` の `InScope` ケース）を更新し、`nayutar-drt esr` で Go–Lean 一致（既知モデル乖離 0 件）を保つ。

### 6. オラクルと検証ゲート

実装完了の合格条件を次の 6 層に固定する。

1. **LKAL スキーマ検査**：`lkal check core/nodehealth/nodehealth.schema.lkal`、`lkal fmt -l core/nodehealth/nodehealth.schema.lkal`、`lkal schema check core/nodehealth/nodehealth.schema.lkal`（CI の `lkal` ジョブは `git ls-files '*.schema.lkal'`［`.github/workflows/ci.yml:141-146`］で自動捕捉）。あわせて `core/nodehealth/record_test.go`・`fuzz_test.go` で正準往復・空レコード拒否・空マップ拒否・`.unknown` 拒否・不正 CDI 名／リンク名拒否・`since` 境界・マルチバイト UTF-8 `reason` 256 バイト境界・256 件上限・64 KiB 上限（`ErrRecordTooLarge`）・非正準 JSON 拒否（`ErrCorruptRecord`）を固定する。
2. **キーコーデック試験と DRT**：`core/store/keyspace/keyspace_test.go`・`fuzz_test.go`（往復、`Rel()` 拒否、接頭辞非交、敵対セグメント拒否）および `go test -tags drt ./core/drt -run TestKeyspaceDRT`。
3. **ストア契約・実 3 メンバー etcd 試験**：`core/nodehealth/registry_test.go`（`memstore`）および `core/nodehealth/registry_etcd_test.go`（`-tags etcd`、3 メンバー `etcdtest.Start`）で同一スイート `checkHealthRegistryCore` を実行し、`Get` 不在、`SetCordon`/`ClearCordon`/`SetDeviceHealth`/`DeleteDeviceHealth`/`SetLinkHealth`/`DeleteLinkHealth`/`ApplyPatch` の `Committed`/`Unchanged`（リビジョン無進行）/`Conflict`（cordon とデバイス健全性の並行競合で他領域非破壊）、最終項目消去時の自動 `OpDelete`、未登録ノード拒否（`ErrNodeNotRegistered`、孤立キー 0 件）、`List`/`ListAt` ページング一貫性と破損 fail-closed、`liveness.Registry.Delete` による `/sys/nodes/<node>`＋`/sys/node-health/<node>` 原子削除と並行書き込み競合（孤立キー 0 件）、管理 `Delete` の冪等性を検証する。あわせて `.github/workflows/ci.yml:247,267` の `store-etcd` ジョブに `./core/nodehealth/...` を追加する。
4. **配置適格性・コントローラ SDK・ESR DRT**：`core/work/bridge_test.go`、`core/controller/controller_test.go`、`core/controller/scope_roc_runner_test.go`、`core/controller/controller_etcd_test.go` で `IsPlacementEligible`・`ShouldEvictPlacement`・`InScope`（`SysNodeHealth` の読み取り専用許可／書き込み拒否／`workload` からの拒否）・`ExecutePlacementReconcile`（不在＝適格、cordon＝除外、2 回目 `Range` の `ErrCompacted` 含む読み取り失敗＝`ErrReadFailed` で fail-closed＋再投入、`ErrCorruptRecord`＝fail-closed＋非再投入、`health == nil`＝fail-closed）を検証し、`go test -tags drt ./core/drt -run TestEsrDRT` を通す。
5. **`clustersim` シナリオ試験（`core/sim/clustersim`）**：
   - **配置・cordon シナリオ**（`ControllerHarness` に `nodeHealth *nodehealth.Registry`・`ctrlBackendWrapper.ListNodeHealth`・`RankMonitor` の `Cordoned` 反映を接続）：
     - (i) `Ready` ノードに `SetCordon` すると新規 `unit` は他ノードへ配置され、全 `Ready` ノードが cordon されると `Scheduled=false, Reason=Unschedulable` に留まり、`ClearCordon` 後に `Placed` へ収束すること。
     - (ii) 既に配置済みの `unit` が乗るノードを `SetCordon` しても、その `unit` は一切退避されないこと（`spec/placement` 不変、`Evicted=false`、`PlacementSpecRank == 0`）。
     - 同一シード再現性（`TraceHash` 一致）および `/sys/node-health/` 読み取り障害・破損時の fail-closed を確かめる。
   - **`ModRev` 非結合の回帰シナリオ**（同一 `store.Store` 上で `liveness.Registry`＋`detector.Core`／`liveness.Aggregator` と `nodehealth.Registry` を連動駆動）：
     - (iii) `Ready` ノードで進行中の疑いラウンドの最中、および `NotReady`（`evictable=false`）ノードの退避猶予期間中に、`/sys/node-health/<node>` へ `SetCordon`・`SetDeviceHealth`・`SetLinkHealth`・`ClearCordon` を繰り返しても、`/sys/nodes/<node>` の `ModRev` が変化せず、`/sys/nodes/` watch に 0 件しか届かず、疑いラウンドが中断されず `ProposeNotReady` に完遂し、退避猶予がリセットされず予定時刻に `ProposeEvictable` が発火すること。あわせて `/sys/nodes/<node>` 自体を書き換えた変異対照ではラウンド中断・猶予リセットが起きることも確認し、回帰試験の検出力を担保する。
6. **CI 実行まで未検証に残る範囲**：ローカル環境に `etcd`・`lake`・`bwrap` が無い場合、`-tags etcd`・`-tags drt`・`(cd spec && lake build)`・`cmd/check-protected-theorems`・`(cd spec && lake comparator)` は CI（`store-etcd`・`drt.yml`・`lean.yml`）の通過をもって最終確認とする。ハードウェア監視エージェント実機連携・構造化デバイス要求との突き合わせ・サーバ側認証は本 ADR の範囲外（後続 ADR・ゲート）とする。

## 根拠（調査結果・出典）

- **死活判定核と `/sys/nodes/<node>` の `ModRev` 結合**：
  - `core/liveness/detector/detector.go:443-445`：`rec.State != StateReady || rec.ModRev != tr.round.modRev` で進行中の `tr.round` を即座に `nil` にして破棄する。Lean モデルは `spec/Nayutar/Liveness.lean:337-339`（`observeRound`）。
  - `core/liveness/detector/detector.go:446-449`：`rec.State == StateNotReady && (!had || prev.State != StateNotReady || prev.ModRev != rec.ModRev)` で `tr.streak = 0` および `tr.notReadySince = now` にリセットする。Lean モデルは `spec/Nayutar/Liveness.lean:342-352`（`observeTrack`）、保護定理は `spec/comparator.json:15`（`Nayutar.Liveness.notready_observation_restarts_grace`）。
  - `core/liveness/aggregator.go:268-288,337`：集約器は `keyspace.NodesPrefix`（`"/sys/nodes/"`）だけを watch し、`EventPut` ごとに `engine.Observed` を呼ぶ。別接頭辞 `/sys/node-health/` へ分離すれば集約器経路へ一切波及しない。
- **既存システム記録の設計と検証パターン**：
  - `core/liveness/node.schema.lkal:1-36`・`core/liveness/record.go:17-40,49,65-70,126-148,173-222`：埋め込み LKAL v0.3 スキーマ、`[0, 2^53)` 壁時計ミリ秒、コンパクト LKAL-JSON、正準バイト列一致検証、`ErrCorruptRecord`。
  - `core/liveness/registry.go:18-30,110-160,163-187,189-238`：`Outcome` による単発 CAS、単一スナップショット `Range`（`strict = true`）、compare-and-delete `Txn`。
  - `core/store/store.go:35-41,127-139`：`store.Cmp` の `CmpNotEqual 0` による存在検査、`Range(..., atRev, ...)` による異接頭辞間の同一版スナップショット読み取り、不在キーへの `OpDelete` 無害性。
  - `core/store/etcdstore/etcdstore.go:26`：`maxTxnRequestBytes = 2 << 20`（2 MiB）。
- **配置経路・コントローラ SDK・`clustersim`・ESR モデル**：
  - `core/work/bridge.go:22-36,175-215`：`NodeCandidate`・`IsPlacementEligible`・`ShouldEvictPlacement`・`SelectPlacementNode`。
  - `core/controller/scope.go:93-99,207-218,573-600`：`SysResource`・`SysNodes`・`InScope` の `/sys/` 読み取り専用境界・`UnitPlacementControllerScope`。
  - `core/controller/roc.go:126-145,218-231,341-372,432-437,684-698,1230-1240,1539-1884`：`hasReadFailureExclusion`、`wrapReadFailure`、`Backend.ListNodes`、`ObjectsBackend`、`ScopedClient.ListNodes`、`listNodeCandidates`、`ExecutePlacementReconcile`。
  - `core/controller/rank.go:55-58,223-256,349-390`：`NodeCandidatesEqual`・`PlacementSpecRank`・`PlacementStatusRank`・`ProjectedPlacementMatched`。
  - `core/sim/clustersim/ctrl_harness.go:326-340,379-385,748-750,2968-3030`・`core/sim/clustersim/ctrl_gates.go:491-512,1484-1489`：[[0073]] 決定 4 により `ListNodes` はキャッシュせず毎回ライブ読み取りし、`RankMonitor` が `NodeCandidate` を評価する。
  - `spec/Nayutar/Keyspace.lean:3-12,115-174,239-289`・`spec/Nayutar/Esr.lean:21,432-456,535-539,725-741,2047-2050`・`spec/Nayutar/Proofs/Esr/Guarantee.lean:362-375`・`spec/Nayutar/Proofs/Esr/MachineClosure.lean:834-837`・`.claude/settings.json:32,47`：保護閉包（[[0042]]）の対象と修正箇所。
- **LKAL v0.2 スキーマの仕様確認**：
  - `../LKAL/schema/meta.lkal:8-113`、`../LKAL/schema/schema.go:1154-1160`（`pattern` は RE2 で `\A(?:...)\z` に自動アンカー）、`../LKAL/schema/validate.go:214-228,320-399`（`max-length` は `utf8.RuneCountInString` のルーン数、`.map` の `min-entries`/`max-entries` 対応、`max-bytes` および `.record` の `min-fields` 非対応）、`../LKAL/lexer.go:487-526`（参照パス中の引用符付きセグメントにより `/` を含むマップキーも `lkal` で参照可能）。
- **外部一次仕様（CDI デバイス命名）**：
  - CNCF Container Device Interface（CDI）仕様：`https://github.com/cncf-tags/container-device-interface/blob/main/SPEC.md` および Go リファレンス実装 `tags.cncf.io/container-device-interface/pkg/parser`（`https://pkg.go.dev/tags.cncf.io/container-device-interface/pkg/parser`）。完全修飾デバイス名 `<vendor>/<class>=<name>` の文字集合規則（vendor・class は英字始まり・英数字終わりで `[A-Za-z0-9_.-]`、device name は CDI v0.5+ で英数字始まり・英数字終わりで `[A-Za-z0-9_.:-]`）に整合させる。

## 検討した代替案

1. **`/sys/nodes/<node>` にデバイス健全性・cordon 欄を直接追加し、`detector.Core` 側を `ModRev` 非依存に改変する（不採用）**：
   - [[0078]] 決定 4 の字義どおりの案。しかし、死活集約器と運用者／ハードウェア監視エージェントが同一キーの `ModRev` CAS で競合し続ける問題は `detector` の改修だけでは解消しない。さらに `detector` を改修すると `spec/Nayutar/Liveness.lean` と保護定理 `notready_observation_restarts_grace` の意味を書き換えることになり、[[0008]]・[[0024]] の死活契約を無用に揺らすため採らない。
2. **ノード配下にデバイス・リンクごとのサブキーを切る（`/sys/node-health/<node>/cordon`、`/sys/node-health/<node>/devices/<dev>` 等）（不採用）**：
   - cordon とデバイス健全性の CAS 競合をゼロにできる。しかし CDI 完全修飾名（`/`・`=`・`:`・大文字を含む）を [[0022]] の厳格なキーセグメント文法へそのまま載せられず独自エスケープ層が必要になり、50,000 ノード規模でキー数と watch イベントが 10〜64 倍に膨らみ、1 ノードの原子読み取りや G3 の `failed`＋`cordon` 原子遷移・ノード削除時の単一 `OpDelete` も失うため採らない。
3. **`/sys/node-cordon/<node>` と `/sys/node-health/<node>` の 2 キーファミリーに分ける（不採用）**：
   - cordon 書き手とデバイス健全性書き手の CAS 競合をさらに完全に分離できる。しかし配置経路・watch のキー空間が 3 系統（`nodes`・`node-cordon`・`node-health`）に増え、将来の G3 自動隔離で「デバイス `failed`＋`cordon` 設定」を単一キー CAS で原子遷移できなくなる。確定遷移のみの書き込み規律の下では単一ノード内 CAS 競合コストは軽微であり、1 キーにまとめる利点が上回る。
4. **`cordon` を単なる真偽値（`cordon = true/false`）にする（不採用）**：
   - 最小のバイト数で表現できる。しかし保守理由や自動隔離の契機と開始時刻が残らず運用監査に耐えない。`cordon` を任意レコード `{ reason, since }` にすれば未 cordon 時は欄ごと省略され、cordon 時だけ `reason`・`since` をスキーマで必須にできる。
5. **健全性状態に 4 番目の値 `.unknown` を加える（不採用）**：
   - 「未観測」を明示値として書ける。しかし「項目の不在」と意味が重複し、監視エージェント起動直後に全デバイスへ `.unknown` を一斉書き込みする誘因となってソフトステート原則（[[0008]]）に反するため採らない。
6. **デバイスやリンクの `.failed` を本 ADR の時点で直接 `IsPlacementEligible = false` に連動させる（不採用）**：
   - 故障デバイスのあるノードへの誤配置を即座に防げる。しかし構造化デバイス要求が存在しない現段階では、8 GPU 中 1 基が故障しただけのノードや補助リンク劣化ノードまで CPU ワークロードから全面除外することになり、`cordon` の役割と衝突する。ノード全体の新規配置除外は `cordon` に一元化し、デバイス単位の選定除外は後続の構造化デバイス要求 ADR に委ねる。
7. **配置経路の `/sys/node-health/` 読み取り失敗や破損レコード時に fail-open、または破損ノードのみ個別スキップする（不採用）**：
   - fail-open は cordon 済みノードへの誤配置を許し、cordon の安全性を破るため採らない。破損ノードのみ `Cordoned = true` とみなす部分的継続は、キー自体が破損している場合にノード名を特定できず、既存の `liveness.Registry.List`・`tenant.Registry.List` の厳格 fail-closed 規約とも食い違うため採らない。
8. **配置 `Txn`（`unit` の `Apply`）に `/sys/node-health/<node>` の `ModRev` 比較を含める（不採用）**：
   - 配置コミット瞬間の cordon 変化を原子拒否できる。しかし `unit` 書き込みはテナントビュー（`/t/<tenant>/...`）上に閉じており `/sys/` キーを比較に入れられず、また無関係なデバイス・リンク更新で配置 `Txn` が失敗する副作用を生むため採らない。

## 影響とトレードオフ

- **得るもの**：
  - 死活監視（`/sys/nodes/<node>`・`core/liveness`・`spec/Nayutar/Liveness.lean`・9 保護定理）を 1 行も変えずに、デバイス・リンク健全性と新規配置除外（cordon）の正規の格納先・スキーマ・CAS 書き込み API・配置適格性効果を導入できる。
  - CDI 完全修飾名でデバイスを記録することで、後続の構造化デバイス要求・G1 フルスケジューラ・G3 ハードウェア自動隔離とそのまま結合できる。
  - ノード削除時の原子連動削除と `CmpNotEqual 0` により、未登録ノードの孤立健全性レコードを構造的に防げる。
- **失うもの・書き換えコスト**：
  - 配置経路（`listNodeCandidates`）に同一スナップショット版での `Range("/sys/node-health/", snapRev, ...)` が 1 往復増える。また `ObjectsBackend` の構築引数と `Backend` インターフェース、`clustersim` ハーネス（`ctrl_harness.go`・`ctrl_gates.go`）、および `core/work/bridge.go`・`core/controller` の既存テストの追従修正が要る。
  - ユーザー所有の 2 つの Lean モデルファイル（`spec/Nayutar/Keyspace.lean`・`spec/Nayutar/Esr.lean`）へのパッチ適用と、`spec/Nayutar/Proofs/Esr/{Guarantee,MachineClosure}.lean` および `keyspace`・`esr` DRT の同期更新が要る。
  - `core/liveness/registry.go`（`Delete` の原子削除追加）と `core/work/bridge.go`（`NodeCandidate.Cordoned`・`IsPlacementEligible`）は、並行する他作業（階層トポロジや Sandbox/CDI 側）と同一ファイルを触るため、マージ順序に注意が要る。
- **引き受けるリスク**：
  - `/sys/node-health/` に 1 件でも破損レコードが混入すると `ListAt` が fail-closed で配置全体を止める（`liveness.Registry.List` と同等のリスクであり、全書き込みをスキーマ検査済み `nodehealth.Registry` に閉じることと管理 `Delete` による復旧で抑える）。
  - サーバ側認証・RBAC が入るまでは、cordon 書き手とデバイス健全性書き手の分離はクライアント／API 規律に依存する（[[0051]] 決定 2 と同じ前提）。
  - 2 回目の `Range`（`ListNodeHealth`）までにコンパクションが起きると `ErrCompacted` → `ErrReadFailed` で再投入が起きるが、保持窓に対して 2 連続 `Range` は極短時間であり再試行で解消する。
- **今後の検証ゲート**：
  - 本 ADR 実装時に、決定 6 の全 6 層（`lkal schema check`、Go ユニット／ファズ試験、3 メンバー `etcd` 試験、`keyspace`・`esr` DRT、`clustersim` 配置＋`ModRev` 非結合回帰試験、`lake build`・`lake comparator`）を通過させる。
  - 後続の G1 構造化デバイス要求・フルスケジューラ ADR で `devices` / `links` の参照・選定規則を接続し、G3 でハードウェア監視エージェントによる自動隔離とウォームスペア置換を接続する。

## 関連ADR

- [[0078]]：G1 フルスケジューラとデバイス健全性シグナル・cordon の上位方針。本 ADR は決定 4 を `/sys/` 配下の独立キーファミリー `/sys/node-health/<node>` として具体化し、字義どおりの `/sys/nodes/<node>` 格納から離れる理由を記録した。
- [[0008]]・[[0024]]：ノード死活監視のソフトステート原則、確定遷移のみの書き込み、`detector` 状態機械、`Liveness.lean` 9 定理、および退避レート制限。本 ADR はこれらを無変更で保護する。
- [[0022]]：キー空間のセグメント文法・コーデック・`Keyspace.lean` DRT。本 ADR は 9 番目のファミリー `FamilyNodeHealth` を追加する。
- [[0027]]：システム内部記録への埋め込み LKAL v0.2 スキーマ適用と正準バイト列検査。`core/nodehealth/nodehealth.schema.lkal` は本規則に従う。
- [[0037]]：最小ワークロード種別と `core/work/bridge.go` の配置適格性・退避判定契約。本 ADR は `IsPlacementEligible` に `!c.Cordoned` を加え、`ShouldEvictPlacement` を維持する。
- [[0039]]・[[0042]]：Lean 4 強化 ESR モデル（`spec/Nayutar/Esr.lean`）および `Statements` 推移閉包の保護規則。本 ADR は `Keyspace.lean`・`Esr.lean` へのユーザー適用パッチ範囲を固定する。
- [[0051]]・[[0073]]：コントローラ SDK の `InScope`（`ReadOnlySys`）・読み取り失敗分類（`IsReadFailure`・`hasReadFailureExclusion`）・`clustersim` でのライブ読み取り契約。
- [[0077]]：ノード側デバイス注入の CDI 統一。本 ADR は `devices` マップキーを CDI 完全修飾名 `<vendor>/<class>=<name>` に揃える。
