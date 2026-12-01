---
title: Kubernetes v1.37 KRM と Nayutar LKAL のパス写像変換を実行可能な Lean 4 モデルと DRT として定める
status: accepted
date: 2026-11-28
depends-on: ["0001", "0003", "0006", "0009", "0010", "0011", "0016", "0017", "0022", "0025", "0026", "0028", "0033", "0037", "0042"]
---

# 0040: Kubernetes v1.37 KRM と Nayutar LKAL のパス写像変換を実行可能な Lean 4 モデルと DRT として定める

## コンテキスト

[[0001]] の前提 2・3・5 により、Nayutar は宣言の基盤を LKAL に固定し、人間が書く面に YAML を一切許さず（YAML は取り込み入力のみ）、Certified Kubernetes を名乗らない一方でワークロード部分互換と外部差分オラクルを品質保証の柱に置いている。これを受けて [[0003]] 決定 2 は「パス写像で表せる変換」について実行可能な Lean 4 モデルと Go 実装の差分ランダムテスト（DRT）で正しさを担保する方針を定め、[[0017]] 決定 7 はその実現を変換を扱う後続 ADR へ送った。

[[0041]] が Kubernetes v1.37 に対する外部差分オラクルを実現するには、同一の抽象シナリオを Kubernetes Resource Model（KRM）表現と Nayutar LKAL 封筒（[[0009]]・[[0025]]）へ決定論的に変換し、両系の応答を逆写像・正規化できる純粋変換核が不可欠である。しかし KRM と Nayutar LKAL の間には構造的な差異が複数存在する。

- **名前空間とテナント**：KRM は `metadata.namespace` をオブジェクト内部に持つが、Nayutar は [[0006]]・[[0022]] によりテナントをキー空間最上位 `/t/<tenant>/...` に置き、封筒 `meta` に `namespace` 欄を持たない。
- **小文字の kind と閉じた `meta`**：Nayutar は `meta/kind` を小文字ラベルに固定し、`meta/group` の不在で `core` を表し、`meta` の欄を閉じた集合とする（[[0025]]）。一方 KRM は `apiVersion`・PascalCase `kind`・`metadata.annotations`・`managedFields`・`finalizers` を持つ。
- **KRM 配列と LKAL 集合表現の対応**：LKAL はレコード要素の配列を許さないため、Nayutar は順序が意味を持つレコード集合を明示的な整数 `order` 葉（[[0011]]・[[0028]]、例：`net.nayutar/networkpolicy` の `spec/rules`）で表し、キー一意マップ（`env` の `.map` や `mounts` の `unique-by = ["destination"]`、[[0037]]）と使い分けている。また G0 の `unit` は単一コンテナ `spec/template`（[[0037]]）である。KRM の `containers`・`env`・`volumeMounts`・`NetworkPolicy` ルール配列との往復規則および未対応形（複数コンテナ等）の拒否境界を厳密に固定しないと、順序崩れやスキーマ不整合で差分試験の誤検知を招く。
- **文字列参照と型付き `Ref`**：KRM の `secretKeyRef`・`configMapKeyRef` 等の文字列参照を、テナント内に閉じ込めた型付き `Ref`（`&<修飾つき kind>/<name>[/<葉パス>]`、[[0010]]・[[0026]]）として `workload`/`unit` の `spec/refs`（[[0037]]）へ安全に写像する必要がある。
- **YAML 非追跡の契約**：`core/boundaries_test.go` の `TestHumanFacingSurfaceHasNoYAML` は、追跡対象リポジトリ内の `.yaml` / `.yml` を `docdag.yaml`・`.github/dependabot.yml`・`.github/workflows/*.yml` のみに厳格制限している。変換試験やオラクル入力に `.yaml` フィクスチャを置くと、[[0001]] 前提 3 とこの契約試験に違反する。

本 ADR は、Kubernetes v1.37 KRM と Nayutar LKAL 封筒の間の純粋パス写像変換規則・実行可能 Lean 4 モデル・保護定理・DRT の範囲のみを定める。外部クラスタ上の差分オラクル実行と等価／乖離契約は [[0041]]、Helm や Compose の YAML 取り込み CLI は G0 以降の別 ADR に委ねる。

## 決定

