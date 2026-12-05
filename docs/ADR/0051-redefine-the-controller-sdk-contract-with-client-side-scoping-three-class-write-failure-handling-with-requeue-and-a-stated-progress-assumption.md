---
title: コントローラ SDK 契約を、クライアント境界の InScope・3 類の失敗処理と再投入・仮定として置く進捗で定め直す
status: accepted
date: 2026-11-28
depends-on: ["0002", "0003", "0004", "0007", "0010", "0013", "0015", "0017", "0020", "0023", "0025", "0026", "0029", "0030", "0032", "0037", "0052"]
supersedes: ["0038"]
retracts:
  - {from: "0039", edge: depends-on, to: "0038"}
  - {from: "0041", edge: depends-on, to: "0038"}
  - {from: "0046", edge: depends-on, to: "0038"}
---

# 0051: コントローラ SDK 契約を、クライアント境界の InScope・3 類の失敗処理と再投入・仮定として置く進捗で定め直す

## コンテキスト

[[0038]] は、Welder の 2 原則（要求中心の rely-guarantee と、版競合を隠すトランザクション抽象。[[0003]] 決定 6、[[0017]] 決定 7）をコントローラ SDK の契約として具体化した。解こうとした課題は今も変わらない。

- `EntranceSpec` と `EntranceStatus` は同じキー `/t/<tenant>/o/<group>/<kind>/<name>` を共有し、どの書き込みもそのキーの `mod_revision` を比べる単一の CAS `Txn` を実行する（[[0030]] 決定 1・5）。別々の欄を書くコントローラどうしでも版競合が起きる。`Objects` は競合しても再試行しない。
- 版競合と、kisage の意味的な衝突（`K201` など）・重複作成・削除中のテナントは、どれも HTTP 409 になる。409 を一律に再試行すると、解消しない衝突で空回りする。
- コントローラが読めるオブジェクトは、自身が `Binding` で権限を持つオブジェクトから `Ref` で参照されているものに限る（[[0010]] 決定 7）。G0 には `Binding` が無い。
- Go の実装は証明しない（[[0003]] 決定 1）。純粋な調整の論理を Lean のモデルと照合し、非同期の部分は `core/sim/clustersim` で再現する。

2026-11-28 に、[[0038]] の決定を 1 文ずつコードと突き合わせ、根拠の節を一次資料と突き合わせた。既存の試験はすべて通る（根拠の節の実行記録）。それでも次の食い違いがあった。

1. **サーバ境界の強制が無い。** [[0038]] 決定 2 は「クライアント境界とサーバ境界の双方で fail-closed 強制する」と定めた。サーバ側に `ControllerScope` を参照するコードは無い。G0 には認証が無いので、主体は呼び出し側の申告である。この主張は G0 では実現できない。
2. **結果不明の扱いが狭い。** 再読込に回るのは `K502` だけで、`K502` になるのは一部の入口の期限切れだけである。
3. **再投入が予算超過にしか無い。** 結果不明や読み取りの失敗で終わったキーは、次の watch イベントまで止まる。再同期も無い。
4. **初回作成の規則が、読んでから書くまでの窓を守らない。** [[0038]] 決定 3 は、作成のとき宣言の `meta/revision` を省いて `Objects.Apply` の内部の比較に任せると定めた。その比較が守るのは `Apply` の読み取りから `Txn` までである。
5. **再試行が、対象以外の入力を読み直さない。** 対象は読み直すが、ユニットの一覧などから最初に計算した値をそのまま書く。
6. **根拠の節の外部資料 3 件が一次資料と食い違う。** [[0038]] は、Welder の論文を原文未開覧のまま検索要約で書いたと断っていた。原文を読むと、[[0038]] は論文の結果と Nayutar 独自の拡張を分けて書いていない。「[[0039]] の弱公平性仮定と整合させる」は論文の主張と逆である。NDSS 2026 の論文は読み取り制限を提案していない。kcp の記述は旧版のものである。
7. **試験が契約を固定していない。** 4 つの入口の非再試行、再投入、上限の値（5 を 50 にする変異）、`TraceHash` のどれも、壊す変異を入れても全試験が通る。
8. **細部。** `ControllerScope` は「不変」と書かれているが書き換えられる。`core/controller` を呼ぶ製品コードは無い。ノード側の status の書き手は製品コードに無い。

食い違いの一部は、限定を付ければ済む。しかし 1・4・5・6 は [[0038]] の規定そのものを変える。`AGENTS.md` は、accepted の ADR の決定の変更を `supersedes` の ADR で行うと定める。DocDag の `supersedes` は文書の単位なので、本 ADR は [[0038]] の全体を置き換え、有効な部分を言い直す（[[0020]] が [[0019]] を置き換えたのと同じ形である）。

**`supersedes` の辺は、本 ADR を accepted にするときに frontmatter に足す。** proposed のあいだは足さない。`docdag.yaml` は `depends-on` の先が `supersedes` の系列の末端であることを求める（`target: leaf_of: supersedes`）。この検査は後継の `status` を見ないので、proposed の本 ADR に `supersedes: ["0038"]` を書くと、[[0038]] に `depends-on` する [[0039]]・[[0041]]・[[0046]] の 3 件が `stale_target` で落ちる。[[0039]] と [[0041]] は accepted なので、frontmatter を書き換えられない。採択の手順は影響の節にある。

`Objects` の書き込みが返す誤りの変更（全入口の結果不明、対象が無いときの版競合、作成専用の `Apply` の前提）は、[[0030]] の拡張であり、[[0052]] が決める。本 ADR はそれを前提にする。[[0052]] は proposed であり、本 ADR が [[0052]] を引く箇所は [[0052]] が accepted になることを前提にする。

[[0039]] の ESR と CORE の主張の範囲、`DecideRetry` と本番の判定の関係、`esr` DRT の照合範囲、clustersim が本物の並行競合を作らないことは、[[0046]]（proposed）が扱う。本 ADR は重ねて決めない。ただし 1 点だけ食い違う。[[0046]] 決定 3 は、モデルの「既存のオブジェクトへの作成」を fail-closed の類にすると書く。[[0052]] 決定 3 と本 ADR の決定 3 は、これを CAS 版競合とする。今の Lean のモデル（`applyWorkloadAction`）も CAS 版競合として扱っている。[[0046]] 決定 2 の (e) は、モデルの判定と本番の判定を同じにすると定めるので、3 つを同時には満たせない。どちらに合わせるかは影響の節の採択の手順に書く。

[[0038]] から引き継ぐものと変えるものは次のとおりである。

| [[0038]] | 本 ADR |
| --- | --- |
| 決定 1：純粋な調整核と SDK 実行外殻の 2 層 | 引き継ぐ（決定 1）。外殻が核の出力をそのまま書くことと、境界試験の範囲を足す |
| 決定 1：核を Lean のモデルと「1 対 1 照合」する | 取り下げる。照合する欄の範囲は [[0046]] が定める |
| 決定 2：`InScope` をクライアントとサーバの両方で強制 | クライアント境界だけにする（決定 2）。サーバ側は認証の ADR に送り、条件を定める |
| 決定 2 の (1)：「既定は単一テナントビュー。テナント外キーの要求は構造的に不可」 | 取り下げる。ビューは要求が名指したテナントに閉じ込めるだけで、権限の境界ではない（決定 2） |
| 決定 2：試験と `clustersim` は範囲外の試行を「即座に」不変条件の違反として失敗させる | 拒否は即座に行う。試験は違反の件数が 0 であることを検査する（決定 2） |
| 決定 2：越境 `Binding` を入れても、核と [[0039]] の CORE 合成定理を変えずに済む形にする | 取り下げる。Export と `Binding` の ADR が定める |
| 決定 2 の (4)：主担当のオブジェクトの `spec` の `Ref` 先を読める | 参照元になれる kind を、主担当の kind のうち宣言したものに絞る（決定 2・5） |
| 決定 3：エラー種別の分離、RoC の手順、非再試行の境界 | 分離は引き継ぐ。初回作成の規則、再評価の範囲、結果不明の範囲、上限の意味を変える（決定 3） |
| 決定 3：RoC の入口は 4 つ | `CheckThenDelete` を足して 5 つにする（決定 3） |
| 決定 3：非再試行の誤りは、必要に応じて理由を status に記録して「停止・待機する」 | 独立した残りの操作を実行し、理由を核の出力として記録する（決定 4） |
| 決定 3 の 4：予算超過で作業キューへ再投入 | Runner の規則として広げる（決定 4） |
| 決定 3 の 4：「[[0039]] の弱公平性仮定と整合」 | 取り下げ、進捗を仮定として置く（決定 6） |
| 決定 4：2 つのコントローラのスコープと clustersim の検証 | 引き継ぐ（決定 5）。`workload` の読み取りの範囲と、非交性の述べ方を直す |
| 決定 4：status の協調更新は `CheckThenPatchStatus` か、他者の欄を保持した更新 | `CheckThenPatchStatus` だけにする（決定 5） |
| 影響の節：G2 で NDSS 2026 の攻撃の翻案を全拒否する検証 | 引き継ぐ（影響の節の検証ゲート） |
| 根拠の節：Welder・NDSS 2026・kcp | 一次資料にもとづいて書き直す（根拠の節 5） |

