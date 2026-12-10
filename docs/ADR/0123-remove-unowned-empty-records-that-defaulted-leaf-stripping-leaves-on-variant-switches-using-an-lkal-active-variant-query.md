---
title: LKAL の活性バリアント照会 API を使い、弁別子切替で .defaulted 葉剥がし後に残留する非活性の未所有空レコードだけを除去する
status: proposed
date: 2026-12-08
depends-on: ["0001", "0013", "0027", "0029", "0030", "0094", "0095"]
---

# 0123: LKAL の活性バリアント照会 API を使い、弁別子切替で .defaulted 葉剥がし後に残留する非活性の未所有空レコードだけを除去する

## コンテキスト

[[0095]] 決定 3.4 は、LKAL 0.3 の `discriminator` / `variant` を持つ種別スキーマにおいて弁別子切替時に旧バリアントの既定値（`StateDefaulted`）が残留する問題に対し、(a) `spec` 配下のレコード値型（`.record`・`.map`）の `default` をコンパイル時拒否（`ErrRecordDefaultNotSupported`）したうえで、(b) 既存オブジェクトの補完付き全書き込み入口で `schema.Complete` の直前に未宣言・値不変の `.defaulted` `spec/**` 葉をバリアント非依存に剥がして再補完する方式を採用した。その際、決定 3.4(a) により「`Complete` がレコードやマップを生成することは一切ないため、葉の剥がしによって空レコードが残留することは起きない」という前提を置き、空レコードのボトムアップ除去を明示的に撤回した。

しかし、この前提は **「ユーザーまたは過去書き込みによって既に存在していた旧バリアント配下のコンテナレコードが、ユーザー葉の削除および `.defaulted` 葉の剥がし後に空レコード `{}` として残留する」** 経路を見落としていた。次のスキーマで欠陥が再現することを `core/resource.Objects` 上で実測確認した。

- スキーマ：`spec` に `discriminator = "mode"`（`.a` | `.b`）。`variant "a"` は `field "cfg" { type = .record }`（子に `field "user" { type = .int }` と `field "opt" { type = .int, default = 10 }`）を持ち、`variant "b"` は `field "other" { type = .int, default = 20 }` を持つ。
- 失敗する 3 経路（いずれも `envelope: malformed: spec/cfg: L503 unknown field: field "cfg" is not allowed when mode is .b` で拒否）：
  1. `Create` で `spec { mode = .a, cfg {} }` を作成（`Complete` が `spec/cfg/opt = 10` を `.defaulted` として実体化）した後、`Apply` で `spec { mode = .b }` へ切り替える経路。
  2. `Apply(CreateOnly: true)` で `spec { mode = .a, cfg { user = 1 } }` を作成（`spec/cfg/opt = 10` が `.defaulted`）した後、`Update`（GET-modify-PUT）で `user` を除き `spec { mode = .b, cfg { opt = 10 } }` を送る経路。
  3. 同一初期オブジェクトに対し、`Patch` で `[test meta/revision, del spec/cfg/user, set spec/mode = .b]` を送る経路（[[0029]] 決定 2 により `.del` は空親レコードを保持し、さらに `opt = 10` の剥がし後も `spec/cfg = {}` が残る）。

加えて、同様の残留は `cfg` 内に `default` 葉が 1 つもない場合（`Create { mode = .a, cfg {} }` 後の `Apply { mode = .b }`、または `Patch [del spec/cfg/user, set spec/mode = .b]`）や、`ApplyExact` で `cfg` 配下に自己所有葉が無い状態からの切替でも発生する（実測確認済み）。

背景にある不変条件と制約は次の 4 点である。

1. **葉パス所有権（[[0013]]・[[0030]] 決定 1）**：所有状態 $\sigma$ は非 `Record` 葉のみを追跡する。`ownership.ProjectDeclaration` は `Apply` / `Prune` / `ApplyExact` の宣言内入れ子空レコードを `K102` で拒否する一方、`Create` / `Update` / `Patch` および保存済み文書射影（`ProjectEntranceSpec`）では入れ子空レコードを葉として扱わず黙って飛ばすため、空レコードには所有者が存在しない。
2. **`Complete` の親レコード非生成（`LKAL/schema/complete.go`）**：`(*schema.Schema).Complete` は欠落した親レコードを暗黙生成しない。したがって、剥がしで空になったレコードを弁別子を見ずに無条件除去すると、現行バリアントで有効な空レコード（例：`cfg { opt = 10 }` のみを保持する文書への無関係な `Patch`）まで消失し、[[0095]] 決定 3.4(d) の不変性 **P1** が破れる（実測確認済み）。
3. **LKAL 公開 API の状況（現行固定 `v0.3.0` と `v0.4.0`）**：Nayutar が現行固定している `github.com/Kaikei-e/LKAL v0.3.0` の `schema` 公開 API は `ID`・`Version`・`Compile`・`CompileFile`・`Default`・`Complete`・`Validate`・`ValidateValue` の 8 種のみで、内部の `resolveVariantChain` / `lookupEffectiveField` を使って非活性フィールドを照会する公開 API を持たなかった。これに対し LKAL ADR 0016（`accepted`）で `(*Schema).InactiveVariantFields` が追加され、**`github.com/Kaikei-e/LKAL v0.4.0`（タグ `619f8b1`）** としてリリース済みである。
4. **LKAL 原則（[[0001]] 前提 2 および `AGENTS.md`）**：LKAL の変更が要ると判断した場合、Nayutar 側で弁別子解決を再実装する回避策を作らず、LKAL 側の変更として提案する。

## 決定

> **注記（設計段階）**：本 ADR は設計（`proposed`）であり、Nayutar 側の Go 実装・依存引き上げ・試験は未実装である。前提となる LKAL 公開 API `(*Schema).InactiveVariantFields`（LKAL ADR 0016、`accepted`）は **`github.com/Kaikei-e/LKAL v0.4.0`（タグ `619f8b1`）** としてリリース済みであり、本 ADR は `v0.4.0` を直接固定する。

### 1. 既存 ADR との条項単位の関係（`depends-on` のみ、`supersedes` なし）

`docdag.yaml` は `depends-on` に `leaf_of: supersedes` を課しているため、[[0095]] 決定 7 と同じく既存の `accepted` ADR 本文を書き換えず、`supersedes` を付けない `depends-on` による条項単位の改定・拡張とする。

