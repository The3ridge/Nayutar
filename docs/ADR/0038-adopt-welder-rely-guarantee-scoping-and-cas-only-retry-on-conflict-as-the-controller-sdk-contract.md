---
title: Welder の要求中心 rely-guarantee と CAS 競合限定の再試行抽象をコントローラ SDK 契約として定める
status: superseded
date: 2026-11-28
depends-on: ["0003", "0004", "0007", "0010", "0013", "0015", "0017", "0023", "0026", "0029", "0030", "0032", "0037"]
---

# 0038: Welder の要求中心 rely-guarantee と CAS 競合限定の再試行抽象をコントローラ SDK 契約として定める

## コンテキスト

[[0003]] 決定 6 は、多コントローラの合成活性検証フレームワークである Welder のコードや Verus ツールチェーンは取り込まず（[[0002]] 決定 6）、設計原則の 2 点だけを取り込むと定めた。すなわち、(a)「コントローラは自身のスコープ内にしかリクエストを出さない」という要求中心の rely-guarantee と、(b) バージョン競合を避けるトランザクション抽象である。[[0017]] 決定 7 は、これら 2 原則をコントローラ SDK の ADR で具体化すると送っていた。

[[0037]] で G0 の 2 層リソース種別（`work.nayutar/workload` と `work.nayutar/unit`）が定まった今、複数コントローラが Nayutar の既存ストア・watch・所有権・ワイヤ層の上で安全かつ活性を損なわず協調するために、次の 4 つの具体的な技術課題を SDK 契約として解決する必要がある。

- **共有 `o/` キー上の `spec`/`status` 同時更新競合**：[[0030]] 決定 1・5 のとおり、`EntranceSpec`（`meta/labels/*`・`spec/**`）と `EntranceStatus`（`status/**`）は同一キー `/t/<tenant>/o/<group>/<kind>/<name>` を共有し、すべての書き込みが `o/` の `mod_revision` を比較する単一 CAS `Txn`（[[0004]]）を実行する。さらに `Objects`（`core/resource/objects.go`）は競合時に自動再試行を行わない。また [[0026]] 決定 9 により新規 `Ref` 追加時は最大 32 個の参照先 `mod_revision` も同一 `Txn` で比較する。そのため、親コントローラによる `unit` の `spec/template` 更新、配置コントローラによる `spec/placement` 更新、および状態報告による `status` 更新は、論理的に非交な欄を触っていても `o/` の版競合（`envelope.ErrConflict`）を必然的に起こす。
- **`409 Conflict` の意味的混同リスク**：現行の `core/wire/errors.go` と `core/wire/error.schema.lkal` では、一過性の CAS 版競合（`envelope.ErrConflict`、`Path: "meta/revision"`）も、kisage の意味的衝突（`K201` 所有権競合・`K202` 構造衝突・`K203` 外部ドリフト・`K204` 移行要求・`K206` 未所有値不一致）も、重複作成（`resource.ErrExists`）も、削除中テナント（`tenant.ErrTerminating`）もすべて HTTP `409 Conflict`（`KindConflict`）に写像される。トランザクション抽象が `409` を一律に再試行すると、[[0013]]・[[0030]] の `force` なし fail-closed 原則に反し、解消しない `K201` や `K203` で無限ライブロックを起こす。
- **コントローラ読み書き範囲の境界強制と将来の `Binding` 拡張**：[[0010]] 決定 7 は「コントローラが読み取れるオブジェクトは、自身が権限を持つオブジェクトから `Ref` で参照されているものに限る」と定めている（クロス・テナントの Export/`Binding` と `identityHash` は [[0026]] が後続 ADR に残している）。G0 段階でテナント内の要求スコープ強制を確立しつつ、G1 以降の Export/`Binding` が契約を壊さず差し込める形にする必要がある。
- **DRT と決定論的シミュレーションへの接続（[[0003]]・[[0015]]・[[0032]]）**：Go のコントローラ実装自体は形式証明しないため、純粋な調整論理を [[0039]] の Lean 4 モデルと `nayutar-drt` で照合し、非同期の watch・再試行・障害注入は `core/sim/clustersim`（[[0032]]）で単一シード再現できる層分離が要る。

