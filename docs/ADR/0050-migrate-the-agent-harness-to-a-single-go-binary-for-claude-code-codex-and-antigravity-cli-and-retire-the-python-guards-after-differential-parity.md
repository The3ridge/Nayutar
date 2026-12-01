---
title: エージェントハーネスを Claude Code・Codex・Antigravity CLI に共通の単一の Go バイナリへ移し、差分の一致を確かめてから Python のガードを退役させる
status: proposed
date: 2026-11-28
depends-on: ["0021", "0042"]
---

# 0050: エージェントハーネスを Claude Code・Codex・Antigravity CLI に共通の単一の Go バイナリへ移し、差分の一致を確かめてから Python のガードを退役させる

## コンテキスト

同じガードを 3 つのツールに配線している（`scripts/agent-harness/AGENTS.md:5`）。Claude Code（`.claude/settings.json:57-94`）と Codex（`.codex/hooks.json:9-47`）は Python のガード（`guard_protected_paths.py`・`guard_push_commands.py`・`post_edit_checks.py`・`harness_selfcheck.py`。入力の解析は `hook_payload.py`）を呼ぶ。Antigravity CLI（以下 agy）だけは、この作業ツリーで今日足した Go のバイナリ `cmd/nayutar-harness` を起動スクリプト `scripts/agent-harness/nayutar-harness` 経由で呼ぶ（`.agents/hooks.json`）。Go の側は、規則を `internal/agentharness/policy` に、agy の入出力を `internal/agentharness/agy` に置き、実環境に触れるのは `cmd/nayutar-harness/main.go` だけである（`core/boundaries_test.go:880` の許可リスト）。両者の判定は差分試験で同じに保っている。

ユーザーは、ハーネスの次の段階として、ハーネスを Python ではなく Go で書くよう指示した。本 ADR はこの指示を記録し、Claude Code と Codex を含めて Go に移す順序と、Python を退役させる条件を決める。

2026-11-28 に手元（Go 1.27.3）で確かめた現状は次のとおりである（命令と出力は根拠の節）。

