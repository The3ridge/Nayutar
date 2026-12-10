---
title: Lease なしの /sys/leaders CAS リーダ選出と term modRev フェンス書き込みで lk-reconciler・lk-scheduler・lk-gate コンパクタを冗長化する
status: accepted
date: 2026-12-08
depends-on: ["0001", "0004", "0007", "0008", "0022", "0023", "0024", "0029", "0030", "0032", "0042", "0051", "0052", "0069", "0072", "0074", "0092", "0094", "0104", "0105"]
---

# 0110: Lease なしの /sys/leaders CAS リーダ選出と term modRev フェンス書き込みで lk-reconciler・lk-scheduler・lk-gate コンパクタを冗長化する

## コンテキスト

[[0001]] の前提のもと、[[0109]] は制御面を状態と信頼の関門 `lk-gate`・収束コントローラ宿主 `lk-reconciler`・専任スケジューラ `lk-scheduler`・死活集約器 `lk-live` の 4 プロセスへ分離し、すべてのコントローラ・スケジューラ・死活集約器が `lk-gate` の HTTP/2 mTLS API のみを話す構成を定めた。本番環境で単一障害点を排除するには、これら制御面プロセスを複数レプリカで冗長稼働させる必要がある。

- `lk-gate` の API 処理自体は各レプリカが独立した `watchcache`（[[0007]]・[[0023]]）を持つステートレスな関門であり、ロードバランサ配下でアクティブ-アクティブに水平冗長化できる。ただし、複数 `lk-gate` レプリカが同時に `Store.Compact`（[[0023]]）を競合実行しないよう、コンパクション担当の単一化（`compactor` 役割）が必要である。
- `lk-live` は [[0008]] および [[0024]] 決定 3 のとおり、設定された集約器集合上のランデブーハッシュで 3 台が各ノードの心拍をソフトステート保持し、確定遷移のみを `lk-gate` 経由の CAS で書き込むため、**リーダ選出を持たない**。
- 一方、状態遷移を駆動する `lk-reconciler` と `lk-scheduler`、および `lk-gate` 内のコンパクション実行者の協調方式は、[[0109]] 決定 9 によって本 ADR へ委ねられている。

この設計は、Nayutar がすでに固定した次の内部不変条件と形式契約を同時に満たさなければならない。

1. **ストア契約に Lease・TTL は存在しない（[[0004]]）**：`core/store.Store` は `Get`・`Range`・`Txn`（`ModRev` 比較 CAS）・`Watch`・`CurrentRev`・`Compact`・進捗通知に限定されており、etcd Lease や TTL つきキーを持たない。
2. **単一アクティブ調停者と非交スコープ（[[0051]]・[[0069]]）**：コントローラ SDK の `ScopesDisjoint` は異なる役割間（`workload` 対 `unit-placement`）の書き込み領域を分離する述語であり、同一役割の複数レプリカ競合を分離しない。また `RunnerCore`（[[0069]]）と 2 層 ESR 証明（[[0039]]・[[0054]]）は役割ごとの単一アクティブ調停者を前提とする。
3. **高々 1 未処理呼出とゼロ余裕の揺らぎなし上限（[[0072]]・[[0074]]・[[0105]]）**：強化 ESR モデル（[[0072]]）はコントローラごとに未処理の呼び出しを高々 1 つとし、[[0074]] は揺らぎなし実行における作成・削除回数を台本上限ちょうど（余裕 0）で判定する。[[0105]] はリーダ不在の複数 `workload` コントローラ下で `unobserved` 摂動が起きたときの `+1/+1` ゾンビ作成・削除上限を定めたが、これを本番の常時運用モードとして放置すれば、レプリカ数 $K$ に応じたゾンビ生成・削除の拡大を招く。
4. **単一配置書込者と単一オブジェクト書き込み境界（[[0030]]・[[0052]]・[[0094]]・[[0104]]）**：`work.nayutar/unit` の `spec/placement/**` は単一 `ActorID`（`controller:unit-placement`）が `Apply`・`Prune`・`ApplyExact`（[[0094]]）で専有し、[[0104]] 決定 3 は複数レプリカ時の二重割当防止を「リーダ選出または割当直列化」に委ねている。さらに G1 フルスケジューラ（[[0078]]・[[0090]]・[[0121]]）は複数 `unit` の Gang 全数配置・プリエンプション・排他デバイス割当を行うため、複数スケジューラが古いスナップショットから別々の `unit` を同一ノード・同一 GPU へ同時に書くと、オブジェクト単位 CAS が両方成功して二重割当が成立する。
5. **キー空間・ワイヤ・認可境界の維持（[[0022]]・[[0029]]・[[0092]]・[[0109]]・[[0111]]・[[0112]]）**：`/sys/` キーファミリーの正準一覧は [[0109]] 決定 3、ルート・書込主体・Cedar アクション対応表は [[0112]] が所有する。選出主体に自役割の選出キーと許可された `/sys/` 以外の書込権限を与えず、かつ選出主体の `/sys/` 書込自体も `term` フェンスで保護しなければならない。

## 決定

> 本決定は設計（`proposed`）であり、以下に示す `core/leader` パッケージ・ワイヤルート・`term` フェンス拡張・キャッチアップバリア・Lean モデル・DRT・`clustersim` シナリオ・Quint 拡張は未実装である。ユーザー所有保護ファイル `spec/Nayutar/Keyspace.lean`（[[0109]] 決定 3.3、推移的 import 閉包 58 定理）・`spec/Nayutar/Statements.lean`（import 到達性 `core/theoremguard.go:22-39`）・`spec/Nayutar/Statements/Leader.lean`・`spec/comparator.json`・`.claude/settings.json`（`permissions.deny` への `"Edit(spec/Nayutar/Leader.lean)"` 追加［`spec/Nayutar/Leader/` 配下にサブモジュールを分割する場合は `"Edit(spec/Nayutar/Leader/**)"` も追加］、`core/theoremguard.go:578-583, 713-759`）の変更はユーザーが適用する。

### 1. 役割ごとの冗長化モデル（3 選出役割と `lk-live` リーダなし運用、G2 進化経路）