1. **G0 の変換対象 KRM を 5 種別に限定し、純粋パッケージ `core/k8smap` に置く。**
   - 対象とする Kubernetes v1.37 KRM は、`ReplicaSet`（`apps/v1`）・`Pod`（`v1`）・`Secret`（`v1`）・`ConfigMap`（`v1`）・`NetworkPolicy`（`networking.k8s.io/v1`）および共通の `ObjectMeta`・`Status`（`Condition`）とする。
   - それぞれ Nayutar 封筒上の `work.nayutar` グループ（`workload`・`unit`、[[0037]]）、`core` グループ（`meta/group` 不在の `secret`・`configmap`、[[0037]]）、および `net.nayutar` グループ（`networkpolicy`、[[0033]]）へ写像する。
   - `core/k8smap` は時計・乱数・ネットワーク・ファイル I/O・外部 YAML パーサを持たない純粋関数群とし、KRM 側は Kubernetes API の標準ワイヤ表現である plain JSON の木（`KrmValue`）として扱い、Nayutar 側は `lkal.Record`（[[0025]]）として扱う。

2. **6 つの決定論的パス写像規則と fail-closed 拒否境界を固定する。**
   - **名前空間 ↔ テナント**：KRM の `metadata.namespace` は封筒の外側のテナント識別子 `<tenant>`（[[0022]] の小文字 RFC 1123 ラベル文法）へ写像し、`meta` 内に `namespace` 欄を生成しない。`namespace` の欠落・テナント文法違反・スコープ外参照はすべて fail-closed で拒否する。
   - **封筒 `meta`・`spec`・`status` 射影**：`(apiVersion, kind)` と `(meta/group, meta/kind)` の対応は固定の双方向表で行い、大文字小文字の推測変換を行わない（`core` グループでは `meta/group` を省略する、[[0025]]）。`metadata.name`・`metadata.labels`・`metadata.uid`・`metadata.generation`・`metadata.resourceVersion` はそれぞれ `meta/name`・`meta/labels`・`meta/uid`・`meta/generation`・`meta/revision` へ写像する。`meta` の閉じた集合に収まらない KRM 固有欄（`annotations`・`managedFields`・`finalizers`・`creationTimestamp` 等）は暗黙に畳み込まず、厳格変換モードでは未対応エラーとして拒否し、[[0041]] が使うオラクル射影モードでは明示的な損失記録付きで除外する。
   - **KRM 配列 ↔ `orderedset`・マップ・単一コンテナテンプレートの写像**：
     - 順序が意味を持つ `NetworkPolicy` の許可ルール列は、[[0028]] の `orderedset.FromKeyedSlice` / `ToKeyedSlice`（`Step = 10` の狭義昇順整数 `order` 葉）を用いて `net.nayutar/networkpolicy` の `spec/rules`（L4 ポートは `core/netpol/kind.schema.lkal` の単一範囲レコード `{min, max}`）と往復変換する。要素キーの欠落・重複、`order` 予約欄との衝突、非整数順序はすべてエラーとして拒否する。
     - `Pod` / `ReplicaSet` の `spec.containers` は [[0037]] の単一コンテナ `spec/template` へ写像し、要素数が 1 以外の `containers`（0 件または複数コンテナ）や G0 スキーマに無いコンテナ `ports` 欄の厳格指定は fail-closed で拒否する。
     - コンテナの `env`（即値 `value`）はキー＝環境変数名・値＝`.string` の通常 `.map`（`spec/template/env`、`order` 葉なし）へ、`volumeMounts`（対応ボリュームと併せて）は `unique-by = ["destination"]` の `spec/template/mounts` へ写像する。
   - **文字列参照 ↔ 型付き `Ref`**：`Pod` / `ReplicaSet` 内の `secretKeyRef`・`configMapKeyRef` 等の文字列参照は、`spec/template/env`（`.string` 専用）へ直接混ぜず、[[0037]] が `workload` と `unit` の双方に備える `spec/refs`（`targets = [&secret, &configmap]`）へ [[0010]]・[[0026]] の `&secret/<name>`・`&configmap/<name>`（必要に応じて葉パス付き）として写像する。他テナントや未対応種別を指す参照は変換段階で拒否する。
   - **`status.conditions` 配列 ↔ `status/condition/<Type>` レコード**：KRM の `conditions` 配列各要素を PascalCase `<Type>` ラベルのレコード（`state` = `.true` / `.false` / `.unknown`、`reason`、`since` ↔ `lastTransitionTime`）へ写像する。重複する `<Type>`、`/` を含む修飾付き型名、`reason` / 時刻文法違反は拒否する。
   - **`NetworkPolicy` の既定挙動境界と未対応機能の fail-closed 拒否**：Nayutar の `networkpolicy`（[[0016]]・[[0033]]）は既定拒否かつ異テナント双方向合意であるのに対し、KRM `NetworkPolicy` は既定許可である。`ToKRM` で `networkpolicy` 束を写像するときは、対象 namespace 用の基準線 `default-deny-all`（`podSelector: {}`、`policyTypes: [Ingress, Egress]`）を許可ポリシー群と分離した明示出力として生成し、既定挙動の差を暗黙化しない。また `net.nayutar/networkpolicy`（`core/netpol/kind.schema.lkal`）が表現しない KRM 機能――非空の Pod ラベル `podSelector`、`ipBlock.except`、`SCTP` プロトコル、名前付きポート――は厳格変換モードで fail-closed 拒否する。

