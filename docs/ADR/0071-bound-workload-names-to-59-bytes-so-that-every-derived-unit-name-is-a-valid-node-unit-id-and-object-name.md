---
title: workload の名前を 59 バイト以下に制限し、作成の時点で強制して、導かれる子 unit の名前がすべて有効なノードの unit id かつオブジェクト名になるようにする
status: accepted
date: 2026-11-30
depends-on: ["0027", "0037", "0051", "0046", "0053"]
---

# 0071: workload の名前を 59 バイト以下に制限し、作成の時点で強制して、導かれる子 unit の名前がすべて有効なノードの unit id かつオブジェクト名になるようにする

## コンテキスト

workload コントローラの調整核 `ReconcileWorkload` は、子 `unit` の名前を `UnitName(workloadName, i) = workloadName + "-" + i` で決める（`core/controller/workload.go:24-26`、使用は `workload.go:76`）。核が名前を検査するのは workload 自身の名前だけで、子の名前の検査は無い（`workload.go:37`）。子の名前には 2 つの有効性がある。

- オブジェクト名：1〜253 バイトの DNS サブドメインである（`core/store/keyspace/validate.go:47-49`）。
- ノードの unit id：63 バイト以下である。承認済みの [[0037]] は、`unit` オブジェクトからノードの実行設定への写像で「`id` は `name`」と決めている（`docs/ADR/0037-*.md:54`）。コードは `core/work/bridge.go:18,48-50`（`maxNodeUnitIDLen = 63`、超える名前を拒否）と `core/node/node.schema.lkal:136-141`（`unit` の `id` の `max-length = 63`）である。

したがって workload 名が長いと、子の名前はまずノードの上限（63）を超え、さらに 251 バイトを超えるとオブジェクト名の上限（253）も超える。

[[0053]] のレビュー（Opus、スクラッチの Lean ファイル）は、Lean モデルの `Init` を満たす状態（キャッシュがストアに等しい）で、252 バイトの workload 名が 254 バイトの子の名前を作り、`reconcileWorkload` の出力に範囲外の create が入ることを示した。モデルでは、この前提が次の 2 か所に現れる。

- `workloadDesiredStable`（`spec/Nayutar/Esr.lean:1152-1158`）の最後の連言 `∀ i, i ∈ List.range d.spec.replicas → isSubdomain (unitName d.name i) = true`。ESR の 3 定理はこれを仮定として受け取る。
- `reconcileWorkload_inScope` の前提 `hChild`（`spec/Nayutar/Proofs/Esr.lean:1212-1218`）。収束の証明は `workloadDesiredStable` から `hChild` を取り出して渡している（`Proofs/Esr.lean:2066,2139`）。

どちらも、ストアが受け付ける入力から導けない。`StoreWellFormed`（`Esr.lean:1070-1078`）は、子の名前も workload 名の上限も `replicas` の上限も要求しない。

制約は次のとおりである。

- `spec/Nayutar/Esr.lean` と `Statements/` はユーザーの所有である。モデルと主張の変更は「ユーザーが適用する」。
- 人間が書く宣言は LKAL で書く。LKAL の構文や検査は Nayutar 側で作り直さない。
- 未配備（G0）で、既存のオブジェクトは無い。保存済みのオブジェクトに対しては、上限を締めると壊れ、緩めると壊れない。

## 決定

**workload のオブジェクト名を 59 バイト以下に制限し、制限は作成の時点（`Create` と `Apply` の作成経路）で強制する。これにより、導かれる子 unit の名前 `<name>-<index>`（`index` は 999 以下）は常に 63 バイト以下になり、有効なノードの unit id であり、同時に有効なオブジェクト名でもある。**

以下は、この決定の条件と境界である。