制約は 3 つある。

- G0 には認証が無い。サーバ側でコントローラの身元にもとづく強制は成り立たない。
- `Objects` は競合しても再試行しない（[[0025]]・[[0026]]・[[0030]]）。再評価を伴うやり直しは SDK の側に置く。
- Lean のモデルと主張はユーザーが所有する（`AGENTS.md` のハーネスの節、[[0042]]）。本 ADR が決める誤りの分類と進捗の仮定を、モデルの側に反映するのはユーザーである。

## 決定

1. **コントローラを「純粋な調整核」と「SDK 実行外殻（`core/controller`）」の 2 層に分ける。**
   - **純粋な調整核**は、ゴルーチン・時計・網・ディスク・乱数・ストアの参照を持たない決定論的な関数である。観測のスナップショット（対象のオブジェクト、子の一覧、参照先、必要なら `/sys/nodes/*` の読み取り専用の写し）と、決定 4 が定める誤りの類の入力から、発行する抽象操作の列を計算する。操作は `Apply`・`Prune`・`UpdateStatus`・`PatchStatus`・`Delete` の 5 つである。
   - 核は [[0039]] の Lean 4 の実行可能モデルと `nayutar-drt` で照合する。照合する欄の範囲は [[0046]] が定める。
   - 核の純粋性は `core/boundaries_test.go` で検査する。今の検査が落とすのは、時計・乱数・網・ディスク・プロセスの直接の使用である（リポジトリ全体が対象）。これに、核のファイルでのゴルーチンの起動、`sync` の使用、`core/store`・`core/store/memstore`・`core/store/etcdstore`・`core/store/tenant` の import を足す。`core/store/keyspace` は型の定義なので許す。
   - **SDK 実行外殻**は次を担う。`watchcache`（[[0023]]）からの一覧と watch。`watchcache.ErrTooOld`・`store.ErrCompacted`・`wire.ErrGone` での再リスト。重複を除く作業キュー。`InScope` の検査。決定 3 の Retry-on-Conflict。決定 4 の再投入と再同期。時計と乱数は `core/sim`（[[0032]]）の `Clock`・`Rand` から取る。
   - 外殻が書く本体は、核が返した操作の本体である。外殻の中で同じ値を計算し直さない。
   - 外殻が今つなぐ `Backend` は、プロセス内の `Objects` だけである。`core/wire` のクライアントをつなぐ `Backend` を足すときは、同じ契約に従う。

2. **宣言的なスコープ述語 `InScope(scope, req)` を、クライアント境界で fail-closed に強制する。**
   - 各コントローラは、起動時に `ControllerScope` を宣言する。`ScopedClient` は構築時に深いコピーを取り、`Scope()` も深いコピーを返す。構築のあとに外から書き換えられない。
   - `ControllerScope` は次の 4 つを持つ。
     1. **テナントの境界**：対象のテナントの集合。集合の外のテナントへの要求は拒否する。`/sys/` は、宣言した読み取り専用の種別（`unit-placement` の `/sys/nodes/*`）だけを許し、書き込みは禁じる。
     2. **書き込みの許可の表**：`(group, kind, entrance, verb)` の組。`EntranceSpec` の `Apply`・`Prune`・`Delete` と、`EntranceStatus` の `UpdateStatus`・`PatchStatus` を分ける。status の入口には、書いてよい欄の接頭辞を付けられる。
     3. **葉パスの所有権のスコープ**：`EntranceSpec` に書く種別ごとの `ownership.Scope`（[[0030]] 決定 2。権限は `{Set, Delete, Own}` で、`Resolve` は持たない）。
     4. **テナント内の読み取りの境界**（[[0010]] 決定 7 の G0 での適用）：読めるのは、(i) 主担当の `(group, kind)` のオブジェクトと、(ii) 参照元の kind のオブジェクトの `spec` に `Ref` として書かれた参照先である。参照元の kind は、主担当の kind のうち、スコープが参照元として宣言したものである。G0 には `Binding` が無いので、[[0010]] 決定 7 の「`Binding` で権限を持つオブジェクト」を、この参照元の kind のオブジェクトと読む。(ii) は、逆参照索引 `/t/<tenant>/ref/...` と参照元の本体の `spec` の両方で確かめる（[[0026]] 決定 8）。この 2 つと参照先の読み取りは別々の読み取りであり、同じリビジョンにそろえることは求めない。
   - `ScopedClient` は、読み取り・watch・書き込みのすべてを、ストアへ送る前に `InScope` で検査し、範囲外なら `ErrOutOfScope` で即座に拒否する。watch の検査は `Run` の開始時に行う。試験と `clustersim` は、範囲外の試行の件数が 0 であることを検査する。
   - **この検査は、同じプロセスで動く協調的なコントローラの誤りを止めるものである。** `ScopedClient` を通さない呼び出しと、悪意のある書き手は止めない。
   - **サーバ境界の強制は、本 ADR の範囲に入れない。** G0 でサーバ側にあるのは次の 3 つであり、どれもコントローラの身元にもとづく強制ではない。
     - テナントのビューによるキー空間の閉じ込め。閉じ込める先は要求が名指したテナントであり、コントローラが宣言したテナントの集合ではない。ビューは権限の境界ではない。
     - 入口の分離。status の入口から spec は変えられない。
     - `ScopeResolver` を構成したときの葉パス所有権。主体は呼び出し側の申告である。ワイヤ越しでは、認証が無い限りすべての要求が同じ既定の主体になり、コントローラどうしを区別しない。
   - サーバ境界の強制は、認証を定める後続の ADR が決める。その ADR は次の (a)〜(d) を満たす。
     - (a) ワイヤ層が要求の主体を認証し、コントローラの身元を呼び出し側の申告から取らない。
     - (b) 製品の `ScopeResolver` が、クライアントの `InScope` と同じ `ControllerScope` の宣言から導かれる。試験ごとの手書きの resolver を置かない。
     - (c) 読み取り・watch・`UpdateStatus`・`PatchStatus`・`Delete` の入口も主体を受け取り、読み取りの境界・書き込みの許可の表・status の接頭辞・`/sys/` の制限をサーバ側で検査する。これは [[0026]] 決定 9 の「`UpdateStatus` と `Delete` は主体を取らない」を改めるので、認証の ADR はその置き換えを含む。
     - (d) `ScopedClient` を通さずにワイヤ層を直接呼ぶ否定試験が、範囲外の要求をすべて拒否する。
   - `BindingChecker` は、Export と `Binding`（`/t/<tenant>/bind/<identityHash>`）による認可を差し込む拡張点として残す。G0 の既定の実装は常に拒否する。テナント内の非主担当の読み取りが `Binding` だけで通る経路（`core/controller/scope.go:215-216`）は、`ScopedClient` が `IdentityHash` を設定しないので今は到達しない。Export と `Binding` の ADR が、この経路を [[0010]] 決定 7 に合わせて定める。

