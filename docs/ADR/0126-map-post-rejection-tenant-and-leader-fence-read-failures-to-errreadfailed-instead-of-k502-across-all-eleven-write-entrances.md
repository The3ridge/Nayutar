---
title: 比較失敗後のテナント・リーダフェンス再読込障害を全 11 書き込み入口で K502 から除外し ErrReadFailed（コードなし 503）へ統一する
status: accepted
date: 2026-12-10
depends-on: ["0022", "0051", "0052", "0094", "0106", "0110"]
---

# 0126: 比較失敗後のテナント・リーダフェンス再読込障害を全 11 書き込み入口で K502 から除外し ErrReadFailed（コードなし 503）へ統一する

## コンテキスト

`core/wire.Handler.openWriteObjects`（`core/wire/handler.go:791-815`）は、リーダ選出対象の書き込み要求に対して `Objects` → `tenant.view` → `leader.Fenced` → `Store` の順に 2 重の `ModRev` 比較フェンスを重ねて実行する。`core/store.Store.Txn` 契約（`core/store/store.go:134-139`）により、比較が 1 つでも成り立たず `(ok == false, rev, err == nil)` が返ったトランザクションはストア状態を一切変更していない（未適用が確定している）。

しかし、この比較失敗の直後にどの比較条件が落ちたかを切り分けるための定足数読み取り（`Get(..., 0)`）がストア障害で失敗したときの扱いに、次の 2 つの不整合が残っている。

1. **テナントフェンス再読込障害が `K502`（結果不明）へ誤分類される非対称性**：
   - `leader.Fenced.Txn`（`core/leader/fence.go:139-143`）は内側 `Txn` が `(false, rev, nil)` を返した直後に `/sys/leaders/<role>/term` を定足数読み取りし（`Fenced.verify`、`fence.go:82-101`）、読み取り自体が失敗した場合は `leader.ErrFenceReadFailed`（`fence.go:23, 88`）を返す。これは `Objects.mapTxnErr`（`core/resource/objects.go:1697`）で `K502` から除外され、`wire.mapBackendError`（`core/wire/errors.go:541-547`）でコードなし HTTP `503` へ写像される（[[0110]] 決定 3.3）。
   - `Objects.Create`（`core/resource/objects.go:650-656`）も同様に、比較失敗後の対象キー `Get` が失敗した場合は `K502` ではなく `resource.ErrReadFailed`（コードなし HTTP `503`）を返す（`core/resource/objects_adr0052_test.go:696-719`）。
   - 一方、`tenant.view.Txn`（`core/store/tenant/tenant.go:104-118`）は内側 `Txn`（リーダフェンス有効時は `Fenced.Txn` が `f.verify` 通過・`f.rejected = true` 記録済みで返した `(false, rev, nil)`）の後に `/sys/tenants/<tenant>` を定足数読み取りするが、その `Get` が `store.ErrNotFound` 以外の誤りで失敗すると **`tenant.go:113` で生のストア誤りを無ラップのまま返す**。これを受けた全 11 書き込み入口の `Objects.mapTxnErr`（`core/resource/objects.go:1692-1710`）は除外一覧に該当しないため `ownership.CodeIndeterminateOutcome`（**`K502`**、HTTP `503` `code = "K502"`）へ包み、`Fenced.Settle`（`fence.go:73`）も `f.rejected == true` のためそのまま透過する。さらに、もしその `Get` が `store.ErrTooLarge` や `store.ErrInvalidArgument` を返した場合は `mapTxnErr` が読み取り障害を `413` / `400` と誤分類しうる。
