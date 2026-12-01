---
title: kube-network-policies の起動同期レース対策として陰性対照バリア・Consistently 安定窓・プローブ基盤障害の即失敗を必須とする
status: proposed
date: 2026-11-30
depends-on: ["0041", "0048"]
---

# 0075: kube-network-policies の起動同期レース対策として陰性対照バリア・Consistently 安定窓・プローブ基盤障害の即失敗を必須とする

## コンテキスト

[[0041]] 決定 2 は、Kubernetes v1.37 外部差分オラクル（`core/k8sdiff`）の `kind` クラスタにおいて、既定の `kindnet` に `kubernetes-sigs/kube-network-policies` を併用する構成を採り、新規 Pod 起動直後の `@podips-v4` 同期レース（最大約 1 秒）を塞ぐ手段として「(a) Pod の `Ready` 条件到達、(b) 非空の `status.podIP` 確認、(c) 許可された対照経路（または自 NS 内の既知許可経路）の疎通成功」の 3 段から成る陽性対照バリアを定めた。

ところが、2026-11-30 に一次資料（`kubernetes-sigs/kube-network-policies` Issue #452）と `core/k8sdiff` の現行コードを突き合わせた結果、この陽性対照バリアだけでは同期レースを防げず、さらに現行の拒否判定には偽陰性（壊れたプローブによる偽の緑）の穴も残っていることが判明した。

1. **陽性対照バリアは未同期窓のあいだにそのまま通過する。** `kubernetes-sigs/kube-network-policies` Issue #452 によれば、新規 Pod の IP が nftables の `@podips-v4` 集合へ同期されるまでのあいだ（起動後最大約 1 秒）、当該 Pod のパケットは `NFQUEUE` へ送られず**素通りして許可（ALLOWED）される**（この窓に開かれた接続は conntrack でも許可済みと記録される）。したがって、「許可された対照経路の疎通が成功する」という陽性対照（`core/k8sdiff/k8sclient_k8sdiff.go:667-671` の `WaitNetworkPolicyReady`）は、`@podips-v4` が未同期の瞬間に 1 回目で成功してしまい、対象 Pod にポリシー強制が有効化された証拠にならない。その結果、直後に走る拒否セルの単発プローブが未同期窓に当たって素通りし、偽陽性（拒否されるべき経路が許可と観測される）を引き起こす構造的欠陥がある。
2. **拒否判定が単発プローブであり、`Consistently` が一度も呼ばれていない。** `core/k8sdiff/barrier.go:57` に `sim.Clock` 駆動の `Consistently` が実装されているが、`core/k8sdiff/scenarios_k8sdiff_test.go` からの呼び出しは 0 件である（[[0048]] 根拠節の欠陥 8）。S23〜S27 の拒否セル（`scenarios_k8sdiff_test.go:2560,2671,2756,2871,2941`）はいずれも 1 回の `ProbeTCPFromPod` で判定している。
3. **`ProbeTCPFromPod` がプローブ実行基盤の失敗を「拒否」へ畳み込んでいる。** `core/k8sdiff/k8sclient_k8sdiff.go:651-663` の `ProbeTCPFromPod` は、親コンテキストが生きている限り `ExecInPod` が返したあらゆるエラー（4 秒の個別タイムアウト、API サーバ／exec 接続障害、リスナー不在、busybox `nc` の引数不適合など）を `(false, nil)` として返す（[[0048]] 根拠節の欠陥 9）。拒否を期待するセルでは `false` が期待値に一致するため、プローブやテスト基盤が壊れていても `CompareEquiv` が偽の緑で通ってしまう。

満たすべき制約は次のとおりである。

- [[0041]] は `accepted` であるため既存行を書き換えない（`AGENTS.md` の DocDag 規則）。[[0048]] 決定 2(b) は、[[0041]] が明示的に定めた機構を変更する場合は [[0041]] に依存する新規 ADR を起票すると定めている。
- [[0041]] 決定 2 の CNI 選定（`kindnet` + `kube-network-policies`）と 7 日間運用での撤退基準（Calico 切替）、および [[0041]] 決定 4 の固定 `time.Sleep` 禁止は維持する。
- [[0001]] 前提 6 と [[0048]] 決定 2(d) に従い、偽陽性（未同期素通りによる赤）と偽陰性（プローブ基盤障害による偽の緑）の両方を構造で防ぐ。

## 決定