- **差分試験の範囲。** `TestGoPolicyMatchesPythonGuards` は 1,799 件を両方にかけ、両方拒否 977 件、両方許可 820 件、不一致 0 件、記録済みの例外 2 件だった。`TestPostEditMatchesPython` は 52 件が一致した。ただし比べ方は片寄っている。Python には Claude Code の形の `Write` と `Bash` だけを渡し（`cmd/nayutar-harness/differential_test.go:111-149`）、Go には agy の形の `write_file` と `run_command` を渡す（同 163-187 行）。比べるのは編集前とシェルの検査では許可か拒否かだけである。`MultiEdit`・`NotebookEdit`・Codex の `apply_patch`・リストで渡る `command`、Claude Code と Codex への返答の形、拒否の文面は比べていない（文面は 5 件を抜き出して比べ、すべて一致した）。
- **Go の規則に自前の試験が無い。** `internal/agentharness/policy` は `[no test files]` で、規則は `python3` が無ければ失敗する差分試験（同 267-270 行）からしか試験されていない。事例集 `testdata/mined_corpus.json` はシェル 326 件と編集 76 件で、402 件のうち 391 件は `scripts/tests/test-agent-harness.py`（688 件が通る）に同じ文字列がある。
- **参照実装の判定がインタプリタの版で変わる。** 記録済みの例外 2 件は、循環するシンボリックリンク越しの編集である。Python のガードは解決の失敗を拒否にするつもりで書かれている（`guard_protected_paths.py:901-904`）。実際には、同じ入力に Python 3.12.15 は拒否（終了コード 2）を、3.13.3・3.14.4・3.15.2 は許可（終了コード 0）を返した。Go はリンクを 40 回たどると拒否する（`internal/agentharness/policy/env.go:107-108`）。フックが呼ぶ `python3` は PATH の先頭にあるもので、この機械では pyenv の 3.13.3、`/usr/bin/python3` は 3.14.4 である。CI の `agent-harness` ジョブと `Go core` ジョブは Python を用意せず、ランナーにある `python3` を使う（`.github/workflows/ci.yml:82-98`・`154-210`）。その版は確かめていない。
- **その他の食い違い。** `spec/lakefile.lean` がある、または `spec/comparator.json` が無い異常なリポジトリでは、Python は許可し、Go（`core.ProtectedModelClosure`）は fail-closed で拒否する（`TestDegenerateSpecProjectsFailClosed`、同 322-354 行）。見張っていないツール名は、Python は許可し（`hook_payload.py:121-122`、`guard_push_commands.py:1210`）、Go の agy アダプタは拒否する（`cmd/nayutar-harness/main_test.go:48-49`）。入力の形が違うので、この差は今の差分試験には出ない。
- **閉包の解析器。** Go のフックは cpt（`cmd/check-protected-theorems`）と同じ `core.ProtectedModelClosure`（`core/theoremguard.go:79`）を呼ぶ（`cmd/nayutar-harness/main.go:58`）。Python は別の解析器（`guard_protected_paths.py:448` の `lean_imports` と 591 行の `protected_model_closure`）を持つ。[[0049]] は、この 2 つが同じ所で同じように誤ることを示した。差分試験が示すのは両者が等しいことであり、正しいことではない。
- **返答の契約は 3 つとも違う。** Claude Code と Codex は `tool_name`・`tool_input` を渡す。パスの検査と編集後の検査は終了コード 2 と標準エラーで止め（`guard_protected_paths.py:954-967`、`post_edit_checks.py:127-136`）、シェルの検査は `hookSpecificOutput.permissionDecision` を `deny` にした JSON を終了コード 0 で出す（`guard_push_commands.py:152-159`・`1223-1231`）。止めないときは何も出さずに 0 で終わる。Codex は `apply_patch` のパッチ本文を `tool_input.command` に入れ（`hook_payload.py:165-179`）、シェルのツール名に `shell` もある（`guard_push_commands.py:32`）。agy は `toolCall.name`・`toolCall.args` を渡し、`decision` の JSON を受け取る。止めないときの値は `ask` である（`internal/agentharness/agy/agy.go:30-33`。`allow` は自動で承認してしまう）。agy の PostToolUse の返答は `{}` だけなので（同 176-179 行）、編集後の検査の失敗はエージェントに届かない。
- **起動スクリプト。** `go.mod`・`cmd/nayutar-harness`・`internal/agentharness`・`core/*.go` のどれかがバイナリより新しければビルドし（`scripts/agent-harness/nayutar-harness:23-37`）、失敗したら agy の拒否を返す（同 10-18 行）。知っているのは agy の契約だけである（同 8 行）。所要時間は、起動スクリプト経由で 9〜31 ms、ビルドは温まったキャッシュで 0.32 秒、空のキャッシュで 5.36 秒だった。Claude Code と Codex の PreToolUse の時間上限は 10 秒である（`.claude/settings.json:70・81`、`.codex/hooks.json:23・34`）。
- **確かめていないこと。** agy の中での実際の往復。agy の編集ツール名のうち `replace_file_content`・`multi_replace_file_content` と、各ツールのパスの引数名（`internal/agentharness/agy/agy.go:15-28`。根拠は手元の文書とユーザーの別リポジトリだけである）。

制約は次のとおりである。

- ハーネスは [[0021]] 決定 1 の「判定を走らせる側」である。`.github/CODEOWNERS:4-13` は `scripts/agent-harness/`・`.claude/settings.json`・`.codex/hooks.json`・`core/theoremguard.go` などを所有者に割り当てるが、`cmd/nayutar-harness/`・`internal/agentharness/`・`.agents/hooks.json` は割り当てていない。
- Python のファイルを消すことは局所的な変更ではない。cpt のガード検査は Python のソースを名前で読み（`core/theoremguard.go:289-346`）、無ければ失敗する。`core/theoremguard_test.go` の `TestGoAndPythonClosureParityAndGuardEnforcement`（651 行から）は `python3` を呼ぶ（737・756 行）。CI の `agent-harness` ジョブは Python の試験と自己検査を走らせ（`ci.yml:94-98`）、`core/ci_test.go:51-60` がその 2 行を固定している。
- `ci.yml` のジョブ名は必須チェックなので変えない（[[0021]] 決定 5、[[0043]] 決定 1）。
- [[0042]] の決定 2〜4（フックでの動的な閉包、解析に失敗したときの fail-closed、`Proofs/`・`Drt/`・未 import の下書きを編集できること）は保つ。
- このリポジトリの言語は Go のモジュール（`go 1.27.3`）と `spec/` の Lean である。Python を使うのは、ハーネスと、CI で走らない `scripts/review/` の 2 本だけである。

## 決定

**ハーネスを、1 つのポリシーと、ツールごとの薄いアダプタを持つ単一の Go バイナリ `cmd/nayutar-harness` にまとめる。Python のガードは、次の 4 つの手順を順に踏み、決定 3 の条件がすべて揃ったときに限り退役させる。**