1. **リーダ選出の役割は厳密に `reconciler`・`scheduler`・`compactor` の 3 つとする（Lease なし CAS ソフトリーダ選出＋`term` `modRev` フェンス書き込み）。**
   - **`reconciler`（`cmd/lk-reconciler`）**：スケジューリング以外の全収束コントローラ（`workload`・`job`・`endpoints`・`volume`・`subnet-ipam` 等）を単一リーダ役割として冗長化する。各コントローラは個別の SVID `/controller/<name>` を持ち（レプリカ間で共有）、`lk-gate` の `ScopeRegistry` 上ですべて役割 `reconciler` に束縛される（[[0111]]・[[0112]]）。
   - **`scheduler`（`cmd/lk-scheduler`）**：`spec/placement/**` の唯一の書込者（SVID `/scheduler/default`、`ActorID = controller:unit-placement`、[[0104]] 不変）を単一リーダ役割として冗長化する。
   - **`compactor`（`cmd/lk-gate` レプリカ間、[[0007]] 決定 5 の条項レベル改訂・[[0023]] 決定 9 のプロセス内追いつきバイパス）**：`lk-gate` レプリカは HTTP/2 API 要求をステートレス・アクティブ-アクティブに処理する一方、etcd コンパクション（`Store.Compact`、[[0023]]）のみを `lk-gate` レプリカ間で選出された単一の `compactor` 役割（SVID `/gate/<instance>`）へ限定する。`lk-gate` レプリカは同一の `core/leader` 2 キー CAS 状態機械を `/sys/leaders/compactor/{heartbeat,term}` 上で実行し、選出中レプリカのみがコンパクションを進める。
     - **複数 `lk-gate` レプリカ横断の閉じたリビジョン追跡（[[0007]] 決定 5 の条項レベル改訂・[[0023]] 決定 9 バイパス）**：受理済み [[0007]] 決定 5 は単一プロセス内のキャッシュのみを前提とし、受理済み [[0023]] 決定 9 は `Manager.Compact`（`core/store/watchcache/manager.go:111-167`）のプロセス内最大 3 秒追いつき待ちを定めていた（確定済み [[0007]]・[[0023]] ファイルは編集せず、本 ADR と [[0109]] 決定 3.4 で複数レプリカ構成の挙動を定める）。各 `lk-gate` レプリカは**いずれの `watchcache` を開くよりも先に**、`lk-gate` 内部ストア経路から自キー `/sys/gate-replicas/<instance>`（キーファミリー `FamilyGateReplica`、[[0109]] 決定 3.1；**外部 HTTP 書込ルートは存在せず、`GET` は管理者および `compactor` のみ**）を公開し、以降 `replicaPublishIntervalMs`（既定 `2000`）ごとに自レプリカの `watchcache` 閉じたリビジョン（`watchcache.Manager.CompactBound()`、`core/store/watchcache/manager.go:78-103`；開放キャッシュ 0 件時は `CurrentRev`）を更新し、**正常終了時に自キーを削除する**。起動時の設定検証では **`replicaStaleTimeoutMs > 3 × replicaPublishIntervalMs`**（既定 `15000 > 3 × 2000 = 6000`）を必須とする。`compactor` リーダは、Lease なし生存判定窓（既定 `replicaStaleTimeoutMs = 15000`；各 `/sys/gate-replicas/<instance>` の `ModRev` 変化を `compactor` のローカル単調時計で観測し、壁時計の `updatedAtMs` は使わない）内に生存が確認された全レプリカの閉じたリビジョン（自レプリカを含む）の**最小値** `minLiveClosedRev` を上限として `Store.Compact` を直接呼び出す（`compaction.minRetainedRevisions` による追加保持幅を設定する場合は `max(0, minLiveClosedRev - compaction.minRetainedRevisions)`）。生存判定窓を超過して陳腐化したレプリカは最小値計算から除外し、さらに **`replicaStaleTimeoutMs × 3` を超えて陳腐化した `/sys/gate-replicas/<instance>` キーは `compactor` リーダが `Cmp(ModRev("/sys/leaders/compactor/term") == termRev)` と `Cmp(ModRev("/sys/gate-replicas/<instance>") == observedModRev)` の原子 `Store.Txn` で削除する**。
     - **`Store.Compact` 直前の `term` 再検査 `Txn` ガードと非原子性・`Manager.Compact` 追いつきバイパスの安全性論証**：`Store.Compact(ctx, rev)`（`core/store/store.go:157`）は `Store.Txn`（`core/store/store.go:139`）ではないため、`Cmp(ModRev("/sys/leaders/compactor/term") == termRev)` を `Store.Compact` と単一原子操作にすることはできない。またレプリカ横断コンパクションは `Store.Compact` を直接呼ぶため、受理済み [[0023]] 決定 9 の `Manager.Compact`（`core/store/watchcache/manager.go:111-167`）によるプロセス内追いつき待ちをバイパスする。`compactor` は目標リビジョン `targetRev` を決定した直後・`Store.Compact(ctx, targetRev)` 呼び出しの**直前**に、`Cmp(ModRev("/sys/leaders/compactor/term") == termRev)` を検証する `Store.Txn` ガードを実行し、失敗すれば `leader.ErrStaleTerm` として即座に降格し `Store.Compact` を呼ばない。**この `Txn` 再検査は競合窓を狭めるが、`Store.Compact` 呼び出し自体を原子的にフェンスするものではなく、未準備キャッシュや遅延したレプリカのリスト／watch がコンパクションに追い越される可能性もゼロではない。それでも安全である理由は、(1) コンパクション自体が冪等かつ単調（idempotent and monotone）であるため、交代後に旧 `compactor` の遅延 `Store.Compact(targetRev)` が到達しても既にそれ以上へコンパクション済みなら `store.ErrCompacted` を返す無害な no-op となって状態を巻き戻さないこと、および (2) コンパクションに追い越された任意のリストまたは watch（初期リスト中のキャッシュ・陳腐化除外後に復帰したレプリカ・交代直後の遅延 `Compact` による追い越しを含む）は、`etcdstore.Store.Watch` が `store.ErrCompacted`（`core/store/etcdstore/etcdstore.go:265`）で上流 watch を閉じ、`watchcache` が全件再リスト（`core/store/watchcache/watchcache.go:473-529`）を行い、影響を受けた下流 watch が `ErrTooOld` / `410 Gone`（`core/store/watchcache/watch.go:267-278`）で終了してクライアントがクリーンに再リストするため、状態破損や欠落配信を生じないこと（[[0023]] 決定 9）である。**
   - `Store` 契約（[[0004]]）へ Lease・TTL を一切追加せず、`/sys/leaders/<role>/{heartbeat,term}` の 2 キーに対する `ModRev` 比較 `Txn` のみで役割ごとに高々 1 体のアクティブリーダを選出する。スタンバイ複数体は読み取り専用の watch キャッシュを温めたまま待機（warm standby）する。
   - アクティブリーダが発行する**すべての `Store.Txn`（`/sys` 書き込みを含む）**は自任期の `term` キーの `ModRev`（`termRev`）をフェンストークンとして運び、`lk-gate` が同一 `Store.Txn` 内の `Cmp(ModRev("/sys/leaders/<role>/term") == termRev)` として検証する（決定 3；非 `Txn` の `Store.Compact` は上記の呼び出し直前 `Txn` 再検査ガード＋冪等・単調性および `ErrCompacted` 再リスト契約で扱う）。これにより安全性（降格済み旧リーダの遅延書き込み拒否）は、GC/VM ポーズ・ネットワーク分断・ノード間クロックずれやクロック速度ドリフトに一切依存しない。
2. **`lk-live` はリーダ選出を行わない（[[0008]]・[[0024]] 決定 3）。**
   - `lk-live` は構成された集約器集合（`live.lkal`・`node.lkal`、gossip メンバーシップなし）上のランデブーハッシュで各ノードにつき 3 台が心拍をソフトステート保持し、確定した状態遷移と退避許可のみを `lk-gate` の `POST /sys/nodes/{node}/transition` 経由で CAS 書込する。したがって `lk-live` 向けの `/sys/leaders/` 役割は設けない。
3. **既存不変条件との整合と [[0105]] の条項レベル再位置づけ**：
   - [[0004]]（Lease 不使用）、[[0051]]（役割ごとの単一アクティブ調停者と `ScopesDisjoint`）、[[0072]]（コントローラ種別あたり高々 1 未処理呼出）、[[0104]]（単一配置書込者による `spec/placement/**` 専有）、および [[0074]] の揺らぎなしゼロ余裕上限を本番冗長化構成のまま厳密に維持する。
   - [[0105]] の `+1/+1` ゾンビ作成・削除上限（`EffectiveJitterFreeBounds`）は、本番の常時アクティブ-アクティブ運用モードとしてではなく、**リーダ選出が無効化・未配線または選出層異常により複数レプリカが一時重畳した極端障害時のフォールトトレランス境界**として位置づけ直す（[[0105]] の既存実装・回帰試験自体は障害耐性検証として維持する）。
4. **リーダなしアクティブ-アクティブは `lk-reconciler`・`lk-scheduler`・`compactor` で不採用とする。**
   - **`lk-scheduler` では安全性が破綻する**：2 体のスケジューラレプリカが古いキャッシュを見て互いに異なる未配置 `unit`（`unit-a` と `unit-b`）を同一ノードまたは同一排他デバイス（GPU 等）へ同時に配置しようとした場合、両者の `Apply` / `ApplyExact` は互いに素なキー（`/t/<t>/o/work.nayutar/unit/unit-a` と `unit-b`）を更新するため、各オブジェクトの `meta/revision` CAS は両方とも成功し、ノード容量・排他デバイスの**二重割当（double allocation）**が確定する。
   - **`lk-reconciler` でも不適合**：[[0051]] の単一アクティブ調停者と [[0072]] の高々 1 未処理呼出の前提を崩し、watch 遅延下では [[0105]] のゾンビ作成・削除窓がレプリカ数 $K$ に比例して拡大し、$K$ 倍の watch/CAS 負荷と RoC ライブロック危険を招く。
5. **G2 以降の水平拡張経路（現フェーズでは実装せず、拡張境界のみ固定する）**：
   - **`lk-reconciler` → テナントハッシュ・シャーディング＋シャード別フェンス付き `term`**：キー空間が `/t/<tenant>/` 最上位（[[0006]]・[[0022]]）かつ `watchcache` がテナント×種別単位（[[0007]]）、参照がテナント内完結（[[0010]]）であるため、テナント集合をランデブーハッシング（HRW、[[0024]] `core/liveness/hrw` と同系）で互いに素な $S$ シャードへ分割できる。シャード切替時の遅延書き込みを防ぐため、各シャード $s$ は `/sys/leaders/reconciler-shard-<s>/{heartbeat,term}` 相当の独立した `term` フェンスを必須とし、無フェンスのシャード引き継ぎは許さない。
   - **`lk-scheduler` → Nomad 型ハイブリッド（並列読み取り専用評価器 → フェンス付き単一リーダの直列化計画キュー）**：単一アクティブ書込がスループット飽和した場合に限り、複数ワーカーが共有スナップショット上で並列・楽観的に配置計画を計算し、フェンス付き単一リーダの直列化計画キューへ提出して最新台帳に対する原子的衝突検査・コミット（または棄却）を行う。これにより [[0104]] の単一書込者・単一 `ActorID` を維持したまま評価 CPU を水平スケールできる。テナント単位シャーディングおよび無協調の Omega 型マルチライタは不採用とする。

### 2. データ形状・2 キー分離・タイミング・キャッチアップバリア・グレースフル辞任

