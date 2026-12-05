---
title: ハーネスの Go への移行の手順 1〜2 を、完全一致で検査する配線・古いバイナリを使わない起動スクリプト・記録した例外と試験の規則で閉じる
status: accepted
date: 2026-12-05
depends-on: ["0021", "0042", "0050"]
---

# 0087: ハーネスの Go への移行の手順 1〜2 を、完全一致で検査する配線・古いバイナリを使わない起動スクリプト・記録した例外と試験の規則で閉じる

## コンテキスト

[[0050]] は、エージェントハーネスを単一の Go バイナリ（`cmd/nayutar-harness`）へ移す 4 つの手順を定めた。所有者は 2026-12-04 に、手順 1（Claude Code と Codex のアダプタと差分試験）と手順 2（試験と自己検査の Go への移植）を実装し、手順 3（配線の切り替え）は差分を用意するところまで、手順 4（Python の退役）は行わない、と決めた。

手順 1〜2 を実装し、差分レビュー（2026-12-04）を受ける中で、[[0050]] が決めていない点が 6 つ出た。

1. 自己検査は、配線のコマンドを部分一致で見ていた。`<コマンド> || true` のように、決して止めない配線でも合格する（レビューが実測）。手順 3 のあと、配線を見るのは自己検査だけになる。
2. 起動スクリプトが動かせないとき（スクリプトが無い、実行ビットが無い）、拒否を返すものが無い。[[0050]] 決定 7 が配線側の予備（`|| echo`）を定めているのは `.agents/hooks.json` だけである。
3. 起動スクリプトは、見張っているファイルが消されてビルドできなくなっても、前にビルドしたバイナリを動かした（レビューが実測）。[[0050]] 決定 8 の「前にビルドしたバイナリにも逃がさない」に反する。
4. 手順 2 の確認は「`python3` の無い PATH で試験が通る」である。Python と比べる差分試験を、`python3` が無いときにどう扱うかが決まっていない。
5. 差分試験の事例集に無い入力で、Python と Go の返答が違うものが見つかった。[[0050]] 決定 4 が挙げる例外は 3 つだけである。
6. 手順 3 を「`hooks` だけを変える単独の変更」（[[0050]] 手順 3）にするには、切り替える前の自己検査が、切り替えたあとの配線も受け入れなければならない。

本 ADR は、この 6 点の扱いを決める。[[0050]] の決定は変えない。

## 決定

**手順 1〜2 を次の 6 つの規則で閉じる。どれも [[0050]] の到達点と fail-closed の規則（決定 1・8）を具体化するもので、緩めるものは無い。**

1. **自己検査は、配線のコマンドを完全一致で検査する。** フックのコマンドは、前後の空白を除いた全体が次のどれかに等しいときだけ、ガードを動かしていると数える。`ROOT` は Claude Code では `$CLAUDE_PROJECT_DIR`、Codex では `$(git rev-parse --show-toplevel)`、`TOOL` は `claude-hook` か `codex-hook`、`L` は `"ROOT/scripts/agent-harness/nayutar-harness"` である。

   | イベント | Python の形（いまの配線） | Go の形（手順 3 の配線） |
   | --- | --- | --- |
   | session-start | `python3 "ROOT/scripts/agent-harness/harness_selfcheck.py" --hook` | `L TOOL session-start \|\| echo 'agent_harness_selfcheck_FAILED: the harness launcher could not run'` |
   | pre-shell | `python3 "ROOT/scripts/agent-harness/guard_push_commands.py"` | `L TOOL pre-shell \|\| echo '<拒否の JSON>'` |
   | pre-edit | `python3 "ROOT/scripts/agent-harness/guard_protected_paths.py"` | `L TOOL pre-edit \|\| exit 2` |
   | post-edit | `python3 "ROOT/scripts/agent-harness/post_edit_checks.py"` | `L TOOL post-edit \|\| exit 2` |

   - `<拒否の JSON>` は `hookSpecificOutput.permissionDecision` が `deny` の、決まった 1 つの文字列である（`internal/agentharness/selfcheck/selfcheck.go` と `scripts/agent-harness/harness_selfcheck.py` の表が持つ）。
   - `timeout` は数値で、Go の形では 30 以上、Python の形では 10 以上とする。無ければ指摘にする。
   - Go の形を使う配線があるとき、起動スクリプトが存在し、所有者が実行できることを検査する。
   - Go の自己検査は、`.agents/hooks.json` の 4 つのコマンドも、いまの文字列との完全一致・`timeout` 30 以上・起動スクリプトの実行ビットで検査する。
   - Python の自己検査と Go の自己検査は、Claude Code と Codex の配線について同じ指摘を返す。どちらも、Python の形と Go の形の両方を受け入れる（コンテキストの 6）。
