---
title: ノード記録 /sys/nodes/<node> の rack 欄を広域から狭域への階層トポロジパス topology で置き換える
status: proposed
date: 2026-12-06
depends-on: ["0008", "0022", "0024", "0027", "0042", "0078"]
---

# 0091: ノード記録 /sys/nodes/<node> の rack 欄を広域から狭域への階層トポロジパス topology で置き換える

## コンテキスト

[[0024]] の決定 7 は、ノード死活記録 `/sys/nodes/<node>` を `evictable`・`rack`・`since`・`state` の 4 欄を持つ LKAL-JSON と定め、単一の RFC 1123 ラベル `rack`（1〜63 バイト）でノードの障害ドメインを表現した（`core/liveness/node.schema.lkal:1-31`、`core/liveness/record.go:73-98`）。死活判定の中核 `core/liveness/detector` および Lean 4 モデル `spec/Nayutar/Liveness.lean` は、この `rack` の一致・不一致によって同一ラック内中継者（`rackProbers`）と別ラック証人（`witnessProbers`）を選出している（`core/liveness/detector/detector.go:353-395`、`spec/Nayutar/Liveness.lean:294-325`）。

一方、[[0078]] の決定 2 は、G1 フルスケジューラが同一ドメイン内への集約（pack）とドメイン間の分散（spread）を単一の階層トポロジ木の上で評価できるよう、`/sys/nodes/<node>` の `rack` 欄を任意の深さの階層トポロジ（例：ゾーン > ラック > スイッチ > NVLink／ファブリックドメイン）へ一般化することを求めた。単一階層の `rack` のままでは、複数ゾーンにまたがる同名ラックの区別、ラック配下のスイッチや NVLink ドメイン単位の集約、CPU 専用ノードとアクセラレータ搭載ノードの深さの異なる混在（異種深さ）を表現できない。

本 ADR は `/sys/nodes/<node>` のトポロジ表現、文法と上限、死活監視における障害ドメイン導出規則、登録・状態遷移時の書き込み契約、旧形式の扱い、Lean モデルと検証ゲートを確定する。以下は本 ADR の範囲外とする。

- デバイス単位・リンク単位の健全性状態および新規配置除外（cordon）は、別キー族として [[0092]] で定める。
- スケジューラの pack／spread 評価アルゴリズムおよび配置制約スキーマは後続のスケジューラ ADR で定める。本 ADR はその入力データと接頭辞比較の意味論を与える。

## 決定

### 1. トポロジ表現：`rack` を廃止し、広域から狭域への文字列リスト `topology` で置き換える

- `/sys/nodes/<node>` の LKAL-JSON から `rack` 欄を完全に削除し、順序付き文字列リスト欄 `topology`（LKAL `.list` of `.string`、Go では `[]string`）に置き換える。`rack` と `topology` を並存させない。
- `topology` の要素は **最も広域なドメインから最も狭域なドメイン** への根から葉へのパス（root-to-node path）として並べる（例：`["zone-a", "rack-01", "sw-02", "nvlink-0"]`）。単一ラック構成は長さ 1 のパス（例：`["rack-0"]`）で表す。
- `core/liveness/node.schema.lkal` を次の内容に更新し、非互換な形状変更に合わせてスキーマ `id` を `"nayutar:sys/node/0.2"`、`version` を `"0.2.0"` とする。
  ```lkal
  @lkal "0.1"

  lkal-schema = "0.3"
  id = "nayutar:sys/node/0.2"
  version = "0.2.0"
  doc = "Schema for node liveness records under /sys/nodes/<node>."

  root {
    field "evictable" {
      type = .bool
      required = true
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
      values = [.pending, .ready, .notready]
    }
    field "topology" {
      type = .list
      required = true
      min-items = 1
      max-items = 16
      items {
        type = .string
        min-length = 1
        max-length = 63
        pattern = "[a-z0-9]([a-z0-9-]*[a-z0-9])?"
      }
    }
  }
  ```
- 正準 LKAL-JSON バイト列は、`$lkal` の後にトップレベル欄を ASCII 辞書順（`evictable`・`since`・`state`・`topology`）で空白なしに直列化した 1 通りとする。
  - 例：`{"$lkal":"0.1","evictable":false,"since":1700000000000,"state":{"$enum":"ready"},"topology":["zone-a","rack-01"]}`
  - `DecodeRecord`（`core/liveness/record.go:174-222`）は、`lkal.FromJSON`・`nodeSchema.Validate` に加え、復号した `Record` を `encodeRecord` で再符号化したバイト列との `bytes.Equal` 一致検査を引き続き必須とする。
