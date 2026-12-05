---
title: S05 を両系統に同じ 1 本の抽象操作列として流し、比較値を観測した期限切れと再 List 後の最初のイベントだけにする
status: accepted
date: 2026-11-30
depends-on: ["0023", "0029", "0040", "0041", "0048", "0058"]
---

# 0068: S05 を両系統に同じ 1 本の抽象操作列として流し、比較値を観測した期限切れと再 List 後の最初のイベントだけにする

## コンテキスト

[[0058]] は、S05 の Kubernetes 側で `410 Gone`（期限切れ）をどう誘発して観測するかを決めた。S05 が何を両系統で比べるかは決めていない。この ADR がそれを決める。[[0041]] は `accepted` であり、既存の行は書き換えない。ただしこの ADR は、[[0041]] 決定 4 の次の 1 文（`docs/ADR/0041-*.md:46`）を、S05 に限って狭める。

> 比較はバイト一致ではなく不変条件オラクル（`WatchList` の `k8s.io/initial-events-end` ブックマーク以前の順不同初期集合一致、欠落なし・重複なし・キー別因果順保存・ブックマーク単調性・最終具体化状態と `List` の一致）で行う。

この文は `410 Gone` のシナリオにも不変条件オラクルを求める。S05 は、期限切れの観測・再 List の内容・開き直した watch の最初の 1 件だけを比べる。2 件目以降を読まないので、重複なし（変異 M8 が緑になる）も、最終具体化状態と `List` の一致も、確かめない（決定の 3 項）。この狭め方を `depends-on` でつなぐことは、提案中の [[0048]] 決定 2 (b) と 4 の先例に沿う。一方、ルートの `AGENTS.md` は、決定の変更を `supersedes` か `retracts` で行うと定める。どちらの形が正しいかは所有者の選択であり、この ADR は決めない。

[[0041]] 決定 3 は「各シナリオは抽象操作列を定義し、…… Kubernetes v1.37 と Nayutar の双方へ投入する」と定める。[[0048]] 決定 2 (c) は、比べる値を「両側で同じ量とし、定数を置かない。Kubernetes 側の値が、待機の条件によって期待値に強制されていてもいけない」と定め、写像のある kind の入力は「同じ LKAL 文書から `core/k8smap` で作る」と定める。[[0048]] 決定 2 (d) は、実時計で決まった時間だけ待つ箇所を残さないことを求める。

今日の S05（`core/k8sdiff/scenarios_k8sdiff_test.go:1216-1348`）は、この 3 つのどれも満たさない（根拠節 (b)）。比較に入る値は情報を運ばない。2 つの系統は別の手順を踏む。Nayutar 側は、再 List も watch のし直しもせず、`Get` を 1 回呼ぶだけで「回復」としている。実クラスタでは何も流していない。この ADR のクラスタの挙動に関する記述は、すべてソースの読みか予測である。

## 決定

**S05 を、両系統に同じ回数・同じ順序で流す 1 本の抽象操作列として定義し、`EQUIV` の比較値を、各系統が実際に返した次の 3 つだけにする。(a) 期限切れの観測、(b) 再 List で得た対象オブジェクトの内容、(c) 再 List の位置の後から開き直した watch が最初に届けたイベント。** 以下は、この 1 つの決定の仕組みと範囲である。

