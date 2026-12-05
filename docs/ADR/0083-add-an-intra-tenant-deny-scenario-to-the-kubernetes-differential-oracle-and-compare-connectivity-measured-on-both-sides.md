---
title: 差分オラクルに、テナント内通信を拒否する設定（intraTenant = deny）を試す 33 本目のシナリオを足し、両側で実測した到達可否を比べる
status: accepted
date: 2026-12-05
depends-on: ["0033", "0041", "0048", "0075"]
---

# 0083: 差分オラクルに、テナント内通信を拒否する設定（intraTenant = deny）を試す 33 本目のシナリオを足し、両側で実測した到達可否を比べる

## コンテキスト

[[0041]] は Kubernetes v1.37 の差分オラクル（`core/k8sdiff`）のシナリオを 6 領域に配分し、ネットワークポリシーの領域に S23〜S28 を置いた。[[0048]] 決定 2 は、実装済みの扱いに戻す条件として、既知の欠陥の解消と製品経路の通過を求めている。

[[0048]] 決定 2 に沿ってシナリオを直したあとの差分レビュー（2026-12-04）で、次の穴が見つかった。

- [[0033]] のポリシーは、テナントごとに `intraTenant` を `allow` か `deny` に取る。`deny` はテナント内の通信を止める設定である。
- S23 は `intraTenant = allow` を、S24〜S27 はテナント間の許可・片側許可・ポート範囲・戻り通信を、S28 はポリシーが無い場合を試す。`intraTenant = deny` を Nayutar 側で評価するシナリオは 1 本も無い。
- したがって、製品が `deny` を `allow` として扱っても、32 本はすべて通る。

[[0041]] 決定 5 はシナリオ数を「30 シナリオ以上」と下限で定めているので、本数を足すこと自体は [[0041]] に反しない。足すシナリオの形と、比較の作り方を本 ADR で決める。

## 決定

**`core/k8sdiff` に 33 本目のシナリオ `TestK8sDiff_S33_IntraTenantDenyBlocksSameTenantTraffic` を足す。分類は `EQUIV` とし、Kubernetes 側と Nayutar 側のどちらのセルにも、その側で実測した値だけを入れる。**

1. **構成。** 1 つのシナリオの中に、Kubernetes の Namespace と Nayutar のテナントの組を 2 つ置く。
   - A：Nayutar は `intraTenant = deny`。Kubernetes は、Namespace 内の全 Pod を選び `ingress` も `egress` も許可しないポリシー（`default-deny-all`）だけを置く。Pod は `client-a` と `server-a`。
   - B：Nayutar は `intraTenant = allow`。Kubernetes は `default-deny-all` に、S23 と同じ「同じ Namespace の Pod からの通信を許す」ポリシーを足す。Pod は `client-b` と `server-b`。
2. **比べるセルは 2 つ。** `intraDeny`（A の client から A の server への TCP 8080）と `intraAllow`（B の client から B の server への TCP 8080）。
   - Kubernetes 側の値は、実 Pod から打ったプローブ（`ProbeTCPFromPod`）の結果である。
   - Nayutar 側の値は、LKAL の宣言から `netpol.DecodeBundle` を経てコンパイルしたポリシーを、`netpol.Evaluate` と `netpol.EvalNft` の両方で評価した結果である（S23〜S27 と同じ経路）。アドレスは Kubernetes 側の Pod の実アドレスを使う。
   - どちらの側のセルにも、期待値の定数を書かない。
3. **Kubernetes 側の手順。** 待ちはすべて条件待ち（`Eventually`・`Consistently`）にする。
   - ポリシーを置く前に、`client-a` から `server-a` へ到達できることを確かめる。あとの拒否が、ポリシーによるものであってリスナーの不在によるものでないことを示すためである。
   - ポリシーを置いたあと、[[0075]] のバリアを通す。陽性対照は B の到達、陰性対照は制限の無い対照 Pod との間の拒否である。
   - `intraDeny` は [[0075]] の安定窓（`AssertNetworkPolicyDeniedConsistently`）で判定し、そのあとのプローブの結果をセルに入れる。
   - 安定窓のあと、`server-a` 自身から `127.0.0.1:8080` へプローブを打ち、リスナーが生きていることを確かめる。死んでいれば失敗とする。
4. **シナリオを足す場所。** 新しいファイル `core/k8sdiff/intratenant_k8sdiff_test.go`（`//go:build k8sdiff`）に置く。記録ツール（`cmd/k8sdiff-record`）とワークフローは、`core/k8sdiff` の `TestK8sDiff_S*` を数えるだけで本数を固定していないので、変えない。`AGENTS.md` の本数の記述は 33 に直す。
5. **[[0048]] の扱いは変えない。** このシナリオを足しても、`core/k8sdiff` は「骨格のみで、実クラスタでは未検証」のままである。[[0048]] 決定 2 の条件（CI の実クラスタでの全件合格と記録）は、33 本に対して満たす。

**本 ADR が決めないこと。** Kubernetes の NetworkPolicy に対応する形の無い Nayutar の設定（テナント内の Pod 単位の許可など）のシナリオ。ノード障害のシナリオ（[[0060]]・[[0061]]）。

## 根拠（調査結果・出典）

### (a) リポジトリの事実（2026-12-05 に確認）