1. **キー構造（`/sys/leaders/<role>/<slot>`）**：
   - キーファミリー `FamilyLeader`（`LeadersPrefix = "/sys/leaders/"`）の正準登録と `spec/Nayutar/Keyspace.lean` の保護モデル変更宣言は [[0109]] 決定 3 に集約する。
   - `<role>` は RFC 1123 ラベル（1〜63 バイト、`ValidateLeaderRole`）とし、現行の組み込み役割名は **`reconciler`**・**`scheduler`**・**`compactor`** の 3 つに限定する（G2 拡張時は `reconciler-shard-<n>`・`scheduler-<name>`）。
   - `<slot>` は固定 2 値 **`heartbeat`** または **`term`** のみ許可し、それ以外のサブキー・末尾 `/`・余剰セグメントは `Parse`/`Encode` で `ErrInvalid` 拒否する。
2. **2 キー分離の意味論（セルフフェンス回避と単調フェンスの分離）**：
   - **`/sys/leaders/<role>/heartbeat`**：アクティブリーダが `retryPeriodMs` ごとに `Cmp(ModRev(heartbeat) == myHbRev) ∧ Cmp(ModRev(term) == myTermRev)` で更新する生存記録キー。通常の心拍更新では `term` キーへ一切書き込まない。
   - **`/sys/leaders/<role>/term`**：初回獲得・タイムアウト奪取・グレースフル辞任の**任期境界でのみ**更新するフェンストークンキー。同一任期中は `ModRev(term)` が完全に不変となるため、調停・配置書き込みの `Cmp(ModRev(term) == termRev)` が自分自身の心拍更新で衝突（セルフフェンス）することを防ぐ。交代・辞任時は必ず単一 `Store.Txn` で `heartbeat` と `term` を同時更新するため、`ModRev(term)` は任期境界ごとに厳密単調増加する。
3. **LKAL v0.3 スキーマ（新設パッケージ `core/leader`、[[0009]] のリソース封筒ではない）**：
   - `core/leader` に埋め込み LKAL v0.3 スキーマ（`//go:embed`＋`schema.Compile`、[[0027]]・[[0092]] と同一方式）を置き、空白なし正準 LKAL-JSON で保存する。最大レコード長は 16 KiB、復号破損は `ErrCorruptRecord` で fail-closed とする。将来のアップグレード選好向け推測欄（`binaryVersion`・`emulationVersion`）および `term.state == .vacant` と重複する `resigned` 欄は置かない。

   ```lkal
   // core/leader/heartbeat.schema.lkal（素描）
   @lkal "0.1"
   lkal-schema = "0.3"
   id = "nayutar:sys/leader-heartbeat/0.1"
   version = "0.1.0"
   doc = "Schema for /sys/leaders/<role>/heartbeat."

   root {
     field "holder"          { type = .string, required = true, min-length = 1, max-length = 128 }
     field "principal"       { type = .string, required = true, min-length = 1, max-length = 594 }
     field "termSeq"         { type = .int,    required = true, min = 1, max = 9007199254740991 }
     field "leaseDurationMs" { type = .int,    required = true, min = 1000, max = 600000 }
     field "updatedAtMs"     { type = .int,    required = true, min = 0, max = 9007199254740991 }
   }
   ```

   ```lkal
   // core/leader/term.schema.lkal（素描）
   @lkal "0.1"
   lkal-schema = "0.3"
   id = "nayutar:sys/leader-term/0.1"
   version = "0.1.0"
   doc = "Schema for /sys/leaders/<role>/term (ModRev is the canonical fencing token)."

   root {
     field "holder"    { type = .string, required = true, min-length = 1, max-length = 128 }
     field "principal" { type = .string, required = true, min-length = 1, max-length = 594 }
     field "termSeq"   { type = .int,    required = true, min = 1, max = 9007199254740991 }
     field "state"     { type = .enum,   required = true, values = [.active, .vacant] }
   }
   ```

   ```lkal
   // core/leader/gate_replica.schema.lkal（素描：/sys/gate-replicas/<instance> 用）
   @lkal "0.1"
   lkal-schema = "0.3"
   id = "nayutar:sys/gate-replica/0.1"
   version = "0.1.0"
   doc = "Schema for /sys/gate-replicas/<instance> (closed watch-cache revision heartbeat)."

   root {
     field "closedRev"   { type = .int, required = true, min = 0, max = 9007199254740991 }
     field "updatedAtMs" { type = .int, required = true, min = 0, max = 9007199254740991 }
   }
   ```

   - `updatedAtMs` と `termSeq` は観測・診断用であり、**死活判定（リーダおよび `/sys/gate-replicas/<instance>` の陳腐化判定の双方）に `updatedAtMs` を一切使わず、ローカル単調時計での `ModRev` 変化観測のみを用いる。フェンス照合には常にストアの `ModRev(term)` を使う**。
4. **専用 `/sys/leaders/{role}` 経由の実行と役割主体の一意束縛**：
   - `lk-reconciler` と `lk-scheduler` は直接 etcd へ接続しない（[[0109]] 決定 1）。`lk-gate` が HTTP/2 ルート `GET /sys/leaders/{role}`（`?watch=true` 対応）および `POST /sys/leaders/{role}/{acquire,renew,resign}` を公開し、認証済み mTLS SVID から `principal` と許可役割を確定したうえで 2 キー CAS `Txn` を組み立てる（ルート・書込主体・Cedar アクションの正準一覧は [[0112]]）。
   - 各役割主体は自役割の `/sys/leaders/<its role>/{heartbeat,term}` のみを上記ルート経由で CAS でき、他役割への操作は `403 Forbidden` で拒否する。
5. **タイミング既定値とスタンバイのローカル単調時計判定**：
   - **初期既定値**（[[0109]] 決定 4 の `replication` LKAL サブレコードの既定値）：
     - `leaseDurationMs = 15000`（15s：スタンバイのテイクオーバ待機時間）
     - `renewDeadlineMs = 10000`（10s：アクティブリーダの更新失敗による自己降格期限）
     - `retryPeriodMs = 2000`（2s：心拍更新およびスタンバイ再試行周期）
   - **起動時検証する必須不等式**：`retryPeriodMs >= 200`、`renewDeadlineMs > retryPeriodMs * 1.2`、`leaseDurationMs > renewDeadlineMs`（既定比 1.5；最大 50% の相対クロック速度差まで誤奪取を回避）。加えて `lk-gate` の `compaction` 設定では **`replicaStaleTimeoutMs > 3 × replicaPublishIntervalMs`**（既定 `15000 > 3 × 2000 = 6000`）を必須とし、違反時は起動前に終了コード `2` で fail-closed 拒否する。
   - **Kubernetes の `15s / 10s / 2s` との対比**：Kubernetes の `kube-controller-manager` / `kube-scheduler` も既定値として `15s / 10s / 2s` を用いるが、`client-go` にはフェンスが無いためタイマ比がスプリットブレイン抑止を兼ねざるを得ない。Nayutar では安全性は決定 3 の `term` `modRev` フェンスが時計・ポーズに無関係に保証するため、タイマの役割は**フェイルオーバ遅延と不要な交代スラッシングの調整（活性と安定性）**に純化される。
   - **ローカル単調時計によるテイクオーバ判定**：スタンバイは `heartbeat` の `ModRev`（`observedHbRev`）と `term` の `ModRev`（`observedTermRev`）・`state` を監視し、`observedHbRev` 変化時点（および初回観測時点）を自プロセスの単調時計（`sim.Clock.Now()`）で `lastObservedMono` に記録する。テイクオーバは、(a) 両キー不在（初回獲得）、(b) `term.state == .vacant`（グレースフル辞任後の即時引き継ぎ；`0..retryPeriodMs/4` のジッタのみ挟む）、(c) `sim.Clock.Now() - lastObservedMono >= leaseDurationMs`（タイムアウト奪取）、のいずれかで `Cmp(ModRev(heartbeat) == observedHbRev) ∧ Cmp(ModRev(term) == observedTermRev)` の原子 2 キー `Txn` を発行する。
   - **アクティブリーダの自己降格**：アクティブリーダは `renew` または任意の書き込みが `staleTerm` を返した瞬間、あるいは `sim.Clock.Now() - lastRenewedMono >= renewDeadlineMs` に達した瞬間に、調停コンテキストを即座にキャンセルしてスタンバイへ戻る。