| 対象 ADR | 該当条項 | 種別 | 改定・拡張内容 |
| --- | --- | --- | --- |
| [[0095]] | 決定 3.4(b) 末尾の「旧案の『非選択バリアントに属する空レコードのボトムアップ除去条件』は撤回する」一文 | **置換** | 本 ADR 決定 3 の「LKAL 活性バリアント照会 API に基づく、非活性かつ葉を持たない既存空レコードのボトムアップ除去」へ置き換える。決定 3.4(a)（レコード値型 `default` 禁止）および `.defaulted` 葉剥がし自体は維持する。 |
| [[0095]] | 決定 3.4(c)（適用対象入口と後段への受け渡し文書） | **置換（一部維持）** | `stripDefaultedForRecomplete` の直後に `ks.pruneInactiveEmptyRecords` を挿入し、後段の `ks.completeCandidate`・`ownership.CheckUpdate` / `ownership.CheckPatch`・`ownership.MarkCompletedDefaults`（`rawDoc`）へ渡す文書を剥がし直後の `stripped` ではなく**非活性空レコード除去後の `pruned`** へ改定する。 |
| [[0095]] | 決定 3.4(d) の性質 P1〜P3 | **置換・拡張** | P1（不変性）・P3（非破壊性）を維持し、**P2（弁別子切替の完全性）**の「選択済みバリアントのすべての既定値が存在する」主張を**「書き込み後に親レコードが存在する既定値に限る」**へ限定改定する（非活性空コンテナ除去後の往復切替で親レコードは自動再生成されないため）。あわせて決定 3.3 の `CompileKindSchema` コンパイル時規則（`ErrSharedVariantContainerNotSupported`）と組み合わせて第 4 の性質 **P4（非活性未所有空レコード非残留）**：**「妥当なすべての `KindSchema` において、補完を伴う既存オブジェクトへの書き込み後に、解決済み弁別子の下で活性バリアントが許可しない未所有の空レコード（または葉を一切含まない空レコード部分木）が 1 つも残留しない（ただし当該書き込みが新規作成または明示 `.set` で導入した不正な空レコードを除く）」** を無条件に成立させる。 |
| [[0095]] | 決定 1（`github.com/Kaikei-e/LKAL` 版固定） | **置換（実現時）** | LKAL ADR 0016 の API を収録した **`github.com/Kaikei-e/LKAL v0.4.0`（タグ `619f8b1`）** へ `go.mod`・`.github/workflows/ci.yml`・`core/ci_test.go` の固定版を引き上げる。 |
| [[0030]] | 決定 4（`schema.Complete` 結合と `Prune` の空レコード除去）および決定 5（`Objects` 全書き込み経路） | **拡張** | 決定 1 の葉パス所有権定義域・`K102` および決定 4 の `Prune` ボトムアップ除去は維持し、弁別子切替を起こしうる既存オブジェクト更新経路（`Update`・`Patch`・`Apply`；`applyExisting` 共有のため `Prune` も同経路を通過するが `Prune` 自体は弁別子を設定しない）に決定 3 の非活性空レコード除去段階を加える。 |
| [[0094]] | 決定 1（`Objects.ApplyExact` の `applyExisting` 共有経路） | **拡張** | `ApplyExact` も `applyExisting` 経由で決定 3 の非活性空レコード除去を共有する（`cfg` 配下に自己所有葉が無いケース 1 でも切替可能にする）。 |
| [[0029]] | 決定 2（純粋 `patch.Apply` の `.del` 空親保持）および決定 4（`Objects.Patch` の補完経路） | **拡張** | 純粋核 `core/resource/patch`（Lean モデル・DRT 含む）の `.del` 空親保持規則は一切変えず、`Objects.Patch` のストア結合経路の `stripDefaultedForRecomplete` 直後に決定 3 を挿入する。 |

### 2. LKAL 側の読み取り専用スキーマ照会 API `(*Schema).InactiveVariantFields`（LKAL ADR 0016・`v0.4.0`）

LKAL リポジトリの **LKAL ADR 0016**（`../LKAL/docs/ADR/0016-expose-a-read-only-query-for-fields-that-the-resolved-variant-chain-does-not-permit.md`、`accepted`）が **`github.com/Kaikei-e/LKAL v0.4.0`（タグ `619f8b1`）** の `schema` パッケージに収録した純粋な読み取り専用照会メソッドを利用する。

1. **シグネチャと返却形式（LKAL ADR 0016 決定 1・3）**：

   ```go
   func (s *Schema) InactiveVariantFields(v lkal.Value) ([]string, error)
   ```

   - 入力は `lkal.Value`（`(*Schema).Complete`・`(*Schema).ValidateValue` と対称）。
   - 戻り値の各要素は **LKAL ADR 0006 の正準 `/` パス文字列** とし、Go 標準の文字列昇順（UTF-8 バイト列の辞書順、`slices.Sort`）で整列する。該当フィールドが無い場合は `(nil, nil)` を返す（`Validate` のような 20 件の上限は設けない）。
   - 構造的に妥当なレコード／マップのキー（`$` で始まらない任意の UTF-8 文字列）は、`[A-Za-z0-9_.-]+` のみからなる非空文字列なら裸で、それ以外は LKAL 文字列リテラルで引用符付きに整形され、無損失に往復する。
   - **パス文字列の消費（自前パース禁止）**：Nayutar 側は返却された正準 `/` パス文字列を自前で分割・アンエスケープせず、必ず **LKAL の公開パス API** を通して消費する：
     - 値の取得・設定・削除：`(*lkal.File).Get(path string) (lkal.Value, error)`（`../LKAL/path.go:11`）、`(*lkal.File).Set(path string, v lkal.Value) error`（`../LKAL/path.go:49`）、`(*lkal.File).Delete(path string) error`（`../LKAL/path.go:126`）。
     - `ownership.Path`（生セグメント列）への変換が必要な箇所（例：決定 3.1(d) の `exclude` 重複判定および先頭 `"spec"` 確認）：`lkal.ParseValue([]byte("&" + path))`（`../LKAL/path.go:267`）により `lkal.Ref`（`[]string`）として復号する。

2. **各型・構文での厳密な意味論（LKAL ADR 0016 決定 2）**：
   - **`use = &def/...`**：`spec.deref()` で解決してから判定する（`ValidateValue`・`Complete` と同一）。
   - **`.record`（`val` が `lkal.Record` のとき）**：解決済みバリアント連鎖 `chain` と未解決 `variantSet`（`unresolvedVS`）を `resolveVariantChain` で求め、存在するフィールド `f.Key` が次の 3 条件をすべて満たすときにその正準 `/` パスを報告する：
     1. レコード本体および `chain` で選択された各バリアントの有効フィールド集合（`lookupEffectiveField`）に含まれない（LKAL 単体の仕様では、兄弟バリアント間の同名フィールドは選択側で有効なため報告されず、同名異型は後段の `ValidateValue` が `L501` で fail-closed 拒否する。Nayutar 側では決定 3.3 により `.record` / `.map` / `.any` を含む同名共有を `CompileKindSchema` で事前拒否する）。
     2. `unresolvedVS != nil` のとき、`unresolvedVS.allFieldNames` に含まれない（弁別子が欠落・非 `.enum`・許可外 `.enum` で未解決なら fail-closed で報告しない）。
     3. `chain` 内のいずれかの `variantSet` の全バリアントフィールド集合（`allFieldNames`）に含まれる（`open = true` のレコードでも報告する）。
   - **報告したフィールドの内部へは降下しない**：報告したフィールドの値がレコードであっても子へは降下しない（結果のパスはすべて相異なり、互いに接頭辞関係を持たない）。
   - **未知フィールドと `reserved` フィールド**：どのバリアントも宣言しない未知フィールド（綴り誤り等）および `reserved` フィールドは報告しない。
   - **入れ子 `variant`**：外側・内側ともに有効なら双方の非選択バリアント専用フィールドを報告し、外側有効・内側未解決なら内側 `unresolvedVS.allFieldNames` を除いた外側非選択バリアント専用フィールドのみを報告する。
   - **`.map`・`.list`・`.any`・スカラー共用体・型不一致**：`.map` は `key` 制約の成否にかかわらず全エントリへ降下する。`.list` は LKAL のスカラー限定不変条件によりレコードを含めないため葉として扱い（非選択バリアントに属する `.list` フィールド自体は報告）、非スカラー要素を含む非妥当な値は構造検査で `L403` を返す。`.any`・スカラー共用体・型不一致ノード以下へは降下しない。