**`core/k8sdiff` のネットワークポリシー検証バリアを補強し、すべてのネットワークポリシー強制シナリオに「陰性対照バリア」と「`Consistently` 安定窓による拒否判定」を必須とし、`ProbeTCPFromPod` はプローブ／実行基盤の障害でテストを即座に失敗させる。**

1. **陽性対照に加えて「陰性対照バリア（negative-control barrier）」を必須とする。**
   - `NetworkPolicy` による遮断を検証するすべてのシナリオ（S23〜S27 および後続のすべてのポリシー強制シナリオ）は、対象マトリクスの判定に入る前に、次の 4 条件をすべて満たさなければならない。
     - (a) すべての試験 Pod が `Ready=True` に到達していること（[[0041]] 決定 2 維持）。
     - (b) すべての試験 Pod が非空の `status.podIP` を持つこと（[[0041]] 決定 2 維持）。
     - (c) **陽性対照**：既知の許可経路（対照ポートまたは許可対象 Pod）への疎通が `Eventually` で成功すること。これにより、対象 Pod のネットワーク到達性と宛先エコーリスナーの生存を確かめる。
     - (d) **陰性対照**：ポリシー強制を受ける**すべての対象 Pod $P$（送信元 Pod だけでなく宛先専用 Pod も含む）**について、**$P$ 自身のポリシーだけが唯一の遮断要因となる既知拒否プローブ**がプローブ基盤エラーなしに実際に遮断されることを `Eventually` で確認すること。具体的には、(i) $P$ から Ingress `NetworkPolicy` を持たない未許可の対照宛先（リスナー稼働中）への egress 接続が遮断されること、または (ii) Egress `NetworkPolicy` を持たない無制限の対照 Pod から $P$ の未許可 ingress ポート（リスナー稼働中）への接続が遮断されること、のいずれか（対象シナリオが egress／ingress どちらを検証するかに応じて必要な側、または両方）を確認する。
   - **単一プローブによる OR 発火の落とし穴を避ける。** `kube-network-policies` は `ip saddr @podips-v4` **または** `ip daddr @podips-v4` のいずれか一方が一致すると `NFQUEUE` へ送り、Kubernetes の `NetworkPolicy` も送信側 Egress **または** 受信側 Ingress のいずれかが拒否すれば遮断する。したがって双方に `default-deny-all` が掛かった `a1 -> b1` の遮断観測は `a1` の IP だけが `@podips-v4` に乗った瞬間に成立してしまい、後から起動した宛先 Pod `b1`（たとえば S25 で `nsA` 側 Egress が許可済みで `b1` の Ingress だけが遮断を担うケース）の同期完了を証明しない。各対象 Pod $P$ ごとに「$P$ のポリシーのみが遮断要因となる」陰性対照を課すことで、送信元・宛先の全 Pod IP が `@podips-v4` と Pod informer に同期されたことを個別に裏付ける。
   - S28（`NetworkPolicy` 0 件時の Kubernetes 既定許可 vs Nayutar 既定拒否の `DIVERGE-SPEC`）のようにテスト対象 Namespace へポリシーを一切配置しないシナリオでは、対象 Namespace へ陰性対照ポリシーを投入すると「ポリシー 0 件」の前提が壊れるため、対象 Namespace 内の陰性対照は課さない。代わりに、クラスタ初期化時に `kube-network-policies` DaemonSet の全 Pod `Ready` を確認したうえで、対象 Pod の (a)(b) と既知許可疎通（`Eventually`）を確認する。
2. **拒否セルの判定には単発プローブを禁止し、最小プローブ回数を保証した `Consistently` 安定窓を必須とする。**
   - 陰性対照バリアを通過したあと、マトリクス上のすべての「拒否（`Allowed: false`）」セルは、単発の `ProbeTCPFromPod` で判定してはならない。
   - `core/k8sdiff/barrier.go` の `Consistently`（`sim.Clock` 駆動、`time.Sleep` 禁止）は現在、1 回目の開始前に `deadline := clock.Now().Add(window)` を計算し、各回終了後に `!clock.Now().Before(deadline)` なら即 `nil` を返すため、無応答ドロップ時の `kubectl exec ... nc -z -w 1`（1 回あたり 1 秒超＋exec 遅延）では `window = 2s` でも**単発 1 回で終了しうる**。
   - したがって、拒否判定の安定窓は「同期レース上限（約 1 秒）を上回る時間窓（例：`window >= 2s`）」に加えて、**最小プローブ回数（例：連続 3 回以上の逐次プローブ実行、または開始時刻が初回開始から同期窓 ~1 秒以上経過した後のプローブを少なくとも 1 回含むこと）**を必須条件とし、高負荷ランナー上の遅いプローブによって 1 回判定へ退化することを防ぐ。
   - 安定窓および最小回数の途中で 1 回でも許可（`true`）または基盤エラー（`err != nil`）が観測された場合は、即座に失敗とする。
