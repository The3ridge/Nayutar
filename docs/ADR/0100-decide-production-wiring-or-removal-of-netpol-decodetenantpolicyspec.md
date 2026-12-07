---
title: 本番呼び出し元の無い netpol.DecodeTenantPolicySpec を廃止し、kind 検証は KindSchema、ノード復号は DecodeBundle に一本化する
status: proposed
date: 2026-12-07
depends-on: ["0033"]
---

# 0100: 本番呼び出し元の無い netpol.DecodeTenantPolicySpec を廃止し、kind 検証は KindSchema、ノード復号は DecodeBundle に一本化する

## コンテキスト

[[0033]] は既定拒否ネットワークポリシーの埋め込みスキーマとして、ノード向けスタンドアロン束（`core/netpol/netpol.schema.lkal`）とクラスタ側リソース種別 `net.nayutar/networkpolicy`（`core/netpol/kind.schema.lkal`）の 2 つを導入した。続く [[0034]] 決定 6 は、`net.nayutar/networkpolicy` の `spec` から `cidrs` を外し、CIDR 割り当てをノード運用者が記述する束（`netpol.schema.lkal`）だけに閉じ込めるとともに、保存済み kind オブジェクトをノード束へ統合する規則（1 テナントに複数オブジェクトがある場合の扱いを含む）を後続のコントローラ ADR へ送った。

その結果、現在の `core/netpol/schema.go:97-116` に残っている公開関数 `netpol.DecodeTenantPolicySpec(tenant string, spec lkal.Record, cidrs []Prefix) (TenantPolicy, error)` は、**本番コードの呼び出し元が 0 件** になっている。本番のノード実行ファイル `cmd/lk-node/main.go:148` はスタンドアロン束を読む `netpol.DecodeBundle` だけを使い、`DecodeTenantPolicySpec` を呼んでいるのは 3 つのテストファイル（`core/netpol/netpol_test.go:845`、`core/netpol/schema_v03_test.go:250,273`、`core/k8smap/k8smap_test.go:448`）に限られる。

一方で、LKAL スキーマ言語 0.3 移行を扱う [[0095]]（`proposed`）では、公開復号境界の検証漏れを塞ぐ過程で `DecodeTenantPolicySpec` にも `ValidateValue`（`core/netpol/schema.go:106`）と専用境界テスト（`core/netpol/schema_v03_test.go:249-283`）を保守し続ける必要が生じている。本番経路が存在しない公開関数を、クラスタ側の既存・新規経路へ配線して生かすべきか、それとも引き算優先で廃止すべきかを決定する必要がある。

## 決定

**`netpol.DecodeTenantPolicySpec`（`core/netpol/schema.go:97-116`）を廃止・削除する。** 本番経路へ仮配線したりテスト専用の公開 API として温存したりしない。

1. **責務の置き換え（既存 2 境界への一本化）**
   - クラスタ側リソース `net.nayutar/networkpolicy` の既定値補完と値検証は、`netpol.KindSchema()`（`core/netpol/schema.go:54-59`、`core/netpol/kind.schema.lkal`）とそれを用いる汎用リソース境界（`core/resource.Objects`・`core/wire`、[[0025]]・[[0027]]）および `core/k8smap`（`core/k8smap/validate.go:30-39,107-160`、[[0040]]・[[0047]]）が担う。`kind.schema.lkal`、`netpol.KindSchema()`、`ResourceGroup`・`ResourceKind`・`QualifiedResourceKind` は維持する。
   - ノード向けポリシー束の LKAL 復号と配備前検査（`CheckDeployable`）は、`netpol.DecodeBundle`（`core/netpol/schema.go:62-95`）に一本化する。`core/netpol/schema.go:142-181` の非公開ヘルパ `decodeTenantPolicyBody` は `decodeBundleTenant`（`:118-140`）専用として統合するか非公開のまま保つ。
   - 保存済み `net.nayutar/networkpolicy` リソースからノード束を生成する変換・統合契約は、[[0034]] 決定 6 のとおり後続のネットワークポリシーコントローラ ADR で、複数オブジェクト統合規則とあわせて新たに設計する。

