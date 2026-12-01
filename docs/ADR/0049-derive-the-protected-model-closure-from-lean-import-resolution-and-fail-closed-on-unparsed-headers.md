---
title: 保護するモデルの閉包は Lean 自身の import 解決で判定し、手書きの import 解析は読めないヘッダを拒否する
status: accepted
date: 2026-11-28
depends-on: ["0017", "0021", "0042"]
---

# 0049: 保護するモデルの閉包は Lean 自身の import 解決で判定し、手書きの import 解析は読めないヘッダを拒否する

## コンテキスト

[[0042]] は、`spec/comparator.json` の `challenge_module`（`Nayutar.Statements`）から推移的に import されるローカルの Lean ファイルの集合 M を「保護するモデル」とし、M を 2 か所で計算すると決めた。Go の `core/theoremguard.go`（閉包は `protectedModelClosureFromConfig`、100-185 行。import の解析は `leanImportsChecked`、1186-1267 行）と、Python の `scripts/agent-harness/guard_protected_paths.py`（閉包は `protected_model_closure`、591-675 行。import の解析は `lean_imports`、448-492 行）である。`cmd/check-protected-theorems`（以下 cpt）は、M の各ファイルが `.claude/settings.json` の deny と `.github/CODEOWNERS` に覆われているかを検査する。[[0042]] は「Go と Python で `import` 構文の解釈が食い違うと、一方が保護して他方が漏らす」ことをリスクに挙げ、両者を突き合わせる試験を対策にした。

[[0042]] の実装のレビューで、この対策では塞げない穴が見つかった。2 つの解析器は Lean 4.35.0（`spec/lean-toolchain` の版）のヘッダ文法と次の 4 点で食い違い、しかも同じ所で同じように食い違う。以下の Lean 側の行番号は toolchain に同梱されたソース（`src/lean/` の下）のものである。

- **(a) `module` で始まるヘッダ。** Lean のヘッダは、`module` と `prelude` を任意に置いたあとに `[public] [meta] import [all] <名前>` を並べたものである（`Lean/Parser/Module/Syntax.lean:17-29`）。2 つの解析器は `module` を知らず、`prelude`・`public`・`meta`・`import` 以外のトークンが来るとそこで解析をやめる（`core/theoremguard.go:1264`、`guard_protected_paths.py:491` の `break`）。そのため `module` の次行に `public import Nayutar.HelperA` を置いたファイルは「import 無し」と読まれる。逆に、解析器が受け付ける `module` 無しの `public import`・`meta import`・`import all` は、Lean が拒否する（`Lean/Parser/Module.lean:97-103`）。`module` は特殊な形ではなく、Lean 本体のソースも使っている（例：`Lean/Elab/Import.lean:6`）。
- **(b) `/-/` で始まるブロックコメント。** Lean の空白処理は、`/-` の直後の 1 文字が `-` か `!`（文書コメント）でなければ、その 1 文字を入れ子の判定に使わずに読み飛ばす（`Lean/Parser/Basic.lean:578-585`、Lake が使う高速版も `Lean/Elab/ParseImportsFast.lean:110-118` で同じ）。そのため `/-/- -/` は最初の `-/` で閉じる。2 つの解析器（`core/theoremguard.go:1126-1144`、`guard_protected_paths.py:233-248`）は `/-/-` を入れ子 2 段と数えるので、続く `import` 行をコメントの中と読む。
- **(c) `«…»` の中のドット。** Lean は `Nayutar.«HelperC.Real»` を 2 成分の名前とし、成分ごとにパスの 1 段に写すので、`Nayutar/HelperC.Real.lean` を読む（`Lean/Util/Path.lean:45-51` の `modToFilePath`）。2 つの解析器は成分をドットでつないだ文字列を返し（`core/theoremguard.go:955`、`guard_protected_paths.py:398`）、あとでドットで分け直す（`core/theoremguard.go:191`、`guard_protected_paths.py:565`）ので、`Nayutar/HelperC/Real.lean` に写す。囮のファイルをそこに置けば、保護されるのは囮になる。
- **(d) letter-like 記号。** Lean は `isLetterLike`（U+2100–214F の Letterlike Symbols 全体などを含む）を識別子の文字として扱う（`Init/Meta/Defs.lean:101-109`・`120-134`）。2 つの解析器は Unicode の文字カテゴリ L と N だけを識別子の文字にする（`core/theoremguard.go:984-997`、`guard_protected_paths.py:208-225`）。`℘`（U+2118、カテゴリ Sm）で識別子が切れるので、`import Nayutar.HelperD℘` を `Nayutar.HelperD` と読み、その後ろの import 行も読まない。

