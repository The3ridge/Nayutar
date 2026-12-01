---
title: ADR 0040 の KRM パス写像を、表現できない値は拒否するか損失として記録し、意味が一致する欄だけを対応させる写像に改める
status: accepted
date: 2026-11-28
depends-on: ["0017", "0025", "0037", "0040"]
---

# 0047: ADR 0040 の KRM パス写像を、表現できない値は拒否するか損失として記録し、意味が一致する欄だけを対応させる写像に改める

## コンテキスト

[[0040]] 決定 2 は、`meta` に収まらない KRM の欄を「暗黙に畳み込まず、厳格変換モードでは未対応エラーとして拒否し、オラクル射影モードでは明示的な損失記録付きで除外する」と定めた。実装（`core/k8smap`、Lean モデル `spec/Nayutar/K8sMap.lean`、DRT `nayutar-drt k8smap`、保護定理 4 本）はそろっている。Go と Lean はよく一致する。レビューで作った手作りの入力を流し直したところ、108 件すべてで両者の出力が同じだった（[根拠](#根拠調査結果出典)）。

ところが写像そのものが、値を黙って捨てたり、意味を黙って変えたりしている。Lean のモデルは Go と同じ写像を書いているので、DRT はこれを検出できない。保護定理も LKAL → KRM → LKAL の向きの往復（しかも正規形 `canonicalDoc` の封筒に限る）しか述べていない。KRM → LKAL の向きで失われる値は、どの定理にも DRT にも現れない。確かめた食い違いは次のとおりである（行番号は 2026-11-28 時点の作業ツリー）。

1. **厳格モードでも KRM の値を捨てる。射影モードでも意味を変える。** どの場合も `DroppedFields` は空である。
   - ReplicaSet の `spec.selector.matchLabels`（`core/k8smap/codec_krm.go:405-428`）と `spec.template.metadata.labels`（`:459-469`）は、型を確かめるだけで値を捨てる。`ToKRM` はいつも `nayutar.io/workload: <name>` を出す（`:1793`、`:1800`）。selector とテンプレートのラベルが食い違う入力も受理する。Kubernetes はこれを拒否する（`ValidatePodTemplateSpecForReplicaSet`）。
   - コンテナ名（`:694-701`）と `status.containerStatuses[0].name`（`:1495-1502`）は捨てる。`ToKRM` はいつも `main` を出す（`:1939`、`:2111`）。
   - 射影モードで、`policyTypes` が `[Ingress]` だけのとき、または `policyTypes` が無く `egress` 節も無いとき（`:1128-1133`）。Kubernetes ではこのポリシーは egress を隔離しない。変換後の Nayutar の `networkpolicy` は egress も既定拒否になる。
   - env の並びを名前順に並べ替える（`:832-834`）。Kubernetes は `$(VAR)` を「先に定義された変数」で展開するので、並びに意味がある。Nayutar の `core/node` と `core/work` には `$(VAR)` を展開するコードが無い。
2. **status の対応が Kubernetes の意味と違う。** Lean も同じ対応を書いている。
   - `availableReplicas` ↔ `desiredUnits`（`codec_krm.go:1399-1406`、`:2077-2079`、`K8sMap.lean:2043`、`:2385`）。Nayutar の `desiredUnits` は `spec.replicas` の値である（`core/controller/workload.go:130`）。Kubernetes の `availableReplicas` は「`minReadySeconds` 以上 Ready の Pod の数」である。
   - Pod の phase `Unknown` ↔ `stopped`（`codec_krm.go:1460-1461`、`:2134-2135`、`K8sMap.lean:2058`）。Kubernetes の `Unknown` は「状態を取得できなかった」ことを表し、2015 年から設定されていない非推奨の値である。Nayutar の `stopped` は「終了を観測する前に停止した」ことを表す（`core/work/bridge.go:159-169`）。
   - `nominatedNodeName` ↔ `assignedNode`（`codec_krm.go:1467-1474`、`:2117-2119`、`K8sMap.lean:2108`、`:2411`）。`nominatedNodeName` はプリエンプションのときの候補ノードで、`spec.nodeName` と違ってよい。Nayutar の `assignedNode` は「実際にノード側で観測・実行中のノード名」である（[[0037]] 決定 3）。
   - 終了コードは `lastState.terminated` だけを読む（`codec_krm.go:1511-1537`）。`state` は読む欄の一覧に無い（`:1492`）。完了した Pod（phase `Succeeded`、`state.terminated.exitCode = 0`）を射影すると、終了コードが落ちる。`DroppedFields` には `status.containerStatuses[0].state` と記録される。Nayutar の `lastExitCode` は終了のたびに更新される「直近の終了コード」である（`core/node/lifecycle/lifecycle.go:608`）。
3. **既定値と制約の差が暗黙のままになっている。**
   - `ToKRM` は、`restart` と `stopGraceMs` が封筒に無いと `restartPolicy` と `terminationGracePeriodSeconds` を出さない（`codec_krm.go:1815-1829`）。Kubernetes の既定は `Always` と 30 秒、Nayutar の既定は `.onFailure` と 10000 ms である（`core/work/unit.schema.lkal:71-80`）。逆向きでも、`restartPolicy` の無い Pod は `restart` の無い unit になり、Nayutar の既定 `.onFailure` で補われる。
   - ReplicaSet の Pod テンプレートは `restartPolicy: Always` しか許されない。しかし `restart = .never` の workload からは `restartPolicy: Never` の ReplicaSet が出る（再実行で確認）。
   - Pod の `ownerReferences` に `uid` を付けない（`:1754-1760`）。Kubernetes は `uid` を必須にしている。
   - 名前が 63 文字を超える workload からは、長さ 63 を超えるラベル値（`nayutar.io/workload: <name>`）が出る（再実行で確認）。Kubernetes のラベル値の上限は 63 である。
   - Secret の `data` を base64 として扱わない。`hunter2!` のような base64 でない値をそのまま受理し、そのまま出す（再実行で確認）。Kubernetes の `Secret.data` は、バイト列を base64 で表した文字列である。
   - Kubernetes の Secret と ConfigMap には `status` 欄が無い。NetworkPolicy の `status` は廃止されている。それでも `FromKRM` はこれらの `status` を受理し、`ToKRM` は出力する。
4. **`ToKRM` が正規形でない封筒を受理し、黙って値を落とす。** `spec/placement/epoch = 5` は `1` になって戻る（`FromKRM` は常に `epoch = 1` を補う。`codec_krm.go:603`）。ルールのキー `web`・`db`・`dns` は `ingress-0`・`egress-0`・`egress-1` に替わり、order も振り直される。正規形の判定は Go に `IsCanonicalDoc`（`core/k8smap/validate.go:452`）、Lean に `canonicalDoc`（`K8sMap.lean:2519-2535`）として既にある。しかし `ToKRM`（`codec_krm.go:17-30`）はこれを呼ばない。往復定理は正規形を前提に置くだけである（`spec/Nayutar/Statements/K8sMap.lean:12`）。
5. **`FromKRM` が実際の API サーバの応答を読めない。** どれも射影モードでも `ErrMalformed` になる。
   - 値が空の env。Kubernetes は `value` を `omitempty` で省いて返す。`FromKRM` は「`value` と `valueFrom` のちょうど一方」を要求して拒否する（`codec_krm.go:805-807`）。
   - `reason` の無い Pod の condition（`:1620-1623`）。`PodCondition.reason` は任意の欄であり、Ready などはふつう `reason` を持たない。`core/k8sdiff` は、`FromKRM` に渡す前に `status` を丸ごと剥がしてこれを避けている（`core/k8sdiff/scenarios_k8sdiff_test.go:740-749`）。
   - ドットを含む `spec.nodeName`（例：`ip-10-0-0-1.ec2.internal`）。RFC 1123 ラベルでないとして拒否する（`codec_krm.go:600-601`）。2026-11-30 の一次資料確認により、Kubernetes の `Node` 名は RFC 1123 DNS サブドメイン規則（ドット `.` 許容、最大 253 文字）に従うため実クラスタで正当に現れることを確認した。
6. **kind スキーマの制約と既定値を Go で書き直している。** `core/k8smap` の製品コードは、LKAL の `Validate` も `Complete` も呼ばない。値域を `validate.go:17-21` の定数（`maxReplicas = 1000` など。`core/work/workload.schema.lkal:106-110` と重複）で持ち、欄の集合と値域を `codec_envelope.go` の `decodeEnvelope*` で検査し直している。これはルートの `AGENTS.md` の LKAL 節の規則（スキーマは LKAL の Go モジュールの `schema.Compile`・`Validate`・`Complete` で扱い、手書きの代替スキーマを書かない）に反する。3 の既定値の差は、`Complete` を通していないことから直接生じている。
7. **小さな問題と Go–Lean の誤り分類優先順位の食い違い。**
   - `k8smap_fromKRM_well_formed` の第 4 項（`spec/Nayutar/Statements/K8sMap.lean:33-41`）は、`Envelope.stored`（`spec/Nayutar/Envelope.lean:273-279`）を構成する項のうち `shape` 以外を仮定に並べ、結論に `stored` を置いている。`shape` は第 1 項そのものなので、第 4 項は定義を展開すれば第 1 項から従う。`fromKRM` について新しいことを述べていない。
   - DRT の生成器が偏っている。妥当な KRM 入力は、`ToKRM` の像に `metadata` の雑音を足したものだけである（`core/drt/k8smap_drt_test.go:498-526`）。上の 1・5 の形はこの生成器からは出てこない。変異検出の試験も、最上位に欄を 1 つ足す形だけである（`:1727-1751`）。
   - 2026-11-30 の追加確認で、現行 [[0040]] 実装の Go と Lean のあいだに誤り分類の優先順位の食い違いが 2 件見つかった（非オブジェクトの `namespaceSelector.matchLabels`、および `ModeStrict` で余分な欄を併せ持つ非オブジェクトの `volumes[].hostPath`）。既存の DRT 失敗生成器と 108 件の手作り入力はいずれも見逃していた（根拠節を参照）。

制約は 4 つある。[[0040]] は `accepted` なので書き換えない。定理の主張（`spec/Nayutar/Statements/K8sMap.lean`）と `spec/comparator.json` はユーザーが所有する。主張が import するモデル `spec/Nayutar/K8sMap.lean` も [[0042]] により保護されている（`.claude/settings.json:48`）。そして [[0025]] の条件の文法（`reason` は必須）と [[0037]] のスキーマは、この ADR では変えない。

## 決定

**KRM ↔ LKAL の写像は、値を黙って捨てず、意味を黙って変えない。** [[0040]] 決定 2 の「暗黙に畳み込まない」を、次の規則として機械的に守れる形にする。[[0040]] の対象 5 種別・6 規則の枠組み・Lean モデルと DRT の方式は変えない。

1. **`FromKRM` が読む KRM の葉は、2 つの結末のどちらかにだけ行き着く。**
   - **(a) 対応する**：Kubernetes v1.37 の意味（API サーバの既定値補完を含む）と同じ意味を持つ Nayutar の葉へ写す。`ToKRM` で同じ値に戻る。
   - **(b) 表現が無い**：厳格モードは `ErrUnsupportedFeature` で拒否する。射影モードはその欄のパスを `DroppedFields` に記録し、その値を Nayutar の文書に反映しない。
   - 3 つ目の結末は無い。「型だけ確かめて捨てる」「固定値に置き換える」「意味の違う欄へ写す」は、どれも禁止する。写せても意味が変わる値（再解釈）は (b) とする。
   - Nayutar に対応する欄の無い KRM の欄については、逆向きの `ToKRM` が出す固定値と等しい値だけを (a) とする。コンテナ名 `main`、selector とテンプレートのラベル `{nayutar.io/workload: <metadata.name>}` がこれにあたる。それ以外の値は (b) である。
   - Kubernetes 自身が同じ意味と定める表記の差は、損失ではない。Go と Lean に同じ固定の表（仮称 `krmDefaults`）を置き、各行に出典を付ける。この表は次の行から始める。
     - `restartPolicy` の不在は `Always` と同じ。
     - `terminationGracePeriodSeconds` の不在は 30 秒と同じ。
     - `NetworkPolicyPort.protocol` の不在は `TCP` と同じ。
     - `ports` が空のときは `ports` の不在と同じ。
     - `EnvVar.value` の不在は `""` と同じ。
     - `policyTypes` の不在は、`Ingress` に「`egress` 節があれば `Egress`」を足したものと同じ。

     `FromKRM` は、この表で決まる値を Nayutar の文書に明示的に書く。`restartPolicy` の無い Pod は `restart = .always` の unit になり、Nayutar の既定 `.onFailure` で補われることはない。
   - API オブジェクトに現れないノード側の挙動（kubelet のクラッシュループのバックオフなど）は、写像ではなく [[0041]] の差分オラクルが扱う。

2. **決定 1 により、次の KRM の欄の扱いが変わる。**

   | KRM の欄 | 厳格モード | 射影モード |
   | --- | --- | --- |
   | `spec.selector.matchLabels`・`spec.template.metadata.labels` が `{nayutar.io/workload: <name>}` 以外 | 拒否 | 記録 |
   | `containers[0].name`・`containerStatuses[0].name` が `main` 以外 | 拒否 | 記録 |
   | 実効の `policyTypes` が `{Ingress, Egress}` 以外 | 拒否（現行どおり） | `spec.policyTypes` と、Kubernetes が無視する側の `spec.ingress` / `spec.egress` を記録 |
   | `policyTypes` が無く `egress` 節がある | 受理（実効値が `{Ingress, Egress}`） | 受理 |
   | `$(` を含む env の値 | 拒否 | 記録 |
   | env の `value` の不在 | 値 `""` として受理 | 同左 |
   | Secret の `data` の値 | base64 を復号した UTF-8 の文字列を `spec/data` に写す。base64 でない値は `ErrMalformed`、UTF-8 でない値は拒否 | 同左。UTF-8 でない値は記録 |
   | Secret・ConfigMap・NetworkPolicy の `status` | 拒否 | 記録 |
   | RFC 1123 ラベルでない `spec.nodeName` | 拒否 | 記録（`ErrMalformed` にしない） |
   | Pod の `ownerReferences` | 拒否（Nayutar の `spec/owner` は名前で指し、`uid` を持たない） | `apps/v1` の ReplicaSet の `name` を `spec/owner` に写し、`uid`・`controller`・`blockOwnerDeletion` を記録 |

   `$(` を含まない env は、並べ替えても意味が変わらないので、現行どおり名前順の `.map` に写す。

3. **status は、Kubernetes と Nayutar で意味が一致する欄だけを対応させる。** [[0040]] の 4 つの食い違いは次のように決める。

   | KRM | Nayutar | 決定 |
   | --- | --- | --- |
   | `ReplicaSet.status.availableReplicas` | `status/desiredUnits` | 対応を外す。`availableReplicas` は (b) である。`desiredUnits` に対応する KRM の status の欄は無い。`ToKRM` は `status/desiredUnits` を持つ封筒を拒否する。 |
   | `Pod.status.phase = Unknown` | `status/phase = .stopped` | 対応を外す。`Unknown` は (b) であり、`status.phase` を記録する。`ToKRM` は `.stopped` を持つ封筒を拒否する。 |
   | `Pod.status.nominatedNodeName` | `status/assignedNode` | 対応を外す。`nominatedNodeName` は (b) である。束縛先のノードを表す `spec.nodeName` は、すでに `spec/placement/node` と対応している。Pod の status に `assignedNode` と同じ意味の欄は無い。`ToKRM` は `status/assignedNode` を持つ封筒を拒否する。 |
   | `containerStatuses[0].state.terminated` / `lastState.terminated` | `status/lastExitCode` | 同じ意味（直近の終了コード）の欄へ写し直す。phase が `Succeeded` または `Failed` のときは `state.terminated.exitCode` を、それ以外のときは `lastState.terminated.exitCode` を読む。読まなかった側は (b) である。`ToKRM` は、`status/phase` が `.succeeded` または `.failed` なら `state.terminated` に、それ以外なら `lastState.terminated` に出す。 |

   - `status.replicas` ↔ `currentUnits` と `readyReplicas` ↔ `readyUnits` は維持する。phase の残りの 4 値（`Pending`・`Running`・`Succeeded`・`Failed`）の対応は、この ADR では見直していない。
   - `reason` を持たない condition は、Nayutar の条件の文法（[[0025]]）に表現が無い。厳格モードは `ErrUnsupportedFeature` で拒否する（`ErrMalformed` にしない）。射影モードはその condition だけを除いて `status.conditions.<Type>` を記録し、オブジェクトは受理する。

4. **`ToKRM` は、KRM で表現できる封筒だけを受理する。**
   - 入力は、その kind のコンパイル済み LKAL スキーマの `Validate` を通る封筒とする。`ToKRM` はまず `Complete` で既定値を補い、補った後の文書で判定する。
   - 補った後の文書の各葉は、次の 2 つのどちらかでなければならない。満たさない葉があれば `ErrUnsupportedFeature` で拒否する。黙って落とすことはしない。
     - Kubernetes で同じ意味を持つ表現がある。
     - `FromKRM` の出力を補ったときに得られる固定値と等しい。`spec/placement/epoch = 1`、`ingress-<i>` / `egress-<i>` のキーと `Step = 10` の order、`backoffBaseMs`・`backoffMaxMs`・`backoffResetMs` のスキーマ既定値がこれにあたる。
   - 補った既定値は KRM に明示的に出す（`restartPolicy`・`terminationGracePeriodSeconds`）。Kubernetes の既定値がひそかに効くことはない。これは [[0041]] 決定 3 の「挙動に影響する既定値は変換器側で明示固定する」とも合う。
   - 出力が Kubernetes v1.37 の検証で拒否されると分かっている封筒は、変換の段階で拒否する。
     - `restart` が `.always` でない workload。スキーマの既定値 `.onFailure` で補われたものも含む。ReplicaSet は `Always` しか許さない。
     - 名前が 63 文字を超える workload。名前がラベル値になる。
     - `spec/owner` を持つ unit。`ownerReferences` に必須の `uid` を作れない。
   - その結果、`canonicalDoc` は往復定理の前提として不要になり、`ToKRM` が成功した封筒はすべて、`FromKRM` の出力形（`restart`・`stopGraceMs`・`intraTenant`・`protocol` を補い、スキーマ既定の `backoff*`・`mounts/*/type = "bind"` や空の任意コンテナを省略した正規補完形 `complete doc`）へ往復する。

5. **`FromKRM` は、実際の Kubernetes v1.37 の API サーバが返す形を射影モードで受理する。** API サーバが返しうる形（決定 2・3 の env・condition・`nodeName` を含む）は、射影モードでは `ErrMalformed` にしない。決定 1 の (a) か (b) に振り分ける。`ErrMalformed` は、v1.37 の API サーバ自身が受理も返却もしない形（base64 でない Secret の値、重複した condition の型など）に限る。

6. **kind スキーマの制約と既定値は、コンパイル済みの LKAL スキーマから取る。**
   - `core/k8smap` は、Nayutar 側の欄の集合・必須・値域・パターン・既定値を、`core/work` と `core/netpol` が `resource.CompileKindSchema` でコンパイルしたスキーマの `Validate` と `Complete` で扱う。
   - `validate.go:17-21` の定数と、`codec_envelope.go` で値域を検査し直している部分は削除する。
   - Go に残すのは、写像そのもの（パスの対応、決定 1〜4 の判定）と、KRM 側の文法だけにする。KRM 側の文法とは、Kubernetes が定めるラベル値の長さ・base64・`policyTypes` などで、Nayutar の LKAL スキーマには含まれない。各規則に出典を付ける。

7. **Lean モデルは Go と対で変え、DRT で一致を確かめる。主張の変更はユーザーが行う。**
   - `spec/Nayutar/K8sMap.lean` は保護されたモデルなので、エージェントは差分を用意してユーザーに渡し、ユーザーが適用する（`spec/AGENTS.md`）。証明（`spec/Nayutar/Proofs/K8sMap.lean`）と DRT（`spec/Nayutar/Drt/K8sMap.lean`、`core/drt/k8smap_drt_test.go`）はエージェントが書く。
   - Lean には LKAL スキーマの実行系が無い。そこで Lean のモデルは、既定値と値域を仕様として自分で持つ。それが Go 側のスキーマ由来の振る舞いと一致することを、DRT で確かめる。
   - 2026-11-30 に実測した [[0040]] 実装の Go–Lean 誤り分類優先順位の食い違い 2 件（`core/k8smap/codec_krm.go:1270-1273` vs `spec/Nayutar/K8sMap.lean:1876-1877` の非オブジェクト `namespaceSelector.matchLabels`、および `codec_krm.go:660-665` vs `K8sMap.lean:1588-1604` の `ModeStrict` で余分な欄を併せ持つ非オブジェクト `volumes[].hostPath`）は、本決定の実装とあわせて解消し、Go と Lean で同一の誤り分類（型不正を `ErrMalformed` として優先するか検査順序を統一する）へ揃える。
   - DRT の生成器は、`ToKRM` の像に頼らずに KRM 入力を作る経路を持つ。次の形を作れるようにする。
     - 任意の selector とテンプレートのラベル、コンテナ名。
     - `policyTypes` の全組み合わせ。
     - `value` の無い env、`$(` を含む env。
     - `reason` の無い condition。
     - `state` と `lastState` の組み合わせ。
     - base64 の Secret。
     - 正規形でないキーと `epoch`。
     - 構造上の型不正（非オブジェクトの `matchLabels` や `hostPath`）と未対応欄（余分な欄）が複合する失敗入力。

     変異検出の試験は、出力の葉を 1 つずつ変える形にする。
   - ユーザーに提案する主張の変更は次のとおりである。名前と記法は案である。
     1. `k8smap_fromKRM_well_formed` から第 4 項を外す（第 1 項から従うため）。
     2. 決定 1 を述べる定理を足す。`fromKRM` が成功したら、厳格モードでは `droppedFields` が空であること。そして、`mode = .strict` では無条件に、`mode = .oracleProject` では決定 2・決定 4 で意図的に `ToKRM` 拒否とする 2 ケース（`unit` の `spec/owner` を持つ場合、および 63 バイト超の `workload` 名を持つ場合）を除いた条件（`hasUnitOwner res.doc = false ∧ hasLongWorkloadName res.doc = false`）のもとで、`toKRM` で戻した KRM と元の KRM が、`droppedFields` に覆われないすべての葉のパスで、`krmDefaults` による正規化の後に同じ値（または同じく不在）になること。

        ```lean
        theorem k8smap_fromKRM_accounts_for_every_leaf (mode : Mode) (krm : KrmValue)
            (res : FromKRMResult) (h : fromKRM mode krm = .ok res) :
            (mode = .strict → res.droppedFields = []) ∧
            ((mode = .strict ∨ (hasUnitOwner res.doc = false ∧ hasLongWorkloadName res.doc = false)) →
              ∃ out, toKRM res.tenant res.doc = .ok out ∧
                ∀ p, coveredBy res.droppedFields p = false →
                  (krmNormalize krm).leafAt p = (krmNormalize out.primary).leafAt p)
        ```

        `krmNormalize`・`coveredBy`・`leafAt`・`hasUnitOwner`・`hasLongWorkloadName` は `K8sMap.lean` に足す定義である。主張が import するので、主張の変更としてレビューを受ける。
     3. `k8smap_roundtrip_canonical` から前提 `hcanon` を外す。結論の `Value.eqv res.doc doc` を、モデルの正規補完関数 `complete` を使った `Value.eqv res.doc (complete doc)` に替える。ここで `complete` は生の LKAL スキーマ `Complete` そのものではなく、`FromKRM` の出力形に合わせた正規化・補完（`restart`・`stopGraceMs`・`intraTenant`・`protocol` を補完しつつ、スキーマ既定の `backoffBaseMs`・`backoffMaxMs`・`backoffResetMs`、`mounts/*/type = "bind"`、および空の任意コンテナを省略する形）を表す。順序付き集合のキーと order の保存を述べる部分は残す。
     4. `spec/comparator.json` に 2 の定理名を足す。

## 根拠（調査結果・出典）

- **実行して確かめたこと**（2026-11-28）：
  - レビューの再現用モジュールを、スクラッチ領域にリポジトリ外の別モジュールとして複製した（`replace` で作業ツリーの Nayutar を参照する）。そこで `go test -count=1 -v -run 'TestKRMtoLKALtoKRM|TestDefaultsDivergence|TestFromKRMOutputsAgainstKindSchema' .` を実行した。
    - `rs_custom_selector`・`rs_selector_mismatch`・`pod_container_name_app`・`pod_env_order_dependent`（strict）と、`np_policytypes_ingress_only_oracle`・`np_policytypes_ingress_only_with_egress_rules_oracle`・`np_policytypes_absent_oracle`（oracleProject）が、`DroppedFields` が空のまま別の KRM になって戻った。
    - 同じ一覧には、`np_port_no_protocol`・`np_endport_eq_port`・`np_ports_empty_array` など、Kubernetes が同じ意味と定める表記の差だけのものも含まれる。決定 1 で `krmDefaults` を損失と分けたのは、この区別のためである。
    - `TestDefaultsDivergence` では、`restartPolicy` の無い Pod が、`Complete` の後に `restart = .onFailure`・`stopGraceMs = 10000` の unit になった。
  - 同じ複製に試験を足して、個別の事例を確かめた。
    - 厳格モードで、phase `Unknown` は `.stopped` に、`nominatedNodeName: n1` は `assignedNode = "n1"` になった。
    - `availableReplicas: 3` は `desiredUnits = 3` になった（`spec.replicas` は 2）。
    - `hunter2!` は Secret の値として受理された。
    - `value` の無い env と、`reason` の無い condition は、射影モードでも `malformed` になった。ドットを含む `nodeName` も、両方のモードで `malformed` になった。
    - phase `Succeeded` で `state.terminated.exitCode = 0` の Pod は、`lastExitCode` の無い unit になり、`DroppedFields` は `[status.containerStatuses[0].state]` だった。
    - `ToKRM` は、`restart = .never` の workload から `restartPolicy: Never` の ReplicaSet を出した。`spec/owner` を持つ unit からは `uid` の無い `ownerReferences` を出した。70 文字の名前の workload からは 70 文字のラベル値を出した。
  - 同じ複製で `TestDifferential` を実行した。手作り入力 108 件のすべてで、Go と Lean の実行ファイル（`spec/.lake/build/bin/nayutar-drt`、`K8sMap.lean` の最終更新より後のビルド）の出力が一致した（PASS）。
  - 2026-11-30 の追加確認で、ビルド済み `nayutar-drt k8smap` と Go `core/k8smap` の直接比較により、誤り分類の優先順位が食い違う入力を 2 件再現した。
    - 非オブジェクトの `namespaceSelector.matchLabels`：`core/k8smap/codec_krm.go:1270-1273` は `!isObj || len(mlObj.Fields) != 1` をまとめて `ErrUnsupportedFeature` にするのに対し、`spec/Nayutar/K8sMap.lean:1876-1877` は `.cons "matchLabels" _ .nil` を `.error .malformed` に分類する。
    - `ModeStrict` で余分な欄を併せ持つ非オブジェクトの `volumes[].hostPath`：`codec_krm.go:660-665` は `checkExtraKrmFields`（`ErrUnsupportedFeature`）を `hpVal.(KrmObject)`（`ErrMalformed`）より先に評価するのに対し、`K8sMap.lean:1588-1604` は `vObj.get "hostPath"` の非オブジェクト照合（`some _ => .error .malformed`）を `checkExtraKrmFields` より先に行う。
  - リポジトリには何も書き込んでいない。`go test ./core/k8smap/`、DRT 全体、`lake build`、`lake comparator`、実際の API サーバに対する確認は、この ADR のためには実行していない。
- **Kubernetes の意味の一次資料**：
  - Kubernetes 公式ドキュメント「Object Names and IDs」（https://kubernetes.io/docs/concepts/overview/working-with-objects/names/ 、2026-11-30 確認）：Kubernetes の `Node` 名（`spec.nodeName`）は RFC 1123 DNS サブドメイン規則（ドット `.` を許容し最大 253 文字）に従う。これにより、ドットを含む `spec.nodeName` を `ErrMalformed` ではなく `ErrUnsupportedFeature` / `DroppedFields` に分類する決定 2 の妥当性が一次資料で確認された。
  - Kubernetes v1.37 の API リファレンス（2026-11-28 に開いた。版の選択肢の先頭が v1.37）。
    - ReplicaSet（https://kubernetes.io/docs/reference/kubernetes-api/workload-resources/replica-set-v1/ ）：`replicas` は「most recently observed number of non-terminating pods」である。`availableReplicas` は「ready for at least minReadySeconds」である。`selector` は「It must match the pod template's labels」とある。
    - Pod（https://kubernetes.io/docs/reference/kubernetes-api/workload-resources/pod-v1/ ）：phase の `Unknown` は「Deprecated: It isn't being set since 2015」とある。`nominatedNodeName` は「set only when this pod preempts other pods ... may be different than PodSpec.nodeName」とある。`nodeName` は束縛先のノードである。`restartPolicy` は「Default to Always」、`terminationGracePeriodSeconds` は「Defaults to 30 seconds」、`EnvVar.value` は「Defaults to ""」とある。`EnvVar.value` には、先に定義された変数による `$(VAR_NAME)` の展開も書かれている。
    - NetworkPolicy（https://kubernetes.io/docs/reference/kubernetes-api/policy-resources/network-policy-v1/ ）：`policyTypes` は、指定が無ければ「egress 節があれば egress、すべてのポリシーは ingress に効く」と既定される。オブジェクトの欄に `status` は無い。
  - kubernetes/kubernetes の `release-1.37` ブランチの `pkg/apis/apps/validation/validation.go`（https://raw.githubusercontent.com/kubernetes/kubernetes/release-1.37/pkg/apis/apps/validation/validation.go ）：`ValidatePodTemplateSpecForReplicaSet` は、selector がテンプレートのラベルに一致しないものと、`restartPolicy` が `Always` 以外のものを拒否する（2026-11-28 に取得。行番号は控えていない）。
  - 手元の `k8s.io/api` v0.36.2（Kubernetes 1.36）。
    - `core/v1/types.go:3505-3515`：`Succeeded` と `Failed` は「すべてのコンテナが終了した」状態であり、`Unknown` は非推奨である。
    - `:3326-3333`：`state` は現在の状態、`lastState` は直前の終了である。
    - `:2473-2493`：`EnvVar.value` は `omitempty` である。
    - `:3604-3609`：`PodCondition.reason` は `+optional` である。
    - `:5346-5354`：`nominatedNodeName` の定義。
    - `:4183-4198`：`restartPolicy` と `terminationGracePeriodSeconds` の既定値。
    - `:7949-7954`：`Secret.data` は base64 で表したバイト列である。
    - Secret と ConfigMap の型に `Status` は無い。
    - `apps/v1/types.go:885-920`：`ReplicaSetStatus` の定義。
    - `networking/v1/types.go:42-45`：NetworkPolicy の `status` は廃止されている。
    - `networking/v1/types.go:95-107`：`policyTypes` の既定。
    - `networking/v1/types.go:112-116`・`:158-162`：`ports` は「empty or missing」で全ポート、`protocol` の既定は TCP である。
  - 手元の `k8s.io/apimachinery` v0.36.2。
    - `pkg/api/validation/objectmeta.go:82-83`：`ownerReferences[].uid` は「must not be empty」である。
    - `pkg/api/validate/content/kube.go:78`：`LabelValueMaxLength = 63`。
  - `ContainerStatus.state` / `lastState`、`PodCondition.reason`、`Secret.data` の定義は、v0.36.2（1.36）で読んだだけで、v1.37 のソースでは確かめていない。`Node` 名の文法は 2026-11-30 に一次資料で確認済みである。
- **Nayutar 側の意味**：
  - `desiredUnits := wl.Spec.Replicas`、`currentUnits := int64(len(ownedNames))`（`core/controller/workload.go:130-131`）。
  - `assignedNode` と `phase` の定義は [[0037]] 決定 3 にある。`ProjectLifecyclePhase` は、終了を観測する前に止まったものを `.stopped` に射影する（`core/work/bridge.go:151-169`）。
  - `LastExitCode` は終了のたびに上書きされる（`core/node/lifecycle/lifecycle.go:608`）。
  - 既定値 `restart = .onFailure`・`stopGraceMs = 10000` は `core/work/unit.schema.lkal:71-80` にある。
  - 条件の `reason` は封筒の検査で必須である（`core/resource/envelope/validate.go:240-241`、[[0025]]）。
- **既存の前例**：`ToKRM` は、`backoffBaseMs` などを「KRM で表現できない」として、すでに `ErrUnsupportedFeature` で拒否している（`core/k8smap/codec_envelope.go:406-409`）。決定 1・4 は、この扱いを全部の欄に広げるものである。
- **DRT と定理が見逃した理由**：
  - Lean のモデルは同じ写像を書いている（`K8sMap.lean:189-191` の固定値、`:2043`・`:2058`・`:2108`・`:2385`・`:2411`）。
  - 定理は LKAL → KRM → LKAL の向きしか述べていない。
  - 妥当な KRM 入力は `ToKRM` の像である（`core/drt/k8smap_drt_test.go:498-526`）。
  - 決定 7 の新しい定理と生成器は、この 3 つの穴を順に塞ぐ。

## 検討した代替案

- **損失を既知の乖離として [[0041]] の `DIVERGE-SPEC` に登録し、コードは変えない**：変更は最小で済む。しかしこの損失は変換器の中で起きていて、比べる 2 つの系の違いではない。オラクルが変換器のバグと製品の違いを分けられなくなる。これは [[0040]] が独立した変換核と Lean モデルを置いた理由そのものである。さらに `ToKRM` の出力の一部は Kubernetes に拒否されるので、登録だけでは試験が成り立たない。
- **Nayutar のスキーマを広げ、Kubernetes にしかない値（コンテナ名、selector のラベル、owner の `uid`）を持たせる**：往復できる範囲は広がる。しかし Kubernetes の概念を Nayutar の宣言面に持ち込むことになる。また [[0037]] の最小スキーマの決定を変えることになる。[[0040]] も、`annotations` などを `meta` に畳み込む案を同じ理由で退けている。必要になったら [[0037]] を改める別の ADR で扱う。
- **固定値への置き換えを続け、置き換える欄を ADR に列挙する**：実装は今のまま済む。しかし `DroppedFields` を読む側からは、何が置き換わったかが分からない。「黙って」という問題が残る。
- **射影モードでも再解釈を記録ではなく拒否にする**：意味は単純になる。しかし実際の API サーバの応答（status を多く含む）を射影できなくなる。`core/k8sdiff` は status を剥がし続けることになり、status の写像は一度も使われない。射影モードを置いた [[0040]] の目的に合わない。
- **`lastExitCode` を `lastState.terminated` からだけ読む（現行）か、対応を外す**：現行の写像は、完了した Pod では終了コードを落とす。再起動した後に終了した Pod では、直前ではなく 1 つ前の終了コードを写す。対応を外すと、完了まで走る Pod の終了コードという主な比較対象が無くなる。phase で読む側を決めれば、Kubernetes の定義（`Succeeded`・`Failed` ではすべてのコンテナが終了している）と Nayutar の「直近の終了コード」が一致する。
- **`reason` の無い condition に固定の `reason`（例：`Unspecified`）を補う、または [[0025]] の文法で `reason` を任意にする**：固定値を補うのは、決定 1 が禁じる置き換えである。文法を緩めるのは、[[0025]] と封筒の Lean モデルを変える別の決定であり、この ADR の範囲を超える。
- **`ToKRM` に owner の `uid` を渡す引数を足す**：純粋さは保てる。しかし API が広がる。今の呼び出し元（`core/k8sdiff`）は `spec/owner` を持つ unit を `ToKRM` に渡していない。必要になった時点で別の ADR で扱う。
- **Go の手書きのスキーマ検査を残し、LKAL スキーマと一致するかを試験で確かめる**：今のコードを活かせる。しかしルートの `AGENTS.md` の LKAL 規則に反したままになる。2 つの源泉は必ずずれる。既定値の差は、すでにそのずれから生じている。

## 影響とトレードオフ

- **得るもの**：
  - `DroppedFields` が、射影で失ったものと意味を変えたものの完全な台帳になる。[[0041]] のオラクルは、記録の無い葉については変換が正確だと信じてよくなる。
  - `ToKRM` の出力は、この ADR で確かめた Kubernetes v1.37 の検証規則（ReplicaSet の `restartPolicy`、selector とラベルの一致、ラベル値の長さ、`ownerReferences[].uid`）を満たす。
  - 決定 7 の定理により、KRM → LKAL の向きも主張と DRT の対象になる。
- **失うもの**：
  - `ToKRM` が拒否する封筒が増える。
    - `restart = .always` を明示しない workload は、スキーマの既定値 `.onFailure` で補われるので、すべて拒否される。`core/k8sdiff` の S29 の workload（`scenarios_k8sdiff_test.go:3046-3049`、`restart` を設定しない `workloadEnvelope`）は書き直しが要る。
    - 名前が 63 文字を超える workload、`spec/owner` を持つ unit も拒否される。
    - コントローラが書いた status（`desiredUnits`・`assignedNode`・`.stopped`）を持つ封筒も拒否される。
  - `restart` を書かない unit から出す Pod は、これまでの暗黙の `Always` ではなく `restartPolicy: OnFailure` になる。Nayutar の意味には合うようになるが、Kubernetes 側の挙動は変わる。`core/k8sdiff` の unit のシナリオ（`scenarios_k8sdiff_test.go:3287-3297` など）は、期待値を見直す必要がある。
  - 厳格モードの `FromKRM` は、`app: web` のような独自の selector を持つ ReplicaSet を拒否する。実際によく書かれる ReplicaSet の大半がこれにあたる。ラベルの表現は、後続の YAML 取り込み CLI の ADR で決め直す必要がある。
  - `reason` の無い condition は射影から外れるので、Pod の Ready の比較は `core/k8sdiff` の自前の正規化に頼ったままになる。
- **引き受けるリスク**：
  - `K8sMap.lean` は保護されたモデルなので、変更はユーザーの適用を待つ。その間、Go と Lean がずれてはいけないので、Go の変更も同じ PR にまとめる必要がある。
  - Lean のモデルが持つ既定値・値域と、Go のスキーマとのずれは、DRT が生成したケースの範囲でしか見つからない。
  - Kubernetes の意味は、v1.37 の API リファレンス・`release-1.37` の検証コード・v0.36.2 の型定義で確かめた。v1.37 の型定義のソースと、実際の API サーバの応答では確かめていない。決定 3 の `lastExitCode` の規則と、決定 5 の「API サーバが返しうる形」は、[[0041]] の実クラスタ上のシナリオで確かめるまで仮説である。
- **今後の検証ゲート**：実装で次をすべて通す。
  - `go test ./core/k8smap/`
  - `go test -tags drt ./core/drt/ -run K8sMap`（PR 1,000 ケース、`main` への push で 10,000 ケース。新しい生成器と葉ごとの変異検出を含む）
  - `(cd spec && lake build)`
  - `cmd/check-protected-theorems`
  - `(cd spec && lake comparator)`（ユーザーが主張を更新した後）
  - [[0041]] のシナリオの再実行

  `core/k8smap/AGENTS.md` の規則 2 と 5 は、実装の時点で決定 1〜5 に合わせて書き直す。

## 関連ADR

- [[0040]]：本 ADR が正す写像の親決定。対象 5 種別、6 規則の枠組み、Lean モデルと DRT の方式はそのまま使い、決定 2 の「暗黙に畳み込まない」の実現と status の対応を改める。
- [[0041]]：本 ADR の射影モードと `DroppedFields` を使う差分オラクル。決定 3 の「挙動に影響する既定値は変換器側で明示固定する」を、決定 1・4 で満たす。
- [[0037]]：`workload`・`unit` のスキーマと、`desiredUnits`・`assignedNode`・`phase`・`lastExitCode` の意味を定める。本 ADR はスキーマを変えない。
- [[0025]]：条件の文法（`reason` は必須）を定める。`reason` の無い condition の扱いはこれに従う。
- [[0017]]：DRT の枠組みと、変異検出・壊した実装の検出の要件を定める。決定 7 の生成器と変異検出はこれに従う。
- [[0042]]：`spec/Nayutar/K8sMap.lean` を保護されたモデルにする。決定 7 のモデルの変更は、この ADR の手順でユーザーが適用する。