- **レベル名と異種深さの扱い**：
  - レベル名（`zone`・`rack`・`nvlink` 等）はノード記録の中に持たせず、ストアに新しいクラスタ共通キー族も追加しない。ノード記録は単体で自己完結した木パスのみを保持し、深さ番号と人間向けレベル名の対応表が必要な場合は将来のスケジューラ設定層が別名表として持つ。
  - クラスタ内でノードごとに `len(topology)` が異なる異種深さを許可する（例：CPU ノード `["zone-a", "rack-01"]` と同一ラックの GPU ノード `["zone-a", "rack-01", "nvlink-0"]`）。
  - 深さ `k`（1 始まりの接頭辞長、`k >= 1`）における同一ドメイン判定は、局所セグメント単体ではなく **根からの長さ `k` の接頭辞一致** で定義する。`core/liveness` に純粋関数 `SameDomainAtDepth(a, b []string, depth int) bool` を提供し、`depth >= 1 && len(a) >= depth && len(b) >= depth && slices.Equal(a[:depth], b[:depth])` を返す。これにより `["zone-a", "rack-1"]` と `["zone-b", "rack-1"]` は深さ 2 で別ドメインと判定され、深さ 2 のノードと深さ 3 のノードは深さ 3 で誤って一致しない。

### 2. 文法と上限

- **セグメント文法**：各要素は [[0022]] のラベル文法（`core/store/keyspace/validate.go:23-45`）および従来の `rack` 規則（`core/liveness/record.go:82-98`）と同一の RFC 1123 ラベルとする。
  - 正規表現：`[a-z0-9]([a-z0-9-]*[a-z0-9])?`（ASCII 小文字・数字・内側のみの `-`）。
  - 1 セグメントあたり **1〜63 バイト**（ASCII のみのためルーン数とバイト数は一致する）。
  - 空文字、大文字、`.`、`/`、`_`、`$`、`%`、空白、制御文字、先頭または末尾の `-`、非 ASCII バイトを拒否する。`/` を禁止するため、表示用やデバッグ用の `/` 結合表現は単射となる。
  - 異なる深さでの同一ラベル文字列の出現（例：`["pod-0", "0", "0"]` や `["east", "east"]`）は許可する。したがって `node.schema.lkal` の `topology` には `unique = true` を付けない。
- **深さの上限と下限**：
  - 最小深さ：**1**（`min-items = 1`）。**空のトポロジ（`nil` または `[]`）は禁止する。** 未配置・未知ドメインの特別値を作らず、すべての登録ノードをトポロジ木上の非空パスに固定する。単一ラック・開発環境は 1 要素パス（例：`["rack-0"]`）を使う。
  - 最大深さ：**16**（`max-items = 16`）。物理階層と論理ファブリック階層（region > zone > campus > building > hall > pod > row > rack > chassis > switch > nvlink 等）を余裕をもって収容しつつ、過大なパスによるメモリ・帯域の膨張を防ぐ。
- **総バイト上限と検証の一致**：
  - `max-items = 16` と要素あたり `max-length = 63` により、セグメント総バイト数は最大 `16 × 63 = 1,008` バイト、`/` 結合表現は最大 `1,023` バイト、`/sys/nodes/<node>` の正準 LKAL-JSON 全体は最大 `1,156` バイトに抑えられる。
  - 上記より厳しい別の総バイト上限を Go 側だけに独自追加しない。これにより `node.schema.lkal`（LKAL v0.3 スキーマ検証）と Go 側の `ValidateTopology(path []string) error`（定数 `MinTopologyDepth = 1`・`MaxTopologyDepth = 16`・`MaxTopologySegmentLen = 63`）が受理する集合が完全に一致する。
- **エラー識別子**：
  - `core/liveness/record.go` の `ErrInvalidRack` を削除し、`ErrInvalidTopology = errors.New("liveness: invalid topology")` に置き換える。
  - `ValidateTopology` と `encodeRecord` は不正な `topology` に対して `ErrInvalidTopology` をラップして返す。`DecodeRecord` がストアから読んだ不正値（空配列・深さ 17 以上・不正セグメント・非正準表現・旧 `rack` 欄）に対して返すエラーは引き続き `ErrCorruptRecord`（`/sys/nodes/<node>` キー文脈付き）とする。

### 3. 死活監視の障害ドメイン導出、`detector`・Lean モデル・定理への影響

- **障害ドメインの導出規則（設定 `FailureDomainDepth`）**：
  - `core/liveness/detector.Config` に `FailureDomainDepth int` を追加する（既定値 `0`、`Validate()` で `< 0` を拒否する）。
  - ノードの `Topology` から死活監視の障害ドメイン接頭辞を導出する純粋関数を次のように定める（Go では `core/liveness.FailureDomain(path []string, depth int) []string` および `core/liveness/detector` 内の `failureDomain(path []string, depth int) []string`、Lean では `Nayutar.Liveness.failureDomain`）。
    - `depth == 0` のとき：`path` 全体（既定動作）。深さ 1 のクラスタ（`["rack-0"]`）でも深さ 2 の単一ゾーン複数ラック構成（`["zone-0", "rack-0"]`・`["zone-0", "rack-1"]`）でも、設定漏れで全ラックが 1 ゾーンに潰れて証人が 0 台になる事故を防ぐ。
    - `depth >= 1` のとき：`path[:min(depth, len(path))]`（先頭 `depth` 要素、パスが短ければ全体）。例：`["zone-a", "rack-0", "nvlink-0"]` と `["zone-a", "rack-0", "nvlink-1"]` および CPU ノード `["zone-a", "rack-0"]` の混在クラスタで `FailureDomainDepth = 2` を設定すれば、3 台すべてが同一の障害ドメイン `["zone-a", "rack-0"]` に写り、ラック電源断や ToR 故障時に別ラック（`["zone-a", "rack-1"]` 等）から証人を選べる。より浅いノード `["zone-a"]` は `["zone-a"]` となり、`["zone-a", "rack-0"]` とは別ドメインとして空ドメインやパニックを起こさず扱われる。