どの場合も、Lean が実際に import するファイルが M から落ちる。落ちたファイルには、編集ガード、deny、cpt のどれも保護を求めない。[[0042]] 決定 3 によりエージェントは未 import の下書きを書けるので、次の経路が開いている。下書きのヘッダに (a)〜(d) のどれかを仕込む。ユーザーがその下書きを `Statements` から import し、下書きの deny を 1 行足す。下書きの依存先は M に入らないまま主張の意味を決め、エージェントはそれを書き換えられる。残る守りは CODEOWNERS の `/spec/` による人のレビューだけで、そのとき道具は「そのファイルは保護外」と表示する。

Go と Python を突き合わせても、これは見つからない。両者が同じ誤りを持つからである。既存の交差試験 `TestGoAndPythonClosureParityAndGuardEnforcement`（`core/theoremguard_test.go:651` から）は、合成入力の正常系に `/-!` コメントのあとの `prelude`（671-674 行）、`module` 無しの `public import`・`import all`・`meta import`（675・678・679 行）を使っている。どれも Lean が拒否する形である。解析器は Lean にではなく、解析器自身の文法の理解に照らして試験されていた。

もう 1 つの症状として、固定の列挙がずれた。[[0042]] 決定 1 は閉包を「計 12 ファイル」と書き、レビューの時点では試験も 12 件の固定の列挙を期待していた。実際の閉包は `Temporal.lean`・`Esr.lean`・`K8sMap.lean` が加わった 15 件で、`go test ./core` が落ちた（レビュー報告の M1）。本 ADR の執筆時点では、列挙を 15 件に直す変更が別に進んでいる（`core/theoremguard_test.go:442-458`、`scripts/tests/test-agent-harness.py:33-48`・`490-494`）。直しても固定の列挙であることは変わらず、次のモデルが加わればまたずれる。

いまのリポジトリでは、この穴は使われていない。`spec/Nayutar/` の下の全 `.lean` のヘッダは ASCII の名前を持つ素の `import` 行だけである（122 行）。Go・Python・Lean の 3 つが返す閉包は同じ 15 件だった（根拠を参照）。

満たすべき制約は次のとおりである。

- フックは編集のたびに走り、Lean と Lake がその場にあるとは限らない（Codex も同じフックを使う）。フックの判定に Lean を要求できない。
- CI の Lean ワークフロー（`.github/workflows/lean.yml`）には `lake` がある。
- [[0042]] の決定 2〜4（フックの動的閉包、解析失敗時の fail-closed、`Proofs/`・`Drt/`・未 import の下書きの編集の自由、一律の機械規則）は保つ。
- `lean.yml` のジョブとその名前は変えない（[[0021]] のルールセット、[[0043]] 決定 1）。

## 決定

**保護するモデルの閉包の正は、Lean 自身の import 解決とする。手書きの Go と Python の解析器は、Lean の無いフックのための速い近似として残し、読めないヘッダは飛ばさずに拒否させる。** [[0042]] 決定 1 の閉包の算出方法と、同 ADR が対策に挙げた「Go と Python の交差検証」を、次のとおり改める。[[0042]] の決定 2〜4 は変えない。