3. **`ProbeTCPFromPod` はプローブ／実行基盤の障害を拒否 `(false, nil)` に変換せず、エラー `(false, err)` を返してテストを失敗させる。**
   - `ExecInPod` 自体の失敗（API サーバ／SPDY 接続失敗、認証エラー、Pod 不在、コンテナ起動失敗、親コンテキストのキャンセルや期限切れ等）、シェル実行不能、プローブコマンド未検出（exit code 126/127 等）といった基盤障害は、すべて非 `nil` のエラーとして返し、呼び出し側のシナリオを `t.Fatalf` で即失敗させる。
   - コンテナ内の TCP プローブは、プローブコマンドが正常に実行されたうえで接続が拒否・タイムアウトした場合（例：明示的なセンチネル出力または終了コード分類で「`nc`／ソケット接続が正常起動し、接続失敗のみを返した」と判別できる場合）に限り `(false, nil)` を返す。
   - テスト境界（`core/boundaries_test.go` はビルドタグなしファイルでの `os/exec` を禁止）と整合させるため、プローブ出力／終了コードの純粋分類器（または差し替え可能な exec 実行インターフェース）および最小回数つきの `Consistently` 補助はビルドタグなしの `core/k8sdiff` ファイルへ切り出して通常の `go test` で単体検証し、`ProbeTCPFromPod` 結合自体は `//go:build k8sdiff` 側の `TestK8sDiff_HarnessSelfCheck` でも検証する。
   - あわせて、拒否対象の宛先 Pod 上でエコーリスナーが実際に待ち受けていることは、陽性対照（同一 Pod 上の別許可ポート、または許可された対照経路からの接続成功、あるいはリスナー起動確認）で事前に担保し、リスナー停止による偽の拒否を防ぐ。
4. **[[0041]] 決定 2 の撤退基準と [[0048]] の復帰条件は維持する。**
   - 陰性対照バリア・`Consistently` 安定窓・プローブエラー分離を実装してもなお、[[0045]]・[[0048]] の 7 日間連続運用で `kube-network-policies` の同期レース起因の偽陽性が 1 件でも残存した場合は、[[0041]] 決定 2 の撤退基準どおり `disableDefaultCNI: true` + Calico へ切り替える後続 ADR を起票する。
   - `core/k8sdiff` を実装済み一覧へ戻す判定は [[0048]] 決定 2 の全条件（CI 実クラスタでの初回全件 PASS・決定 5 の実行記録）に従う。

## 根拠（調査結果・出典）

