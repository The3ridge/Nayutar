---
title: オブジェクトの書き込みを、全入口の結果不明・対象が無いときの版競合・作成専用の Apply 前提で拡張する
status: proposed
date: 2026-11-28
depends-on: ["0020", "0025", "0026", "0029", "0030", "0042"]
---

# 0052: オブジェクトの書き込みを、全入口の結果不明・対象が無いときの版競合・作成専用の Apply 前提で拡張する

## コンテキスト

`core/resource` の `Objects` は、すべての書き込みを単一の CAS `Txn` で実行し、競合しても再試行しない（[[0025]]・[[0026]]・[[0030]]）。読み直してやり直すのは呼び出し側の仕事である。呼び出し側がそれを正しく行うには、失敗が次のどれなのかを誤りから区別できなければならない。

- 版が変わっていた（読み直せば解消する）。
- 書けたかどうか分からない（読み直して確かめる）。
- 要求そのものが受け入れられない（読み直しても解消しない）。

2026-11-28 に `Objects` の誤りを入口ごとに測ると、この区別が 3 か所で崩れていた（行番号と実行結果は根拠の節にある）。

1. **結果不明が一部の入口と一部の誤りにしか付かない。** [[0030]] 決定 2 は `K502` を「ストア `Txn` 結果不明」として採った。実装が `K502` を返すのは、`Create`・`Update`・`Patch`・`Apply`・`Prune`・`Adopt`・`Release` で、`Txn` が期限切れを返したときだけである。`UpdateStatus`・`PatchStatus`・`Delete` の期限切れは素の誤りになる。etcd が返す `Unavailable` 系の誤り（request timed out・leader changed・connection lost）は、どの入口でも素の誤りになる。ワイヤでは 500 になり、利用者は書けたかどうか分からないことを知る手段が無い。同じ `Unavailable` 系の誤りは、入口が `Txn` の前に行う読み取りからも返る。こちらは未適用だが、呼び出し側は `Txn` の誤りと見分けられない。
2. **版を付けた宣言の対象が無いとき、版競合にならない。** 宣言に `meta/revision` を付けた `Apply` の対象が無いと、`forbidden: cannot set revision on create`（ワイヤでは 403）が返る。`Prune` では `not found`（404）が返る。呼び出し側が読んでから書くまでのあいだに対象が削除された、という版の前提の崩れが、要求の誤りとして報告される。
3. **「不在のときだけ作る」と指定できない。** `Objects.Apply` は、作成か更新かを自分の読み取りで決める。`ApplyOptions` の欄は `Expect` と `ExpectedOwnerRev` だけである。封筒の核は作成時の `meta/revision` を拒否する（[[0025]]）ので、宣言の側からも不在を前提にできない。呼び出し側が不在を見てから `Apply` を呼ぶまでのあいだに、同じ主体が同じ名前で作ると、`Apply` は更新の経路に入って上書きする。相手が別の主体なら `K201` が止める。

この 3 つは、コントローラ SDK の Retry-on-Conflict（[[0051]]）が正しく動くための前提であり、ワイヤ越しの一般の利用者にも同じ意味を持つ。変わるのは `core/resource` と `core/wire` であり、[[0030]] の `Apply`・`Prune` への追加である。そのため [[0051]] と分けて決める。

制約は 3 つある。

- 封筒の核の規則と検査の順序（[[0025]] 決定 9）は変えない。
- `Objects` は競合しても再試行しない。この契約は変えない。
- 所有権の Lean モデル（`spec/Nayutar/Ownership.lean`）は [[0042]] が保護するユーザーの所有物である。`.claude/settings.json` に deny 規則がある。

## 決定