6. **キャッチアップバリア（Catch-Up Barrier）**：
   - **新規に `acquire`（または `takeover`）へ成功したリーダは、自身の参照するすべてのローカル watch キャッシュが `acquire` `Txn` のコミットリビジョン（`acquireRev`）以上のリビジョン（`observedRev >= acquireRev`）を観測するまで、1 件も書き込みを発行してはならない。**
   - ウォームスタンバイの watch ストリームが `acquireRev` より遅れているあいだに調停・配置を開始すると、直前の旧リーダがコミットした作成・削除・配置変更を見落とし、古いスナップショットに基づく誤削除・再作成・二重配置を引き起こす。
   - `acquire` 成功応答は `acquireRev`（`termRev` に等しい `Store.Txn` コミット版）を返す。`core/wire.Client` は HTTP/2 上の `RequestProgress` RPC を持たないため、更新のない静かなプレフィックスで `bookmarkIntervalSec`（60 秒）待ちを起こさないよう、新リーダは全購読キャッシュについて watch イベント／ブックマーク到達版が既に `>= acquireRev` でない限り**線形化可能 `List`（`atRev = 0`、応答の `Revision >= acquireRev` を必須検証；`lk-gate` 内部の一貫読み取りが [[0007]] 決定 2 で etcd へ進捗要求する）**を HTTP/2 追いつきバリアとして実行し、全キャッシュが `>= acquireRev` に達するまでワーカーの書き込み発行をブロックする。バリア通過後にのみ調停・配置ワーカーを起動し、バリア待機中に `renew` 失敗や `staleTerm` で降格した場合は 1 件も書かずにスタンバイへ戻る。
   - このキャッチアップバリアは、決定 6 の Lean モデル（`spec/Nayutar/Leader.lean`・保護定理 `leader_no_write_before_catchup`）と `clustersim` 決定論シミュレーションの双方で機械検証する。
7. **グレースフル辞任（[[0109]] 決定 9 との連携）**：
   - `SIGINT` / `SIGTERM` を受けたアクティブリーダは、[[0109]] 決定 9.2 の `/readyz` 反転・watch 停止・進行中 1 キー `ProcessKey` の完了待ちを終えた直後に `POST /sys/leaders/{role}/resign` を呼ぶ（`compactor` は `lk-gate` 内部で同一 `Txn` を実行）。
   - `resign` は `Cmp(ModRev(heartbeat) == myHbRev) ∧ Cmp(ModRev(term) == myTermRev)` の下で `heartbeat`（`termSeq = myTermSeq + 1`）と `term`（`termSeq = myTermSeq + 1`, `state = .vacant`）を単一 `Store.Txn` で更新する。これにより (a) 辞任した旧リーダの飛行中・遅延書き込みは即座に `ModRev(term)` 不一致で拒否され、(b) ウォームスタンバイが watch で `.vacant` を受信した瞬間に `leaseDurationMs`（15s）を待たず短時間で引き継ぐ。

### 3. `term` `modRev` フェンス書き込み契約・ワイヤ仕様・fail-closed 降格

1. **HTTP/2 リクエストヘッダ仕様（`Nayutar-Leader-Term` のみ）**：
   - 既存の応答ヘッダ `Nayutar-Owner-Revision`（`core/wire/codec.go:23`、[[0030]]）と同じ `Nayutar-*` 命名規約に従い、リクエストヘッダ **`Nayutar-Leader-Term`** を 1 つだけ定義する。値は 10 進の正の整数（`termRev >= 1`、先頭ゼロ・符号・空白・重複ヘッダ不可）とする。
   - **役割ヘッダ（旧案 `Nayutar-Leader-Role`）は置かない。** 選出役割は認証済み mTLS SVID から `lk-gate` の `ScopeRegistry`（[[0111]]・[[0112]]）が一意に決定するため、クライアントからの役割申告は冗長であり削除する。
   - 文法不正は認可・ストア呼出前に HTTP **`400 Bad Request`**（`kind = .badRequest`）で fail-closed 拒否する。オブジェクト封筒（[[0009]]・[[0025]]）や Patch 文書（[[0029]]）の本文スキーマには混入させず、全書き込み入口へ直交的に適用する。
2. **適用範囲（選出主体の全 `Store.Txn`、`/sys` 書込を含む）と主体クラス別強制**：
   - **選出主体の全 `Store.Txn` を例外なくフェンスする**：選出必須の主体（`reconciler` に属する各 `/controller/<name>`、`scheduler` の `/scheduler/default`、`compactor` の `/gate/<instance>` による `/sys/leaders/compactor/*` CAS 書込および `replicaStaleTimeoutMs × 3` 超過の陳腐化 `/sys/gate-replicas/<instance>` 削除；非 `Txn` の `Store.Compact` は決定 1.1 の直前 `Txn` `term` 再検査ガード＋冪等・単調性および `ErrCompacted` 再リスト契約に従う）が発行する**すべての `Store.Txn`** に `Cmp(ModRev("/sys/leaders/<role>/term") == termRev)` を適用する。対象には以下すべてを含む：
     - テナントオブジェクトの全 11 書き込み入口（[[0052]]・[[0094]] の `Create`・`Update`・`Patch`・`Delete`・`Apply`・`ApplyExact`・`Prune`・`Adopt`・`Release`・`UpdateStatus`・`PatchStatus`）および同一 `Txn` 内で更新される `/t/<tenant>/ref/...`・`/sys/host-ports/...` 索引（[[0116]]）。
     - 選出主体が許可されて発行する **`/sys/*` 書き込み `Txn`**（例：`/sys/leaders/<role>/heartbeat` の `renew`、および `lk-reconciler` 内の `controller:subnet-ipam` が書き込む `/sys/subnet-leases/<node>/<tenant>`・`/sys/cidr-quarantine/<family>/<prefix-key>` [[0124]]）。
   - 読み取り・`List`・`Watch`・`Explain`・`dryRun=true` への誤付与は `400 Bad Request` で拒否する。
   - **主体クラス別強制（[[0112]] 連携）**：
     - 選出必須として登録されたコントローラ／スケジューラ主体からの全書き込みでは `Nayutar-Leader-Term` を**必須**とする（欠落は `400 Bad Request`）。
     - リーダ選出対象外の主体（`lk-live`・`lk-node`・`lk` 利用者・`unit`）からの `Nayutar-Leader-Term` 付与は `403 Forbidden` で拒否する。
3. **`Store.Txn` へのフェンス組込とエラー判別**：
   - `lk-gate` は `core/store/tenant.Registry.View` のテナントフェンス（[[0022]] 決定 8）と同じ構造で、テナント書き込み（`core/resource.Objects`）および `/sys/` 書き込みハンドラの `Store.Txn` 実行ラッパへ絶対キー比較 **`Cmp(ModRev("/sys/leaders/<role>/term") == termRev)`** を組み込み、既存のテナントフェンス・オブジェクト `ModRev`・所有権・参照・ホストポート `Cmp` と**同一の `Store.Txn`** で原子的に検証する。
   - `Store.Txn` が `succeeded == false` を返した場合、`lk-gate` は直後に `rootStore.Get(ctx, "/sys/leaders/<role>/term", 0)`（定足数読み取り）を行い、`ModRev != termRev` または不在・`.vacant` であれば **`leader.ErrStaleTerm`** を返す（`ModRev(term)` は単調増加であり一度失効した値が復活しないため偽陽性は生じない）。この定足数読み取り自体がストア障害で失敗した場合は、すでに `Txn` が未適用と確定しているため `K502` ではなく `resource.ErrReadFailed`（コードなし `503`）を返す。`ModRev == termRev` かつテナントフェンスも有効なら、通常の `meta/revision` CAS 競合（`casConflict`）として扱う。
   - 差分なし no-op で `Txn` を省略する経路でも、選出主体からの書き込み呼び出しでは `term` の現在版を確認し、失効していれば `leader.ErrStaleTerm` を返して降格契機を逃さない。
4. **失効 `term` のワイヤエラーと `core/controller` での fail-closed＋ステップダウンフック（第 4 類を増やさない）**：
   - **`core/wire/error.schema.lkal` の拡張**：`error.kind` 列挙へ **`.staleTerm`** を追加し、ワイヤ応答を **HTTP `412 Precondition Failed`**（`status = 412, kind = .staleTerm, path = "/sys/leaders/<role>/term", message = "leader term is stale"`、`code` なし）に固定する。通常のオブジェクト版競合（`409` / `casConflict`）、所有権競合（`409` / `K201`–`K206`）、結果不明（`503` / `K502`）、読み取り失敗（コードなし `503`）と HTTP ステータスおよび `kind` の双方で完全に分離する。
   - **[[0052]] 決定 1 の未適用除外の条項レベル拡張**：`leader.ErrStaleTerm` は `tenant.ErrFenced` と同じく `Store.Txn` の比較失敗により未適用が確定した誤りであるため、結果不明 `K502` に包まず `412` / `.staleTerm` へ写像する（[[0052]] 決定 1 の「新規 ADR による除外追加」規則に準拠）。
   - **`core/controller`（`roc.go`・`runner.go`）の 3 類分類維持とステップダウンフック**：
     - [[0051]] 決定 3 が固定した `ClassifyWriteError`（`core/controller/roc.go:113-124`）の **3 類（`DispositionRetryCAS`・`DispositionReReadOnIndeterminate`・`DispositionFailClosed`）はそのまま維持し、第 4 の分類は追加しない。**
     - `WireBackend` は `412` / `.staleTerm` を `leader.ErrStaleTerm` へ復元する。`ClassifyWriteError` はこれを **`DispositionFailClosed`**（その場での RoC 再試行 0 回）へ分類し、`ShouldRequeueError`（`core/controller/roc.go:241-249`）も `false`（作業キューへの再投入なし）を返す。さらに、複数アクション走査中の無駄な後続書き込みと `"ReconcileFailed"` 誤記録を防ぐため、以下 3 点を必須とする：
       1. `ExecuteWorkloadReconcile`（`core/controller/roc.go:1608`）および `ExecutePlacementReconcile`（`core/controller/roc.go:1929`）は、`errors.Is(err, leader.ErrStaleTerm)` を観測した瞬間に（`ErrUncompletedDocument` と並列で）**即座に短絡リターン**し、残りの子 `unit` 書込や親 `UpdateStatus` / 失敗 `PatchStatus` を一切発行しない。
       2. `failureReasonToken`（`core/controller/roc.go:321`）は `errors.Is(err, leader.ErrStaleTerm)` に対して **`""`（空文字）** を返し、`SpecFailureReasons` へ `"ReconcileFailed"` を記録しない。
       3. `hasReadFailureExclusion`（`core/controller/roc.go:191`）に `errors.Is(err, leader.ErrStaleTerm)` を追加し、`IsReadFailure` と混同しない。
     - `Runner` 実行外殻（`core/controller/runner.go`）に任意のステップダウンフック（`OnStaleTerm func()`）を設け、`ProcessKey` が `errors.Is(err, leader.ErrStaleTerm)` を観測した瞬間にフックを呼び出してアクティブリーダの調停コンテキストを即座にキャンセルし、スタンバイへ降格させる。