1. **CI では Lean に閉包を答えさせる。** `lean.yml` の `lean` ジョブで、`lake build Nayutar.Statements` により主張を Lean に受理させたあと、`spec/` を作業ディレクトリにして `lake env lean --src-deps <file>` を `Nayutar/Statements.lean` から固定点まで繰り返し、閉包 L を求める。
   - `--src-deps` は、そのファイルが直接 import するモジュールのソースのパスを 1 行ずつ出す。`spec/` の下で `spec/.lake/` の外にあるパスはローカルとして次にたどる。`spec/.lake/packages/<name>/` の下で `<name>` が `spec/lakefile.toml` の `[[require]]` にあるものは外部パッケージとして、toolchain の `src/lean/` の下にあるものは標準ライブラリとして、たどらない。どれにも当たらないパスは失敗とする。
   - 出力されたローカルのパスにファイルが無いとき、`lean` が 0 以外で終わったときも失敗とする。`--src-deps` は解決先の存在を確かめないからである（根拠を参照）。
   - L は、たどったローカルのファイルから `Statements.lean` と `Statements/` の下を除いた集合である。
   - 呼び出しのたびに `lake env` を挟む代わりに、cpt 自体を `lake env` の下で走らせ、`lean --src-deps` を直接繰り返してもよい。探索パス（`LEAN_SRC_PATH`）は同じになる。
2. **L と、Go と Python が求めた閉包を集合として比べ、1 件でも違えば失敗させる。** 違いは「Lean にだけある」と「解析器にだけある」に分けて報告する。deny と CODEOWNERS の被覆は、Go の閉包ではなく L に対して検査する。この照合は、cpt にフラグで有効にするモードとして持たせ、1 の直後に同じジョブの 1 ステップとして走らせる。`core/ci_test.go` でこのステップの存在と順序を固定する。フラグ無しの cpt（`go test`、手元、`lean.yml` で Lean の導入前に走る既存のステップ）は、今のとおり Lean を使わない。
3. **フックの解析器は、決めた部分集合だけを読み、それ以外は誤りとして返す。** 知らないトークンで解析を打ち切り「import はここまで」とみなす動作をやめる。部分集合は次のとおりとし、Go と Python で同じにする。
   - ヘッダは、任意の `module` と任意の `prelude` のあとに `[public] [meta] import [all] <名前>` を並べたもの。`public`・`meta`・`all` は `module` があるときだけ受け付ける（Lean と同じ規則）。
   - モジュール名の成分は、ASCII の識別子か、ドットを含まない ASCII の `«…»` だけとする。それ以外の文字を含む名前は誤りとする。
   - ヘッダの中のコメントは、行コメントと入れ子の無いブロックコメントだけとする。`/-` の直後が `/` のもの、中に `/-` を含むものは誤りとする。`/--` と `/-!` は Lean と同じくヘッダの終わりとして扱う。
   - ヘッダの直後のトークンは、ファイルの終わり、文書コメント、決めた一覧にあるコマンドの先頭（いまの `spec/Nayutar/` で使われている `namespace`・`open`・`set_option` を含む）のどれかでなければ誤りとする。
   - 解析器の誤りは閉包の計算の失敗になる。Python のガードは [[0042]] 決定 2 のとおり `spec/Nayutar/*.lean`（`Proofs/` と `Drt/` を除く）の編集を止め（`guard_protected_paths.py:711-717`、2026-11-28 時点は `:737-744`）、cpt は失敗する（`core/theoremguard.go:407-410`、同 `:153-156`）。
4. **試験は件数ではなく、同期の性質を確かめる。** リポジトリの閉包を固定の列挙と比べる試験をやめ、次を確かめる。
   - CI の照合（2）：L ＝ Go の閉包 ＝ Python の閉包。
   - Lean を使わない試験（`go test ./core`、`scripts/tests/test-agent-harness.py`）：リポジトリで Go の閉包 ＝ Python の閉包。閉包の全要素が deny と CODEOWNERS に覆われる。[[0021]] の固定の保護対象（`Statements.lean`・`Fixture.lean` など）を除き、`Edit(spec/Nayutar/<Model>.lean)` の形（先頭 `/` を付けた `Edit(/spec/Nayutar/<Model>.lean)` を含む）で個別に挙げた deny は閉包の要素だけを指す。
   - 解析器の単体試験：(a) の入力には、Go と Python の双方が Lean と同じ一覧（`Nayutar.HelperA`）を返す。(b)〜(d) の入力と、`module` 無しの `public import`・`meta import`・`import all` には、双方が import の一覧ではなく誤りを返す。既存の交差試験で Lean が拒否する入力を正常系に使っている箇所は、この否定試験へ移す。
   - 照合の単体試験：L と解析器の閉包が 1 件違うと失敗する。