3. **エラー挙動・非改変性・適用版（LKAL ADR 0016 決定 4・5・6）**：
   - `s == nil || s.root == nil` → `*lkal.ErrorList`（`L601`、`use a non-nil schema`）。
   - `lkal.ValueHint(v) != ""`（`nil`・不正 UTF-8・`$` 開始キー・重複キー・入れ子 1000 段超過・リスト内非スカラー／混在型等）または `v` が `lkal.Record` でない → `*lkal.ErrorList`（`L403`）。いずれも `(*Schema).Complete(v)` と完全一致する。
   - 通常の検証誤り（`L501`〜`L512`）ではエラーを返さず、入力 `v` を変更せず既定値も割り当てない。`"0.2"` および `"0.3"` の全コンパイル済み `*Schema` に適用する（`"0.2"` では妥当なレコードに対し常に `(nil, nil)`）。
   - `@lkal "0.1"`・`lkal-schema = "0.2"` / `"0.3"`・既存の公開 API 8 種および CLI の振る舞いは変更しない。

4. **Nayutar が固定する LKAL 版（LKAL ADR 0016 決定 7）**：
   - 公開タグ済みの **`github.com/Kaikei-e/LKAL v0.4.0`（タグ `619f8b1`）** を固定対象版とし、`go.mod`・`.github/workflows/ci.yml`・`core/ci_test.go` を **`v0.4.0`** へ固定する（pseudo-version・ローカル `replace` 禁止、[[0095]] 決定 1 踏襲）。

### 3. Nayutar 側の非活性空レコード除去規則・対象入口・処理順

1. **純粋ヘルパ `(*KindSchema).pruneInactiveEmptyRecords(candidate, old lkal.Record, exclude []ownership.Path) (lkal.Record, error)`**：
   - `stripDefaultedForRecomplete` とは独立したステップとして定義し、`hasSpecDefaulted(ownState)` の早期リターンに依存させない（`default` を持たない空コンテナ `cfg {}` の切替や、`.defaulted` 葉が無い状態での `Patch [del spec/cfg/user, set spec/mode = .b]` でも機能させるため）。
   - `candidate` または `old` に `spec` レコードが存在しなければ無変更で返す。
   - `wrapper := { spec: candSpec }` を `k.specSchema.InactiveVariantFields(wrapper)` へ渡し、構造エラー（`L403`）なら `toMalformedEnvelopeErr` で返す。返却 `[]string` が空なら無変更で返す。
   - `candSpec` および `oldSpec` をそれぞれ `lkal.FromJSON([]byte(emptyLKALJSON))`＋`(*lkal.File).Set("spec", ...)`（`core/resource/codec.go:30-41` と同一手順）で `*lkal.File` へ載せ、返却された各正準 `/` パス文字列 `p` を LKAL のパス API のみで処理する（自前で `/` 分割・引用符解釈を行わない）：
     - `lkal.ParseValue([]byte("&" + p))` から `lkal.Ref`（生セグメント列 `segs`）を得て `len(segs) >= 2 && segs[0] == "spec"` を確認する（トップレベル `spec = {}` は決して除去しない）。
     - `candFile.Get(p)` および `oldFile.Get(p)` で対象ノードを取得し、**次の 4 条件をすべて満たす場合のみ** `candFile.Delete(p)` で除去する（報告パスは互いに接頭辞関係を持たないため順序に依らず一意である）：
       - **(a) LKAL 非活性報告**：`p` が `InactiveVariantFields` に含まれること。
       - **(b) 葉を持たない空レコード部分木（所有権状態の保存）**：剥がし後 `candidate` における `p` の値（`candFile.Get(p)`）が `lkal.Record` であり、その部分木配下に非 `Record` 葉が **1 つも存在しない**こと（直接空 `{}`、または配下がすべて空レコードの入れ子 `{ inner = {} }`）。
         - 剥がし後の `candidate` には、当該書き込み後に生存するすべての `StateOwned` 葉・`StateUnowned` 葉・値変更済みまたは宣言済みの葉が非 `Record` 葉として必ず残っている。したがって非活性パス `p` が非 `Record` 葉を 1 つでも保持していれば（あるいは `p` 自身がスカラー・リスト葉であれば）、`p` は除去されず `ks.validateSpec` で fail-closed に `L503` となる（**P3** 保持）。
         - なお `Update` / `Patch` では `CheckUpdate` / `CheckPatch` が後段で走るため、呼び出し側が削除した葉（例：パス 2・3 の `spec/cfg/user`）は `oldOwn` にまだ残っている。このため `oldOwn` ではなく剥がし後 `candidate` の葉不在で判定し、もし呼び出し側が他 Actor 所有葉を無断削除していた場合は後段の `CheckUpdate` / `CheckPatch` が `ProjectEntranceSpec(old)` と `ProjectEntranceSpec(pruned)` の差分から `K201` で確実に拒否する（`ProjectEntranceSpec` は空入れ子レコードを無視するため `ProjectEntranceSpec(pruned) == ProjectEntranceSpec(stripped)` が常に成り立つ）。
       - **(c) 空レコード部分木内の全レコード節点が `old` にレコードとして存在していたこと**：`p` 自身だけでなく、**`candidate` 側の `p` を根とする空レコード部分木に含まれるすべてのレコード節点（入れ子の子・孫レコードを含む）が、`old` 側の同一相対パスにも `lkal.Record` として存在していたこと**を再帰的に要求する。
         - 根 `p` の存在確認だけでは、例えば `old` が `spec { mode = .a, cfg { opt = 10 } }` であるときに呼び出し側が `Update { mode = .b, cfg { typo {} } }` を送った場合、`spec/cfg` 自体は `old` に存在するため新規の不正な空レコード `spec/cfg/typo = {}` ごと黙って除去されてしまう。部分木内の全レコード節点の `old` 存在を必須とすることで、既存 `mode = .b` への新規 `Update { mode = .b, cfg {} }` だけでなく、切替時に既存非活性コンテナ配下へ新規導入された不正空レコード `cfg { typo {} }` も確実に `L503` で fail-closed 拒否する。
       - **(d) 明示 `.set` 非除外（パスごとの最終実効操作で評価）**：`Patch` において `ownership.Path(segs)` が `exclude`（`canonicalOps` を `order` 昇順に畳み込んで求めた**パスごとの最終実効 `.set` パス集合**）のいずれとも重ならない（`!path.Overlaps(ex)`）こと。現行の `patchSetPaths`（`core/resource/defaulted.go:145-158`）のように後続の `.del` を無視してすべての `.set` を単純収集するのではなく、あるパス（またはその先祖）に後続の `.del` が適用されて先の `.set` が取り消された場合はそのパスを `exclude` から外す（例：`[set spec/cfg/user = 1, del spec/cfg/user, set spec/mode = .b]` で `spec/cfg` の除去を阻害しない一方、`[set spec/cfg = {}, set spec/mode = .b]` のように最終的に `.set` が残る明示的な不正レコード設定は `exclude` に残して `L503` で fail-closed 拒否する）。
   - **削除 0 件の高速経路（zero-deletion fast path）**：`InactiveVariantFields` が非空（例：非活性バリアント配下に所有葉が残留している場合）であっても、上記 4 条件 (a)〜(d) をすべて満たすパスが **0 件** なら、`candFile.Data()` から再構築せず `candidate` を無変更でそのまま返す。
   - 1 件以上の除去対象を削除した場合のみ、`candFile.Data()` から更新済み `spec` を取り出して返す。非活性パス `p` の親レコード自体は、`p` の除去により空になってもその親自身が非活性として報告されていない限り除去しない（活性な親コンテナを保護し、**P1** を守る）。