1. **操作列。** 両系統とも、次の順に、次の回数で行う。対象は [[0058]] が選んだ種別（Secret）の 1 個のオブジェクトである。入力は [[0048]] 決定 2 (c) に従い、1 つの LKAL 文書から `core/k8smap`（Secret は 5 種別の 1 つ）で作る。Nayutar 側はそれを `core/wire` のクライアントから `Objects` に通す。

   操作「**位置 P の後から watch する**」を、この ADR の唯一の抽象操作として使う。写像は系統ごとに 1 つで、手順 5・7・9 のすべてに同じ写像を当てる。
   - Kubernetes：`resourceVersion=P`。P を含まない。
   - Nayutar：`FromRev = P + 1`。`FromRev` は含む側である。

   1. 対象の種別を 1 回 List する（空である）。Nayutar 側では、これが対象のテナントと種別の watch キャッシュを開く。Kubernetes 側では、キャッシュを無効にした種別なので影響しない。順序をそろえるために両側で行う。理由は根拠節 (b) の、キャッシュが最初に開く時機にある。
   2. オブジェクトを作る（`v=0`）。その `resourceVersion` / `revision` を X として記録する。
   3. 更新を **n 回** 書く（`v=1` から `v=n`）。各更新の位置を記録する。n は 4 項の規則で決め、保持の設定の最大件数が 3 なら n = 5 である。
   4. **キャッシュを追いつかせる List。** 対象の種別を、`resourceVersion` を指定せずに 1 回 List する。読みの上限は 5 秒とする。Nayutar 側では、この List が一貫読み取りになり、キャッシュの閉じたリビジョンがストアの現在のリビジョンに達するまで待つ（根拠節 (b)）。閉じたリビジョンは構造上いつも、最後に取り込んだ変更のリビジョンより 1 小さい（`core/store/watchcache/window/window.go:179`）ので、この待ちがなければ、次の手順 5 は取り込みの進み具合に左右される。Kubernetes 側では、キャッシュを無効にした種別なので結果に影響しない。両側で同じ操作列にするために行う。
   5. **窓の中の読み。** 3 番目の更新（n − 2 番目）の位置を P として、「P の後から watch する」を開き、イベントを 1 件読んで閉じる。期待は `v=n−1`（n = 5 なら `v=4`）で、位置が P より大きいことである。これで「保持窓を越えたから期限切れ」と「履歴をまったく持たないから期限切れ」を区別する。この読みは、Kubernetes 側のコンパクションを待つ前に行う。Nayutar 側では、保持窓が `v=1` 以前を押し出したあとであり、窓に残っているのは `v=n−1` と `v=n` を含む直近 M 件である（4 項）。Kubernetes 側には、更新の直後に開けば 1 コンパクション周期以内に収まる、という前提が増える。ここで `410` が返ったら、これは系統ごとの失敗「窓の中の読みが期限切れ」であり、系統間の差ではない。読みの上限は 5 秒とする。
   6. 系統ごとの期限切れの刺激。Kubernetes 側は [[0058]] に従う（watch キャッシュを無効にした Secret と、`kube-apiserver` の etcd コンパクションが進むのを待つこと）。**Nayutar 側は何もしない。** 保持窓だけが刺激で、手順 3 の更新が窓から X の変更を押し出す。ストアの `Compact` は呼ばない（根拠節 (b)）。今日の更新後の 4 回書き込み（`:1304-1310`）と、`MinAge` を待つ固定の `waitTick`（`:1297`）もやめる。
   7. 「X の後から watch する」を開き、watch が **状態つきで終わるまで** 読む。状態のコードは問わない。正常終了（状態なし）と時間切れは再試行する。有界の `Eventually` を使い、各回の読みにも上限を置く。上限は [[0058]] と同じ 25 秒、間隔は 1 秒とする。Nayutar 側は、`*wire.Error` が返った時点で待ちを終える。待ちのあとで、返った状態を (a) として検査する。待ちの条件に期限切れを入れない。
   8. 再 List する（`resourceVersion` を指定しない）。その位置を R として記録する。
   9. **直ちに**「R の後から watch する」を開く。待ちを挟まない。Kubernetes 側は、[[0058]] のメモにある、およそ 1 コンパクション周期以内に開く必要がある。開く上限は 5 秒とする。
   10. 更新を **ちょうど 1 回** 書く（`v=n+1`、n = 5 なら `v=6`）。手順 9 の watch から、**ちょうど 1 件** のイベントを読む。読みの上限は 10 秒とする。

2. **両系統のあいだで比べるもの（`EQUIV`）。** すべて、応答から読んだ値である。既存の `CanonicalResult`（`core/k8sdiff/canonical.go:221-231`）の欄で運び、新しい型は作らない。`diffResults`（`canonical.go:386-431`）は `Status`・`HTTPStatus`・`Error`・`Object`・`Objects`・`Matrix`・`Flags`・`Counts`・`Notes` の 9 つを比べるので、使わない欄は空のままにする。
   - **(a) 期限切れの観測。** 手順 7 で各系統が実際に返した「コードと理由の組」を、1 つのトークンに正規化して比べる。Kubernetes は `Status{code: 410, reason: Expired}`、Nayutar は `*wire.Error{Kind: gone, Status: 410}`（`core/wire/errors.go:724-730`）である。どちらも `expired` に写し、それ以外の組は `unexpected:<code>:<reason または kind>` に写す。トークンは `CanonicalResult.Error.Category` に、読んだコードは `Error.HTTPStatus` に入れる。伝送の形（HTTP の 410 か、ストリーム内の `ERROR` か）は比べない（[[0058]] 3 項）。**`Error.HTTPStatus` は、トークンが `expired` のときは必ず 410 なので、トークンと重複する。** (a) が実際に区別するのは、待ちを抜けた状態が期限切れ以外のとき（種別が `gone` 以外の別の状態、あるいは `gone` でコードだけが違う状態）である。
   - **(b) 再 List の内容。** 手順 8 で得た対象オブジェクトの名前とデータ（`CanonicalResult.Object` の `Name` と `Data`）。
   - **(c) 再確立した watch の最初のイベント。** 手順 10 で読んだ 1 件の、種別・名前・データ。種別は `CanonicalResult.Notes["firstEventType"]`、名前とデータは `Objects` の 1 件である。Kubernetes 側の種別は、watch が返した値をそのまま使い、期待を置かない。**Nayutar 側だけの規則として、** イベント種別を次のように決める。Nayutar の watch イベントは `put` と `delete` しか区別しない。`collectNayutarStream`（`:644-689`）は、同じ watch の中で既に見た名前かどうかで `ADDED` と `MODIFIED` を決めるので、開き直した watch の最初のイベントは `ADDED` になってしまう。再 List の名前の集合を見た名前として与え、再 List に含まれる名前への書き込みを `MODIFIED` とする。