1. **到達点。**
   - `cmd/nayutar-harness` は `claude-hook`・`codex-hook`・`agy-hook` の 3 つのサブコマンドを持ち、それぞれが `session-start`・`pre-edit`・`pre-shell`・`post-edit` に答える。規則は `internal/agentharness/policy` にだけ置き、アダプタは入力の読み取りと返答の組み立てだけをする（今の `internal/agentharness/agy` と同じ分け方）。
   - 自己検査（`harness_selfcheck.py`）も Go に移す。3 つのツールの配線をすべて検査し（今は `harness_selfcheck.py` が agy の配線を見ない。`scripts/agent-harness/AGENTS.md:15`）、deny と CODEOWNERS の被覆の検査は `core/theoremguard.go` の既存の検査（416 行の `checkClaudeSettingsProtection`、493 行の `checkCodeownersProtection`）を使い、3 つ目の実装を作らない。各ツールの `session-start` はこの自己検査を呼び、結果をそのツールの契約で返す。
   - フックの経路にもハーネスの試験にも Python を置かない。確かめ方：`git grep -n python3 -- '*.go' .claude/settings.json .codex/hooks.json .agents/hooks.json .github/workflows/` が何も出さず、`python3` の無い PATH で `go test ./...` が通る。
   - 実環境に触れるのは `cmd/nayutar-harness/main.go` だけ、という今の境界の規則（`core/boundaries_test.go`）をそのまま使う。

2. **手順。** 各手順は確認で終わり、確認が通るまで次の手順に進まない。
   - **手順 1：Claude Code と Codex のアダプタを足し、Python と同じ返答を返すことを示す。** 差分試験を広げ、同じ呼び出しを、Python のガードにはそのまま、Go にはそのツールのアダプタ経由で渡す。比べるのは許可か拒否かに加えて、契約の上の返答全体である。終了コード、標準出力の JSON の各欄、拒否の文面と標準エラーを比べる。入力の形は、Claude Code の `Write`・`Edit`・`MultiEdit`（`edits[].file_path` を含む）・`NotebookEdit`（`notebook_path`）・`Bash`、Codex の `apply_patch`（`command` が文字列のときとリストのとき、Add・Update・Delete・Move to、複数ファイル）・`Bash`・`shell`（`command` がリストのとき）、および読めない入力と見張っていないツール名を含める。起動スクリプトにも `claude-hook` と `codex-hook` を教え、ビルドや実行に失敗したときにそのツールの契約での拒否を返させる（`pre-edit` は終了コード 2 と標準エラー、`pre-shell` は今の Python が読めない入力に返すのと同じ拒否の JSON、`post-edit` は終了コード 2 と標準エラー、`session-start` は `agent_harness_selfcheck_FAILED`）。ビルドできないソースと `go` の無い PATH で起動スクリプトを走らせる試験を足す。確認：不一致 0 件。不一致が出たら、決定 4 の例外として扱う側を決めて記録するか、どちらかを直す。
   - **手順 2：Python の試験と自己検査を Go に移す。** `scripts/tests/test-agent-harness.py` の事例のうち、事例集で覆われていないもの（自己検査、`.claude/settings.json` の検査、`MultiEdit` や `apply_patch` の解析など）を Go の試験にする。`internal/agentharness/policy` に、`python3` を要しない自前の試験を持たせる。確認：`python3` の無い PATH で `go test ./cmd/nayutar-harness ./internal/agentharness/...` が通る。実リポジトリと、Python の自己検査の試験が作る壊れた配置のそれぞれで、Go と Python の自己検査が同じ指摘を返す。Python の試験の名前の全件を、移した Go の試験、事例集の事例、移さない理由のどれかに対応させた表を、その変更に添える。
   - **手順 3：Claude Code と Codex の配線を Go に切り替える。** 前提として、`.github/CODEOWNERS` に `/cmd/nayutar-harness/`・`/internal/agentharness/`・`/.agents/hooks.json` を足し、これらを [[0021]] 決定 1 の「判定を走らせる側」に加える。切り替えは、`.claude/settings.json` の `hooks` と `.codex/hooks.json` だけを変える単独の変更とし、規則・deny の一覧・試験の変更を混ぜない。これらは信頼の根の設定なので、エージェントは差分を用意するだけで、ユーザーが確かめて適用する（[[0042]] が代替案の検討で、`.claude/settings.json` をエージェントに自動で書き換えさせないとしたのと同じ扱い）。Codex で `/hooks` の承認をやり直す必要があれば、ユーザーが行う。空のキャッシュでのビルドが PreToolUse の 10 秒の上限に近いので、`session-start` で先にビルドさせ、上限はそのとき測ったビルド時間を下回らないように決める。Python のガードはこの時点では消さず、CI の差分試験も走らせ続ける。戻すときはこの 1 つの変更を取り消せばよい。確認：Claude Code と Codex のそれぞれで、`session-start` が自己検査の成功を表示し、ユーザーが実際のセッションで拒否と通過を 1 回ずつ確かめる（拒否には、無くても困らず、作られても害の無い `.env.harness-probe` への編集と `touch .env.harness-probe` を使う。今の Go の規則はどちらも拒否する）。
   - **手順 4：Python を退役させる。** `scripts/agent-harness/` の `*.py` と `scripts/tests/test-agent-harness.py` を消す。`ci.yml` の `agent-harness` ジョブは、ジョブ ID と名前（`Agent harness (guards and self-check)`）を保ったまま、手順を Go の試験と Go の自己検査に置き換え、`core/ci_test.go:51-60` を合わせる。cpt のガード検査（`core/theoremguard.go:289-346`）は、Python のソースの文字列を探す代わりに、閉包の各モデルについて Go のポリシーの編集とシェルの判定を呼び、拒否されることを確かめる形にする。`core/theoremguard_test.go` から `python3` の呼び出しを除く。差分の事例集は、決定 5 のとおり期待値つきの固定データにする。`AGENTS.md` と `scripts/agent-harness/AGENTS.md` を新しい構成に合わせる。確認：決定 1 の到達点の確かめ方が通り、cpt と `go test ./...` が通る。

