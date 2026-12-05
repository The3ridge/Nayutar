---
title: 差分オラクルは、watch・一覧のシナリオで Kubernetes 側の集合・列・最終状態の比較から ConfigMap kube-root-ca.crt を名前で除き、待ちのバリアもセレクタも加えない
status: accepted
date: 2026-11-30
depends-on: ["0018", "0041", "0048"]
---

# 0059: 差分オラクルは、watch・一覧のシナリオで Kubernetes 側の集合・列・最終状態の比較から ConfigMap kube-root-ca.crt を名前で除き、待ちのバリアもセレクタも加えない

## コンテキスト

[[0041]] は Kubernetes v1.37 の差分オラクル（`core/k8sdiff`）の設計を定めた。[[0048]] は、このオラクルが実クラスタで一度も走っていないことを理由に「実装済み」の扱いを取り下げ、既知の欠陥 1 として次を挙げた。S02・S03 は Namespace を作った直後に ConfigMap の初期集合を厳密に比べるが、Kubernetes は Namespace ごとに `kube-root-ca.crt` という ConfigMap を作る。除いているのは S06 だけである。[[0048]] は S02・S03・S04 の失敗も予測として挙げたが、一次資料は開いていなかった。

この文書を書くために、kubernetes v1.37.0 のソースを読んだ。`kube-root-ca.crt` は、Namespace の追加を契機に kube-controller-manager の別ゴルーチンが作る。Namespace の作成の応答とは同期しない。ServiceAccount admission は、`s.MountServiceAccountToken && shouldAutomount(serviceAccount, pod)` のとき、Pod の projected volume からこれを参照する（`plugin/pkg/admission/serviceaccount/admission.go:166`・`:499-506`）。つまり、この ConfigMap を作らせない構成は、自動マウントされる Pod が存在しない ConfigMap を参照する構成になる。これは「壊れる」と断言できる事実ではなく、調査報告の【意見】である。適合性テストが存在を保証しているので、保証を破る構成で差分を取ることはしない。

したがって Kubernetes 側の結果には、この ConfigMap が `watch` の初期集合に入る場合と、あとから `ADDED` で届く場合の 2 通りがあり、どちらになるかは競合で決まる。比較が競合の結果で変わると、[[0018]] 決定 1 の「偽陽性 0 件」を満たせない。

本 ADR は、この余分な 1 件とその競合を、オラクルがどう無害にするかを 1 つ決める。方法は複数ありうる（待つ、ラベルや名前のセレクタで避ける、控え側の比較から除く、作らせない）ので、一次資料と実行で確かめた結果に基づいて、どれを採るかを記録する。

## 決定

**差分オラクルは、watch と一覧のシナリオ（S02・S03・S04・S06）で、Kubernetes 側の集合・列・最終状態の比較から、名前がちょうど `kube-root-ca.crt` の ConfigMap を除く。待ちのバリアは置かず、被試験の要求にセレクタも足さない。**

