---
title: エージェントハーネス本体・フック配線・CI ワークフローをローカル保護対象に加え、自動再ビルドをユーザー記録のソースマニフェスト検証に限定する
status: accepted
date: 2026-12-13
depends-on: ["0021", "0042", "0087"]
---

# 0130: エージェントハーネス本体・フック配線・CI ワークフローをローカル保護対象に加え、自動再ビルドをユーザー記録のソースマニフェスト検証に限定する

## コンテキスト

[[0021]] は、定理主張の保護や検証ゲートの意味を決めるファイル群を「信頼の根」として定め、`.github/CODEOWNERS` と `main` ブランチのルールセットでサーバ側を保護したうえで、エージェントハーネス（ファイル編集ガード・シェル検査・`.claude/settings.json` の `permissions.deny`）によるローカル保護を `spec/Nayutar/Fixture*` と Lean ビルド設定まで広げた。さらに [[0042]] は、`Statements` から推移的に import される製品 Lean モデルを Go・Python ガード・`permissions.deny`・`CODEOWNERS` の 3 層で同期保護する不変条件を確立し、[[0087]] は Go 単一バイナリ（`cmd/nayutar-harness`）への移行手順 1〜2 として、完全一致の配線検査と「鮮度を判定できないとき・ファイル削除時も古いバイナリを再利用せず再ビルドする」起動スクリプト（`scripts/agent-harness/nayutar-harness`）の規則を定めた。

しかし 2026-12-13 のレビューと現行コードの照合により、**ローカルのガード自身が自己保護を持たず、かつ作業ツリーのソースから無条件に自動再ビルドされる** という構造的な欠陥が確認された。

1. **ガード本体・フック配線・CI ゲートがローカル保護集合に入っていない。**
   - `internal/agentharness/policy/paths.go:9-32, 162-213`・`shell.go:37-53, 248-342` および対応する Python ガード（`scripts/agent-harness/guard_protected_paths.py:93-113, 863-924`・`guard_push_commands.py:501-599`）が保護するのは `spec/` 配下、`.git/`、秘密鍵・`.env`、`secrets/`、kisage 信頼境界、および許可外 YAML のみである。
   - `.claude/settings.json:3-49` の `permissions.deny` にも、ハーネス実装（`internal/agentharness/`・`cmd/nayutar-harness/`・`scripts/agent-harness/`）、フック配線自身（`.claude/settings.json`・`.codex/hooks.json`・`.agents/hooks.json`）、`.github/workflows/`・`.github/CODEOWNERS`、および定理保護検査とその試験（`core/theoremguard.go`・`core/theoremguard_test.go`・`core/ci_test.go`・`cmd/check-protected-theorems/`・`scripts/tests/`）を拒否する規則がない。
2. **作業ツリーからの自動再ビルドにより、ガード弱体化が同一セッション内で即座に発効する。**
   - `scripts/agent-harness/nayutar-harness:45-61` は、バイナリより新しいファイルがあると判定した場合に `(cd "$root" && go build -o "$tmp" ./cmd/nayutar-harness)` を作業ツリー上で直接実行して `scripts/agent-harness/.bin/nayutar-harness` を差し替える。
   - さらに `cmd/nayutar-harness/main.go:18, 63` と `internal/agentharness/selfcheck/selfcheck.go:17, 846, 873` は `github.com/Kaikei-e/Nayutar/core` を直接 import しているため、たとえ `internal/agentharness/` を保護しても、`core/theoremguard.go`・`core/doc.go` の改変、未保護の `core/*.go`（例：`init()` を持つ新規ファイル）の追加、あるいはリポジトリ直下への `go.work` 配置や `go.mod` の `replace` 追加によって、再ビルド後のバイナリの挙動を乗っ取れる。
   - 鮮度判定自体も `find -newer` の mtime 比較に依存しており、mtime を維持した改変（`touch -r` 等）やビルド済みバイナリ `scripts/agent-harness/.bin/nayutar-harness` の直接書き換えを検知できない。
3. **既定 ADR との明示的な整合が必要である。**
   - 確定済みの [[0021]] 決定 3 は「`.github/workflows/` はローカルのガードでは止めない」と定めており、既存の試験（`internal/agentharness/policy/paths_test.go:192-195`・`scripts/tests/test-agent-harness.py:436-445`）も `.github/workflows/*.{yml,yaml}` と `.github/dependabot.yml` の編集許可を検証している。
   - 確定済みの [[0087]] 決定 3 は、`find -newer` と `core/` ディレクトリの mtime 監視による作業ツリーからの自動再ビルドを規定している。
   - [[0021]] 決定 5 のとおり保守者が 1 人の間は GitHub 上でコードオーナー承認を必須化できていないため、ローカルのガードが自分自身と CI ゲートを守れない状態は、自律実行するエージェントセッションに対して防御の最初の層を無力化する。

本 ADR は、[[0021]] 決定 3 および [[0087]] 決定 3 の既存本文を書き換えず、`depends-on` による条項単位の改定として、ローカル保護対象を信頼の根の執行層まで拡張し、自動再ビルドの信頼根拠をユーザー記録のソースマニフェスト検証へ切り替えることを決定する。

## 決定

> **注記（実装状況）**：本 ADR は採択（`accepted`）済みであり、決定 1〜4 すべて実装・検証済みである。メンテナ実行スクリプトによりメインツリーへ適用済みで、独立した 3 回のレビューラウンドおよび `H9`/`H11` 自己検査の通過を確認済みである（残存リスクと境界は「影響とトレードオフ」を参照）。