3. **書き込みの失敗を 3 つの類に分け、版競合だけをその場で再試行する check-then-update を提供する。**
   - **`Txn` を送った書き込みの失敗の類は次の 3 つで、閉じている。**
     - **CAS 版競合**：読み直せば解消する版の不一致。`meta/revision` 上の `envelope.ErrConflict` と `patch.Conflict`、ワイヤの `KindCasConflict`（`casConflict`、HTTP 409、`code` なし）である。`Txn` の比較の失敗（`o/` キー・`/own/` キー・参照先の版のどれか）のほかに、呼び出し側が渡した古い `meta/revision` と、[[0052]] 決定 2・3 が返す版競合を含む。同じ要求を送り直せば通るという意味ではない。判定は `resource.IsTransientCASConflict` と `wire.IsCasConflict` で行い、文字列の照合に頼らない。
     - **結果不明**：書けたかどうか分からない書き込み。[[0052]] 決定 1 が返す `K502` と、ワイヤ越しの `Backend` で応答を受け取れなかった要求である。
     - **fail-closed**：上の 2 つ以外のすべて。分類の既定の分岐である。kisage の診断（`K101`・`K102`・`K201`・`K202`・`K203`・`K204`・`K206`・`K301`・`K302`・`K401`）、封筒・Patch・参照・スキーマの検査の誤り、`meta/revision` 以外の `patch.Conflict`、`ErrOutOfScope`、`resource.ErrExists`、`resource.ErrNotFound`、`tenant.ErrTerminating`・`tenant.ErrFenced`、`store.ErrTooLarge`・`store.ErrInvalidArgument` を含む。
   - **読み取りの失敗は、書き込みの類と分ける。** `Txn` を送る前のストアの読み取りが誤りで失敗したものである。[[0052]] 決定 1 が返す読み取りの失敗の誤りと、外殻自身の読み取り（手順 1 と、入力の取り直し）の誤りがこれに当たる。外殻は後者も同じ誤りで包んで返す。未適用であり、時間がたてば解消しうる。その場では再試行せず、決定 4 の再投入に回す。ワイヤ越しの `Backend` では、`code` の無い 503 をこの類に写す。
   - ワイヤの `KindCasConflict` を `KindConflict` から分けることは、[[0038]] から引き継ぐ。
   - **入口は 5 つである。** `CheckThenApply`・`CheckThenPrune`・`CheckThenUpdateStatus`・`CheckThenPatchStatus`・`CheckThenDelete`。
   - **手順は次のとおりである。**
     1. 対象を読む。1 回目は呼び出し元のスナップショットか watch キャッシュでよい。2 回目からは必ずストアから読む。
     2. 判定関数 `compute(latest)` を評価する。`compute` は純粋な関数である。更新が要らなければ何も書かずに成功で終わる。
     3. 算出した要求を `InScope` に通し、CAS の前提を付けた書き込みを 1 回だけ発行する。前提は操作ごとに決まる。
        - 対象が不在のときの `Apply`：[[0052]] 決定 3 の作成専用の前提を付ける。
        - 対象が存在するときの `Apply`・`Prune`：宣言に `meta/revision = latest.ModRev` を付ける。`ApplyOptions` の `ExpectedOwnerRev` と `Expect` は使わない（不一致が fail-closed の `K201`・`K203` になるからである）。
        - `UpdateStatus`：候補に `meta/revision = latest.ModRev` を付ける。
        - `PatchStatus`：操作列の先頭に `meta/revision` の `OpTest` を置く。呼び出し側が自分で書いた `meta/revision` の `OpTest` は、これに置き換える。
        - `Delete`：`latest.ModRev` を版の前提に渡す。対象が無いという結果（`resource.ErrNotFound`）は、削除の成功として扱う。
     4. 失敗の類で次を決める。
        - CAS 版競合：`sim.Clock` と `sim.Rand` から取るジッタつきの短い待ちのあと、手順 1 に戻る。
        - 結果不明：同じ書き込みを送り直さない。すぐ手順 1 に戻って読み直し、`compute` で確かめる。
        - fail-closed：再試行せず、すぐ呼び出し元に返す。
   - **再評価の範囲。** CAS 版競合か結果不明のあと、外殻はスナップショットを取り直す。取り直すのは、対象と、書く値が依存する対象以外の入力（子の一覧、ノードの一覧）である。そのうえで純粋な調整核を回し直す。`compute` は純粋なまま保つ。
     - 回し直した核の出力から、同じ対象への同じ種類の操作を探し、その本体を書く。無ければ、更新は要らないとして成功で終わる。
     - 種類が変わった操作と、他の対象への操作は、この呼び出しでは書かない。元の列の残りの操作は、最初の出力のまま進める。
     - 読み直してから `Txn` までに対象以外の入力が変わることはありうる。CAS が守るのは対象のキーだけだからである。この古さと、上の 2 つの項の古さは、次のイベントか再同期で直る。
   - **キャッシュにもとづく読み取り。** 1 回目の読み取りにキャッシュを使っても、書くときは必ず上の CAS の前提が付く。古いキャッシュにもとづく書き込みは CAS 版競合になる。古いキャッシュにもとづいて「更新は要らない」と判定した場合は、書き込みが起きないので CAS では守られない。その修復は後続のイベントと決定 4 の再同期による。
   - **上限。** `MaxImmediateRetries` は、1 回の `CheckThen*` の呼び出しの中での再試行の回数である。既定は 5 で、最大 6 回の試行になる。0 以下の値は既定値に置き換える。1 回の reconcile の最初の出力が N 個の操作を持つとき、試行は最大 6N 回になる。上限に達したら `ErrConflictBudgetExhausted` を返す。この誤りは、最後の試行の誤りを `errors.Is` で辿れるように包む。
   - **結果不明のあとの条件。** `compute` は、自分が書き終えた状態を渡されたら「更新は要らない」と判定しなければならない。結果不明のあとに返る CAS 版競合は、自分の先行する書き込みが通った結果でありうるからである。各コントローラの `compute` に、この性質を確かめる試験を付ける。呼び出し側の期限が切れているときは、読み直しをその場で行えない。外殻は、素の文脈の誤りではなく、結果不明の誤りを辿れる誤りを返す。Runner はそれを見て決定 4 の再投入に回す。

4. **Runner は、失敗の類に応じて再投入し、全キーを定期的に再同期する。**
   - Runner は watch のイベントをキーに写して作業キューに積み、キーごとに reconcile を呼ぶ。
   - **再投入する類。** reconcile が次の誤りで終わったキーは、キーごとの指数バックオフで再投入する。待ち時間はジッタと上限を持ち、`sim.Clock` と `sim.Rand` から取る。成功したら回数を戻す。
     - `ErrConflictBudgetExhausted`。
     - 結果不明。
     - 決定 3 の読み取りの失敗。
   - 判定は誤りの型だけで行い、誤りの出どころを推測しない。
   - **fail-closed の誤りは再投入しない。** 要求か状態を外から直さない限り解消しないからである。
   - **再同期。** Runner は全キーを一定の間隔（ジッタつき）で作業キューに積む。目的は 3 つある。watch していない入力が変わったときの追従。fail-closed で止まったキーが、外からの修復のあとに進むこと。古いキャッシュにもとづく「更新は要らない」の修復。3 つめが直るのは、そのあいだにキャッシュが追いついた場合である（[[0023]]）。再同期による再投入は、バックオフの回数を変えない。間隔は設定値とし、既定値は実装のときに測って決める。
   - **1 件の fail-closed で全体を止めない。** 1 回の reconcile が複数の操作を持つとき、ある対象への操作が fail-closed で終わっても、他の対象への操作は実行する。同じ対象への残りの spec の操作は書かない。再投入する類の誤りで終わったら、残りを実行せずに返す。誤りは結合して返す。結合した誤りの要素のどれかが再投入する類なら、そのキーを再投入する。
   - **失敗の理由の記録。** fail-closed で終わった理由は、主対象の status に、純粋な調整核の出力として記録する。
     - 主対象の status の操作は、reconcile の最後に実行する。核は、そのパスの spec の操作が終わった誤りの類（トークンの集合で、決定的な値）を入力に受け取り、status を計算する。
     - 外殻は、核の出力に無い条件を別の書き込みで足さない。`workload` の status は `UpdateStatus` で全体を置き換えるので、別に足した条件は次のパスで消え、消すのと足すのが毎回起きるからである（根拠の節 4）。
     - `reason` は誤りの類だけから決まるトークンとする。同じ状態と同じ誤りの類からは同じ status になり、2 度目のパスは書かない。再投入する類の誤りは記録しない。
     - `workload` コントローラは、自分の条件型を 1 つ持つ。名前は実装のときに決める。`unit-placement` コントローラは新しい条件型を足さず、`condition/Scheduled` の `reason` に書く。決定 5 の status の接頭辞を変えないためである。
     - 核の入力が 1 つ増える。これを Lean のモデルと `esr` DRT の照合にどう入れるかは、[[0046]] に従ってユーザーが決める。決まるまで、この入力は DRT の照合の外にある。
   - **同時に reconcile を走らせる実体は、コントローラごとに 1 つとする。** 止まった実体が送った書き込みが遅れて届くことはありうる。それは決定 3 の CAS の前提が守る。実体の重なりを排除する仕組みは本 ADR では決めない。