1. **誤りで返った `Txn` は、すべての書き込みの入口で結果不明として返す。**
   - 入口は `Create`・`Update`・`Patch`・`Apply`・`Prune`・`Adopt`・`Release`・`UpdateStatus`・`PatchStatus`・`Delete` である。
   - `Store.Txn` が誤りを返したら、`ownership.CodeIndeterminateOutcome`（`K502`）の誤りにして返す。`Txn` が返す期限切れと取り消し、etcd の `Unavailable` 系の誤りを含む。元の誤りは `errors.Is` で辿れる形にする。`ownership.Error` は今は原因を持たないので、原因の欄を足すか、`core/resource` に包む型を置く。
   - 次の 3 つは除く。どれも未適用であり、今の写像のまま返す。
     - `store.ErrTooLarge`：ストア契約が「何も変えない」と定める。
     - `store.ErrInvalidArgument`：契約が定義しない要求に返る。契約の文に未適用を書き足す。
     - `tenant.ErrFenced`：フェンス付きのビューが、内側の `Txn` の比較が失敗したあとに返す。
   - `store.ErrTooLarge` と `store.ErrInvalidArgument` は、参照実装と etcd アダプタの両方で、`Txn` が適用される前に返ることを試験で確かめる。確かめられなければ除外から外す。
   - この 3 つ以外で未適用と分かる誤りを見つけても、除外に足すのは新しい ADR による。列挙に無い誤りは結果不明に倒す。
   - **`Txn` より前の読み取りの誤りは、結果不明と分けて返す。** 入口はどれも、`Txn` の前に対象・所有権・参照先を読む。この読み取りがストアの誤りを返したら（対象が無いことは誤りではない）、`core/resource` の番兵の誤り（仮に `ErrReadFailed`。名前は実装のときに決める）で元の誤りを包んで返す。未適用なので `K502` にはしない。呼び出しの前に期限が切れていた要求も、最初の読み取りで失敗するので、この誤りになる。ワイヤでは 503 に写し、`code` は付けない。
   - `K502` のワイヤの写像は変えない。今も 503 に写る。変わるのは、これまで 500 になっていた誤りが、503・`K502`（`Txn` の誤り）か、`code` の無い 503（読み取りの誤り）になることである。

2. **宣言に `meta/revision` を付けた `Apply`・`Prune` の対象が無いときは、版競合を返す。**
   - 返す誤りは `&envelope.Error{Kind: envelope.ErrConflict, Path: "meta/revision"}` である。ワイヤでは 409・`casConflict` になる。
   - 判定は、`Apply` と `Prune` が対象を読んで不在と分かった直後に置く（`Apply` では作成の経路に入る前）。それより前に走る検査は今と同じである。封筒の形の検査、LKAL の正規化、kind が登録されているかの確認、`ScopeResolver` による主体の解決がこれに当たる。形の壊れた宣言は、今と同じく形の誤りを返す。
   - kind スキーマによる spec の検査、所有権の計画（`K101`・`K102`・`K201`・`K203`・`K401`）、参照の検査は行わずに版競合を返す。対象が無ければ、これらを検査する相手が無いからである。この順序は、[[0025]] 決定 9 の「候補の形 → 同一性 → `meta/revision`」と同じ向きである。
   - 封筒の核が作成時に `meta/revision` を拒否する規則は変えない。`Create` に `meta/revision` を付けた文書は、今と同じく拒否する。
   - `UpdateStatus`・`PatchStatus`・`Delete` は、対象が無いとき今と同じく `resource.ErrNotFound` を返す。書く相手が無く、読み直しても同じだからである。
   - [[0030]] 決定 5 は、版を付けた宣言の対象が無いときの結果を定めていない。本決定はその場合を定めるもので、[[0030]] の文面とは矛盾しない。ワイヤの応答は、`Apply` で 403 から 409 に、`Prune` で 404 から 409 に変わる。