- **`core/liveness/detector` の変更**（`core/liveness/detector/detector.go`）：
  - `Record.Rack string` を `Record.Topology []string` に置き換える。`Core.Observed` は `rec.Topology` を `slices.Clone` して内部マップ `c.known[node]` に保存し、呼び出し側のスライス書き換えから隔離する。
  - `Config.RackProbers int`（`defaultRackProbers = 2`）を `Config.DomainProbers int`（`defaultDomainProbers = 2`）に置き換え、`Config.FailureDomainDepth int`（既定値 `0`）を追加する。`Config.Validate()` は `c.DomainProbers < 0` と `c.FailureDomainDepth < 0` を拒否する。
  - `rackProbers` を `domainProbers` に改名し、`targetDomain := failureDomain(c.known[node].Topology, c.cfg.FailureDomainDepth)` に対して：
    - `domainProbers`：`m != node && rec.State == StateReady && slices.Equal(failureDomain(rec.Topology, c.cfg.FailureDomainDepth), targetDomain)` を満たす未疑い候補から `rotateCandidates` 後に先頭 `c.cfg.DomainProbers` 台を選ぶ。
    - `witnessProbers`：`m != node && rec.State == StateReady && !slices.Equal(failureDomain(rec.Topology, c.cfg.FailureDomainDepth), targetDomain)` を満たす候補（担当中なら `tr.heard && !tr.window.Suspect(now)`）から `rotateCandidates` 後に先頭 `c.cfg.WitnessProbers` 台を選ぶ。
  - `core/liveness/engine.go:138-146` の `AggregatorEngine.Observed` は `Topology: slices.Clone(rec.Topology)` を `detector.Record` に渡す。
- **Lean 4 モデル・定理・証明への影響（[[0042]] に基づくユーザー所有ファイルの明示）**：
  - `spec/Nayutar/Liveness.lean` は `spec/Nayutar/Statements/Liveness.lean` から import される推移的閉包に含まれ、ユーザー所有の保護対象ファイルである（`.claude/settings.json:33`、`core/theoremguard.go:27-39, 397-482`）。実装担当エージェントはリポジトリ外の scratch パッチを用意し、ユーザーがレビューして適用する。変更箇所は次の 6 点のみである。
    1. `structure Record`（`spec/Nayutar/Liveness.lean:125-131`）：`rack : String` を `topology : List String` に置き換える。
    2. `structure Config`（`spec/Nayutar/Liveness.lean:134-152`）：`rackProbers : Nat` を `domainProbers : Nat` に置き換え、`failureDomainDepth : Nat` を追加する。
    3. `def failureDomain`（`domainProbers` の直前に追加）：
       ```lean
       /-- Failure-domain prefix derived from a node's topology path; depth 0 uses the full path. -/
       def failureDomain (depth : Nat) (path : List String) : List String :=
         if depth == 0 then path else path.take depth
       ```
    4. `def rackProbers`（`spec/Nayutar/Liveness.lean:294-304`）を `def domainProbers` に改名し、`p.2.rack == rec.rack` を `failureDomain cfg.failureDomainDepth p.2.topology == failureDomain cfg.failureDomainDepth rec.topology` に、`cfg.rackProbers` を `cfg.domainProbers` に改める。
    5. `def witnessProbers`（`spec/Nayutar/Liveness.lean:309-319`）の `p.2.rack != rec.rack` を `failureDomain cfg.failureDomainDepth p.2.topology != failureDomain cfg.failureDomainDepth rec.topology` に改める。
    6. `def probers`（`spec/Nayutar/Liveness.lean:322-325`）の `rackProbers cfg s node now` を `domainProbers cfg s node now` に改める。
  - **保護対象の定理主張（`spec/Nayutar/Statements/Liveness.lean:1-98`）・`spec/comparator.json`・証明（`spec/Nayutar/Proofs/Liveness.lean:1-650`）はいずれも 1 行も変更しない。** 9 定理（`notready_needs_quorum_and_failed_probes`・`suspected_tick_marks_rounds`・`evictable_needs_grace`・`notready_observation_restarts_grace`・`heartbeat_ends_round`・`ok_probe_ends_round`・`alive_vote_ends_round`・`round_evidence_is_sound`・`budget_grant_is_bounded`）およびその証明は `cfg : Config`・`s : State`・`rec : Record` を全称量化して扱い、`Record.rack`・`Config.rackProbers`・`rackProbers`・`witnessProbers` のいずれも参照していないため、上記モデル変更後もそのまま型検査および `lake comparator` を通過する。
  - `spec/Nayutar/Drt/Liveness.lean`（ユーザー所有ではない）は `parseConfig`（`domain_probers`・`failure_domain_depth`）と `parseOp` の `"observed"`（`topology` 文字列配列）を更新する。

### 4. 書き込み主体・不変性・状態遷移時の保持規則