1. **59 の式。** 制限 = (ノードの unit id の最大長) − (区切り `-` の長さ) − (添字の十進表記の最大桁数) = 63 − 1 − 3 = **59**。
   - 添字は `0 .. replicas-1` である（`workload.go:75`、`Esr.lean:733`）。`replicas` の上限は `workload` スキーマに宣言済みである（`core/work/workload.schema.lkal:110` の `max = 1000`）。最大の添字は 999 で 3 桁である。
   - 59 ≤ 249 なので、オブジェクト名の上限（253）から導く値 253 − 1 − 3 = 249 も同時に満たす。253 の側は 63 の側に含まれる。
   - `replicas` の上限が将来変わるときは、式に従って名前の制限も変える。この連動を確かめる Go の試験（スキーマの `max` から式が成り立つこと）は実装の範囲である。
2. **強制は作成のときだけ。** 名前はキーの一部で、作成後に変わらない。毎回の書き込み（`Update`・`Patch`・`PatchStatus`・`UpdateStatus`・`Apply` の更新経路）で検査すると、制限を改定するたびに既存のオブジェクトの更新と status の書き込みが拒否される。作成の入口は `Create`（`core/resource/objects.go:489`）と `Apply` の作成経路（`applyCreate`、`objects.go:1072-1124`）である。
3. **強制の方法はこの ADR が決めない。** 少なくとも次の 2 つがあり、別の決定として、実装するときに選ぶ。
   - kind スキーマの `meta/name` に `max-length` を宣言し、`Objects` が検査する。一般の機能になるが、現在 `Objects` が検査するのは `spec` と `status` だけで（`core/resource/schema.go:218-227` の `validateSpec`、`:229-241` の `validateStatus`）、`meta` の宣言は compile 時に検査されるだけで使われない（`schema.go:93-103`）。`meta` を `.record` として宣言する必要があり（`schema.go:99`）、封筒の他の欄との関係（開く、または全欄を宣言する）は未確認である。
   - `core/work` の受理の段階に、workload 専用の検査を置く。
   なお検査の位置について、承認済みの [[0027]] は決定 5 で「種別スキーマによる値検証は…`envelope` の遷移の直後…に行う」と決めている（`docs/ADR/0027-*.md:51`）。コードでは `envelope.Create` が `objects.go:526`、`validateSpec` が `:530` で、検証は封筒の遷移の後に来る。
4. **Lean 側。** 次はユーザーが適用する。エージェントは書かない。
   - `spec/Nayutar/Esr.lean`：`ClusterConfig` に `workloadName.length ≤ 59` を足す。`replicas ≤ 1000` は **ストアの不変条件**にする（`StoreWellFormed` の連言と、`mutateDesired` の `spec'` に対するガード。スキーマの `max = 1000` を写す）。`workloadDesiredStable` の最後の連言は、この 2 つから導く補題の結論に置き換える。
   - `replicas ≤ 1000` を望ましい状態 `d` にだけ置いても、キャッシュの `hChild` は放電できない（根拠の節 3）。キャッシュは [[0053]] の性質 2（ストアの不変条件がキャッシュの内容にも成り立つ）を通じて不変条件を受け継ぐ。
   - **要求。** workload を書くすべての手が `replicas ≤ 1000` を保つこと。`mutateDesired` と `Next` の手だけでは足りず、開いた仕様（`OpenWorkloadNext`）の環境の手 `wlPeerEnvStep`（`Esr.lean:1365-1372`）も含む。この手は故障停止の前には workload を自由に書け、`Rely` は停止前には何も縛らない（根拠の節 3(b)）。開いた仕様の環境の枝の書き換えは [[0056]] の範囲であり、この義務はそこに記録される。本 ADR はその義務の理由（実行した反例）を与える。
   - 導出の補題（`Proofs/Esr.lean`。エージェントが書ける）：「`isSubdomain name` かつ長さ 59 以下かつ `i < 1000` ならば、`isSubdomain (unitName name i)`」。未証明である。
   - 「望ましい状態（`DesiredWorkload`）の整形性」という述語は `Esr.lean` に無い。足す場所はユーザーが決める。
