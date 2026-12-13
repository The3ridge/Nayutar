# core/identity — SPIFFE ID・Cedar 主体・ActorID の純粋写像

`core/identity/` で作業するときの指示。共通の指示はリポジトリのルートの `AGENTS.md` にあり、ここには繰り返さない。パスはリポジトリのルートからの相対で書いてある。

- 全 7 種別（`gate`・`controller`・`scheduler`・`live`・`node`・`user`・`unit`）の正準 SPIFFE ID の解析・整形、`Principal` および所有権 `ActorID`（6 予約接頭辞 `spiffe://`・`controller:`・`node:`・`user:`・`system:`・`ext:` による単射 `DefaultActorID`・`ValidateActorBinding`・`UserActorID`・`IsReservedActorPrefix`；`unit` は正準 SPIFFE URI、`gate`/`live` は空で `ErrNoActorID`、`scheduler` は `controller:unit-placement`）への写像、`CheckTenant`、ならびに予約 `Nayutar::` 主体型を判定する `IsReservedPrincipalType` を提供する（ADR 0093・0111・0131）。
- 意味論と決定的な検査順序（エラー優先順位）は `core/identity` と独立した Lean 4 モデル `spec/Nayutar/Identity.lean` が対で定める。どちらかを変えるときはもう片方も変え、DRT（`nayutar-drt identity`、`core/drt/identity_drt_test.go`）で一致を確かめる。
- 既定のトラストドメインや環境からの推測は持たない。すべての解析・変換関数は非ゼロの妥当な `TrustDomain` を明示引数として受け取り、ゼロ値は `ErrInvalidTrustDomain`、不一致は `ErrForeignTrustDomain` で fail-closed 拒否する。予約コントローラ名（`unit-placement`・`live`）は `ErrInvalidController`、7 種別以外のパス形は `ErrUnknownKind` で拒否する。`IsReservedPrincipalType` の許可拡張は `core/wire`・`core/resource` の更新と原子的に適用する（ADR 0111 決定 1）。
- 依存は Go 標準ライブラリと `core/store/keyspace` のみ（`go-spiffe`・`LKAL`・`cedar-go` を入れない）。時計・乱数・ネットワーク・ディスク・ゴルーチン・`sync` を一切持たず、`core/boundaries_test.go` の検査を満たす。