- **書き込み主体と時期**：`topology` は `(*liveness.Registry).Register(ctx context.Context, node string, topology []string, wall int64) (Record, error)`（`core/liveness/registry.go:60-91`）による新規登録時のみ書き込む。
  - ストアへ `Txn` を送る前の検証順は、(1) `validateWall(wall)`（`ErrInvalidTime`）、(2) `nodeKey(node)`（`keyspace.ErrInvalid`）、(3) `encodeRecord` 内の `ValidateTopology(topology)`（`ErrInvalidTopology`）とし、不正入力時はストアのリビジョンを一切進めない。
  - `Register` は入力スライス `topology` を `slices.Clone` してから `Record.Topology` に格納して返す。
- **登録単位の不変性**：
  - `topology` は `/sys/nodes/<node>` の 1 回の登録の生存期間中、**不変** とする。`Registry` に `UpdateTopology` のようなインプレース更新 API は設けない。物理移設等でノードのトポロジを変える場合は、`Registry.Delete` で登録を消したうえで新しい `topology` で `Registry.Register` し直す。状態遷移（`SetReady`・`SetNotReady`）と退避許可（`GrantEviction`）は `Txn` の前に `/sys/nodes/<node>` を読んで `ModRev` 一致（不一致・不在は `Conflict`）を確認し、呼び出し側の `rec.Topology` が保存済み値と異なればストアへ書き込まず `ErrInvalidTopology` で拒否したうえで、保存済み記録を基に同一 `ModRev` で CAS 更新する。
  - `detector.Core.Observed` は再登録や再リスト後に新しい `Record` を観測したとき `c.known[node]` の `Topology` を上書き更新する（既存 `Rack` と同じ）。
- **状態遷移時の完全保持**：
  - `(*Registry).setState`（`core/liveness/registry.go:189-216`、`SetReady`・`SetNotReady` が呼ぶ）は新しい `Record` を組み立てる際、`Topology: slices.Clone(rec.Topology)` として `rec.Topology` を欠落・変更せずそのまま保持し、`encodeRecord` で再検証する。
  - `(*Registry).GrantEviction`（`core/liveness/registry.go:241-307`）も `nextRec := rec` に加え `nextRec.Topology = slices.Clone(rec.Topology)` とし、`Evictable: true` への更新時に `Topology` をそのまま保持する。
  - `DecodeRecord` は毎回新しい `[]string` を割り当てて返す。

### 5. 移行方針と旧 `rack` 記録の扱い

- 本番配備データは存在しないため、旧 `rack` 形式に対するデュアルリードや自動変換は実装しない。
- 旧形式の記録（例：`{"$lkal":"0.1","evictable":false,"rack":"r1","since":0,"state":{"$enum":"ready"}}`）および `rack` と `topology` の両方を含む混在記録をリーダーが読んだ場合、**fail-closed に `ErrCorruptRecord` で拒否する**。
  - `DecodeRecord` は `nodeSchema.Validate` が `L503`（未知欄 `"rack"`）および `L502`（必須欄 `"topology"` 欠落）を検出して失敗し、`/sys/nodes/<node>` のキー文脈を添えて `ErrCorruptRecord` を返す。
  - `Registry.Get` および厳格モードの `Registry.List` は `ErrCorruptRecord` を返し、`Aggregator.Run`（`core/liveness/aggregator.go:208-212, 273-277`）は当該記録を無視して `AggregatorConfig.OnError` に `ErrCorruptRecord` を通知する（[[0024]] 決定 13 の既存契約どおり）。
- リポジトリ内の全呼び出し元・試験・シミュレーションを新シグネチャへ一括更新する。
  - `config/*.lkal`（`config/dev.lkal` は etcd 3 メンバー宣言のみ）および `cmd/*`（`cmd/lk-node/main.go` 等）にはノード登録や `rack` の参照が無いため変更不要。
  - `core/work/bridge.go:23-36` の `NodeCandidate` と `NodeCandidateFromRecord` は `Name`・`State`・`Evictable` のみを射影しており `Rack` を読んでいないため、G0 最小配置コントローラおよび ESR モデル（`spec/Nayutar/Esr.lean`）との契約を保つ目的で変更しない。
  - `core/liveness/livesim/sim.go` は `NodeConfig.Rack` を `NodeConfig.Topology []string` に置き換え、`DefaultConfig` は 30 ノード・3 ドメインの多段パス（`[]string{"zone-0", fmt.Sprintf("rack-%d", i/10)}`）を用いる。既定 `FailureDomainDepth = 0` の下で 3 ドメイン（各 10 ノード）の同値分割は従来と同一であり、全既存シナリオと回帰シードの検証強度を維持する。
  - `core/sim/clustersim`（`sim.go`・`ctrl_harness.go`・各試験）、`core/controller`（`controller_test.go`・`controller_etcd_test.go`）、`core/k8sdiff/scenarios_k8sdiff_test.go` の `liveness.Register` 呼び出しおよび `nodeRecordsEqual` を `[]string` トポロジ（例：`[]string{"rack-0"}`・`[]string{"rack-1"}`、`slices.Equal` 比較）へ更新する。

### 6. オラクルと検証ゲート

実装完了の合否は次のオラクルで機械判定する。