## 根拠（調査結果・出典）

以下はすべて 2026-11-28 に、Lean 4.35.0（commit `eb6cafb`）と Lake 5.0.0 で確かめた。Lake のプロジェクトはリポジトリの外の scratch に作り、`spec/` には書き込んでいない。

- **Lean の答えを取り出す手段**（toolchain 同梱のソースを開いて確かめた。上流のリポジトリは開いていない）：
  - `lean --help` は `--deps`（`just print dependencies of a Lean input`）と `--src-deps`（`just print dependency sources of a Lean input`）を挙げる。`--src-deps` は `Lean.Elab.printImportSrcs` を呼ぶ（`Lean/Shell.lean:385`・`523-524`）。
  - `printImportSrcs`（`Lean/Elab/Import.lean:199-204`）は `parseImports`（同 187-191 行）でヘッダを読み、各 import を `LEAN_SRC_PATH` から `findLean` で引く。`parseImports` が使う `Parser.parseHeader` は、Lean のフロントエンドがファイルを elaborate するときにも使う（`Lean/Language/Lean.lean:451`）。つまり `--src-deps` の答えは、主張を elaborate するときの import と同じ解析から出る。
  - `findLean` が使う `findWithExt` には「返すパスが存在するかは確かめない」と書いてある（`Lean/Util/Path.lean:59-65`）。`parseImports` はヘッダの解析エラーのメッセージを返すが、`printImportSrcs` はそれを捨てる。
  - `prelude` の無いファイルでは、暗黙の `Init` が通常と `meta` の 2 つ入る（`Lean/Elab/Import.lean:29-33`）。`--src-deps` が `Init.lean` を 2 行出すのはこのためである。
- **4 つの食い違いの再現。** scratch の Lake プロジェクトで、`Nayutar/Statements.lean` が `CaseA`〜`CaseD` を import する。`CaseC` には囮の `Nayutar/HelperC/Real.lean` を、`CaseD` には囮の `Nayutar/HelperD.lean` を置いた。Go は執筆時点の `core/theoremguard.go` を複製して `leanImportsChecked` を、Python はリポジトリの `guard_protected_paths.py` を import して `lean_imports` を呼んだ。どちらも誤りは返さなかった。

  | 入力 | Lean（`lake env lean --src-deps`） | Go と Python（同じ結果） |
  | --- | --- | --- |
  | (a) `module` ／ `public import Nayutar.HelperA` | `Nayutar/HelperA.lean` | 一覧 `[]` |
  | (b) `/-/- -/` ／ `import Nayutar.HelperB` ／ `-- -/` | `Nayutar/HelperB.lean` | 一覧 `[]` |
  | (c) `import Nayutar.«HelperC.Real»` | `Nayutar/HelperC.Real.lean` | `Nayutar.HelperC.Real` → `Nayutar/HelperC/Real.lean`（囮） |
  | (d) `import Nayutar.HelperD℘` ／ `import Nayutar.HiddenD` | `Nayutar/HelperD℘.lean`、`Nayutar/HiddenD.lean` | `Nayutar.HelperD` → `Nayutar/HelperD.lean`（囮）。`HiddenD` は落ちる |

  - `lake build Nayutar.Statements` は 11 ジョブで成功し、`HelperA`・`HelperB`・`Nayutar.«HelperC.Real»`・`HelperD℘`・`HiddenD` をビルドした。囮の 2 ファイルはビルドしなかった。
  - Python は `module` の次行に `import Nayutar.HelperB` を置いた入力にも `[]` を返し、`module` 無しの `public import Nayutar.HelperB` には `['Nayutar.HelperB']` を返した。Lean は後者を「cannot use `public import` without `module`」で、`module` 無しの `import all` を「cannot use `import all` without `module`」で拒否した（`lake env lean`、終了コード 1）。