3. **退役（手順 4）の条件。** 次のすべてが成り立つときに限り、手順 4 の変更を入れる。成り立ったことは、手順 4 の変更の説明に記録する（期間、ツールごとのセッション数、確かめた拒否、agy の版）。
   - (a) 手順 1 で広げた差分試験が、Python を消す直前のコミットで、手元と CI の両方で不一致 0 件である。
   - (b) 記録済みの例外のすべてに、どちらの側を正とするかと、その理由が書かれている。書く場所は決定 5 の固定データである。いま分かっている例外の扱いは決定 4 に決める。
   - (c) ユーザーが agy の実際のセッションで、`.env.harness-probe` への編集と `touch .env.harness-probe` が拒否されることを確かめている。そのとき agy が渡したツール名と引数名を記録し、`agy.go:15-28` の名前と違えば、アダプタと試験を直してから退役させる。
   - (d) 手順 3 の切り替えのあと、誤った拒否で作業が止まった事例が 0 件のまま、次の量を使っている。**提案**：切り替えから 7 日以上、かつ Claude Code で 10 セッション以上、Codex で 3 セッション以上。誤った拒否とは、規則が通すべき呼び出し（固定データか Python が許可とするもの）を拒否し、ユーザーの手当てが要ったものをいう。誤った拒否か、誤って通した事例が見つかったら、直して事例を固定データに足し、数え直す。ビルドの失敗による締め出し（決定 9）は誤った拒否に数えず、別に記録する。この量は提案であり、ユーザーは受理のときに変えてよい。

4. **いま分かっている例外は、どれも Go の側を正とする。**
   - 循環するシンボリックリンク：拒否が正。Python のガード自身が解決の失敗を拒否にするつもりで書かれており（`guard_protected_paths.py:901-904`）、3.13 以降の Python がそれを果たさないだけである。
   - `spec/lakefile.lean` がある、または `spec/comparator.json` が無いリポジトリ：fail-closed の拒否が正。閉包を決められないときは止める、という [[0042]] 決定 2 に合う。[[0021]] は `spec/lakefile.lean` を置かない前提を Go の試験で確かめている。
   - 見張っていないツール名がアダプタに届いたとき：拒否が正。3 つのアダプタすべてで拒否する。Python のように通すと、フックの `matcher` に合う新しいツール名が黙って素通りする。

5. **差分の事例集を、期待値つきの固定データにする。** Python と Go が両方ある最後のコミットで、Go からではなく Python の参照実装から、事例ごと・アダプタごとに、判定・終了コード・返答を書き出す。例外の事例は決定 4 の正の値と理由を持つ。差分試験はそれ以後、Go をこの固定データと比べる。固定データの期待値を変える変更は規則の変更として扱い、`cmd/nayutar-harness/` の CODEOWNERS によるレビューを受ける。

6. **[[0049]] との関係。** 2 つの解析器が並んでいるあいだ（手順 1〜3）、[[0049]] が有効なら、その「Lean ＝ Go ＝ Python」の照合が、本 ADR の各手順の変更にもそのまま効く。手順 4 のあと、照合は「Lean ＝ Go」に縮む。Go の側は `core.ProtectedModelClosure` で、cpt とフックが同じ関数を呼ぶので、フックの閉包と cpt の閉包は作りの上で一致する。[[0049]] の決定は本 ADR では変えない。