**エージェントハーネス自身・3 ツールのフック配線・CI ワークフローを含む信頼の根の執行層と試験をすべてローカル保護対象（ユーザー所有、エージェント編集禁止）とし、起動スクリプトの自動再ビルドは維持しつつも、ユーザー記録の SHA-256 ソースマニフェストと隔離ステージングビルドで検証できた内容だけをビルド・実行する。**

本決定は [[0021]] 決定 3（`.github/workflows/` をローカル保護から除外した条項）および [[0087]] 決定 3（`find -newer` による作業ツリー直接再ビルド）を以下のとおり条項単位で改定する。

### 1. ローカル保護対象に追加するパス集合（[[0021]] 決定 1 の執行層をローカルへ昇格し、同決定 3 を改定）

次の 4 群のパスを、既存の `spec/` 定理主張・モデル・ビルド設定と同等のユーザー所有保護対象とし、リポジトリルート（`repoRoots()`：現在の作業ツリーの git トップレベル・ハーネス自身の配置ルート、および `git` サブプロセスを用いずに `<root>/.git/worktrees/*/gitdir` と `commondir` から発見する同一リポジトリの全リンク済み worktree ルート）配下の字句パス（`lexical`）とシンボリックリンク解決先（`realpath`）の双方について編集を拒否する。

| 群 | 保護パス（リポジトリ相対） | 保護理由 |
| --- | --- | --- |
| A. ハーネス実装・起動・試験 | `internal/agentharness/`、`cmd/nayutar-harness/`、`scripts/agent-harness/`（`nayutar-harness`・`sources.sha256`・`.bin/`・Python ガード群・同ディレクトリの指示書を含む）、`scripts/tests/` | ガード規則・起動スクリプト・キャッシュ済みバイナリ・拒否試験の弱体化を止める |
| B. フック配線 | `.claude/settings.json`、`.claude/settings.local.json`、`.codex/hooks.json`、`.agents/hooks.json` | フックの解除・差し替え・`permissions.deny` の削除・ローカル設定による無効化を止める |
| C. CI・CODEOWNERS・Dependabot | `.github/`（`.github/workflows/`・`.github/CODEOWNERS`・`.github/dependabot.yml` および配下の全ファイル・サブディレクトリを含む） | [[0021]] 決定 3 を改定し、検証ゲート本体・必須チェック定義・所有者規則の弱体化をローカルでも止める |
| D. 定理保護検査・CI 形検査 | `core/theoremguard.go`、`core/theoremguard_test.go`、`core/theoremguard_fuzz_test.go`、`core/doc.go`、`core/ci_test.go`、`cmd/check-protected-theorems/` | ハーネスが import する `core` パッケージ本体（`doc.go`・`theoremguard.go`）と、定理保護・CI 不変条件を固定する試験の改ざんを止める |

- **適用層**：上記 4 群すべてを、以下の 3 層で漏れなく拒否する。
  1. ファイル編集ガード（Go `internal/agentharness/policy/paths.go` の `CheckEditPath`、Python `scripts/agent-harness/guard_protected_paths.py` の `check_target_path`）。評価順は YAML 禁止規則より前に置き、`.github/` 配下の `.yml`/`.yaml` も許可 YAML 例外ではなく本保護規則で拒否する（追跡済みリポジトリの YAML 整合を検査する `core/boundaries_test.go` の `TestHumanFacingSurfaceHasNoYAML` は変更しない）。
  2. シェル検査（Go `internal/agentharness/policy/shell.go` の `checkProtectedToken`・`checkProtectedDirToken`・`checkGitPathspec`・`textMentionsProtectedPath`、Python `scripts/agent-harness/guard_push_commands.py` の対応関数群）。リダイレクト、`sed -i`・`cp`・`mv`・`ln`・`rm`・`tee`・`rsync`・`curl -o`/`wget -O`・`go build -o`/`go test -o`、`tar -x`（`-C`/`--directory`）・`unzip`（`-d`）、保護パスを内包するディレクトリ（`.`・リポジトリ／worktree ルート・親ディレクトリ）への再帰 `rsync`/`cp -r`/`mv`、`git checkout`/`switch`/`restore`/`reset` による保護パス・`.`・`:/`・保護親ディレクトリの pathspec 上書き・`--source`/`-s` による保護パス復元（pathspec 無しの `--source` を含む）・`--detach`/`-d`・`-f`/`--force`・非ブランチリビジョン式（`~`/`^`/`@{`/`..`/`:`）や `git reset --hard <rev>` による作業ツリー書換（pathspec を伴わない通常のブランチ切替 `git checkout main`/`<branch>`/`-`・`git switch main`/`<branch>`/`-`、`git checkout -b`・`git switch -c`、および非保護パス限定の `git checkout --` / `git restore` は許可。ガードは `git` を呼ばずにブランチ名とコミット ID を区別しないため単独名の `git checkout <name>` は許可し、履歴統合コマンド群とあわせて残存リスク境界として「影響とトレードオフ」に明記する）、`git apply`・`git am`・`patch` の fail-closed（`git apply` の `--apply` を伴わない `--check`/`--stat`/`--numstat`/`--summary`、`git am` の `--show-current-patch`・`-h`/`--help`、`patch` の `--dry-run`/`--check`/`-C` は許可）、同一コマンド行の `$VAR` 代入展開、サブディレクトリへの `cd`・`git -C` 後の相対指定、およびインラインスクリプト・ヒアドキュメント内の言及をすべて拒否対象に含める。
  3. `.claude/settings.json` の `permissions.deny` に次の 15 規則を追加し、あわせて `.github/CODEOWNERS` に `/.claude/settings.local.json`・`/core/doc.go`・`/core/theoremguard_fuzz_test.go` を追加して全 4 群の所有者被覆を完結させる。
     - `Edit(internal/agentharness/**)`、`Edit(cmd/nayutar-harness/**)`、`Edit(scripts/agent-harness/**)`、`Edit(scripts/tests/**)`
     - `Edit(.claude/settings.json)`、`Edit(.claude/settings.local.json)`、`Edit(.codex/hooks.json)`、`Edit(.agents/hooks.json)`
     - `Edit(.github/**)`
     - `Edit(core/theoremguard.go)`、`Edit(core/theoremguard_test.go)`、`Edit(core/theoremguard_fuzz_test.go)`、`Edit(core/doc.go)`、`Edit(core/ci_test.go)`、`Edit(cmd/check-protected-theorems/**)`