1. **除く範囲は完全一致の名前 1 つ。** `metadata.name` が文字列として `kube-root-ca.crt` に等しい ConfigMap だけを除く。接頭辞・パターンは使わない。S02・S03・S04 の `VerifyWatchStream` 呼び出しと `summarizeWatchStream` の入力、S06 の一覧の投影に適用する。[[0048]] の既知の欠陥 1 が指すのは S02・S03 であり、S04 は [[0048]] では予測にすぎない。S04 への適用は、[[0048]] 決定 3 の扱い（S31・S32 の「揺れる予測」）を S04 に広げる拡張であり、その判断は所有者のものである。S06 の個別の除外（`scenarios_k8sdiff_test.go:1384`）は、共通の関数の呼び出しに置き換える。S05 は対象外である（S05 の対象と手順は [[0058]]・[[0068]] が決める）。
2. **バリアを置かない。** Namespace の作成後に `kube-root-ca.crt` の出現を待つ手順は、共有ヘルパーにもシナリオにも足さない。除外によって、初期集合に入る場合とあとから届く場合の両方で、比べる列が同じになる（根拠節の実行結果）ので、バリアは比較の判定を何も変えない。理由は代替案に書く。
3. **被試験の要求の形を変えない。** `List`・`Watch` の要求に、ラベルセレクタも field selector も足さない。S02 の `sendInitialEvents=true`・`resourceVersionMatch=NotOlderThan`・`allowWatchBookmarks=true` の要求は、いまのまま Kubernetes に渡る。Nayutar の `wire.WatchOptions` と `resource.ListOptions` にセレクタが無いので、対称には足せない（根拠節）。
4. **リビジョンの検査は狭めない。** 除いたイベントは、集合・列・最終状態の 3 つの比較（`VerifyWatchStream` では `initialObserved`・`postInitial`・`materialized`、`summarizeWatchStream` ではその相当物）にだけ入れない。そのリビジョンは、これまでと同じく、重複の検査（`seenEvents`）、`RevOrderOracle.RecordEvent`（直前より小さい、同じキーで増えていない）、`RecordBookmark` とブックマーク単調性の検査に渡す。初期集合の段階では、これまでどおり、重複と `rev >= 1` の検査と、キー別のリビジョンの記録に渡す。**初期集合の中で同じキーが 2 回現れる検査（現在は `initialObserved` を引いている。`core/k8sdiff/canonical.go:544`）は、除外した名前についても続ける。** 除外したイベントを `initialObserved` に入れない実装は、この検査を別の「初期集合で見たキー」の記録で持たなければならない。「渡す」とは、ストリームから事前にこのイベントを取り除かない、という意味である。取り除いてから `VerifyWatchStream` を呼ぶ実装は、この決定に反する。これで [[0041]] 決定 4 の「欠落なし・重複なし・キー別因果順保存・ブックマーク単調性」の不変条件は、除外した名前についても保たれる。
5. **Nayutar 側では何も黙って捨てない。** Nayutar 側のストリームと一覧には除外を適用しない。Nayutar 側がこの名前のオブジェクトを一覧または配信したら、期待集合（この名前を含まない）との不一致で、シナリオは失敗する。S06 の一覧は、Nayutar 側にこの名前が無いことを明示的に確かめる。
6. **除外は、タグ無しの純粋核に置き、入口を系統ごとに 2 つに分ける。** 除外の関数と、それを使う一覧の投影・検査は `core/k8sdiff` の `//go:build k8sdiff` が付かないファイル（`canonical.go` など）に置き、単体試験を付ける。入口は、Kubernetes 側用（この名前を除く）と、Nayutar 側用（この名前が現れたら失敗とする。決定 5）の 2 つである。タグ付きのシナリオファイル（`summarizeWatchStream` は `scenarios_k8sdiff_test.go:764`）は、系統に合った入口を呼ぶだけにする。タグ無しの `go test ./core/k8sdiff/...` が検知できるのは、純粋核の中で起きること（除外の関数の削除、決定 4 に反する実装、Nayutar 側用の入口が名前を通してしまうこと）に限る。タグ付きのコードが Kubernetes 側用の入口を Nayutar 側のストリームに当てる誤用は、タグ無しの試験には見えない。それは、シナリオの実行（実クラスタ）と、レビューで見る。
7. **シナリオは、この名前のオブジェクトを作らない・変えない・消さない。** どちらの系統でも置かない。置くと除外がその検査を隠す。

**本 ADR が決めないこと。** S05 の `410 Gone` の起こし方（[[0058]]・[[0068]]）。節点障害のシナリオ（[[0060]]・[[0061]]）。`kube-root-ca.crt` 以外の自動作成オブジェクト（`default` ServiceAccount など）の扱い。現在のシナリオは、これらを一覧・監視していない。[[0041]] 決定 4 の「最終具体化状態と `List` の一致」検査の実装。これは `VerifyWatchStream`（`core/k8sdiff/canonical.go:488-601`）に実装されておらず、どの ADR も受け持っていない。足すときは、除外を `List` の側にも当てなければならない。

## 根拠（調査結果・出典）

### (a) リポジトリの事実（2026-11-30 に確認）