### 4. 障害モデルと etcd スナップショット復元要件

1. **障害モデル（非ビザンチン）**：
   - 本リーダ選出および `term` フェンスの安全性・活性が想定する障害モデルは**非ビザンチン（non-Byzantine）**である。具体的には、クラッシュ停止・クラッシュ再起動、任意の長さの GC/VM ポーズ、ネットワーク分断・非対称パケット欠落・無制限のメッセージ遅延および順序逆転、任意の壁時計オフセット、ならびに単調時計速度ドリフトを許容する。合意ストア（etcd v3.6 定足数）は [[0004]] のとおり線形化可能な信頼の根として扱う。
   - 偽造 SVID や改ざんされた `lk-gate` 等のビザンチン障害は本プロトコルの安全性モデルの外に置き、mTLS/CA（[[0111]]）および Cedar 認可（[[0112]]）の信頼境界で防御する。
2. **etcd スナップショット復元時の単調リビジョン保全（`--bump-revision`・`--mark-compacted` 必須）**：
   - `ModRev(term)` フェンスの安全性は、クラスタのライフタイムを通じてストアリビジョンが**狭義単調増加し、過去に発行されたリビジョンへ巻き戻らないこと**を前提とする。古いスナップショットから etcd をそのまま復元すると MVCC リビジョンが巻き戻り、残存する旧リーダの `termRev` が復元後の新規リビジョンと偶然一致したり、稼働中の `watchcache` やコントローラキャッシュと矛盾したりする危険が生じる。
   - したがって、災害復旧等で etcd をスナップショットから復元する運用手順では、`etcdutl snapshot restore` に必ず **`--bump-revision <N>`**（障害前の到達リビジョンを確実に上回る増分 `N` を加算）と **`--mark-compacted`**（`--bump-revision > 0` と併用必須であり、かさ上げ先までの履歴をコンパクション済みとして記録し、全クライアントおよび `watchcache` にクリーンな再リストを強制する）を指定しなければならない。

### 5. Gang 配置の原子性不変条件 G-1〜G-4 と [[0121]] への委譲

G1 フルスケジューラ（[[0078]]）が $M$ 個の `unit` からなる Gang（`PlacementGroup`）を複数の単一オブジェクト `Apply`/`ApplyExact` 呼び出しに分けて書き込む場合、$k$ 件（$1 \le k < M$）だけ書いた直後にアクティブリーダがクラッシュ・交代すると、部分配置された `unit` が残る窓が生じる。本 ADR では次を決定する。

1. **複数 `unit` を 1 本の巨大 `Store.Txn` で一括コミットする方式は採用しない。**
   - 各 `unit` は `o/`・`own/`・必要に応じ `ref/`・`/sys/host-ports/` の複数キーを原子更新する（[[0030]]・[[0094]]・[[0116]]）。etcd の単一 `Txn` には操作数上限（既定 `max-txn-ops = 128`）と要求サイズ上限（既定 `1.5 MiB`）があり、大規模 Gang では物理的に単一 `Txn` へ収まらない。さらに `core/resource.Objects` と `core/wire` の単一オブジェクト境界（[[0030]]・[[0104]]）を破る。
2. **2 相予約／コミット型の収束プロトコルの具体設計は [[0121]] へ委譲し、[[0121]] が本 ADR に依存して受け入れる次の 4 不変条件を固定する。**
   - **不変条件 G-1（全段階 `termRev` フェンス必須）**：Gang の予約記録（または `PlacementGroup` 状態遷移）・各 `unit` への `Apply`/`ApplyExact`・コミット確定・ロールバック `Prune` のすべてを、決定 3 の `Cmp(ModRev(term) == termRev)` 付きで実行する。これにより旧リーダと新リーダの操作は 1 件も交錯しない。
   - **不変条件 G-2（クラッシュ後の決定論的ロールフォワード／ロールバック）**：$1 \le k < M$ 件書込後にリーダが交代した場合、新リーダはストア上の状態（予約状態と各 `unit` の `spec/placement`）のみから未完 Gang を決定論的に識別し、残り $M-k$ 件の完遂（ロールフォワード）または既配置 $k$ 件の `Prune` 回収（ロールバック）のいずれかへ有限手で収束させること。
   - **不変条件 G-3（未確定 Gang による資源占有・デッドロックの不在）**：Gang 全体が確定する前に部分配置された `unit` が永続的にノード・デバイス資源を占有して他 Gang をデッドロックさせないこと（`lk-node` 起動条件または未確定回収タイムアウト／ロールバックにより [[0078]] 決定 5(a) を満たすこと）。
   - **不変条件 G-4（サイズ非依存性と非原子的 Quint 検証）**：任意サイズ $M$ の Gang が単一 `Store.Txn` 上限に依存せず成立すること。[[0121]] の Quint モデル（`model/scheduler/`）は Gang 全体を 1 原子ステップとして省略せず、**`unit` ごとの非原子的コミット、途中クラッシュ、およびリーダ `term` 交代遷移**を明示的にモデル化して G-1〜G-3 を検証すること。

### 6. 検証オラクル・ユーザー所有 Lean 定理主張・検証コマンド

本決定の実装完了は、次の 4 層の機械判定オラクルがすべて緑になることで判定する。未実装・未実行の段階では検証済みと主張しない（[[0048]]）。

1. **Lean 4 形式モデルと DRT（`spec/Nayutar/Leader.lean`・`nayutar-drt leader`）**：
   - `core/leader` の純粋な選出・更新・奪取・辞任・キャッチアップバリア・フェンス判定核を時計・網・ディスク・乱数・ストア非依存で実装し（`core/boundaries_test.go` 適合）、独立した実行可能 Lean 4 モデル **`spec/Nayutar/Leader.lean`** と DRT スイート **`nayutar-drt leader`**（`spec/Nayutar/Drt/Leader.lean`・`core/drt/leader_drt_test.go`、PR 1,000 件／main 10,000 件）で 1 対 1 照合する。あわせてユーザーによる `spec/Nayutar/Keyspace.lean` 同期（[[0109]] 決定 3.3）後に **`nayutar-drt keyspace`** を通す。
   - **ユーザー所有 Lean 定理主張および保護設定変更の明示（[[0042]]）**：`spec/Nayutar/Keyspace.lean`（[[0109]] 決定 3.3、推移的 import 閉包 58 定理）・`spec/Nayutar/Statements.lean`（ルートモジュール到達性 `core/theoremguard.go:22-39`）・`spec/Nayutar/Statements/Leader.lean`・`spec/comparator.json`・`.claude/settings.json` はユーザー所有／保護対象であり実装エージェントは編集しない。定理ガード（`core/theoremguard.go:578-583` `checkProtectedModelsSynced` および `core/theoremguard.go:713-759` `checkClaudeSettingsProtection`・`CheckClaudeSettingsProtectionBytes`）は、`Statements` の推移的 import 閉包に含まれるすべてのモデルファイルが `.claude/settings.json` の `permissions.deny` の `"Edit(<pat>)"` 規則で覆われていることを機械検証する（`.claude/settings.json:26-48` の既存記述形式と一致；`spec/Nayutar/Keyspace.lean`・`spec/Nayutar/Store.lean`・`spec/Nayutar/Statements.lean`・`spec/Nayutar/Statements/**`・`spec/comparator.json` は既存、`.github/CODEOWNERS:4` の `/spec/ @Kaikei-e` が `checkCodeownersProtection` を満たし、`guard_protected_paths.py`・`guard_push_commands.py` は動的閉包で保護する）。ユーザーがリポジトリ外パッチとして `.claude/settings.json` の `permissions.deny` へ追加すべき厳密なルール文字列は **`"Edit(spec/Nayutar/Leader.lean)"`** とする（`spec/Nayutar/Leader/` 配下にサブモジュールを分割する場合は **`"Edit(spec/Nayutar/Leader/**)"`** も追加する）。あわせてユーザーが `spec/Nayutar/Statements/Leader.lean`・`spec/Nayutar/Statements.lean`・`spec/comparator.json` へ追加すべき保護定理主張は次の 7 件とする。
     1. `leader_term_rev_strictly_monotonic`：`acquire`・`takeover`・`resign` により `ModRev(term)` は狭義単調増加し、`renew` は `ModRev(term)` を変えない。
     2. `leader_at_most_one_active_term`：任意の到達可能状態で、1 役割に対し `term.state == .active` を満たす有効 `termRev` は高々 1 つである。
     3. `leader_stale_term_write_rejected`：`termRev < currentTermModRev` または `term.state == .vacant` のフェンス付き書き込み（テナント・`/sys` 問わず）は常に `staleTerm` で拒否され、ストア状態を変えない。
     4. `leader_renew_preserves_term_rev`：正当な現リーダの `renew` 成功は `ModRev(heartbeat)` のみを進め、`ModRev(term)` と `term.holder` を不変に保つ（セルフフェンス不在）。
     5. `leader_resign_invalidates_prior_term`：`resign` 成功後は `term.state == .vacant` かつ `ModRev(term) > oldTermRev` となり、辞任者の旧 `termRev` による後続書き込みと `renew` はすべて拒否される。
     6. `leader_takeover_requires_matching_hb_and_term`：複数スタンバイの同時 `takeover` で成功するのは高々 1 体である。
     7. `leader_no_write_before_catchup`：`acquire`（または `takeover`）で `acquireRev` を得たリーダは、観測済みキャッシュリビジョンが `>= acquireRev` になるまで 1 件の調停・配置書き込みも発行できない（決定 2.6 キャッチアップバリア）。