- **採る命令とその出力。** (d) のファイルに対して次のとおりだった（`<toolchain>` と `<proj>` は絶対パスを略したもの）。

  ```
  $ lake env lean --src-deps Nayutar/CaseD.lean
  <toolchain>/bin/../src/lean/Init.lean
  <toolchain>/bin/../src/lean/Init.lean
  <proj>/Nayutar/HelperD℘.lean
  <proj>/Nayutar/HiddenD.lean
  ```

  - 出すのは直接の依存だけなので、決定 1 は固定点まで繰り返す。scratch のプロジェクトでは 10 回の呼び出しで、上の 5 つの依存先と `CaseA`〜`CaseD` に届き、囮には届かなかった。
  - `lake env` が設定する `LEAN_SRC_PATH` は、依存パッケージのディレクトリ、ルートパッケージのディレクトリ、toolchain の `src/lean/lake` の順だった（`[[require]]` に path の依存を 1 つ持つ scratch プロジェクトで `lake env printenv LEAN_SRC_PATH`）。
- **`--src-deps` の弱点。** 決定 1 の存在の確認と実行の順序は、次の実測による。
  - `import Nayutar.Missing`（ファイルが無い）でも `<proj>/Nayutar/Missing.lean` を出し、終了コード 0 だった。
  - `/-! doc -/` の次行に `import Nayutar.HelperB` を置いたファイルでは、`Init.lean` の 2 行だけを出して終了コード 0 だった。Lean はこのファイルを `invalid 'import' command, it must be used in the beginning of the file` で拒否する。`--src-deps` の答えは、Lean が受理したファイルについてだけ信用できる。
  - ヘッダが `import` で途切れる入力では、panic のあと終了コード 1 だった。
- **実リポジトリでの一致。** `spec/` に書き込まないよう `lake env` は使わず、`lake env` と同じ形の探索パス（`spec` と `spec/.lake/packages/kisage`）を `LEAN_SRC_PATH` に与えて 4.35.0 の `lean --src-deps` を直接呼び、`Nayutar/Statements.lean` からたどった。28 ファイルに届き、外部は `Kisage.lean` と `Init.lean` だけで、所要は手元で約 2.7 秒だった。scratch では、`lake env` を挟むと 1 回の呼び出しが約 30 ミリ秒長くなった（10 回で 0.59 秒と 0.28 秒）。`Statements` を除いた 15 件は、`core.ProtectedModelClosure` と `protected_model_closure` がそれぞれ返した 15 件と一致した。
- **退けた手段の実測。**
  - `lake query --json +Nayutar.Statements:transImports` は scratch で `["Nayutar.HelperA","Nayutar.CaseA","Nayutar.HelperB","Nayutar.CaseB","Nayutar.«HelperC.Real»","Nayutar.CaseC","Nayutar.HelperD℘","Nayutar.HiddenD","Nayutar.CaseD"]` を返した。この facet は `lake help build` のモジュール facet の一覧（`deps`・`leanArts`・`olean`・`ilean`・`c`・`bc`・`c.o`・`bc.o`・`o`・`dynlib`）に無い。`lake query +Nayutar.Statements:deps` は `null` だった。Lake が使うヘッダ解析は `ParseImportsFast.lean` の高速版である（同 249 行のコメント）。
  - `lean --deps` は `.lake/build/lib/lean/` の下の `.olean` のパスを出した。`--deps-json` は `--help` に載っておらず（`Lean/Shell.lean:387` にだけある）、高速版の解析でモジュール名を返す。
- **範囲外の項目の確認。**
  - シェル検査：`guard_push_commands.py` に判定だけをさせた（コマンドは実行していない）。`cd spec/Nayutar && echo x > Statements.lean`、`git checkout HEAD~1 -- spec/Nayutar/Statements.lean`、`git restore --source=HEAD~1 spec/Nayutar/Statements.lean`、`git apply`、`cp -l`、`spec/Nayutar/Statem*.lean` のグロブ、変数に代入したパスへのリダイレクト、`python3 <スクリプト>` は通った。対照の `echo x > spec/Nayutar/Statements.lean` と `cd spec/Nayutar && echo x > Store.lean` は止まった。
  - `guard_protected_paths.py` は `spec/.lake/packages/kisage/Kisage.lean` への Edit を終了コード 0 で通した（`spec/Nayutar/Store.lean` は 2）。
  - cpt のガード検査は、Python のソースに関数名などの文字列があるかを見るだけである（`core/theoremguard.go:543-600`、2026-11-28 時点は `:289-346`）。
  - 指示文書は [[0042]] 以前の保護対象を書いたままである（`AGENTS.md:77`、`spec/AGENTS.md:5`・`7`、`scripts/agent-harness/AGENTS.md:7`）。
  - `.claude/settings.json` の deny は `Edit(spec/…)` の相対形である。2026-11-30 に Claude Code 公式権限ドキュメントで、先頭 `/` の無い `Edit(spec/…)` は現在の作業ディレクトリ（CWD）相対で解決される一方、先頭に `/` を付けた `Edit(/spec/…)` は `.claude/settings.json`（リポジトリルート）相対で解決されることを確認した（影響とトレードオフを参照）。