5. **G0 の 2 層のコントローラ（`workload` と `unit-placement`）のスコープを固定する。**
   - **`workload` コントローラ**
     - 書き込み：`work.nayutar/workload` の `EntranceStatus`。`work.nayutar/unit` の `EntranceSpec` のうち `spec/owner`・`spec/template/**`・`spec/refs/**`（`Set|Delete|Own`）と、`unit` の作成・削除。`unit` の `spec/placement/**` と `status/**` には書かない。
     - 読み取り：`work.nayutar/workload` と `work.nayutar/unit` の kind 全体、および `workload` の `spec/refs` から `Ref` で参照されるテナント内のオブジェクト。[[0038]] は `unit` を「自身が参照される子」に限っていた。子を列挙するには kind の一覧を読む必要があるので、`unit` の kind 全体を主担当とする。
     - 参照元の kind は `workload` だけである。`unit` は読めるが、`unit` の `spec` の `Ref` 先を読む根拠にはしない。同じテナントの `unit` は他の主体も作れるからである。今のコードは、主担当の kind のどれでも参照元として通す（根拠の節 7）。
   - **`unit-placement` コントローラ**
     - 書き込み：`work.nayutar/unit` の `EntranceSpec` のうち `spec/placement/**`（`Set|Delete|Own`）。`unit` の `EntranceStatus` のうち `condition/Scheduled` と `condition/Evicted`（`PatchStatus` だけ）。`workload` と、`unit` の `spec/template/**`・`spec/owner`・`spec/refs/**` には書かない。
     - 読み取り：`work.nayutar/unit` と `/sys/nodes/*`（読み取り専用）。参照元の kind は持たない。
   - **非交性。** 2 つのコントローラが `Apply`・`Prune` で書く葉パスと、status の入口で書く欄は重ならない。`unit` の `Delete` は `workload` コントローラだけが持つ。`ScopesDisjoint` は、葉パスの重なり、status の接頭辞の重なり、`Delete` どうしの重なりを検査する。`Delete` と `Apply`・`Prune` の組は検査しない。
   - **status の協調更新。** status の入口には葉パス所有権が無い（[[0030]]）。同じ `unit` の status を複数の書き手が更新するときは、自分の欄だけを操作する `CheckThenPatchStatus` を使う。`unit-placement` が `Scheduled`・`Evicted` を、ノードの実行報告の側が `phase`・`assignedNode`・`restartCount`・`lastExitCode`・`Ready` を担当する。[[0038]] が許していた「他者の欄をそのまま保持した `UpdateStatus`」は使わない。全体を置き換える書き込みは、保持の誤りがそのまま他者の欄の上書きになるからである。
   - **依存。** 活性の依存は `workload → unit` の一方向で、`unit-placement` は `/sys/nodes/*` を読む。`/sys/nodes/*` はコントローラではなく環境である。非巡回であることは設計上の性質であり、コードは検査しない。モデルの側では [[0039]]・[[0046]] が扱う。
   - **`clustersim` での検証。** 2 つのコントローラを `core/sim/clustersim`（[[0032]]）に組み込み、通信の分断・遅延・クラッシュと再起動・CAS 版競合・`K201` の下で次を確かめる。(a) `InScope` の違反が 0 件。(b) `K201` を再試行しない。(c) CAS 版競合の下で収束する。(d) 同じシードの 100 回の実行で `TraceHash` が一致する。`TraceHash` は、コントローラが書いた内容と待ち時間を含める。本物の並行競合を作る試験は [[0046]] の検証ゲートと共有する。

6. **進捗は仮定として置く。Welder から採るものと、Nayutar が独自に足すものを分ける。**
   - Welder から採るのは 2 つの原則である。コントローラは自分のスコープの中にだけ要求を送る。版競合は check-then-update の抽象の中に隠し、版競合のときだけやり直す。コードと Verus のツールチェーンは取り込まない（[[0002]] 決定 6）。実装はクリーンルームで行い、Welder と Anvil のコードの本体を読まない。この方針は [[0038]] から引き継ぐ。
   - 次の 4 つは Nayutar 独自の拡張であり、論文の結果ではない。葉パス単位のスコープ（論文のスコープはオブジェクトの所有で定めてある）。その場の再試行の上限と作業キューへの再投入（論文のループには上限が無い）。結果不明と読み取りの失敗でも続くこと（論文のループが続くのは版競合のときだけである）。1 回目の読み取りにキャッシュを許すこと（論文の証明は、読み取りがその時点のクラスタの状態を読むことを前提にする）。
   - **進捗の仮定**は「再投入を含む試行の列のどれかが、書き込みに勝つか、更新は要らないと判定するか、fail-closed の誤りで終わる」である。CAS 版競合・結果不明・読み取りの失敗・予算超過は、列を終わらせない。これは論文の仮定「RoC ループは終了する」を、版競合に加えて結果不明と再投入でも続くループへ移したものである。この移し替えは、次の 2 つが成り立つことを前提にする。
     - 予算超過で終わる試行の列が、クラスタの状態を変えていない。結果不明で終わった試行が実際には書けていた場合、その試行は「勝った」と数える。決定 3 の「結果不明のあとの条件」がこれを支える。読めない文書の削除は例外である。索引のキーを何回かの `Txn` に分けて消すので、途中で版競合を返すと索引の一部が消えている（本体は変わらない。[[0026]] 決定 8）。
     - 再投入のあと、必ず最新の状態を読み直して計算し直す。
   - 上限とバックオフは、1 つのキーが作業者を占有することを防ぐ。版競合で負け続ける実行を排除する証明ではない。論文は、そうした実行が弱公平性でも強公平性でも排除できないと述べている。
   - Lean のモデルにこの仮定をどう置くかは、[[0046]] 決定 2 の (a) と決定 3 に従ってユーザーが決める。本 ADR の仮定は、モデルに置く仮定に対応する、Go の側の仮定である。

7. **実現の状態を次のとおり記録し、文書に限定を付ける。**
   - **実装してある。** 2 層の分離。クライアント境界の `InScope`。ワイヤの `KindCasConflict` の分離。5 つの入口の手順のうち、対象の読み直しと CAS の前提（初回作成を除く）。fail-closed の誤りを再試行しないこと。予算超過での再投入。2 つのコントローラのスコープの宣言。
   - **実装していない。** 決定 1 の境界試験の拡張と、外殻が核の出力をそのまま書くこと。決定 2 の深いコピーと、参照元の kind の宣言。決定 3 の初回作成の前提・再評価の範囲・結果不明の範囲と読み取りの失敗の類（[[0052]] に依る）・予算超過の誤りの包み方。決定 4 のバックオフ・結果不明と読み取りの失敗の再投入・再同期・残りの操作の実行・理由の記録。決定 5 の `TraceHash` の範囲。ノードの実行報告の側の status の書き手（`core/node` の後続の作業）。製品の実行系への配線（`core/controller` を呼ぶ製品コードは無い）。
   - 限定を付けるのは 2 か所である。`AGENTS.md` の実装済みの一覧のコントローラ SDK の行と、`core/controller/AGENTS.md` の外殻と RoC の説明（8〜10 行）。文面は「`InScope` はクライアント境界だけで強制する。初回作成の前提・結果不明の全入口での扱い・再同期は未実装（ADR 0051）。製品の実行系には配線していない」を基本とする。参照する ADR の番号も、本 ADR が accepted になったときに 0038 から 0051 に改める。`core/controller/AGENTS.md:7` の「1 対 1 照合」は [[0046]] 決定 4 が扱う。
   - 実装と、影響の節の検証ゲートの実行結果がそろった項目から、限定を外す。