3. **系統ごとに確かめ、系統間では比べないもの。** リビジョンは系統間で比べられない（[[0041]] 決定 3）ので、各系統の自分の順序の中だけで確かめる。
   - 手順 1 の List が、対象の種別のオブジェクトを 1 つも返さない。[[0058]] は、新しい Namespace に Secret が自動では作られないことに頼る。その前提を、この List が系統ごとに確かめる。
   - 手順 5 の窓の中の読みが期限切れにならず、期待の更新（`v=n−1`）を 1 件返す。
   - 手順 8 の再 List の位置 R が、その系統の X より大きい。`CheckStrictIncrease`（`canonical.go:129`）を使う。
   - 手順 9 の watch が期限切れを返さず、手順 10 の最初のイベントが書いた更新（`v=n+1`）である。再 List の内容（`v=n`）の再送ではない。
   - 最初のイベントの位置が R より大きい。
   - 2 件目のイベントが無いことは確かめない。開いたままのストリームで「無いこと」を示すには安定窓が要り、[[0041]] 決定 4 の `Consistently` の実時間を足す。この ADR は足さない。1 件ごとの重複は見つからない（影響の変異 M8）。再送が先頭に来る欠陥は、`v=n+1` の確認で見つかる。

4. **保持の設定と更新の数。** Nayutar 側の期限切れを、保持窓の **イベント件数だけ** で決める。
   - 保持の設定は `MinEvents: 1`、`MaxEvents: M`、`MinAge` は 1 時間（試験の実行時間より十分長い値）とする。今日の `MinAge: time.Millisecond` は実時計で古さによる押し出しを起こし、窓の下限 `floor` が実行ごとに揺れる（`:1218-1222`、ハーネスの実時計は `:266-268`）。
   - 更新の数 n の規則は、除く写像のもとで次のとおりである。X の直後の変更（`v=1`）を窓から押し出すには、`v=1` 以降の変更が M 件を超える必要があり、n ≥ M + 1 である。この規則は、レビューで流した表（`MinAge` が 1 時間、手順 7 を「X の後から」にした場合）に由来する。M = 3 で、n = 3 は期限切れにならず、n = 4 で期限切れになった（根拠節 (b)）。この ADR は余裕を 1 件足して n = M + 2 とする。M = 3 なら n = 5 で、今日の書き込み回数と同じになるが、数は M から導く。
   - **M は 2 以上とする。** 手順 5 は、n − 2 番目の更新の後から開いて `v=n−1` を読むので、窓が `v=n−1` と `v=n` の 2 件を保持している必要がある。M = 1 では、無変異の実装でも手順 5 が `wire: gone (410)` になる（根拠節 (b)）。手順 7 は M = 2・3・4 のどれでも、n ≥ M + 1 なら期限切れになる。手順 9 以降は n にも M にも依らない。
   - Kubernetes 側も、同じ n 回の更新を **書く**（両系統の回数をそろえる。手順 5 は Kubernetes 側にも n − 2 番目の更新を要する）。Kubernetes 側は、期限切れを起こすのに更新 1 回で足りる（[[0058]]）が、それは回数をそろえない理由にならない。

5. **定数を比較から外し、待ちを比較値にしない。**
   - `Status: "recovered"`、定数の `HTTPStatus`、直前の `t.Fatalf` や待機の条件で値が決まる `Flags["gone"]` は書かない。期限切れの待ちは、両系統とも `core/k8sdiff` の有界の `Eventually`（[[0041]] 決定 4）で行い、待ちの条件は「状態つきで終わった」だけにする（手順 7）。Nayutar 側の固定の `waitTick`（[[0048]] 既知の欠陥 11 の `:1297`）は無くなる。もう 1 つの欠陥 11 の箇所（`:1693`）は S05 ではなく、この ADR は扱わない。
   - 待ちや読みが上限に達したことは、失敗である。スキップにも、緑にも数えない。

6. **順序。** [[0048]] 決定 3 は、最初の実クラスタ実行を、S05 を含む 6 本に手を入れる前のコードで行うと定める。この ADR は、その「実行を待たずに」を「実行の **結果** にかかわらず」と読む。最初の実行は S05 を変更しないまま行い、[[0058]] の変更とこの ADR の変更は、その実行を引用する 1 つの PR で一緒に入れる（[[0058]] 6 項）。今日の比較値が定数であること、手順が非対称であることは、コードの事実であり、実行の結果にかかわらず直してよい。[[0048]] 決定 3 の語の曖昧さは、所有者に報告する。[[0048]] は書き換えない。

7. **本 ADR が決めないこと。**
   - Kubernetes 側で期限切れをどう誘発するか（[[0058]]）。
   - `kube-root-ca.crt` を除く方法（[[0059]]）。
   - Nayutar の watch キャッシュの保持の設計（[[0023]]、`accepted`）。この ADR は、Nayutar 側の手順を書くのに必要な範囲でだけ、保持窓の動きを述べる。
   - S04 の Nayutar 側の `FromRev`。S04 は `List` の位置をそのまま `FromRev` に渡しており（`:1147`）、含む側の `FromRev` では最初の実行で `wire: gone (410)` になる（根拠節 (b)）。これはコードの事実による既知の欠陥である。直し方は同じ写像（`P + 1`）を当てることで、新しい決定は要らない。修正はシナリオのコードに属する。[[0048]] の既知の欠陥の一覧にこれを足すかどうかは、所有者の判断であり、所有者に報告する。
   - 変異検査を CI に常設するかどうか。

## 根拠（調査結果・出典）

### (a) 一次資料

2026-11-30 に、Kubernetes v1.37.0 の資料を開いた。実クラスタでは観測していない。以降、上流のパスは tag `v1.37.0` のものである。

