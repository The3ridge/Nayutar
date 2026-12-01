---
title: G0 向けの最小ワークロード種別 workload とノード配置単位 unit の LKAL v0.2 スキーマを定める
status: accepted
date: 2026-11-28
depends-on: ["0001", "0002", "0003", "0006", "0008", "0009", "0010", "0011", "0013", "0014", "0018", "0022", "0024", "0025", "0026", "0027", "0028", "0030", "0031"]
---

# 0037: G0 向けの最小ワークロード種別 workload とノード配置単位 unit の LKAL v0.2 スキーマを定める

## コンテキスト

[[0003]] 決定 3・6 と [[0018]] 決定 6 は、Lean 4 上の抽象状態機械で Eventually Stable Reconciliation（ESR）を証明し、Kubernetes v1.37 との外部差分オラクル（[[0018]] 決定 1）とコントローラ設計（[[0038]]・[[0039]]）を検証することを求めている。これまでにストア・テナント・watch キャッシュ・ノード死活監視（[[0008]]・[[0024]]）・リソース封筒（[[0009]]・[[0025]]）・書き込み時参照検査（[[0010]]・[[0026]]）・LKAL v0.2 スキーマ（[[0027]]）・順序付きレコード集合（[[0011]]・[[0028]]）・葉パス所有権 CAS（[[0013]]・[[0030]]）・containerd 直接駆動とノード実行基盤（[[0014]]・[[0031]]）は揃ったが、これらを貫通して 2 層のコントローラが実際に調整する対象となるワークロード系リソース種別（`KindSchema`）が未定義のままである。

G0 の ESR 証明・多コントローラ合成（[[0038]]・[[0039]]）・Kubernetes とのパス写像変換および差分試験（[[0040]]・[[0041]]）を成立させるには、次の内部不変条件をすべて満たす最小の 2 層リソース種別を固定する必要がある。

- **封筒と命名規約との整合（[[0025]]・[[0027]]・[[0033]]）**：`meta/kind` は小文字の RFC 1123 ラベルのみを許し、`meta/group` は既定 `core` を不在で表すか、ドット区切り小文字ドメイン名（`net.nayutar` の先例）を用いる。トップレベルは `meta`・`spec`・`status` に限る。
- **葉パス所有権と多コントローラ非干渉（[[0013]]・[[0030]]）**：同一オブジェクトを 2 つのコントローラが協調更新しても `K201`（所有権競合）を起こさず、かつ [[0030]] が禁じる入れ子空レコード `K102` を踏まないよう、各コントローラが所有する `spec` の部分木をスキーマ水準で互いに素に分離する必要がある。
- **書き込み時 `Ref` 検査との整合（[[0010]]・[[0026]]）**：`Ref` は `spec` 内にのみ置け、テナント内相対名（`&<修飾つき kind>/<name>`）に限定され、異なる参照先は 32 個以下でなければならない。親子関係および構成参照をこの規則の上に載せる必要がある。
- **既存ノード実行基盤・死活監視との整合（[[0024]]・[[0031]]）**：単一コンテナ実行仕様（`core/node/node.schema.lkal` の `def "unit"`）とノード死活記録（`/sys/nodes/<node>`、`core/liveness/node.schema.lkal` の `state`・`evictable`）に余計な変換層を挟まず接続できなければならない。
- **フルスケジューラの先行固定を避ける（[[0002]] 決定 4）**：[[0002]] はスケジューラのモデル検査ツール（TLA+ または Quint）を実装着手前に別 ADR で決めると定めている。G0 で資源量ビンパッキングやアフィニティを含むフルスケジューラを定義してはならない。

本 ADR は G0 で用いる最小の 2 層リソース種別 `workload` と `unit` のグループ・kind・LKAL v0.2 スキーマ・所有権境界・既存サブシステムとの対応を定める。コントローラ SDK の契約は [[0038]]、Lean 4 の ESR 証明は [[0039]]、Kubernetes KRM との変換モデルは [[0040]]、外部差分オラクルは [[0041]] でそれぞれ独立に定める。

## 決定