本 ADR は、Nayutar のコントローラ SDK 契約（純粋核と外殻の分離、要求中心 rely-guarantee の強制、CAS 競合限定の Retry-on-Conflict トランザクション抽象）を定める。Lean 4 上の ESR・CORE 証明の形式化は [[0039]]、Export/`Binding` の永続化と越境解決は後続の G1/G2 ADR の範囲とする。

## 決定

1. **コントローラを「純粋な調整核」と「SDK 実行外殻（`core/controller`）」の 2 層に分離する。**
   - **純粋な調整核（`Reconciler` 核）**：ゴルーチン・時計・網・ディスク・乱数・ストア参照を一切持たない決定論的関数として、現在の観測スナップショット（対象オブジェクト・参照先・必要なら `/sys/nodes/*` の読み取り専用ビュー）から発行すべき宣言的要求列（`Apply`・`Prune`・`UpdateStatus`・`PatchStatus`・`Delete` の抽象操作）を計算する。この核を [[0039]] の Lean 4 実行可能モデルと `nayutar-drt` で 1 対 1 照合する。
   - **SDK 実行外殻（`core/controller`）**：`watchcache`（[[0023]]）または `core/wire` クライアントからの一覧・watch（`410 Gone` 時の自動再リストを含む）、重複排除付き作業キュー、`InScope` 検査、CAS 限定の Retry-on-Conflict（RoC）実行、および `core/sim`（[[0032]]）の `Clock`・`Rand` 注入を担う。`core/boundaries_test.go` の AST 境界検査に従い、実時間や実ソケットへ直接触れない。

2. **Welder 原則 1：宣言的スコープ述語 `InScope(controller, req)` により、コントローラ要求をクライアント境界とサーバ境界の双方で fail-closed 強制する。**
   - 各コントローラは起動時に不変の `ControllerScope` 記述子を宣言する。記述子は次の 4 要素を持つ。
     1. **テナント境界**：対象とするテナント集合（既定は単一テナントビュー。テナント外キーの要求は構造的に不可）。システム領域 `/sys/` へのアクセスは、明示宣言された読み取り専用種別（例：`unit-placement` に対する `/sys/nodes/*`）のみを許し、書き込みは禁止する。
     2. **書き込み許可集合（種別×入口）**：操作ごとの `(group, kind, entrance, verb)` の許可表（`EntranceSpec` の `Apply`/`Prune`/`Delete` と、`EntranceStatus` の `UpdateStatus`/`PatchStatus` を明確に分離する）。
     3. **葉パス所有権スコープ**：`EntranceSpec` に書き込む種別ごとに `ownership.Scope`（[[0030]] 決定 2 のパス規則と権限ビット `{Set, Delete, Own}`。コントローラは既定で `Resolve` を持たない）を固定し、API サーバ側の `Config.ScopeResolver`（[[0030]] 決定 5）と同一規則を共有する。
     4. **テナント内読み取り境界（[[0010]] 決定 7 の G0 適用）**：コントローラがテナント内で読み取れるオブジェクトは、(i) 自身の主担当 `(group, kind)` に属するオブジェクト、または (ii) 主担当オブジェクトの `spec` 内に LKAL `Ref` として記述され、逆参照索引 `/t/<tenant>/ref/...` および参照元オブジェクト本体の `spec` の双方で確認できる参照先オブジェクトに限る（[[0026]] 決定 8 の「索引を権限判断に使うときは参照元文書で確かめ直す」規則を守る）。
   - SDK の要求ディスパッチャは、すべての読み取り・watch・書き込み要求をストアやワイヤ層へ送る前に `InScope(scope, req)` で検査し、範囲外要求を `ErrOutOfScope` で即座に拒否する。テスト・`clustersim` では範囲外要求の試行を即座に不変条件違反として失敗させる。
   - `InScope` は将来の Export/`Binding`（`/t/<tenant>/bind/<identityHash>`）による認可判定を差し込める拡張点（`BindingChecker`、G0 ではテナント内固定の既定実装）を備え、G1/G2 で越境 `Binding` を導入しても既存コントローラ核と [[0039]] の CORE 合成定理を変更せずに済む形にする。

