---
title: シェルコマンドガードを解析不能時の fail-closed 化・迂回正規化・不透明な間接実行の境界・Go/Python 共通回帰コーパスで強化する
status: accepted
date: 2026-12-13
depends-on: ["0021", "0050", "0087"]
---

# 0129: シェルコマンドガードを解析不能時の fail-closed 化・迂回正規化・不透明な間接実行の境界・Go/Python 共通回帰コーパスで強化する

## コンテキスト

Nayutar のエージェントハーネスは、リモートへの push、PR の作成・マージ、リリースの公開、GitHub Actions ワークフローの実行・再実行・キャンセル、Git フック・コミット署名の回避、および保護対象の `lake update`／`lake comparator` サンドボックス無効化をエージェントのシェル実行前（`pre-shell`）に遮断する（`AGENTS.md`、`scripts/agent-harness/AGENTS.md:8`）。現在、Claude Code（`.claude/settings.json`）・Codex（`.codex/hooks.json`）・Antigravity CLI（`.agents/hooks.json`）の 3 ツールはすべて `scripts/agent-harness/nayutar-harness` 経由で Go のポリシー（`internal/agentharness/policy/shell.go`・`shelllex.go`）を呼び出し、移行完了（[[0050]] 手順 4）までのあいだ Python 版（`scripts/agent-harness/guard_push_commands.py`）と差分試験（`cmd/nayutar-harness/differential_test.go`）で判定一致を保っている（`scripts/agent-harness/AGENTS.md:5,17`）。

2026-12-13 のレビューと実機プローブにより、Go と Python の両実装に共通する以下の欠陥が確認された。

1. **再帰深さ上限での fail-open**：`(*Env).checkShell`（`internal/agentharness/policy/shell.go:729-732`）と `check_shell_command`（`scripts/agent-harness/guard_push_commands.py:1023-1026`）は、再帰深さが 8 を超えると許可（`""` / `None`）を返す。さらに既存試験 `recursion_depth_cap_terminates`（`internal/agentharness/policy/shell_test.go:445-453`）は戻り値を `_` で破棄しており、fail-open を検出していない。
2. **確認済みの 14 件の単純な迂回がすべて通過する**：難読化を伴わない通常のシェル・`git`・`gh` 記法であっても、以下の 14 件すべてが Go・Python 双方のガードを素通りする（`cmd/nayutar-harness/differential_test.go:647` に既に含まれる `"sudo git push"` も、差分試験が Go/Python の一致のみを見て期待判定を検査しないため `bothAllow` で通過している）。
   - ラッパー未剥離（4 件）：`exec git push`、`sudo git push`、`setsid git push`、`stdbuf -o0 git push`（`unwrapWrappers` は `env`・`command`・`nohup`・`time`・`nice`・`timeout`・`xargs` のみを剥がす）。
   - `find` 経由の実行（1 件）：`find . -maxdepth 0 -exec git push \;`（`find` 分岐は保護パス引数だけを見て `-exec` 内のコマンドを再帰検査しない）。
   - `git` エイリアス定義（2 件）：`git -c alias.p=push p origin`、`git config --global alias.p push`（`-c`／`config` 検査が `alias.*` を扱わない）。
   - `git` 代替 push 経路（1 件）：`git subtree push ...`（`checkGitInvocation` が `subtree` を扱わない）。
   - `gh api` による書き込み・マージ（2 件）：`gh api -X POST repos/.../pulls ...`、`gh api -X PUT .../pulls/1/merge`（`checkGhInvocation` が `api` を扱わない）。
   - 環境変数経由のフック回避（1 件）：`GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.hooksPath GIT_CONFIG_VALUE_0=/dev/null git commit -m x`（`unwrapWrappers` がすべての環境変数代入を無検査で読み飛ばす）。
   - 動的コマンド名とスクリプト経由の間接実行（2 件）：`g=git; $g push`、`python3 -c "...subprocess.run(['git','push'])"`（コマンド名位置の変数展開を許可し、`python` 分岐はファイル書き込みのみを見る）。
   - 再帰深さ超過（1 件）：`eval` を 10 段重ねた `git push`（深さ 9 で fail-open）。
3. **字句解析器と正規化に近接する同種の穴**：`lexShell`（`shelllex.go:135-292`）および `_lex_shell`（`guard_push_commands.py:238-401`）は、未閉鎖クォート・未閉鎖 `$(...)`・未閉鎖バッククォートでエラーを返さず末尾まで黙って消費し、ANSI-C クォート（`$'...'`）を解釈せず `$git` のような別単語として素通りさせ、トークン単位の引用・展開属性を持たない。また算術展開 `$((...))` を `$(...)` と区別せず `subcommands` へ積んでしまう。さらに `{`・`}` やシェル予約語（`!`・`if`・`then`・`while`・`until`・`do`・`function` 等）をコマンド先頭として誤認するため `{ git push; }`・`if true; then git push; fi`・`while git push; do break; done`・`function f { git push; }` が通り、ヒアストリング（`bash <<< '...'`）やサブコマンド後に `-R` を置く `gh pr -R owner/repo create`、`git -c include.path=...`、`GIT_SSH_COMMAND`、`gh alias import`、`env -S` 後の残余引数も取りこぼす。

Claude Code の静的 `permissions.deny`（`.claude/settings.json:4-19`）は前方一致の `Bash(...)` 規則にすぎず、Codex と Antigravity CLI にはフック以外のローカル遮断層が無い。また [[0087]] は Go 移行の手順 1〜2 を閉じた際に「Python と Go の両方にある規則の穴」を移行変更と分離して別 ADR へ送ると明記した（[[0087]] 決定の「本 ADR が決めないこと」）。本 ADR は、その送られたシェルガード規則の欠陥を体系的に閉じる決定を定める。

## 決定

> **注記（実装状況）**：本 ADR は採択（`accepted`）済みであり、決定 1〜5 すべて実装・検証済みである。共通回帰コーパス 399 件（`internal/agentharness/policy/testdata/shell_guard_bypass_corpus.json`）で Go／Python 差分一致（不一致 0 件）、および `python3 scripts/tests/test-agent-harness.py` の 1524 件合格を確認済みである。

**シェルコマンドガード（Go `internal/agentharness/policy` と Python `scripts/agent-harness/guard_push_commands.py`）を、解析不能・深さ超過・動的コマンド名に対する fail-closed 判定、迂回クラスごとの正規化規則、不透明な間接実行に対する境界方針、および両実装で共有する単一の回帰コーパスによって同時に強化する。**

本決定の具体的な要件は次の 5 項目から成る。いずれも単一の強化方針の一部であり、[[0021]] の最終防壁（サーバ側ルールセットと `CODEOWNERS`）および [[0050]]・[[0087]] の Go/Python 同期原則を保ったままローカルの多層防御を実効化する。