2. **既存テストと領域文書の移行先**
   - `core/netpol/netpol_test.go:845-854`（`TestDecodeBundleAndKindSchemaObjectsIntegration`）：`DecodeTenantPolicySpec` 経由で既定値補完を確認する代わりに、`objs.Create` が返した `created` レコード上の `spec/intraTenant`（`.allow`）と `spec/rules/allow-ext/protocol`（`.any`）を直接検証する。束の復号→`Compile` 経路は同テスト `:747-797` の `DecodeBundle` 側で引き続き検証する。
   - `core/netpol/schema_v03_test.go:249-251,273-279`：`DecodeTenantPolicySpec` 呼び出しを削除し、`ks.Schema().Validate`・`ks.Schema().ValidateValue`・`objs.Create`（および HTTP/2 境界の `core/wire/schema_v03_boundary_test.go:53-140`）で `kind.schema.lkal` の v0.3 制約と越境 `peerTenant` 受理・既定値補完を検証する。
   - `core/k8smap/k8smap_test.go:448-450`（`TestRoundTripAllFiveKinds`）：`netpol.DecodeTenantPolicySpec(back.Tenant, specRec, nil)` 呼び出しを削除する。直前の `:421-447` にある `lkal.Equal`・`validateWithKindSchema`・`orderedset.Entries` の検査が往復一致・種別スキーマ適合・順序付き集合の整合を既に網羅している。
   - `core/netpol/AGENTS.md:8` の `DecodeTenantPolicySpec` 言及を削除し、kind 検証は `KindSchema`、束復号は `DecodeBundle` である旨へ更新する。

本 ADR は `proposed` の設計決定であり、上記コード・テスト・文書の削除と移行は承認（`accepted`）後に実施する。

## 根拠（調査結果・出典）

1. **現在テナントポリシーがノードへ届く経路は `DecodeBundle` のみである**
   - ノード設定の復号：`cmd/lk-node/main.go:131-138` が設定ファイルを読み込み、`node.DecodeConfig`（`core/node/config.go:109-300`）が `core/node/node.schema.lkal:132-144` に従って `netpol { policyFile, nftBin }` を検証する（`unit.tenant` 指定時は `netpol` 必須、`core/node/config.go:229-235`、[[0034]] 決定 4）。
   - 束の読込・復号・コンパイル・強制：`cmd/lk-node/main.go:143-193` が `cfg.Netpol.PolicyFile` をディスクから読み込み、**`netpol.DecodeBundle`（`core/netpol/schema.go:62-95`）** で `core/netpol/netpol.schema.lkal:1-99` の補完・検証および `CheckDeployable`（`core/netpol/deploy.go:36-63`）を通したうえで、`netpol.Compile`（`core/netpol/netpol.go:224-310`）→ `cp.ValidateUnitSubnets` / `ValidateUntenantedSubnets`（`cmd/lk-node/main.go:160-166`）→ `enforcer.ApplyCompiled`（`:190`）の順にコンテナ起動前へ強制する。
   - 束の生成元：本番の `lk-node` に対する `policyFile` はノード運用者が用意する静的 LKAL ファイルであり（[[0034]] 決定 6・7）、クラスタ上の `net.nayutar/networkpolicy` を監視して束を書き出す本番コントローラも API サーバ実行ファイルも存在しない（`cmd/` 配下は `check-protected-theorems`・`dev-etcd`・`k8sdiff-record`・`lk-node`・`nayutar-harness` のみ、`core/controller/` 配下は未配線の `workload.go` と `placement.go` のみ、`core/controller/AGENTS.md:5`）。
   - 差分オラクルの束生成経路も `DecodeBundle` を使う：`core/k8sdiff/scenarios_k8sdiff_test.go:3039-3061`（`storeAndCompileNayutarNetpol`）は `core/wire` 経由で `net.nayutar/networkpolicy` を保存したあと、`core/k8sdiff/netpol_bundle.go:28-105`（`DeriveNetpolBundleLKAL` → `CompileNetpolBundleFromDecls`）で LKAL 束文書を組み立てて **`netpol.DecodeBundle`（`:102`）** へ渡している（[[0041]]・[[0083]]）。