5. **DRT の境界の事例（59 で計算し直す）。** `esr` スイートの `reconcile_workload` の生成器は名前を `web`・`api`・`worker` から選び、`replicas` は 0〜3 である（`core/drt/esr_drt_test.go:812-813`）。制限に届く入力は生成されない。
   - 名前 59 バイトと `replicas = 1000`：すべての子の名前が 63 バイト以下で、両側の `in_scope` が真。
   - 名前 60 バイトの workload は作成の時点で拒否される（受理の側の試験）。
   - 核の側の挙動の固定として、制限を超える名前（例：名前 250 バイトと `replicas = 101` で 254 バイト）で、Go と Lean が同じ出力（範囲外の作成要求）を返すことを確かめる。
6. **本 ADR が決めないこと。**
   - 強制の方法（3）。
   - 名前の文法そのもの。
   - 子の名前の導き方の変更（[[0072]] の要求の規律と、[[0053]] のキャッシュのモデルにも立ち入らない）。
   - `unit` の `meta` に制限を置くかどうか。
   - **名前の文法の食い違い。** 本 ADR が縛るのは名前の長さだけである。オブジェクト名の文法（英数字と内部の `-`。連続する `-` を許す）と、containerd のコンテナ id の文法は一致しない。たとえば `my--app` はオブジェクト名・`ToNodeUnit`・ノードのスキーマの `pattern`・netns の検査をすべて通るが、containerd は id として拒否する（根拠の節 2(c)）。59 バイト以下でも、受理され、モデルの上では収束し、ノードでは実行できない名前が残る。この食い違いの持ち主は本バッチのどの ADR にも無く、別の決定を要する。

## 根拠（調査結果・出典）

### 1. リポジトリの事実（2026-11-30 に実行・確認）

- 子の名前と核の検査：`core/controller/workload.go:24-26`（`UnitName`）、`:37`（`ValidateName(wl.Name)` のみ）、`:75-76`。
- 名前の文法：`core/store/keyspace/validate.go:23-38`（要素は英数字と内部の `-`）、`:47-67`（全長 1〜253）。ラベル 63 の検査は `validateLabel`（`:40-44`）にあるが、サブドメインの要素には使われない。
- 範囲検査：`core/controller/scope.go:222-224` の `InScope` が書き込みの前に `keyspace.ValidateName(req.Object.Name)` を呼ぶ。
- ノード側：`core/work/bridge.go:18`（`maxNodeUnitIDLen = 63`）、`:48-50`（超えると拒否）、`core/node/node.schema.lkal:136-141`。`ToNodeUnit`（`bridge.go:41`）の本番の呼び出し元は無い（`grep -rn ToNodeUnit --include=*.go .` の結果は定義とその試験のみ）。
- unit id はそのままコンテナ id になる：`core/node/runner.go:244`（`ContainerSpec{ID: r.unit.ID, …}`）→ `core/node/containerd/adapter.go:272`（`a.client.NewContainer(leaseCtx, spec.ID, …)`）。
- `replicas`：`core/work/workload.schema.lkal:110`（`max = 1000`）。核（`workload.go:41-43`）は 0 未満だけを拒否する。
- 検査の位置：`core/resource/objects.go:526`（`envelope.Create`）→ `:530`（`ks.validateSpec`）。`Apply` の作成経路は `:1120` → `:1124`、更新経路は `:1217`。
- `meta`：`core/work/*.schema.lkal` に `meta` を宣言したものは無い（`grep -n meta core/work/workload.schema.lkal` は空）。
- 開いた仕様の環境の手：`Esr.lean:1365-1372`（`wlPeerEnvStep`。直前の行為者が placement なら workload・units・nodes を自由に変えられ、制約は `s.faultsStopped = true` のときだけ）、`:1384-1385`（`OpenWorkloadNext`）。
- Lean：`Esr.lean:66-69`（`isSubdomain`）、`:90-91`（`unitName`）、`:1070-1078`（`StoreWellFormed`）、`:1152-1158`、`:1223-1234`（`mutateDesired` はガードを持たない）、`Proofs/Esr.lean:1212-1218,2066,2139`。

### 2. 実験（リポジトリの外のスクラッチ。リポジトリは変えていない）