2. **対象入口と処理順**：
   - **対象とする入口（補完を伴う既存オブジェクト書き込み入口）**：弁別子切替を起こしうる **`Objects.Apply`・`Objects.ApplyExact`**（`applyExisting` を共有）、**`Objects.Update`**、**`Objects.Patch`** の 4 入口。なお **`Objects.Prune`** も実装上 `applyExisting` を共有するが、`Prune` は自己 `.created` 葉の削除専用であり弁別子を設定・変更することはないため、バリアント切替による除去は発生しない（既存の `deleteLeafPruneInDoc` が空レコードのボトムアップ除去を担う）。
   - **対象外の 6 入口（`applyExisting` 共有の 3 入口＋`Update`/`Patch` 2 入口＋対象外 6＝`Objects` 全 11 書き込み入口、`core/resource/objects.go:574-1720`）**：`Objects.Create`（および `applyCreate`；新規作成であり既存状態を持たないため不正な空レコードは常に `L503` 拒否）、`Objects.UpdateStatus`・`Objects.PatchStatus`（`spec` 補完を行わない）、`Objects.Delete`（オブジェクト削除であり `spec` 補完を行わない）、`Objects.Adopt`・`Objects.Release`（`/own/` の所有権メタデータ遷移のみであり `spec` 本文を変更・補完しない）。
   - **各入口での厳密な処理順**（[[0095]] 決定 3.4(c) を改定し、後段へ渡す文書を `stripped` ではなく `pruned` とする）：
     - `Objects.Update`（`core/resource/objects.go:788-808`）：
       `stripDefaultedForRecomplete(canonical, old, oldOwn, nil)` → **`ks.pruneInactiveEmptyRecords(stripped, old, nil)`** → `ks.completeCandidate(pruned)` → `restoreSpecFieldOrder(completed, canonical)` → `envelope.Update` → `ks.validateSpec` → `ks.validateSpecSemantics` → `ownership.CheckUpdate(actor, sc, old, oldOwn, pruned)` → `ownership.MarkCompletedDefaults(checkedOwn, pruned, next)`。
     - `Objects.Patch`（`core/resource/objects.go:958-978`）：
       `exclude := patchEffectiveSetPaths(canonicalOps)`（パスごとの最終実効 `.set` のみ；後続 `.del` で取り消された `.set` を除く） → `stripDefaultedForRecomplete(canonical, old, oldOwn, exclude)` → **`ks.pruneInactiveEmptyRecords(stripped, old, exclude)`** → `ks.completeCandidate(pruned)` → `restoreSpecFieldOrder(completed, canonical)` → `envelope.Update` → `ks.validateSpec` → `ks.validateSpecSemantics` → `ownership.CheckPatch(actor, sc, old, oldOwn, pruned)` → `ownership.MarkCompletedDefaults(checkedOwn, pruned, next)`。
     - `Objects.Apply` / `Objects.ApplyExact`（および `applyExisting` 共有の `Objects.Prune`；`core/resource/objects.go:1472-1488`）：
       `PlanApply` / `PlanApplyExact`（`PlanPrune`） → `stripDefaultedForRecomplete(planRes.NextDoc, old, planRes.NextState, nil)` → **`ks.pruneInactiveEmptyRecords(stripped, old, nil)`** → `ks.completeCandidate(pruned)` → `restoreSpecFieldOrder(completed, planRes.NextDoc)` → `envelope.Update` → `ks.validateSpec` → `ks.validateSpecSemantics` → `ownership.MarkCompletedDefaults(planRes.NextState, pruned, next)`。
   - **順序の根拠**：`pruneInactiveEmptyRecords` を `completeCandidate` の直前に置くことで、(1) `stripDefaultedForRecomplete` が剥がした後の空コンテナを確定状態で捉え、(2) 除去対象外の活性コンテナには直後の `completeCandidate` が既定値を正しく再補完でき、(3) `validateSpec` と `MarkCompletedDefaults` には整合した `pruned` / `next` が渡る。