1. **LKAL スキーマ検査**：
   - `lkal check core/liveness/node.schema.lkal`・`lkal fmt -l core/liveness/node.schema.lkal`・`lkal schema check core/liveness/node.schema.lkal`。
   - `core/liveness/record_test.go` で、`nodeSchema.ValidateValue` と `ValidateTopology` が境界値（深さ `0, 1, 16, 17`、セグメント長 `0, 1, 63, 64`、階層間重複ラベル、大文字・`.`・`/`・`_`・`$`・前後 `-`・非 ASCII）で成否完全一致することを確かめる。
2. **記録の往復・正準性・ファジング**：
   - `core/liveness/record_test.go`：深さ 1・多段・最大深さ 16 の往復、正準 LKAL-JSON ゴールデン値（`evictable`・`since`・`state`・`topology` 順）、拒否ケース（旧 `rack` のみ、`rack` と `topology` の混在、空配列、深さ 17、64 バイトセグメント、非正準キー順・空白）。
   - `core/liveness/fuzz_test.go`：`FuzzDecodeRecord` のシードを `topology` 形式および旧 `rack` 拒否ケースへ更新し、任意のバイト列に対し「復号成功ならば再符号化バイト列が完全一致、失敗ならば `ErrCorruptRecord`」を保つ。
3. **登録簿試験（インメモリおよび 3 メンバー etcd）**：
   - `go test -race -count=1 ./core/liveness/...` および `go test -tags etcd -count=1 ./core/liveness/... ./core/controller/...`。
   - `Register` -> `SetReady` -> `SetNotReady` -> `GrantEviction` -> `SetReady` の全遷移で `Topology` が一要素も欠けず保持されること、入力スライス改変が `Record` に波及しないこと、不正 `topology` がストアへ書き込まず `ErrInvalidTopology` を返すこと、旧 `rack` 記録を `Get`／`List` が `ErrCorruptRecord` で拒否することを確かめる。
4. **判定核オラクルと `livesim`（[[0024]] 決定 12 の強度を維持）**：
   - `go test -race -count=1 ./core/liveness/detector/...`：`detector_test.go` および `oracle_test.go` のランダム参照オラクルで `FailureDomainDepth ∈ {0, 1, 2, 3}`、同名下位ラベル別上位パス（`["z0","r0"]` vs `["z1","r0"]`）、異種深さ混在を検証する。
   - `go test -count=1 ./core/liveness/livesim/...`：[[0024]] 決定 12 の全既存シナリオを非 `-race` 既定 30 シード＋全 `regressionSeeds`＋同一シード 100 回 `TraceHash` 一致で通したうえで、(a) 3 段パス（`["zone-0", "rack-X", "nvlink-Y"]`）・`FailureDomainDepth = 2` で 1 ラック（配下の複数 NVLink ドメインごと）全停止が 45 秒以内に全ノード `NotReady` 確定し別ラック証人が動作するシナリオ、および (b) 深さ 2 と深さ 3 の異種深さ混在クラスタで誤検知が 0 件であるシナリオを追加する。
5. **横断回帰**：
   - `go test -race -count=1 ./core/sim/clustersim/... ./core/controller/... ./core/work/...` および `go test -c ./core/k8sdiff/...`（コンパイル検査）。
6. **Lean 4 ビルド・定理保護検査・`lake comparator`・`liveness` DRT（ユーザーの `spec/Nayutar/Liveness.lean` パッチ適用後）**：
   - `(cd spec && lake build)`
   - `go build -o "${TMPDIR:-/tmp}/check-protected-theorems" ./cmd/check-protected-theorems` 実行後に `"${TMPDIR:-/tmp}/check-protected-theorems"`
   - `(cd spec && lake comparator)`（9 定理の主張・証明変更なしで全保護定理が通過）
   - `go test -tags drt -count=1 ./core/drt -run TestLiveness`（PR 1,000 ケース・`main` 10,000 ケース、[[0017]]・[[0043]]）。ランダム生成に多段パス・異種深さ・`failure_domain_depth ∈ {0, 1, 2, 3}` を含め、`livenessHooks` に「`FailureDomainDepth` を無視する変異」「接頭辞ではなく末尾セグメントだけを比較する変異」を加えて DRT が不一致検出することを証明する。
   - `go test -tags "drt etcd" -count=1 ./core/drt/etcddrt`
7. **ユーザーパッチ適用／CI まで未検証にとどまる項目**：
   - ユーザーが `spec/Nayutar/Liveness.lean` パッチを適用する前は、`lake build`・`lake comparator`・`liveness` DRT は未検証（パッチ適用直後および CI の `lean.yml`・`drt.yml` で検証する）。
   - `etcd` バイナリが無いローカル環境では `-tags etcd` および `-tags "drt etcd"` は未検証（CI の `ci.yml`・`drt.yml` で 3 メンバー etcd を起動して検証する）。
   - `core/k8sdiff` の実 `kind`+`kwok` 実行は CI の `k8s-diff.yml` まで未検証（[[0048]]）。

### 7. [[0024]]（および関連する既承認 ADR）の部分改定範囲

[[0024]] は承認済み ADR であり既存行を編集しない。本 ADR は [[0024]] 全体を置き換えず、次の箇所のみを部分改定する。