- **内部不変条件とリポジトリのコード事実（2026-11-30 確認）**：
  - [[0001]] 前提 6 は「正解を機械判定できるオラクルを先に用意し、外から確かめられる形にする」と定める。未同期窓で素通りするオラクル（偽陽性）と、プローブ障害を拒否と誤認するオラクル（偽陰性）はいずれもこの前提を損なう。
  - `core/k8sdiff/k8sclient_k8sdiff.go:665-671` の `WaitNetworkPolicyReady` は `Eventually` で `ProbeTCPFromPod` の `true`（許可疎通の成功）だけを待っており、拒否が効き始めたことを一度も観測しない。
  - `core/k8sdiff/k8sclient_k8sdiff.go:651-663` の `ProbeTCPFromPod` は、`c.ExecInPod(pctx, ...)` がエラーを返したとき `ctx.Err() != nil` でなければ無条件に `return false, nil` を返す。個別プローブの 4 秒タイムアウト（`pctx`）、`kubectl`/SPDY 相当の API エラー、存在しない `nc` オプション、落ちたリスナーのいずれもポリシー拒否と区別されない。
  - `core/k8sdiff/barrier.go:57-91` は `Consistently` を定義し、`cond` が `false` または非 `nil` エラーを返すと即座に失敗する契約を持つが、`core/k8sdiff/scenarios_k8sdiff_test.go` からは 0 回しか呼ばれていない。また `barrier.go:77-91` は 1 回目の実行前に `deadline := clock.Now().Add(window)` を計算し最小試行回数を強制しないため、1 回の実行に 2 秒以上掛かる遅い `nc -z -w 1` + `kubectl exec` プローブでは `window = 2s` でも 1 回で `nil` を返して終了する（2026-11-30 に擬似時計の `go test -overlay` で `samples == 1, err == nil` を実測確認）。
  - `core/k8sdiff/scenarios_k8sdiff_test.go:2550,2662,2730-2759,2839,2933` では宛先 Pod `b1` が最後に起動され、特に S25（`:2730-2759`）では `nsA` が `nsB:8080` への Egress を許可しているため、`a1 -> b1:8080` の遮断は `b1`（`nsB` Ingress）の同期に依存する。`kube-network-policies` は `ip saddr @podips-v4` と `ip daddr @podips-v4` の OR で `NFQUEUE` へ送るため、送信元側のみの陰性対照や双方に `default-deny-all` が掛かったプローブでは `b1` の未同期を見逃す。
  - `core/k8sdiff/scenarios_k8sdiff_test.go:2552-2563`（S23）ほか S24〜S27 は陽性対照の直後に単発プローブで拒否セルを評価しており、S28（`:2987-2993`）は `WaitNetworkPolicyReady` すら通らず単発プローブしている。
  - `ExecInPod` と `ProbeTCPFromPod` は `//go:build k8sdiff` 配下の `core/k8sdiff/k8sclient_k8sdiff.go` に置かれており、`core/boundaries_test.go` がタグなしファイルでの `os/exec` を禁止している。そのため、プローブ分類器と最小回数 `Consistently` の純粋部分はタグなしファイルへ分離して通常 `go test` で検証し、`ProbeTCPFromPod` 自体は `-tags k8sdiff` 側で検証する構成が要る。
  - [[0048]] 決定 2(d) は `Consistently` 安定窓とプローブ基盤エラーのテスト失敗化を要求し、同決定 2(b) は [[0041]] が名指しした機構の変更に新規 ADR の起票を求めている。
- **一次資料（2026-11-30 確認）**：
  - `kubernetes-sigs/kube-network-policies`（https://github.com/kubernetes-sigs/kube-network-policies ）Issue #452：新規 Pod 起動後、その IP が nftables の `@podips-v4` 集合へ同期されるまで（最大約 1 秒）、当該 Pod のパケットは `NFQUEUE` をバイパスして**許可（ALLOWED）**され、そのあいだに確立された接続は conntrack 上も許可済み扱いとなる。この挙動は fail-open（未同期時は素通り）であるため、許可経路の疎通成功（陽性対照）は `@podips-v4` 同期完了の証拠にならず、拒否経路の遮断確認（陰性対照）が必要になる。
- **確かめていない範囲**：
  - 本 ADR 執筆時点で、`kind` + `kube-network-policies` の実クラスタ上で Issue #452 の素通りや陰性対照バリアの所要時間はまだ実測していない（[[0048]] 根拠節と同じく、実クラスタでの初回実行と 7 日間記録で検証する）。

## 検討した代替案

- **[[0041]] の陽性対照バリアのまま、Pod 起動後に固定の `time.Sleep(2 * time.Second)` を挟む**：実装は 1 行で済む。しかし [[0041]] 決定 4 と [[0048]] 決定 2(d) が禁じる実時計固定スリープを持ち込むことになり、CI ランナーが高負荷で同期が 2 秒を超えた場合に再びフレークする。また `ProbeTCPFromPod` のエラー握りつぶしによる偽陰性も解消しないため採らない。
- **`kube-network-policies` を直ちに捨てて、最初から `disableDefaultCNI: true` + Calico へ切り替える**：`@podips-v4` の `NFQUEUE` 同期レース自体は消える。しかし [[0041]] 決定 2 が Calico を退けて `kindnet` + `kube-network-policies` を選んだ理由（CI ランナーでの起動時間・メモリ消費の軽さ）は変わっておらず、まだ実クラスタでの 1 回の計測も行われていない（[[0048]]）。陰性対照バリアと `Consistently` 窓で同期完了を正しく観測できるかを先に実クラスタで確かめ、偽陽性が 1 件でも残れば [[0041]] 決定 2 の撤退基準どおり Calico へ移るほうが段階的かつ根拠がある。
- **陰性対照バリアだけを入れ、陽性対照バリアを廃止する**：待ち手順が 1 段減る。しかし陰性対照だけだと、宛先 Pod のリスナーが起動失敗している場合やネットワーク全体が壊れている場合にも接続失敗が「遮断された」と見えてしまい、偽陰性を検出できない。陽性対照（疎通可能・リスナー稼働の確認）と陰性対照（`@podips-v4` 同期・遮断有効化の確認）の双方を対で置く必要がある。
- **陰性対照バリアだけを入れ、拒否セルの `Consistently` 窓を省く**：実行時間はわずかに短くなる。しかし陰性対照とは別の対象 Pod や後続で適用した `NetworkPolicy` 変更の反映揺らぎ、あるいは単発の過渡的な到達失敗を吸収できない。[[0048]] 決定 2(d) も拒否判定の `Consistently` を要求しているため、両方を必須とする。