7. **Go の外に残すもの。**
   - POSIX の起動スクリプト `scripts/agent-harness/nayutar-harness`。Go のビルドや実行が失敗したことを、失敗した Go 自身は報告できないからである。役目は、リポジトリを見つける、鮮度を見る、ビルドする、実行する、失敗したらそのツールの契約で拒否を返す、の 5 つに限り、規則を持たせない。
   - 3 つの配線ファイル（`.claude/settings.json` の `hooks`、`.codex/hooks.json`、`.agents/hooks.json`）と、`.agents/hooks.json` の `|| echo` による拒否の予備。これらはツールの設定であり、Go の自己検査が形を検査する。
   - `.claude/settings.json` の `permissions.deny`（いま `Edit` 29 件、`Bash` 16 件）。これはフックとは別に Claude Code 自身が評価する設定で、[[0021]] 決定 3 の多層防御の 1 層である。コードではないので Go に移さず、Go の自己検査と cpt がその被覆を検査する（[[0042]]）。

8. **引き継ぐ fail-closed の規則。**
   - 読めない入力、欠けた欄、未知のサブコマンドは、`pre-*` では拒否、`post-edit` では失敗の表示、`session-start` では `agent_harness_selfcheck_FAILED` にする。
   - 未知のツール名は拒否する（決定 4）。
   - 閉包を決められないときは、`spec/Nayutar/*.lean`（`Proofs/`・`Drt/` を除く）の編集を止める（[[0042]] 決定 2）。
   - シンボリックリンクを解決できないパスへの編集は拒否する。
   - Go の panic は拒否にする（`cmd/nayutar-harness/main.go:104-108`）。
   - 起動スクリプトは、リポジトリが見つからない、`go` が無い、ビルドに失敗した、バイナリが 0 以外で終わった、のどれでも、そのツールの契約での拒否を返す。Python にも、前にビルドしたバイナリにも逃がさない。
   - 止めないときの返答は、Claude Code と Codex では今の Python と同じく何も出さずに終了コード 0、agy では `ask` とし、どのアダプタも `allow` を返さない。
   - `.claude/settings.json` の `"onFailure": "block"`（71・82 行）は残す。
   - 編集後の検査は編集を取り消せない。agy では失敗がエージェントに届かないことも、そのまま引き継ぐ。

9. **壊れたハーネスがすべてを拒否したときの戻し方。** 起動スクリプトが見張るファイル（`go.mod`、`cmd/nayutar-harness/`、`internal/agentharness/`、`core/*.go`）をビルドできない状態にすると、次の呼び出しから `pre-*` がすべて拒否される。エージェントはそれを自分では直せない。直すための編集も拒否されるからである。エージェントは迂回せず、拒否の文面をユーザーに渡す。ユーザーは、エージェントの外の自分の端末で `go build -o /dev/null ./cmd/nayutar-harness` を走らせて原因を見て、作業ツリーの変更を直すか取り消す。次の呼び出しで起動スクリプトがビルドし直す。手順 4 より前なら、手順 3 の変更を取り消して Python に戻すこともできる。手順 4 のあとは、ビルドを直すほかに道は無い。

## 根拠（調査結果・出典）

すべて 2026-11-28 に、手元の Linux（Go 1.27.3）で確かめた。手元の機械は他の処理と共有しており、時間の値はばらつく。

- **試験の再実行。** 1 つ目の命令の出力は、結果の行だけを抜き出した。

  ```
  $ go test -count=1 -v -run 'TestGoPolicyMatchesPythonGuards|TestPostEditMatchesPython|TestDegenerateSpecProjectsFailClosed' ./cmd/nayutar-harness
  differential_test.go:316: differential cases: 1799 (both deny 977, both allow 820, mismatches 0, documented symlink-loop exceptions 2)
  --- PASS: TestGoPolicyMatchesPythonGuards (18.55s)
  --- PASS: TestDegenerateSpecProjectsFailClosed (0.80s)
  differential_test.go:449: post-edit cases: 52
  --- PASS: TestPostEditMatchesPython (0.57s)
  $ go test -count=1 ./cmd/nayutar-harness ./internal/agentharness/... ./core/
  ok   github.com/Kaikei-e/Nayutar/cmd/nayutar-harness  17.205s
  ok   github.com/Kaikei-e/Nayutar/internal/agentharness/agy  0.003s
  ?    github.com/Kaikei-e/Nayutar/internal/agentharness/policy  [no test files]
  ok   github.com/Kaikei-e/Nayutar/core  4.632s
  $ python3 scripts/tests/test-agent-harness.py
  688 passed, 0 failed
  $ python3 scripts/agent-harness/harness_selfcheck.py
  agent_harness_selfcheck: OK (claude_hooks=4, codex_hooks=4, rules=1, codex_skills=3, nested_instructions=16)
  ```