2. **`leader.ErrFenceReadFailed` のインプロセス `ErrReadFailed` 不一致と [[0094]] / [[0106]] との条項未同期**：
   - [[0110]] 決定 3.3 はリーダフェンス再読込障害に対して「すでに `Txn` が未適用と確定しているため `K502` ではなく **`resource.ErrReadFailed`（コードなし `503`）** を返す」と定めている。ところが現行の `Objects.mapTxnErr`（`core/resource/objects.go:1697`）は `leader.ErrFenceReadFailed` を `resource.ErrReadFailed` で包まず透過している。HTTP ワイヤ経由では `core/wire/errors.go:541-547` が個別分岐でコードなし `503` へ写像するため `controller.IsReadFailure` が真になる一方、インプロセス呼び出しでは `controller.IsReadFailure`（`core/controller/roc.go:153-254`）が `resource.ErrReadFailed` を検出できず `ShouldRequeueError` が偽となり、一過性の読み取り障害を恒久 fail-closed として扱う乖離がある。
   - また、[[0052]] 決定 1 は「列挙した 3 除外（`store.ErrTooLarge`・`store.ErrInvalidArgument`・`tenant.ErrFenced`）以外で未適用と分かる誤りを見つけても、除外に足すのは新しい ADR による。列挙に無い誤りは結果不明に倒す」と定めており、[[0094]] 決定 1.4・決定 7.2 および [[0106]] 決定 4.2 も全 11 書き込み入口に対してこの 3 除外の文面を維持している。[[0110]] 決定 3.4 は [[0052]] 決定 1 への `leader.ErrStaleTerm` 追加のみを明記し、テナントフェンス再読込障害や [[0094]]・[[0106]] の条項文面は未改定である。

確定済み ADR（[[0022]]・[[0051]]・[[0052]]・[[0094]]・[[0106]]・[[0110]]）の既存本文は書き換えられないため、本 ADR で条項単位の改定を先に確定する。

## 決定

### 1. `tenant.ErrFenceReadFailed` 番兵の新設と `tenant.view.Txn` 契約の明確化（[[0022]] 決定 8 の補完）

1. `core/store/tenant`（`core/store/tenant/registry.go:54-56`）に、比較失敗後のテナント登録キー定足数読み取り失敗を表す番兵エラー **`ErrFenceReadFailed`**（`errors.New("tenant: fence read failed")`）を追加する。
2. `tenant.view.Txn`（`core/store/tenant/tenant.go:104-119`）は、内側ストアの `v.inner.Txn` が **`ok == false` かつ `err == nil`** を返したあとに実行する `v.inner.Get(ctx, v.fenceKey, 0)` が失敗した場合の返り値を次のとおり固定する：
   - `errors.Is(err, store.ErrNotFound)` のとき：現行どおり `fmt.Errorf("%w: %s", ErrFenced, v.fenceKey)` を返す（テナント削除によるフェンス成立）。
   - 上記以外の任意の誤り（タイムアウト・過半数喪失・`context.Canceled` 等）のとき：**`fmt.Errorf("%w: %s: %w", ErrFenceReadFailed, v.fenceKey, err)`** を返す。
3. **内側 `v.inner.Txn` 自身が `err != nil` を返した場合（`tenant.go:105-107`）は、`ErrFenceReadFailed` で決して包まず、そのまま呼び出し元へ返す。** これにより `tenant.ErrFenceReadFailed` は「内側 `Txn` が `(false, rev, nil)` で未適用を確定した直後の読み取り障害」のみを表す不変条件を型水準で維持する。
4. `core/store/tenant` は `core/resource` へ依存せず、レイヤ境界（`core/store/tenant` → `core/resource` → `core/wire`）を保つ。

### 2. 全 11 書き込み入口における `K502` 未適用除外表の正規化と `ErrReadFailed` 統一（[[0052]]・[[0094]]・[[0106]]・[[0110]] の条項単位改定）