- **開き直した watch は、指定した `resourceVersion` より後の変更を届ける。** API Concepts（https://kubernetes.io/docs/reference/using-api/api-concepts/ ）の「Efficient detection of changes」の節：「These changes itemize the outcome of operations (such as **create**, **delete**, and **update**) that occurred after the `resourceVersion` you specified as a parameter to the **watch** request.」。etcd 側の読みでは、`staging/src/k8s.io/apiserver/pkg/storage/etcd3/store.go:1149-1153` が `resourceVersion` を数に読み、そのまま `s.watcher.Watch` に渡す。`staging/src/k8s.io/apiserver/pkg/storage/etcd3/watcher.go:182-185`（`getStartWatchResourceVersion`）は、`resourceVersion > 0` ならそれをそのまま返す。`:223-230`（`areInitialEventsRequired`）は、`SendInitialEvents` が無く `resourceVersion` が 0 でないので、初期同期を要しないと答える（WatchList の機能ゲートが有効でも、`SendInitialEvents` を指定しなければ偽）。`:470` が `clientv3.WithRev(wc.initialRev + 1)` で etcd の watch を張る。含まない側である。
- **`410` を受けたあとの手順。** 同ページの「410 Gone responses」の節：「clients must handle the case by recognizing the status code `410 Gone`, clearing their local cache, performing a new **get** or **list** operation, and starting the **watch** from the `resourceVersion` that was returned.」。client-go の `Reflector` は、期限切れ（`staging/src/k8s.io/client-go/tools/cache/reflector.go:1154-1159` の `apierrors.IsResourceExpired(err) || apierrors.IsGone(err)`）を受けると、再 List して、得た位置から watch し直す（`reflector.go:645-651` の分岐と `:1118-1130` の再 List のリソースバージョン）。
- **`resourceVersion` を指定しない List は、最新を返す。** 同ページの「Semantics for get and list」の節の表で、「`resourceVersion` 未指定・`limit` 未指定」は Most Recent であり、同節に、それが quorum read を要するとある。[[0058]] は、Secret の watch キャッシュを無効にするので（`staging/src/k8s.io/apiserver/pkg/server/options/etcd.go:513-518` の `generic.UndecoratedStorage`）、この種別の List と watch は etcd に直接行く見込みである。**ソースの読みであり、観測はしていない。** 無効にした種別で、再 List の位置の後から開いた watch が続く更新を届けること、更新の直後に開いた「窓の中の読み」が履歴を返すことも、同じ `etcd3/watcher.go:470` の読みであり、観測はしていない。

### (b) リポジトリの事実（2026-11-30 に確認）