3. **`CompileKindSchema` における兄弟バリアント間コンテナ同名共有の禁止（`ErrSharedVariantContainerNotSupported`）**：
   - `CompileKindSchema` / `CompileKindSchemaFile`（`core/resource/schema.go:94-222`）の `spec` 部分スキーマ検査に、`ErrVariantRefNotSupported`・`ErrRecordDefaultNotSupported`（`core/resource/schema.go:19-20`）と同型の必須コンパイル時規則を追加する（`core/resource/schema.go` へ新規センチネルエラー `ErrSharedVariantContainerNotSupported` として追加予定）：
   - **同一レコード上の兄弟 `variant` ブロック（入れ子 `variant` 配下の宣言を含み、`use = &def/...` を解決した型）が同一フィールド名を宣言し、かつそれらの宣言のうち少なくとも 1 つが `lkal.Record` を受理しうる `.record`・`.map`・`.any` 型であるスキーマ（`checkNoRecordDefaults`［`core/resource/schema.go:434`］と同一の `typeAllows(resolved, "record" | "map" | "any")` 判定）を `ErrSharedVariantContainerNotSupported` で拒否する**（補集合すなわち双方ともスカラー［`types` 共用体含む］または `.list` である同名共有のみ引き続き許容する）。
   - **動機（`InactiveVariantFields` 単体では防げない 3 種の反例）**：
     - **反例 1A（同名同型 `.record` 配下の入れ子サブレコード → `L503`）**：`spec` に `discriminator = "mode"`（`.a | .b`）を置き、`variant "a"` が `field "cfg" { type = .record, field "subA" { type = .record, field "opt" { type = .int, default = 10 } } }`、`variant "b"` が `field "cfg" { type = .record, field "optB" { type = .int, default = 20 } }` を宣言するとき、`Create { mode = .a, cfg { subA {} } }` 後に `Apply` / `ApplyExact` / `Update` / `Patch` で `mode = .b` へ切り替えると、`opt = 10` 剥がし後に `spec/cfg/subA = {}` が残る。`spec` 段では `"cfg"` が `variant "b"` の `lookupEffectiveField` に含まれるため報告されず、`variant "b"` の `cfg`（`variants == nil`・`chain = nil`）へ降下するため `subA` も条件 3（`allFieldNames`）を満たさず `InactiveVariantFields` が `(nil, nil)` を返し、`ks.validateSpec` が `spec/cfg/subA` で **`L503 unknown field`** を返す（`ApplyExact` でも失敗し **P4** を直接破る）。
     - **反例 1B（共有任意 `.record` / `.map` の `required` / `at-least-one` / `min-entries` または暗黙補完 → `L502` / `L504`）**：`variant "a"` が任意 `field "cfg" { type = .record, field "optA" { type = .int, default = 10 } }`、`variant "b"` が任意 `field "cfg" { type = .record, field "reqB" { type = .int, required = true } }`（または `at-least-one` 付き `.record`／`min-entries = 1` 付き任意 `.map`）を持つとき、`Create { mode = .a, cfg {} }` → `Apply` / `ApplyExact { mode = .b }` 後に `spec/cfg = {}` が残留し、`"cfg"` が `variant "b"` で有効なため報告されず **`L502`**（または **`L504`**）で失敗する（また `variant "b"` の `cfg` に `optB { default = 20 }` がある場合は、`mode = .b` で未宣言の `cfg { optB = 20 }` が `Complete` により暗黙実体化される）。単一文書のみを取る `InactiveVariantFields(stripped)` では、`stripped = { mode = .b, cfg {} }` を `old = { mode = .b, x = 1, cfg { optB = 20 } }` への無関係な `Patch [set spec/x = 2]` と区別できず、**P1** を壊さずに除去することは構造的に不可能である。
     - **反例 1C（同名異型 `.record` vs `.int` → `L501`）**：`variant "a"` が `cfg: .record`、`variant "b"` が `cfg: .int` を宣言すると、切替後に残留した `spec/cfg = {}` は `"cfg"` が `variant "b"` で有効なため報告されず **`L501`** で拒否され、無条件の **P4** と矛盾する。
   - **既存・提案中スキーマへの影響と P4 の無条件成立**：リポジトリ内の全 `*.schema.lkal`（全 28 ファイル）に対し `git grep -n variant -- '*.schema.lkal'` を実行して検査した結果、既存種別スキーマ 5 種（`core/work/unit.schema.lkal`・`core/work/workload.schema.lkal`・`core/netpol/kind.schema.lkal`・`core/work/secret.schema.lkal`・`core/work/configmap.schema.lkal`）およびその他の全 `*.schema.lkal` において、`ErrSharedVariantContainerNotSupported` の**違反は 0 件**である。また `[inferred]` 提案中スキーマでも `attr-constraint`・`picker-config`・`workload-dependency` の兄弟バリアント共有欄はいずれもスカラー／リストのみであり、[[0119]] のプローブは `exec`・`httpGet`・`tcpSocket`・`grpc` の相異なるフィールド名を用いる。本規則により反例 1A・1B・1C がコンパイル時に到達不能となり、**P4 はすべての妥当な `KindSchema` で無条件に成り立つ**。

### 4. 検証オラクルと検証コマンド

本 ADR の実現は次のオラクルをすべて通過することを完了条件とする。

1. **実 `Objects` 上の 3 回帰試験＋境界試験（インメモリおよび `-tags etcd` 3 メンバークラスタ双方）**：
   - 回帰 (1)：`Create { mode = .a, cfg {} }` → `Apply { mode = .b }`（および `ApplyExact { mode = .b }`）が成功し、`spec/cfg` が消え `spec/other = 20`（`.defaulted`）となること。
   - 回帰 (2)：`Apply(CreateOnly: true)`（`{ mode = .a, cfg { user = 1 } }`）→ `Update`（GET-modify-PUT `{ mode = .b, cfg { opt = 10 } }`）が成功すること。
   - 回帰 (3)：同一初期オブジェクト → `Patch [test meta/revision, del spec/cfg/user, set spec/mode = .b]` が成功すること。
   - 境界試験：(i) 2 段入れ子非活性コンテナ（`outer { inner { opt = 10 } }`）、(ii) `.map` 値レコード内の弁別子切替（`patch.ValidSeg`（`core/resource/patch/patch.go:183-185`）は `patch.Op.Path` 中の `'/'` を禁止しているため、`'/'` を含むマップキーでの切替は `Create`・`Update`・`Apply`・`ApplyExact` および無関係パスを対象とする `Patch` で検証し、空白および `"` を含むマップキーは直接 `Patch` を含む全 4 切替入口で検証する）、(iii) `default` 葉を持たない空コンテナの切替、(iv) 既存 `mode = .b` への新規 `Update { mode = .b, cfg {} }` および `Patch [set spec/cfg = {}]` の `L503` 拒否、(v) 既存 `mode = .a, cfg { opt = 10 }` に対する `Update { mode = .b, cfg { typo {} } }`（既存非活性コンテナ配下への新規不正空レコード導入）の `L503` 拒否、(vi) 他 Actor 所有葉の無断削除を伴う `Update`/`Patch` の `K201` 拒否、(vii) 未知フィールド名の空レコード `spec/tyop = {}` の `L503` 拒否、(viii) `CompileKindSchema` による兄弟バリアント間コンテナ同名共有（反例 1A `同名同型 .record`・1B 共有任意 `.record`/`.map`・1C `同名異型 .record`/`.any` vs `.int`）の `ErrSharedVariantContainerNotSupported` コンパイル時拒否、ならびにスカラー／リスト同士の同名共有受理（同名異型スカラー／リストは実行時 `L501` 拒否）、(ix) `Create` への `{ mode = .b, cfg {} }` の `L503` 拒否、(x) `Patch` で先の `.set` が後続の `.del` により取り消されたケース（`[set spec/cfg/user = 1, del spec/cfg/user, set spec/mode = .b]`）で `spec/cfg` が除外されず正常に除去されること。
2. **プロパティベース試験（P1〜P4）**：
   - `core/resource/objects_defaulted_test.go` の `genVariantSchema` / `runDefaultedPropertySuite` を拡張し、決定 3.3（`ErrSharedVariantContainerNotSupported`）を満たす妥当な `KindSchema` 群（兄弟バリアント間で少なくとも一方が `.record` / `.map` / `.any` であるフィールド名を共有しない、入れ子・`.map` 値内を含むスカラー既定値葉＋任意ユーザー葉付きサブレコード）と `Create`・`Apply`・`Prune`・`ApplyExact`・`Update`・`Patch` 操作列に対し、**P1・改定済み P2・P3・P4** の全 4 性質が成立することを検証する（あわせて共有コンテナ名スキーマが `ErrSharedVariantContainerNotSupported` で拒否される負例試験を置く）。
   - **P2 オラクルの限定条件**：`{ mode = .a, x = 1, cfg { opt = 10 } }` へ `Apply { mode = .b }` を適用すると `{ mode = .b, x = 1, other = 20 }`（`cfg` 除去済み）となり、続いて `Apply { mode = .a }` で戻すと `{ mode = .a, x = 1 }` となって `cfg` 自体は復活しない（`Complete` は欠落親レコードを生成しないため）。ゆえに P2 オラクルは「選択済みバリアントの既定値のうち、**書き込み後にその親レコードが存在するすべての既定値**が存在し `.defaulted` として記録されていること」を検証する。