3. **`Apply` に、対象が不在のときだけ作る前提を足す。**
   - `ApplyOptions` に作成専用の前提の欄を足す。指定されたとき、`Objects.Apply` は次のように動く。
     - 自分の読み取りで対象が不在なら、今と同じく `ModRev == 0` の比較つきの `Txn` で作る。
     - 対象が存在したら、`&envelope.Error{Kind: envelope.ErrConflict, Path: "meta/revision"}` を返す。
   - 対象の有無について、結果は「作成した」か「版競合」のどちらかになる。スキーマ・参照・所有権の検査の誤りは、今と同じく返る。
   - この前提と、宣言の `meta/revision`・`expect`・`ownerRev` のどれかを同時に指定した要求は、形の誤り（ワイヤでは 400）として拒否する。どれも既存の文書についての前提であり、不在の前提と両立しない。
   - 前提を指定しない `Apply` のふるまいは変えない。呼び出し側が所有する葉についての upsert であり、他の主体の葉は `K201` が守る。
   - `Prune` はこの前提を受け付けない。
   - ワイヤでは、`PUT .../apply` のクエリ引数として受ける（[[0030]] 決定 6 の `expect`・`ownerRev` と同じ形）。引数の名前は実装のときに決め、未知のクエリ引数を 400 にする既存の検査に足す。
   - 既存のときに返すのは `resource.ErrExists` ではなく版競合である。呼び出し側は読み直して判断をやり直せばよく、その経路は版競合の扱いと同じだからである。`Objects.Create` が既存のときに `resource.ErrExists` を返すことは変えない。

4. **Lean の所有権モデルと DRT の扱いを次のとおりにする。**
   - 決定 1〜3 は `Objects` とストアの結合のふるまいであり、純粋な所有権の核（`core/resource/ownership`）の判定を変えない。`ownership` DRT が照合するのは純粋な計画の核だけで、`Objects` の作成と更新の経路は照合の外にある。DRT の照合範囲は変わらない。
   - Lean のモデルの `stepCreate` は、対象が既存のとき `.casConflict` を返す。決定 3 の前提と同じ形である。モデルに `Objects.Apply` の作成専用の前提を別の遷移として足すかどうかは、ユーザーが決める。足すまでは、前提つきの経路を Go の試験だけが守る。

## 根拠（調査結果・出典）

### 1. 結果不明の写像

- [[0020]] 決定 2 は「エラーで返った `Txn` は結果不明として扱う」と定める。これは線形化可能性の検査の履歴の扱いとして書かれている。[[0025]] の影響の節は「エラーで返った `Txn` は結果不明である。作成がエラーで返ったあとに呼び直すと『すでにある』と返ることがある」と書く。`core/store/AGENTS.md:10` も同じ扱いを書く。[[0004]] とストア契約（`core/store/store.go`）には、この規則は無い。
- ストア契約が未適用を明言するのは `ErrTooLarge` だけである（`store.go:117-119`、"fails with ErrTooLarge and changes nothing"）。`ErrInvalidArgument` は「契約が定義しない要求に返る」とだけ書かれている（`store.go:104-105`）。
- `tenant.ErrFenced` は、内側の `Txn` が誤りなしで比較の失敗を返したあと、登録のキーを読み直して版が違うときに返る（`core/store/tenant/tenant.go:104-118`）。`Txn` は適用されていない。
- `mapOwnershipTxnErr`（`core/resource/objects.go:1413-1426`）は `context.DeadlineExceeded` だけを `K502` に写す。呼ぶのは `Create`・`Update`・`Patch`・`Apply`・`Prune`・`Adopt`・`Release` の経路である（`objects.go:553,736,895,1147,1254,1396`）。`UpdateStatus`・`PatchStatus`・`Delete` は呼ばない。
- `etcdstore` の `mapErr`（`core/store/etcdstore/etcdstore.go:35-46`）は、`Unavailable` 系の誤りをそのまま返す。
- ストアの `Txn` に誤りを注入するプローブの結果は次のとおりだった。

  | 入口と、`Txn` に注入した誤り | `Objects` が返した誤り |
  | --- | --- |
  | `Apply`、`context.DeadlineExceeded` | `ownership: K502: indeterminate transaction outcome` |
  | `UpdateStatus`・`PatchStatus`・`Delete`、`context.DeadlineExceeded` | 素の誤り（`context deadline exceeded` を包んだもの） |
  | `Apply`、etcd の `request timed out`・`leader changed`・`request timed out, possibly due to connection lost` | 素の誤り（`rpc error: code = Unavailable` を包んだもの） |