- `grep -n "kube-root-ca" core/k8sdiff/*.go` が返すのは `scenarios_k8sdiff_test.go:1384`（S06）の 1 行だけである。
- S02：`newIsolatedNamespace`（`:916`）のあとに a・b を作り、`sendInitialEvents` の Watch を開く（`:942`）。`ExpectedInitial: {"a": "1", "b": "1"}`（`:1009`）、`ExpectedFinal`（`:1015`）。S03：Watch（`:1045`）、`ExpectedInitial: {}`（`:1098`）。S04：Namespace（`:1119`）の直後に `k8s.List`（`:1127`）で開始 RV を取り、`resourceVersion` 指定の Watch（`:1139`）。`ExpectWatchList: false`（`:1201`）。S06：`nsA` を `k8s.List`（`:1375`）して名前で除く（`:1384`）。
- ConfigMap の一覧・監視は S02・S03・S04・S05（`:1248`）・S06 だけである。S01 とそれ以降の ConfigMap の操作は、名前を指定した `Get`・`Put`・`ServerSideApply` である。
- `collectK8sStream`（`:614-642`）は `metadata.name` と `resourceVersion` を読んで `StreamEvent` を作るだけで、名前では捨てない。`collectNayutarStream`（`:644-694`）も同様である。`newIsolatedNamespace`（`:223`）は 39 箇所から呼ばれる共有ヘルパーである（定義の行を除いた grep の件数）。
- `VerifyWatchStream`（`core/k8sdiff/canonical.go:488-601`）の構造。`WatchOracleExpectation`（`:477-483`）は純粋で、タグ無しのファイルにある。初期集合は `initialObserved`、初期の後は `postInitial`、最終状態は **ストリームのイベントだけから畳み込んだ** `materialized` を、`ExpectedInitial`・`ExpectedAfter`・`ExpectedFinal` と比べる。`List` は使わない。重複は `seenEvents` で、リビジョンは `RevOrderOracle`（`:101-174`）の `RecordEvent`（`rev < lastRev` またはキー別に増えない）と `RecordBookmark`（直前より小さい）で見る。初期集合の段階のイベントは、全体のリビジョンには渡らず（`oracle.byKey[ev.Key] = ev.Rev` だけ）、`rev >= 1` と重複だけを見る。
- Nayutar 側の選択肢は `wire.WatchOptions{FromRev, SendInitialEvents, Name}`（`core/wire/client.go:31-35`）と `resource.ListOptions{AtRev, Limit, Continue}`（`core/resource/objects.go:581-585`）だけである。`grep -rniE "labelselector|fieldselector" core/wire core/resource` は何も返さない。
- Nayutar 側のどのシナリオも `kube-root-ca.crt` を作らない（上の grep）。

### (b) 一次資料（kubernetes v1.37.0 のタグ。本 ADR のために開き直した）

- 作る側。`pkg/controller/certificates/rootcacertpublisher/publisher.go`：名前は `RootCACertConfigMapName = "kube-root-ca.crt"`（`:42`）。Namespace の追加・更新が `AddEventHandler`（`:74-77`）で `namespaceAdded`・`namespaceUpdated` を呼び、`syncNamespace` が lister で `IsNotFound` のとき `Create` する（`:199`）。
- 書き換えの条件。`syncNamespace` は、データが `ca.crt` と等しく、説明の注釈が空でないときは何もしない（`reflect.DeepEqual` の `return nil`、`:217-223`）。書くのは差があるときだけで（`Update`、`:234`）、`rootCA` は `NewPublisher` の引数として 1 度だけ与えられる（`:55-58`。`cmd/kube-controller-manager/app/certificates.go:275`）。したがって、通常の動作では、作ったあとに `MODIFIED` が来る原因は無い（ソースの読み。誰かが変えた場合、コントローラが再起動して CA が変わった場合は別）。`configMapUpdated`・`configMapDeleted`（`:128-150`）は、この名前の更新・削除で Namespace を再同期するだけである。
- 存在の保証。`test/e2e/auth/service_accounts.go:880-888`：`Testname: RootCA ConfigMap test`、`Description: Ensure every namespace exist a ConfigMap for root ca cert. 1. Created automatically 2. Recreated if deleted 3. Reconciled if modified`、`framework.ConformanceIt("should guarantee kube-root-ca.crt exist in any namespace", ...)`。
- 参照する側。`plugin/pkg/admission/serviceaccount/admission.go:166`（`if s.MountServiceAccountToken && shouldAutomount(serviceAccount, pod)`）、`:499-506`（`ConfigMapProjection`、`Name: "kube-root-ca.crt"`、`Key: "ca.crt"`）。
- 上流の watch テスト。`test/e2e/apimachinery/watch.go:382-398` の `watchConfigMaps` は `LabelSelector` を入れ、`protocol.go:68` は `FieldSelector: fields.SelectorFromSet(fields.Set{"metadata.name": configMapName})` を入れる。**この 2 ファイルは、待つことも名前で除くこともせず、セレクタで避けている。** ほかのテストは違う。`watchlist.go:64`・`:107`・`:112` の WatchList の e2e は、ConfigMap ではなく Secret に、ラベルセレクタ `watchlist=true` を付けている。`resource_quota.go:339-357` の適合性テスト（ConfigMap の使用量を数える）は、ConfigMap の個数が 15 秒落ち着くまで `List` を繰り返してから数え始める（コメントは「On contended servers the service account controller can slow down」）。つまり上流は、セレクタで避ける・別のリソースを使う・個数の落ち着きを待つ、の 3 通りを使い分けていて、名前で除く方法は使っていない。
- 調査報告（二次資料）の内容と、上の一次資料の読みは、本 ADR で再確認した。