## 検討した代替案

- **4 つの食い違いを 1 つずつ直す。** 差分は最も小さい。しかし 4 つは今回見つかった分にすぎず、Lean の文法は toolchain の版とともに変わり得る。手で Lean を追いかける限り、次の食い違いも同じように黙って保護を外す。直すべきは「知らない形を飛ばす」という動作であり、答えが Lean と同じかどうかは Lean に聞く。部分集合の外を誤りにすれば、4 つを正しく読めるようにする必要もない。
- **`spec/Nayutar/*.lean` を全部保護する。** 閉包の計算が要らない。しかし `Proofs/`・`Drt/`・下書きのモデルをエージェントが書けなくなり、[[0017]]・[[0021]]・[[0042]] が保ってきた分担が成り立たない。[[0042]] がこの案を退けた理由はそのまま当てはまる。
- **フックの時点で Lean を呼ぶ。** フックの判定がそのまま Lean の答えになる。しかしフックは編集のたびに走り、Lean と Lake がその場にあるとは限らない。無いときに失敗させれば下書きも書けず、通せば穴が開く。実リポジトリの照合は `lean` の起動 28 回、手元で約 2.7 秒かかり、編集ごとに払うには重い。速い近似を fail-closed にし、正しさの判定は CI の Lean に置く。
- **Lake の `transImports` facet を使う。** 1 回の呼び出しで推移的な閉包が得られる。しかし `lake help build` に載っていない facet で、版で変わり得る。返すのはモジュール名なので、ファイルのパスに写すには `«…»` を含む名前をまた手で解くことになり、(c) と同じ所に戻る。使う解析も、主張を elaborate するフロントエンドのものではなく Lake の高速版である。
- **`lean --deps` か `--deps-json` を使う。** `--deps` はビルド済みの `.olean` のパスを出すので、ソースのパスに写し直す必要がある。`--deps-json` は `--help` に載っておらず、モジュール名を返す。
- **Go と Python の解析器をやめ、CI の Lean だけにする。** 二重の実装が無くなる。しかしフックの時点の保護が無くなり、[[0042]] 決定 2 を失う。
- **固定の列挙を、閉包が変わるたびに直す運用を続ける。** 12 件から 15 件へのずれで `go test ./core` が落ちたこと自体が、この運用が続かないことを示している。

## 影響とトレードオフ

- **得るもの：**
  - `main` に入る変更は、Lean が実際に import するファイルの集合で保護を判定される。解析器がどこで間違えても、Lean との差として CI で見える。
  - フックでは、解析器が読めない形は「保護外」ではなく fail-closed になる。
  - 閉包が増えても試験を直さずに済む。
- **失うもの：**
  - フックの解析器は、Lean が受理する形の一部（ASCII 外の名前、入れ子のコメント、ドットを含む `«…»` など）を誤りにする。閉包のどこかにそれが入ると、`spec/Nayutar/*.lean`（`Proofs/`・`Drt/` を除く）の編集が全部止まり、cpt も落ちる。そうなったら部分集合を広げ、その変更は Lean との照合で確かめる。
  - `lean` ジョブが `lake build Nayutar.Statements` と照合の分だけ長くなる。照合は手元で約 2.7 秒だった。