## 影響とトレードオフ

- **得るもの**：
  - `kube-network-policies` Issue #452 の fail-open 同期窓を陽性対照が素通りする構造的欠陥を塞ぎ、拒否セル判定前に `@podips-v4` 同期完了を機械的に観測できる。
  - `ProbeTCPFromPod` の基盤エラー分離と陽性対照の組み合わせにより、`ExecInPod` 障害やリスナー不在が「拒否＝緑」に化ける偽陰性を防げる。
  - 拒否判定が `Consistently` 安定窓を通ることで、[[0041]] 決定 4・[[0048]] 決定 2(d) の文面と実装が一致する。
- **失うもの**：
  - ネットワークポリシー各シナリオに陰性対照用のポート／宛先設定と `Consistently` 安定窓（1 拒否セルあたり数秒）が加わるため、S23〜S27 の実行時間が延びる。
  - `ProbeTCPFromPod` のコンテナ内プローブ実装が、単純な `nc -z -w 1` の終了コード 0/非 0 判定から、基盤失敗と接続拒否を区別する形へやや複雑化する。
- **引き受けるリスク**：
  - `Consistently` 窓と陰性対照バリアの追加により、スイート全体の所要時間が [[0048]] 決定 4 の `timeout-minutes` 基準（`3T <= 20分`）を圧迫する可能性がある。その場合は並列化や不要な Pod 起動の削減で吸収し、上限は安易に引き上げない。
  - 陰性対照バリアと `Consistently` 窓を入れても、Pod 単位やポリシー更新単位の非同期レースで偽陽性が残る可能性がある。その場合は [[0041]] 決定 2 の撤退基準に従い、Calico へ切り替える後続 ADR を起票する。
- **今後の検証ゲート**：
  - ビルドタグなしの `core/k8sdiff` 単体テスト（`go test -race -count=1 ./core/k8sdiff/...`）で、切り出した純粋プローブ分類器（または差し替え可能な exec ランナー）が基盤エラーを `(false, err)` として分離すること、および最小回数つきの `Consistently` が遅いプローブでも 1 回終了せず最小回数を満たし途中失敗や基盤エラーで即失敗することを検証する。
  - `go vet -tags k8sdiff ./core/k8sdiff/... && go test -c -tags k8sdiff ./core/k8sdiff` が通り、`-tags k8sdiff` の `TestK8sDiff_HarnessSelfCheck` で `ProbeTCPFromPod` の基盤エラー伝播を検証する。
  - [[0048]] 決定 2・5 に従い、GitHub Actions の `k8s-diff` 実クラスタ実行で S23〜S28 を含む全シナリオが初回 PASS し、7 日間連続の実行記録で偽陽性 0 件を確かめる。
  - `docdag validate --immutable-since main && docdag lint --strict`。

## 関連ADR

- [[0041]]：決定 2 の `kindnet` + `kube-network-policies` 構成と陽性対照バリア・Calico 撤退基準、および決定 4 の `Consistently`・固定スリープ禁止を定める。本 ADR は決定 2 のバリアを陰性対照で補強する。
- [[0048]]：差分オラクルの実装済み扱いを取り下げ、決定 2(b) で [[0041]] の機構変更に新規 ADR を要求し、決定 2(d) で `Consistently` 安定窓とプローブ基盤エラーの即失敗を実装済み復帰条件に定める。
- [[0016]]・[[0033]]・[[0034]]：Nayutar 側の既定拒否ネットワークポリシー仕様。差分オラクルが比較する対象である。
- [[0018]]：決定 1 の G0 合格条件（`kind` v1.37 差分 30 シナリオ以上・偽陽性 0 件）。
- [[0045]]：`k8s-diff.yml` の毎晩実行と 7 日間記録の運用を定める。