1. **グループ `work.nayutar` の下に小文字の 2 種別 `workload` と `unit` を定義し、あわせて `core` グループに最小の参照先種別 `secret` と `configmap` を定義する。**
   - 修飾つき kind は `workload.work.nayutar`・`unit.work.nayutar`（`core/netpol/kind.schema.lkal` の `net.nayutar/networkpolicy`［[[0033]]］と同一のドメイン接尾辞規約）、および `core` グループ（`meta/group` 不在、[[0025]]）の `secret`・`configmap` とする。
   - 埋め込み LKAL v0.2 スキーマ（[[0027]]）として `core/work/workload.schema.lkal`（id `nayutar:work.nayutar/workload/0.1`）・`core/work/unit.schema.lkal`（id `nayutar:work.nayutar/unit/0.1`）・`core/work/secret.schema.lkal`（id `nayutar:core/secret/0.1`、`spec/data` に文字列マップ）・`core/work/configmap.schema.lkal`（id `nayutar:core/configmap/0.1`、`spec/data` に文字列マップ）を置き、いずれも `core/resource.CompileKindSchema`（[[0027]]・[[0028]]）の検査・`spec` 既定値補完・`.ref` 参照規則導出を通す。
   - すべての実体はテナント最上位キー空間（[[0006]]・[[0022]]）の `/t/<tenant>/o/work.nayutar/workload/<name>`・`/t/<tenant>/o/work.nayutar/unit/<name>`・`/t/<tenant>/o/core/secret/<name>`・`/t/<tenant>/o/core/configmap/<name>` に格納し、namespace は一切持ち込まない（[[0001]]）。

2. **`work.nayutar/workload` のスキーマを、目標レプリカ数・単一コンテナテンプレート・任意構成参照と観測集計に固定する。**
   - `spec`（閉じたレコード、`EntranceSpec` かつ葉パス所有権対象）：
     - `replicas`（`.int`、`required = true`、`min = 0`、`max = 1000`）：維持すべき `unit` の目標個数。
     - `template`（`required = true`、`def "container-template"`）：`core/node/node.schema.lkal` の `def "unit"` から `id`・`tenant` を除いた単一コンテナ実行仕様（`image` 必須、`command`、`args`、`env`［キー＝環境変数名・値＝`.string` の通常 `.map`］、`mounts`［`unique-by = ["destination"]`］、`workingDir`、`restart`［既定 `.onFailure`］、`stopGraceMs`、`backoffBaseMs`、`backoffMaxMs`、`backoffResetMs`）。値域・正規表現・既定値は `node.schema.lkal` と一致させる。
     - `refs`（任意の `.map`、キーは `[A-Za-z0-9._-]+`、各値は `type = .ref, targets = [&secret, &configmap]` の単一セグメント `lkal.Ref` リテラル指定。合計の異なる参照先数は [[0026]] の 32 上限に従う）：テナント内参照の書き込み時検査・逆参照索引・[[0038]] の読み取り境界・[[0040]] の `secretKeyRef`/`configMapKeyRef` 写像を G0 ワークロードから行使するための入口とする。
   - `status`（閉じたレコード、`EntranceStatus`、封筒の `observedGeneration` と `condition` を [[0027]] により自動補完）：
     - `desiredUnits`（`.int`、`min = 0`）、`currentUnits`（`.int`、`min = 0`）、`readyUnits`（`.int`、`min = 0`）。
     - 封筒の `condition` には `Ready` および `Progressing`（必要に応じて `Degraded`）を用いる。

