# core/work — ワークロードとノード配置単位のスキーマと純粋写像

`core/work/` で作業するときの指示。共通の指示はリポジトリのルートの `AGENTS.md` にあり、ここには繰り返さない。パスはリポジトリのルートからの相対で書いてある。

- 決定は ADR 0037（`accepted`）、および `workload` の 59 バイト名上限の ADR 0071・ADR 0088（`accepted`）。`work.nayutar` グループに 2 層リソース種別 `workload`・`unit` を、`core` グループに最小参照先種別 `secret`・`configmap` を定義する。namespace は持ち込まず、すべての実体はテナント最上位キー空間（`/t/<tenant>/o/...`）に格納する。
- 埋め込み LKAL v0.2 スキーマ（`workload.schema.lkal`・`unit.schema.lkal`・`secret.schema.lkal`・`configmap.schema.lkal`）は `init()` で `resource.CompileKindSchema` を通してコンパイルする。`workload.schema.lkal` は作成経路限定の `field "meta" { open = true, field "name" { max-length = 59 } }` を宣言し、導かれる全子 `unit` 名 `<name>-<index>`（`0..999`）が 63 バイトのノードユニット ID 上限に収まることを式連動試験で固定する（ADR 0071・ADR 0088）。`def "container-template"` と `def "mount"` の値域・正規表現・既定値は `core/node/node.schema.lkal` の `def "unit"`（`id`・`tenant` を除く）と一致させ、`unit.schema.lkal` から `container-template` 部分スキーマを直接導出して `ToNodeUnit` の既定値補完・検査に使う。
- `work.nayutar/unit` の `spec` は親所有部分木（`spec/owner`・`spec/template/**`・`spec/refs/**`、`WorkloadUnitScope()`）と配置所有部分木（`spec/placement/**`、`PlacementUnitScope()`）に構造分離する。未配置状態は `spec/placement = {}`（`K102` 違反）ではなく **`spec/placement` 欄の不在**で表し、退避時は `unit-placement` の `Prune` によるボトムアップ除去で `spec/placement` 自体を消す。
- `ToNodeUnit(tenant, name, spec)` は純粋変換であり、`id = name`・`tenant` は必ずキー空間の引数から導出し、`spec` 内の `tenant` を読まない（閉じたレコードとして拒否する）。
- `ProjectLifecyclePhase` は `core/node/lifecycle.State`（7 フェーズと `Failed`・`HasExited`・`LastExitCode`）から 5 値（`.pending`・`.running`・`.succeeded`・`.failed`・`.stopped`）への決定論的射影を行う。
- `SelectPlacementNode` は `/sys/nodes/*` の死活スナップショット（`NodeCandidate`）のうち `State == detector.StateReady && !Evictable` かつ妥当な RFC 1123 ラベル名のノードから辞書順最小を決定論的に選ぶ。`ShouldEvictPlacement` は配置先ノードが不在または `Evictable == true` のときだけ真を返す（`NotReady` でも退避許可未発行なら偽）。資源量スケジューリングは G1 以降の別 ADR に送る。
- 純粋ライブラリであり、時計・乱数・ネットワーク・ディスク・OS 呼び出しを一切持たず、`core/boundaries_test.go` の全検査と `t.Skip` 禁止を満たす。