2. **`DecodeTenantPolicySpec` は将来のコントローラ契約と形が合っていない**
   - `DecodeTenantPolicySpec`（`core/netpol/schema.go:100-116`）は「1 テナントにつき 1 つの `spec` レコード」を単独で `TenantPolicy` 1 個へ復号するシグネチャであり、[[0034]] 決定 6 が後続コントローラ ADR に委ねた「1 テナント内の複数 `networkpolicy` オブジェクトの統合規則（`intraTenant` 競合やルール `order` のマージ）」を表現できない。
   - 同関数は呼び出し側引数の `tenant` 文法も `cidrs` の非空・正準性も検査せず（実際 `core/k8smap/k8smap_test.go:448` は `cidrs = nil` で呼んでいる）、`CheckDeployable` や `Compile`（異テナント間 CIDR 非重複・`peerTenant` 存在・ポート指定時の `tcp`/`udp` 限定）も実行しない。不完全な中間復号器を公開 API として維持する根拠がない。

3. **テストカバレッジの損失は 0 である**
   - `kind.schema.lkal` の制約検査は `core/netpol/schema_v03_test.go:246-254,269-282`（`ks.Schema().Validate`・`ValidateValue`・`objs.Create`）、`core/netpol/render_test.go:376-402`（`TestKindSchemaRejectsCIDRs`）、`core/wire/schema_v03_boundary_test.go:53-140`、`core/k8smap/validate.go:30-39,107-160` が既に担っている。
   - `decodeTenantPolicyBody` と `decodeRuleRecord`（`core/netpol/schema.go:142-231`）の復号ロジックはすべて `DecodeBundle` → `decodeBundleTenant` 経由で本番・テスト双方から通る。

（本判断はすべてリポジトリ内の不変条件・コード・ADR に基づくため、外部の一次情報源は参照していない。）

## 検討した代替案

1. **クラスタ側 `net.nayutar/networkpolicy` 種別の書き込み経路（`core/resource.Objects`・`core/wire`）へ接続する**
   - **不採用の理由**：`core/resource.Objects` と `core/wire` は `netpol.KindSchema()` による汎用スキーマ検証・既定値補完を既に実行しており（[[0025]]・[[0027]]・[[0033]]）、保存対象は `TenantPolicy` 構造体ではなく `lkal.Record` 封筒である。書き込み時点にはテナント CIDR 割り当ても他テナント集合も存在せず、`DecodeTenantPolicySpec` を呼んでも `Complete` と `ValidateValue` を二重実行するだけになる。そもそも本番のクラスタ API サーバ実行ファイルもまだ存在しない。

2. **保存済み `net.nayutar/networkpolicy` をノード束へ変換するコントローラ（または `core/k8sdiff/netpol_bundle.go`）へ接続する**
   - **不採用の理由**：本番のネットワークポリシーコントローラは未設計・未実装であり、複数オブジェクト統合規則自体が [[0034]] 決定 6 で後続 ADR へ送られている。契約未定のまま 1 対 1 シグネチャの `DecodeTenantPolicySpec` を先出しで配線すると、将来の統合仕様と食い違う。また `core/k8sdiff/netpol_bundle.go:93-105` を `DecodeTenantPolicySpec` へ切り替えると、本番 `cmd/lk-node/main.go:148` が通る `netpol.schema.lkal`（`key-ref` を含む）と `DecodeBundle` の `CheckDeployable` 経路から差分オラクルが外れてしまい、オラクルの忠実度が落ちる。

3. **`core/k8smap` の `NetworkPolicy` 変換（`core/k8smap/codec_envelope.go:510-587`）から呼ぶ**
   - **不採用の理由**：`core/k8smap` は `core/k8smap/validate.go:30-39,107-160` と `codec_envelope.go:96-105` で既に `netpol.KindSchema()` の `ValidateValue` と `Complete` を全 5 種別共通に通している。加えて `decodeCompletedNetpolSpec` / `decodeCompletedNetpolRule`（`codec_envelope.go:510-587`）は、`orderedset` のマップキー名（`ingress-0` 等、`core/k8smap/validate.go:708-728`）の検査と、正確なパス付きの `ErrMalformed` / `ErrUnsupportedFeature` 分類（例：ICMP の `ErrUnsupportedFeature` 記録 `:583-585`、非 TCP/UDP での `ports` 拒否 `:577-579`）を要する。`netpol.Rule`（`core/netpol/netpol.go:85-95`）はマップキーを保持せず、`DecodeTenantPolicySpec` はこれらの分類を返せないため置換不能であり、Lean 4 モデル `spec/Nayutar/K8sMap.lean` との 1 対 1 照合（[[0040]]・[[0047]]）にも不要な二重復号を挟むだけになる。