**(a) ノードの unit id の上限（`go test -count=1 -overlay <スクラッチ>/overlay_work.json -run TestScratchNodeUnitIDBound -v ./core/work/`）。** 試験は `core/work/` に一時的に載せたもので、`ToNodeUnit` 相当のノード側の検査を、名前の長さ n と添字 i で当てる。今日の出力（`unitLen` は `<name>-<i>` の長さ）：

```
wl=59 i=0 unitLen=61 objectNameOK=true nodeOK=true
wl=59 i=100 unitLen=63 objectNameOK=true nodeOK=true
wl=59 i=999 unitLen=63 objectNameOK=true nodeOK=true
wl=60 i=99 unitLen=63 objectNameOK=true nodeOK=true
wl=60 i=100 unitLen=64 objectNameOK=true nodeOK=false
wl=61 i=9 unitLen=63 objectNameOK=true nodeOK=true
wl=61 i=10 unitLen=64 objectNameOK=true nodeOK=false
wl=62 i=0 unitLen=64 objectNameOK=true nodeOK=false
wl=249 i=0 unitLen=251 objectNameOK=true nodeOK=false
wl=249 i=999 unitLen=253 objectNameOK=true nodeOK=false
```

名前 59 バイトは添字 999 まですべて `nodeOK=true`。60 バイトは添字 100 から、61 バイトは添字 10 から、62 バイト以上は添字 0 から `false`。249 バイトは `objectNameOK` が真でも、すべて `nodeOK=false` である。

**(b) 長い名前の調整（`go test -count=1 -overlay <スクラッチ>/overlay.json -run TestScratchLongName -v ./core/controller/`。`memstore` の `Objects` と実の `ScopedClient`・`ExecuteWorkloadReconcile`）。** 今日の出力の要点：

- 251 バイト：workload の作成も 3 回の調整もエラー無し。子 unit が 1 件保存され、workload に status が付いた。
- 252・253 バイト：`Objects.Create` は成功。調整は 3 回とも `controller: request out of scope: invalid object name "…-0"` を返し、`scopeViolations` は 1・2・3 と増え、保存された unit は 0 件、`HasStatus=false`。
- 254 バイト：`Objects.Create` が `envelope: malformed: meta/name: keyspace: invalid: name length 254 must be 1..253` で拒否。

つまり 252 バイト以上の名前の workload は、現状では保存でき、調整のたびに範囲外で失敗し、status にも記録が残らない（`roc.go:420-427`、`runner.go:256-270` を読むと、この種のエラーは再投入されない）。60〜251 バイトの名前は、今は作成の時点で受理される（`ToNodeUnit` に本番の呼び出し元が無く、ノードの上限は作成の経路のどこでも検査されない）。59 の制限は、この 2 つの領域をどちらも作成の時点で除く。

**(c) 名前の文法の食い違い（containerd）。** 第 3 のレビューが、リポジトリの外のスクラッチの試験を overlay で `core/work/` に載せて実行した（`go test -count=1 -overlay <スクラッチ>/overlay.json -run <試験名> -v ./core/work/`。今日の再実行）。`my--app` の行：

```
wlLen=7 wl="my--app" i=0 unit="my--app-0" wlObjOK=true unitObjOK=true toNodeUnitOK=true schemaPatternOK=true netnsOK=true containerdIDOK=false
```

`identifiers.Validate` は containerd v2.3.7（`github.com/containerd/containerd/v2@v2.3.7`）の `pkg/identifiers/validate.go:52-62` にあり、最大長 76（`:35`）と、`:42` の `identifierRe`（`reAnchor(alphanum + reGroup(separators+reGroup(alphanum)) + "*")`。`alphanum = [A-Za-z0-9]+`、`separators = [._-]`、`reAnchor` は `^…$`）で検査する。展開すると `^[A-Za-z0-9]+(?:[._-](?:[A-Za-z0-9]+))*$` で、区切りの連続（`--`）は通らない。`my--app` は区切りが連続するため拒否される。コンテナの作成がこの検査に当たることは、同じモジュールの `core/metadata/containers.go:324`（`identifiers.Validate(container.ID)`）の読みである。実際のコンテナ作成での拒否は実行していない。