3. **`work.nayutar/unit` の `spec` を、親所有部分木と配置所有部分木の 2 つに構造分離する。**
   - `spec`（閉じたレコード、`EntranceSpec` かつ葉パス所有権対象）：
     - `owner`（`.ref`、任意、`targets = [&workload.work.nayutar]` の単一セグメント `lkal.Ref` リテラル指定）：親 `workload` へのテナント内参照。`workload` コントローラが生成する `unit` では必ず設定し、書き込み時の存在確認・Cedar `Reference` 認可・逆参照索引（[[0026]]）を強制する。単独起動の `unit` では省略を許す。
     - `template`（`required = true`、`def "container-template"`）：`workload` と同一の単一コンテナ実行仕様。`workload` コントローラ（または単独作成者）が `spec/owner`・`spec/template/**`・`spec/refs/**` の葉パス所有権（`Origin = .created`）を持つ。
     - `refs`（任意の `.map`、`workload/spec/refs` と同じく `type = .ref, targets = [&secret, &configmap]`）：単独 `unit` および `workload` 生成 `unit` が参照する `secret`/`configmap` を保持し、[[0040]] における `Pod` の `secretKeyRef`/`configMapKeyRef` 写像先とする（`spec/owner` と合わせて異なる参照先合計は 32 以下）。
     - `placement`（任意の閉じたレコード、`def "placement"`）：配置コントローラ `unit-placement` が専有して葉パス所有権を持つ部分木。欄は `node`（`.string`、`required = true`、小文字 RFC 1123 ラベル `[a-z0-9]([a-z0-9-]*[a-z0-9])?`、`min-length = 1`、`max-length = 63`、`/sys/nodes/<node>` の `<node>` 文法と一致）および `epoch`（`.int`、`required = true`、`min = 1`、再配置の世代識別子）とする。
     - [[0030]] 決定 1 の入れ子空レコード禁止（`K102`）に従い、未配置状態は `spec/placement = {}` ではなく **`spec/placement` 欄の不在**で表す。配置時には `unit-placement` が `spec/placement/node` と `spec/placement/epoch` を `Apply` で作成し（`Origin = .created`）、退避・配置解除時には `Prune` で両葉を削除して [[0030]] 決定 4 のボトムアップ除去により `spec/placement` 自体を消す。
   - `status`（閉じたレコード、`EntranceStatus`、`/own/` 対象外、封筒の `observedGeneration` と `condition` を自動補完）：
     - `phase`（`.enum`、`values = [.pending, .running, .succeeded, .failed, .stopped]`、`core/node/lifecycle` の `lifecycle.State`［`init`/`starting`/`running`/`backoff`/`rolling_back`/`stopping`/`stopped` および `Failed`/`HasExited`/`LastExitCode`］からの決定論的射影）。
     - `assignedNode`（`.string`、実際にノード側で観測・実行中のノード名。未起動時は不在）。
     - `restartCount`（`.int`、`min = 0`）、`lastExitCode`（`.int`）。
     - 封筒の `condition` には `Scheduled`・`Ready`・`Evicted` を用いる。

4. **`core/node`（[[0031]]）および `core/liveness`（[[0024]]）との純粋写像境界を固定する。**
   - `unit` オブジェクトから `core/node` の実行設定（`node.schema.lkal` の `def "unit"`）への変換は、純粋関数 `ToNodeUnit(tenant, name, spec)` として実装する。`id` は `name`、`tenant` はオブジェクトのキー空間 `/t/<tenant>/...` から導出し、`spec` 内に `tenant` を重複保持させない（越境偽装の排除）。
   - ノードの稼働状態と退避可否は `/sys/nodes/<node>`（`core/liveness/node.schema.lkal`：`state` ∈ `{.pending, .ready, .notready}`、`evictable` ∈ `Bool`）のみを正とする。`unit-placement` は `state == .ready && evictable == false` のノードだけを新規配置候補とし、配置先ノードが `evictable == true`（[[0024]] のレート制限付き退避許可が発行済み）または登録不在となった `unit` に対してのみ配置解除・再配置を行う。

5. **G0 の配置規則は最小の決定論的配置に限定し、フルスケジューラは G1 へ明示的に送る。**
   - G0 の `unit-placement` が行う配置決定は、稼働候補ノード集合から `unit` 名と候補ノード一覧のみを入力とする純粋決定論的選択（候補ノード名の辞書順最小または決定論的ハッシュ順）に限定する。
   - 資源量（CPU・メモリ）のビンパッキング、ノードアフィニティ、トポロジ分散、プリエンプション、および [[0002]] 決定 4 が定める TLA+ / Quint モデル検査ツールの選定とスケジューラ仕様は本 ADR の範囲外とし、G1 のスケジューラ ADR で扱う。

## 根拠（調査結果・出典）

- **内部不変条件（既存スキーマと封筒規約の一致）**：
  - `core/resource/envelope/envelope.schema.lkal`（[[0025]]・[[0027]]）は `meta/group` にドットを含む小文字ドメイン名（例：`net.nayutar`、`core/netpol/kind.schema.lkal`）と小文字 `meta/kind` を要求し、`status` には `observedGeneration`（`min = 1`）と `condition`（キー `[A-Z][A-Za-z0-9]*`、値 `state`/`reason`/`since`）を自動補完する。`work.nayutar/workload` と `work.nayutar/unit` はこの規約に完全適合する。
  - `core/node/node.schema.lkal`（[[0031]]）の `def "unit"` は既に単一コンテナ実行に必要な全パラメータ（`image`・`command`・`args`・`env`・`mounts`・`workingDir`・`restart`・`stopGraceMs`・`backoff*`）を定義している。`workload`/`unit` の `def "container-template"` をこれと揃えることで、`core/node` および `core/sim/clustersim`（[[0032]]）へ変換漏れなく接続できる。
  - `core/liveness/node.schema.lkal`（[[0024]]）は `/sys/nodes/<node>` に `state`・`rack`・`since`・`evictable` を持ち、退避許可の発行までを実装済みだが、退避許可を読んで再配置する受け手がまだ無い（`core/liveness/AGENTS.md`）。`unit-placement` が `evictable == true` を契機に `spec/placement` を操作することで、死活監視から実行単位再配置までの閉ループが初めて閉じる。