- **[[0024]] 決定 7（第 1 箇条）**：`rack`（1〜63 バイトの RFC 1123 ラベル）を廃止し、本 ADR 決定 1・2 の `topology`（広域から狭域への RFC 1123 ラベル列、深さ 1〜16）へ置き換える。`state`・`since`・`evictable`、[[0009]] の封筒でないこと、`lkal` と埋め込み `node.schema.lkal` による読み書き・正準バイト列一致検査は維持する。
- **[[0024]] 決定 7（第 2 箇条）**：「ラックは登録のときに決まる」を「`topology` は登録のときに決まり、その登録の生存期間中は不変である」に改める。
- **[[0024]] 決定 4（第 2 箇条の中継者 2・3 項目）および [[0008]] 決定 3**：「同じラック」「別のラック」による中継者・証人の選出条件を、本 ADR 決定 3 の `failureDomain(topology, FailureDomainDepth)` の一致・不一致へ一般化する。
- **[[0024]] 決定 10**：`spec/Nayutar/Liveness.lean` と `nayutar-drt liveness` の `Record.rack`・`Config.rackProbers` を、本 ADR 決定 3 の `Record.topology`・`Config.domainProbers`・`Config.failureDomainDepth` へ更新する。
- **[[0027]] 決定 3**：埋め込み `core/liveness/node.schema.lkal` の欄定義のうち `rack` を本 ADR 決定 1 の `topology` に改める。

**[[0024]] の上記以外のすべての決定**（決定 1 の 3 層構成、決定 2 の整数 φ 判定、決定 3 の HRW、決定 4 の投票・締め切り・バックオフ・ラウンド番号・再起動ブートストラップ、決定 5 の自己疑い、決定 6 の `Ready` 遷移、決定 7 の `/sys/nodes/<node>` DNS サブドメインキーと 8 キー族・`watch`、決定 8 の退避猶予と `/sys/liveness/evictions` 予算、決定 9 の CAS `Txn` 限定、決定 11 の 9 安全定理と `spec/comparator.json`、決定 12 の `livesim` シナリオ強度、決定 13 の外殻・`synctest`・3 メンバー etcd 試験）はそのまま有効である。

## 根拠（調査結果・出典）

1. **LKAL v0.2 の型モデルとスキーマ表現力**：
   - LKAL の `.list` は同一スカラー型のみを要素に持ち、レコードのリストを持たない（`github.com/Kaikei-e/LKAL` v0.2.0：`docs/PRINCIPLE.md:38-41`、`json.go:355-378, 405-434`）。一方、文字列の `.list` には `min-items`・`max-items` と要素単位の `min-length`・`max-length`・`pattern` がネイティブに備わっており（`schema/meta.lkal:45-47, 80-83`）、`pattern` はコンパイル時に自動で `\A(?:...)\z` アンカーされる（`schema/schema.go:1154-1165`）。
   - `lkal.ToJSON` はレコード欄を挿入順に、リスト要素を配列順に決定論的に直列化する（`json.go:13-28, 60-74`）。したがって `topology` を `.list` of `.string` とすれば、順序情報がデータモデル自体に保持され、`core/liveness/record.go:126-171, 217-220` の正準バイト列一致検査と完全に噛み合う。
2. **木構造の接頭辞不変条件と単射性**：
   - 階層トポロジ木において、深さ `k` のドメインを一意に特定するのは第 `k` 要素単体ではなく根からの長さ `k` の接頭辞 `topology[:k]` である（例：`["zone-a", "rack-1"]` と `["zone-b", "rack-1"]` は別ラック）。リスト表現のスライス比較 `slices.Equal(a[:k], b[:k])` は、文字列結合パスに対する `strings.HasPrefix("zone-a/rack-10", "zone-a/rack-1")` のような区切り境界バグを構造上起こさない。
   - セグメント文法を [[0022]] のラベル文法（`core/store/keyspace/validate.go:23-45`）に揃えることで、`/`・`.`・`_`・大文字・空文字・非 ASCII が排除され、従来の `rack` 値（`core/liveness/record.go:82-98`）がそのまま深さ 1 の有効セグメントになる。
3. **死活監視モデルと保護定理の独立性**：
   - `core/liveness/detector/detector.go:353-395` と `spec/Nayutar/Liveness.lean:294-325` の精査により、死活判定核が `rack` を参照するのは `rackProbers`（一致判定）と `witnessProbers`（不一致判定）の 2 箇所だけである。
   - `spec/Nayutar/Statements/Liveness.lean:1-98` の全 9 定理および `spec/Nayutar/Proofs/Liveness.lean:1-650` の全 9 証明は、`Record.rack`・`Config.rackProbers`・`rackProbers`・`witnessProbers` を一切参照していない。`spec/Nayutar/Liveness.lean` 自体は `Statements/Liveness.lean:1` に import される推移的閉包としてユーザー所有保護の対象である（`core/theoremguard.go:27-39, 397-482`、`.claude/settings.json:33`、[[0042]]）。