3. **Welder 原則 2：一過性 CAS 版競合のみを再試行する check-then-update / Retry-on-Conflict（RoC）トランザクション抽象を提供する。**
   - **エラー種別の厳密分離**：`core/wire/error.schema.lkal` と `core/wire/errors.go`（[[0029]]・[[0030]]）を拡張し、ストア `Txn` の `mod_revision` 不一致（`Store.Txn` は `ok == false, err == nil` で返し、`Objects` が変換する）による一過性の版競合――すなわち `Objects` の `&envelope.Error{Kind: envelope.ErrConflict, Path: "meta/revision"}` および `PatchStatus` の版検査（先頭 `patch.Op{Kind: patch.OpTest, Path: "meta/revision", Value: lkal.Int(modRev)}`）不一致が返す `&patch.Error{Kind: patch.Conflict, Path: "meta/revision"}`――を専用の構造化種別 `KindCasConflict`（`casConflict`、HTTP `409 Conflict`、`code` 欄なし）として、`KindConflict`（`K201`–`K206` の所有権・構造・ドリフト競合、`meta/revision` 以外の `patch.Conflict`、`resource.ErrExists`、`tenant.ErrTerminating`、`tenant.ErrFenced`）から機械的に区別する。ライブラリ直接利用（`core/resource.Objects` 経由）でも専用の判定関数 `IsTransientCASConflict(err)` を提供し、文字列照合に依存させない。
   - **RoC 実行契約（`CheckThenApply`・`CheckThenPrune`・`CheckThenUpdateStatus`・`CheckThenPatchStatus`）**：
     1. 対象オブジェクト（必要なら最新 `explain` / 参照先）を読み直す（1 回目は呼び出し元のスナップショットまたは watch キャッシュ、再試行時は必ずストア／API から最新 `ModRev` を再取得する）。
     2. 呼び出し元が渡す純粋判定関数 `compute(latest)` を再評価し、更新不要（`NoOp`）なら何も書かず成功で終了する。
     3. 算出された要求を `InScope` 検査に通したうえで、操作別の正しい CAS 前提を付けて単一 CAS 書き込みを 1 回発行する：
        - **未存在オブジェクトへの初回作成 `Apply`**：`envelope.Create` は `meta/revision` 指定を `ErrForbidden` で拒否するため、宣言の `meta/revision` を省略して発行し、`Objects.Apply` 内部の `ModRev == 0` `Txn` 比較が返す `envelope.ErrConflict`（`KindCasConflict`）に委ねる。
        - **既存オブジェクトへの `Apply` / `Prune`**：宣言側に `meta/revision = latest.ModRev` を付与し、`ApplyOptions` の `ExpectedOwnerRev = 0`・`Expect = ""` を用いる（`ExpectedOwnerRev`/`Expect` 不一致は非再試行対象の `K201`/`K203` を返すため、RoC の一過性版検査には `meta/revision` を使う）。
        - **`UpdateStatus`**：`candidate` の `meta/revision = latest.ModRev` を指定する。
        - **`PatchStatus`**：操作列の先頭に `patch.Op{Kind: patch.OpTest, Path: "meta/revision", Value: lkal.Int(latest.ModRev)}` を置き、その不一致（`&patch.Error{Kind: patch.Conflict, Path: "meta/revision"}` → `KindCasConflict`）を再試行対象とする。
     4. 応答が **一過性 CAS 版競合（`IsTransientCASConflict` / `KindCasConflict`）のときに限り**、`sim.Clock` 経由の短いジッタ付きバックオフ（`sim.Rand` 由来）を挟んで手順 1 へ戻る。1 回の reconcile 呼び出し内の即時再試行回数は有界（既定 `MaxImmediateRetries = 5`）とし、上限に達したらエラー `ErrConflictBudgetExhausted` を返して作業キューへ再投入する（他コントローラを飢餓させず、[[0039]] の弱公平性仮定と整合させる）。
   - **非再試行（fail-closed）境界**：kisage の診断コード `K201`（所有権競合）・`K202`（構造衝突）・`K203`（外部ドリフト）・`K204`（移行要求）・`K206`（未所有値不一致）・`K401`（スコープ拒否）・`K101`/`K102`（不正入力）、`meta/revision` 以外の `patch.Conflict`、および `KindForbidden`・`KindUnprocessable`・`KindRefKind`・`KindRefNotFound`・`tenant.ErrTerminating` は **絶対に RoC で自動再試行しない**。直ちに呼び出し元へ返し、コントローラは必要に応じて `status/condition` へ失敗理由を記録して停止・待機する。
   - **結果不明（`K502` / 転送途中切断）の扱い**：[[0020]] のとおり結果不明の書き込みは成否未確定であるため、RoC は盲目的な同一書き込みの再送を行わず、必ず手順 1 の最新状態再読込へ戻って `compute(latest)` により冪等性を確かめてから続行する。