3. **実行可能な Lean 4 モデル・保護定理・DRT スイートを整備する。**
   - `spec/Nayutar/K8sMap.lean`（`Nayutar.Envelope`・`Nayutar.OrderedSet`・`Nayutar.Refs`・`Nayutar.Netpol` を利用）に `core/k8smap` と 1 対 1 対応する変換核を記述する。
   - `nayutar-drt k8smap`（`spec/Nayutar/Drt/K8sMap.lean` と `core/drt/k8smap_drt_test.go`）を追加し、Go 実装と Lean モデルの成否・誤り種別・出力木を PR 1,000 ケース／`main` push 10,000 ケースで照合する。[[0017]] 決定 4 に従い、全フィールド変異検出試験および故意に壊した Go 実装の検出試験を含める。
   - `spec/Nayutar/Statements/K8sMap.lean`・`spec/Nayutar/Proofs/K8sMap.lean`・`spec/comparator.json` に次の性質を保護定理として追加し、`sorry` なし・許容 3 公理のみで証明する：
     - **正規封筒の往復保存**：変換対象サブセットに属する妥当な Nayutar 封筒 `doc` に対し、`toKRM doc` が成功すれば `fromKRM` で戻した文書が `Value.eqv`（レコード欄順を除き同一）かつ順序付き集合の並び順を保存すること。
     - **出力の整形式性**：`fromKRM` が受理した結果は `Envelope.stored`（または候補封筒形）および `Value.unique` を満たすこと。
     - **テナント境界の非漏洩**：変換結果の `meta` に `namespace` が混入せず、変換後 `Ref` が常に同一テナント内へ閉じること。
     - **決定性**：入力レコードの欄順序を入れ替えても `toKRM` / `fromKRM` の成否・誤り種別・結果が一致すること。

4. **リポジトリ内の YAML ゼロ原則を一切緩めない。**
   - `TestHumanFacingSurfaceHasNoYAML`（`core/boundaries_test.go`）の許可リストを拡張しない。
   - `core/k8smap` および [[0041]] の試験入力・フィクスチャはすべて `.lkal`、Go リテラル、または plain JSON として表現し、追跡中の `.yaml` / `.yml` ファイルは一切追加しない。

## 根拠（調査結果・出典）

- **内部不変条件との整合**：
  - [[0001]] 前提 2・3・5 と `core/boundaries_test.go` の `TestHumanFacingSurfaceHasNoYAML` により、人間向け宣言とリポジトリ追跡ファイルから YAML を排し、外部標準境界のみを plain JSON で扱う分担が確定している。
  - [[0003]] 決定 2 および [[0017]] 決定 7 は、パス写像変換を Lean 4 実行可能モデル＋DRT で検証することを求めており、既存の 12 DRT スイート（`envelope`・`orderedset`・`refs`・`patch`・`ownership`・`netpol` 等）と同じ `nayutar-drt <suite>` NDJSON 規約へそのまま統合できる。
  - [[0025]]（小文字 `kind`・閉じた `meta`・条件文法）、[[0028]]（`orderedset` の `order` 葉とキー往復変換）、[[0026]]（`Ref` 文法とテナント内閉包）、[[0033]]（テナント単位 `networkpolicy` と双方向許可）の各純粋核がすでに Lean と Go の双方に揃っているため、変換核はそれらの型と不変条件を再利用できる。
- **Kubernetes v1.37 API 仕様の一次資料（2026-11-28 確認）**：
  - Kubernetes API Concepts（https://kubernetes.io/docs/reference/using-api/api-concepts/ ）：Kubernetes API サーバはすべてのリソース表現を標準 JSON として受理・返却し、`metadata.uid`・`metadata.generation`・`metadata.resourceVersion`・`status` サブリソースの契約を定める。したがって KRM 側の表現を plain JSON 木に固定しても Kubernetes v1.37 との情報欠落は生じない。
  - Kubernetes Server-Side Apply（https://kubernetes.io/docs/reference/using-api/server-side-apply/ ）：`containers` 等の連想リストは `name` 等の merge key で識別されること、`metadata.managedFields` がサーバ管理欄であることを確認した。これは [[0028]] のキー付き `orderedset` 往復変換と整合する。
  - Kubernetes Network Policies（https://kubernetes.io/docs/concepts/services-networking/network-policies/ ）：未選択 Pod は既定許可（非隔離）であり、`podSelector: {}` と `policyTypes: [Ingress, Egress]` で明示的既定拒否（`default-deny-all`）を構成する仕様を確認した。