4. **既存コードの呼び出し面**：
   - `core/liveness/registry.go:60-91, 189-216, 241-307` は `Register` で `Rack` を設定し、`setState`（198 行目）と `GrantEviction`（252 行目）で引き継ぐ。
   - `core/work/bridge.go:23-36` は `NodeCandidate` に `Name`・`State`・`Evictable` のみを射影しており、`Rack` を読まない。
   - `config/dev.lkal` および `cmd/lk-node/main.go` にはノード記録・`rack` 参照が無い。`rack`／`liveness.Register` を呼ぶ全箇所は `core/liveness`（`detector`・`livesim` 含む）、`core/drt/liveness_drt_test.go`、`spec/Nayutar/{Liveness,Drt/Liveness}.lean`、`core/sim/clustersim/{sim.go,ctrl_harness.go,controller_clustersim_test.go,ctrl_core_unit_test.go,contention_focused_test.go}`、`core/controller/{controller_test.go,controller_etcd_test.go}`、`core/k8sdiff/scenarios_k8sdiff_test.go` に閉じている。

## 検討した代替案

1. **`rack` 欄を残したまま並列に `topology` 欄を追加する案**：
   - 既存テストや死活判定コードの書き換えを避けられるが、トポロジの真実の源泉が 2 箇所に分裂し、`rack` と `topology` の不整合状態が発生しうる。また本プロジェクトの方針（現実装の都合で本来あるべきデータ形状を妥協しない）に反するため不採用。
2. **[[0028]] の順序付きレコード集合（`{ <level>: { order = 10, value = "..." } }`、`unique-by = ["order"]`）で表す案**：
   - 各階層にレベル名を付与できるが、(a) ノードごとに異なる `order` 順（あるノードは `zone < rack`、別ノードは `rack < zone`）を許してしまい木構造の整合性が壊れる、(b) 任意の整数 `order`（`10, 20` vs `1, 2`）が正準バイト列の正規化を曖昧にし、かつ JSON キー順が辞書順になって階層順と逆転する、(c) [[0028]] は複数アクタによる葉パス Patch（[[0013]]・[[0030]]）のための仕組みであり、単一登録簿が全値 CAS で書く非封筒システム記録 `/sys/nodes/<node>` には過剰な構造を持ち込む。以上より不採用。
3. **単一の `/` 区切りパス文字列（例：`"zone-a/rack-01/nvlink-0"`）で表す案**：
   - Go の `Record` が `==` で比較可能になり総文字数も 1 欄の `max-length` で縛れる。しかし (a) すべての消費者（スケジューラ・死活判定・JSON 読者）が毎回 `/` 分割と再解析を強いられ、生文字列への `HasPrefix` による境界誤判定（`"zone-a/rack-1"` が `"zone-a/rack-10"` に一致する等）を招く、(b) `node.schema.lkal` で要素単位の長さ上限 63 と深さ上限 16 を 1 本の巨大正規表現に押し込む必要があり、LKAL 検証エラーの要素位置診断（`element 2: ...`）を失う。構造化データとして `.list` を採る方が LKAL の原則に叶うため不採用。
4. **マップ `level -> value` とクラスタ共通の階層順定義キー（例：`/sys/topology/levels`）を組み合わせる案**：
   - レベル名をノード記録とスケジューラの双方で共有できるが、(a) `/sys/nodes/<node>` が単体で自己完結しなくなり、純粋関数 `DecodeRecord` や `Registry.Register` が外部キーに依存する、(b) 新キー族追加のため `core/store/keyspace` とユーザー所有の `spec/Nayutar/Keyspace.lean`・`keyspace` DRT の変更が連鎖する、(c) 稼働中に `/sys/topology/levels` が編集された際の既存ノード記録との不整合や、中間レベル欠落（疎なラベル集合化）による木構造の破綻を引き起こす。不採用。
5. **空のトポロジ（`topology = []`、`min-items = 0`）を許可する案**：
   - トポロジ未設定ノードを登録できるが、死活監視で `[] == []` を同一ドメインとみなすと物理的に無関係な未設定ノード同士が互いの証人になれず、逆に別ドメインとみなすと同値関係が崩れて `detector` と `Liveness.lean` に `null` 相当の特別分岐が増える。単一ラックでも `["rack-0"]` を渡せば済むため不採用。
6. **障害ドメイン導出を常に全パス固定にする案、常に深さ 1 固定にする案、または `spec/Nayutar/Liveness.lean` を変更せず `rack : String` に抽象障害ドメイン ID を詰める案**：
   - 常に全パス固定では、同一ラック内の複数 NVLink ドメイン（`["z0","r0","nv0"]` と `["z0","r0","nv1"]`）が別障害ドメイン扱いとなり、ラック全停止時に同ラック内の別 NVLink ノードを証人に選んで検知不能になりうる。常に深さ 1 固定では、単一ゾーン・複数ラック構成（`["zone-0","rack-0"]` 等）で全ノードが同一ドメインに潰れ証人が 0 台になる。
   - `spec/Nayutar/Liveness.lean` を無変更のまま残し、`core/liveness` 側で `strings.Join(failureDomain(...), "/")` を作って `detector.Record.Rack` に渡す案はユーザー所有パッチを 0 件にできる（数学的にも `detector` は障害ドメインの同値分割だけを見るため成立する）。しかし、`detector` と `Liveness.lean` に旧語彙 `Rack`・`RackProbers` と場当たり的な `/` 連結境界を残す妥協であり、しかも肝心の `failureDomainDepth` 接頭辞切り詰め規則が Lean モデルと `nayutar-drt liveness` の検証対象から外れる。`Liveness.lean` の変更は約 10 行にとどまり、9 つの保護定理と証明には一切影響しないため、`detector` と `Liveness.lean` の双方で `topology : List String` と `failureDomainDepth : Nat` を直接モデル化する案を採る。