### 3. Lean の確認

**(a) 閉じたモデル（`cd spec && lake env lean <スクラッチ>/ChildBound.lean`。スクラッチの Lean ファイル。リポジトリのモデルは変えていない）。** 今日の出力の 4 行（`#eval` の結果）と意味：

```
(true, 3, 1001, 3)
true
(4, 0)
(1002, [254])
```

- 1 行目：故障停止済み（`true`）、ストアの `replicas` が 3、workload のキャッシュの `replicas` が 1001、`generation` が 3。
- 2 行目：望ましい状態側（3 個の子）の連言が成り立つ。
- 3 行目：ストアから計算した出力は 4 件で、範囲外は 0 件。
- 4 行目：キャッシュから計算した出力は 1002 件で、範囲外の作成が 1 件（254 バイトの名前）。

この状態には `Init` から `Next` の 4 手（`mutateDesired` で `replicas` を 1001 に、キャッシュの同期、`mutateDesired` で `replicas` を 3 に、`stopFaults`）で着く。名前は 249 バイトで、`ClusterConfig` の上限を 249 としても満たす。つまり `replicas ≤ 1000` を望ましい状態にだけ置いても、キャッシュの `hChild` は放電できない。ストアの不変条件にしてガードを `mutateDesired` に置けば、1001 の手が無くなるので、この経路は消える。なお名前の長さ 59 の制限の下では、`replicas = 1001` の子の名前は最長で 59 + 1 + 4 = 64 バイトで、同じ穴は ノードの上限の側に現れる。したがってガードは 59 でも要る。

ガードが要る理由は、Lean の `Nat` に上限が無いことである。モデルはノードの unit id の上限（63）を持たない。（Go の側のノードの上限は別の話で、59 の式の 63 がそれにあたる。）

同じファイルの別の確認：`unitName` の添字の桁数は Lean（`("999","w-999","w-1000")`）と Go（`strconv.Itoa`）で一致する。

**(b) 開いた workload 仕様（`cd spec && lake env lean <スクラッチ>/OpenEnvBound.lean`。スクラッチの Lean ファイル）。** このファイルは、59 バイトの名前（`ClusterConfig` の上限を満たす）で、開いた仕様 `OpenWorkloadNext` の手を 4 つ通す。`mutateDesired` は使わない。(1) 故障停止の前に、環境の手 `wlPeerEnvStep`（直前の行為者を placement とする枝）が workload の `replicas` を 10^194 + 1 に書く。(2) workload のキャッシュがストアに同期する。(3) 環境の手がもう一度書いて、`replicas` を 3 に戻す。(4) `stopFaults`。各手が `OpenWorkloadNext` の手であること、停止前なので `Rely`（`workloadRelyStep`）が自明に成り立つことを、同じファイルが定理として確かめる。今日の出力：

```
(true, 3, true)
(255, false)
'cache_hChild_fails' depends on axioms: [propext, Classical.choice, Quot.sound]
```

1 行目：故障停止済み、ストアの `replicas` は 3、キャッシュの `replicas` は 10^194 + 1 に等しい。2 行目：キャッシュの範囲内の添字 10^194 の子の名前は 255 文字で、`isSubdomain` が偽。`cache_hChild_fails` は「キャッシュの全添字で子の名前がサブドメイン」が偽であることの定理で、公理は標準の 3 つだけである。したがって `mutateDesired` のガードと `StoreWellFormed` への連言だけでは、開いた仕様でキャッシュの `hChild` は放電できない。環境の手が `StoreWellFormed` を保つことを、停止の前にも課す必要がある（決定 4 の要求）。[[0053]] の性質 2 は `Next` についてだけ保存を述べる。

### 4. 一次情報