[[0052]] 決定 1、[[0094]] 決定 1.4・決定 7.2、[[0106]] 決定 4.2、および [[0110]] 決定 3.3・決定 3.4 の既存本文は書き換えず、`depends-on` による条項単位の改定として、全 11 書き込み入口（`Create`・`Update`・`Patch`・`Delete`・`Apply`・`ApplyExact`・`Prune`・`Adopt`・`Release`・`UpdateStatus`・`PatchStatus`）の `Objects.mapTxnErr`（`core/resource/objects.go:1692-1714`）における未適用除外一覧と判定優先順を次の **5 類** へ確定する。

| 優先順 | 対象誤り（`errors.Is`） | 未適用の根拠 | `Objects.mapTxnErr` の返り値 | HTTP/2 ワイヤ写像 |
| --- | --- | --- | --- | --- |
| 1 | `leader.ErrStaleTerm` | 内側 `Txn` の `(false, rev, nil)` 後の `term` 確認で失効確定（[[0110]] 決定 3.3・3.4） | `fmt.Errorf("%s: %w", op, err)`（透過） | `412 Precondition Failed`（`kind = .staleTerm`、`code` なし） |
| 2 | `tenant.ErrFenced` | 内側 `Txn` の `(false, rev, nil)` 後のテナント登録確認で変更・削除確定（[[0022]] 決定 8・[[0052]] 決定 1） | `fmt.Errorf("%s: %w", op, err)`（透過） | `409 Conflict`（`kind = .conflict`、`code` なし） |
| 3 | `tenant.ErrFenceReadFailed`・`leader.ErrFenceReadFailed` | 内側 `Txn` の `(false, rev, nil)` により未適用確定済みで、原因切り分け用の定足数 `Get` のみが失敗（決定 1・[[0110]] 決定 3.3） | **`fmt.Errorf("%w: %s: %w", ErrReadFailed, op, err)`**（`resource.ErrReadFailed` でラップし、元の番兵とストア原因を `%w` 連鎖で保持） | `503 Service Unavailable`（`kind = .unavailable`、**`code` なし**） |
| 4 | `store.ErrTooLarge`・`store.ErrInvalidArgument` | ストア契約が「何も変えない」と保証（`core/store/store.go:104-108, 118-120`、[[0052]] 決定 1） | `fmt.Errorf("%s: %w", op, err)`（透過） | `413 Too Large` / `400 Bad Request`（選出主体が降格済みなら `Fenced.Settle` が `412 staleTerm` へ置換） |
| 既定 | 上記以外のすべての `Txn` 誤り | 適用有無を判定不能（タイムアウト・`Unavailable`・リーダ切替・`context.Canceled` 等） | `&ownership.Error{Code: CodeIndeterminateOutcome, ..., Cause: err}`（**`K502`**） | `503 Service Unavailable`（`kind = .unavailable`、**`code = "K502"`**） |

1. **優先順 3 を優先順 4 より前に置く理由**：比較失敗後のフェンス定足数 `Get` が仮に `store.ErrTooLarge` や `store.ErrInvalidArgument` を返した場合でも、要求の拒否（`413` / `400`）ではなく読み取り障害（`resource.ErrReadFailed` → コードなし `503`）へ分類するためである（`Objects.readStored` の既存規則および `core/wire/errors_adr0052_test.go:51-62` と同一）。あわせて、`Objects.deleteScanningBackRefs`（`core/resource/objects.go:1819-1825`）の `store.ErrTooLarge` バッチ半減再試行も `tenant.ErrFenceReadFailed`・`leader.ErrFenceReadFailed` を除外し、フェンス再読込障害でバッチ半減ループに入らないことを保証する。
2. **`resource.ErrReadFailed` によるインプロセスとワイヤの完全統一**：`leader.ErrFenceReadFailed` と `tenant.ErrFenceReadFailed` の双方を `Objects.mapTxnErr` で `resource.ErrReadFailed` に包むことで、[[0110]] 決定 3.3 の文面（「`K502` ではなく `resource.ErrReadFailed`（コードなし `503`）を返す」）をインプロセス・HTTP ワイヤの双方で厳密に満たす。
3. **`Fenced.Settle` の不変条件と結果不明 `K502` の厳格維持**：
   - `leader.ErrFenceReadFailed` は `Objects.mapTxnErr` で `resource.ErrReadFailed` に包まれても `errors.Is(err, leader.ErrFenceReadFailed)` が真のまま保たれるため、`Fenced.Settle`（`core/leader/fence.go:73`）は追加の `f.verify` を行わずそのまま返す。
   - `tenant.ErrFenceReadFailed` は `Fenced.Txn` が `f.verify` 通過後に `f.rejected.Store(true)`（`fence.go:142`）を記録した後にのみ発生するため、`Fenced.Settle` は `f.rejected.Load() == true` によりそのまま返し、後続の交代で `412 staleTerm` へ誤上書きしない。
   - **未知の `Txn` 誤り（優先順「既定」）は引き続き無条件に `K502` とし、`Fenced.Txn` が `f.unknown.Store(true)`（`fence.go:130-132`）を立てた要求を `Fenced.Settle` が `412 staleTerm` へ書き換えてはならない。** 列挙に無い誤りを新たに除外へ加えるときは、引き続き新しい ADR を必須とする（[[0052]] 決定 1 維持）。