3. **変異対照試験（Mutation Controls）**：
   - `(*KindSchema).pruneInactiveEmptyRecords` はメソッドであるため、`stripDefaultedFn`（`core/resource/defaulted.go:11`）と並列にパッケージ変数フック（例：`var pruneInactiveEmptyFn = (*KindSchema).pruneInactiveEmptyRecords`）を置いて 3 種の新規変異を差し込む。既存 [[0095]] 決定 3.4(d) の 3 変異対照を維持したうえで、各変異が対応する性質を必ず落とすことを確認する：
     1. **非活性判定の省略**（LKAL 照会を飛ばし、空になった全レコードを無条件除去）→ **P1 が破綻**。
     2. **非活性空レコード除去の省略**（`pruneInactiveEmptyRecords` を no-op 化）→ **P4（および 3 回帰試験）が `L503` で破綻**。
     3. **所有葉を含む非活性レコードの除去**（葉不在検査を飛ばして非活性レコードを中身ごと除去）→ **P3 が破綻**。
4. **LKAL 側試験（LKAL リポジトリ）**：
   - `(*Schema).InactiveVariantFields` の単体試験（単段／入れ子 `variant`・`.map`・`.list`・`.any`・`use`・`open = true`・`reserved`・未解決弁別子・同名異型・入力非改変・フィールド順不変性・`L601`/`L403`）、線形時間試験、およびファズ試験。
5. **検証コマンド（実現時）**：
   - Nayutar 側：`test -z "$(gofmt -l .)" && go vet ./...`、`go test ./...`、`go test -tags etcd ./core/resource/...`、`docdag validate && docdag lint --strict`。
   - LKAL 側：`go test ./...`、`go vet ./...`、`go test -run '^$' -fuzz=FuzzInactiveVariantFields -fuzztime=30s ./schema`。

## 根拠（調査結果・出典）

### 内部不変条件と実コード確認（`file:line`）

- **剥がし処理と空レコード残留の直接原因**：
  - `core/resource/defaulted.go:13-46`（`stripDefaultedForRecomplete`）：`:14-16` で `hasSpecDefaulted(ownState)` が偽なら即返却し、`:57-98`（`stripSpecRecord`）は `StateDefaulted` 葉のみを除外して親レコードが `len(out) == 0` になっても `lkal.Field{Key: fld.Key, Value: lkal.Record{}}` を残す。
  - `core/resource/objects.go:788-808`（`Update`）、`:958-978`（`Patch`）、`:1472-1488`（`applyExisting`、すなわち `Apply`・`Prune`・`ApplyExact`）：いずれも `stripDefaultedFn` → `ks.completeCandidate` → `restoreSpecFieldOrder` → `envelope.Update` → `ks.validateSpec` の順に実行し、`validateSpec` が残留空レコード `spec/cfg = {}` を `L503`（`toMalformedEnvelopeErr`, `core/resource/schema.go:336-351`）として拒否する。
  - `core/resource/defaulted.go:160-238`（`restoreSpecFieldOrder`）：`:203-207` は `completed` に存在するフィールドだけを並べ替えるため、`pruned` で除去したフィールドを復活させることはない。
- **葉パス所有権における空レコードと `Prune` の扱い**：
  - `core/resource/ownership/project.go:58-93, 134-166`（`ProjectEntranceSpec` / `ProjectDeclaration` / `projectRecordLeaves`）：`:148-154` のとおり、入れ子空レコードは `allowNestedEmpty == false`（`Apply`・`Prune`・`ApplyExact` の `applyCreate:1351`・`runPlan:756`）では `K102`（`CodeEmptyRecordNotSupported`）で拒否し、`allowNestedEmpty == true`（`Create`・`Update`・`Patch`・保存文書射影）では黙って飛ばす。空レコードは所有状態 $\sigma$ に一切載らない。
  - `core/resource/ownership/project.go:312-414`（`deleteLeafPruneInDoc` / `deletePruneSubRec` / `onlyDefaultedLeaves`）：`PlanPrune` と `PlanApplyExact` の `ActionDelete`（`core/resource/ownership/plan.go:877-881`）は、葉削除後に空または `.defaulted` 葉のみになった中間レコード（`spec/**` の深さ 2 以上、トップレベル `spec = {}` は保持）をボトムアップ除去する。しかし `spec/cfg` 配下に自己の `Origin = .created` 葉が無い場合（ケース 1）は `ActionDelete` 自体が生じず、この経路を通らない。
  - `core/resource/ownership/plan.go:1122-1290`（`CheckUpdate` / `CheckPatch` / `checkImperative`）：`:1141-1145` で `ProjectEntranceSpec` により葉集合のみを比較するため、`pruned` で空レコードを除去しても `nextLeaves` は不変であり、他 Actor 所有葉の無断削除に対する `K201` 検査（`:1252-1266`）と `.defaulted` 削除（`:1274-1276`）は完全に保たれる。`MarkCompletedDefaults`（`:690-717`）も `ProjectEntranceSpec` で葉のみを見る。
- **コンパイル時の `spec` 構造検査（[[0095]] 決定 3.4(a)）と既存スキーマ全件照合**：
  - `core/resource/schema.go:18-20, 94-222, 430-467`（`ErrRootConstraintNotSupported`・`ErrVariantRefNotSupported`・`ErrRecordDefaultNotSupported`・`CompileKindSchema`・`CompileKindSchemaFile`・`checkNoRecordDefaults`）および `core/resource/schema.go:969-994`（`buildSpecSubschema`）。
  - `git grep -n variant -- '*.schema.lkal'` による全 28 スキーマ照合：既存種別スキーマ 5 種（`core/work/unit.schema.lkal`・`core/work/workload.schema.lkal`・`core/netpol/kind.schema.lkal`・`core/work/secret.schema.lkal`・`core/work/configmap.schema.lkal`）およびその他全 `*.schema.lkal` において、`ErrSharedVariantContainerNotSupported` の違反は 0 件。
- **既存プロパティベース試験・変異対照試験**：
  - `core/resource/objects_defaulted_test.go:1073-1216`（`TestDefaultedStripRecompleteProperty` と既存 3 変異対照）。

### LKAL 仕様と実装の確認（`github.com/Kaikei-e/LKAL` `v0.4.0` タグ `619f8b1` リリース済み）

- **LKAL 原則**：`../LKAL/docs/PRINCIPLE.md:40`（原則 4：リストはスカラーのみ）、`:93-96`（原則 8：一方向隔離、暗黙既定値注入禁止、`Complete` は親レコードが既に存在するときのみ欠落任意欄を補完する）、`:100-105`（Out of Scope）。
- **LKAL ADR 0015**：`../LKAL/docs/ADR/0015-define-schema-language-0-3-with-quantity-bounds-exclusive-bounds-record-variants-field-group-constraints-and-key-references.md:87-115`（決定 4：`discriminator`/`variant` の規則、非選択バリアント欄は `open = true` でも `L503`、未解決弁別子では報告しない）、`:163-169`（決定 7：`Complete` の純粋性・冪等性と `Default` の仕様）。
- **LKAL ADR 0016（`accepted`・`v0.4.0` タグ `619f8b1` 収録済み）**：`../LKAL/docs/ADR/0016-expose-a-read-only-query-for-fields-that-the-resolved-variant-chain-does-not-permit.md`（決定 1〜7：`func (s *Schema) InactiveVariantFields(v lkal.Value) ([]string, error)`、ADR 0006 正準 `/` パス文字列の昇順返却、`L601`/`L403`、非破壊性、リリース `v0.4.0`）。実装ファイル：`../LKAL/schema/inactive.go`（全 74 行、`InactiveVariantFields` は `:12-33`）・`../LKAL/schema/validate.go:421-485`・`../LKAL/schema/inactive_variant_test.go`・`../LKAL/CHANGELOG.md:5-13`。
- **LKAL パス消費 API（`../LKAL/path.go`・`../LKAL/json.go`・`../LKAL/parser.go`）**：
  - `(*lkal.File).Get(path string) (Value, error)`（`../LKAL/path.go:11`）、`(*lkal.File).Set(path string, v Value) error`（`:49`）、`(*lkal.File).Delete(path string) error`（`:126`）、`lkal.ParseValue(src []byte) (Value, error)`（`:267`、`"&"+path` から `lkal.Ref` を復号）、`lkal.ValueHint(v Value) string`（`:41`）、`lkal.FromJSON`（`../LKAL/json.go:176`）、`(*lkal.File).Data`（`../LKAL/parser.go:36`）。