- **引き受けるリスク：**
  - CI の照合が効くのは PR の時点である。部分集合の中で解析器に誤りがあれば、手元ではそのあいだエージェントが閉包の一部を書ける。CI がそれを Lean との差として落とすので `main` には入らないが、手元の作業は守られない。
  - `--src-deps` の答えが正しいのは、Lean がそのファイルを受理したあとに限られる（ヘッダの解析エラーを捨てるため）。照合のステップを `lake build Nayutar.Statements` より前に動かさない。
  - toolchain を上げると、`--src-deps` の出力の形や Lean の文法が変わり得る。`spec/lean-toolchain` はユーザーが変える保護対象なので、その PR で照合が通ることを確かめる。
- **本決定で閉じないもの**（ここに記録する。決めるときは別の ADR で扱い、本 ADR には含めない）：
  - シェル検査のヒューリスティック。根拠に挙げた迂回はどれも、`Statements` を含む保護対象全体に効く。`git checkout`・`git apply`・変数・グロブの経路は [[0021]] の「引き受けるリスク」に、シェル検査がヒューリスティックであることは [[0042]] の「引き受けるリスク」に記録済みである。`cd spec/Nayutar && echo x > Statements.lean` が通り、同じ形の `Store.lean` が止まる非対称は、レビューが [[0042]] の実装に固有のものとして挙げたもので、ADR に記録するのは本 ADR が初めてである。
  - deny の基点。`.claude/settings.json` の deny は `Edit(spec/…)` の相対形である。2026-11-30 に Claude Code の公式権限ドキュメントで、先頭 `/` の無い `Edit(spec/…)` は現在の作業ディレクトリ（CWD）相対で解決されるため `spec/` 配下で起動したセッションを覆わず、先頭に `/` を付けた `Edit(/spec/…)` が `.claude/settings.json` の配置先（リポジトリルート）相対で解決されることを確認した。cpt と自己検査は従来リポジトリルート相対パターンのみを想定していたため、`core/theoremguard.go` の `globToRegexp` と `scripts/agent-harness/harness_selfcheck.py` の `_glob_to_regex` を先頭 `/` を受け付ける形に更新し、自己検査を壊さずにリポジトリルート基点の `Edit(/spec/…)` 規則へ安全に移行できる前提を整える。なお `.claude/settings.json` 自体の書換は保護・運用判断を伴うため本 ADR の実装範囲に含めず、別手順で適用する。
  - cpt のガード検査が、文字列があるかだけを見ること。
  - 指示文書（`AGENTS.md`、`spec/AGENTS.md`、`scripts/agent-harness/AGENTS.md`）が [[0042]] 以前の保護対象を書いたままであること。
  - `spec/.lake/packages/kisage/` にある外部依存のソースが保護されていないこと。Lake がローカルの改変をそのまま使うかは確かめていない。
- **今後の検証ゲート：** 実装したら、`lean.yml` の照合のステップが実リポジトリで L ＝ Go ＝ Python を確かめて通ること、`go test ./core/...`、`python3 scripts/tests/test-agent-harness.py`、`python3 scripts/agent-harness/harness_selfcheck.py`、`(cd spec && lake comparator)` が通ることを確かめる。陽性対照として、spec の複製に (a)〜(d) のヘッダを持つ下書きを `Statements` から import させる。(a) では依存先が閉包に入って保護され、(b)〜(d) ではフックが `spec/Nayutar/*.lean`（`Proofs/`・`Drt/` を除く）の編集を止め、cpt が失敗することを確かめる。

## 関連ADR

- [[0042]]：本 ADR が、閉包の算出方法（決定 1）と、リスクへの対策に挙げた Go と Python の交差検証を改める ADR。決定 2〜4 は保つ。DocDag には部分的な変更を表す辺が無いので `depends-on` でつなぎ、変える箇所を本文に書いた。
- [[0021]]：信頼の根・CODEOWNERS・ルールセットを定めた ADR。シェル検査の迂回の経路をリスクとして記録している。
- [[0017]]：cpt と `lake comparator` を導入し、主張が import するモデルの改変を `lake comparator` が検出しないことを確かめた ADR。
- [[0043]]：`lean.yml` を含む既存ワークフローのジョブ名を変えないと定めた ADR。決定 2 の照合は、既存のジョブの 1 ステップとして足す。