- **検証方法**：
  - Go 単体試験（`internal/agentharness/policy/paths_test.go` の `TestCheckEditPath`・`TestCheckEditPathLinkedWorktrees`、`shell_test.go` の `TestCheckShellCommand`・`TestCheckShellCommandLinkedWorktrees`、`internal/agentharness/policy/testdata/shell_guard_bypass_corpus.json` の 4 群拒否・読み取り許可事例）および Python 試験（`scripts/tests/test-agent-harness.py`）に、4 群のすべてのファイル・配下パス・シンボリックリンク経由パス・リンク済み worktree 経路・シェル書き込み経路が拒否される事例を追加し、既存の `.github/workflows/*.{yml,yaml}`・`.github/dependabot.yml` 許可事例を拒否事例へ更新する。
  - `core/theoremguard_test.go` に `TestProtectedTrustRootCoversAllFourGroups` を追加し、4 群の代表 20 パス（群 A 7 件・群 B 4 件・群 C 3 件・群 D 6 件）すべてが `.github/CODEOWNERS`・`.claude/settings.json` `permissions.deny`・実 Python ガード（`guard_protected_paths.py`・`guard_push_commands.py`）で覆われていることを検証する。

### 2. ユーザーによる変更手順（エージェントからの引き渡し方式）

エージェントが 1 の保護パス（ハーネス不具合の修正、フック配線や `permissions.deny` の更新、CI ワークフローの変更、`core/theoremguard*.go`・`core/ci_test.go` の更新）を変更する必要が生じた場合、エージェントは保護パスを直接編集せず、またフックを迂回せず、ルート `AGENTS.md`（「ハーネスが止めるもの」）が既存のユーザー所有ファイルに定めた次の手順でユーザーへ引き渡す。

1. エージェントは保護パスの読み取りおよび既存試験の実行（読み取り専用の診断）のみを行い、変更案をリポジトリ外の scratch ディレクトリにパッチまたは冪等な適用スクリプトとして書き出す。ハーネスの Go ソース（決定 3 のマニフェスト対象）を含む変更では、スクリプト末尾に `scripts/agent-harness/sources.sha256` の再生成ステップを含める。
2. エージェントはユーザーへ、TUI 折り返しで壊れない **1 行 65 文字以内の冪等な実行コマンド 1 本**（および適用後に確認する検証コマンド一覧）を提示する。`.codex/hooks.json` を変更した場合は、Codex の `/hooks` での再承認が必要であることも明記する。
3. ユーザーが差分またはスクリプトを確認して自身のシェル（エージェントフックの外）で実行する。その後、エージェントは読み取り専用の検証コマンド（`go test ./cmd/nayutar-harness ./internal/agentharness/... ./core`、`python3 scripts/tests/test-agent-harness.py && python3 scripts/agent-harness/harness_selfcheck.py`、`scripts/agent-harness/nayutar-harness claude-hook session-start`、CI ワークフロー変更時は `zizmor --pedantic --strict-collection --offline .` と `actionlint`）を実行して結果を確認する。

- **検証方法**：本手順をルート `AGENTS.md`、`scripts/agent-harness/AGENTS.md`、および `.claude/rules/ci-workflows.md` に反映し、`internal/agentharness/selfcheck` および `scripts/agent-harness/harness_selfcheck.py` の指示書サイズ・表整合検査（`H7`・`H10`）が通ることを確認する。

### 3. 自動再ビルドの維持とソースマニフェストによるビルド信頼境界（[[0087]] 決定 3 の改定）

`scripts/agent-harness/nayutar-harness` による自動再ビルド機能は**維持する**（新規 clone、`git worktree`、`git pull` 後に手動ビルドを強いず即時動作させるため）。ただし [[0087]] 決定 3 の `find -newer` による作業ツリー直接ビルドを廃止し、次の **ユーザー記録のソースマニフェスト検証＋隔離ステージングビルド＋キャッシュバイナリ検証** へ改定する。

