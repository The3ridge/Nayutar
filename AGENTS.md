# AGENTS.md

Nayutar で作業するコーディングエージェント（Claude Code・Codex ほか）への共通指示。Claude Code 固有の補足は [CLAUDE.md](CLAUDE.md) にある。

このファイルは地図である。どの作業にも要ることだけをここに置き、領域ごとの詳細はそのディレクトリの `AGENTS.md` に置く（[領域ごとの指示](#領域ごとの指示)）。

## Nayutar とは

個人と AI コーディングエージェントで **Kubernetes の本格的な代替** となるオーケストレータを作るプロジェクト。宣言の基盤に [LKAL](https://github.com/Kaikei-e/LKAL)、所有権と apply の中核に [kisage](https://github.com/Kaikei-e/kisage) の葉パス所有権モデルを使う。

- 動かさない前提：[ADR 0001](docs/ADR/0001-aim-for-a-full-kubernetes-replacement-on-fixed-premises.md)。設計判断はこれに反してはならない。前提を変えるときは 0001 を `supersedes` する ADR を書く。
- 現状：中核は Go 1.27.3+（toolchain 非固定）、仕様は [`spec/`](spec/) の独立した Lean 4 パッケージ（ADR 0002）。以下は実装済み（決定 ADR は `accepted`、矢印の先は実現 ADR）：
  - DRT 枠組み（`core/drt`・`nayutar-drt`）と定理保護：ADR 0017・0021
  - ストア契約（`core/store`：インメモリ・etcd・Lean モデル・DRT・線形化可能性）：ADR 0004（固有の Lean 定理なし、DRT オラクル）
  - G0 検証ゲート合格条件：ADR 0018
  - G0〜G1 単一 etcd v3.6 クラスタ（3 台）：ADR 0005→0020（0019 置換）
  - テナント最上位キー空間：ADR 0006→0022
  - watch キャッシュ：ADR 0007→0023
  - ノード死活監視：ADR 0008→0024・0091
  - ノード健全性・cordon：ADR 0092
  - リソース封筒：ADR 0009→0025
  - ワークロード主体・SPIFFE ID：ADR 0093・0131
  - 参照検査・逆参照索引：ADR 0010→0026（`Binding` 解決と読み取り制限は Export/`Binding` ADR）
  - LKAL v0.3 スキーマ検査・既定値補完・作成時 `meta` 検証：ADR 0027・0088・0095・0101（`/x/` 保存は Export/`Binding` ADR）
  - 順序付きレコード集合（`core/resource/orderedset`）：ADR 0011→0028
  - HTTP/2 LKAL-JSON ワイヤ層（`core/wire`）・2 入口 Patch/Diff（`core/resource/patch`）：ADR 0012→0029（CBOR は G2）
  - 葉パス所有権（`core/resource/ownership`）・11 入口書き込み契約（`K502`/`ErrReadFailed`/不在版競合/`CreateOnly`）：ADR 0013→0030・0052・0094・0104
  - containerd v2.3 直接駆動・CNI・netns（`core/node`・`cmd/lk-node`）：ADR 0014→0031・0097・0098・0127（CSI Node は後続）
  - シミュレーション境界 4 IF・決定論的イベントキュー（`core/sim`・`clustersim`）：ADR 0015→0032
  - 既定拒否 `nftables` ネットワークポリシー・テナント別ブリッジ（`core/netpol`・`core/node`）：ADR 0016→0033・0034・0100・0128（G2 で `cilium/ebpf` 比較）
  - 最小ワークロード種別（`core/work`：`workload`・`unit`・`secret`・`configmap`、59B 名上限）：ADR 0037・0071・0088・0096
  - コントローラ SDK（`core/controller`：`InScope`・3 類失敗処理・5 入口 RoC・`RunnerCore`・`KindCasConflict`）：ADR 0051・0069・0102・0132（孤児 unit 回収・`ownerUid` 固定；`InScope` はクライアント境界限定、製品実行系未配線、実 etcd 試験は CI で実行）
  - Lean 4 時相核・2 層 ESR 強化モデル 22 保護定理・`esr` DRT（`spec/Nayutar/{Temporal,Esr}.lean`）および `clustersim` 実行時検証（`core/sim/clustersim`）：ADR 0039・0053〜0057・0062〜0067・0070〜0074・0103・0105・0132（ADR 0066 の rank/述語 `esr` DRT 実照合は CI/`lake` 待ち；ADR 0046 決定 2(e) の `ClassifyWriteError` 統合と置換 ADR まで強い主張は名乗らず）
  - KRM ↔ LKAL パス写像変換・Lean モデル・DRT（`core/k8smap`・`K8sMap.lean`）：ADR 0040・0047・0127
  - `Statements/` 推移的 import 閉包の保護同期・ハーネス配線検査（`core/theoremguard.go`・`cmd/nayutar-harness`）：ADR 0042・0049・0087
  - CI 重複排除・並列化（`core/drt/etcddrt` 等）・テスト専用キャッシュ：ADR 0043・0044
  - シェルガード強化・ハーネス信頼の根の保護（`internal/agentharness/policy`・`scripts/agent-harness/sources.sha256`）：ADR 0129・0130
- K8s v1.37 差分オラクル（`core/k8sdiff`・`k8s-diff.yml`、ADR 0041・0045・0058〜0061・0068・0083〜0086）は骨格のみで、CI 実クラスタでは未検証（ADR 0048）。
- Export と `Binding`、CSI Node、フルスケジューラ、YAML 取り込み CLI は後続 ADR の範囲であり、まだ実装していない。
- コードを書き始める前に、その決定を ADR として起票する。

## 領域ごとの指示

**その領域のファイルを読む／変える前に、対応する `AGENTS.md` と上位のものも読む**（例：`core/store/watchcache/` なら `core/store/AGENTS.md` も）。

| 領域 | 指示 | 内容 |
| --- | --- | --- |
| Lean 仕様 | `spec/AGENTS.md` | ユーザーが所有するファイル、証明の置き場所、モデルの変更の扱い、`lake comparator` |
| Lean–Go の差分ランダム試験 | `core/drt/AGENTS.md` | 実行のしかた、スイート、対になる Go と Lean の表 |
| ストア契約 | `core/store/AGENTS.md` | `Store` の契約、etcd の試験と障害の注入、テナントのビューと登録簿、キーの文法 |
| watch キャッシュ | `core/store/watchcache/AGENTS.md` | 3 層の構成、閉じたリビジョン、保持とコンパクション、4 不変条件 |
| ノードの死活監視 | `core/liveness/AGENTS.md` | 判定の規則、ノードの記録、退避の許可、シミュレーション |
| ノードの健全性と cordon | `core/nodehealth/AGENTS.md` | `/sys/node-health/<node>` 登録簿、確定遷移、CAS・自動削除、fail-closed |
| リソースの封筒 | `core/resource/AGENTS.md` | 封筒の形、2 つの書き込みの入口、更新規則、ストア結合 |
| ワークロード主体・SPIFFE ID | `core/identity/AGENTS.md` | 正準 SPIFFE ID 文法、Cedar 主体・`ActorID` の 1 対 1 写像、`CheckTenant`、Lean モデル |
| HTTP/2 ワイヤ層 | `core/wire/AGENTS.md` | HTTP/2 LKAL-JSON ハンドラ・スキーマ・クライアント・`410 Gone`・DoS 防止 |
| ノードのコンテナ実行 | `core/node/AGENTS.md` | 純粋ライフサイクル核、containerd v2.3・netns・CNI、`nodesim`、`cmd/lk-node` |
| シミュレーション基盤 | `core/sim/AGENTS.md` | `Clock`・`Net`・`Disk`・`Rand`、決定論 PRNG、離散イベントキュー、`clustersim` |
| ネットワークポリシー | `core/netpol/AGENTS.md` | 純粋ポリシー核、テナント別ブリッジ、`nft -f -` 原子置換、Lean モデル |
| ワークロード種別 | `core/work/AGENTS.md` | `workload`/`unit`/`secret`/`configmap` スキーマ、部分木分離、ノード橋渡し |
| コントローラ SDK | `core/controller/AGENTS.md` | 純粋調整核、`InScope` rely-guarantee、CAS 限定 RoC、`RunnerCore` |
| KRM ↔ LKAL 変換 | `core/k8smap/AGENTS.md` | K8s v1.37 KRM 5 種 ↔ LKAL 封筒の純粋変換、Lean モデル・DRT |
| K8s 差分オラクル | `core/k8sdiff/AGENTS.md` | `kind`+`kwok` 33 シナリオ、`EQUIV`/`DIVERGE-SPEC`、生 Watch、未検証骨格 |
| 開発環境の宣言と kisage | `config/AGENTS.md` | `config/dev.lkal`、開発用 etcd、kisage の使い方と信頼境界 |
| エージェントハーネス | `scripts/agent-harness/AGENTS.md` | ガードが止めるものの一覧、編集後の検査、自己検査 |

- `.github/workflows/` 変更時は `.claude/rules/ci-workflows.md` を読む（Claude Code は自動読込、Codex は手動）。
- 読込規則：Claude Code は各ディレクトリの `CLAUDE.md`（`@AGENTS.md` 1 行）をファイル開封時に読込。Codex は起動位置までの `AGENTS.md` のみ読むため、ルート起動時は表のファイルを自分で開く。
- 領域追加時は `AGENTS.md` と `CLAUDE.md` を置き表に足す（`harness_selfcheck.py` が対応・取込・上限を検査）。
- ここにはコードや ADR から自明でない約束のみ書き、詳細は場所を示す。

## 前提から来る作業ルール

- **人間が書く設定・宣言は LKAL（`.lkal`）で書く。YAML は書かない。** YAML は取り込み入力としてだけ扱う。例外は外部ツールが要求するもの（`docdag.yaml`、ADR の frontmatter、`.github/workflows/`、`.github/dependabot.yml`、スキルとルールの frontmatter）。機械向けのワイヤやデータは JSON（LKAL-JSON）を使ってよい。
- 進め方は検証ゲート G0〜G4（ADR 0001 の決定 7。G0 の合格条件は ADR 0018）単位。段階を製品として完結させない。正解を機械判定できるオラクル（Kubernetes との差分試験・決定論的シミュレーション・形式仕様）を先に用意し、それで品質を確かめる。
- 未実装の機能や、実行していない検証を完了扱いにしない。

## ハーネスが止めるもの

例外の無い約束はフックで強制する（Claude Code: `.claude/settings.json`、Codex: `.codex/hooks.json`、agy: `.agents/hooks.json`、本体 `scripts/agent-harness/`）。止められたら迂回せずユーザーに渡す（TUI 折り返し防止のため、リポジトリ外の scratch スクリプト＋65 文字以内の冪等ワンライナー 1 本で提示）。

- **ユーザーが所有するファイルは編集しない。** 定理の主張（`spec/Nayutar/Statements.lean`、`spec/Nayutar/Statements/`、`spec/comparator.json`）、主張が import するフィクスチャ（`spec/Nayutar/Fixture.lean`、`spec/Nayutar/Fixture/`）、Lean のビルド設定（`spec/lakefile.toml`、`spec/lakefile.lean`、`spec/lake-manifest.json`、`spec/lean-toolchain`）、ハーネス実装・起動・試験（`internal/agentharness/`、`cmd/nayutar-harness/`、`scripts/agent-harness/`、`scripts/tests/`）、フック配線（`.claude/settings.json`、`.claude/settings.local.json`、`.codex/hooks.json`、`.agents/hooks.json`）、`.github/`（ワークフロー・`CODEOWNERS`・`dependabot.yml` を含む）、定理保護・CI 形検査（`core/theoremguard*.go`、`core/doc.go`、`core/ci_test.go`、`cmd/check-protected-theorems/`）、kisage の信頼境界、`.env` や鍵、`.git/` の内部、許可外の `.yaml` / `.yml`。これらの変更はユーザーが実行するリポジトリ外の scratch スクリプト経由で適用し、ハーネスの Go ソース変更時は `scripts/agent-harness/sources.sha256` を再生成する。
- **`git push`、PR の作成・マージ、ワークフローの実行・再実行・キャンセルは、ユーザーに実行してもらう。** フックと署名の回避（`--no-verify` など）、`lake comparator --inadvisably-no-sandbox`、`lake update` も拒否する。
- 保護対象を含むシェルは書込に見えるだけで拒否される。非保護対象は Edit / Write ツールを使い、間接実行や難読化で迂回しない。
- セッション開始時に `agent_harness_selfcheck_FAILED` が出たら、作業の前に直す。
- 一覧と詳細は `scripts/agent-harness/AGENTS.md` にある。

## 決定記録（DocDag）

ADR は `docs/ADR/` にあり、[DocDag](https://github.com/Kaikei-e/DocDag) で検証する（`docdag.yaml`）。

1. `docdag new "<English title>" [--depends-on NNNN] [--supersedes NNNN]` で起票する。ファイル名と title の英語はこのとき決まる。
2. 本文は `docs/ADR/template.md` の見出し順に **日本語** で書く。frontmatter の `title` も日本語にしてよい。
3. `status` は `proposed` で起票する。`accepted` にするかはユーザーが決める。
4. コミット前に `docdag validate && docdag lint --strict` を通す。
5. `accepted` の ADR の既存行は一切書き換えない（CI と編集後フックが `docdag validate --immutable-since` で検査し、ファイル末尾への追記のみを許す）。決定の変更や誤りの訂正は新しい ADR（`supersedes` か `retracts`）で行う。

「何が有効か」は ADR を全部読まずに `docdag query --binding` と `docdag context NNNN --budget 400` で調べる。

## LKAL

- 書いたら `lkal check FILE` と `lkal fmt -w FILE` を通す。`.schema.lkal` は `lkal schema check` も通し、対になる `<stem>.schema.lkal` と `<stem>.lkal` は `lkal check --schema` で照合する。CI は追跡中の全ファイルにこれらをかける。
- 値の読み書きは `lkal get -r FILE PATH` / `lkal set FILE PATH VALUE`（`/` 区切りのパス）。LKAL の構文を自前でパースしない。JSON が要るときは `lkal json -plain FILE`。
- Go で LKAL の値とスキーマを扱うときは、LKAL の Go モジュール（`github.com/Kaikei-e/LKAL` と `github.com/Kaikei-e/LKAL/schema`）の `Parse`・`FromJSON`・`ToJSON`・`Equal`・`Set`・`schema.Compile`・`Validate`・`Complete` を使い、汎用の LKAL-JSON の読み書きや手書き構造体による代替スキーマを Nayutar に書かない。
- 仕様と設計原則はローカル clone の `../LKAL/docs/PRINCIPLE.md` と `../LKAL/docs/ADR/` を読む。LKAL への変更が要ると判断したら、Nayutar 側で回避策を作らず、LKAL 側の変更として提案する。

## 検証コマンド

```sh
docdag validate && docdag lint --strict
lkal check config/*.lkal && lkal fmt -l config/*.lkal && lkal schema check config/dev.schema.lkal && lkal check --schema config/dev.schema.lkal config/dev.lkal
kisage plan config/dev.lkal -detailed-exitcode # 0:NoOp, 2:差分, 1:エラー/ブロック（要 KISAGE_HOST_CONFIG、ユーザー設定）
test -z "$(gofmt -l .)" && go vet ./...
go test ./...
govulncheck -test ./... && govulncheck -test -tags drt,etcd ./... # 既知脆弱性（最新 Go 1.27 系で v1.10.0 をビルド）
go test -tags drt ./core/drt/... # Lean–Go DRT（要 lake）
go test -tags etcd ./core/store/... ./core/liveness/ ./core/nodehealth/... ./core/resource/ ./core/wire/ ./core/controller/ # 3 メンバー etcd 契約・線形化・障害注入・相乗り計測試験（NAYUTAR_ETCD_BIN か PATH）
go test -tags "drt etcd" ./core/drt/... # 3 メンバー etcd DRT（要 lake・etcd）
(cd spec && lake build)
go build -o "${TMPDIR:-/tmp}/check-protected-theorems" ./cmd/check-protected-theorems && "${TMPDIR:-/tmp}/check-protected-theorems" # 欠落は exit 1
(cd spec && lake comparator) # 定理・公理検査（要 bwrap；欠落時は子 134/exit 1）
bash scripts/tests/test-comparator-rejections.sh
python3 scripts/tests/test-agent-harness.py && python3 scripts/agent-harness/harness_selfcheck.py
```

通常の `go test ./...` は Lean も etcd も必要としない。

## 言語と Git

- 会話は日本語。コード・コメント・docstring・コミットメッセージ・PR タイトルは英語。ADR は日本語。
- コメントは既定で書かない。理由が自明でないときだけ 1 行。Issue 番号やゲート名（G0 など）をコードやコメントに書かない。
- `git push`、PR の作成・マージ、ワークフローの実行・再実行・キャンセルは、その操作を明示的に頼まれたときだけ行う。コミットの依頼を push の許可と読み替えない。
- `--no-verify` などでフックや署名を飛ばさない。

## スキル

- 設計案を ADR と突き合わせて詰めるときは `grill-with-docs`、Web で一次資料を調べるときは `web-researcher` を使う（Codex には `.agents/skills/` から見える）。
- 修正・実装・調査・レビューは `nayutar-mode` の playbook に従う。