- **今日の S05 の比較値。** `core/k8sdiff/scenarios_k8sdiff_test.go:1333-1343` で、両側とも `Status: "recovered"`（`:1333`・`:1339`）、`HTTPStatus: http.StatusGone`（`:1334`・`:1340`）、`Flags: {"gone": ...}`（`:1336`・`:1342`）、`Object.Name` は `"c"`、`Data` は `Get` の結果である。`gone` は、直前の `t.Fatalf`（`:1271`・`:1325`）が偽なら到達しないので常に真で、Kubernetes 側では `Eventually` の待ちの条件が値を決めている（`:1245-1268`）。`Data` が一致するのは、Kubernetes 側の最後の更新が `v=5`（`:1237-1243`）で、Nayutar 側の最後の書き込み 4 回がどれも `v=5`（`:1304-1310`）だからである。
- **反例。** Nayutar 側は、`nc.Watch` が `ErrGone` を返すか（`:1311-1326`）と、`nc.Get`（`:1327`）の 2 つだけを見る。`FromRev > 0` のすべてに `ErrGone` を返す実装でも、`nGone` は真で、`Get` は成功し、`CompareEquiv`（`canonical.go:433`）は通る。
- **手順の非対称。** Kubernetes 側は更新 5 回（`:1237`）、Nayutar 側は更新 5 回（`:1286`）、`List`（`:1294`）、`waitTick`（`:1297`）、`Compact`（`:1300`）、更新 4 回（`:1304-1310`）、`Watch`（`:1312`）、`Get`（`:1327`）である。どちらにも「再 List のあと、その位置の後から watch を開く」は無い。
- **Nayutar 側の期限切れの出方。** `wire` は、watch の開始前の `ErrTooOld` と `ErrCompacted` を `*wire.Error{Kind: KindGone, Status: 410}` にする（`core/wire/errors.go:724-730`）。`core/wire/AGENTS.md` は、配信開始前を HTTP `410 Gone`、配信開始後を終端の `type = .error`（`kind = .gone, status = 410`）と書く。`errors.Is(err, wire.ErrGone)` は、`KindGone` を `ErrGone` に写す（`errors.go:92-93`）。
- **`Eventually` の挙動。** `core/k8sdiff/barrier.go:38-51` は、条件が真を返したときだけ抜け、エラーは握りつぶして再試行する。待ちの条件を「`ErrGone` のとき真」にすると、それ以外の状態は待ちが上限に達する失敗になり、(a) の比較に届かない。
- **`Compact` は結果に寄与しない。** `core/store/watchcache/watch.go:124-135` は、watch が窓（`c.win.Watch`）だけを見る。2026-11-30 に、作業ツリーの外に置いた試験（`go test -overlay`、本物の `core/wire`・メモリストア・watch キャッシュを通す。Nayutar 側の対象は Secret ではなく ConfigMap で代用した）で、事前 List のあとに `MinAge` を 1 時間にして更新数と `Compact` の有無を変えた。出力：`MinAge=1h from X+1 updates=3 compact=false -> NO-EXPIRY`、`updates=3 compact=true -> NO-EXPIRY`、`updates=4 compact=false -> expired`、`updates=4 compact=true -> expired`。`Compact` を最後の更新の位置で呼んでも、更新が 1・2 回なら `NO-EXPIRY`（`MinAge=1h updates=1 compact=yes -> NO-EXPIRY`）。`MinAge=1h` の表で、「X の後から」（`FromRev = X + 1`）は更新 1〜3 回が `NO-EXPIRY`、4 回が `expired`（floor 4）、5 回が `expired`（floor 5）。「X から」（`FromRev = X`）は 3 回から `expired` である。
- **`MinAge` が 1 ミリ秒だと下限が揺れる。** 同じ試験で `MinAge=1ms`、「X の後から」の更新 4 回の `floor` は 5、5 回で 6 だった。base の実行（`MinAge=1ms`、更新 5 回）は `floor=6` の回と `floor=7` の回があった。1 時間にすると、更新 5 回の `floor` は何度流しても 5 である。
- **Nayutar の `FromRev` は含む側である。** `core/store/store.go:140-142`：「Watch streams the changes of keys starting with prefix, beginning with revision fromRev」。`core/store/watchcache/window/window.go:351-355` は `first := fromRev` とし、`first <= w.floor` なら `ErrTooOld` を返す。保持窓の下限 `floor` は、窓を作ったときの List のリビジョンか、押し出した最後の変更のリビジョンである（`window.go:143`・`:237`）。したがって「P の後から」は `FromRev = P + 1` である。
- **S04 の `FromRev`。** S04 の Nayutar 側は `FromRev: nList.Revision` を渡す（`:1147`）。S04 と同じ形の試験の出力：`S04 shape: List.Revision=2 Watch(FromRev=Revision+0) err=wire: gone (410): requested revision has been compacted or evicted`、`Watch(FromRev=Revision+1) err=<nil>`。新しく開いたキャッシュの `floor` は List のリビジョンなので、含む側では `first <= floor` になる。S04 は最初の実行で `:1148-1150` の `nayutar watch:` で落ちる。
- **Nayutar の watch キャッシュが最初に開く時機。** キャッシュは、`Get`・`List`・`Watch` のハンドラが `openReadCache`（`core/wire/handler.go:531`・`:687`・`:767`・`:859`）を呼んだときに、テナントと種別ごとに作られる（`core/store/watchcache/manager.go:51-75`）。作成・更新のハンドラは呼ばない。今日の S05 で最初にキャッシュが開くのは、5 回の更新が終わったあとの `nc.List`（`:1294`）である。更新のあとに作った窓は、`floor` がその List の位置になり、X からの watch は保持の設定によらず `ErrTooOld` だった。つまり今日の S05 の Nayutar 側の期限切れは、保持窓の押し出しではなく、キャッシュが X より後に開いたことで起きている見込みである。これが、手順 1 に事前の List を置く理由である。
- **窓の中の読みの位置と、手順 4 の List。** 次の 4 点は、2026-11-30 にソースで読んだ。(i) 閉じたリビジョンは、最後に取り込んだ変更のリビジョンより常に 1 小さい（`core/store/watchcache/window/window.go:179` の `w.rev = ev.Rev - 1`）。「遅れる回がある」のではなく、構造上いつも 1 つ遅れる。(ii) 閉じるのは次の変更か Progress を受けたときだけで、取り込みは memstore から別ゴルーチンで行われる（`pumpStream`、`core/store/watchcache/watchcache.go:532-550`）。Progress を要求するのは、待つ読み手がいるときだけである（`progressLoop`、`watchcache.go:591` 以降）。(iii) `Cache.Watch`（`core/store/watchcache/watch.go:80-128`）は、キャッシュが現在のリビジョンに追いつくのを待たず、窓にその時あるものから答える。(iv) `resourceVersion` 未指定の List（一貫読み取り）は、閉じたリビジョンがストアの現在のリビジョンに達するまで待つ（`watchcache.go:381-405`）。待ちは `ReadWait`（既定 3 秒）までで、超えるとストアから直接読む。この待ちの間に Progress が要求されるので、手順 4 のあとは、閉じたリビジョンが最後の更新の位置に達している。
  この構造から、手順 4 が無いとき、n − 1 番目の更新の位置で開く読みは、変異 M7（保持を持たない）が必ず緑になる（6 回連続して `inWindow=v=5@8`）。n − 2 番目の位置にすると、同じ変異が 6 回中すべて `wire: gone (410)` になった。ただし n − 2 番目でも、手順 4 が無ければ取り込みの時機しだいである。同じ試験で、取り込みのゴルーチンに 1 件ごとの遅延（2 ミリ秒）を足した実行の出力は次のとおりである。作業ツリーの外に置いた試験で、本物の `core/wire`・メモリストア・watch キャッシュを通し、Nayutar 側の対象は ConfigMap で代用した。変異 M7 は、保持を持たず窓の中の過去も `410` にする実装である。
  - 実験 1：手順 4 の List なし、M7、遅延 2 ミリ秒、5 回：5 回とも `inWindow=v=4@7`、`VERDICT: perSystemFails=[] equivErr=<nil>`。変異が緑になる。
  - 実験 2：手順 4 の List あり、M7、遅延 2 ミリ秒、5 回：5 回とも `inWindow=EXPIRED/ERR: wire: gone (410): requested revision has been compacted or evicted`。変異が捕まる。
  - 実験 3：手順 4 の List あり、変異なし、遅延 5 ミリ秒、3 回：3 回とも `inWindow=v=4@7`、`VERDICT: perSystemFails=[] equivErr=<nil>`。正しい実装を偽って赤にしない。
  - 実験 4：手順 4 の List あり、変異なし、M = 1、n = 3：`inWindow=EXPIRED/ERR: wire: gone (410): requested revision has been compacted or evicted`。M = 2、n = 3 は `inWindow=v=2@5`、M = 3、n = 5 は `inWindow=v=4@7` である。窓が `v=n−1` と `v=n` を保持できない M = 1 では、無変異でも窓の中の読みが期限切れになる。これが 4 項の「M は 2 以上」の理由である。
  手順 4 の List があれば、n − 1 番目の位置でも M7 は捕まった（遅延 5 ミリ秒で `EXPIRED`）が、この ADR は n − 2 番目を保つ。