- **循環するシンボリックリンクとインタプリタの版。** scratch に差分試験の `specTree` と同じ形の `spec/` の配置（主張・`Fixture/Register.lean`・`Store.lean`・`Base.lean`）と `links/loop-a → loop-b → loop-a` を作り、`guard_protected_paths.py` に `{"tool_name":"Write","tool_input":{"file_path":"links/loop-a"}}` と `links/loop-a/x` を渡した（`env -i` で HOME・PATH・`KISAGE_HOST_CONFIG` だけを与え、作業ディレクトリはその配置のルート）。

  | インタプリタ | `links/loop-a` | `links/loop-a/x` |
  | --- | --- | --- |
  | Python 3.12.15 | 終了コード 2（`target path could not be safely resolved.`） | 同じ |
  | Python 3.13.3（pyenv。この機械の `python3`） | 終了コード 0 | 同じ |
  | Python 3.14.4（`/usr/bin/python3`） | 終了コード 0 | 同じ |
  | Python 3.15.2 | 終了コード 0 | 同じ |

  `differential_test.go:256-258` のコメント（3.12 までは例外を投げ、3.13 からはパスを返す）と合う。

- **拒否の文面。** `spec/Nayutar/Store.lean`・`.env`・`config/x.yaml` への編集と、`git push`・`lake update` について、Python の標準エラー（パス）または `permissionDecisionReason`（シェル）と、起動スクリプト経由の Go の `reason` を比べ、5 件とも同じ文字列だった。差分試験はこの文面を比べていない。
- **事例集の出所。** `mined_corpus.json` の 402 件のうち 391 件が、`scripts/tests/test-agent-harness.py` に同じ文字列として現れた（Python で全件を探した）。
- **所要時間。** 各 10 回。起動スクリプト経由の `agy-hook pre-shell`（`git status`）は 9〜30 ms、`pre-edit`（`spec/Nayutar/Store.lean`）は 15〜31 ms。scratch にビルドしたバイナリを直接呼ぶと 7〜18 ms。同じ呼び出しを Python のガードにかけると、PATH の `python3`（pyenv の shim を経由）で 119〜456 ms、3.13.3 のインタプリタを直接呼んで 40〜209 ms だった。ビルドは `go build -o <scratch> ./cmd/nayutar-harness` が、温まった `GOCACHE` で 0.32 秒、空の `GOCACHE` で 5.36 秒だった。計測の前に、`.bin/` のバイナリがソースより新しく、起動スクリプトがビルドしないことを `find ... -newer` で確かめた。
- **依存。** `go list -deps ./cmd/nayutar-harness` が出すモジュール内のパッケージは `core`・`internal/agentharness/agy`・`internal/agentharness/policy`・`cmd/nayutar-harness` だけで、ほかは標準ライブラリだった。外部のモジュールを足さずに済む。
- **確かめに使う拒否の事例。** 起動スクリプトに `write_file` で `.env.harness-probe`、`run_command` で `touch .env.harness-probe` を渡すと、どちらも `deny` だった（`.env` の規則と、シェルの保護パス書き換えの規則）。
- **境界の試験。** `core/boundaries_test.go` は、モジュールの全 Go ファイルを走査し（入れ子の `go.mod` の下は走査しないことを `TestWalkGoFilesCoversTheWholeModule`、1355-1377 行が固定している）、実環境に触れてよいファイルを許可リスト（873-899 行）に限る。`internal/agentharness/policy` は許可リストに無く、`Env` を通してしか外に触れない（`internal/agentharness/policy/env.go:1-37`）。
- **Python に依存する箇所。** `git grep` で `guard_protected_paths`・`guard_push_commands`・`post_edit_checks`・`harness_selfcheck`・`hook_payload`・`test-agent-harness` を探すと、`docs/` の外では、3 つの配線ファイル、`AGENTS.md`、`scripts/agent-harness/`、`scripts/tests/test-agent-harness.py`、`.github/workflows/ci.yml`、`core/ci_test.go`、`core/theoremguard.go`、`core/theoremguard_test.go`、`cmd/nayutar-harness/`、`internal/agentharness/policy/postedit.go` に現れた（`.agents/hooks.json` と `cmd/nayutar-harness/main.go` は `agent_harness_selfcheck_FAILED` の文字列で当たった）。追跡中の `*.py` は、ハーネスの 5 本と試験 1 本のほかに `scripts/review/` の 2 本で、ワークフローが `python3` を直接呼ぶのは `ci.yml:95・98` だけだった（`go test` が中で呼ぶものを除く）。
- **確かめていないこと。**
  - agy の中での実際の往復と、agy のツール名・引数名（決定 3 (c) で確かめる）。
  - CI のランナーにある `python3` の版。
  - Claude Code と Codex のフックの契約の文書。本 ADR は、今の Python のガードが返す形をそのまま写すことを決めるだけで、契約について新しい主張をしない。`"onFailure": "block"` の正確な意味も文書では確かめていない。
  - Codex が `.codex/hooks.json` の変更のあとに `/hooks` の承認をやり直させるか。
  - 古い `go` が PATH にあり、フックの時点で toolchain の取得が起きたときの所要時間。
  - 688 件の Python の試験のうち、事例集で覆われている件数（事例の文字列の出所は数えたが、試験の件数としては数えていない）。