- 入口は `Txn` の前にストアを読む。対象の読み取り（`objects.go:682,766,833,926,1021,1065,1349`）、所有権の読み取り（`:689,840,1180,1353`）、参照先の読み取り（`:320`）、`Delete` の読み取り（`:1448`）である。ストアの `Get` に誤りを注入するプローブの結果は次のとおりだった。`Txn` は 1 回も呼ばれなかった。

  | 呼び出し | 返った誤り |
  | --- | --- |
  | `Apply`、`Get` が etcd の `request timed out` を返す | `get o/work.nayutar/unit/w-0: rpc error: code = Unavailable desc = etcdserver: request timed out` |
  | `UpdateStatus`、同じ | 同じ誤り |
  | `Apply`、呼び出しの前に取り消した文脈 | `get o/work.nayutar/unit/w-0: context canceled` |

- 参照実装と etcd アダプタは、どちらも `Txn` の最初に `store.ValidateTxn` を呼ぶ（`core/store/memstore/memstore.go:132-135`、`etcdstore.go:141-144`）。Lean のストアモデルも、`.invalid` のときに状態を変えずに返す（`spec/Nayutar/Store.lean:121-125`）。`ErrInvalidArgument` の未適用を契約の文に足しても、モデルは変わらない。
- etcd アダプタは、受信側の gRPC の大きさの上限の誤りも `ErrTooLarge` に写す（`etcdstore.go:41,56-65`）。put と delete だけの `Txn` の応答は小さいので、適用のあとにこの誤りが返る経路は見つかっていない（推測）。決定 1 が `ErrTooLarge` にも試験を求めるのはこのためである。
- `ownership.Error` の `Unwrap` はコードの番兵だけを返し、原因の誤りを持つ欄が無い（`core/resource/ownership/types.go:177-203`）。

- ワイヤ層は `K502` を 503 に写し（`core/wire/errors.go:548-559`）、分類できない誤りを内部の誤り（500）に写す（`errors.go:760-761`）。
- etcd v3.6 の API の保証（https://etcd.io/docs/v3.6/learning/api_guarantees/ ）は、"the client may be uncertain about the status of an operation if it times out, or there is a network disruption between the client and the etcd member. etcd may also abort operations when there is a leader election." と書く。公式の Go クライアントは、接続が一度も確立していないときの `Unavailable` を除き、変更系の要求を自動では再送しない（`client/v3/retry.go`。リポジトリが使う v3.7.3 と、v3.6.17 で同じである）。
- Jepsen の jetcd 0.8.2 の解析（https://jepsen.io/analyses/jetcd-0.8.2 、2024-08-08）は、版を比較する `Txn` がクライアントに再送され、2 回目が失敗を返したが、初回は実際にはコミット済みだった例を報告している（§3.3）。結果不明を「失敗」と報告すると、呼び出し側は書けていないと誤解する。

### 2. 版を付けた宣言の対象が無いとき

- `Objects.Apply` は、読み取りが `ErrNotFound` なら作成の経路に入る（`objects.go:1021-1028`）。封筒の核の `Create` は、形・`meta/uid`・`meta/revision` の順に調べ、`meta/revision` があれば `ErrForbidden` を返す（`core/resource/envelope/envelope.go:107-116`）。
- `Objects.Prune` は、読み取りの `ErrNotFound` をそのまま返す（`objects.go:1065-1068`）。ワイヤでは 404 になる。
- 対象が無い状態で版を付けて呼ぶプローブの結果は次のとおりだった。

  | 呼び出し | 返った誤り |
  | --- | --- |
  | `Apply`（`meta/revision = 7`、対象なし） | `envelope: forbidden: meta/revision: cannot set revision on create` |
  | `Prune`（`meta/revision = 7`、対象なし） | `resource: not found` |