- **canonical の欄。** `CanonicalError{HTTPStatus, Category, Code}`、`CanonicalResult{Status, HTTPStatus, Error, Object, Objects, Matrix, Flags, Counts, Notes}`（`canonical.go:185-231`）で、`diffResults`（`:386-431`）は 9 つの欄をすべて比べる。
- **`core/k8smap`。** `core/k8smap/AGENTS.md:5` は、5 種別に `Secret` を含む。
- **[[0041]]・`core/k8sdiff/AGENTS.md` との整合。** `AGENTS.md` は S05 を名指ししない。書いてあるのは「すべてのシナリオを `EQUIV`（正規化等価：`CompareEquiv`）か `DIVERGE-SPEC`（……）へ明示分類する」と、`Eventually` / `Consistently` を `sim.Clock` 経由で駆動し `time.Sleep` を書かないことで、本決定と矛盾しない。[[0041]] 決定 3 の「各シナリオは抽象操作列を定義し、…… 双方へ投入する」と決定 4 の「固定スリープ禁止」を、S05 について実現する。決定 5 の領域 1 の「履歴窓超過による `410 Gone` と再取得回復」の後半を、比較値にする。
- Nayutar 側は、本物の `core/wire`・メモリストア・watch キャッシュを通した試験で、`MinEvents: 1`・`MaxEvents: 3`・`MinAge: 1h`、n = 5 のとき、`X=3 floor=5 R=8 token="expired" relist=map[v:5] first=MODIFIED map[v:6]@9` と読んだ。これは今日実行した値で、予測ではない。そこから作った比較値は、Kubernetes 側に予測した値（(c) 節）と `EQUIV` で一致した（`VERDICT: perSystemFails=[] equivErr=<nil>`）。Kubernetes 側の値は予測であり、実際のものではない。

### (c) 予測・意見・未確認

- 【予測】Kubernetes 側で、更新の直後に開いた watch が履歴を返し、再 List の位置の後から開いた watch が、続く 1 回の更新を 1 件だけ届ける。具体的には、(a) が `expired`（410）、(b) が `v=5`、(c) が `MODIFIED` の `v=6` と読めると予測する。
- 【意見】手順 4・5・9・10 の読みの上限（5 秒・5 秒・5 秒・10 秒）は、最初の `main` の実行で測って決め直す。

### 確かめていないこと

- 実クラスタでは何も流していない。Kubernetes 側の値と時機は予測である。Nayutar 側の試験は Secret ではなく ConfigMap で行った。
- Kubernetes 側の、更新の直後の読みと、再 List の後の watch が、1 コンパクション周期の中に収まるかは測っていない。
- 今日のシナリオのコードは書き換えていない。上の試験は、作業ツリーの外に置いた試験である。
- 変異検査の Kubernetes 側の半分（実クラスタ）は流していない。
- 取り込みの遅延は、試験で 1 件ごとに 2 ミリ秒・5 ミリ秒の `Sleep` を足して作ったものである。etcd を使う構成での取り込みの遅延の大きさと、手順 4 の List が `ReadWait`（既定 3 秒）を超えてストアからの直接読みに落ちた場合の振る舞いは、測っていない。

## 検討した代替案