## 根拠（調査結果・出典）

### 1. 引き継ぐ内部の不変条件

- `Objects` は、すべての書き込みを単一の CAS `Txn` で実行し、競合すると `&envelope.Error{Kind: envelope.ErrConflict, Path: "meta/revision"}` を返して再試行しない。`EntranceSpec` と `EntranceStatus` は `/own/` を共有しないが `o/` のキーを共有する（[[0030]] 決定 1）。
- ワイヤ層は、版競合を `KindCasConflict` に、kisage の意味的な衝突・`resource.ErrExists`・`tenant.ErrTerminating`・`tenant.ErrFenced` を `KindConflict` に写す。どちらも HTTP 409 である。`resource.IsTransientCASConflict` と `wire.IsCasConflict` は、型・種別・パス・コードで判定し、文字列を照合しない。
- 参照先の版の不一致と `/own/` キーの版の不一致は、どちらも `meta/revision` の `envelope.ErrConflict` になる。`Objects.Apply` は呼ばれるたびに参照先と `/own/` を読み直すので、読み直しのあとの再試行は通る（プローブで 2 回目の試行が通った）。

### 2. サーバ側に `InScope` の強制が無い

- `core/wire`・`core/resource`・`cmd` の非テストのコードに、`ControllerScope`・`InScope`・`ErrOutOfScope` への参照は無い（grep で 0 件）。
- `Objects.resolveOwnership`（`core/resource/objects.go:93-126`）は、`ScopeResolver` が無いとき `ownership.RootScope(ownership.PermRegular)` を返す。resolver を定義して渡す非テストのコードは `core/sim/clustersim/sim.go:571` だけである。`core/wire` は `Config` で受け取ったものを渡すだけで（`core/wire/handler.go:569`）、それを構成する製品コードは無い。
- ワイヤ層の `authenticateRequest`（`handler.go:325-329`）は、`Authenticate` が無いとき既定の主体を返す。テナントは要求の URL から取る（`handler.go:558-569`）。`core/store/AGENTS.md` は、ビューが権限の境界ではないと書く。
- `Objects` を直接呼ぶプローブで、主担当でない `secret` の `Get`、主体なしの `PatchStatus`、`secret` の `Delete` が、どれも誤りなしで通った。試験用の resolver を置いたときだけ、範囲外の葉への `Apply` が `K401` で拒否された。
- `NewScopedClient` と `Scope()` は記述子を浅くコピーする（`core/controller/roc.go:264,277`）。`c.Scope().PrimaryKinds[0]` を書き換えると、拒否されていた `secret` の `List` が通った。

### 3. 失敗の分類と再投入

- `ClassifyWriteError`（`roc.go:40-51`）は、`K502` を再読込に、版競合を再試行に回し、残りを fail-closed にする。既定の分岐は fail-closed である。`ErrOutOfScope`・`tenant.ErrFenced`・`store.ErrTooLarge`・`store.ErrInvalidArgument` を包んだ誤りは、どれも fail-closed に分類された。
- `K502` になる誤りの範囲は [[0052]] の根拠の節 1 にある。`UpdateStatus`・`PatchStatus`・`Delete` の期限切れと、etcd の `Unavailable` 系の誤りは、今は fail-closed に分類される。fail-closed に落ちても同じ書き込みは送り直されない（`roc.go:668-672`）。失うのは活性である。
- 5 つの入口はどれも `handleWriteError` を通り、`attempt >= c.maxRetries` で必ず抜ける（`roc.go:673`）。上限は入口の呼び出しごとに数える。予算超過の誤りは原因を `%v` で包むので、原因を `errors.Is` で辿れない（`roc.go:674`）。
- `runWorker`（`core/controller/runner.go:250-275`）が再投入するのは `ErrConflictBudgetExhausted` だけである。待ち時間は既定 20 ms で、回数によって伸びない（`runner.go:19,268`）。再同期の処理は無い。
- 仮想時間 10 秒のあいだに reconcile が呼ばれた回数は、予算超過で 4 回、期限切れで 1 回、転送の誤りで 1 回だった。
- `CheckThenPatchStatus` は、呼び出し側が書いた `meta/revision` の `OpTest` を捨てて先頭の 1 本に置き換える（`roc.go:600-605`）。

### 4. 初回作成、再評価の範囲、1 件の `K201`

- 初回作成の窓と、相手の主体ごとのプローブの結果は、[[0052]] の根拠の節 3 にある。同じ主体が先に作ると、`compute` の呼び出し 1 回で相手の内容が上書きされた。
- 今の `CheckThenApply` は、呼び出し側がスナップショットを渡さないとき 1 回目もストアを読む（`roc.go:399-410`）。コードの窓はストアの読み取り 2 回のあいだである。1 回目をキャッシュから読むと、窓はキャッシュの遅れの分まで広がる。
- workload の status の `compute`（`roc.go:815-828`）が `latest` から見るのは世代と現在の status だけである。書く値は、reconcile の最初に取ったユニットの一覧から計算してある。最初の `UpdateStatus` の直前に、ユニットを `running` にし、workload のラベルだけを変えて CAS 版競合を起こすと、再試行は `readyUnits=0` を書いた。そのときユニットは `running` だった。これは他の書き手の更新を上書きする問題ではなく、古い入力から値を導く問題である。
- `unit-placement` の外殻は、`compute` の中で `latest` に対して純粋な核を回し直す（`roc.go:871-889`）。決定 3 の「再評価の範囲」は、この形を対象以外の入力にも広げる。
- 外殻は `Apply`・`Prune` で、核が返した `act.Spec` を使わずに同じ式で計算し直す（`roc.go:742-748`）。12 通りの入力で値は一致した。
- 他の主体が所有するユニット 1 つが `K201` を返すと、`ExecuteWorkloadReconcile` は最初の誤りで戻る（`roc.go:773-775`）。3 つ作るはずのユニットは 1 つのままで、workload の status は書かれなかった。
- workload の status は、`condition/UnitsReconciled {state = .false, reason = "UnitOwnershipConflict"}` の `PatchStatus` を受け付けた。自由文の `reason` は形の誤りで拒否された。条件の文法は封筒のスキーマが決める（[[0025]] 決定 8）。
- 外殻が別の書き込みで足した条件は、次のパスで消える。`workload` の status の一致の判定は条件の数も比べ（`core/controller/workload.go:252-253`）、`UpdateStatus` は status 全体を置き換える。収束した `workload` に `PatchStatus` で条件を足してもう 1 パス回すと、status が書き直され（リビジョンが 7 から 8）、足した条件は消えていた。収束した状態で何も足さずに回したパスは、何も書かなかった。
- `unit-placement` の `ScopedClient` で `status/condition/PlacementFailed` を `PatchStatus` すると `ErrOutOfScope` で拒否された。`status/condition/Scheduled` は通った。
- `Objects` の書き込みの入口が `Txn` の前に行う読み取りの誤りは、外殻の読み取りの誤りと同じ値で返り、今は fail-closed に分類される（[[0052]] の根拠の節 1）。
- `ReconcilePlacement` は、配置の `Apply` と `Scheduled = .true` の `PatchStatus` を同時に返す（`core/controller/placement.go:38-56,99-105`）。後者は前者の成功を前提にしている。
- `unit-placement` の外殻は、回し直した核の出力から同じ種類の最初の操作を書き、無ければ書かない（`roc.go:883-888,906-910,929-933`）。

### 5. 外部資料