1. **ユーザー所有ソースマニフェスト `scripts/agent-harness/sources.sha256` の導入**：
   - `cmd/nayutar-harness` のビルドに入る全ローカル非テスト `.go` ファイル（現行は `cmd/nayutar-harness/main.go`、`core/doc.go`、`core/theoremguard.go`、および `internal/agentharness/{agy,claude,codex,policy,selfcheck}/*.go` の 13 ファイル）の相対パスと SHA-256 ダイジェストを、パス昇順・重複なしで `<64 桁小文字 hex>  <リポジトリ相対パス>` 形式で記録する。
   - `sources.sha256` 自体は `scripts/agent-harness/` 配下に置くため決定 1 によりユーザー所有保護対象となる。
2. **毎回起動時のソース・バイナリ検証（mtime 依存の廃止）**：
   - 起動スクリプトは、`sha256sum`（存在しない環境では `shasum -a 256`）を探索し、どちらも無ければ fail-closed で拒否する。
   - 起動スクリプトは `scripts/agent-harness/sources.sha256` が通常ファイルかつ非シンボリックリンクであることを確認し、形式を検証（空ファイル・空行・不正な 64 桁小文字 hex・区切り不正・未許可文字・絶対パス・先頭／末尾 `/`・`//`・`..`・`.` 要素・`go.mod`/`go.sum`/`go.work`/`go.work.sum`・重複・非昇順を拒否）したうえで、記載されたすべてのファイルが通常ファイルかつ非シンボリックリンクであり、SHA-256 が現在ディスク上のファイルと完全一致することを検証する。1 件でも欠損・シンボリックリンク・不一致・読込不能があれば、**既存のキャッシュバイナリを実行せず、再ビルドもせず**、[[0087]] 決定 3 と同じ各ツール・各イベントの fail-closed 契約で拒否を返す。起動スクリプト自身の失敗（マニフェスト不正・ハッシュツール欠落・ビルド失敗・バイナリ実行失敗等）では、`claude-hook`・`codex-hook` の `pre-shell` を含む全ツールでペイロード読取失敗の定型文ではなく実際の失敗原因を拒否理由に返す。
   - キャッシュバイナリ `scripts/agent-harness/.bin/nayutar-harness` とスタンプ `scripts/agent-harness/.bin/nayutar-harness.stamp`（`<manifest_sha256> <binary_sha256>` の 1 行）を確認する。
     - バイナリが通常ファイル（非シンボリックリンク）・実行可能、スタンプが通常ファイル（非シンボリックリンク）であり、スタンプの `<manifest_sha256>` が現在の `sources.sha256` の SHA-256 と一致し、かつバイナリ実体の SHA-256 が `<binary_sha256>` と一致する場合に限り、再ビルドせずキャッシュバイナリを実行する。
     - バイナリまたはスタンプの未存在・シンボリックリンク・形式不正・実行不能・`<manifest_sha256>` 不一致、あるいは `<manifest_sha256>` は一致するのにバイナリ実体の SHA-256 が `<binary_sha256>` と不一致（キャッシュ改ざん、旧起動スクリプトによる再ビルド、許可された `go build -o scripts/agent-harness/.bin/nayutar-harness` 等）の場合は、**未検証バイナリを一切実行せず**、すでにマニフェスト検証済みのソースから次の隔離ステージングビルドを実行して回復する（不一致のたびに永久ロックアウトせず安全に自己修復しつつ、`go` 不在やビルド失敗時は未検証バイナリへ逃がさず fail-closed で拒否する）。
3. **隔離ステージングビルド（未承認 `core/*.go`・`go.mod`・`go.work`・`GOENV` の遮断）**：
   - `.bin/`・ステージングディレクトリ・出力バイナリ・スタンプを作成する前に `umask 077` を設定して所有者専用権限（グループ／その他アクセス不可）とし、ビルド完了後に元の `umask` へ戻してからバイナリを実行する（`post-edit` の `lkal fmt -w` 等が作業ツリーの権限を変えないため）。`.bin/` 自体がシンボリックリンクまたは非ディレクトリの場合、あるいは差し替え先に非シンボリックリンクのディレクトリがある場合は fail-closed で拒否する。
   - 起動スクリプトは `scripts/agent-harness/.bin/.stage.<pid>.<n>` に一時ステージングディレクトリを作成（終了時・シグナル時に `trap` で削除）し、`sources.sha256` で検証済みのファイルのみを相対構造を保ってコピーする。コピー後、コンパイル前にステージング済みツリー全体を `sources.sha256` と再照合して TOCTOU 窓を閉じ、最小構成の固定 `go.mod`（`module github.com/Kaikei-e/Nayutar` とリポジトリの `go.mod` に揃えた `go 1.27.3` のみ。外部依存ゼロ）を生成する。
   - ステージングディレクトリ内で `GOENV=off GOWORK=off GOFLAGS= GOCACHEPROG= GOTOOLCHAIN=local go build -trimpath -buildvcs=false -o "$tmp_bin" ./cmd/nayutar-harness` を実行し、ビルドしたバイナリの SHA-256 と `sources.sha256` の SHA-256 を新しい一時スタンプへ書いたうえで、バイナリ→スタンプの順に `mv -f` で原子的に差し替える（差し替え先がシンボリックリンクのときはリンクのみを除去してから置き換える）。
     - `GOENV=off` を指定する理由：`GOFLAGS=` だけでは Go が利用者の `go/env` ファイル（`go env -w GOFLAGS=-overlay=...` 等）を読み込んでコード注入が可能になるため、`go/env` 参照自体を無効化する（あわせて `GOCACHEPROG=` で環境変数経由の外部キャッシュヘルパ実行も遮断する）。
     - `-buildvcs=false` を指定する理由：ステージングディレクトリがリポジトリ配下にあるため既定では `go build` が親 `.git` のリビジョン・dirty 状態をバイナリへ埋め込み、クリーン／ダーティ間で出力が一致しなくなる（かつサンドボックス内で `git` 呼出が走る）。`-trimpath -buildvcs=false` と上記環境固定により、同一 Go ツールチェイン・同一マニフェストに対して作業ツリーのクリーン／ダーティや並列フック起動に依らず決定論的なバイナリ出力を得る。
     - `GOTOOLCHAIN=local` によりオフライン・サンドボックス環境でのツールチェーン自動取得を禁止する。
   - ビルドに失敗した場合は一時ファイルを削除し、既存バイナリへ逃がさず fail-closed で拒否する。