- 開いた（2026-11-30）：Kubernetes v1.37.0 の `staging/src/k8s.io/apiserver/pkg/storage/names/generate.go`。`maxNameLength = 63`、`randomLength = 5`、`MaxGeneratedNameLength = maxNameLength - randomLength`。`GenerateName` は `base` が `MaxGeneratedNameLength` を超えると切り詰めてから 5 文字の乱数を付ける。Kubernetes の `generateName` は検証ではなく生成側で切り詰める。
- 開いていない【未確認】：StatefulSet の Pod 名（`<name>-<ordinal>`）が DNS ラベルでなければならないために、長い StatefulSet が受理された後に Pod の作成で失敗する、という先例。一次資料を今日開いていないので、根拠にしない。
- Nayutar の `UnitName` は決定論的で、核の削除の選択（`workload.go:101-114`）と Lean モデル（`Esr.lean:736`）が名前の一致に頼る。乱数の接尾辞は使えない。

### 5. 予測・意見

- 補題の導出が通る見込みは、`isSubdomain` が全長と文字種だけを見ることにもとづく。証明はしていない。
- 受理（作成）での拒否が、調整での失敗より利用者に早く伝わる、という評価は意見である。ただし (b) の実験は、後者では workload が記録も無く収束しないままになることを示している。

### 確かめていない範囲

- 実際の containerd に対するコンテナ作成の拒否（`Validate` の規則の読みと直接呼びだけを確かめた）。実コンテナ id の文法と、オブジェクト名の文法の食い違いの全体（`my--app` 以外の例、`.` の連続など）は網羅していない。
- 開いた workload 仕様の環境の手を書き換えた後の `StoreWellFormed` の保存。強化後のモデルは存在せず、証明は無い。
- 実際の `etcd` に対する挙動（実験は `memstore`）。
- 強制の方法（3）を実装したときの `CompileKindSchema` の不変条件（`meta` に `default` や `.ref` を置けない）との相互作用、`meta` を開くか全欄を宣言するか。
- ノードの unit id の `pattern`（小文字の英数字と `._-`）とオブジェクト名の文字種（`isAlnum` の範囲）が一致するか。長さだけを確かめた。
- KRM 変換（`core/k8smap`）が長い Deployment 名を workload に写すときに制限に当たる入力があるか。
- Lean の補題が通ること。ストアの不変条件の追加が他の保護された定理を壊さないこと。
- 既存の fixture に 60 バイト以上の workload 名があるか：`grep -rEn 'strings.Repeat\("[a-z]", *2[0-9][0-9]\)' --include=*.go core` は 253/254 バイトの不正な名前の試験だけを返した。60〜249 バイトの名前を別の方法で作る fixture は網羅的には調べていない。

## 検討した代替案

- **249 バイト（オブジェクト名の上限から導く）。** 制限が緩く、利用者の名前の自由が大きい。しかし 60〜249 バイトの名前が受理され、モデルの上では収束するのに、unit は一度もノードで実行できない（根拠の節 2(a)）。この ADR が fail-closed の案を退ける理由（「保存できるが決して収束しない入力」）と同じ種類の欠陥が 1 層下に残る。ノードの 63 の上限を解く持ち主の決定も、現在のバッチには無い。上限を後から締めると保存済みのオブジェクトが壊れ、緩めても壊れないので、未配備のうちは締めた側を取る。249 を採るなら、63 の上限の持ち主の決定を別に名指しする必要がある。却下。
- **子の名前を切り詰めてハッシュを付ける（`generateName` 方式）。** どんな長さの workload 名も受理できる。しかし決定論的で読める `<name>-<i>` を失う。核は所有 unit を名前の一致で選び（`workload.go:101-114`）、Lean もそうしている（`Esr.lean:736`）。切り詰めは、別の名前が同じ結果になる衝突、名前から添字を引く操作の喪失を持ち込み、核・モデル・DRT の全部を変える。Kubernetes の乱数の接尾辞は決定論的な名前には使えない。却下。
- **核が、そのような workload に fail-closed のエラーを返す。** 範囲外の要求は出なくなる。しかし workload はストアに残り、収束しない（根拠の節 2(b)）。ESR の前提からその workload を除く必要が残る。却下。
- **`InScope` だけで検査する（現状）。** コードが増えない。しかし 252 バイト以上では `ErrOutOfScope` が毎回返り、再投入されず、status にも出ない。ノードの上限はそもそも調整の側で検査されない。却下。
- **名前ではなく `replicas` を制限する。** `replicas` の上限は既に 1000 である。名前が 60 バイト以上なら、添字が 1 桁でも子の名前がノードの上限を超えうる。上限を下げても解決しない。却下。
- **毎回の書き込みで名前を検査する。** 検査の位置が単純になる。しかし名前は不変なので、検査は作成だけで足りる。毎回検査すると、制限の改定のたびに既存のオブジェクトの更新が拒否される。却下。
- **仮定を定理の明示的な前提として永久に残す。** 最も安い。しかしストアが受け付ける入力について、定理は何も言わない。却下。