### 3. ワイヤ写像・コントローラ SDK 3 類分類・検証ゲート

1. **`core/wire.mapBackendError`（`core/wire/errors.go:528-547`）の優先順位**：
   - `leader.ErrStaleTerm` 判定（`:528-540`）の直後、`*ownership.Error` 判定（`:549`）および `store.ErrCompacted` / `ErrFutureRev` / `ErrTooLarge` / `ErrInvalidArgument` 判定（`:789-812`）より前に、`errors.Is(err, leader.ErrFenceReadFailed) || errors.Is(err, tenant.ErrFenceReadFailed)` をコードなし `503 KindUnavailable`（`Message: "store read unavailable"`、`Code: ""`）へ写像する。これにより `Objects.mapTxnErr` 経由でも、`tenant.view.Txn` の直接利用でも、内包されたストア誤り種別によらず一貫してコードなし `503` となる。
2. **`core/controller` 3 類分類の不変維持（[[0051]] 決定 3・4、[[0069]]）**：
   - `ClassifyWriteError`（`core/controller/roc.go:130-141`）の 3 類（`DispositionRetryCAS`・`DispositionReReadOnIndeterminate`・`DispositionFailClosed`）は増やさない。
   - `tenant.ErrFenceReadFailed`・`leader.ErrFenceReadFailed` はいずれも `Objects.mapTxnErr` で `resource.ErrReadFailed` に包まれ（ワイヤ上はコードなし `503`）、インプロセス・ワイヤの双方で `ClassifyWriteError == DispositionFailClosed`（その場 RoC 再試行 0 回）、`IsReadFailure == true`、`ShouldRequeueError == true`（`RunnerCore` の指数バックオフ再投入対象）、`failureReasonToken == ""`（status へ `"ReconcileFailed"` を誤記録しない）を満たす。