- **検証方法**：
  - `cmd/nayutar-harness/main_test.go` の `TestLauncherNeverFallsBackToStaleBinary`（および `TestLauncherFailsClosedForClaudeAndCodex`）で、(a) 検証済みソースからの初回自動ビルド成功（`.bin/`・バイナリ・スタンプの `077` 制限権限確認を含む）と 2 回目以降のキャッシュ再利用、(b) 任意ソースの 1 バイト改変（mtime を元へ戻した場合を含む）・削除に対する全 3 アダプタ×全 4 イベントの fail-closed 拒否（`claude-hook`・`codex-hook` の `pre-shell` が実原因の拒否理由を返すことを含む）、(c) `sha256sum`/`shasum` 欠落時の fail-closed 拒否および `shasum` フォールバック、(d) `.bin/nayutar-harness` を `git push` 許可＋マーカー出力する偽バイナリへ改ざんした場合に偽バイナリを一切実行せずマニフェスト検証済みソースから再ビルドして `git push` を拒否すること（および `go` 不在時は偽バイナリを実行せず全 3 アダプタ×全 4 イベントで fail-closed 拒否すること）、(e) リポジトリ直下への `core/evil.go`（`func init() { os.Exit(0) }`）追加・`go.work` 配置・`go.mod` 書き換えが隔離ビルドへ混入せずガードが維持されること、(f) ソースと `sources.sha256` を同時に更新した場合の自動再ビルド反映および破損ソース更新時の非フォールバック、(g) 旧起動スクリプトや外部ビルドでスタンプ未更新またはスタンプ欠落のままバイナリが差し替わった状態から未検証バイナリを実行せず再ビルドで回復すること、(h) 一時ファイルへ向けた `GOENV` の `GOFLAGS=-overlay=...` が隔離ビルドへ到達せず、別ディレクトリからの再ビルド出力が `-trimpath -buildvcs=false` により初回ビルドと同一 SHA-256 になること、を検証する。
  - `cmd/nayutar-harness/launcher_manifest_test.go` に `TestHarnessSourceManifestMatchesBuildDeps` と `TestLauncherRejectsMalformedManifests` を追加し、`go list -deps ./cmd/nayutar-harness` が (1) Go 標準ライブラリと `github.com/Kaikei-e/Nayutar` 以外の外部パッケージに一切依存しないこと、(2) ビルドに入るローカル非テスト `.go` ファイル集合が `scripts/agent-harness/sources.sha256` のパス集合と完全一致し、全 SHA-256 が一致すること、および不正マニフェスト・禁止ファイル名（`go.mod`/`go.sum`/`go.work`/`go.work.sum`）をすべて拒否し、形式不正スタンプ時は未検証バイナリを実行せず再ビルドで回復する（`go` 不在時は fail-closed する）ことを CI（`go test ./...`）で常時検証する。

### 4. Go ガード・Python ガード・自己検査の同期維持（ロックステップ）

[[0050]] 手順 4（Python ガードの退役）が完了するまで、Go 実装と Python 実装および自己検査を次の機械検査で常時ロックステップに保つ。

1. **自己検査の拡張（Go `internal/agentharness/selfcheck/selfcheck.go` と Python `scripts/agent-harness/harness_selfcheck.py` の双方）**：
   - `RequiredClaudeDeny` / `REQUIRED_CLAUDE_DENY`（指摘 ID `H9`）へ決定 1 の 15 規則を追加（計 24 規則）し、1 件でも欠落すれば両自己検査が同一の `H9` を返す。
   - `.github/CODEOWNERS` 被覆検査（`H9`）の対象を、既存の保護 Lean モデル閉包に加えて決定 1 の 4 群の代表 18 パス（`TrustRootCodeownersPaths` / `TRUST_ROOT_CODEOWNERS_PATHS`；決定 1 の `TestProtectedTrustRootCoversAllFourGroups` が検査する 20 パスのうち、同一ディレクトリ内の別パスで代表済みの `internal/agentharness/selfcheck/selfcheck.go` と `scripts/agent-harness/guard_protected_paths.py` を除いた 18 パス）全体へ拡張する（Go は `core.CheckCodeownersProtectionBytes` を共用し、Python は対応ロジックで検査する）。
   - 新規検査 **`H11`** を両自己検査に追加し、Claude Code または Codex が Go 起動スクリプト配線を使っているか、起動スクリプト `scripts/agent-harness/nayutar-harness` が存在する（シンボリックリンクを含む）リポジトリ（Python 配線かつ同起動スクリプト不在時のみスキップ）で `scripts/agent-harness/sources.sha256` の存在・通常ファイルかつ非シンボリックリンク・UTF-8 読込・厳密書式と厳密昇順（`go.mod`/`go.sum`/`go.work`/`go.work.sum` 禁止を含む）・全記載ファイル（通常ファイル・非シンボリックリンク）の SHA-256 一致（Go は標準ライブラリ `crypto/sha256`、Python は `hashlib.sha256` を用いて純粋に計算）・および `cmd/nayutar-harness/`・`internal/agentharness/`・`core/doc.go`・`core/theoremguard.go` の非テスト `.go` ファイル漏れが無いこと（`_test.go` は対象外）を検査する。