## 影響とトレードオフ

得るもの。

- 導かれる子の名前は、常に有効なノードの unit id かつオブジェクト名になる。範囲外の作成要求は、受理された workload からは出ない。
- Lean の ESR の仮定のうち、最も外から見えにくい `hChild` が、定理の外の仮定から、作成の条件とストアの不変条件に変わる。
- 利用者は、不正な名前を作成の時点で知る。調整の失敗が記録されないまま残ることは無くなる。

失うもの。

- 60 バイト以上の workload 名は受理されなくなる（未配備のため既存のオブジェクトは無い）。`core/k8smap` が workload に写すのは `ReplicaSet` である（`core/k8smap/AGENTS.md:5`）。Kubernetes の ReplicaSet 名は 253 バイトまで許すので、長い名前の入力は拒否される（確かめていない範囲）。`Pod` → `unit` の変換は名前を導かず、unit の名前は 64〜253 バイトでも作れる。これは決定 6 の「`unit` の `meta`」に属し、本 ADR は決めない。
- Lean 側で `StoreWellFormed` と `mutateDesired` を変える。保護された定理の意味が変わるかどうかは、ユーザーが確かめる必要がある。

引き受けるリスク。

- 59 は `replicas` の上限 1000 と、ノードの unit id の上限 63 に連動している。どちらかが変わったとき、式を見直し忘れると、範囲外の要求が戻る。連動を確かめる試験が必要である。
- 強制の方法が未決定なので、作成の時点の検査が実装されるまで、この ADR は何も守らない。方法を選ぶ ADR が先に要る。
- Lean の導出補題が通らない場合、制限の数か、`isSubdomain` の定義を見直す。

今後の検証ゲート。

- オラクル：`go test ./core/work/ ./core/resource/`（59 バイトと `replicas = 1000` の全子の名前の有効性、60 バイトの作成の拒否、更新が拒否されないこと）、`go test -tags drt ./core/drt/...`（境界の事例）、`(cd spec && lake build && lake comparator)`。
- 撤退の条件：作成の時点で名前を検査する方法が、`Objects` の不変条件と両立しないと分かったとき。その場合は、制限の数を保ったまま `core/work` の受理の段階で検査する案、または 249 に戻して 63 の上限の持ち主を別の決定で立てる案を検討する。

## 関連ADR

- [[0027]]：kind スキーマの検査。検査の位置を決める（決定 5）。強制の方法として `meta` の検査を選ぶときは、狭く更新する。
- [[0037]]：`workload` と `unit` の種別。`id` は `name` という決定と、`replicas` の範囲の出所。
- [[0038]]：コントローラ SDK。`InScope` と fail-closed の扱い。
- [[0046]]：ESR の主張の範囲と、強い主張の条件。
- [[0053]]：キャッシュのモデル。`replicas` の上限はその性質 2 を通じてキャッシュに伝わる。性質 2 は `Next` についてだけ保存を述べる。
- [[0056]]：開いた仕様の環境の枝。その枝が `StoreWellFormed`（本 ADR が `replicas ≤ 1000` を足す）を、故障停止の前にも保つ義務は、そこに記録される。
- [[0072]]：要求の規律。本 ADR は立ち入らない。