2. **`core/sim/clustersim` 決定論シミュレーション（[[0032]]・[[0074]]）**：
   - レプリカごとに単調時計レート係数を注入できる `SkewedClock`（`sim.Clock` 実装）、`sim.MemNet`（分断・片方向ドロップ・遅延）、`sim.Queue`（レプリカ単位の任意時間プロセス凍結）の上で、複数レプリカの `lk-reconciler`（$K \ge 2$）・`lk-scheduler`（$K \ge 2$）・`lk-gate`（$K \ge 2$、`compactor` 選出含む）を `memstore`・`watchcache` と結合駆動する。
   - 必須シナリオと合格基準：
     - **プロセス停止（GC/VM ポーズ）**：アクティブリーダを `> leaseDurationMs` 凍結してフェイルオーバさせた後、旧リーダを再開させる。**旧リーダからの書き込み成功 = 0 件**（`/sys` 含む）、全残存書込が `412 staleTerm` で fail-closed＋ステップダウンフック降格、[[0074]] のゼロ余裕上限違反 0 件（[[0105]] の `+1/+1` 余裕なし）。
     - **キャッチアップバリア**：旧リーダがリビジョン $R$ で書き込んだ直後に交代し、新リーダが `acquireRev > R` を獲得した時点でキャッシュが $R-1$ に遅れている状態を注入する。キャッシュが `>= acquireRev` に追いつくまで**書き込み発行 = 0 件**、追いつき後に正常収束すること。
     - **ネットワーク分断・片方向ドロップ**：アクティブリーダを分断し、フェイルオーバ後に復旧する。**旧リーダ書込成功 = 0 件**、単調時計上のフェイルオーバ時間が `<= leaseDurationMs + retryPeriodMs + 処理上限` に収まること、回復後に ESR 収束すること。
     - **クロックずれ・クロック速度ドリフト**：レプリカ間に絶対壁時計オフセット（±数時間）と単調時計速度差（±10%、および `leaseDurationMs / renewDeadlineMs` 比を超える極端ドリフト）を注入する。絶対オフセットは無影響、比内の速度差では不要交代 0 件、極端ドリフトで強制奪取が起きても**旧リーダ書込成功 = 0 件**。
     - **グレースフル辞任と複数 `lk-gate` レプリカ間 `compactor`**：アクティブリーダ停止時に `resign` させ、`leaseDurationMs` 未満（`< 2 * retryPeriodMs`）での引き継ぎと旧リーダ書込 0 件を検証する。さらに複数 `lk-gate` レプリカが全 `watchcache` 開放前に `/sys/gate-replicas/<instance>` を公開する下で、(a) 単一 `compactor` のみが生存レプリカ間の最小閉じたリビジョンまで `Store.Compact` を進め、正常終了したレプリカは自キーを削除し、`replicaStaleTimeoutMs × 3` を超えて陳腐化したキーは `compactor` が `term`＋`ModRev` CAS で削除すること、(b) 凍結・分断された 1 レプリカが `replicaStaleTimeoutMs` 超過で除外されてコンパクションが進行し、復帰時（または未準備キャッシュのリストがコンパクションに追い越されたとき）に `store.ErrCompacted`（`core/store/etcdstore/etcdstore.go:265`）と `ErrTooOld` / `410 Gone`（`core/store/watchcache/watch.go:267-278`）でクリーンに再リストすること、(c) 交代直前の旧 `compactor` が直前 `Txn` `term` 再検査で抑止され、また再検査後に注入した遅延 `Store.Compact` が冪等 no-op（`ErrCompacted`）または安全な再リスト契機となり状態破損・巻き戻し 0 件であることを検証する。
     - **スケジューラ二重割当防止**：2 体の `lk-scheduler` が同一ノード・排他デバイスを競合配置する下でポーズ・分断を注入し、全ステップで**二重割当 = 0 件**を検証する。
     - **変異検査（`TestInvariantsCatchSabotage` 拡張）**：フェンス `Cmp` 省略変異およびキャッチアップバリア省略変異に対して上記シナリオが確実に失敗（検出力 100%）すること、および同一シードでの `TraceHash` 完全一致を検証する。
3. **実 3 メンバー etcd 結合試験（`-tags etcd`）**：
   - 3 メンバー `etcdtest.Start` 上で、`acquire`/`renew`/`takeover`/`resign` の原子性、テナント書込・`/sys` 書込双方への `term` フェンス適用、`412 staleTerm` と `409 casConflict`・`503 K502` の厳密分離、`/sys/gate-replicas/<instance>` の公開と `compactor` の最小閉じたリビジョン算出・直前 `Txn` `term` 再検査、および他役割 `/sys/leaders/<other>/*`・他 `/sys/*` 書込の `403` 拒否を検証する。
4. **[[0121]] の Quint スケジューラモデル拡張（[[0090]] 連携）**：
   - `model/scheduler/` に単調増加 `activeTerm`・各レプリカの `heldTerm`・`unit` ごとの非原子的コミット・途中クラッシュ／`term` 交代遷移・フェンス付きコミットガード（`heldTerm == activeTerm`）を組み込み、[[0090]] の (a) Gang 部分割当デッドロック不在、(b) プリエンプション優先度単調性、(c) 弱公平性下の飢餓不在、および排他資源の二重割当不在を、リーダ交代を跨ぐ実行上で TLC＋Apalache＋ITF リプレイ検証する。
5. **検証コマンド**：

   ```sh
   docdag validate && docdag lint --strict
   lkal schema check core/leader/*.schema.lkal core/wire/error.schema.lkal
   test -z "$(gofmt -s -l .)" && go vet ./...
   go test ./... && go test -race ./...
   go test -tags drt ./core/drt/...
   go test -tags etcd ./core/leader/... ./core/wire/... ./core/resource/... ./core/controller/...
   (cd spec && lake build) && (cd spec && lake comparator)
   govulncheck -test ./... && govulncheck -test -tags drt,etcd ./...
   python3 scripts/agent-harness/harness_selfcheck.py
   ```

   （[[0121]] 実装後は `quint typecheck`・`quint test`・TLC/Apalache 性質別検証・`go test -tags quint ./core/scheduler/...` を追加実行する。）

## 根拠（調査結果・出典）

本決定は、第一に Nayutar の内部不変条件（[[0004]] の Lease 非採用、[[0008]]・[[0024]] の `lk-live` ランデブーハッシュ、[[0023]] のコンパクション境界、[[0051]] の 3 類失敗処理・単一アクティブ調停者・`ScopesDisjoint`、[[0072]] の高々 1 未処理呼出、[[0074]] のゼロ余裕上限、[[0104]] の単一配置書込者、[[0030]]・[[0052]] の単一オブジェクト CAS 境界）から導かれる。あわせて、以下の一次資料・査読論文によりアルゴリズムの安全性・災害復旧要件・進化経路の妥当性を裏付けた（外部実装のコードや依存は一切取り込まず、アルゴリズム概念のみをクリーンルーム設計へ適用する）。