4. **G0 の 2 層コントローラ（`workload` と `unit-placement`）の非交スコープと非巡回依存を固定する。**
   - **`workload` コントローラ**：
     - 書き込みスコープ：`work.nayutar/workload` の `EntranceStatus`、および `work.nayutar/unit` の `EntranceSpec` のうち `spec/owner`・`spec/template/**`・`spec/refs/**`（`Set|Delete|Own`）および `unit` 作成・削除。`unit` の `spec/placement/**` と `status/**` には一切書き込まない。
     - 読み取りスコープ：`work.nayutar/workload`、自身が参照される子 `work.nayutar/unit`、および `workload/spec/refs` から `Ref` で参照されるテナント内オブジェクト。
   - **`unit-placement` コントローラ**：
     - 書き込みスコープ：`work.nayutar/unit` の `EntranceSpec` のうち `spec/placement/**`（`Set|Delete|Own`）、および `work.nayutar/unit` の `EntranceStatus` のうち配置担当欄（`condition/Scheduled`・`condition/Evicted`）。`workload` および `unit` の `spec/template/**`・`spec/owner`・`spec/refs/**` には一切書き込まない。
     - 読み取りスコープ：`work.nayutar/unit` および `/sys/nodes/*`（読み取り専用）。
   - **`EntranceStatus` 共有時の上書き防止**：`EntranceStatus` には葉パス所有権 `/own/` が無いため（[[0030]]）、同一 `unit` の `status` を `unit-placement`（`Scheduled`/`Evicted` 条件）とノード実行報告側（`phase`・`assignedNode`・`restartCount`・`lastExitCode`・`Ready` 条件）が協調更新するときは、必ず対象欄のみを操作する `CheckThenPatchStatus`（または `compute(latest)` で他者担当の `status` 欄をそのまま保持した更新）を用い、互いの観測欄を上書きしない。
   - 両コントローラは、書き込み対象（`(kind, entrance, leaf-path)`）が完全に非交であり、活性依存は `workload → unit → /sys/nodes/*` の非巡回構造を形成する。
   - これらを `core/sim/clustersim`（[[0032]]）へ組み込み、通信分断・遅延・クラッシュ再起動・意図的 CAS 競合注入・`K201` 所有権衝突注入の下で、(a) `InScope` 違反 0 件、(b) `K201` に対する非再試行、(c) CAS 競合下での収束、(d) 同一シード 100 回実行の `TraceHash` 完全一致を検証する。

## 根拠（調査結果・出典）

- **内部不変条件（既存 `core/resource`・`core/wire` の実装事実）**：
  - `core/resource/objects.go`（[[0025]]・[[0026]]・[[0030]]）は、すべての書き込みを単一 CAS `Txn` で実行し競合時は `&envelope.Error{Kind: envelope.ErrConflict, Path: "meta/revision", Detail: "concurrent modification"}` を返して再試行しない。`core/wire/errors.go`（[[0029]]・[[0030]]）はこれを `KindConflict`（HTTP `409`）へ写像する一方、kisage 所有権衝突（`K201`–`K206`）、`resource.ErrExists`、`tenant.ErrTerminating`、`tenant.ErrFenced` もすべて同じ `KindConflict`（`409`）へ写像している。RoC 抽象が安全に機能するには、一過性 CAS 競合を構造的に分離する変更が不可欠である。
  - [[0030]] 決定 1 により `EntranceSpec` と `EntranceStatus` は `/own/` を共有しないが `/o/` キーを共有するため、`workload` コントローラが `unit` の `spec/template` を `Apply` し、`unit-placement` が同じ `unit` の `spec/placement` を `Apply` または `status` を `UpdateStatus` すると、論理的には完全に独立した更新でも `o/` の `mod_revision` が競合する。RoC なしではコントローラごとに手書き再試行が乱立し、結果不明時の重複実行や `K201` での無限リトライを生む。