2. **手順 3 の配線は、起動スクリプトを動かせないときの拒否を配線自身が持つ。** 決定 1 の表の `|| …` がそれである。`pre-edit` と `post-edit` は終了コード 2、`pre-shell` は拒否の JSON、`session-start` は `agent_harness_selfcheck_FAILED` を返す。`timeout` は、`session-start` 120、`pre-shell` と `pre-edit` 30、`post-edit` 60 とする。`.claude/settings.json` の `"onFailure": "block"` は残す（[[0050]] 決定 8）。この配線は差分として用意するだけで、適用はユーザーが行う（[[0050]] 手順 3）。
3. **起動スクリプトは、鮮度を判定できないときと、見張っているファイルが消えたときも、ビルドし直す。** `find` が無いか失敗したら古いとみなす。`core/` はディレクトリ自身の更新時刻も見る（ファイルの削除と改名はディレクトリの更新時刻に現れる。`core/` の下のディレクトリには降りない）。ビルドに失敗したら、[[0050]] 決定 8 のとおり、そのツールの契約で拒否を返す。
4. **Python と比べる試験は、`python3` が無く、環境変数 `CI` が空のときに限りスキップする。** `CI` が空でないのに `python3` が無ければ、失敗させる。Python を使わない試験（ポリシー、アダプタ、自己検査、起動スクリプト、`main.go` の配線）は、`python3` が無くても走る。`main.go` が複数の対象を 1 つずつ検査することは、Python を使わない試験で確かめる。
5. **[[0050]] 決定 4 の 3 つに加えて、次の例外を、Go を正として記録する。** どの例外でも、Go は Python と同じか、より厳しい。

   | 例外 | 入力 | Python | Go（正） |
   | --- | --- | --- | --- |
   | `malformed-json-stderr` | 編集のフックへの読めない JSON | 拒否 | 拒否（標準エラーの構文エラーの文面だけが違う） |
   | `embedded-nul-path` | NUL バイトを含むパス | `ValueError` で終了コード 1 | 拒否 |
   | `blank-shell-tool-name` | `pre-shell` で空白だけのツール名 | 通す | 拒否 |
   | `strict-payload-decode` | 有限でない数値・範囲外の数値・不正な UTF-8・対にならないサロゲート | 通すか、例外で終了コード 1 | 拒否 |
   | `session-start-ok-agy-count` | 指摘の無いリポジトリでの `session-start` | 件数の行に agy のフックの数が無い | 件数の行に `agy_hooks=<n>` が付く（agy の配線も検査するため） |
   | `session-start-failed-agy-and-hint` | 指摘のある配置での `session-start` | agy の配線の指摘を数えず、詳細を見るコマンドの案内を付ける | agy の配線の指摘も件数に含め、案内を出さない |

   [[0050]] 決定 4 の「見張っていないツール名」は、Claude Code のアダプタに届いた `apply_patch` と、Codex のアダプタに届いた `MultiEdit`・`NotebookEdit` を含む。例外は、差分試験の事例として、どちらを正とするかと理由を添えて持つ（[[0050]] 決定 5 の固定データへそのまま移せる）。
