# core/drt — Lean–Go の差分ランダム試験（DRT）

`core/drt/` で作業するときの指示。共通の指示はリポジトリのルートの `AGENTS.md` にあり、ここには繰り返さない。パスはリポジトリのルートからの相対で書いてある。

- Lean–Go の差分ランダム試験（DRT）は `go test -tags drt ./core/drt`（3 メンバーの etcd 対照は `go test -tags "drt etcd" ./core/drt/etcddrt`）で実行する。通常の `go test ./...` では走らず、Lean を必要としない。スイートは `register`・`store`・`keyspace`・`watchcache`・`liveness`・`envelope`・`refs`・`orderedset`・`patch`・`ownership`・`node`・`netpol`・`esr`・`k8smap`・`identity` の 15 個で、`nayutar-drt <スイート>` が標準入力のケースを 1 行ずつ処理する。
- 件数は `NAYUTAR_DRT_CASES`、乱数シードは `NAYUTAR_DRT_SEED` で指定でき、不一致時は再現用のシードとケースが出力される。

## 対になる Go と Lean

モデルと実装は対で意味論を定める。片方を変えるときはもう片方も変え、該当のスイートで一致を確かめる。

| スイート | Go の実装 | Lean モデル |
| --- | --- | --- |
| `register` | `core/drt` の試験用レジスタ | `spec/Nayutar/Fixture/Register.lean`（ユーザーの所有） |
| `store` | `core/store`（`memstore`・`etcdstore`・テナントのビュー） | `spec/Nayutar/Store.lean` |
| `keyspace` | `core/store/keyspace` | `spec/Nayutar/Keyspace.lean` |
| `watchcache` | `core/store/watchcache/window` | `spec/Nayutar/WatchCache.lean` |
| `liveness` | `core/liveness/detector` | `spec/Nayutar/Liveness.lean` |
| `envelope` | `core/resource/envelope` | `spec/Nayutar/Envelope.lean` |
| `refs` | `core/resource/refs` | `spec/Nayutar/Refs.lean` |
| `orderedset` | `core/resource/orderedset` | `spec/Nayutar/OrderedSet.lean` |
| `patch` | `core/resource/patch` | `spec/Nayutar/Patch.lean` |
| `ownership` | `core/resource/ownership` | `spec/Nayutar/Ownership.lean` |
| `node` | `core/node/lifecycle` | `spec/Nayutar/Node.lean` |
| `netpol` | `core/netpol` | `spec/Nayutar/Netpol.lean` |
| `esr` | `core/controller`（純粋調整核の発行要求全体・スコープ・`DecideRetry`・収束 rank と射影収束述語；既知モデル乖離表は空、本番 `ClassifyWriteError` 未接続と強い主張の条件は ADR 0046） | `spec/Nayutar/Esr.lean` |
| `k8smap` | `core/k8smap`（KRM ↔ LKAL パス写像変換） | `spec/Nayutar/K8sMap.lean` |
| `identity` | `core/identity`（SPIFFE ID・Cedar 主体・`ActorID`・`CheckTenant`） | `spec/Nayutar/Identity.lean` |

Lean 側の入口は `spec/Nayutar/Drt.lean` と `spec/Nayutar/Drt/` にある。スイートを足すときは、両方の側とこの表を更新する。

- `esr` は `ReconcileWorkload`・`ReconcilePlacement` の発行要求全体（テンプレート全欄・`refs`・葉／status パス・`placement`・workload status・`status_ops`）、`InScope`・`ScopesDisjoint`、`DecideRetry` に加え、`workload_rank`（`WorkloadSpecRank`・`WorkloadStatusBad`・`WorkloadRank`；`CollectOwnedUnits` へ射影）・`placement_rank`（`PlacementSpecRank`・`PlacementStatusRank`・`PlacementRank`；全 `units` 対象）・`projected_workload_matched`（`ProjectedWorkloadMatched`・`ProjectedWorkloadStoreWellFormed`；所有 `unit` へ射影し重複名は dedup 前に拒否）・`projected_placement_matched`（`ProjectedPlacementMatched`；所有 `unit` へ射影し `NodeCandidate` 列は順序込み厳密一致）を照合し（ADR 0064・0066）、`core/drt/esr_drt_test.go` の既知モデル乖離表（`esrKnownModelDivergences`）は空（0 件）である。Go と Lean は入力領域の検査も共有しており、不正な所有権スコープ規則（`TestEsrInvalidScopeRuleRejectedByBothGoAndLean`）は双方が拒否し、`ownership_scopes`・`status_prefixes` に重複する `GroupKind` がある場合は後勝ち（last-wins）で一致させる。一方、再試行判定は依然として本番の書き込み失敗経路（`ClassifyWriteError`）から未接続の `DecideRetry` を照合しているため、ADR 0046 決定 2(e) と置換 ADR が揃うまで強い ESR/CORE の主張は名乗らない（強化モデルの 19 保護定理は ADR 0053〜0057・0067・0071・0072 で証明済み）。

- `netpol` は `Compile` の受理・拒否とエラーコード、`Evaluate` と `EvalNft` の判定に加え、`CompileNft` が作る表の全体を比べる。Lean の `tableText`（`spec/Nayutar/Drt/Netpol.lean`）と Go の `renderNftTable`（`core/drt/netpol_drt_test.go`）が、チェインの順序と名前・基底チェインの印と既定ポリシー・各規則の一致項目（conntrack・送信元・宛先・プロトコル・ポート・アドレス族）と動作（`jump` の行き先まで）を同じ文字列にし、結果 JSON の `nft_table` で突き合わせる。`nftables` のテキスト（`RenderNft`）、ガードのチェイン（`guard_forward`・`guard_input`）、`bridge` ファミリのミラーは DRT の外にあり、実カーネル試験（`nftables*_linux_test.go`）だけが確かめる。