- **内部不変条件（葉パス所有権 [[0030]] と `Ref` 上限 [[0026]]）**：
  - [[0030]] 決定 2 は同一パス・先祖・子孫で他 Actor の所有葉と重なる宣言を `K201` で fail-closed 拒否する。`unit` の `spec/template/**` と `spec/placement/**` を別個の兄弟部分木に分けることで、`workload` コントローラと `unit-placement` コントローラが同一 `unit` の `spec` を同時管理しても葉パス所有権の衝突が構造的に起きない。
  - [[0030]] 決定 1 は入れ子空レコードを `K102` で拒否し、決定 4 は `Prune` 時に空になった中間レコードをボトムアップ除去する。未配置を `spec/placement` の不在で表す設計は、作成・配置・退避（`Prune`）の全遷移で `K102` に抵触しない。
  - [[0026]] 決定 9 は 1 オブジェクトあたりの異なる参照先を 32 以下に制限する。`unit` の `spec/owner` は参照先 1 個であり、親 `workload` 側の任意 `refs` と合わせても単一 `Txn` の上限（etcd `DefaultMaxTxnOps = 128`）に十分収まる。
- **内部不変条件（[[0002]] 決定 4 と [[0018]] G0 範囲の分離）**：
  - [[0018]] の G0 合格条件が求めるのは、ESR の抽象状態機械証明（[[0039]]）と Kubernetes v1.37 との差分ハーネス（[[0041]]）の確立であり、フルスケジューラではない。2 層構造（`workload` → `unit` → ノード配置/死活）は、Welder（SOSP '26、https://cathy-cai.page/pubs/welder26.pdf 、DOI `10.1145/3830418.3843868`）が合成検証の対象とした多層ワークロード制御階層（Deployment → ReplicaSet → Pod 等）のうち、非交な書き込みスコープ・非巡回な活性依存・共有オブジェクト上の `spec`/`status` 同時更新競合の 3 要素すべてを最小構成で再現する（クリーンルーム設計であり Welder のコードは参照しない）。

## 検討した代替案

- **Kubernetes と同名の `Deployment`・`ReplicaSet`・`Pod` の 3 層種別を G0 から定義する**：Kubernetes 差分オラクル（[[0041]]）との名前対応が直感的になる。しかし [[0001]] は Certified Kubernetes を目指さず CRI / `PodSandbox` も持たない（[[0014]]・[[0031]] は単一コンテナ実行単位 `unit` を採用済み）。3 層にすると G0 のスキーマ・変換・ESR 状態空間が不必要に肥大化するため採らず、2 層（`workload`・`unit`）とし、Kubernetes の `ReplicaSet`/`Pod` 等との対応は [[0040]] のパス写像モデルで吸収する。
- **グループを `core`（`meta/group` 不在）にする**：修飾つき kind が `workload`・`unit` と短くなる。しかし既存の製品リソース種別 `net.nayutar/networkpolicy`（[[0033]]）が機能領域ごとの `*.nayutar` グループを採用しており、`core` を予約語的に肥大化させるより `work.nayutar` へ整理する方が将来の拡張・Export 分離と整合するため採らない。
- **配置先ノードを `unit` の `spec/template` と同じ階層（`spec/nodeName`）にフラットに置く**：階層が 1 段浅い。しかし `spec/placement/**` として部分木を分離しておくと、`ownership.Scope` の部分木規則 1 本で配置コントローラの権限範囲（将来の `epoch` や配置制約欄の追加を含む）を明確に閉じ込められるため採らない。
- **G0 で単一コントローラ（`workload` が直接ノード配置まで担う 1 層設計）にする**：スキーマが 1 つ減り単純になる。しかし [[0003]] 決定 6 が取り込む Welder の多コントローラ rely-guarantee（異なるコントローラ間の非干渉と合成 CORE）を G0 の ESR 証明（[[0039]]）と SDK 契約（[[0038]]）で実証できなくなるため採らない。
- **G0 の `unit-placement` に資源量スケジューリングと TLA+/Quint 選定まで含める**：G1 の作業を前倒しできる。しかし [[0002]] 決定 4 のツール選定 ADR と G0 の仕様・ハーネス確立が結合して検証ゲート単位の進行（[[0001]] 決定 7）を崩すため採らない。