- **Welder**（Zhizhen Cathy Cai, Nikhil Date, Jiawei Tyler Gu, Cody Rivera, Tej Chajed, Oded Padon, Tianyin Xu, Xudong Sun, "Welder: Compositional Liveness Verification of Cluster Control Planes", SOSP '26, pp. 713–729, DOI `10.1145/3830418.3843868`, https://cathy-cai.page/pubs/welder26.pdf ）。レビューのサブエージェントが PDF の全文（17 頁）を読んだ。
  - 仕様 CORE は `M_S ⊨ ((R_S ∧ D_S) ⇒ ESR_S) ∧ G_S` である（§3.3 式 (3)）。`R` と `G` は要求中心の rely-guarantee で、常時の条件である（§3.2 式 (2)）。"The rely assumes that other controllers never send requests within the scope of S, and the guarantee promises that controllers in S only send requests within their scope."（§1）
  - `R` と `G` は要求とクラスタの状態の上の述語である。Kubernetes 向けの具体化として、parent reference によるオブジェクトの所有と、所有権の移転の禁止で定める方法を示す（§3.2）。名前の規則による条件も使う。同じオブジェクトの別の部分を別のコントローラが更新する型を版競合の動機に挙げるが（§4.2）、フィールド単位のスコープは定義も検証もしていない。
  - 版競合で負け続ける実行について、"Such an unfair trace cannot be precluded by traditional fairness assumptions like TLA's weak fairness or strong fairness."（§1）と述べる。
  - Retry-on-Conflict のループ（Fig. 7）には上限が無い。版競合のときだけ続け、他の誤りはすぐ返す。仮定は "Our fairness assumption states that the RoC loop terminates"（§4.2）である。Anvil の「相手がいずれ更新をやめる」という仮定は、非現実的で合成できないとして退けている。
  - このループが check-then-update の抽象を精密化することの証明は、ループの中の読み取りがその時点のクラスタの状態を読むことを前提にする（§4.2）。"cache" と "informer" の語は本文に無い。
  - Retry-on-Conflict は、論文が挙げる 4 つの証明の課題のうち、オブジェクトの共有に対する技法である。論文の成果は、4 つのコントローラの合成が CORE を満たすことの Verus による機械検証である。
  - 合成規則 Compose-Dep は非巡回の活性の依存を対象にする（§8）。
  - 参照実装は https://github.com/anvil-verifier/anvil である。成果物評価を受けた版はタグ `artifact`（Zenodo `10.5281/zenodo.21763916`）で、`sosp26` ブランチはその 3 コミット先にある。LICENSE は MIT で、冒頭に "Copyright 2022 VMware, Inc." がある。クリーンルームで実装するため、コードの本体は読んでいない。
- **Anvil**（OSDI '24, https://www.usenix.org/system/files/osdi24-sun-xudong.pdf ）。ESR は `∀d. □(□desire(d) ⇒ ◇□match(d))` である（式 (1)）。
- **NDSS 2026**（Andong Chen, Ziyi Guo, Zhaoxuan Jin, Zhenyuan Li, Yan Chen, "Breaking the Bulkhead: Demystifying Cross-Namespace Reference Vulnerabilities in Kubernetes Operators", DOI `10.14722/ndss.2026.240761`, https://www.ndss-symposium.org/wp-content/uploads/2026-f761-paper.pdf ）。
  - Operator が利用者のリソースに書かれた参照を自分の権限で解決するために、namespace の隔離を越える脆弱性を示す。原因を、宣言したスコープと実装のスコープの不一致とする。
  - 緩和策（§VI）は 3 つである。信頼できない利用者どうしでクラスタを共有しない。スコープを整合させる。Validating Admission Webhook と SubjectAccessReview で、要求者が参照先に権限を持つかを検査する。最小権限では防げないと述べる。
  - 読み取りの範囲の制限は提案していない。論文の緩和策に当たるのは、[[0010]] の書き込み時の `Ref` 検査（[[0026]] の Cedar の認可）である。決定 2 の読み取りの境界は Nayutar 独自の多層防御であり、書き込み時の検査と組み合わせて初めて効く。その書き込み時の検査も、G0 では申告した主体に対して行う。
- **Kubernetes の Node authorizer**（https://kubernetes.io/docs/reference/access-authn-authz/node/ ）は、kubelet の読み取りを、そのノードに束縛された pod が参照する secret・configmap などに限る。決定 2 の読み取りの境界に最も近い先行例である。
- **kcp**（https://docs.kcp.io/kcp/v0.33/concepts/apis/exporting-apis/ 、kcp-dev/sdk の `apis/apis/v1alpha1`・`v1alpha2`）。`permissionClaims` の形は版で違う。v0.27 以前の v1alpha1 では、提供者が claim に `all: true` か `resourceSelector`（`name`・`namespace`）を書き、利用者は受け入れるか拒否する。v0.28.0（2025-07-28）で claim に `verbs` が入り v1alpha2 が導入された。v0.29.0（2025-12-02）から、利用者が `APIBinding` で `matchLabels`・`matchExpressions` を選べる。`Ref` で辿れる参照先に読み取りを限る境界は、kcp のどの版の機能でもなく、仕組みが違う。
- **etcd と Jepsen**。結果不明の一次資料は [[0052]] の根拠の節 1 にある。
- **Kubernetes の再試行の慣行**。
  - API の規約（https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/api-conventions.md ）は、競合のときは読み直してやり直すと定める。別々の欄を書く 2 つのクライアントが版で衝突する例もここにある。
  - client-go の `retry.RetryOnConflict`（v0.37.3）は `IsConflict` の誤りだけを再試行し、"you need to refetch it on every try" と書く。`DefaultRetry` の `Steps: 5` は試行の総数である。
  - apimachinery（v0.37.3）では、Server-Side Apply の所有者の競合も 409・`Reason: Conflict` で、`IsConflict` が真になる。`KindCasConflict` を分ける決定は、上流より厳しい。
  - controller-runtime（v0.25.3）は、reconcile が誤りを返したキーを指数バックオフで再投入する。`TerminalError` は除く。
  - Kubernetes v1.36 は、古いキャッシュにもとづく誤った動作への対策（KEP-5647、Beta で既定有効）として、自分が書いた版をキャッシュが観測するまで動かない方式を入れた（https://kubernetes.io/blog/2026/04/28/kubernetes-v1-36-staleness-mitigation-for-controllers/ ）。

### 6. 試験が固定していないもの

- `CheckThenPrune`・`CheckThenUpdateStatus`・`CheckThenPatchStatus`・`CheckThenDelete` で、どの誤りも CAS 版競合として再試行させる変異を入れても、リポジトリの全試験が通った。非再試行を確かめる試験は `CheckThenApply` にしか無い。
- 再投入の分岐を消す変異を入れても、`core/controller` と `core/sim/clustersim` の全試験が通った。
- 再試行の上限を 5 から 50 にしても全試験が通った。1 にすると落ちる。
- バックオフが実行ごとに違う待ち時間を返す変異を入れても、同じシード 100 回の `TraceHash` の試験が通った。`TraceHash` が覆うのは試験の中の記録だけで、書いた内容・`Delete`・待ち時間を含まない。
- `CheckThenPrune` は、clustersim を含めても一度も実行されない（`core/controller` のカバレッジは全体で 71.5%）。
- etcd タグのついた試験に、`core/controller` の RoC や `casConflict` を通すものは無い。
- `InScope` の否定試験に、テナントを越える書き込み・許可の無い kind への書き込み・watch の検査が無い。ワイヤ層に `K202`・`K204`・`tenant.ErrFenced` の試験が無い。
- `core/boundaries_test.go` は、調整核のファイルに `sync.Mutex`・ゴルーチン・`core/store` の参照を足しても通る。
- clustersim の CAS 版競合は、試験の中の `Backend` が返す定型の誤りである。分断で落ちた書き込みは 1 件で、「確定したが応答が失われた」書き込みは作っていない。

### 7. 細部

- `core/controller` を import する非テストのコードは無い。`Controller.Run` を呼ぶのは `core/controller/controller_test.go:890,894,1073` だけである。
- ノードの実行報告の側の status の書き手は、`core/node`・`core/work`・`cmd` の非テストのコードに無い。
- `ScopesDisjoint` は、`Delete` どうしの組を非交でないと判定し、`Delete` と `Apply`・`Prune` の組を検査から外す（`core/controller/scope.go:412-417`）。`workload` の `PrimaryKinds` は `unit` を含む（`scope.go:486`）。参照元の検査は、参照元が主担当の kind であることだけを見る（`scope.go:339-342`）。管理者が作った `unit` が `spec/refs` で指す secret を、`workload` の `ScopedClient` は参照先として読めた。`Backend` に、参照先から参照元を列挙する操作は無い（`roc.go:68-79`。`HasBackRef` は 1 組の有無を返す）。
- 「空の spec の `Prune` がスコープの穴になる」という指摘は、所有した状態で測り直すと成り立たなかった。`workload` の空の `Prune` はスキーマが拒否し、`unit-placement` の空の `Prune` は自分の `spec/placement` だけを消す。
- [[0038]] の「`K201`–`K206`」は `K201`・`K202`・`K203`・`K204`・`K206` を指していた。`K205` は kisage のファイル版の診断で、API サーバ版では到達しない（[[0030]] 決定 2）。