3. **検証ゲート（実装・試験で確認した合格条件）**：
   - `core/store/tenant` 単体・etcd 試験（`tenant_test.go`・`tenant_etcd_test.go`）：比較失敗（`ok == false, err == nil`）後の `v.inner.Get(ctx, v.fenceKey, 0)` 失敗が `tenant.ErrFenceReadFailed` と元原因を包むこと、`store.ErrNotFound`・`ModRev` 不一致は引き続き `tenant.ErrFenced` であること、内側 `v.inner.Txn` 自身の失敗は `tenant.ErrFenceReadFailed` にならないこと。
   - `core/resource` 全 11 書き込み入口試験（`objects_term_fence_test.go`・`objects_adr0052_test.go`・`objects_apply_exact_test.go`）：`tenant.ErrFenceReadFailed`・`leader.ErrFenceReadFailed`（`store.ErrTooLarge`/`ErrInvalidArgument` を内包する場合を含む）がいずれも `K502` ではなく `resource.ErrReadFailed` で返り、元の番兵・原因を `errors.Is` で辿れること、`deleteScanningBackRefs` が `ErrFenceReadFailed` 内の `store.ErrTooLarge` でバッチ半減しないこと、未知 `Txn` 誤りは引き続き `K502` であること。
   - `core/wire` 試験（`wire_term_fence_test.go`・`errors_adr0052_test.go`）：`tenant.view.Txn` と `Fenced.Txn` の比較失敗後フェンス再読込障害の双方が HTTP `503`（`kind = .unavailable`、`code` なし、内部キー漏洩なし）で返り、後続のリーダ交代があっても `412 staleTerm` へ上書きされないこと、`leader.ErrStaleTerm` が依然として `ErrReadFailed` / `ErrFenceReadFailed` より優先されること。
   - `core/controller` 試験（`roc_stale_term_test.go`・`stale_term_test.go`）：インプロセス `Objects` 経由およびワイヤ経由の双方で、`tenant.ErrFenceReadFailed`・`leader.ErrFenceReadFailed` に対し `ClassifyWriteError == DispositionFailClosed`・`IsReadFailure == true`・`ShouldRequeueError == true`・`failureReasonToken == ""` であること。
   - 3 メンバー etcd 結合試験（`-tags etcd`）および `-race` 付き `go test`・`go vet`・`gofmt -s -l`・境界試験（`TestUntaggedTestsAvoidRealSocketsAndRealTime`）が通過すること。

## 根拠（調査結果・出典）

1. **内部不変条件（`Store.Txn` の未適用保証）**：
   - `core/store/store.go:134-139` は、`Store.Txn` の比較条件が 1 つでも失敗した場合に操作列 `ops` を一切適用せず `(false, unchangedRev, nil)` を返すと定める。
   - したがって、`Fenced.Txn`（`core/leader/fence.go:139-141`）および `tenant.view.Txn`（`core/store/tenant/tenant.go:108-114`）が比較失敗後に発行する定足数 `Get` は、**書き込みの適用有無が「未適用」と確定したあとに失敗原因（フェンス失効か通常の版競合か）を切り分けるための純粋な読み取り**である。これは `Objects.Create` が比較失敗後に発行する `o.st.Get(ctx, key, 0)`（`core/resource/objects.go:650-656`、既存衝突か並行変更かの切り分け）と構造的に同一であり、`K502`（結果不明）ではなく `resource.ErrReadFailed` に分類すべきである。
2. **起票時の実装監査結果（2026-12-10 確認）**：
   - `core/store/tenant/tenant.go:108-114`：`v.inner.Get(ctx, v.fenceKey, 0)` が `store.ErrNotFound` 以外の誤りを返したとき、`:113` でそのまま `return false, 0, err` を返しているため、`Objects.mapTxnErr`（`core/resource/objects.go:1692-1710`）の既定分岐に落ちて `K502` となる。
   - `core/resource/objects.go:1692-1699`：`mapTxnErr` が `leader.ErrFenceReadFailed` を `resource.ErrReadFailed` で包まず返しているため、インプロセスの `core/controller/roc.go:153-254`（`IsReadFailure`）と `core/controller/roc.go:259-266`（`ShouldRequeueError`）が偽を返し、`core/wire/errors.go:541-547`（コードなし `503`）と振る舞いが食い違っている。
   - `core/resource/objects.go:648, 840, 904, 1010, 1083, 1403, 1526, 1675, 1770, 1819, 1832`：全 11 書き込み入口すべてが単一の `mapTxnErr` を通るため、`mapTxnErr` の修正だけで全 11 入口へ一様に適用される。