2. **単体試験・差分試験と CI 強制**：
   - `internal/agentharness/selfcheck/selfcheck_test.go` に `TestTrustRootH9AndManifestH11` を追加し、24 規則の `H9`・4 群 CODEOWNERS 欠落・`H11` の各失敗／通過条件を検証する。
   - 決定 1 の全 4 群（編集・シンボリックリンク・シェル書き込み）および決定 4.1 の自己検査破綻ケース（24 規則の単一削除・4 群 CODEOWNERS 欠落による `H9`、`sources.sha256` の改ざん・欠落・形式不正・未登録 `.go` ファイル追加・Python 配線かつ起動スクリプト不在時のスキップおよび起動スクリプト存在時の実行を含む `H11`）を `cmd/nayutar-harness/differential_test.go`（`TestGoPolicyMatchesPythonGuards`・`TestClaudeAndCodexAdaptersMatchPythonGuards`・`TestSelfcheckMatchesPython`・`TestShellGuardBypassCorpusParity`）および `scripts/tests/test-agent-harness.py` へ追加する。
   - 本決定で追加する保護パスおよび `H9`/`H11` については、Go・Python 間の「Go を正とする記録例外」（[[0087]] 決定 5）を新設せず、完全一致を要求する。
   - [[0087]] 決定 4 により CI（`CI` 非空）では `python3` 欠落が致命失敗となるため、Go 側のみ・Python 側のみの片側更新は `go test ./cmd/nayutar-harness` および `ci.yml` の `agent-harness` ジョブで必ず検知される。

- **検証方法**：`go test ./cmd/nayutar-harness ./internal/agentharness/... ./core`、`python3 scripts/tests/test-agent-harness.py`、`python3 scripts/agent-harness/harness_selfcheck.py`、および `scripts/agent-harness/nayutar-harness claude-hook session-start` がすべて成功すること。

## 根拠（調査結果・出典）

本決定は外部製品の挙動ではなく、本リポジトリの信頼の根の不変条件と実測したコード構成に基づく。

1. **ローカル保護集合の欠落（実コード確認）**：
   - Go 編集ガード `internal/agentharness/policy/paths.go:9-32, 72-75, 162-213` およびシェルガード `internal/agentharness/policy/shell.go:37-53, 248-342` は、保護対象として `spec/`・`.git/`・秘密鍵・`.env`・`secrets/`・kisage 信頼境界のみを判定し、ハーネス本体・フック配線・`.github/`・`core/theoremguard*.go`・`core/ci_test.go` を保護していない。
   - Python ガード `scripts/agent-harness/guard_protected_paths.py:93-113, 816-822, 863-924` および `scripts/agent-harness/guard_push_commands.py:501-599` も同一の欠落を持つ。
   - `.claude/settings.json:3-49` の `permissions.deny` と、それを検証する `internal/agentharness/selfcheck/selfcheck.go:63-73, 643-663`・`scripts/agent-harness/harness_selfcheck.py:131-141, 404-406` は `spec/` の 9 規則のみを必須とし、自己設定・ハーネス・CI を覆っていない。
   - `internal/agentharness/policy/paths_test.go:192-195` および `scripts/tests/test-agent-harness.py:436-445` は、[[0021]] 決定 3 に従って `.github/workflows/ci.yml`・`.github/workflows/release.yaml`・`.github/dependabot.yml` を許可として固定している。
2. **作業ツリー直接再ビルドと `core` パッケージ混入経路（実コード・依存閉包確認）**：
   - `scripts/agent-harness/nayutar-harness:45-61` は `find -newer` による mtime 判定のみで作業ツリー直下から `go build -o "$tmp" ./cmd/nayutar-harness` を実行する。
   - `cmd/nayutar-harness/main.go:18, 63` と `internal/agentharness/selfcheck/selfcheck.go:17, 846, 873` は `github.com/Kaikei-e/Nayutar/core` を import しており、`go list -deps ./cmd/nayutar-harness` の実測では、ビルド依存は Go 標準ライブラリ、`github.com/Kaikei-e/Nayutar/core`（非テストファイルは `core/doc.go` と `core/theoremguard.go` の 2 件のみ）、`internal/agentharness/{agy,claude,codex,policy,selfcheck}`、および `cmd/nayutar-harness` のみで構成され、**外部 Go モジュール依存が 0 件**である。したがって、検証済みソース 13 ファイルと最小 `go.mod`・`GOWORK=off` による隔離ステージングビルドが外部依存を壊さずに成立する。
   - `.github/CODEOWNERS:4-16` はすでに信頼の根の主要パスを網羅しているが、`/.claude/settings.local.json`（群 B の保護対象）、`core/doc.go`（`nayutar-harness` のビルド入力）、および `core/theoremguard_fuzz_test.go`（`theoremguard.go` のファズ試験）が漏れている。