4. **テスト専用・将来のコントローラ向けプレースホルダとして公開のまま残す**
   - **不採用の理由**：本番呼び出し元 0 件の公開 API を残すと、[[0095]] の境界検証強化のように存在しない本番境界への保守コストが継続発生する。引き算優先の方針に反し、未実装の「kind→ノード束統合経路」が既に存在するかのような誤認を招く。

## 影響とトレードオフ

- **得るもの**：本番呼び出し元 0 件の公開 API とその重複テスト保守コストを削減できる。`core/netpol` の公開スキーマ境界が「クラスタ側種別定義の `KindSchema()`」と「ノード側束復号の `DecodeBundle()`」の 2 本に明確化され、将来のコントローラ ADR が仮の 1 対 1 シグネチャに縛られずに複数オブジェクト統合設計を行える。
- **失うもの**：テストから単一の `networkpolicy` `spec` レコードを直接 `netpol.TenantPolicy` 構造体へ変換する便利関数を失う。テストでは `Objects.Create` の返却レコード検査または `DecodeBundle` 経路を使う必要がある。
- **引き受けるリスク**：後続のネットワークポリシーコントローラ ADR で、保存済み `networkpolicy` の `spec` を Go 構造体へ復号する処理が改めて必要になった場合、その時点で統合規則に見合った復号関数を新規実装する手間が生じる（ただし現行の 1 対 1 シグネチャはそのまま再利用できる可能性が低いため、再設計コスト増は小さい）。
- **今後の検証ゲート**：本 ADR が `accepted` となり削除と 3 テストファイルの移行を実施する際、`test -z "$(gofmt -l .)"`、`go vet ./...`、`go test ./...`、`go test -tags drt ./core/drt/...`、`go test -c -tags k8sdiff ./core/k8sdiff` の全通過、および `rg DecodeTenantPolicySpec core cmd spec` の一致 0 件を完了条件とする。
- **未確認事項**：本 ADR 起票時点ではコードとテストを変更していないため、削除・テスト移行後の各テストスイート通過は未確認である。また、1 テナントに複数の `net.nayutar/networkpolicy` が存在する際の統合規則およびテナント CIDR の供給経路は [[0034]] 決定 6 のとおり後続コントローラ ADR の範囲であり未確定である。さらに `proposed` の [[0095]] との実装・マージ順序（`core/netpol/schema.go:106` と `core/netpol/schema_v03_test.go:250,273` が先にコミットされるか、本 ADR の削除が先に入るか）も未確定である。

## 関連ADR

- [[0033]]（`depends-on`）：`core/netpol` の純粋核、`netpol.schema.lkal`、`net.nayutar/networkpolicy` の `KindSchema`、および `DecodeBundle` / `DecodeTenantPolicySpec` を導入した実現 ADR。
- [[0034]]：決定 4・6・7 で `net.nayutar/networkpolicy` から `spec.cidrs` を外し、CIDR 管理を運用者記述の束に限定するとともに、kind オブジェクトからノード束への統合規則を後続コントローラ ADR へ送った。本 ADR が `DecodeTenantPolicySpec` を廃止する直接の前提。
- [[0016]]・[[0031]]：既定拒否 `nftables` 方針と `lk-node` 実行基盤の前提 ADR。
- [[0025]]・[[0027]]：封筒の 2 入口と `KindSchema` による種別検証・既定値補完を定め、廃止後もクラスタ側検証を担う根拠となる ADR。
- [[0040]]・[[0047]]：`core/k8smap` の `NetworkPolicy` 写像が `netpol.KindSchema()` を使い `DecodeTenantPolicySpec` を要しない根拠となる ADR。
- [[0041]]・[[0083]]：差分オラクルのネットワークポリシー経路が `DeriveNetpolBundleLKAL` 経由で `netpol.DecodeBundle` を使うことを示す ADR。
- [[0095]]（`proposed`）：LKAL スキーマ 0.3 移行に伴い `DecodeTenantPolicySpec` への `ValidateValue` 追加を対象に含めていたが、本 ADR により同関数を廃止するとその対象自体が不要になる。