### 実行記録（2026-11-28）

- 主担当が、リポジトリの複製の上で次を再実行した。サーバ側の検査が無いことのプローブ。`ControllerScope` の書き換えのプローブ。初回作成の競合のプローブ（主体 3 通り）。失敗の分類のプローブ（期限切れ 4 入口と etcd の誤り 3 種）。Runner の再投入の回数。古いユニット一覧からの status の書き込み。変異 4 種（4 入口の再試行化・再投入の削除・`TraceHash` の感度・上限 50）。
- 主担当が、レビューのサブエージェントのプローブを再実行した（2026-11-29）。足した条件が次のパスで消えること。`unit-placement` の条件型のスコープ。管理者が作った `unit` 経由の参照先の読み取り。`Txn` の前の読み取りの誤りの分類。
- 主担当が、リポジトリの上で grep を実行した。`core/controller` の非テストの import 元、`DecideRetry` と `ClassifyWriteError` の呼び出し元、サーバ側の `InScope` への参照である。
- サブエージェントが実行し、主担当は再実行していないもの。
  - `go test ./core/controller/ ./core/resource/ ./core/wire/ ./core/sim/clustersim/`（通る）、`-race`、`-count=20`、カバレッジ。
  - `go test -tags drt ./core/drt/...` の `esr` スイート（1000 件が通る）。
  - `go test -tags etcd ./core/resource/ ./core/wire/`（46 件が通る。そのうち etcd v3.6.16 の 3 メンバーを使うのは `TestEtcdObjects` と `TestEtcdWireHTTP2` の 2 つで、サブテストは 14 件である）。
  - 1 件の `K201`・空の `Prune`・外殻の再計算・参照先の版競合・失敗の理由の条件・未適用の誤りの分類のプローブ。境界試験の変異。分断で落ちた書き込みの計装。
- 外部資料は、レビューのサブエージェントが一次資料を直接取得して読んだ。Welder と Anvil と NDSS は PDF の全文、Go のソースはリリースタグで固定した版である。

### 確かめていない範囲

- 実 etcd の上での RoC。
- ワイヤ越しのコントローラの経路。`Backend` の実装が無いので測る対象が無い。
- 上限の変異を `esr` DRT が検出するか。
- ACM Digital Library のページ（取得できなかった。書誌は Crossref で確かめた）。
- [[0039]] のモデルが版競合をどう扱うかは、[[0046]] の記述に依った。本 ADR のために Lean のモデルを読み直してはいない。
- `Run` に別のテナントのキャッシュを渡したときに watch の検査が何を通すか（コードを読んだだけである）。

## 検討した代替案

[[0038]] が退けた 4 つの案は、本 ADR でも退ける。理由は変わらない。

- **409 のまま、誤りの文字列や `code` の有無で再試行を判定する**：`resource.ErrExists`・`tenant.ErrTerminating`・`tenant.ErrFenced` も `code` を持たない 409 なので、誤って再試行する。
- **再試行を `Objects` の中に埋め込む**：`Objects` は呼び出し側の判定を知らない。古い意図のまま書き直すと、他の書き手の更新を上書きする。
- **status を別のキーに分けて版競合を無くす**：キー空間・封筒・watch キャッシュ・ワイヤ層を横断して壊す。`EntranceSpec` どうしの競合と参照先の版の競合は残る。
- **`InScope` を証明の上の仮定にだけ置き、Go では検査しない**：Go の実装は証明しないので、実装の誤りで範囲外に書いても気付けない。

本 ADR で新たに検討した案は次のとおりである。

- **[[0038]] を置き換えず、訂正と条件だけを定める ADR にする**：[[0046]] と同じ形で、書く量が少ない。しかし初回作成の規則・再評価の範囲・進捗の仮定は、[[0038]] の規定そのものを変える。`AGENTS.md` は、accepted の決定の変更を `supersedes` で行うと定める。「[[0038]] をこう読み替える」という ADR を足すと、有効な契約が 2 つの文書に分かれ、`docdag query --binding` で 1 つに決まらない。
- **G0 でサーバ境界の強制を実装する**：[[0038]] の文面を満たせる。しかし G0 には認証が無く、主体は呼び出し側の申告である。申告にもとづいてスコープを当てても、別の主体を名乗る書き手を止められない。強制の見かけだけが残る。認証と合わせて決める。
- **fail-closed の誤りも指数バックオフで再投入する**：controller-runtime の既定に近く、実装が単純になる。しかし `K201` や `K401` は読み直しても解消しない。待ち時間の上限に張り付いたまま回り続ける。外からの修復のあとの回復は再同期に任せる。
- **再試行の上限を外し、Welder と同じ上限の無いループにする**：論文の仮定とそのまま一致する。しかし 1 つのキーが作業者を占有し続けうる。上限つきの再試行と再投入の組に置き、進捗の仮定を決定 6 で明示する。
- **進捗を証明として主張する**：[[0038]] の書き方に近い。しかし論文自身が、版競合で負け続ける実行は公平性の仮定では排除できないと述べ、終了を仮定に置いている。Go の実装は証明しない。
- **「更新は要らない」の判定だけ、ストアからの整合した読み取りにする**：古いキャッシュにもとづく誤った判定が無くなり、論文の証明の前提に合う。しかし何も変わっていないときにも毎回ストアを読むことになり、watch キャッシュ（[[0023]]）を置いた意味が薄れる。再同期で直す方を採り、G1 で負荷の下の遅れを測る。
- **自分が書いた版をキャッシュが観測するまで動かない（KEP-5647 の方式）**：自分の書き込みを見落とす古さを確実に除ける。しかし除けるのは自分の書き込みについての古さだけで、他の書き手の更新の古さは残る。キーごとに書いた版を覚える状態も増える。G1 で遅れを測ったあとに、必要なら後続の ADR で足す。
- **再試行のとき、対象だけを読み直す（[[0038]] のまま）**：読み取りが少ない。しかし対象以外の入力から導いた値は、最初のスナップショットのままになる。再試行は「読み直してやり直す」ためのものなので、書く値が依存する入力を読み直す。
- **`workload` の読み取りを子の `unit` だけに絞る**：[[0038]] の文面どおりで、範囲が最も狭い。しかし子を列挙するには kind の一覧を読むか、逆参照索引から参照元を列挙する操作を `Backend` に足す必要がある。kind 全体を主担当とし、代わりに `unit` を参照元の kind から外す。他の主体が作った `unit` を通して、その `Ref` 先まで読めることを防ぐためである。
- **失敗の理由を、外殻が別の `PatchStatus` で status に足す**：核を変えずに済む。しかし `workload` の status は核の出力で全体を置き換えるので、足した条件は次のパスで消える。fail-closed が続くあいだ、消すのと足すのが毎回起きる。核の出力として計算する。
- **失敗の理由を status に記録しない**：核の入力が増えず、モデルに影響しない。しかし fail-closed で止まったキーは再投入されないので、止まっていることがクラスタの外からしか分からなくなる。記録を採り、核の入力をモデルにどう入れるかはユーザーの判断に残す。

## 影響とトレードオフ

- **得るもの**
  - 有効なコントローラ SDK の契約が 1 つの文書に戻る。
  - 後続の設計が、サーバ側で強制されていない境界に寄りかからない。認証の ADR が満たすべき条件が (a)〜(d) として残る。
  - 結果不明と読み取りの失敗で終わったキーが、次のイベントを待たずに進む。fail-closed で止まったキーにも、再同期という進む経路ができる。
  - 初回作成が、対象の有無について、作成か版競合のどちらかになる。
  - 論文の結果と Nayutar 独自の拡張の境目が、一次資料の節と頁で裏づけられる。
  - 契約の各項目に、壊すと落ちる試験が付く。