## 影響とトレードオフ

- **得るもの**：
  - 既存の封筒・参照検査・LKAL v0.2 スキーマ・葉パス所有権・`core/node`・`core/liveness` をすべて貫通する最小の 2 層ワークロード種別が定まり、[[0038]]（コントローラ SDK）・[[0039]]（ESR/CORE 証明）・[[0040]]（KRM パス写像）・[[0041]]（Kubernetes 差分オラクル）の共通土台が揃う。
  - `unit` の `spec/template` と `spec/placement` の部分木分離により、`K201` 所有権衝突なしに 2 コントローラが同一 `unit` を安全に協調制御できる。
- **失うもの**：
  - 1 `unit` に複数コンテナを同居させる（サイドカー等）構造と、ローリングアップデート用のリビジョン履歴管理（`Deployment` 相当の 3 層目）、および資源量に基づくスケジューリングは G0 では表現できない（いずれも G1 以降の拡張とする）。
  - `unit` ごとに `spec/owner` の逆参照索引が 1 キー増える。
- **引き受けるリスク**：
  - `workload` の `replicas` 上限（`1000`）や `unit` の `spec/placement` フィールド構成は、G1 でフルスケジューラや複数コンテナ実行を導入する際に拡張が必要になりうる。閉じたレコードを採用しているため、将来の欄追加はスキーマ版更新または後続 ADR で明示管理する。
  - 単独起動の `unit` で `spec/owner` を省略した場合、逆参照索引は作られない。削除・寿命管理は作成者または上位コントローラの責務となる。
- **今後の検証ゲート**：
  - 後続の実装で `core/work/workload.schema.lkal` と `core/work/unit.schema.lkal` に対する `lkal schema check`・`CompileKindSchema` 検証・`Objects` 結合試験（`Apply`/`Prune`/`UpdateStatus`/逆参照索引/`K201` 非衝突確認）・`ToNodeUnit` 変換試験を通過させる。
  - [[0038]] の SDK・[[0039]] の ESR/CORE 証明・[[0040]] の KRM 変換 DRT・[[0041]] の Kubernetes v1.37 差分シナリオの対象種別として G0 合格判定（[[0018]]）に組み込む。

## 関連ADR

- [[0001]]：LKAL 宣言・kisage 葉パス所有権・非 Certified Kubernetes・検証ゲート単位の前提を定める。
- [[0002]]：Go 中核・Lean 4 仕様および決定 4（スケジューラのモデル検査ツール選定を実装前に別 ADR で行う）を定める。
- [[0006]]・[[0022]]：テナント最上位キー空間と修飾つき kind・名前の文法を定める。
- [[0008]]・[[0024]]：`/sys/nodes/<node>` の死活状態とレート制限付き `evictable` 退避許可を定める。
- [[0009]]・[[0025]]：封筒の 3 レコード構造・小文字 kind・`EntranceSpec`/`EntranceStatus`・`observedGeneration`/`condition` を定める。
- [[0010]]・[[0026]]：書き込み時の `Ref` 検査・32 参照先上限・逆参照索引を定める。
- [[0011]]・[[0028]]：順序付きレコード集合と双方向スキーマ検査を定める。
- [[0013]]・[[0030]]：葉パス所有権・`K102`/`K201` 規則・`Prune` の空親レコード除去を定める。
- [[0014]]・[[0031]]：`core/node` の `node.schema.lkal` と単一コンテナ実行基盤を定める。
- [[0027]]：LKAL v0.2 スキーマによる `KindSchema` 検査・既定値補完・参照規則導出を定める。
- [[0038]]：本 ADR の `workload`・`unit` を駆動するコントローラ SDK の rely-guarantee スコープと CAS 限定 RoC 契約を定める。
- [[0039]]：本 ADR の 2 層種別を対象とする Lean 4 の ESR と合成 CORE 証明を定める。
- [[0040]]：本 ADR の `workload`・`unit`（および既存 `networkpolicy` 等）と Kubernetes v1.37 KRM のパス写像モデルと DRT を定める。
- [[0041]]：本 ADR の種別を含む Kubernetes v1.37 差分オラクルの契約を定める。