- 既存の文書への `Apply` の途中で相手が削除する競合を作ると、同じ `forbidden` が返った。文書が復活することは無かった。
- 今のコードで、対象が無い状態の版つきの宣言にどの誤りが勝つかを測った。

  | 呼び出し（`meta/revision = 7`、対象なし） | 返った誤り |
  | --- | --- |
  | `Apply`、未知の `meta` のキー | `envelope: malformed: meta/foo: unexpected field` |
  | `Apply`、スキーマに合わない spec | `envelope: forbidden: meta/revision: cannot set revision on create` |
  | `Apply`、存在しない secret への参照 | 同じ `forbidden` |
  | `Apply`、主体のスコープの外の葉 | `ownership: K401` |
  | `Apply`、`ownerRev = 3` | `ownership: K201: ownerRevision mismatch: expected 3, object does not exist` |
  | `Prune`、未知の `meta` のキー | `envelope: malformed: meta/foo: unexpected field` |
  | `Prune`、スキーマに合わない spec・スコープの外の葉 | `resource: not found` |

- kind スキーマによる spec の検査と既定値の補完は、作成の経路（`applyCreate`）の中にあり、所有権の計画と封筒の `Create` のあとに走る（`objects.go:1108-1124`）。作成の経路に入る前に走るのは、封筒の形の検査・正規化・kind の登録の確認・主体の解決・対象の読み取りである（`objects.go:988-1024`）。
- 版を付けた `UpdateStatus`・`PatchStatus`・`Delete` の対象が無いときは、どれも `resource: not found` が返った。
- 作成専用の前提に当たる今の呼び出し（版なし、対象なし）に `ownerRev = 3` を付けると `K201`、`expect` を付けると `K203`（`document condition token (expect) cannot match an absent object`）が返った。
- [[0025]] 決定 5 は、更新のとき「`meta/revision` が現在の mod revision と違えば、競合として拒否する」と定める。版を付けた宣言の対象が無いことを競合とみなすのは、この規則と同じ向きである。

### 3. 作成専用の前提

- `ApplyOptions`（`objects.go:974-977`）の欄は `Expect` と `ExpectedOwnerRev` である。
- 呼び出し側の読み取りと `Objects.Apply` の読み取りのあいだに、相手が同じ名前で作るプローブの結果は、相手の主体で分かれた。

  | 相手の主体 | 結果 |
  | --- | --- |
  | 別のコントローラ | `K201`（`spec/owner` が他の主体の所有と重なる）。相手の内容が残った |
  | 管理者 | 同じく `K201`。相手の内容が残った |
  | 同じ主体 | `Applied=true Created=false`。相手の内容が上書きされた |

- `Objects.Apply` の `Txn` の中の `ModRev == 0` の比較は効いている。`Apply` の読み取りのあとに相手が作ると、`envelope: conflict: meta/revision: concurrent modification` が返った。守られていないのは、呼び出し側の読み取りから `Apply` の読み取りまでである。
- ワイヤの `PUT .../apply` と `POST .../prune` は、任意の `expect`・`ownerRev` のクエリ引数を取り、未知のクエリ引数を 400 にする（[[0030]] 決定 6）。
- Kubernetes の API の規約（https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/api-conventions.md ）は、409 を「作成しようとしたリソースがすでにある」場合と「更新が競合した」場合の両方に使い、理由で区別する。Nayutar は、[[0038]] 以来、読み直せば解消する版の不一致を `casConflict` として分けている。

### 実行記録（2026-11-28）