- **クリーンルーム境界**：本変換核は公開されている Kubernetes API 仕様と Nayutar 自身の LKAL / 封筒仕様のみからクリーンルームで設計し、Kubernetes 内部の変換ライブラリやサードパーティ YAML パーサを `go.mod` の中核依存へ引き込まない。

## 検討した代替案

- **変換規則を [[0041]] の差分ハーネス内のアドホックな Go ヘルパー関数として書く**：ADR とコード量を減らせる。しかし [[0003]] 決定 2 が求める「パス写像変換の Lean 4 モデルと DRT」が欠落し、変換器のバグ（順序崩れ・欄欠落）とプロダクトのバグを切り分けられなくなるため採らない。
- **KRM フィクスチャを `testdata/*.yaml` としてリポジトリに置く**：Kubernetes の一般的な例をそのまま貼り付けやすい。しかし [[0001]] 前提 3 と `core/boundaries_test.go` の `TestHumanFacingSurfaceHasNoYAML` に直接反し、YAML の暗黙型変換を持ち込むため採らない。
- **G0 の時点で Helm チャートや Docker Compose の YAML 取り込み CLI まで一括設計する**：取り込み層が早く揃う。しかし G0 の目的は仕様と検証ハーネスの確立（[[0018]]）であり、Helm テンプレート評価や Compose 仕様差まで含めるとパス写像で閉じず検証負債が増えるため、後続段階へ分離する。
- **`metadata.annotations` や `finalizers` を無理に `meta/labels` 等へ畳み込んで可逆変換を装う**：一時的に欠落エラーが減る。しかし [[0025]] が閉じた `meta` と厳格なラベル文法を定めた趣旨を壊し、[[0041]] の差分試験で意図しない状態差を生むため採らない。

## 影響とトレードオフ

- **得るもの**：Kubernetes v1.37 KRM と Nayutar LKAL 封筒の境界が実行可能な Lean 4 モデル・保護定理・DRT によって機械保証され、[[0041]] の外部差分オラクルが変換器起因の偽陽性を持たずに稼働できる。また [[0003]] 決定 2 と [[0017]] 決定 7 の未実装項目であった「パス写像変換モデル」が閉じる。
- **失うもの**：G0 で扱う変換範囲は 5 種別（`ReplicaSet`・`Pod`・`Secret`・`ConfigMap`・`NetworkPolicy`）のサブセットに限られ、Deployment・StatefulSet・Ingress・CRD 任意構造や YAML 文字列の直接パースは後続 ADR で拡張する必要がある。
- **引き受けるリスク**：KRM の新フィールド追加や [[0037]] のスキーマ改訂に伴い、`core/k8smap` と `spec/Nayutar/K8sMap.lean` の双方を同期更新する保守コストが生じる。また保護定理が `spec/Nayutar/K8sMap.lean` を import するため、[[0042]] の推移的 import 保護対象に入る。
- **今後の検証ゲート**：後続の実装で `lake build`・`lake comparator`（保護定理群の `sorry` ゼロ・許容 3 公理のみ）・`nayutar-drt k8smap`（PR 1,000 ケース・`main` push 10,000 ケース・変異検出・壊した実装検出）・`TestHumanFacingSurfaceHasNoYAML` を通過させ、[[0041]] の 30 シナリオ以上の差分試験の基盤として運用する。

## 関連ADR

- [[0001]]：LKAL 宣言基盤・人間面 YAML 禁止（前提 2・3）と部分互換・差分オラクル方針（前提 5・6）を定める。
- [[0003]]：パス写像で表せる変換を Lean 4 実行可能モデルと DRT で検証する決定（決定 2）を定める。
- [[0006]]・[[0022]]：テナントを最上位とするキー空間と名前文法を定める。
- [[0009]]・[[0025]]：変換先となる `meta`・`spec`・`status` 封筒構造と小文字 `kind`・条件文法を定める。
- [[0010]]・[[0026]]：テナント内 `Ref` の文法と検査規則を定める。
- [[0011]]・[[0028]]：KRM 配列との往復対象となる順序付きレコード集合（`orderedset`）を定める。
- [[0016]]・[[0033]]：既定拒否の `net.nayutar` / `networkpolicy` モデルを定める。
- [[0017]]：DRT 枠組みと保護定理検査の方式を定め、変換モデルを本 ADR へ送った。
- [[0037]]：変換対象となる G0 最小 `workload`・`unit` 種別スキーマを定める。
- [[0041]]：本 ADR の変換核を用いて Kubernetes v1.37 外部差分オラクルを構成する。
- [[0042]]：本 ADR が導入する `Statements/K8sMap.lean` の推移的 import モデル保護を定める。