### (c) 実行した検証（実クラスタではない）

リポジトリの外に置いた試験を `go test -overlay` でパッケージに足して、純粋オラクルに合成したストリームを与えた（作業ツリーは変えていない）。試験ファイルはリポジトリに入れていない。実行は、リポジトリのルートから `go test -overlay <overlay.json> -count=1 -v -run <試験名> ./core/k8sdiff/` の形で行った。

- 名前を除いたとき、S02・S03・S04 は、`kube-root-ca.crt` が初期集合に入る場合とあとから届く場合の両方で、`VerifyWatchStream` を通った。除かないと全件失敗した（S02：`watch initial set mismatch: got=map[a:1 b:1 kube-root-ca.crt:] want=map[a:1 b:1]`、後続の場合 `watch delivered unexpected post-initial events for "kube-root-ca.crt"`。S03：`watch initial set mismatch: got=map[kube-root-ca.crt:] want=map[]`。S04：後続の `ADDED` でも `MODIFIED` でも `unexpected post-initial events`）。S02 の除いたあとの 2 本の列は、リビジョンを除いて同一だった（`identical modulo Rev: true`）。S02 は競合のどちらの結果でも、除外なしでは失敗する。
- 除外を「イベントを `VerifyWatchStream` の前に取り除く」形にすると、リビジョンの検査が隠れる。除かない場合の出力と、取り除いた場合の出力は次のとおりである。
  - 除いたイベントより小さいブックマーク：除かない `bookmark revision regressed: prev=20 cur=10`、取り除くと `<nil>`。
  - 除いたイベント自体のリビジョンの逆行：除かない `stream revision regressed on "kube-root-ca.crt": prev=8 cur=3`、取り除くと `<nil>`。
  - 除いたイベントの重複：除かない `duplicate event (ADDED, kube-root-ca.crt, rev=7)`、取り除くと `<nil>`。

  決定 4 は、この 3 件を、除外後も検出し続けることを求めている。その後、決定 4 を文面どおりに実装した試験用の検証関数（除外したイベントを `initialObserved`・`postInitial`・`materialized` に入れず、重複・`rev >= 1`・`RevOrderOracle` には渡す）を書いて 2026-11-30 に走らせた。上の 3 件は、現行の `VerifyWatchStream` と同じ誤りを返した（`bookmark revision regressed: prev=20 cur=10`、`stream revision regressed on "kube-root-ca.crt": prev=8 cur=3`、`duplicate event (ADDED, kube-root-ca.crt, rev=7)`）。除外した名前が初期集合に入る場合とあとから届く場合は、どちらも `<nil>` だった。
  一方、初期集合の中で同じキーが 2 回現れる場合は、決定 4 の前半だけを実装すると見落とす。除外した名前が初期集合に 2 回現れる合成ストリームでは、現行は `watch event[3]: duplicate initial key "kube-root-ca.crt" before initial-events-end bookmark` を返し、文面どおりの実装は `<nil>` を返した。除外しない名前（`b`）の重複は、どちらも検出した。決定 4 が「初期集合の中の重複の検査は除外した名前も対象」と明記するのは、このためである。
- 初期集合の段階では、除外の有無にかかわらず、`initial-events-end` のブックマークが初期イベントのリビジョンより小さいものを通す（`endBelowInitial` が `<nil>`）。これは除外と無関係な、現在の `RevOrderOracle` の性質であり、本 ADR は変えない。

### (d) 予測・意見・確かめていない範囲