6. **Python が拒否して Go が通す入力は、例外にしない。** 見つかったら Go を直す。

**本 ADR が決めないこと。**

- 手順 3 の適用と、手順 4。[[0050]] のとおりである。
- 実物の `lkal`・`docdag` を使う編集後検査の結合試験。Go の試験は偽のツールで編集後検査を確かめる。実物での結合試験は Python の側にあるが、ツールが無いとスキップされる。手順 4 で CI のジョブを Go に置き換えるときに、実物を入れて走らせるかを決める。
- Python と Go の両方にある規則の穴（根拠 (d)）。規則の変更であり、移行の変更に混ぜない（[[0050]] 手順 3）。

## 根拠（調査結果・出典）

### (a) レビューの指摘の再現（2026-12-04〜05、作業用の複製で実行）

- 配線：`.claude/settings.json` の PreToolUse の 2 つのコマンドに ` || true` を足すと、直す前は Python と Go の自己検査がどちらも `OK` を返した。直したあとは `H4 … no PreToolUse hook runs guard_push_commands.py for the Bash tool` を返す。
- 起動スクリプト：`core/theoremguard.go` を消すと `go build` は失敗する。直す前は、`claude-hook pre-edit` が古いバイナリで終了コード 0 を返した。直したあとは `the harness binary could not be built, so the hook fails closed` を出して終了コード 2 を返す。
- 複数の対象：`main.go` の対象のループを先頭の 1 件だけにする変異は、直す前は `python3` の無い PATH での Go の試験をすべて通った。直したあとは `TestMultiTargetEditChecksEveryTarget` の 13 件が失敗する。

### (b) 実行した検証（2026-12-05）

- 実リポジトリで、`python3 scripts/agent-harness/harness_selfcheck.py` と `scripts/agent-harness/nayutar-harness claude-hook session-start` がどちらも `agent_harness_selfcheck: OK` を返す。
- 手順 3 の配線を当てた複製で、2 つの自己検査がどちらも `OK` を返す。起動スクリプトの実行ビットを外すと `H4 … must exist and be executable by its owner` を返す。起動スクリプトを取り除いて配線のコマンドをそのまま走らせると、`session-start` は `agent_harness_selfcheck_FAILED: the harness launcher could not run`、`pre-shell` は拒否の JSON、`pre-edit` と `post-edit` は終了コード 2 になる。
- 差分試験は、3 つのアダプタのすべてのイベントで不一致 0 件である（例：`claude-hook pre-edit: compared=191 … mismatches 0, exceptions 17`、`codex-hook pre-shell: compared=690 … mismatches 0, exceptions 9`、`claude-hook session-start: compared=4 (mismatches 0, exceptions 4 …)`）。
- レビュー担当は、事例集の外の 3,928 件の入力を両方の実装に通し、Python が拒否して Go が通すものを 0 件と報告した。
- 空のキャッシュからのビルドは、この機械で 4.2〜5.4 秒だった。決定 1 の 30 秒の下限と決定 2 の値は、これを下回らない（[[0050]] 手順 3）。

### (c) 外部の資料（2026-12-04 の調査。検索結果が引用した公式ページの記述であり、ページ本文は開いていない）

- Claude Code：PreToolUse は、終了コード 2 か、標準出力の `hookSpecificOutput.permissionDecision` が `deny` の JSON で止まる。それ以外の 0 でない終了コードとタイムアウトは、既定ではツールの呼び出しを止めない。`"onFailure": "block"` は、起動の失敗・タイムアウト・想定外の終了コードで止める設定で、変更履歴によれば v2.1.295 で入った（<https://code.claude.com/docs/en/hooks>、`anthropics/claude-code` の CHANGELOG）。
- Codex CLI：PreToolUse は、終了コード 2 か `permissionDecision: "deny"` で止まる。タイムアウトと起動の失敗（終了コード 127 など）は通る。`hooks.json` を変えると `/hooks` の承認がやり直しになる（developers.openai.com の Codex の文書、`openai/codex`）。
- Antigravity CLI：PreToolUse は `{"decision":"deny"}` の JSON で止まる。0 でない終了コードとタイムアウトは記録されて無視される。`timeout` の既定は 30 秒である（antigravity.google の hooks の文書）。
- これらから、起動スクリプトを動かせないときに止めるには、シェルが返す 126・127 に頼れず、配線の中で拒否の形を作る必要がある（決定 2）。タイムアウトは、Codex と agy では配線で止められない。