- 主担当が、リポジトリの複製の上で次のプローブを実行した。期限切れの写像（4 入口）、etcd の誤り 3 種、作成の競合（主体 3 通り）と `Txn` の中の比較。
- 主担当が、レビューのサブエージェントのプローブを再実行した（2026-11-29）。対象が無いときの誤りの優先順位（`Apply` 9 通り、`Prune` 5 通り）、`Txn` の前の読み取りの誤り、版を付けた status の入口と `Delete`。
- レビューのサブエージェントが実行し、主担当は再実行していないもの。途中で削除する競合、`ErrFenced`・`ErrTooLarge`・`ErrInvalidArgument` を包んだ誤りの分類。
- 外部資料は、レビューのサブエージェントが一次資料を直接取得して読んだ。

### 確かめていない範囲

- 実 etcd で定足数を失ったときに、実際にどの誤りの値が返るか。プローブは etcd のクライアントが定義する誤りの値を注入した。
- `store.ErrInvalidArgument` と `store.ErrTooLarge` が、参照実装と etcd アダプタの両方で `Txn` の適用の前に返ること。コードを読んだだけで、試験はしていない。決定 1 が試験で確かめるとした点である。
- `ownership` DRT が `Objects` の経路を照合しないこと。import と生成器を読んだだけで、DRT は実行していない。

## 検討した代替案

- **結果不明の写像を広げず、呼び出し側が誤りの種類を見て判断する**：`Objects` を変えずに済む。しかし呼び出し側は、ストアの誤りの値（etcd の gRPC の状態）を知らなければ判断できない。ワイヤ越しの利用者には 500 しか届かない。結果不明は `Objects` の入口で一度だけ判定し、`K502` として返す。
- **未適用と分かる誤りをできるだけ多く除く**：再読込に回る書き込みが減る。しかし除外を誤ると、適用された書き込みを「失敗」と報告する。これは今の問題そのものである。除外は、未適用の理由を説明できる 3 つに限り、残りは結果不明に倒す。
- **対象が無いときの `forbidden` と `not found` をそのまま残す**：変更が無い。しかし呼び出し側は、読んだ版を付けて書いたのに、要求の誤りとして拒否される。読み直してやり直すべき状況を、再試行しない類として扱うことになる。
- **作成専用の前提を足さず、`Apply` を upsert と書くだけにする**：コードを変えずに済む。他の主体による上書きは `K201` が止める。しかし同じ主体の実体が重なったとき（再起動の前後）に、不在を見て作ろうとした書き込みが、相手の書いた文書を黙って上書きする。不在を前提にできる手段を足す。
- **初回の作成に `Objects.Create` を使う**：すでにある入口で済む。しかし `Create` は既存のとき `resource.ErrExists` を返し、これは再試行しない類である。コントローラは読み直して判断をやり直したいので、版競合として返る手段が要る。`Create` は葉パスの宣言ではなく文書全体を受けるので、所有する葉だけを宣言するコントローラの書き方とも合わない。
- **既存のときに `resource.ErrExists` を返す**：`Create` と対称になる。しかし呼び出し側は「読み直せば解消する」類と「解消しない」類を、同じ誤りで受け取ることになる。作成専用の前提を付けた呼び出し側は、既存だったら読み直すと決めているので、版競合で返す。

## 影響とトレードオフ

- **得るもの**
  - 書けたかどうか分からない書き込みが、どの入口でも同じ誤り（`K502`）で返る。呼び出し側は、ストアの誤りの値を知らずに読み直しへ進める。
  - 読んでから書くまでに対象が消えたことが、版競合として返る。
  - 不在を見てから作る書き込みが、作成か版競合のどちらかになる。
- **失うもの**
  - ワイヤの応答が 4 か所で変わる。`Txn` の `Unavailable` 系の誤りが 500 から 503・`K502` に、`Txn` の前の読み取りの誤りが 500 から `code` の無い 503 に、版を付けた `Apply` の対象不在が 403 から 409 に、同じく `Prune` が 404 から 409 に変わる。既存のクライアントの判定と試験の更新が要る。
  - 対象が無いとき、版を付けた宣言の他の誤り（`K401`・`K201` など）は版競合の陰に隠れる。呼び出し側は、読み直したあとの呼び出しでそれらを受け取る。
  - 未適用だった書き込みも、3 つの除外に当たらなければ結果不明として返る。呼び出し側の読み直しが 1 回増える。
  - `ApplyOptions` とワイヤのクエリ引数が 1 つ増える。