3. **未知 `Txn` 誤りを `412 staleTerm` へ書き換えられない安全性証明（反例）**：
   - 時刻 $t_1$ にリーダ A が有効な `termRev = 5` で `Fenced.Txn` を発行し、時刻 $t_2$ に etcd がリビジョン $R$ で当該 `Txn` を**コミット**した直後、応答パケット喪失により `f.inner.Txn` が `DeadlineExceeded` / `Unavailable` を返し、時刻 $t_3$ にリーダ B がリビジョン $R+1$ で交代したとする。時刻 $t_4$ の `Fenced.Settle` が `f.verify` を呼ぶと `ModRev(term) != 5` を観測するが、トランザクション自体はリビジョン $R$ で既に適用済みである。ここで `K502` を `412 staleTerm` へ置き換えると、[[0110]] 決定 3.4（「未適用が確定した誤り」）および保護定理 `leader_stale_term_write_rejected`（[[0110]] 決定 6.1「ストア状態を変えない」）の意味論を破る。したがって `f.unknown == true` の `K502` は絶対に `412 staleTerm` へ変換してはならない。
4. **既存 ADR の手続要件**：
   - [[0052]] 決定 1 は「3 除外以外で未適用と分かる誤りを見つけても、除外に足すのは新しい ADR による」と規定し、[[0094]] 決定 1.4・決定 7.2 および [[0106]] 決定 4.2 が全 11 入口でこれを維持している。本 ADR はこの手続に則り、未適用が保証されるフェンス再読込障害を明示的に除外表へ組み込む。

## 検討した代替案

1. **`tenant.view.Txn` の比較失敗後読み取り障害を `K502` のまま維持する案**
   - 不採用。未適用が確定しているにもかかわらず `K502`（結果不明）を返すと、呼び出し側（`core/controller` の RoC 等）に不要な即時再読込・冪等性評価ループを走らせ、同じ比較失敗後読み取りである `leader.ErrFenceReadFailed`（[[0110]] 決定 3.3）や `Objects.Create`（`objects.go:650-656`）と非対称になる。さらに、読み取りが `store.ErrTooLarge` / `store.ErrInvalidArgument` を返した際の誤分類（`413`/`400`）も塞げない。
2. **`tenant.view.Txn` から `resource.ErrReadFailed` を直接返す案**
   - 不採用。`core/store/tenant` は下位のストア層パッケージであり、`core/resource` を import するとパッケージ依存が逆転・循環する。下位層は固有の番兵 `tenant.ErrFenceReadFailed`（`leader.ErrFenceReadFailed` と同型）を返し、上位の `Objects.mapTxnErr` が `resource.ErrReadFailed` へ正規化する方が層分離を保てる。
3. **`Objects.mapTxnErr` で `resource.ErrReadFailed` に包まず、`core/wire` と `core/controller` の双方に `tenant.ErrFenceReadFailed` / `leader.ErrFenceReadFailed` の個別分岐を足す案**
   - 不採用。現在 `leader.ErrFenceReadFailed` で実際に発生したように、ワイヤ層とインプロセス `controller.IsReadFailure` のあいだで判定漏れが生じる温床になる。`Objects` 境界で `resource.ErrReadFailed` へ統一すれば、`core/controller` の読み取り障害分類を変更せずにインプロセス・ワイヤの一貫性を保てる。
4. **未知の `Txn` 誤り（`f.unknown == true`）について、交代後に `Fenced.Settle` が `K502` を `412 staleTerm` へ置き換える案**
   - 不採用。根拠の節 3 で示した反例のとおり、適用済みトランザクションを未適用（`412 staleTerm`）と偽る安全性違反となる。降格契機は後続の RoC 再読込・次書き込み、またはリーダ心拍更新（`renew`）が返す `412 staleTerm` に委ねる（`core/controller/stale_term_test.go:123-249` により `K502` 後再読込時の `ErrStaleTerm` は即座にステップダウンへ繋がる）。

## 影響とトレードオフ