- **定数を残し、誘発だけを直す。** [[0058]] だけで済み、S05 の変更は小さい。しかし、Nayutar が `FromRev > 0` のすべてに `410` を返しても緑のままで、オラクルが製品の誤りを見逃す。[[0048]] 決定 2 (c) に反する。採らない。
- **期限切れのトークンだけを比べる。** 変更が小さい。しかし再 List からの回復が比較に入らない。クライアントが頼る契約は「期限切れを受け、再 List して、その位置から追う」の後半までである（上の「410 Gone responses」の節）。反例（常に `410`）は、期限切れのトークンだけでは見つからない。採らない。
- **(a) を系統ごとの確認に移し、`EQUIV` は (b)(c) だけにする。** 待ちが期待値を強制する問題は消える。しかし (a) は、Kubernetes 側と Nayutar 側が違う種類の状態で待ちを抜ける欠陥（変異 M6・M11）を比較で見つける唯一の値であり、外すとその欠陥が系統ごとの確認に移って、系統間の差として出なくなる。待ちを「状態つきで終わるまで」にすれば強制は消えるので、採らない。
- **イベント列の全体を、リビジョンを含めて比べる。** 情報は最も多い。しかしリビジョンは系統間で比べられず（[[0041]] 決定 3）、Kubernetes 側の `resourceVersion` は etcd 全体のもので、Nayutar のテナントのリビジョンと値が違う。採らない。リビジョンは系統ごとの確認（3 項）に使う。
- **Nayutar 側でも `Compact` を刺激に残す。** 今日のシナリオが呼ぶ操作を残せる。しかし上の試験で、`Compact` は結果に何も寄与せず、窓の `floor` だけが期限切れを決める（根拠節 (b)）。結果に効かない操作を手順に残すと、刺激が 2 つあるように読める。採らない。
- **保持の設定を `MinAge: time.Millisecond` のまま、更新の数を固定する。** 設定を変えずに済む。しかし実時計で古さによる押し出しが起き、`floor` が実行ごとに揺れ、最小の更新数が決まらない。採らない。
- **S05 を `DIVERGE-SPEC` にする。** [[0041]] 決定 3 の `DIVERGE-SPEC` は意図的乖離のための分類である。[[0048]] 決定 2 (b) は、`EQUIV` を `DIVERGE-SPEC` に移すのは「Nayutar が意図して Kubernetes と違う設計を選んでいるときだけ」とする。ここでは、保持の境界より古い revision からの watch が期限切れで拒否され、再 List で回復できるという契約は同じである（[[0058]] 4 項）。移せない。
- **client-go の `Reflector` の手順をそのまま基準にする。** 上流が実際に行う手順なので、基準としては最も強い。Nayutar はこの手順の骨格（期限切れを受けたら再 List し、その位置の後から watch する）を取る。ただし 2 点で異なる。1 つ目は、`Reflector` が最初の再 List で最後に見た `resourceVersion` を使い、期限切れのときに限って未指定の List に落とす（`reflector.go:645-651`・`:1118-1130`）のに対し、この ADR は最初から未指定で List する。S05 が要るのは「X 以上に新しい」ではなく「X より確実に新しい最新の位置 R」で、未指定の List（Most Recent）はそれを返すからである。2 つ目は、`Reflector` には比較する相手が無いことで、この ADR は、期限切れの観測と最初のイベントの両方を比べる値にする。ここが Nayutar 自身の選択である。
- **WatchList（`sendInitialEvents`）で再取得する。** 再 List と開き直しを 1 回の要求にできる。しかし S05 の対象は期限切れとその回復であり、WatchList は別に比べる領域である（[[0041]] 決定 5 の領域 1）。ここで混ぜると、`410` 以外の経路の差を持ち込む。採らない。

## 影響とトレードオフ