- 予測：S02・S03 は、現在のコードのままでは、除外なしで失敗する。上の実行で、競合のどちらの結果でも失敗した（オラクル単体）。実クラスタで `kube-root-ca.crt` がどちらの結果になる頻度かは測っていない。S04 の予測は、あとから届く場合だけ失敗する競合の型なので、実クラスタの 1 回の合格では否定できない。[[0048]] が S31・S32 を「結果が揺れる」として扱ったのと同じである。
- [[0048]] 決定 3 との関係。同決定は、予測に従う修正を、最初の実クラスタ実行の失敗を根拠にして行うと定める。他方、既知の欠陥は「コードの事実」で、実行を待たずに直してよいと定める。S02・S03・S04・S06 への除外の適用は、既知の欠陥 1（S02・S03 が名前を除かず、S06 だけが除いている、というコードの事実）を理由として、最初の実行の結果（予測どおりに失敗したか否か）にかかわらず行う。S02〜S04・S06 の変更は、最初の実行（S05 を変えない）を引用する PR に入れる。予測の判定（S02・S03 が実際に失敗したか、S04 が競合で揺れたか）は、最初の実行の出力を、修正の PR に書く。
- 確かめていない範囲：
  - 実クラスタでのすべての挙動。除外した名前の `ADDED` が実際にどの位置に届くか、`kube-root-ca.crt` が `MODIFIED` で届くことがあるか。
  - 本 ADR が求める実装そのもの（2 つの入口を持つ除外の関数と、`VerifyWatchStream` の拡張）の実行。上の実行は、合成したストリームに対する、除かない・取り除く・文面どおりの試験用実装の 3 通りだけである。
  - KWOK の仮想 Node 上の Pod が `kube-root-ca.crt` の volume を要求するか（除外の決定には効かない）。
  - v1.37.1 以降のパッチでの変更、controller-manager の無効化の可否（採らないので調べていない）。

## 検討した代替案

- **Namespace の作成後に `kube-root-ca.crt` の出現を待つバリアを足し、そのうえで除外する（前の案）。** 除外があれば、バリアは何も判定を変えない。上の実行で、除外すれば、初期集合に入る場合とあとから届く場合のどちらでも、比べる 2 本の列がリビジョンを除いて同一であり、`VerifyWatchStream` の結果も同じだった。バリアが加えるのは失敗の経路だけである。controller-manager がタイムアウトより遅いと 4 本のシナリオが赤くなり、[[0048]] 決定 5 により、7 日間の連続記録が 0 に戻る。バリアを `newIsolatedNamespace`（39 箇所から呼ばれる共有ヘルパー）に置くと、このヘルパーを呼ぶすべてのシナリオが controller-manager に依存する。シナリオ側に置いても、4 本が依存する。得るものが無く、失うものがあるので採らない。逆の側の事実も記す。レビューは、S04 だけなら、バリアで足りることを示した（バリアのあとに `List` すれば、この ConfigMap は一覧に入り、あとから届く `ADDED` は無い）。S02・S03 はバリアだけでは足りない。この ConfigMap が初期集合に必ず入るので、期待集合と一致しない。バリアだけの案は採れず、除外が要る。除外を採ると S04 も同じ関数で済むので、S04 にだけバリアを残す理由は無い。
- **両系統にラベルセレクタを付ける（上流の `watch.go` の作法）。** 除外が確実で、上流が使う。採らない理由は 2 つある。(1) S02 は `sendInitialEvents` と `NotOlderThan` の WatchList を、セレクタ無しの要求で試す。セレクタを付けると、cacher のフィルタの経路が被試験物に入り、試験の対象が変わる。(2) Nayutar の `List` と `Watch` はセレクタを持たない（上の確認）。対称に付けるには、製品に機能を足すか、Nayutar 側だけ手で絞るかになり、後者は比較を偽物にする。Kubernetes 側だけに付けると、`EQUIV` が非対称になる。
- **`metadata.name!=kube-root-ca.crt` の field selector。** 同じ理由で採らない。上流の `protocol.go` の field selector は名前の一致で、別の目的である。
- **別のリソース（上流の WatchList の e2e の Secret）で watch のシナリオを行う。** 自動で作られるオブジェクトが無い。しかし [[0058]] は `410 Gone` のために、その対象リソースの watch cache を無効にする。S01〜S04 が同じリソースを使うと、cacher と WatchList の経路を試さなくなる。ConfigMap を残して、自動作成の 1 件を除く方が、試す経路を変えない。
- **個数が落ち着くまで待つ（上流の `resource_quota.go` の作法）。** 15 秒の待ちと、「落ち着いた」ことの判定が要る。上のバリアと同じ失敗の経路があり、比較の判定は変わらない。採らない。
- **controller-manager の `--controllers` で publisher を外す。** 自動マウントする Pod が存在しない ConfigMap を参照しうる（上述のとおり調査報告の【意見】）。存在は適合性テストが保証するので、保証を破る構成で差分を取ることになる。採らない。
- **Kubernetes 側の期待集合に `kube-root-ca.crt` を入れる。** `EQUIV` が非対称になる（Nayutar の期待集合には無い）。あとから届く場合の競合も残る。
- **除外した件を、リビジョンの検査からも外す（イベントを事前に取り除く）。** 実装は最も小さい。しかし上の実行で、ブックマークの逆行、除外した名前自体のリビジョンの逆行、その重複の 3 件が見えなくなった。[[0041]] 決定 4 の不変条件を弱めるので採らない。
- **`kube-` や `.crt` の接頭辞・拡張子で除く。** オラクルが本物の差分を隠す余地が広がる。完全一致 1 つだけにする。