- `intraTenant` の取りうる値は `allow` と `deny` で、省略時は `allow` である（`core/netpol/schema.go:133-137`、`core/netpol/netpol.go:18-19`・`:272-273`）。評価は `core/netpol/netpol.go:410`（`srcT.Tenant == dstT.Tenant && srcT.IntraTenant == IntraTenantAllow`）と `core/netpol/nft.go:141`・`:350`・`:402` が行う。
- S23〜S28 の関数名（`scenarios_k8sdiff_test.go`）に `IntraTenantDeny` を Nayutar 側で評価するものは無い（S23 は `IntraTenantAllowedUnderBaseline`）。
- シナリオ数を固定している箇所は無い。`core/ci_test.go` は `>= 30` を検査し、`cmd/k8sdiff-record/record.go` は `MinScenarios = 30` を下限として `TestK8sDiff_S*` を動的に数える。`record_test.go` の 32 は合成のフィクスチャである。

### (b) 実行した検証（手元の kind v1.37.0 クラスタ。[[0048]] 決定 2 の根拠には使わない）

- `go test -count=1 -tags k8sdiff -run TestK8sDiff_S33_ -v ./core/k8sdiff/...`：`--- PASS: TestK8sDiff_S33_IntraTenantDenyBlocksSameTenantTraffic (14.39s)`。
- 製品の変異を `go test -overlay` で入れて同じ試験を流した（作業ツリーは変えていない）。
  - `netpol.go:410` だけを「テナント内は常に許可」に変える：`netpol.Evaluate (accept) != netpol.EvalNft (drop)` で失敗。
  - `nft.go:141` だけを同様に変える：`netpol.Evaluate (drop) != netpol.EvalNft (accept)` で失敗。
  - 両方を同時に変える：`[S33 EQUIV] k8s != nayutar`、`flags: k8s=map[intraAllow:true intraDeny:false] vs nayutar=map[intraAllow:true intraDeny:true]` で失敗。Kubernetes との比較が不一致を検出している。

### (c) 外部の資料（2026-12-04 の調査。検索結果が引用した公式ページの記述であり、ページ本文は開いていない）

- Kubernetes の NetworkPolicy は許可の足し算だけで、明示の拒否の規則は無い。Namespace 内の全 Pod の ingress を止めるには、`podSelector: {}` と `policyTypes: [Ingress]` を持ち `ingress` の規則を持たないポリシーを置く。同じ Namespace の Pod からの許可は、`ingress[].from` に `podSelector` だけを書く。接続が通るには、送信側の egress のポリシーと受信側の ingress のポリシーの両方が許す必要がある（<https://kubernetes.io/docs/concepts/services-networking/network-policies/>）。
- 同じページは、NetworkPolicy でできないこととして、localhost からの通信や Pod が自分自身へ送る通信を止めることを挙げている。決定 3 の `127.0.0.1` へのプローブがポリシーの影響を受けないことの根拠である。

## 検討した代替案

- **シナリオを足さず、最終報告に穴として書くだけにする**：32 本のままで済む。しかし、`deny` を `allow` と扱う製品の誤りを、オラクルが通してしまう状態が残る。実測では、この変異は 33 本目でしか落ちない。採らない。
- **S23 に `deny` のセルを足す**：本数は増えない。しかし S23 は 1 つの Namespace で `allow` を試す形で、`deny` を足すには 2 つ目の Namespace と陽性対照の取り直しが要り、1 本が 2 つの主張を持つことになる。失敗したときに、どちらの設定の不一致かを名前から読めない。採らない。
- **A だけを置き、陽性対照を制限の無い対照 Pod への到達にする**：Pod が少なくて済む。しかし、比べるセルが拒否の 1 つだけになり、プローブの基盤が壊れて全部が拒否に見える場合と区別する手がかりが、バリアだけになる。B の許可のセルを同じシナリオで比べるほうが、不一致の向きが両方見える。採らない。
- **Kubernetes 側のセルに期待値（拒否・許可）を定数で書く**：既存の S23〜S28 がそうしていた形である。Kubernetes 側の実装（`kube-network-policies`）の挙動が変わっても比較が動かないので、差分オラクルの意味が無くなる。採らない。

## 影響とトレードオフ

- シナリオは 33 本になり、ネットワークポリシーの領域は S23〜S28 と S33 の 7 本になる。番号は領域の並びから外れるが、既存の番号を詰め直すと、[[0048]] や [[0058]]〜[[0061]] が番号で指しているシナリオがずれるので、末尾に足す。
- 手元の実測で、このシナリオは 1 回 14 秒ほどかかる。スイート全体の所要時間が [[0045]] の `timeout-minutes: 20` に対してどれだけ増えるかは、CI の実クラスタで測るまで分からない。
- Nayutar 側の値は、純粋なポリシー核の評価であって、実データプレーンでの到達ではない（S23〜S27 と同じ）。実データプレーンでの拒否は [[0033]]・[[0034]] の試験が受け持つ。
- (b) の結果は手元のクラスタのものである。[[0048]] 決定 2 が求める CI の実クラスタでの合格と記録は、まだ無い。

## 関連ADR

- [[0033]]：`intraTenant` を持つポリシーの核。
- [[0041]]：シナリオの領域配分と `EQUIV` の比較。
- [[0048]]：実装済みの扱いの取り下げと、戻す条件。
- [[0075]]：陰性対照バリアと安定窓。
- [[0034]]：実データプレーンの補強（本 ADR の範囲外）。
- [[0045]]：ワークフローの所要時間の上限。
- [[0058]]・[[0059]]・[[0060]]・[[0061]]：ほかのシナリオの見直し（本 ADR は変えない）。