- **LKAL `schema` 現行公開 API と内部関数**：
  - 現行 `v0.3.0` 公開 API 8 種：`../LKAL/schema/schema.go:109-122`（`ID`, `Version`）、`:287-308`（`Compile`, `CompileFile`）、`../LKAL/schema/complete.go:44-90`（`Default`, `Complete`）、`../LKAL/schema/validate.go:16-58`（`Validate`, `ValidateValue`）。
  - `../LKAL/schema/complete.go:13`（`maxBlockDepth = 1000`）、`:63-66`（`Complete` は親レコードを暗黙生成しない）、`:111-153`（`completeNode` が `resolveVariantChain` と `lookupEffectiveField` を呼ぶ）。
  - `../LKAL/schema/schema.go:1603-1610`（`vs.allFieldNames` が入れ子 `variant` のフィールド名まで再帰集約する）。
  - `../LKAL/schema/validate.go:380-419`（`resolveVariantChain`, `lookupEffectiveField`）、`:421-477`（`validateRecord` の 5 分類）、`:676-694`（`validateMap`）。
  - `../LKAL/schema/errors.go:13, 72-74`（`maxErrors = 20` によるエラー打ち切り）、`:85-90`（`formatPath`）。

### 実測結果（2026-12-08）

1. **欠陥 3 経路の再現**：実 `Objects`（インメモリ）上で再現試験を実行し、経路 (1) `Apply`・経路 (2) `Update`・経路 (3) `Patch` のすべてが `envelope: malformed: spec/cfg: L503 unknown field: field "cfg" is not allowed when mode is .b` で失敗することを確認した。
2. **ケース (1) に対する `ApplyExact` と明示削除による切替**：`Create { mode = .a, cfg {} }` に対する `ApplyExact { mode = .b }` も同じく `L503` で失敗する一方、`Patch [del spec/cfg, set spec/mode = .b]` は成功することを確認した。また `Apply(CreateOnly: true)` で `cfg { user = 1 }` を所有させた場合は `ApplyExact { mode = .b }` が `deleteLeafPruneInDoc` 経由で成功することを確認した。
3. **代替案 (A) の P1 破綻反例**：剥がし後に空レコードを無条件除去する実装で、`Create { mode = .a, x = 1, cfg {} }`（補完後 `cfg { opt = 10 }`）へ無関係な `Patch [set spec/x = 2]` を適用したところ、`spec/cfg` が丸ごと消失し `spec { mode = .a, x = 2 }` になる（P1 違反）ことを確認した。

## 検討した代替案

- **代替案 (A)：剥がしによって空になったすべてのレコードをボトムアップ除去する**
  - **不採用の理由**：[[0095]] 決定 3.4(d) の **P1（不変性）** を破る。具体反例（実測済み）：`Create { mode = .a, x = 1, cfg {} }` により `spec/cfg/opt = 10`（`.defaulted`）が補完された文書に対し、弁別子を変えない無関係な書き込み `Patch [set spec/x = 2]` を実行すると、`stripDefaultedForRecomplete` が `spec/cfg/opt` を剥がして `spec/cfg = {}` となり、無条件除去が `spec/cfg` を消してしまう。`schema.Complete` は欠落した親レコードを暗黙生成しない（`LKAL/schema/complete.go:65`）ため、`spec/cfg` と `spec/cfg/opt = 10` が黙って消失する。もし現行バリアントで `cfg` が `required = true` なら以後の全書き込みが `L502` で破綻する。
- **代替案 (B)：検証→フォールバック（`Complete`＋`ValidateValue` を 2 回実行し、1 回目で該当パスに `L503` が出た空レコードだけを落として再実行する）**
  - **不採用の理由**：決定論性・誤り帰属・計算量に構造的欠陥がある。
    1. **20 件エラー上限による非完全性**：`ValidateValue` はエラーを 20 件で打ち切る（`LKAL/schema/errors.go:13, 72-74`）。他の制約違反や多数の空レコードが存在すると対象パスの `L503` が切り捨てられて除去が漏れ、反復ループ化すれば最悪 O(N²) になる。
    2. **誤り帰属の混同**：LKAL は予約欄（`reserved`）・非選択バリアント欄・閉じたレコードの未知欄（綴り誤り等）の 3 種を同一コード `L503` で返す（`LKAL/schema/validate.go:454-476`）。コードだけではユーザーの綴り誤り `spec/tyop = {}` と非選択バリアント空レコードを区別できず、英語の `Hint` 文字列パースに依存する設計は脆弱かつ LKAL の契約外である。
    3. **二重実行と診断の混濁**：本来は読み取り専用 O(|spec|) 照会 1 回で一意に決まる事実を、`ValidateValue` 失敗からの推測・再試行で補うのは LKAL 原則 3（Never Guess）に反する。
- **代替案 (C)：Nayutar 側で LKAL スキーマの `discriminator` / `variant` 解決を再実装する**
  - **不採用の理由**：ルート `AGENTS.md`（「LKAL」）の「LKAL への変更が要ると判断したら、Nayutar 側で回避策を作らず、LKAL 側の変更として提案する」および [[0001]] 前提 2 に反する。`use = &def/...`・入れ子 `variant`・`.map` 値・未解決弁別子・`open = true` を Nayutar 側で重複実装すると LKAL 本体の `resolveVariantChain` / `lookupEffectiveField` と二重管理になり、将来のスキーマ言語改定で意味論が乖離する。
- **代替案 (D)：空レコードの存在自体に所有権を持たせる（Kubernetes `managedFields` 型のコンテナ所有権追跡）**
  - **不採用の理由**：[[0013]]・[[0030]]（kisage 葉パス所有権モデル）の「所有状態 $\sigma$ の定義域は非 `Record` 葉のみ、入れ子空レコードは宣言で `K102` 拒否」（[[0030]] 決定 1）という根幹不変条件を壊す。`ownership.schema.lkal` の圧縮トライと部分木圧縮 `w`、Lean 4 モデル `spec/Nayutar/Ownership.lean`、保護定理群 `Statements/Ownership.lean`、および `nayutar-drt ownership` の全面改定を要するうえ、ケース (2)（GET-modify-PUT で `cfg = { opt = 10 }` を送る）やケース (3)（`Patch` で `del spec/cfg/user` のみ行い `cfg` を残す）では「所有された空コンテナを弁別子切替時にどう消すか」の問題が残るため根本解にならない。