- **引き受けるリスク**
  - `store.ErrInvalidArgument` か `store.ErrTooLarge` が `Txn` の適用のあとに返る実装があると、適用された書き込みを未適用と報告する。決定 1 のとおり、参照実装と etcd アダプタの両方で試験してから除外に入れる。試験で確かめられなければ、除外から外す。
  - Lean の所有権モデルに作成専用の前提が入るまで、この経路は DRT の照合の外にある。Go の試験だけが守る。
  - 結果不明の範囲を広げると、呼び出し側が結果不明を正しく扱っていない箇所が表に出る。コントローラ SDK の扱いは [[0051]] が定める。
- **今後の検証ゲート**（実装するときに通すもの）
  - 10 の入口それぞれで、`Txn` の誤り（期限切れ、取り消し、etcd の `Unavailable` 系 3 種）が `K502` で返り、元の誤りを `errors.Is` で辿れる試験。
  - 10 の入口それぞれで、`Txn` の前の読み取りの誤りが、`K502` にならず読み取りの失敗の誤りで返る試験。`Txn` が呼ばれないこと。
  - `store.ErrTooLarge`・`store.ErrInvalidArgument`・`tenant.ErrFenced` が `K502` にならず、今の写像のまま返る試験。
  - `store.ErrInvalidArgument` と `store.ErrTooLarge` が、参照実装と etcd アダプタで `Txn` の適用の前に返ることの試験。
  - 版を付けた `Apply`・`Prune` の対象が無いときに `casConflict` が返る試験。スキーマに合わない spec・スコープの外の葉・`ownerRev` を付けた宣言でも同じであること。形の壊れた宣言が、今と同じ形の誤りを返す試験。status の入口と `Delete` が `ErrNotFound` のままであること。
  - 作成専用の前提の試験。不在なら作る。存在したら版競合になる。同じ主体が先に作っても上書きしない。`meta/revision`・`expect`・`ownerRev` と同時に指定すると拒否する。前提を指定しない `Apply` のふるまいが変わらない。
  - ワイヤ層の試験。4 つの応答の変化と、新しいクエリ引数、未知のクエリ引数の拒否。
  - `go test -tags etcd ./core/resource/ ./core/wire/` で、過半数を失った etcd に対する書き込みが `K502` で返る試験。
  - `go test -tags drt ./core/drt` の `ownership` スイートが、変更の前後で通ること。
  - `docdag validate && docdag lint --strict`。

## 関連ADR

- [[0020]]：エラーで返った `Txn` を結果不明として扱うことを、線形化可能性の検査の規則として定める。
- [[0025]]：封筒の核、作成時に `meta/revision` を拒否する規則、検査の順序を定める。本 ADR はこれらを変えない。
- [[0026]]：参照の検査と、`Objects` が競合時に再試行しない契約を定める。
- [[0029]]：ワイヤ層の誤りの写像を定める。本 ADR は写像を変えず、`Objects` が返す誤りを変える。
- [[0030]]：`Apply`・`Prune`・`ApplyOptions`・`K502`・ワイヤのサブリソースを定める。決定 2 はそのふるまいの変更、決定 3 は追加である。
- [[0042]]：所有権の Lean モデルを含む、主張の推移的 import 閉包の保護を定める。モデルの変更をユーザーが行う根拠である。
- [[0004]]：ストア契約を定める。未適用を明言するのは `ErrTooLarge` だけである。
- [[0038]]：`KindCasConflict` を `KindConflict` から分けた。[[0051]] が置き換える。
- [[0051]]：コントローラ SDK の契約を定める。本 ADR の 3 つの決定を前提にする。