- **失うもの**
  - 「サーバ境界でも強制する」と言えるのは、認証の ADR のあとになる。
  - [[0038]] を引く文書と ADR（[[0039]]・[[0041]]・[[0046]]・`AGENTS.md`）は、本 ADR が accepted になったあと、参照先が置き換わったものとして読むことになる。accepted の ADR の本文は書き換えない。
  - Runner に、バックオフの状態・再同期の計時・結合した誤りの扱いが増える。
  - 再試行のたびに対象以外の入力も読み直すので、競合のときの読み取りが増える。
  - 1 回の reconcile の試行の上限は、操作の数に比例する（6N 回）。
- **引き受けるリスク**
  - 進捗は仮定であり、証明ではない。2 つのコントローラが互いの版を無効にし続ける実行は、再投入を足しても原理的には残る。clustersim の本物の競合の試験で経験的に確かめ、G1 で負荷の下の収束の遅れを測る。
  - 再同期の間隔が短いと、止まったキーの空回りが増える。長いと、外からの修復のあとの回復と、古いキャッシュにもとづく判定の修復が遅れる。
  - クライアント境界の検査は、協調的なコードの誤りしか止めない。認証の ADR が入るまで、範囲外への書き込みを止めるのは、葉パス所有権（resolver を構成したとき）と入口の分離だけである。
  - 実体の重なりは排除しない。止まった実体の遅れた書き込みは CAS が止めるが、2 つの実体が同時に reconcile を走らせる状況は前提の外にある。
  - 失敗の理由を status に書くと、書き込みが 1 回増える。同じ内容を書かない判定を誤ると、書き換えの連鎖になる。
  - 限定の文面が、実装の前に文書から消されるおそれがある。限定を外すのは、検証ゲートの実行結果を示したときだけとする。
- **採択の手順**（本 ADR を accepted にするときに、ユーザーが行うもの）
  - [[0052]] を、同じ変更か先の変更で accepted にする。本 ADR の決定 3 と決定 4 は [[0052]] に依る。
  - [[0046]] 決定 3 の「既存オブジェクトへの作成で `applyWorkloadAction` が `none` を返す場合は、CAS 版競合ではなく fail-closed の類にする」を、「CAS 版競合の類のままとし、読み直して判断をやり直す遷移につなぐ」に改める。[[0046]] が先に accepted になっていたら、この行を改める ADR を起票する。逆に [[0046]] の側を残すなら、[[0052]] 決定 3 が既存のときに返す誤りを `resource.ErrExists` に改め、本 ADR の決定 3 の初回作成を fail-closed と再同期に任せる形に直す。
  - 本 ADR の frontmatter に `supersedes: ["0038"]` と、次の `retracts` を足す。`retracts` は、accepted の ADR の行を変えずに型つきの辺を取り下げる DocDag の仕組みで、宣言した ADR が accepted になったときに効く。

    ```yaml
    retracts:
      - {from: "0039", edge: depends-on, to: "0038"}
      - {from: "0041", edge: depends-on, to: "0038"}
    ```

  - [[0038]] の `status` を `superseded` にする。
  - [[0046]] が proposed のままなら、その `depends-on` の `"0038"` を `"0051"` に改める。先に accepted になっていたら、`retracts` に `{from: "0046", edge: depends-on, to: "0038"}` を足す。
  - この形（本 ADR が accepted、[[0038]] が superseded、[[0046]] の `depends-on` が 0051）は、ADR の複製の上で `docdag validate` と `docdag lint --strict` が通ることを確かめた（2026-11-29）。[[0039]] と [[0041]] から本 ADR への型つきの辺は作れない。両者の本文の `[[0038]]` は、`docdag resolve 0038` が本 ADR に解決する。
- **今後の検証ゲート**（実装するときに通すもの）
  - 5 つの入口それぞれで、fail-closed の誤りが 0 回の再試行で返る試験。入口ごとに再試行化の変異を入れると落ちること。
  - 結果不明のあと、同じ書き込みを送り直さず、読み直して `compute` を評価する試験。各コントローラの `compute` が、自分の書き終えた状態を「更新は要らない」と判定する試験。
  - 上限の値を固定する試験。5 を 50 にする変異で落ちること。予算超過の誤りから原因を `errors.Is` で辿れること。
  - 初回作成の試験。同じ主体が先に作ったとき、上書きせず版競合になり、読み直しに戻ること。
  - 再試行が、読み直した入力から計算した値を書くこと。
  - Runner の試験。再投入の分岐を消す変異で落ちること。バックオフが伸びて上限で止まること。fail-closed の誤りを再投入しないこと。再同期で、fail-closed で止まったキーが修復のあとに進むこと。
  - 1 件の `K201` のあとも残りの操作が実行され、理由が主対象の status に記録されること。同じ状態で 2 度 reconcile しても、2 度目は書かないこと。
  - `CheckThenPrune` を実行する試験。
  - `ControllerScope` の深いコピーの試験。調整核のゴルーチン・`sync`・ストアへの依存を落とす境界試験。
  - `InScope` の否定試験に、テナントを越える書き込み・許可の無い kind への書き込み・watch の検査を足すこと。ワイヤ層に `K202`・`K204`・`tenant.ErrFenced` の試験を足し、種別も検査すること。
  - `go test -tags etcd` で、実 etcd の上の RoC と `casConflict` を通す試験。
  - `core/sim/clustersim` で、確定したが応答が失われた書き込みを作る分断の試験。`TraceHash` にコントローラの書いた内容と待ち時間を含めること。本物の並行競合の試験は [[0046]] の検証ゲートと共有する。
  - `go test -tags drt ./core/drt` の `esr` スイート。
  - 読み取りの失敗の試験。入口の中の読み取りの誤りと、外殻の読み取りの誤りが、どちらも再投入されること。期限が切れた文脈での結果不明が、再投入されること。
  - 再評価の試験。回し直した核の出力に同じ対象への同じ種類の操作が無いとき、何も書かずに終わること。
  - 理由の記録の試験。fail-closed が続くあいだ、2 度目以降のパスが status を書かないこと。`unit-placement` が `condition/Scheduled` の外に書かないこと。
  - 参照元の kind の試験。他の主体が作った `unit` の `Ref` 先を、`workload` の `ScopedClient` が読めないこと。
  - G2 で、NDSS 2026 の攻撃の翻案をすべて拒否することの検証（[[0010]]）。[[0038]] から引き継ぐ。
  - `docdag validate && docdag lint --strict`。

## 関連ADR

- [[0038]]：本 ADR が置き換える。2 層の分離・クライアント側の `InScope`・エラー種別の分離・非再試行の境界・2 つのコントローラのスコープは引き継ぐ。
- [[0002]]：Welder のコードを取り込まない方針（決定 6）を定める。
- [[0003]]・[[0017]]：Welder の 2 原則を取り込む方針と、その具体化をコントローラ SDK の ADR に送った決定を定める。
- [[0004]]：単一の CAS `Txn` を提供するストア契約を定める。
- [[0007]]・[[0023]]：外殻が購読する watch キャッシュと、`410 Gone` の境界を定める。
- [[0010]]・[[0026]]：書き込み時の `Ref` 検査・逆参照索引・コントローラの読み取りの制限（[[0010]] 決定 7）を定める。
- [[0013]]・[[0030]]：葉パス所有権・`ownership.Scope`・kisage の診断コード・`ScopeResolver` を定める。
- [[0015]]・[[0032]]：外部作用の 4 インターフェースと `core/sim/clustersim` を定める。
- [[0020]]・[[0025]]：エラーで返った `Txn` を結果不明として扱うことと、封筒の核を定める。
- [[0029]]：ワイヤ層と `error.schema.lkal` を定める。
- [[0037]]：本 SDK が駆動する `workload`・`unit` の種別を定める。
- [[0052]]：`Objects` の書き込みが返す誤りの拡張（全入口の結果不明、対象が無いときの版競合、作成専用の `Apply` の前提）を定める。本 ADR の決定 3 の前提である。
- [[0039]]・[[0046]]：本 SDK の契約を抽象状態機械として形式化した ESR と CORE の証明と、その主張の範囲の訂正を定める。`DecideRetry` と本番の判定の関係、DRT の照合範囲、clustersim の並行競合は [[0046]] が扱う。
- [[0042]]：Lean のモデルを含む、主張の推移的 import 閉包の保護を定める。
- [[0041]]・[[0048]]：本 SDK で駆動するコントローラを Kubernetes と突き合わせる差分オラクルと、その実装済み扱いの取り下げを定める。