- **代替案 (E)：`(*schema.Schema).Complete` に非活性フィールドを削除するオプションを追加する**
  - **不採用の理由**：`Complete` の責務は純粋・冪等な既定値実体化であり、LKAL は Nayutar の葉パス所有権状態（`StateOwned` / `StateUnowned` / `StateDefaulted`）を知らないため、非活性フィールドを削除してよいか（空レコードか所有葉入りか）を LKAL 側で判断できない。読み取り専用照会 API として分離する方が LKAL 原則 8 と責務境界に合致する。
- **代替案 (F)：兄弟バリアント間の `.record` / `.map` / `.any` 同名共有を許容したまま、P4 をバリアント専用フィールドのみに弱化する**
  - **不採用の理由**：反例 1A（`L503`、`ApplyExact` でも失敗）・反例 1B（`L502` / `L504` または未宣言既定値の暗黙実体化）・反例 1C（`L501`、`.any` を含む）の 3 種の弁別子切替破綻を妥当な `KindSchema` 上に残し、**P4** に複雑な例外条件を持ち込むことになる。一方で Nayutar の既存種別スキーマ（全 5 種確認済み）および `[inferred]` 提案中スキーマで兄弟バリアント間に `.record` / `.map` / `.any` 同名共有を持つものは 0 件であるため、`ErrVariantRefNotSupported`・`ErrRecordDefaultNotSupported` と同じく `CompileKindSchema` 段階で `ErrSharedVariantContainerNotSupported` として静的に拒否する方が契約を単純かつ無条件に保てる。
- **代替案 (G)：兄弟バリアント間での同一パスパターンに対する異なる `default` 値をコンパイル時拒否する（`ErrConflictingVariantDefaultNotSupported`）**
  - **不採用の理由**：旧来の構文的な葉差分ランク（弁別子ガードなしの既定値分類）の健全性前提として検討したが、[[0107]] が収束ランクを `PlanApplyExactDocument` に基づく自然数の意味論的ランク `k`（不動点またはブロック状態へ到達するまでの `ok` 計画適用回数として全域定義）へ再定義し、実計画の反復によって既定値補完とバリアント切替を直接評価する決定を採ったことで同一パスパターン上の既定値一意化が不要となったため取り下げた。

## 影響とトレードオフ

- **得るもの**：
  - すべての妥当な `KindSchema` において、バリアント配下のサブレコードを持つスキーマの経路 (1) `Apply` / `ApplyExact`・経路 (2) `Update`（GET-modify-PUT）・経路 (3) `Patch` のすべてで弁別子切替が **P1〜P4** を無条件に満たして一貫して動作する（反例 1A・1B・1C は `ErrSharedVariantContainerNotSupported` でコンパイル時に排除）。
  - Nayutar 側へ LKAL 弁別子解決の重複実装を持ち込まず、LKAL 側も汎用で副作用のない読み取り専用照会 API を 1 つ得るだけで済み、コア言語・スキーマ構文・Lean モデル・DRT（`patch` / `ownership` / `envelope`）を壊さない。
- **失うもの・制約**：
  - **バリアント往復切替時のユーザー作成空コンテナの消失**：ユーザーが作成した空コンテナ（例：`Create { mode = .a, x = 1, cfg {} }` により `cfg { opt = 10 }` となった状態）は、別バリアント（`mode = .b`）へ切り替えた時点で未所有の非活性空レコードとして除去される。その後ふたたび `mode = .a` へ戻しても `schema.Complete` は欠落した親レコードを再生成しないため、`cfg`（および配下の `opt = 10`）は復活せず `{ mode = .a, x = 1 }` となる（そのため P2 は書き込み後に親レコードが存在する既定値に限定される）。
  - 兄弟バリアント間で少なくとも一方が `.record`・`.map`・`.any` 型であるフィールド名を共有するスキーマは `CompileKindSchema` 時に `ErrSharedVariantContainerNotSupported` で拒否される（`git grep -n variant -- '*.schema.lkal'` で確認した既存種別スキーマ全 5 種および全 28 件の `*.schema.lkal` の違反は 0 件、`[inferred]` 提案中スキーマも 0 件；スカラー［`types` 共用体含む］／リスト同士の同名共有は引き続き許容され、同名異型スカラー／リストは実行時に `L501` で fail-closed 拒否される）。
  - 補完付き既存書き込み 1 回あたり `InactiveVariantFields` の線形走査 O(|spec|) が 1 回増える（`Complete`・`ValidateValue` と同じオーダーであり、通常の `spec` 規模では無視できる）。
- **LKAL 側前提の状況**：`github.com/Kaikei-e/LKAL v0.4.0`（タグ `619f8b1`、LKAL ADR 0016 `accepted`）は既にタグ済みであり、Nayutar 側の実装（`go.mod` 固定引き上げと決定 3・4 の Go 実装・試験）を直ちに開始できる。

## 関連ADR

- [[0001]]：LKAL を宣言基盤とし、不足は Nayutar の回避策でなく LKAL 側への変更として提案する前提（前提 2）。
- [[0013]]：葉パス所有権モデルの基本原則（非 `Record` 葉単位の所有権と fail-closed）。
- [[0027]]：`KindSchema` の `specSchema` による既定値補完・検証経路。
- [[0029]]：純粋 `Patch` 核の `.del` 空親レコード保持規則（決定 2）および `Objects.Patch` の補完経路（決定 4）。
- [[0030]]：葉パス所有権の定義域・`K102`（決定 1）、`schema.Complete` 結合と `Prune` のボトムアップ空レコード除去（決定 4）、`Objects` 全書き込み経路と `CheckUpdate`/`CheckPatch`（決定 5）。
- [[0094]]：`Objects.ApplyExact` の導入と `applyExisting` 経路の共有（決定 1）。
- [[0095]]：LKAL 0.3 採用と版固定（決定 1）、レコード値型 `default` 禁止・`.defaulted` 葉剥がし＋再補完・後段受け渡し文書・P1〜P3（決定 3.4）、および `depends-on` による条項単位改定方式（決定 7）。本 ADR は決定 3.4(b) の空レコード除去撤回文および決定 3.4(c) の後段受け渡し文書（`stripped` → `pruned`）を置換し、決定 3.4(d) の P2 を親レコード存続既定値へ限定したうえで P4 と `ErrSharedVariantContainerNotSupported` を追加する。
- [[0107]]：本 ADR の非活性未所有空レコード除去（`pruneInactiveEmptyRecords`）を `PlanApplyExactDocument` に取り込み、不動点またはブロック状態へ到達するまでの `ok` 計画適用回数として全域定義される自然数の意味論的収束ランク `k` を構成する後続 ADR（依存方向は `0107 → 0123` のため本 ADR の `depends-on` には含めない）。
- [[0119]]：プローブおよび `initContainers` の設計 ADR（`exec`・`httpGet`・`tcpSocket`・`grpc` の相異なるフィールド名を用いる提案スキーマの参照であり、`depends-on` ではない）。