- **得るもの**：
  - テナントフェンス（`tenant.view.Txn`）・リーダフェンス（`leader.Fenced.Txn`）・作成衝突確認（`Objects.Create`）のすべての比較失敗後読み取り障害が、全 11 書き込み入口で例外なく `resource.ErrReadFailed`（コードなし HTTP `503`）へ統一される。
  - インプロセス `Objects` と HTTP/2 `core/wire` のあいだで `leader.ErrFenceReadFailed` / `tenant.ErrFenceReadFailed` の `controller.IsReadFailure`・`ShouldRequeueError` 分類が完全一致する。
  - [[0052]]・[[0094]]・[[0106]]・[[0110]] に散在していた `K502` 未適用除外一覧が単一の 5 類表として明文化される。
- **失うもの・トレードオフ**：
  - `core/store/tenant` の公開 API に番兵 1 件（`ErrFenceReadFailed`）が増える。ただし既存の `tenant.ErrFenced`・`tenant.ErrNotRegistered` 等と意味的に直交し、元エラーを `%w` で保持するため既存呼び出し元との互換性を損なわない。
  - 比較失敗後のテナントフェンス読み取り障害を `K502` として扱っていた呼び出し元がある場合は、コードなし `503` / `ErrReadFailed`（RoC での即時再試行ではなく `RunnerCore` のバックオフ再投入）へ振る舞いが変わる。ただし未適用が確定した読み取り障害に対して即時再試行せずバックオフ再投入する方が、ストア過負荷時の増幅を抑えられる。
- **影響範囲と非影響範囲**：
  - 変更対象は `core/store/tenant/{registry,tenant}.go`、`core/resource/objects.go`、`core/wire/errors.go`、および対応する単体・結合試験（`tenant_test.go`・`tenant_etcd_test.go`・`objects_term_fence_test.go`・`wire_term_fence_test.go`・`roc_stale_term_test.go`）に閉じる。
  - ストア結合層の誤り分類のみの変更であり、Lean 4 形式モデル（`Store.lean`・`Ownership.lean`・`Esr.lean`・`Leader.lean`）・保護定理・DRT の定義は変更しない。

## 関連ADR

- [[0022]]：決定 8 がフェンス付きテナントビュー（`tenant.view.Txn`）の比較失敗後再読込を定める。本 ADR の決定 1 は、その再読込自体が失敗した場合の番兵 `tenant.ErrFenceReadFailed` を補完する。
- [[0051]]：決定 3・4 がコントローラ SDK の 3 類失敗処理・読み取り失敗の分離・再投入規則を定める。本 ADR は 3 類分類を維持したまま、`ErrFenceReadFailed` をインプロセスでも `IsReadFailure` に一致させる。
- [[0052]]：決定 1 が全 10 書き込み入口の `K502`・3 除外・`ErrReadFailed`、および「新規除外追加は新規 ADR による」規則を定める。本 ADR はその手続に従って未適用除外表を 5 類へ条項単位で拡張する。
- [[0094]]：決定 1.4・決定 7.2 が `Objects.ApplyExact` を含む全 11 書き込み入口へ [[0052]] 決定 1 の `K502` / 3 除外規則を適用する。本 ADR は全 11 入口の未適用除外表を条項単位で改定する。
- [[0106]]：決定 4.2 が [[0094]] による [[0052]] 決定 1〜3 の 11 入口拡張と 3 除外維持を条項単位で確定した。本 ADR はその 3 除外の文面を 5 類表へ条項単位で改定する。
- [[0110]]：決定 3.3・決定 3.4 が `leader.ErrStaleTerm` の `K502` 除外とリーダフェンス再読込障害の `resource.ErrReadFailed`（コードなし `503`）返却を定める。本 ADR はこれをテナントフェンス再読込障害と統合し、`Objects.mapTxnErr` での `resource.ErrReadFailed` ラップを明確化する。