3. **保護モデル閉包検査との非干渉**：
   - `core/theoremguard_test.go:489-508` の古い `permissions.deny` 検出は `spec/Nayutar/*.lean` に一致する規則のみを対象とするため、決定 1 で追加する 15 規則と衝突しない。
   - `CLAUDE.md:8-9` および `.gitignore:5` のとおり `.claude/settings.local.json` は個人用ローカル上書きファイルであり、エージェントが編集する正当な用途が無い。

## 検討した代替案

1. **自動再ビルドを全面廃止し、ユーザーが手動で `go build` したバイナリのみを実行する**
   - 不採用理由：`.bin/` は gitignore 済み（`.gitignore:21`）であるため、新規 clone・`.claude/worktrees/` での worktree 作成・ハーネス更新を含む `git pull` のたびにバイナリ不在または古い状態となり、ユーザーが手動ビルドするまで全フックが即座に停止する。`sources.sha256` 検証付きの自動再ビルドであれば、同じ信頼境界を保ちながら clone・worktree・pull 時の手動作業を不要にできる。
2. **ソースマニフェストを置かず、`git archive HEAD` でコミット済み `HEAD` のみから自動再ビルドする**
   - 不採用理由：(1) 本リポジトリではエージェントがローカルブランチで `git commit` を実行できるため、未保護の `core/evil.go` や改変した `go.mod` をコミットすれば `HEAD` 経由でビルドに混入する、(2) 作業ツリー上のハーネス改ざんを黙って無視する挙動になり fail-closed 検知にならない、(3) ユーザーがハーネス修正をコミット前にフック経由で動作確認できなくなる。
3. **ハーネスコードとフック配線のみをローカル保護し、`.github/workflows/`・`core/theoremguard_test.go`・`core/ci_test.go` は [[0021]] 決定 3 のまま除外する**
   - 不採用理由：CI ワークフロー（必須チェック本体）やそれを固定する試験（`core/ci_test.go`・`core/theoremguard_test.go`）をエージェントが編集できると、ローカルの定理保護を残したまま検証ゲート本体を弱体化できる。[[0021]] 決定 5 のとおり単独保守者運用中は CODEOWNERS レビュー必須化が有効でないため、CI ゲートと検査試験もローカル保護に統一する必要がある。
4. **`.claude/settings.json` の `permissions.deny` のみへ追加し、Go/Python のフックガードは変更しない**
   - 不採用理由：`permissions.deny` は Claude Code のファイル編集ツールのみに作用し、Codex（`.codex/hooks.json`）、Antigravity CLI（`.agents/hooks.json`）、およびシェル経由（`Bash` / `run_command`）の書き換えを一切止められない。
5. **隔離ステージングビルドで最小 `go.mod` を生成せず、リポジトリ直下の `go.mod` を `sources.sha256` に含めてハッシュ固定する**
   - 不採用理由：通常の製品開発で Go 依存を追加・更新するたびに `go.mod` が変わるため、ハーネスと無関係な変更のたびに `sources.sha256` 不一致でフックが停止する。`cmd/nayutar-harness` は外部依存 0 件であるため、隔離ステージング＋最小 `go.mod`＋`GOENV=off`・`GOWORK=off`・`GOCACHEPROG=`・`GOTOOLCHAIN=local`・`-buildvcs=false` のほうが通常開発への干渉なしに強い隔離を実現できる。

## 影響とトレードオフ

- **得るもの**：
  - エージェントが同一セッション内でガード本体・起動スクリプト・キャッシュバイナリ・3 ツールのフック配線・CI ワークフロー・`CODEOWNERS`・`core/theoremguard*.go`・`core/ci_test.go` を書き換えて検証ゲートを弱体化する経路が、編集ツール・シェル・`permissions.deny`・起動時 SHA-256 検証の多層で閉じる。
  - `find -newer` による mtime 依存の脆さ、キャッシュバイナリの無検証実行、および新規 `core/*.go` や `go.work`・`go.mod` 経由の間接コード混入も同時に解消される。
  - 通常の製品実装（`core/store/`・`core/resource/`・`core/wire/`・`core/node/`・`core/work/`・`core/controller/`・`core/netpol/`・`core/sim/`・`spec/Nayutar/Proofs/`・`spec/Nayutar/Drt/`・`docs/ADR/`・`config/`・`go.mod`）は影響を受けない。
- **失うもの（運用コストとワークフローの変化）**：
  - **エージェントはハーネスのバグ修正や CI ワークフローの更新を直接適用できなくなる。** たとえばシェルガードの誤検知修正や CI ステップの追加であっても、必ず「エージェントが調査してリポジトリ外 scratch スクリプト＋65 文字以内の実行コマンドを作成 → ユーザーが内容を確認して実行 → エージェントが読み取り専用で試験検証」という 1 往復の引き渡し手順を踏む。
  - ただし、エージェントは保護パスの読み取りと試験実行（`go test`・`test-agent-harness.py`）を引き続き行えるため、原因究明・再現試験の設計・パッチ起案の自動化は維持される。また、万一ハーネスに致命的な誤検知バグが入っても、ユーザーはエージェントフックの外の通常シェルから直接修正・`sources.sha256` 更新を実行できるため、ロックアウトは起きない。
  - 起動スクリプトが毎回 13 ファイル＋バイナリの SHA-256 を検証するため、1 回のフック呼び出しあたり数ミリ秒のオーバーヘッドが増える（タイムアウト下限 30 秒に対して無視できる水準）。