1. **分散ロックの安全性にはストア層で検証する単調増加フェンストークンが必須**：
   - Mike Burrows, *The Chubby Lock Service for Loosely-Coupled Distributed Systems* (USENIX OSDI '06) — 遅延・順序逆転した旧ロック保持者の要求をサーバ側で拒否するための sequencer：https://www.usenix.org/conference/osdi-06/chubby-lock-service-loosely-coupled-distributed-systems
   - Martin Kleppmann, *How to do distributed locking* (2016) — GC ポーズ・VM 停止・ネットワーク遅延の下ではタイムアウト／Lease のみでは安全性を保てず、ストレージ層が単調増加フェンストークンを検査する必要があることの論証：https://martin.kleppmann.com/2016/02/08/how-to-do-distributed-locking.html
   - etcd v3 Concurrency API（`Campaign` と `CreateRevision`）— MVCC の単調増加リビジョンを `Txn` 内のフェンス条件として用いる原理（Nayutar は Lease を持たないため `ModRev(term)` の明示的 2 キー CAS で同等の単調フェンスを実現する）：https://etcd.io/docs/v3.6/dev-guide/api_concurrency_reference_v3/
2. **etcd スナップショット復元時の単調リビジョン保全（決定 4.2）**：
   - etcd v3.6 公式運用ガイド「Disaster recovery」（`etcd.io`）：`etcdutl snapshot restore` において `--bump-revision <N>` で復元後の MVCC リビジョンを障害前到達値より十分大きくかさ上げし、必須併用の `--mark-compacted` でかさ上げ先までをコンパクション済みとすることで、リビジョン巻き戻しによるクライアント／キャッシュ不整合を防ぐ仕様：https://etcd.io/docs/v3.6/op-guide/recovery/
3. **ローカル単調時計による Lease なし CAS リーダ選出・既定タイミング（Kubernetes 対比）**：
   - Kubernetes `kube-controller-manager` リファレンス — `leader-elect-lease-duration=15s`・`leader-elect-renew-deadline=10s`・`leader-elect-retry-period=2s` の既定値と `RetryPeriod < RenewDeadline < LeaseDuration` 制約：https://kubernetes.io/docs/reference/command-line-tools-reference/kube-controller-manager/
   - Kubernetes `client-go` `tools/leaderelection/leaderelection.go` — (a) フェンスを保証しないことの明記、(b) レコード内タイムスタンプを信用せずローカル経過時間で判定するため任意の絶対クロックオフセットには耐えるが任意のクロック速度ドリフトには耐えず、`LeaseDuration / RenewDeadline` 比で耐性を調整する設計：https://github.com/kubernetes/client-go/blob/master/tools/leaderelection/leaderelection.go
4. **古いキャッシュ・複数コントローラ干渉・ESR 収束に関する研究知見**：
   - Xudong Sun et al., *Anvil: Verifying Liveness of Cluster Management Controllers* (USENIX OSDI '24) — 非同期配送と古いビューの下での ESR 定式化と検証：https://www.usenix.org/conference/osdi24/presentation/sun-xudong
   - Xudong Sun et al., *Automatic Reliability Testing for Cluster Management Controllers* (Sieve, USENIX OSDI '22) — 古い状態・未観測状態・中間状態摂動によるコントローラ障害の実証（[[0063]]・[[0105]] の背景）：https://www.usenix.org/conference/osdi22/presentation/sun
   - Bingzhe Liu et al., *Kivi: Verification for Cluster Management* (USENIX ATC '24) — 複数コントローラループ間の干渉と古いキャッシュによる非収束の分析：https://www.usenix.org/conference/atc24/presentation/liu-bingzhe
5. **大規模スケジューラの並行化とコントローラシャーディングの先行設計**：
   - Abhishek Verma et al., *Large-scale cluster management at Google with Borg* (EuroSys '15)：https://research.google/pubs/large-scale-cluster-management-at-google-with-borg/
   - Malte Schwarzkopf et al., *Omega: flexible, scalable schedulers for large compute clusters* (EuroSys '13)：https://research.google/pubs/omega-flexible-scalable-schedulers-for-large-compute-clusters/
   - HashiCorp Nomad Architecture（BSL-1.1 のため**クリーンルーム上の設計参照のみ、コード・依存は一切非採用**）：https://developer.hashicorp.com/nomad/docs/concepts/architecture
   - Apache Mesos Architecture：https://mesos.apache.org/documentation/latest/architecture/

## 検討した代替案

すべての代替案は変更量の大小ではなく、Nayutar の不変条件と分散アルゴリズムの設計上の正しさで評価した。

1. **リーダなしアクティブ-アクティブ（CAS/RoC + ESR のみ）**：
   - **不採用理由（設計上の誤り）**：`lk-scheduler` では 2 レプリカが異なる `unit` を同一ノード・排他デバイスへ同時に配置すると、互いに素なオブジェクトキーに対する `meta/revision` CAS が両方成功し、**二重割当（安全性破綻）**が防げない。`lk-reconciler` でも `ScopesDisjoint`（[[0051]]）は同一役割の複数レプリカを分離せず、[[0072]] の高々 1 未処理呼出・[[0074]] のゼロ余裕上限が崩れ、watch 遅延下で [[0105]] のゾンビ作成・削除がレプリカ数 $K$ に比例して拡大する。
2. **無協調の Omega 型楽観的マルチライタ・スケジューラ**：
   - **不採用理由（不変条件衝突と活性リスク）**：複数スケジューラが直接ストアへ競合書き込みして二重割当を防ぐには、Gang 内の全 `unit` の `ModRev` と共有ノード／デバイス割当台帳キーを 1 本のマルチキー `Txn` で原子更新する必要がある。これは [[0051]] の `/sys/` 読み取り専用スコープ・[[0030]]/[[0104]] の単一オブジェクト `ApplyExact` 書き込み境界と衝突し、高競合下で [[0090]] 性質 (c)（弱公平性下の飢餓不在）を脅かす。
3. **ストア契約 `Store` へ etcd Lease / TTL を追加する案（etcd `concurrency.Election` 型）**：
   - **不採用理由（契約破壊と本質的非充足）**：[[0004]] の「Lease と TTL つきキーをストア契約に含めない」原則を直接破り、G2 のストア候補比較（[[0005]]）すべてへ分散セッション TTL の実装責務を波及させる。さらに TTL だけでは GC ポーズやネットワーク遅延下の旧リーダ書込を止められず結局 `ModRev` フェンスが不可欠であるため、TTL を入れずに CAS 2 キー＋`ModRev(term)` フェンスで完結させる方が単純かつストア非依存で正しい。
4. **フェンスなしのソフトリーダ選出（`client-go` `leaderelection` 同等）**：
   - **不採用理由（安全性不足）**：フェンスなしのリーダ選出は GC ポーズ・ネットワーク分断・大きなクロック速度ドリフト時にスプリットブレインを防げない。Nayutar のスケジューラ二重割当禁止（[[0078]]・[[0104]]）とゼロ余裕上限（[[0074]]）はタイマの運に依存させてはならない。
5. **テナント書込のみをフェンスし `/sys` 書込をフェンス対象外とする案**：
   - **不採用理由（スプリットブレイン残存）**：`lk-reconciler` 内の `controller:subnet-ipam` が書き込む `/sys/subnet-leases/<node>/<tenant>`（[[0124]]）や `/sys/leaders/<role>/heartbeat` 等の `/sys` 書込に `term` フェンスが欠落すると、降格済み旧リーダの遅延要求が新リーダのリース割当を上書き・破壊する。選出主体のすべての `Store.Txn` を一律フェンスする方が漏れがなく単純である。
6. **`ClassifyWriteError` へ第 4 分類（`DispositionStepDown`）を追加する案**：
   - **不採用理由（契約膨張）**：[[0051]] 決定 3 は RoC の書き込み失敗分類を 3 類（CAS 版競合・結果不明・fail-closed）に固定している。`staleTerm` は RoC の観点では「再試行 0 回・再投入なし」の fail-closed と完全に同一であり、リーダ降格は RoC ではなく `Runner` 外殻のステップダウンフックで扱う方が層分離と既存契約を壊さない。
7. **クライアントに `Nayutar-Leader-Role` ヘッダを自己申告させる案**：
   - **不採用理由（冗長な信頼面）**：認証済み mTLS SVID から `lk-gate` の `ScopeRegistry` が役割を一意に決定できるため、クライアント申告ヘッダは不一致チェックの複雑さを増やすだけで利点が無い。
8. **`heartbeat` と `term` を単一キー `/sys/leaders/<role>` に統合する案**：
   - **不採用理由（セルフフェンスによる活性破綻）**：単一キーへ心拍を書き込むたびに `ModRev` が進み、アクティブリーダ自身が並行して送る調停・配置書き込みの `Cmp(ModRev == termRev)` が自分の心拍更新と衝突して失敗し続ける。
9. **キャッシュ追いつきを待たずに新リーダの書き込みを即開始する案（キャッチアップバリア省略）**：
   - **不採用理由（古いビューによる誤操作）**：ウォームスタンバイの watch キャッシュが `acquireRev` より遅れていると、旧リーダが任期末期にコミットした作成・削除・配置変更を未観測のまま上書き・二重配置する危険が残る。
10. **複数 `unit` を 1 本の巨大 `Store.Txn` で書く Gang 配置コミット、およびスケジューラへのテナントシャーディング／Mesos 型二層オファー**：
    - **不採用理由**：巨大 `Txn` は etcd の `max-txn-ops`（128）・要求サイズ上限（1.5 MiB）で破綻し、テナントシャーディングは全テナント共有ノード資源に構造的に適用不能、二層オファーは大域最適化とプリエンプション（[[0078]]）で資源断片化を招く。

## 影響とトレードオフ

### 得るもの
- **時計・ポーズ非依存の厳密な書き込み安全性（`/sys` 含む）**：非ビザンチン障害下で GC ポーズ・分断・クロック速度ドリフトが起きても、降格済み旧リーダからの書き込みはテナント・`/sys` を問わず etcd の `Store.Txn` レベルで 0 件に抑止される。
- **交代直後の古いキャッシュ抑止**：キャッチアップバリアにより、新リーダが `acquireRev` 以前の古いビューに基づいて誤った書き込みを発行しない。
- **既存形式モデル・不変条件の完全保存**：[[0004]]（Lease なし）・[[0051]]（3 類失敗処理・単一アクティブ調停者）・[[0072]]（高々 1 未処理呼出）・[[0074]]（ゼロ余裕上限）・[[0104]]（単一配置書込者）をそのまま本番冗長化構成へ持ち込め、複数 `lk-gate` レプリカ間のコンパクション競合も `compactor` 役割で閉じる。
- **最小限のストア負荷と高速計画切替**：平常時の選出コストは 1 役割あたり 2 秒に 1 回の単一キー CAS のみであり、計画停止時は `resign` による即時 `.vacant` 通知＋ウォームスタンバイで短時間に引き継げる。

### 失うもの・引き受けるリスク
- **G0〜G1 での役割あたり書き込みスループット上限**：1 役割につきアクティブ 1 体のみが書き込むため、極めて大規模なテナント数・配置レートに達した場合は G2 進化経路（シャーディング／並列評価キュー）へ移行する必要がある。
- **異常クラッシュ時のフェイルオーバ遅延とキャッチアップ待ち**：アクティブリーダが `resign` できずに異常終了・分断された場合、最大 `leaseDurationMs`（既定 15s）に加えてキャッシュが `acquireRev` に追いつくまでの間、当該役割の調停・新規配置が一時停止する（既存の稼働中コンテナおよび `lk-gate` 読み書き・`lk-live` 死活監視には影響しない）。
- **全書き込み `Txn` への 1 比較追加コスト**：選出主体からの全書き込み `Store.Txn` に `Cmp(ModRev(term) == termRev)` が 1 件増える。
- **災害復旧時の運用制約**：etcd スナップショット復元時に `--bump-revision` と `--mark-compacted` を付け忘れるとリビジョン単調性前提が崩れるため、運用手順書と復旧試験で必須化する。
- **`Store.Compact` の非原子窓・`Manager.Compact` 追いつきバイパスと陳腐化待機**：`Store.Compact` は `Store.Txn` でないため直前 `Txn` 再検査後も厳密な原子的フェンスは張れず、またレプリカ横断コンパクションでは [[0023]] 決定 9 のプロセス内 `Manager.Compact` 追いつき待ちをバイパスする（冪等・単調性、および追い越されたリスト／watch の `store.ErrCompacted`・`ErrTooOld` / `410 Gone` 再リストで安全性を保つ）。また `lk-gate` レプリカの異常停止時は最大 `replicaStaleTimeoutMs`（既定 15s；`> 3 × replicaPublishIntervalMs` 必須）の間コンパクションがそのレプリカの最終報告リビジョンで待機し、`replicaStaleTimeoutMs × 3` 超過後に `compactor` が陳腐化キーを削除し、除外後に復帰したレプリカは再リストを要する。
- **保護ファイル更新手順**：`spec/Nayutar/Keyspace.lean`（[[0109]] 決定 3.3、推移的 import 閉包 58 定理）・`spec/Nayutar/Statements.lean`（`core/theoremguard.go:22-39`）・`spec/Nayutar/Statements/Leader.lean`・`spec/comparator.json`・`.claude/settings.json`（`permissions.deny` への `"Edit(spec/Nayutar/Leader.lean)"` 追加［サブモジュール分割時は `"Edit(spec/Nayutar/Leader/**)"` も追加］、`core/theoremguard.go:578-583, 713-759`）はユーザー所有／保護ファイルであるため、実装時にユーザーによる更新を要する。

## 関連ADR

- [[0001]]：動かさない前提（YAML 非採用・G0〜G4 検証ゲート・オラクル先行）。
- [[0004]]：Lease・TTL を含まない内部 `Store` 契約。本 ADR の Lease なし CAS リーダ選出の直接の制約。
- [[0006]]・[[0007]]・[[0010]]・[[0023]]：テナント最上位キー空間・テナント×種別 `watchcache`・コンパクション境界・テナント内参照境界（本 ADR 決定 1.1 および [[0109]] 決定 3.4 で [[0007]] 決定 5 を複数 `lk-gate` レプリカの `/sys/gate-replicas/<instance>` 最小閉じたリビジョンへ条項レベル改訂し、[[0023]] 決定 9 の `Manager.Compact` プロセス内追いつき待ちをバイパスする理由と `ErrCompacted`/`ErrTooOld` 再リスト安全性を明記）。
- [[0008]]・[[0024]]：ソフトステート死活監視（`lk-live` のリーダなし・ランデブーハッシュ運用、単調時計判定原則）。
- [[0022]]・[[0092]]：キー空間文法と `/sys/` キーファミリー規約（正準一覧は [[0109]] 決定 3）。
- [[0027]]・[[0095]]：LKAL v0.3 埋め込みスキーマ検証方式。
- [[0029]]・[[0030]]・[[0094]]：HTTP/2 ワイヤ層・葉パス所有権・`ApplyExact` を含む全 11 書き込み入口（`Nayutar-Leader-Term` ヘッダと `412 staleTerm` を追加）。
- [[0032]]：`core/sim` と `clustersim` 決定論シミュレーション基盤。
- [[0042]]：ユーザー所有保護 Lean ファイル（`Keyspace.lean`・`Statements/`・`comparator.json`）の保護境界。
- [[0048]]：未実装・未検証機能の完了主張禁止。
- [[0051]]・[[0069]]：コントローラ SDK 契約（3 類失敗処理の維持・単一アクティブ調停者・`ScopesDisjoint`・`InScope`・`RunnerCore`＋ステップダウンフック）。
- [[0052]]：オブジェクト書き込み契約（結果不明 `K502` からの未適用除外リストへ `leader.ErrStaleTerm` を条項レベル追加）。
- [[0072]]・[[0074]]・[[0105]]：強化 ESR モデルの 1 未処理呼出規律・揺らぎなしゼロ余裕上限、および [[0105]] `+1/+1` ゾンビ上限のフォールトトレランス境界としての再位置づけ。
- [[0104]]：スケジューラの単一 `ActorID`（`controller:unit-placement`）による `spec/placement/**` 専有契約。
- [[0078]]・[[0090]]・[[0121]]（提案中・兄弟 ADR）：G1 フルスケジューラの Gang 配置・Quint 検証契約・実装 ADR（本 ADR に依存し、不変条件 G-1〜G-4 と非原子的 `unit` コミット／クラッシュ／`term` 交代モデルを受け入れる）。
- [[0109]]（提案中・兄弟 ADR）：制御面 4 プロセス分離（`lk-gate`・`lk-reconciler`・`lk-scheduler`・`lk-live`）・全 `/sys/` キーファミリー正準一覧・設定スキーマ・`WireBackend`・グレースフルシャットダウン。
- [[0111]]（提案中・兄弟 ADR）：組み込み CA・SVID→`(ActorID, role)` 対応表（`/gate/<instance>`・`/controller/<name>`・`/scheduler/default`・`/live/<instance>`）。
- [[0112]]（提案中・兄弟 ADR）：TLS 1.3 SPIFFE mTLS 認証・サーバ側 Cedar 認可・`ScopeRegistry`・`/sys` ルート／書込主体／Cedar アクション正準一覧。
- [[0114]]・[[0116]]・[[0124]]（提案中・兄弟 ADR）：`lk-node` デーモン、配置 `Txn` 内維持の `/sys/host-ports/...`、および `lk-reconciler`（`controller:subnet-ipam`）による `/sys/subnet-leases/<node>/<tenant>`・`/sys/cidr-quarantine/<family>/<prefix-key>` のフェンス付き書込。