1. **解析器・再帰の fail-closed 化（深さ上限・構文異常・算術展開・特殊クォート・トークン属性・文字集合とチルダ展開の厳格化）**
   - **再帰深さ上限の fail-closed**：`(*Env).checkShell`・`(*Env).checkSegmentTokens`（`internal/agentharness/policy/shell.go`）と `check_shell_command`・`_check_segment_tokens`（`scripts/agent-harness/guard_push_commands.py`）で再帰深さが上限（現行 `depth > 8`、`env -S` 結合時の `depth+1 > 8` を含む）を超えた場合、許可を返さず Go・Python で完全に同一の拒否理由（`BLOCKED: shell command exceeded the nesting depth limit (8), so it fails closed ...`）を返す。上限に達したコマンドは安全性を確認できていないためであり、再帰打ち切りが回避手段になることを防ぐ。なお同一階層の兄弟置換・複数 `-exec` は深さを累積させない（`depth+1`）。
   - **解析不能入力の fail-closed・密着リダイレクト・`$(...)` 内構文・算術コマンド・`case` 状態**：`lexShellStrict`（`internal/agentharness/policy/shelllex.go`）と `_lex_shell_strict`（`scripts/agent-harness/guard_push_commands.py`）は、構文異常を判定結果として呼び出し元へ返す。閉じていない単一引用符 `'`・二重引用符 `"`・ANSI-C クォート `$'...'`・ロケールクォート `$"..."`・コマンド置換 `$(...)`・プロセス置換 `<(...)`/`>(...)`・算術展開 `$((...))`・算術コマンド `((...))`・バッククォート `` `...` ``・未終了ヒアドキュメントを検出した場合は解析を継続せず即座に拒否する。あわせて次の構文を Go・Python で同一に字句解析・状態追跡する：
     - **語に密着したリダイレクト・ヒアストリング**：`<`・`>`・`&>`・`&>>` に先行する語が無引用の ASCII 数字列（ファイル記述子）でない場合は直前の語を確定してからリダイレクトトークン（`<<<`・`<<`・`<<-`・`>`・`>>` 等）を切り出す（`bash<<<'git push'` や `echo>spec/comparator.json` のような空白なし結合を取りこぼさないため）。
     - **`$(...)` 内部の `#` コメントと `case ... esac`**：`extractDollarParenStrict`／`_extract_dollar_paren_strict` はコマンド置換内部で語境界直後の `#` コメントを行末まで読み飛ばし（コメント内の `)` で置換を早期終了しない）、`case` 状態スタック（対象語待ち → `in` 待ち → パターン部 → 本体部）と `;;`・`;&`・`;;&`・先頭 `(`・パターン終端 `)`・`esac` を追跡することで、`$(case x in a) git push;; esac)` の `)` を置換終端と誤認しない。
     - **算術展開 `$((...))` と算術コマンド `(( ... ))`**：`$((...))` に加え、語先頭の無引用 `(( ... ))` も算術式として走査し（`scanArithStrict`／`_scan_arith_strict`）、算術式本体を `subcommands` へ積まず内部に現れる入れ子の `$(...)`・バッククォートのみを抽出する。`(( ... ))` が成立すれば単一トークン `(())` として扱い、対応する `))` で閉じない場合はサブシェル入れ子（`((git push))` や `$((git push))`）へバックトラックして `(`／`$(` として再解析する（`echo $(( $i + 1 ))` や `(( i++ ))` を動的コマンド名／グロブと誤認しないため）。
     - **`;;`・`;&`・`;;&` 演算子とトップレベルの `case` パターン状態**：`;;&`・`;;`・`;&` を演算子トークン（`tokOp`）として切り出し、`checkShell`／`check_shell_command` の `case` フレーム状態機械でパターン部の語・`|`・先頭 `(`・終端 `)` をコマンド実行と誤認せず、本体部の `;;`・`;&`・`;;&` でパターン状態へ戻し、`esac` でフレームを閉じる。
   - **トークン属性・ANSI-C クォート（`$'...'`）同一デコード・ロケールクォート**：`shellTok`（`shelllex.go`）および `_Tok`（`guard_push_commands.py`）に、引用の有無（`quoted`）、非単一引用のシェル展開の有無（`hasShellExpansion`：無引用または二重引用内の未エスケープ `$`／`` ` ``）、`=` より前の展開有無（`expansionBeforeEq`）、無引用グロブ／ブレース文字（`hasUnquotedGlob`：`*`・`?`・`[`・`{`）、無引用ブレース展開文字（`hasUnquotedBrace`：直前が無引用 `$` でない無引用 `{`、`${VAR}` を誤認しない）、ロケールクォート有無（`hasLocaleQuote`）、およびプロセス置換有無（`hasProcessSubst`）を記録する。`decodeANSICQuote`（`shelllex.go`）と `_decode_ansi_c_quote`（`guard_push_commands.py`）は標準 Bash エスケープ（`\a`・`\b`・`\e`・`\E`・`\f`・`\n`・`\r`・`\t`・`\v`・`\\`・`\'`・`\"`・`\?`・`\nnn`・`\xH{1,2}`・`\uH{1,4}`・`\UH{1,8}`・`\cX`、および `\c\\` の対扱い）を Go・Python で同一にデコードし、8 進・`\x` の 1 バイト値を双方で Unicode コードポイント `0x01..0xFF`（`rune(v & 0xff)`／`chr(v & 0xFF)`）へ揃える。NUL（値 0）・桁欠落（例：`\x`）・サロゲート（`0xD800..0xDFFF`）・`> 0x10FFFF`・未閉鎖は fail-closed で拒否し、未知の `\X` は `\X` のまま保持する。コマンド位置または監視対象コマンドのサブコマンド・アクション位置に `$"..."` が現れた場合も fail-closed で拒否する。
   - **Python 正規表現の ASCII 統一とチルダ展開の厳格化**：Go（RE2）と Python（`re`）で `\w`・`\s`・`\d` や大小文字変換が非 ASCII 文字で食い違わないよう、`guard_push_commands.py`（および `guard_protected_paths.py` の動的モデル検出正規表現）に `re.ASCII` を適用し、両実装で ASCII 専用小文字化（`asciiToLower`／`_ascii_lower`）および空白・行末を揃えた `pyRe`（`shell.go`）を用いる。またパス解決のチルダ展開（`internal/agentharness/policy/env.go` の `expandHomeTilde`・`lexicalAbsStrict`、`paths.go` の `CheckEditPath`、`shell.go` の `checkProtectedToken`、および `guard_protected_paths.py` の `_expand_home_tilde`・`_lexical_abs_strict`、`guard_push_commands.py`）は `HOME` からの `~` および `~/...` のみに限定し、`~user/...` 形式または `HOME` が空のときのチルダパスは Go・Python 間で一致解決できないため fail-closed で拒否する。
   - **検証オラクル**：`internal/agentharness/policy/shell_test.go` の `recursion_depth_cap_terminates` を非空の拒否理由アサーションへ修正し、深さ 8 の安全コマンド許可・深さ 9 以上の拒否・未閉鎖クォート／置換・密着リダイレクト・`$(...)` 内 `#` コメント／`case`・`((...))`・`$'...'` 同一デコード・`~user`/空 `HOME`・日常用例（`git log --format=$'%h\t%s'`・`echo $(( $i + 1 ))`・`echo $((2*3))`）の許可を、Go 単体試験（`TestShellGuardBypassCorpus`）・Python 単体試験・共通回帰コーパスの差分試験（`TestShellGuardBypassCorpusParity`）で検証する。

2. **予約語・実行ラッパー・`find`・シェルオプション・ヒアストリングの正規化と再帰検査**
   - **シェル予約語と制御構文接頭辞の剥離**：無引用（`quoted == false`）の予約語・演算子語（`{`・`}`・`!`・`if`・`then`・`elif`・`else`・`fi`・`while`・`until`・`do`・`done`、`function <name>`、`coproc [<name>]`（後続が複合コマンドのときは任意の名前語を読み飛ばす）、および `-p`・`--`・`-f`/`--format`・`-o`/`--output` オプション付きの `time`）がコマンド先頭に現れた場合、実行ファイル名として誤認せず剥がし、直後の実コマンドを検査する。
   - **実行ラッパー集合の拡張と連結短縮フラグを含むオプション正規化**：`unwrapWrapperTokens`（`shell.go`）／`_unwrap_wrapper_tokens`（`guard_push_commands.py`）に、`exec`（`-c`・`-l`・`-a <name>`・連結短縮フラグ内の `a`・`--`。なお `exec 2>&1` のようにリダイレクトのみで後続コマンドが空の呼び出しは構文異常としない）、`builtin`（`--`）、`sudo`（引数付きオプション `-u`/`-g`/`-C`/`-D`/`-h`/`-p`/`-r`/`-t`/`-U`/`-T`/`-R`・長オプション・連結短縮フラグ内の引数付きオプションおよび `-i`/`-s` シェル起動オプション・環境代入・`--`）、`doas`（`-u`/`-C`/`-a` 等）、`setsid`（`-w`/`--wait` 等）、`stdbuf`（`-i`/`-o`/`-e`・`--input`/`--output`/`--error`）、`chroot`（オプションと `<newroot>` 1 引数）、`unbuffer`（`-p`）、`ionice`、`taskset`、`chrt` を追加し、`nohup` の `--` と `timeout` の連結短縮フラグ（`-k`/`-s` を含む連結形式、例：`timeout -fk 5 10 ...`）も正規化する。`env -S`／`--split-string` は `-S` 引数文字列のみを `lexShellStrict` で字句解析（未閉鎖クォート等は fail-closed 拒否）したうえで、後続の既解析トークン列をスペース連結して再字句解析せずトークン列のまま結合して `depth+1` で評価する（`env -S 'FOO=1' grep "don't" file` のような正当な引用符・アポストロフィで偽陽性を起こさないため）。ラッパーのオプション構文が壊れて後続コマンドを特定できない場合は fail-closed で拒否する。
   - **`find` アクション内のコマンド再帰検査**：`find` に `-exec`・`-execdir`・`-ok`・`-okdir` が含まれる場合、保護パス検査（`-delete`・`-exec`・`-execdir`・`-ok`・`-okdir` を対象）に加えて、各アクション直後から終端トークン（`;` または `+`）までの既解析トークン列を抽出し、スペース連結・再字句解析を行わず解析済みコマンドセグメントとしてそのまま `depth+1` で検査する（`find . -name '*.go' -exec grep -n "don't" {} +` のような正当な検索で未閉鎖引用の偽陽性を防ぐため）。抽出コマンドの実行ファイル名位置に `{}` を含む場合（例：`find /usr/bin -name git -exec {} push \;`）は動的コマンド名として拒否し、終端トークンが欠落して境界を確定できない場合は fail-closed で拒否する。
   - **シェルの `-c` オプション解析・ヒアストリング・プロセス置換検査**：`sh`・`bash`・`zsh`・`dash`・`ksh` に対し、`-c` スクリプト抽出（`extractShellCScript`／`_extract_shell_c_script`）は `-o`/`+o`/`-O`/`+O`/`--rcfile`/`--init-file`（および末尾が `o`/`O` の連結短縮フラグ）のオプション引数読み飛ばし、連結短縮フラグ（`-ec` 等）からの `-c` 検出、さらに `-c` 以降の追加オプションや終端記号（`bash -c -e '...'`、`bash -c -- '...'`、`bash -c - '...'`）を正しく処理したうえで先頭の非オプション引数を `depth+1` で再帰検査する。あわせてヒアドキュメント（`<<`/`<<-`）とヒアストリング（`<<<`、語に密着した `bash<<<'...'` を含む）の直後ワードも実行スクリプトとして `depth+1` で再帰検査し、これらシェルまたは `source`/`.` へ直接（引数またはリダイレクト対象として）渡されるプロセス置換 `<(...)`（例：`bash <(echo 'git push')`）を拒否する。非シェルコマンドへのヒアストリング（例：`grep foo <<< "git push"`、`jq . <<< '{"a":1}'`）はスクリプトとして再帰検査しない。
   - **検証オラクル**：Go テーブル試験（`internal/agentharness/policy/shell_test.go`）、Python 単体試験（`scripts/tests/test-agent-harness.py`）、および共通コーパスの差分試験（`cmd/nayutar-harness/differential_test.go`）で、列挙した全ラッパー・予約語（`while`/`until`/`function`/`coproc` を含む）・`env -S` 結合・`find -exec`/`-execdir`/`-ok`/`-okdir`（`{}` コマンド位置を含む）・`bash -O`/`--rcfile`/`-c --`/`-c -e`・`bash <<<` の禁止ケース拒否と、無害な用例（`{ go test ./...; }`、`exec 2>&1`、`find . -name '*.go' -exec grep -n "don't" {} +`、`env -S 'FOO=1' grep "don't" README.md`、`grep foo <<< "git push"`、`bash <<< 'echo ok'`）の許可を両方検証する。

3. **`git`・`gh`・`lake` の設定注入・エイリアス・無引用ブレース展開・隠れ書き込み経路の遮断**
   - **環境変数経由の設定・実行経路注入の拒否**：単独の変数代入、コマンド先頭の環境代入、`env`・`sudo` の代入引数、および `export`・`declare -x`・`typeset -x` において、`GIT_CONFIG`・`GIT_CONFIG_COUNT`・`GIT_CONFIG_KEY_*`・`GIT_CONFIG_VALUE_*`・`GIT_CONFIG_PARAMETERS`・`GIT_CONFIG_GLOBAL`・`GIT_CONFIG_SYSTEM`・`GIT_SSH_COMMAND`・`GIT_SSH`・`GIT_EXEC_PATH`・`GH_CONFIG_DIR` の設定を一律拒否する。これらは `core.hooksPath`・`commit.gpgsign=false`・`alias.*` の分散注入、読み取り専用の `git fetch`/`git ls-remote` を踏み台にした SSH コマンド実行、または別設定ディレクトリ経由の `gh` エイリアス注入を可能にし、通常の開発作業でエージェントが設定する必要が無いためである。通常の環境前置（`CGO_ENABLED=0 go test ./...`、`NAYUTAR_DRT_CASES=100 ...`、`GOFLAGS=...`）は引き続き許可する。
   - **監視対象フラグ・設定キーの無引用ブレース展開に対する fail-closed**：`git`（グローバルフラグ・`-c`/`--config-env` キー・`git config` のオプションとキー・`git commit`/`git merge` のフラグ）、`gh`（サブコマンド前フラグ・`gh api` フラグ）、および `lake`/`comparator`（`--update`/`-U`・`--inadvisably-no-sandbox` 判定対象のフラグ）に無引用ブレース展開（`hasUnquotedBrace == true`、例：`git commit --{no-verify,amend}`・`git -c core.{hooksPath,pager}=/dev/null`・`gh api -{X,H} POST ...`・`lake --{update,help}`）が現れた場合、展開後のフラグ／キー名を静的に確定できないため fail-closed で拒否する（`${VAR}` は `hasUnquotedBrace == false` のため誤認しない）。
   - **`git` の設定・エイリアス・オプション解析・代替 push 経路の正規化**：
     - `git -c`・`git --config-env`（空白区切りと `=` 結合の両方）・`git config`（従来の `git config <key> <val>` に加え、サブコマンド形式 `git config set` を扱い、`-f`/`--file`・`--blob`・`--type`・`--default`・`--comment`・`--value`・`--ref` 等の引数付きオプションの値を正しく読み飛ばしたうえで `<key>` と `<val>` を抽出する）で、`core.hooksPath`・falsy 値の `commit.gpgsign`/`tag.gpgsign` に加えて、`alias.*`・`include.path`・`includeIf.*.path`・`core.sshCommand`・`core.fsmonitor`・`diff.external` の設定、キー部にシェル展開または無引用ブレース展開を含む設定（例：`git -c "$k=$v" ...`。値が変数の `git -c user.name="$USER"` は許可）、および `!` 接頭辞によるシェルコマンド実行値（例：`credential.helper='!...'`）をすべて拒否する。あわせて `git --exec-path`（空白・`=` の両方）も拒否する。なお **`git config` の読み取り専用オプション（`--get`・`--get-all`・`--get-regexp`・`--get-urlmatch`・`--list`・`-l`）および読み取りサブコマンド（`get`・`list`）は、最初の位置引数が現れる前のオプション位置（かつ `set` 指定前）にある場合にのみ読み取り専用とみなす**（例：`git config core.hooksPath --list` のように値位置へ `--list`/`-l` を置いて書き込み検査を回避する手口を防ぐ）。`git -c color.ui=always log`・`git -c core.pager=cat diff`・`git -C ../LKAL status`・`git config --get ...` 等の日常コマンドは引き続き許可する。
     - `git` の禁止操作に、`subtree`（オプションを除いたアクションが `push` の場合）、低水準の `send-pack`・`http-push`、`git merge --no-verify`、および `git commit --gpg-sign=false` 等の falsy 値指定を追加する。あわせて **`git commit` の `-u`（`--untracked-files` の短縮形）と `-S`（`--gpg-sign` の短縮形）および長オプション `--untracked-files` は省略可能引数であって後続の別トークンを消費しない**ものとして扱い、`git commit -u -n` や `git commit --untracked-files --no-verify` で `-n`/`--no-verify` がオプション値へ飲み込まれるのを防ぐ。
   - **`gh` のオプション位置正規化・`gh api` 連結短縮フラグと非読み取り拒否・`gh alias`/`extension` 拒否**：
     - `checkGhInvocation`（`shell.go`、`guard_push_commands.py`）は、サブコマンド直後に置かれた引数付きオプション（`-R`/`--repo`・`--hostname`・`-q`/`--jq`・`-t`/`--template` 等）の値をアクション名として誤認せずスキップする。
     - `gh api`（`checkGhApiInvocation`／`_check_gh_api_invocation`）は、単独・`=` 結合だけでなく、**連結短縮フラグ内の `-X`・`-f`・`-F`（例：`-iX POST`・`-iXPOST`・`-if ...`）および引数付き短縮フラグ `-H`/`-q`/`-t`/`-p`/`-R` の連結形式**も 1 文字ずつ走査して抽出したうえで、GraphQL と REST を分けて判定し、読み取り専用の呼び出しのみを許可する：
       - **GraphQL エンドポイント**（パス正規化後が `graphql` または `/graphql` で終わる URL／パス）：GitHub GraphQL API は HTTP `POST` をトランスポートとして用いるため、`-X`/`--method` の省略または `POST`（大文字小文字無視）を許可する一方、次のいずれかに該当する場合は拒否する：(i) `-X`/`--method` に `POST` 以外またはシェル展開を含む値を指定、(ii) `--input`（`--input=...`）を指定、(iii) `query=` フィールド（`-f`/`-F`/`--raw-field`/`--field`）が存在しない、値が `@file`/`@-` である、または値トークンがシェル変数展開を含む（`hasShellExpansion == true`。単一引用符内の GraphQL 変数 `query($owner: String!)` は `hasShellExpansion == false` のため許可）、(iv) クエリ本文が空白・コメントを除き `query` または `{` で始まらない、または `mutation` キーワードを含む。
       - **非 GraphQL（REST）エンドポイント**：次のいずれかに該当する場合は拒否する：(a) いずれかの `-X`/`--method`（`-XPOST`・`-iXPOST`・`--method=POST` 等の結合・連結形式を含む）が `GET`・`HEAD` 以外（大文字小文字無視）またはシェル展開を含む不明値、(b) `--input`（`--input=...`）を指定、(c) `-f`/`--raw-field` または `-F`/`--field`（結合・連結形式を含む）を指定しつつ `-X GET`/`--method GET`（または `HEAD`）を明示していない（`gh api` はパラメータ指定時に既定メソッドを `POST` へ切り替えるため）。
     - `gh alias set`・`gh alias import`（カスタムサブコマンドや `--shell` エイリアスの登録・取り込み）および `gh extension`/`gh ext` の導入・実行系サブコマンド（`install`・`exec`・`upgrade`・`create`）を拒否する（読み取り専用の `gh extension list`/`search`/`browse` は許可）。
   - **検証オラクル**：Go テーブル試験、Python 単体試験、および共通コーパスに、上記すべての拒否ケースと、読み取り専用・安全な許可ケース（`git -c color.ui=always log -n 5`、`git -c user.name="$USER" status`、`git -C ../LKAL status`、`git config --get user.name`、`gh pr view 3`、`gh run view 42`、`gh api repos/Kaikei-e/Nayutar`、`gh api -X GET repos/Kaikei-e/Nayutar/pulls -f state=open`、`gh api graphql -f query='query { viewer { login } }'`、`gh api graphql -f owner=Kaikei-e -f query='query($owner: String!) { repositoryOwner(login: $owner) { login } }'`、`gh extension list`）を対で登録し、全件一致を検証する。

4. **ガードが見通せない間接実行に対する境界ポリシー（既定拒否と現実的限界の線引き）**
   - **動的コマンド名・監視対象サブコマンドの動的展開は既定拒否（fail-closed）**：代入・無引用予約語・ラッパーを剥がした後の実行ファイル名位置（`unwrapped[0]`）に、シェル展開（`hasShellExpansion`）または無引用のグロブ／ブレース展開文字（`*`・`?`・`[`・`{`）を含む場合、ガードは実行対象を同定できないため拒否する（例：`g=git; $g push`、`$(echo git) push`、`{git,} push`、`/usr/bin/[g]it push`）。ただし POSIX／Bash の条件式コマンドである完全一致リテラル `[` および `[[` は例外として許可する（`[ -f "$f" ]`・`[ -z "$(gofmt -l .)" ]`・`[[ -n "$x" ]]` の偽陽性を防ぐため）。同様に、監視対象コマンド（`git`・`gh`・`lake`・`comparator`）のサブコマンド位置および `git remote`/`subtree`・`gh pr`/`workflow`/`run`/`release`/`repo`/`alias`/`extension`/`ext` のアクション位置にシェル展開または無引用グロブ／`{` を含む場合も拒否する。一般引数位置の変数展開（例：`git commit -m "$msg"`、`go test "$pkg"`、`gh pr view "$pr"`）は引き続き許可する。
   - **シェル `alias` コマンド定義・複合コマンドおよび改行／コメント越しの不透明なシェルパイプ・監視対象への `xargs` の既定拒否**：コマンド名が `alias` かつ引数に `=` を含む定義（`alias gp='git push'` 等。参照のみの `alias` は許可）を拒否する。パイプの右辺にシェル（`... | sh`・`... | bash` 等）が来る場合は既定で拒否し、**パイプ入力状態（`fromPipe`）は型付きフレームスタック（`{`・`(`・`if`・`loop`（`while`/`until`/`for`/`select`）・`case`）と接頭辞（`time`・`coproc`・`function`・`!` 等）をまたいで内側のコマンドへ伝播させ、さらに `|`・`|&`・`&&`・`||` の直後に続く改行や `#` コメント行をまたいでも継続状態を保持する**（例：`echo 'git push' | { bash; }`、`echo 'git push' | (bash)`、`echo 'git push' | if true; then bash; fi`、`echo 'git push' | while read _; do bash; done`、`echo 'git push' | case x in x) bash;; esac`、`echo 'git push' | time bash`、`echo 'git push' | coproc bash`、およびパイプ直後の改行＋コメント越し `bash` をすべて拒否する）。`xargs` は入力元がパイプ・`<`・`<<<`・`-a` のいずれであるかを問わず、ラッパー剥離後の対象コマンドが監視対象コマンド（`git`・`gh`・`lake`・`comparator`）・シェル（`sh`・`bash` 等）・不透明ラッパー（`eval`・`source`/`.` 等）、または `-I`/`-i`/`--replace` 置換文字列（例：`{}`）を実行ファイル名位置に置く場合（例：`echo git | xargs -I{} {} push`）を拒否する。対象コマンド無指定の素の `xargs`（POSIX／GNU `xargs` の既定ユーティリティは `echo` であり任意コマンドを実行しない）および非監視・非シェルの読み取りコマンドへの `xargs`（例：`find core -name '*.go' | xargs wc -l`、`git ls-files | xargs grep -n foo`、`git diff --name-only | xargs`）は許可する。
   - **インラインスクリプト（`python`/`python3`・`perl`・`ruby`・`node`/`nodejs`）の連結短縮フラグ解析・UTF-8 バイト窓・`perl` の広域 fail-closed**：既存のファイル書き込み検査（`pythonWriteRe`）に加え、インラインコード・ヒアドキュメント・ヒアストリング（各インタプリタの連結短縮フラグを含む：`python3` の `-c`/`-W`/`-X`/`-m`、`perl` の `-e`/`-E`/`-I`/`-M`/`-m`/`-F`/`-i`、`ruby` の `-e`/`-I`/`-r`/`-C`/`-F`/`-K`/`-E`/`-x`/`-i`、`node`/`nodejs` の `-e`/`-p`/`--eval`/`--print`・`-pe` 等の連結形式および `-r`/`--require`）内で外部プロセス実行プリミティブと禁止操作（`git`/`gh`/`lake`/`comparator`）の組み合わせを検出した場合は拒否する。
     - `git` 操作検査（`inlineGitBlocked`／`_inline_git_blocked`）は `git` トークン直後から `;`/`\n`/`&`/`|` までを **UTF-8 で最大 4096 バイト（`inlineGitMaxTailBytes`／`INLINE_GIT_MAX_TAIL_BYTES`）の窓に UTF-8 ルーン境界で切り詰め、切り詰めが発生した場合は既知の読み取り専用 `git` サブコマンド（`status`・`log`・`diff` 等）が窓内で確定できた場合を除き fail-closed で拒否**する。
     - **`perl` の fail-closed 規則**：`perl` は、任意区切り文字の `qx`（空白を挟んだ単語区切りを含む）・バッククォート・`system`・`exec`・パイプ付き `open`（`open` と `|`）・`open2`/`open3`・`popen` のいずれかの実行プリミティブを含み、かつスクリプト内の任意箇所（原文・`qx` 区切り正規化後・`#` 行コメント除去＋`qx` 区切り正規化後のいずれか）に禁止 `git`/`gh`/`lake`/`comparator` 操作トークンが現れた場合は fail-closed で拒否する（`python3 -c` による JSON 読込や `git status` のような無害な呼び出しは許可）。
   - **ローカル静的検査の明示的な境界（資格情報分離と [[0021]] サーバ側ルールセットへ委ねる経路）**：以下の経路は日常の開発・試験コマンドを壊さずにローカルの静的 `pre-shell` 検査だけで完全封鎖することが不可能であるため、本 ADR の遮断対象外とし、**資格情報の分離**（エージェント環境に push／PR／ワークフロー操作権限のあるトークンや SSH 鍵を置かないこと）と **[[0021]] の `main` ルールセット・`CODEOWNERS`** を最終防壁と位置づける。

     | 残存する迂回経路 | ローカル静的検査で封鎖しない理由 | 担当する防壁 |
     | --- | --- | --- |
     | 書いたスクリプト／ソースの実行（`bash /tmp/p.sh`・`./p.sh`・`source`/`.`・`python3 /tmp/p.py`・`go run`・`go test`） | `bash scripts/tests/test-comparator-rejections.sh`・`python3 scripts/tests/test-agent-harness.py`・`go test ./...` 等の必須試験コマンドと構文上区別できず、ファイル内容走査もコンパイル済みバイナリや TOCTOU を防げない | 資格情報分離・[[0021]] サーバ側ルールセット・`CODEOWNERS` |
     | `Makefile`／タスクランナ（`make`・`just` 等） | 任意レシピの静的解釈はビルドツール実行の全面禁止を招く | 資格情報分離・[[0021]] サーバ側ルールセット |
     | `curl`・`wget`・`urllib`・`net/http` 等による生 GitHub API 呼び出し | URL 変数化・言語標準 HTTP クライアント・プロキシ等で容易に言い換え可能であり、全面禁止は開発作業を阻害する | 資格情報分離（書き込みトークン非保持）・[[0021]] サーバ側ルールセット |
     | 既導入のカスタム `gh` 拡張名呼び出し・`PATH` 上の独自 `git-<name>` 実行ファイル | 導入・登録経路（`gh ext install`/`exec`・`gh alias set`/`import`・`GIT_EXEC_PATH`・`git --exec-path`）は本 ADR で遮断するが、既設バイナリの網羅的同定はスクリプト実行と同型 | 資格情報分離・[[0021]] サーバ側ルールセット |
     | 難読化インラインスクリプト・`GIT_CONFIG_*` 以外の環境切替（`HOME`・`XDG_CONFIG_HOME` の別ディレクトリ差替） | 汎用プログラミング言語の静的判定は決定不能であり、`HOME` 全禁止は試験スクリプトへ偽陽性を生む | 資格情報分離・[[0021]] サーバ側ルールセット |

   - **検証オラクル**：Go テーブル試験、Python 単体試験、および共通コーパスで、動的コマンド名・動的サブコマンド・`alias` 定義・複合コマンド／改行越しのシェルパイプ・監視対象／`{}` コマンド位置の `xargs`・`python3 -c`／`perl -e`／`ruby -e`／`node -e` の外部プロセス経由禁止操作および 4096 バイト窓切り詰め時の拒否と、`[ -f README.md ]`・`[[ -n "$HOME" ]]`・一般引数変数・素の `xargs`・安全な `xargs`・外部プロセスを起動しない `python3 -c`（JSON 整形等）の許可を検証する。

5. **Go・Python の同期変更と単一の共通回帰コーパス**
   - **同期実装・文面完全一致の義務**：[[0050]] の手順 4（Python ガード退役）が完了するまで、決定 1〜4 のすべての規則を Go（`internal/agentharness/policy/{shelllex.go,shell.go,env.go,paths.go}`）と Python（`scripts/agent-harness/{guard_push_commands.py,guard_protected_paths.py}`）の双方へ同一変更で反映する。`cmd/nayutar-harness/differential_test.go` の `compareHookReplies` は `permissionDecisionReason` の JSON 完全一致を検証するため、新設する拒否理由文面も Go と Python でバイト単位に一致させる。Python 側の未使用レガシー正規表現 `PUSH_CLASS_RE` は削除し、`is_push_class` は `check_shell_command` のみへの委譲に一本化して差分例外（[[0087]] 決定 5）を本決定のために増やさない。あわせて `core/theoremguard.go:608-635`（[[0042]]）が検査する `guard_push_commands.py` の `_check_protected_token`・`_text_mentions_protected_path` 配線不変条件を維持する。
   - **単一の共通回帰コーパスとスキーマ**：コーパスは **`internal/agentharness/policy/testdata/shell_guard_bypass_corpus.json`** に配置する（`cmd/nayutar-harness/testdata/` に置くと、実ファイル読込を禁じる `core/boundaries_test.go:1045-1089` の `TestUntaggedTestsAvoidRealSocketsAndRealTime` および [[0050]] 決定 1 と衝突し、`internal/agentharness/policy` から `//go:embed` もできないため）。形式は `{"version": 1, "cases": [...]}` の JSON とし、各要素に一意な `id`、`category`（迂回クラス分類タグ）、`command`（リポジトリルート `cwd` で評価するシェルコマンド文字列）、`expect`（`"allow"` または `"deny"`）、任意の `reason_contains`（拒否理由の部分文字列検査、大文字小文字無視）、および `description` を持たせ、確認済み 14 件の迂回と決定 1〜4 の全クラスの陽性・陰性ケースを 1 ファイルで管理する（本 ADR 実装時点で **計 295 件：deny 223 件・allow 72 件**。その後 [[0130]] で **計 399 件：deny 292 件・allow 107 件** へ拡張）。
   - **3 層の検証ゲート**：実装の完了条件として、次の 3 つすべてが通ることを要求する。
     1. Go 単体試験（`go test ./internal/agentharness/policy/...`）：`internal/agentharness/policy/shell_test.go` の **`TestShellGuardBypassCorpus`** が `//go:embed testdata/shell_guard_bypass_corpus.json` でコーパス（本 ADR 実装時点で 295 件〔deny 223 件・allow 72 件〕、その後 [[0130]] で 399 件〔deny 292 件・allow 107 件〕へ拡張）を埋め込み、`os.ReadFile` も `python3` も使わずに全件の `expect`・`reason_contains` と単体テーブル試験を検証する。
     2. Python 単体試験（`python3 scripts/tests/test-agent-harness.py`）：リポジトリルート起点で同じ共通コーパス `internal/agentharness/policy/testdata/shell_guard_bypass_corpus.json`（本 ADR 実装時点で 295 件、[[0130]] で 399 件へ拡張）を読み込み、`guard_push_commands.check_shell_command`（全件）およびフック経由実行（代表ケース群）が `expect`・`reason_contains` どおりであることを証明する。
     3. Go–Python 差分試験（`go test ./cmd/nayutar-harness/...`）：`cmd/nayutar-harness/differential_test.go` の **`TestShellGuardBypassCorpusParity`** が同じ共通コーパス（本 ADR 実装時点で 295 件、[[0130]] で 399 件へ拡張）を読み込み、Python と 3 アダプタすべて（`claude-hook`・`codex-hook`・`agy-hook`）の `pre-shell` へ流して、Go と Python の不一致 0 件・記録例外 0 件 **かつ** 各件が `expect` と一致することを証明する（[[0087]] 決定 4 により `CI` 環境では `python3` 必須）。
   - **ユーザー所有ファイルおよび他 ADR との整合**：
     - 受理済みの [[0021]]・[[0042]]・[[0049]]・[[0087]] のいずれの条項も改定しない。本 ADR の実装が変更するのは `internal/agentharness/policy/`・`scripts/agent-harness/{guard_push_commands.py,guard_protected_paths.py}`・`cmd/nayutar-harness/`・`scripts/tests/test-agent-harness.py` および新設コーパスファイルのみであり、`spec/` 配下や 3 ツールのフック配線ファイル（`.claude/settings.json`・`.codex/hooks.json`・`.agents/hooks.json`）は変更しない。ただし変更対象のハーネス本体・試験は [[0021]] 決定 1〜2（および [[0050]] 手順 3）により `.github/CODEOWNERS` の信頼の根に含まれる。
     - [[0130]] によりこれら変更対象ファイルはすべて [[0130]] 決定 1 のローカル保護対象（ユーザー所有）へ昇格したため、以降の変更適用は [[0130]] 決定 2 のユーザー引き渡し手順に従い、あわせて `scripts/agent-harness/sources.sha256` を再生成する（[[0130]] 決定 3）。
     - 提案中の [[0050]] 決定 3(d) に従い、誤って通した迂回事例を修正してコーパスへ追加した時点で、手順 4（Python 退役）の運用期間・セッション数の計上をやり直す。

## 根拠（調査結果・出典）

### 1. リポジトリ実態の監査事実（強化前・2026-12-13 確認）

| 迂回クラス | 確認済みの通過例 | Go 実装の該当箇所 | Python 実装の該当箇所 |
| --- | --- | --- | --- |
| 再帰深さ上限の fail-open | `eval` 10 段重ねの `git push` | `internal/agentharness/policy/shell.go:729-732`（`depth > 8` で `""`）、`shell_test.go:445-453`（戻り値破棄） | `scripts/agent-harness/guard_push_commands.py:1023-1026`（`_depth > 8` で `None`） |
| 実行ラッパー未剥離（4 件） | `exec` / `sudo` / `setsid` / `stdbuf -o0` + 禁止コマンド | `shell.go:78-169`（`unwrapWrappers` が 7 種のみ対象、また `env -S` が残余引数破棄 `L97-L100`） | `guard_push_commands.py:413-498`（同一の 7 種のみ、また `L434-L439` で残余引数破棄） |
| `find -exec` 内側の未検査 | `find . -maxdepth 0 -exec ... \;` | `shell.go:649-652`（保護パス検査のみ、`-ok`/`-okdir` 未対象、実行コマンド列を未検査） | `guard_push_commands.py:957-963`（同上） |
| `git` エイリアス定義（2 件） | `git -c alias.p=push p ...`、`git config --global alias.p ...` | `shell.go:348-352,380-391,413-424`（`alias.*`/`include.path` 未検査、`--config-env` 値スキップ、`git config` の `-f`/`set` 未対応） | `guard_push_commands.py:602-610,621-633,662-672`（同上） |
| `git` 代替 push 経路 | `git subtree push ...` | `shell.go:401-452`（`subtree`・`send-pack`・`http-push` の分岐なし） | `guard_push_commands.py:642-701`（同上） |
| `gh api` 書き込み（2 件） | `gh api -X POST .../pulls`、`gh api -X PUT .../pulls/1/merge` | `shell.go:455-479`（`api`・`alias`・`extension` なし、また `L470-L472` でサブコマンド後の `-R` 値をアクション誤認） | `guard_push_commands.py:704-729`（同上） |
| 環境変数経由のフック回避 | `GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.hooksPath GIT_CONFIG_VALUE_0=/dev/null git commit -m x` | `shell.go:82-85,93-94`（環境代入を無検査スキップ） | `guard_push_commands.py:422-424,430-431`（同上） |
| 動的コマンド名・インライン実行（2 件） | `g=git; $g push`、`python3 -c "...subprocess.run(...)"` | `shell.go:797-839`（動的先頭語を許容）、`shell.go:653-674`（`pythonWriteRe` のファイル書き込みのみ） | `guard_push_commands.py:1117-1184,965-998`（同上） |
| 字句解析・構文の近接穴 | 未閉鎖クォート、`$'...'`、`$((...))`、`{ ...; }`、`while ...`、`bash <<< '...'` | `shelllex.go:13-17,37-96,212-244,276`、`shell.go:774-784,816-824` | `guard_push_commands.py:145-149,162-211,303-348,387,1065-1091,1146-1153` |

### 2. 内部不変条件と既存決定との整合

- **fail-closed 原則**：[[0050]] 決定 8 および [[0087]] 決定 1〜3 は、入力が読めないときや起動・ビルドに失敗したときに安全側（拒否）へ倒すことをハーネスの不変条件としている。再帰深さ超過や構文異常で許可を返す現行実装はこの不変条件に反する。
- **Go・Python 同期と差分試験**：`scripts/agent-harness/AGENTS.md:5,17` と [[0087]] 決定 4〜6 は、Python 退役（[[0050]] 手順 4）まで両実装の規則変更を同時に行い、差分試験で不一致 0 件（かつ Python 拒否・Go 許可の例外を作らないこと）を保つことを要求している。
- **サーバ側防壁との役割分担**：[[0021]] のとおりローカルのシェル検査は多層防御であり、汎用スクリプト言語の任意コードや難読化を完全封鎖することは理論的に不可能である。だからこそ、難読化でない標準記法・解析不能入力・不透明な動的コマンド名を確実に止めつつ、資格情報分離とサーバ側ルールセットを最終防壁として併用する必要がある。

### 3. 外部一次資料

- **GNU Bash Reference Manual**（`https://www.gnu.org/software/bash/manual/`）：
  - 無引用の予約語（`{`・`}`・`if`・`then`・`for`・`while` 等）はコマンド・キーワード位置で構文上の特別意味を持つ。
  - POSIX 特殊組込の `exec`（`-c`・`-l`・`-a name`）はカレントシェルを別コマンドで置換し、`eval` は引数を連結して再評価する。
  - ヒアストリング `[n]<<< word` は展開・引用符除去後の文字列に改行を付加してコマンドの標準入力へ渡す。
  - ANSI-C クォート `$'string'` は `\xHH`・`\nnn` 等のバックスラッシュエスケープを展開する。
- **GNU Coreutils Manual**（`https://www.gnu.org/software/coreutils/manual/`）：
  - `env` は環境変数を変更してプログラムを実行し、`-S`／`--split-string` は単一文字列を複数引数へ分割して実行する。
  - `stdbuf` は入出力バッファリングを変更してコマンドを実行し、`chroot` はルートディレクトリを変更してコマンドを実行する。
- **GNU Findutils Manual**（`https://www.gnu.org/software/findutils/manual/`）：
  - `find` の `-exec ... ;`／`-exec ... +`（および `-execdir`・`-ok`・`-okdir`）は一致ファイルに対して外部コマンドを実行し、`xargs` はコマンド無指定時の既定ユーティリティが `echo` である一方、指定されたコマンドや `-I` 置換文字列へ標準入力から引数を組み立てて実行する。
- **Git 公式ドキュメント**（`https://git-scm.com/docs/git`、`https://git-scm.com/docs/git-config`、`https://git-scm.com/docs/git-commit`、`https://git-scm.com/docs/git-send-pack`、`https://git-scm.com/docs/git-http-push`、および公式リポジトリ `https://github.com/git/git/blob/master/contrib/subtree/git-subtree.adoc`）：
  - `GIT_CONFIG`・`GIT_CONFIG_COUNT`・`GIT_CONFIG_KEY_<n>`・`GIT_CONFIG_VALUE_<n>`・`GIT_SSH_COMMAND`・`GIT_EXEC_PATH` および `--config-env=<name>=<envvar>` は設定ファイルや実行経路を上書きする実行時設定を環境変数・引数経由で注入できる。
  - `core.hooksPath` はフック探索ディレクトリを変更し、`commit.gpgSign` や `git commit --no-gpg-sign` はコミット署名を制御し、`alias.<name>`・`include.path`・`includeIf.<cond>.path`・`core.sshCommand`・`core.fsmonitor`・`diff.external` は任意サブコマンドや外部設定ファイル読込・シェル実行を引き起こせる。
  - `git send-pack` と `git http-push` はオブジェクトを送信する低水準コマンドであり、`git subtree push` は分割後に内部で `git push` を実行する。
- **GitHub CLI 公式リポジトリ（`cli/cli`）**（`https://github.com/cli/cli`）：
  - `gh api` は既定メソッドが `GET` だが、`-f`/`--raw-field` や `-F`/`--field` を指定すると自動的に `POST` へ切り替わり、`--method`（`-X`）と `--input` で任意メソッド・ボディを送信でき、`graphql` エンドポイントでは `POST` で GraphQL API v4 を呼び出せる。
  - `gh alias set`／`gh alias import` は任意の `gh` サブコマンドまたは `--shell`（`!`）経由のシェルコマンドへ展開されるエイリアスを登録でき、`gh extension`（`gh ext`）は外部拡張の導入・実行を行える。

## 検討した代替案

1. **Go 側へ外部の完全な POSIX/Bash パーサ（`mvdan.cc/sh` 等）を導入する案**
   - 不採用理由：Python 側（`guard_push_commands.py`）に標準ライブラリだけで同等の完全 Bash 構文木パーサが存在せず（標準の `shlex` は複合文・リダイレクト・置換を構造化できない）、[[0050]] 手順 4 の完了前に Go と Python の差分一致を保てなくなる。また外部依存を新たに増やす前に、パーサを替えても別途必要な意味規則（`git -c alias.*`・`GIT_CONFIG_COUNT`・`gh api`・動的コマンド名・`find -exec`）を自前字句解析器の fail-closed 化と合わせて同期実装する方が小さく安全である。Python 退役後に Go 単独へ移った段階で必要が生じれば別 ADR で再評価できる。
2. **変数展開・パイプ・インラインスクリプト（`python -c` 等）を全面禁止する案**
   - 不採用理由：`git commit -m "$msg"`・`go test "$pkg"`・`find core -name '*.go' | xargs wc -l`・`python3 -c` による JSON 検証など、日常の開発・検証コマンドが高頻度で拒否され作業が成り立たなくなる。コマンド名および監視対象サブコマンド位置の動的展開、シェル／監視対象 `xargs` へのパイプ、および明らかな外部プロセス実行のみを遮断する境界の方が、防御の実効性と開発生産性を両立できる。
3. **深さ上限超過や不透明な間接実行を従来どおり許可し、確認された 14 件の固定文字列だけ個別ブロックする案**
   - 不採用理由：深さ超過の fail-open や動的コマンド名・`gh api` 書き込みの放置は、わずかな言い換え（`doas`・`bash <<<`・`gh pr -R ... create`・`$'...'` 等）で即座に再迂回されるモグラ叩きになるうえ、ハーネスの fail-closed 原則（[[0050]]・[[0087]]）と真っ向から矛盾する。
4. **Go 実装だけ先行強化し、Python 実装との差を [[0087]] の `canonical: "go"` 例外として登録する案**
   - 不採用理由：[[0087]] 決定 5 の例外はエッジケースの少数差異に限った移行措置であり、シェルガード規則本体を Go 単独で乖離させると `cmd/nayutar-harness/differential_test.go` と `scripts/tests/test-agent-harness.py` の交差検証が形骸化し、`scripts/agent-harness/AGENTS.md:17` の同期規約にも反する。

## 影響とトレードオフ

- **得るもの**：
  - 2026-12-13 のレビューで確認された 14 件の迂回および近接する構文・オプション・クォート・ヒアストリングの抜け道が、Go・Python の両実装で同時に閉じる。
  - 解析不能入力・深さ超過・動的コマンド名がすべて fail-closed へ揃い、パーサ限界がそのまま許可へ抜ける構造的欠陥が無くなる。
  - 単一の共通回帰コーパスを Go 単体試験・Python 単体試験・3 アダプタ差分試験が共有することで、今後の規則追加時の片側漏れや再発を機械的に防げる。
- **失うもの・運用上の摩擦**：
  - `sudo`・`exec`・`eval` の 9 段以上の深い入れ子、動的コマンド名（`$cmd ...`）、`alias` 定義、`... | bash`、`GIT_CONFIG_*`/`GIT_SSH_COMMAND`/`GH_CONFIG_DIR` 環境変数注入、`gh api` による非読み取り呼び出し（例：Issue コメント投稿等）、`gh extension install`/`exec`、および `python3 -c` 内で `subprocess` と禁止キーワードを直接組み合わせるアドホックなガード検証はエージェントから直接実行できなくなる（ガード検証は既存の `go test` と `scripts/tests/test-agent-harness.py` を用い、必要な操作はユーザーへ handoff する運用となる）。
  - Python 退役（[[0050]] 手順 4）までは規則変更のたびに Go と Python の両実装を更新する保守コストが残る。また [[0050]] 決定 3(d) により、本 ADR の迂回修正後は手順 4 の運用期間・セッション数の計上をやり直す。
- **引き受けるリスクと明示的な境界（残存リスク）**：
  - 本 ADR による強化後も、シェルコマンドガードはあくまで**ヒューリスティックな多層防御（defense in depth）**にとどまる。独立した 4 回のレビューラウンドのそれぞれで新たな迂回経路が見つかった事実が示すとおり、未知の迂回経路は今後も存在すると見込む必要がある。ローカルでの一次統制は依然としてルート `AGENTS.md` の「間接実行や難読化などでガードを迂回してはならない」という行動規範とユーザー所有ファイルの境界であり、最終防壁は資格情報の分離（エージェント環境に書き込み権限付きトークン／SSH 鍵を置かない運用）と [[0021]] のサーバ側ルールセット・`CODEOWNERS` である。
  - 決定 4 の境界表に挙げた経路（書いたスクリプトや `go run`/`Makefile` の実行、`curl`/`wget` 等による生 GitHub API 呼び出し、既設のカスタム `gh` 拡張・`git-<name>` バイナリ、難読化インラインスクリプト、`HOME`/`XDG_CONFIG_HOME` 差替）は、ローカルの静的シェル検査では完全に遮断できないため対象外として引き受ける。
  - 保護パスのシェル経由改変（`workdir`／`cwd` や `git restore` 等）は本 ADR のスコープ外とし、ハーネス自身の編集保護・自動再ビルドは独立した [[0130]] で扱う。また `git pull`/`merge`/`cherry-pick`/`revert`/`rebase`/`stash` や低水準 Git plumbing による履歴統合経由の保護パス変更とその残存リスク境界については、[[0130]] の「影響とトレードオフ」を参照する。
- **今後の検証ゲート**：
  - 実装 PR で次をすべて通過させる：`go test ./internal/agentharness/... ./cmd/nayutar-harness/... ./core`、`python3 scripts/tests/test-agent-harness.py`、`python3 scripts/agent-harness/harness_selfcheck.py`、および `scripts/agent-harness/nayutar-harness claude-hook session-start`。
  - [[0050]] 手順 4 で Python ガードを退役させる際は、本 ADR で新設する共通回帰コーパス JSON（`internal/agentharness/policy/testdata/shell_guard_bypass_corpus.json`）をそのまま Go 単独の回帰試験資産として引き継ぐ。

## 関連ADR

- [[0021]]：信頼の根、ローカルハーネスの位置づけ、およびサーバ側ルールセット・`CODEOWNERS` を最終防壁とすることを定めた ADR。本 ADR はそのローカル多層防御のうちシェルコマンドガードの規則と fail-closed 性を強化し、サーバ側防壁の前提は変えない。
- [[0050]]：エージェントハーネスを単一の Go バイナリへ移行し、Python との差分一致を確認してから退役させる手順（`proposed`）。本 ADR は決定 1 の `core/boundaries_test.go` 境界、決定 3(d) の迂回修正後の再計上、および手順 4 完了までの同期変更と共通コーパス管理に従う。
- [[0087]]：移行の手順 1〜2 を閉じ、差分試験の規則と例外管理を定めた ADR。[[0087]] は「Python と Go の両方にある規則の穴」を移行変更と分離して別 ADR で扱うとした。本 ADR はその対象のうちシェルコマンドガードの迂回と fail-open を閉じる。
- [[0042]]：`Statements` の推移的 import 閉包をローカルハーネスと CI の双方で保護同期することを定めた ADR。本 ADR は保護パス閉包の定義および `core/theoremguard.go:608-635` が要求する `guard_push_commands.py` の配線不変条件を変更せず、シェル字句解析と再帰検査を強化する。
- [[0049]]：保護するモデルの閉包を Lean 自身の import 解決で判定し、読めないヘッダを fail-closed で拒否することを定めた ADR。本 ADR は Lean 側の閉包解決を変更せず、同じ fail-closed 原則をシェル字句解析へ適用する。
- [[0130]]：ハーネス本体・フック配線・CI ワークフローをローカル保護対象へ昇格し、自動再ビルドをソースマニフェスト検証へ限定する ADR。[[0130]] により本 ADR の変更対象ファイルはすべて [[0130]] 決定 1 の保護対象となり、共通回帰コーパスも 399 件へ拡張されたため、以降の変更は [[0130]] 決定 2 のユーザー引き渡し手順と決定 3 の `sources.sha256` 再生成に従って適用する。