## 検討した代替案

- **Claude Code と Codex は Python、agy は Go のまま並べ続け、差分試験で等しく保つ。** フックの時点で Go のビルドが要らず、独立した 2 つの実装が残る。しかし規則を変えるたびに両方を変える（`scripts/agent-harness/AGENTS.md:16`）。[[0049]] の照合の相手も 2 つ要る。参照実装の判定はインタプリタの版で変わることを実測した。しかも差分試験が示すのは等しいことだけで、[[0049]] が示したとおり、閉包については 2 つが同じ誤りを持っていた。独立性の得は見かけほど大きくなく、二重の保守の費用は続く。ユーザーの指示にも合わない。
- **agy のアダプタを Python に足し、Go をやめる。** 実装が 1 つになり、688 件の試験がそのまま使える。しかしフックの閉包は cpt と別の解析器のまま残り、[[0049]] の照合の相手も Go と Python の 2 つのまま減らない。判定がインタプリタの版で変わる問題も残る。Python には `core/boundaries_test.go` に当たる、規則を純粋に保つ検査が無い。ユーザーの指示にも反する。
- **Go の入口から Python のポリシーを呼ぶ。** 規則は Python の 1 つで済み、アダプタだけを Go で書ける。しかしフックの経路に Go と Python の 2 つの実行環境が要り、Python の起動の時間（手元で 40〜456 ms）にプロセス起動が上乗せされる。インタプリタの版の問題も、閉包の二重実装も残る。Go に移す得がほとんど無い。
- **ハーネスを別の Go モジュールにする。** ハーネスの依存を本体から切り離せる。しかし入れ子のモジュールは `core/boundaries_test.go` の走査からも、CI の `go test ./...`・`go vet ./...`・govulncheck の `./...` からも外れ、別の手順が要る。`core.ProtectedModelClosure` を使うには本体のモジュールを `replace` で取り込むか、閉包の解析を写すことになり、後者は [[0049]] が問題にした二重実装に戻る。今のバイナリは標準ライブラリとモジュール内のパッケージにしか依存しないので、切り離す得も無い。
- **3 つのツールを今すぐ切り替え、同じ変更で Python を消す。** 移行が最短になる。しかし Claude Code と Codex の入力の形（`MultiEdit`・`NotebookEdit`・`apply_patch`・リストの `command`）と返答の契約は、まだ一度も Python と比べていない。比べる前に参照実装を消すと、食い違いを見つける手段が無くなる。戻す先も無くなり、agy の実際の往復も確かめていない。信頼の根の設定とコードと CI を 1 つの変更で変えると、レビューも難しい。
- **フックからは Python を外し、Python は試験の参照としてだけ残し続ける。** 独立した参照が試験に残る。しかし規則を変えるたびに 2 つ書く費用は、並べ続ける案と変わらない。CI も `python3` を要し続ける。参照の値は決定 5 の固定データに写して残し、それ以後の規則の正しさは、その規則の Go の試験と、閉包については [[0049]] の Lean との照合に任せる。
- **ビルドに失敗したら、前にビルドできたバイナリで判定を続ける。** 決定 9 の締め出しが起きない。しかし判定している規則と作業ツリーの規則が黙って食い違い、固定データと差分試験が確かめているのは作業ツリーの側なので、何が効いているかが見えなくなる。今の起動スクリプトの規則（失敗したら拒否）を引き継ぎ、締め出しが続くようなら別の ADR で見直す。

## 影響とトレードオフ