- **得るもの。** 比較の 3 つの値と、系統ごとの確認が、各系統の応答から読んだものになる。Nayutar が常に `410` を返す、期限切れを返さない、保持を持たない、再 List の位置から追えない、のどれでも S05 が赤になる見込みである（下の表）。手順が両側で同じになるので、[[0041]] 決定 3 の「抽象操作列」に合う。固定の `waitTick` が S05 から無くなる。Nayutar 側の期限切れが、実行ごとに揺れる `floor` ではなく、イベント件数だけから決まる。
- **失うもの。** S05 が、`Compact` を通した期限切れを確かめなくなる（今日もしていない）。2 件目のイベントが無いことは確かめない。S05 は少し長くなる（キャッシュを追いつかせる List、窓の中の読み、再 List、watch、更新 1 回、読み 1 件）。
- **引き受けるリスク。** Kubernetes 側の窓の中の読みや再 List と watch の組が、1 コンパクション周期の外に出て、期限切れになりうる。窓の中の読みで起きれば系統ごとの失敗として分けて報告するが、再 List と watch の組で起きれば S05 は赤になり、環境のゆらぎと製品の誤りを区別できない。`FromRev = P + 1` の写像が間違っていれば、Nayutar 側の最初のイベントが再送になり、赤になる。手順 4 の List は、`ReadWait` を超えるとストアからの直接読みに落ちる（根拠節 (b)）。そうなると窓の中の読みの時機が、取り込みの進み具合に再び左右され、変異 M7 のような「保持を持たない」実装を見逃しうる。
- **今後の検証ゲート。** 判定するのは、`k8s-diff` ワークフローの実クラスタの実行での S05 と、次の変異検査である（レビューの playbook の変異検査、`.claude/skills/nayutar-mode/playbooks/review.md` の 4 と、overlay の形は `playbooks/bug-fix.md` の 5）。実装者は、実装の変更ごとに、実装の写しを overlay で差し込み、S05 が赤になることを確かめる。コマンドの形は `go test -count=1 -v -tags k8sdiff -overlay <overlay.json> -run 'S05' ./core/k8sdiff/` である。**Nayutar 側の半分は、実クラスタなしで、Kubernetes の記録値（予測の値）に対して数秒で流せる。全体（Kubernetes 側を含む）だけが実クラスタを要する。** 2026-11-30 に、上の手順の Nayutar 側（ConfigMap で代用）を、次の変異で流した。待ちの条件は手順 7 のとおり「状態つきで終わるまで」（試験の環境変数 `ADR68_ANY=1`）で、取り込みに 1 件 2 ミリ秒の遅延を足した（`ADR68_LAG_MS=2`）。変異の対象は `core/wire/handler.go`・`core/wire/errors.go`・`core/store/watchcache/watch.go`・`core/store/watchcache/window/window.go` の 1 か所の書き換えである。出力の `step7`・`step9`・`step10` は、この ADR の手順の番号に合わせた。変異 M7 は、手順 4 の List を外すと緑になる（根拠節 (b) の実験 1）。この「List を外した版」を陰性対照として残す。

  | 変異 | 内容 | 捕まえた量・確認 |
  | --- | --- | --- |
  | M1 | `fromRev > 0` ならいつも `410`（`handleWatch`） | 手順 5 の窓の中の読み（`wire: gone (410): m1`）。手順 9 の開きも失敗（`PER-SYSTEM-FAIL(step9 watch err): wire: gone (410): m1`） |
  | M2 | 期限切れを返さず、保持を無視する（`watch.go`） | 手順 7 の待ちが上限に達する（`WAIT-FAIL(step7)`）。期限切れが返らないので比べるものが無い |
  | M3 | 再 List が 1 つ前のリビジョンを返す（`window.go`） | (b) `object.data v:4` と、(c) `objects[0].data` の不一致。系統ごとの `first!=v6` |
  | M4 | 再開位置で 1 つ前を再送する（`window.go`） | 手順 5 の窓の中の読み（`inWindow=v=3@6`）。(c) の不一致 `v:6 != v:5`、`firstRev<=R` |
  | M5 | 最初のイベントを捨てる（`watch.go`） | 手順 5 の窓の中の読み（`inWindow=v=5@8`）。手順 10 の読みが上限に達する（`WAIT-FAIL(step10): no event: context deadline exceeded`） |
  | M6 | 期限切れの種別を `conflict`・コード 409 にする（`errors.go`） | (a) のトークン `unexpected:409:conflict` の不一致。待ちを `ErrGone` にすると `WAIT-FAIL`（待ちが比較を隠す）。状態つきで終わる条件にして初めて (a) に届く |
  | M7 | 保持を持たず、窓の中の過去も `410`（`window.go`） | 手順 5 の窓の中の読み（`inWindow=EXPIRED/ERR: wire: gone (410)`）。比較値は 3 つとも緑（窓の中の読みが無いと見逃す。手順 4 の List が無いと、取り込みが遅れる実行で見逃す。根拠節 (b) の実験 1・2） |
  | M8 | すべてのイベントを重複して送る（`watch.go`） | 捕まらない（2 件目を見ない。3 項） |
  | M9 | `FromRev` を含まない側で扱う（`window.go`） | 手順 5 の窓の中の読み（`inWindow=v=5@8`）。手順 9 の開きが上限に達する（`PER-SYSTEM-FAIL(step9 watch err): Get "http://127.0.0.1:10000/t/s05x/o/core/configmap?fromRev=9&watch=true": context deadline exceeded`） |
  | M11 | `gone` のまま、コードだけ 400（`errors.go`） | (a) のトークン `unexpected:400:gone` と `Error.HTTPStatus` の不一致 |

  変異 M10 は作っていない。M6 は、待ちを `ErrGone` に限ると `WAIT-FAIL(step7)` で終わり、(a) に届かない。待ちを「状態つきで終わるまで」にすると `error: k8s={HTTPStatus:410 Category:expired Code:} vs nayutar={HTTPStatus:409 Category:unexpected:409:conflict Code:}` で (a) が捕まえた。M11 は、`Kind` が `gone` なら、どちらの待ちでも (a) に届き、トークンが `unexpected:400:gone` になる。この ADR を実装する者は、[[0058]] の方法を実装する変更と一緒に、1 つの PR で行う（6 項）。
- **撤退の条件。** 上の変異で、壊した実装の S05 が赤にならなければ、比較値の選び方が足りない。この決定を、比較値を足す新しい ADR で置き換える。実行で `FromRev = P + 1` の写像が成り立たなければ、手順 5・9 の値の取り方を変える ADR を起票する。M8（重複）は今の比較では見つからないことを受け入れており、見つける必要が出れば、安定窓を足す新しい ADR を起票する。

## 関連ADR

- [[0041]]：決定 3 の抽象操作列と、決定 4 の固定スリープ禁止・`Eventually` を、S05 について実現する。既存の行は書き換えない。決定 4 の不変条件オラクルの 1 文は、S05 に限って狭める（コンテキスト）。
- [[0048]]：既知の欠陥 2 と 11、決定 2 (c)(d)、決定 3 の元になる。この ADR は、定数の比較と手順の非対称を直し、入力の作り方（`core/k8smap`）を S05 に当てる。
- [[0058]]：兄弟。Kubernetes 側で期限切れを誘発して観測する方法を決める。この ADR は、その手順を含む両系統の操作列と比較値を決める。
- [[0059]]：兄弟。`kube-root-ca.crt` の扱いを決める。この ADR は決めない。
- [[0040]]：`core/k8smap` の写像。S05 の入力をこれで作る。
- [[0029]]：ワイヤ層の `410 Gone` への写像（`KindGone`）。(a) の Nayutar 側のトークンの元になる。
- [[0023]]：Nayutar の watch キャッシュの保持の設計。この ADR は決めない。