- **先行研究（Welder SOSP '26）とクリーンルーム境界**：
  - Welder（Zhizhen Cathy Cai et al., *"Welder: Compositional Liveness Verification of Cluster Control Planes"*, SOSP '26, https://cathy-cai.page/pubs/welder26.pdf , DOI `10.1145/3830418.3843868`, 参照リポジトリ https://github.com/anvil-verifier/anvil `sosp26` ブランチ, MIT）：複数コントローラが楽観的並行性制御（版番号 CAS）で共有資源を更新する系では、片方が繰り返し版競合で敗れる飢餓・ライブロックが標準的な弱公平性だけでは排除しにくいことを示し、要求中心の rely-guarantee（他コントローラが自スコープへ要求を送らない `Rely` と、自スコープ内のみ要求を送る `Guarantee`）および版競合を隠蔽する check-then-update / Retry-on-Conflict（RoC）トランザクション抽象により合成活性仕様 CORE を成立させた（検索要約による一次文献確認。論文本文の厳密な式番号や個別補題名の直接引用は PDF 原文未開覧のため本 ADR では行わない）。Nayutar は [[0002]] 決定 6 に従いコードを参照せず、設計原則の 2 点だけを Go の `core/controller` にクリーンルーム設計として取り込む。
- **先行研究（kcp と NDSS 2026）との正確な帰属境界**：
  - NDSS 2026「Breaking the Bulkhead」（https://arxiv.org/abs/2507.03387 ）が示した代理参照越境攻撃を防ぐため、[[0010]] 決定 7 はコントローラの読み取り範囲を `Ref` 参照先に限定している。
  - kcp の `APIExport`/`APIBinding`（https://docs.kcp.io/kcp/main/concepts/apis/exporting-apis/ , Apache-2.0）は `permissionClaims` で `all: true` または静的な `resourceSelector`（`name`・`namespace` 指定）により利用者がアクセスを許諾する仕組みを持つ。Nayutar の決定 2(4)（`Ref` ケイパビリティに基づく動的かつ最小の読み取り限定）は kcp の `permissionClaims` より厳格な Nayutar 固有の安全境界であり、kcp の機能として誤帰属しない。

## 検討した代替案

- **HTTP `409 Conflict` のまま、エラー文字列や `code == ""` の有無だけで RoC 再試行可否を判定する**：`error.schema.lkal` を変えずに済む。しかし `resource.ErrExists`・`tenant.ErrTerminating`・`tenant.ErrFenced` も `code == ""` かつ `KindConflict`（`409`）を返すため、削除中テナントや重複作成で不要な再試行が走り、将来のエラー追加で誤判定する。専用の構造化エラー種別 `KindCasConflict` を分ける方が型安全かつ監査可能である。
- **RoC 再試行を `core/resource.Objects` の内側へ埋め込む**：全呼び出し元が自動で競合を吸収できる。しかし `Objects` は呼び出し元の不変条件や再計算ロジック（`compute(latest)`）を知らず、古い意図のまま単純再適用すると別書き手の更新を黙って上書きする（失われた更新）か、[[0025]]・[[0026]]・[[0030]] の「`Objects` は競合時に再試行しない」契約を破る。再評価を伴う check-then-update はコントローラ SDK 側に置く。
- **`EntranceStatus` を独立キー `/t/<tenant>/status/...` に分離して `o/` の版競合自体を無くす**：`spec` と `status` の CAS 競合が減る。しかし [[0006]]・[[0022]] のキー空間文法・[[0025]] の封筒モデル・[[0023]] の watch キャッシュ・[[0029]] のワイヤ層すべてを横断破壊し、さらに `spec/template` と `spec/placement` のように `EntranceSpec` 同士で共有 `o/` キーを更新する競合や `Ref` 参照先 `ModRev` 競合はいずれにせよ残るため採らない。
- **`InScope` を証明上の仮定（[[0039]]）にだけ置き、Go SDK 側では検査しない**：実装が軽くなる。しかし Go 実装は形式証明しない（[[0003]] 決定 1）ため、実装バグで他コントローラのスコープへ書き込みが漏れた際に `clustersim` でも本番でも即座に捕捉できない。SDK 境界で fail-closed 強制して初めて、証明の `Guarantee` と実装が整合する。