- **得るもの：**
  - 規則の実装が 1 つになる。ガードを変えるときに Python と Go の両方を変える必要が無くなる。
  - フックの閉包と cpt の閉包が同じ関数になり、[[0049]] の照合は「Lean ＝ Go」の 1 本で済む。
  - 判定がインタプリタの版に左右されなくなる。循環するリンクの扱いは、どの機械でも拒否になる。
  - 3 つのツールの配線を 1 つの自己検査が見る。agy の配線も、Claude Code と Codex の配線と同じ検査を受ける。
  - 規則は `core/boundaries_test.go` の検査の下で純粋なまま保たれる。フック 1 回の所要時間は、手元の計測で Python の 40〜456 ms から 7〜31 ms に下がる。
- **失うもの：**
  - 独立した参照実装。手順 4 のあと、新しい規則には実装が 1 つしか無く、固定データが覆うのは固定した時点の事例だけである。閉包については [[0049]] の Lean との照合が独立の判定として残るが、シェルの検査とパスの規則には残らない。
  - フックが Go の toolchain（1.27.3 以上）とビルドを要する。`go` の無い機械では、このリポジトリのすべての `pre-*` が拒否される。リポジトリの作業自体が Go を要するとはいえ、`python3` より前提が重い。空のキャッシュでのビルドは 5.36 秒で、10 秒の上限に近い。
  - 締め出しの範囲が広がる。今は `scripts/agent-harness/*.py` を壊したときだけだったが、移行後は `go.mod`・`cmd/nayutar-harness/`・`internal/agentharness/`・`core/*.go` のどれかが編集の途中でビルドできなくなるだけで、エージェントは自分では戻れない（決定 9）。
  - 手順 1〜3 のあいだは、規則の変更を Python と Go の両方に入れる費用がまだ続く。
- **引き受けるリスク：**
  - 作業ツリーのソースが、次の呼び出しの判定になる。エージェントは、規則のソースを書き換えて自分のガードを弱められる。これは今の Python も同じで、守りは [[0021]] の CODEOWNERS とルールセットによる PR の時点のレビューである。手順 3 の前提で、Go のハーネスのパスもこの守りに入れる。
  - 固定データは Python の値を写すので、Python の誤りも写す。固定データが示すのは移行の前と同じことであり、正しいことではない。誤りを直すときは、固定データを変える規則の変更として扱う。
  - アダプタは今の Python の返答を写す。Claude Code や Codex が契約を変えたら、両方が同じように壊れ、差分試験では見つからない。実際のセッションで使う期間を退役の条件 (d) に置いたのはこのためである。
  - agy のツール名と引数名は、決定 3 (c) までは確かめていない。名前が違えば、その編集はアダプタで未知のツールとして拒否されるか、`matcher` に合わずにフックを通らない。後者は止まらないまま気づけない。
  - 古い `go` が PATH にあると、フックの時点で toolchain の取得が起き、時間の上限を超えて拒否になるおそれがある（測っていない）。
- **今後の検証ゲート：**
  - 各手順の確認（決定 2）と、退役の条件（決定 3）。
  - 次のどれかが起きたら、別の ADR で見直す。(1) 退役の条件 (d) の期間に、ビルドの失敗による締め出しが 2 回以上起きたとき（ビルドに失敗したときの規則を見直す）。(2) 実際の使用で、空のキャッシュのビルドが時間の上限を超えたとき。(3) いずれかのツールがフックの契約を変えたとき。

## 関連ADR

- [[0021]]：信頼の根、CODEOWNERS、ルールセットの必須チェックを定めた ADR。本 ADR は、決定 1 の「判定を走らせる側」に `cmd/nayutar-harness/`・`internal/agentharness/`・`.agents/hooks.json` を加え、`ci.yml` の `agent-harness` ジョブの名前を保つ。DocDag には部分的な変更を表す辺が無いので `depends-on` でつなぎ、変える箇所を本文に書いた。
- [[0042]]：閉包にもとづく保護と、cpt がハーネスの保護を検査することを定めた ADR。本 ADR は、手順 4 のあと、決定 1 の 1 つ目の検査の対象を Python のガードから Go のポリシーに移し、決定 2 のフックでの閉包の計算を Go だけにする。決定 2〜4 の中身は変えない。`depends-on` でつないだ理由は [[0021]] と同じである。
- [[0049]]：保護するモデルの閉包を Lean の import 解決で判定する ADR（proposed）。本 ADR は、その照合が Python の退役とともに「Lean ＝ Go」に縮むことだけを述べ、決定は変えない。
- [[0043]]：既存ワークフローのジョブ名を変えないと定めた ADR。手順 4 は `agent-harness` ジョブの中身だけを変える。
- [[0017]]：cpt と `lake comparator` を導入した ADR。
