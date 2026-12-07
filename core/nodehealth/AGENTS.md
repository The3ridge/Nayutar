# core/nodehealth — ノードのデバイス・リンク健全性と新規配置除外（cordon）

`core/nodehealth/` で作業するときの指示。共通の指示はリポジトリのルートの `AGENTS.md` にあり、ここには繰り返さない。パスはリポジトリのルートからの相対で書いてある。

- 決定は ADR 0092（`proposed`）。`core/liveness` とはパッケージ境界でも分離し、`core/liveness` を import しない。
- 記録は 9 番目の正規キーファミリー `/sys/node-health/<node>`（1 ノード 1 キー、クラスタ共通）に置き、`/sys/nodes/<node>` から分離する。デバイス・リンク健全性や cordon の更新が死活監視の `ModRev` 比較（疑いラウンド・退避猶予）や配置 `Txn` と競合しないようにするためである。
- 値は `cordon`（`reason`・`since`）・`devices`（CDI 完全修飾名キー）・`links`（`<kind>/<id>` キー）を持つ LKAL-JSON（埋め込み LKAL v0.3 スキーマ `nodehealth.schema.lkal` `nayutar:sys/node-health/0.1` で空レコード禁止 `at-least-one "section"` を含めて検査。ADR 0009 の封筒ではない；`Record.IsEmpty` は自動削除判定用に維持）。UTF-8 バイト長上限（`MaxReasonBytes = 256`）・総バイト上限（`MaxRecordBytes = 65536`）・領域別符号化バイト予算（`MaxCordonBytes = 2048`・`MaxDevicesBytes = 31720`・`MaxLinksBytes = 31720`、合算＋封筒 45B <= `MaxRecordBytes` で領域間のサイズ干渉を禁止）・正準バイト列一致は Go コーデックで補完検証する。
- 記録が保持するのは確定した状態遷移（`.healthy` / `.degraded` / `.failed`）だけで、`.unknown` は置かない。項目の不在は「未観測／監視対象外」を意味し、`.healthy` を意味しない（レコード自体が不在のノードは未 cordon として配置適格になる）。
- 書き込み（`Registry.ApplyPatch` および各部分更新メソッド）は 1 回の CAS `Txn` で行い、`/sys/nodes/<node>` への読み取り専用存在比較（`ModRev != 0`、`/sys/nodes/<node>` の `ModRev` は進めない）と `/sys/node-health/<node>` の `ModRev` 比較を同時に満たすときだけ適用する。意味的な変化がないパッチは `since` を進めず書き込みを発行しないが、線形化 `Get` で `cur.ModRev`（不在は 0）の最新性を確認し、一致時のみ `Unchanged`、古い `cur` は `Conflict` を返す。全欄が空になったレコードは空 JSON を書かずに同一 CAS で自動削除する。
- `cordon` は新規配置の除外だけに効き、既存配置の退避は一切誘発しない。`devices`・`links` の状態は現時点の配置適格性には影響させない。
- 破損または読み取り不能な健全性レコードは fail-closed で配置経路全体を止める（`ErrCorruptRecord` は再投入せず `OnError` 通知、ストア障害や `ErrCompacted` は `ErrReadFailed` で再投入）。
- ノード削除時は `core/liveness.Registry.Delete` が `/sys/nodes/<node>` と `/sys/node-health/<node>` を同一 `Txn` で原子削除し、未登録ノードへの孤立キー残留を防ぐ。管理用の `nodehealth.Registry.Delete` は `/sys/nodes/<node>` の存在を要求せず冪等に削除する。
- 登録簿の試験はインメモリ（`registry_test.go`）と実 3 メンバー etcd（`registry_etcd_test.go`、`-tags etcd`、CI の `store-etcd` ジョブ）で同一スイート `checkHealthRegistryCore` を回し、エンコード境界は `record_test.go`・`fuzz_test.go`、配置・`ModRev` 非結合は `core/sim/clustersim/nodehealth_clustersim_test.go` で確かめる。
- 未実装の範囲：ノード側からのデバイス・リンク健全性の発行器、デバイス・リンク要求を考慮した配置（構造化デバイス要求・G1 スケジューラ）、および固有の Lean 定理は無い（`cordon` の配置効果は ESR モデル `spec/Nayutar/Esr.lean` の `cordoned` が覆い、キー文法は `spec/Nayutar/Keyspace.lean` と DRT で照合する）。