7. **`Registry.UpdateTopology` によるインプレース更新、または旧 `rack` 記録の互換読み込みを許す案**：
   - 稼働中のトポロジ書き換えは再登録（`Delete` + `Register`）で表現でき、インプレース更新を足すと `/sys/nodes/<node>` に死活遷移以外の書き込み競合経路が増える。また本番データが存在しない段階で旧 `rack` の互換読み込みを残すと fail-closed 性と正準エンコーディングの一意性が損なわれるため、いずれも不採用。

## 影響とトレードオフ

- **得るもの**：
  - `/sys/nodes/<node>` が単一の真実の源泉として任意の深さ（1〜16）かつ異種深さ対応の階層トポロジ木パスを保持し、[[0078]] の G1 スケジューラ（pack／spread）と死活監視の双方が同じデータモデルを共有できる。
  - `node.schema.lkal`（LKAL v0.3）と Go の `ValidateTopology` が 100% 同一の受理集合を持ち、正準バイト列一致検査とファジングの単純さが保たれる。
  - `FailureDomainDepth` により、1 段・2 段構成は既定値 `0` でそのまま動き、ラック配下にスイッチ／NVLink 階層を持つ GPU クラスタでもラック粒度の障害ドメインと別ラック証人を安全に維持できる。その接頭辞導出規則は Lean モデルと `liveness` DRT で機械照合される。
  - `spec/Nayutar/Statements/Liveness.lean` の 9 保護定理・`spec/comparator.json`・`spec/Nayutar/Proofs/Liveness.lean` を一切変えずに移行できる。
- **失うもの・書き換えコスト**：
  - `liveness.Record` と `detector.Record` がスライス `Topology []string` を持つため、Go の `==` による構造体直接比較ができなくなり、`slices.Equal` を用いる必要がある（`Record` 境界での `slices.Clone` コストも微小ながら増える）。
  - `core/liveness`（`detector`・`livesim` 含む）、`core/drt/liveness_drt_test.go`、`spec/Nayutar/Drt/Liveness.lean`、`core/sim/clustersim`、`core/controller`、`core/k8sdiff` の各試験・呼び出し元を新シグネチャへ一括更新する必要がある。
  - ユーザー所有ファイル `spec/Nayutar/Liveness.lean` に 1 件のパッチ適用（ユーザーレビュー＋適用）が必要となる。
- **引き受けるリスク**：
  - 深さ 3 以上（ラック配下に NVLink 等を持つ）構成で運用者が `FailureDomainDepth` を既定 `0` のままにした場合、障害ドメインが最狭域（NVLink 等）になる。運用設定・スケジューラ統合 ADR でクラスタ標準の `FailureDomainDepth` 設定を明示する。
  - ノード記録自体にレベル名を持たないため、深さ `k` の意味（例：`0 = zone, 1 = rack, 2 = nvlink`）をクラスタ全体で揃える規律が必要になる。これは将来の G1 スケジューラ設定 ADR で深さ別名表と整合性検査として補う。
- **今後の検証ゲート**：決定 6 に挙げた全コマンド（`lkal schema check`、Go 単体・ファズ・`livesim`・`clustersim`・`etcd` 登録簿試験、ユーザーパッチ適用後の `lake build`・`check-protected-theorems`・`lake comparator`・`liveness` DRT）。

## 関連ADR

- [[0008]]：ノード死活監視の基本設計（決定 3 の「同一ラック」を本 ADR で同一障害ドメインへ一般化）。
- [[0022]]：キー空間セグメント文法（本 ADR 決定 2 が参照する RFC 1123 ラベル文法、および変更しない `/sys/nodes/<node>` キー族）。
- [[0024]]：ノード死活監視の実現方式（本 ADR 決定 7 で決定 4・7・10 を部分改定、他の全決定と 9 定理は維持）。
- [[0027]]：LKAL v0.2 スキーマの内部記録適用（本 ADR 決定 1 で `core/liveness/node.schema.lkal` を `0.2` へ改定）。
- [[0028]]：順序付きレコード集合（本 ADR の代替案として検討し不採用）。
- [[0042]]：`Statements` の推移的 import 閉包による製品 Lean モデル保護（`spec/Nayutar/Liveness.lean` がユーザー所有である根拠）。
- [[0043]]：CI 検証強度不変条件（`livesim` 30 シードおよび DRT 1,000／10,000 ケースの維持）。
- [[0048]]：`core/k8sdiff` の実クラスタ未検証位置づけ。
- [[0078]]：G1 フルスケジューラの 4 第一級プリミティブ（決定 2 の階層トポロジを本 ADR で具体化）。
- [[0092]]：デバイス／リンク健全性と新規配置除外（cordon）を別キー族に置く後続 ADR（本 ADR の範囲外）。