## 影響とトレードオフ

- **得るもの**：
  - 複数コントローラが同一オブジェクトを協調制御しても、共有 `o/` キーの版競合は RoC 抽象で安全に吸収され、かつ kisage の fail-closed 所有権衝突（`K201`–`K206`）や権限拒否（`K401`）での無限リトライを構造的に防げる。
  - `InScope` による要求中心 rely-guarantee が Go 実行時と `clustersim` の双方で強制され、[[0039]] の Lean 4 CORE 合成証明の仮定（`Rely`/`Guarantee`）が実装側の具体的な契約と結ばれる。
  - 純粋な調整核の分離により、コントローラ論理をそのまま `nayutar-drt` の照合対象にできる。
- **失うもの**：
  - `core/wire/error.schema.lkal` の `kind` 列挙に `casConflict` が 1 値増え、既存の `wire` エラーマッピング試験とクライアント判定の更新が要る。
  - すべてのコントローラは起動時に `ControllerScope` を明示宣言し、再評価可能な純粋関数 `compute(latest)` の形で更新を書く制約を負う。
- **引き受けるリスク**：
  - 極めて高頻度に同一オブジェクトへ更新が集中すると、`MaxImmediateRetries` を超えて作業キュー再投入が増え、収束遅延が伸びうる（G1 で負荷下の収束遅延を計測し、必要に応じてバックオフ調整やシャード分割を検討する）。
  - 逆参照索引は `Objects` を迂回する低水準ストア書き込みとは整合しない（[[0026]] 決定 8）。決定 2(4) のとおり参照元文書本体の `spec` で再確認することで権限漏れを防ぐが、読み取りコストが 1 読み出し分増える。
- **今後の検証ゲート**：
  - 後続の実装で `core/wire` の `KindCasConflict` 分離試験、`core/controller` の `InScope` 否定試験（越境・未許可 kind・未許可葉パス・非参照読み取りの即時拒否）、RoC 試験（CAS 競合での収束と `K201`–`K206`/`K401`/`tenant.ErrTerminating` での即停止・再試行 0 回）、および `core/sim/clustersim` での 2 層コントローラ 100 回同一シード再現試験を通過させる。
  - G1 以降の Export/`Binding` ADR で `BindingChecker` の具象実装を接続し、G2 で NDSS 2026 翻案攻撃の全拒否（[[0010]]）を検証する。

## 関連ADR

- [[0003]]：Go 実装を証明せず DRT・抽象 ESR 証明・Welder の 2 原則（決定 6）を採る方針を定める。
- [[0004]]：単一 CAS `Txn` を提供するストア契約を定める。
- [[0007]]・[[0023]]：コントローラ SDK が購読する watch キャッシュと `410 Gone` 境界を定める。
- [[0010]]・[[0026]]：書き込み時 `Ref` 検査・逆参照索引・決定 7（コントローラ読み取り制限）を定める。
- [[0013]]・[[0030]]：葉パス所有権・`ownership.Scope`・`K101`–`K604` 診断・`ScopeResolver` を定める。
- [[0015]]・[[0032]]：外部作用の 4 インターフェース隔離と `core/sim/clustersim` を定める。
- [[0017]]：Welder の 2 原則をコントローラ SDK ADR へ送った（決定 7）ADR。
- [[0029]]：HTTP/2 LKAL-JSON ワイヤ層と `error.schema.lkal` の基盤を定める。
- [[0037]]：本 SDK 上で駆動する G0 の 2 層リソース種別 `workload`・`unit` を定める。
- [[0039]]：本 SDK の `InScope` と RoC 契約を抽象状態機械として形式化し、ESR と合成 CORE を証明する ADR。
- [[0041]]：本 SDK で駆動する 2 層コントローラの外部挙動を Kubernetes v1.37 と突き合わせる差分オラクルを定める。