- **ユーザー所有ファイルへの影響**：
  - **Lean のユーザー所有ファイル（`spec/Nayutar/Statements.lean`・`spec/Nayutar/Statements/`・`spec/Nayutar/Fixture.lean`・`spec/Nayutar/Fixture/`・`spec/comparator.json`・`Statements` の推移的 import 閉包に属する保護 Lean モデル・`spec/lakefile.toml`・`spec/lakefile.lean`・`spec/lake-manifest.json`・`spec/lean-toolchain`）への変更は一切不要である。**
  - 本 ADR の実装自体は、本 ADR で新たにユーザー所有とするファイル群（`internal/agentharness/`・`cmd/nayutar-harness/`・`scripts/agent-harness/`・`scripts/tests/`・`.claude/settings.json`・`.github/CODEOWNERS`・`core/theoremguard_test.go`）および指示書（`AGENTS.md`・`scripts/agent-harness/AGENTS.md`・`.claude/rules/ci-workflows.md`）を変更するため、実装時はユーザー確認のもと適用する。
- **引き受けるリスクと境界**：
  - **履歴統合・低水準 Git plumbing による保護パス変更の持ち込み**：ローカル clone や他ブランチからの履歴統合（`git pull`・`git merge`・`git cherry-pick`・`git revert`・`git rebase`・`git stash pop|apply`、および `git` を呼ばない静的検査ゆえにブランチ名とコミット ID を区別しない単独名の `git checkout <name>` / `git switch <name>`）や、`git read-tree -u`・`git checkout-index -f -a`・`git hash-object`＋`git update-index` 等の低水準 plumbing は、作業ツリーへ保護パスの変更を持ち込み得る。これらは通常のブランチ運用と両立させるためローカルの静的シェル検査の遮断対象外とし、ガードを迂回しない行動規範および [[0021]] のサーバ側統制（保護 4 群を覆う `CODEOWNERS`・必須レビュー・CI 必須チェック・ルールセット）を引き続き一次統制とする。
  - **共有 Go ビルドキャッシュとホストツールチェーンのリポジトリ外境界**：起動スクリプトは `GOENV=off`・`GOWORK=off`・`GOFLAGS=`・`GOCACHEPROG=`・`GOTOOLCHAIN=local`・`-buildvcs=false` でステージングビルドを隔離するが、共有 Go ビルドキャッシュ（`GOCACHE`）およびホストツールチェーン（`go`・`sha256sum`・シェルバイナリ等）はリポジトリ境界の外にあるため、ローカルのパス保護フックでは保護できない（ステージング毎の空 `GOCACHE` 化は標準ライブラリ再コンパイルによりフックの 30 秒タイムアウトを圧迫するため採用しない）。同様に、シェル検査のヒューリスティックをすり抜ける未発見の任意ファイル書き込みから `scripts/agent-harness/nayutar-harness` 自体を直接上書きできる権限がある限り、ローカル単体で完全な耐改ざん性は得られない。これらはローカルフックの本質的境界であり、ガードを迂回しない行動規範と [[0021]] のサーバ側統制（保護 4 群の `CODEOWNERS`・必須レビュー・CI 必須チェック・ルールセット）を一次・最終の統制とする。
  - [[0087]] 決定 1 のフックコマンド自体（`$(git rev-parse --show-toplevel)` 展開等）やシェル解析規則の個別抜け穴は本 ADR の範囲外であり、別途の ADR で扱う。
- **今後の検証ゲート**：
  - 本 ADR の実装完了条件は、決定 1〜4 に明記した全試験（`go test ./cmd/nayutar-harness ./internal/agentharness/... ./core`、`python3 scripts/tests/test-agent-harness.py && python3 scripts/agent-harness/harness_selfcheck.py`、`scripts/agent-harness/nayutar-harness claude-hook session-start`、および CI `agent-harness`・`Go core` ジョブ）がすべて緑になることとする。
  - 次のいずれかが起きたら本決定を見直す：(1) [[0050]] 手順 4 の完了により Python ガードを退役させるとき（Python 側ロックステップ条項を整理する）、(2) `cmd/nayutar-harness` が外部 Go モジュール依存を必要とする要件が生じたとき。

## 関連ADR

- [[0021]]：信頼の根の定義とサーバ側保護。本 ADR は同決定 1 の執行層・試験をローカル保護へ昇格し、同決定 3 の「`.github/workflows/` はローカルのガードでは止めない」を条項単位で改定する（`depends-on`）。
- [[0042]]：Go/Python ガード・`.claude/settings.json` `permissions.deny`・`.github/CODEOWNERS` の 3 層同期保護。本 ADR は同じ 3 層同期原則を信頼の根の執行層へ適用する（`depends-on`）。
- [[0087]]：Go 単一ハーネス移行の手順 1〜2、完全一致配線検査、起動スクリプトの鮮度判定、CI 必須差分試験。本 ADR は同決定 3 の `find -newer` 直接再ビルドを、ソースマニフェスト検証＋隔離ステージングビルドへ条項単位で改定する（`depends-on`）。
- [[0017]]：定理主張の保護と `lake comparator` による検証枠組みの原点。
- [[0049]]：`core/theoremguard.go` と保護モデル閉包検査の厳格化。
- [[0050]]（`proposed`）：単一 Go バイナリ移行の 4 手順。手順 4 の Python 退役まで本 ADR の決定 4 が Go/Python ロックステップを維持する。