### (d) Python と Go の両方にある規則の穴（レビューの報告。本 ADR では直さない）

- Codex の `shell` で、`workdir` を `spec` にして `rm comparator.json` を走らせると通る。どちらの実装も `workdir` と `cwd` を見ない。
- シェルのツールから `apply_patch` を呼ぶ形（`["apply_patch", patch]` やヒアドキュメント）は通る。
- 保護対象への `git rm`・`git checkout --`・`git restore` は通る。

## 検討した代替案

- **配線を正規表現で検査する（直す前の形を厳しくする）**：配線の書き方に幅を残せる。しかし、止めない書き方（`|| true`、`; exit 0`、`# …`）を正規表現で漏れなく除くのは難しく、レビューが 9 通りを示した。受け入れる文字列を表で持つほうが、検査の意味がはっきりする。採らない。
- **起動スクリプトを動かせない場合を、`"onFailure": "block"` に任せる**：配線が短くなる。しかし、この設定があるのは Claude Code だけで、Codex と agy は起動の失敗を通す（根拠 (c)）。Claude Code でも、版によっては設定が無い。採らない。
- **起動スクリプトが、毎回 `go build` を走らせる**：鮮度の判定が要らなくなる。しかし、変更が無いときも毎回のフックに Go のリンクの時間がかかる。`find` の失敗と削除を古いとみなせば、判定の穴は塞がる。採らない。
- **`python3` が無いとき、差分試験を常に失敗させる**：比較が黙って抜けることが無い。しかし、[[0050]] 手順 2 の確認（`python3` の無い PATH で試験が通る）を満たせない。CI では `CI` が立っていて `python3` も入っているので、決定 4 の形なら CI で比較が抜けることは無い。採らない。
- **見つかった不一致を、Go を Python に合わせて無くす**：例外が増えない。しかし、どれも Go のほうが厳しい側で、合わせるには Go を緩めることになる。[[0050]] 決定 4 と同じ向き（厳しい側を正とする）に揃える。採らない。

## 影響とトレードオフ

- 配線の文字列を 1 文字変えるだけで、自己検査が指摘を出す。配線を変えるときは、Go と Python の表を同じ変更で直す必要がある。手順 4 のあとは Go の表だけになる。
- 手順 3 の前後どちらの配線でも自己検査が通るので、手順 3 は `hooks` だけの変更にできる。
- `core/` にファイルを足したり消したりすると、次のフックでビルドが走る（数秒）。
- Codex と agy では、フックのタイムアウトは通ってしまう（根拠 (c)）。配線では防げない。ビルドは `session-start` で先に済ませる（[[0050]] 手順 3）。
- 実際の Claude Code・Codex・agy のセッションでの確認（[[0050]] 手順 3 と決定 3 (c)）は、行っていない。`"onFailure": "block"` の実際の挙動も、手元では確かめていない。
- 根拠 (d) の穴は残る。別の ADR で規則の変更として扱う。

## 関連ADR

- [[0050]]：移行の手順と fail-closed の規則。本 ADR はその手順 1〜2 を補う。
- [[0021]]：信頼の根。配線の 3 ファイルと起動スクリプトは「判定を走らせる側」である。
- [[0042]]：`.claude/settings.json` をエージェントに書き換えさせない扱い。
- [[0049]]：閉包の照合（本 ADR は変えない）。