上流から取るのは、「Kubernetes 自身が作るオブジェクトが比較に混ざることを、テスト側が認めて扱う」姿勢と、`resource_quota.go` が示す、ConfigMap の個数は controller の動きで変わるという事実である。セレクタで避ける・別のリソースを使う・個数を待つ作法は取らない。名前の完全一致で除くこと、リビジョンの検査を除外の外に置くこと、除外を Kubernetes 側だけに適用して Nayutar 側では失敗にすることは、Nayutar の差分オラクルの設計である。

## 影響とトレードオフ

- **得るもの**：
  - S02・S03・S04・S06 の Kubernetes 側の比較が、この ConfigMap の競合に左右されない（オラクル単体の実行で確認）。
  - 被試験の要求の形が変わらない。S02 は、WatchList の要求のまま試される。
  - controller-manager の速さに依存する待ちが増えない。バリアが無いので、環境が遅いことを理由に 4 本が赤くなる経路が増えない。
  - 除外の経路が 1 本になる。S06 の個別の処理が無くなる。
- **失うもの**：
  - 名前が `kube-root-ca.crt` の ConfigMap に起きる差分は、これらのシナリオでは見えなくなる（決定 7）。ただしリビジョンの順序・重複・ブックマークは、この名前についても検査が続く（決定 4）。
  - 除外の仕組みを、`VerifyWatchStream` の入力に足す必要がある（現在の `WatchOracleExpectation` にその欄は無い）。
- **引き受けるリスク**：
  - 除外の実装が決定 4 を破ると、リビジョンの検査が弱まる。純粋核の単体試験と、上の 3 件の再現で防ぐ。
  - Kubernetes の将来の版で、自動作成の ConfigMap が増える、または名前が変わると、除外の対象から漏れる。そのときは同じ形で名前を足す ADR が要る。本 ADR は決めない。
  - 最初の実クラスタ実行で、`kube-root-ca.crt` 以外に由来する不一致が出る可能性は、本 ADR の範囲外である。
- **今後の検証ゲート**：
  - 純粋核の試験（実装 PR で足す。タグ無し）：`go test -race -count=1 ./core/k8sdiff/...`。(1) 除外ありで S02・S03・S04 の合成ストリーム（初期集合に入る場合・あとから届く場合）が通ること、(2) 除外なしでは `watch initial set mismatch`・`unexpected post-initial events` で失敗すること、(3) 除外した名前の、ブックマークの逆行・自身のリビジョンの逆行・重複・初期集合の中での 2 回の出現が、除外ありでも失敗すること、(4) Nayutar 側用の入口に、この名前のイベントを渡すと失敗すること。除外の関数を削除する変更が、このどれかを赤くすること。
  - 静的検査：`go vet -tags k8sdiff ./core/k8sdiff/... && go test -c -tags k8sdiff ./core/k8sdiff`。
  - オラクル：実クラスタでの `k8s-diff` の最初の実行。S02・S03・S04・S06 が通ること（S04 が通ることは、[[0068]] が既知の欠陥として記録する S04 の `FromRev` の修正を前提とする）、[[0048]] 決定 3 の予測がどう判定されたかを、修正の PR に実行 ID と出力で書く。
  - 撤回の条件：最初の実行で、除外後も S02〜S04・S06 のどれかが `kube-root-ca.crt` に由来する不一致で失敗するなら、本 ADR の決定を見直す。

## 関連ADR

- [[0018]]：決定 1 の「偽陽性 0 件」を満たすために、競合を除く。
- [[0041]]：差分オラクルの設計。決定 4 の不変条件を、除外した名前についても保つ。
- [[0048]]：既知の欠陥 1 と、S02・S03・S04 の予測の出所。決定 3・決定 5 との関係は根拠節に書いた。
- [[0058]]：S05 の `410 Gone` の起こし方と対象リソース。S01〜S04 の ConfigMap の経路を残す理由に関わる。S05 は本 ADR の対象外である。
- [[0068]]：S05 の操作列。本 ADR は決めない。
- [[0060]]・[[0061]]：節点障害のシナリオ。本 ADR は決めない。
