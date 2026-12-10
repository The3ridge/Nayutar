---
title: LKAL オブジェクトの適用・取得・監視・削除・内省およびコンテナログ取得を行うクラスタ CLI「lk」を定める
status: proposed
date: 2026-12-08
depends-on: ["0001", "0012", "0013", "0025", "0027", "0029", "0030", "0052", "0081", "0089", "0092", "0093", "0094", "0095", "0101", "0107", "0109", "0111", "0112", "0123"]
---

# 0113: LKAL オブジェクトの適用・取得・監視・削除・内省およびコンテナログ取得を行うクラスタ CLI「lk」を定める

## コンテキスト

[[0109]] は制御面を `lk-gate`・`lk-reconciler`・`lk-scheduler`・`lk-live` の 4 プロセスに分離し、唯一のストア窓口である `lk-gate` の `core/wire.Handler` 上に `/t/{tenant}/o/...` と `/sys/*` の HTTP/2 LKAL-JSON API を配置した。クライアントライブラリ `core/wire.Client`（`core/wire/client.go:38-55`）は `Create`・`Get`・`List`・`Update`・`Patch`・`Delete`・`Apply`・`ApplyExact`・`Prune`・`Explain`・`Adopt`・`Release`・`Watch` の全操作を備えているが、人間および AI 運用エージェントがクラスタを操作する CLI バイナリ `cmd/lk` がまだ存在しない。

`cmd/lk` の設計は次の内部不変条件と要件を同時に満たす必要がある。

1. **LKAL 統一と YAML 排除（[[0001]] 前提 3）**：クライアント設定ファイル（kubeconfig 相当）・入力宣言ファイル・人間向け出力のすべてを LKAL（`.lkal`）および LKAL-JSON とし、YAML の読み書きを `lk` 本体へ持ち込まない（Kubernetes YAML からの取り込みは [[0081]] 決定 3 の独立した変換 CLI に分離する）。
2. **葉パス所有権と `--force` 禁止（[[0013]]・[[0030]]・[[0094]]）**：`Apply`（宣言葉のみ設定し削除しない）と `ApplyExact`（宣言葉設定＋自己 `.created` 退役葉の原子的削除）を明示的に使い分け、所有権衝突（`K201`–`K206`）を `--force` で上書きせず `explain`＋`adopt`/`release` で解決する運用を CLI 面で強制する。
3. **常時 TLS 1.3 mTLS と改ざん不能な `ActorID`（[[0093]]・[[0111]]・[[0112]]）**：CLI は平文 `h2c` を一切用いず TLS 1.3 mTLS で X.509-SVID の SPIFFE ユーザー ID を提示し、`lk-gate` の `ScopeResolver` が解決する葉パス所有権 `ActorID`（`user:<user>` または `user:<user>/<fieldManager>`）が他主体・`controller:*`・`node:*`・`unit` を詐称できない契約を固定する必要がある。
4. **低トークン内省・計画面（[[0081]] 決定 2）**：人間と AI 運用エージェントの双方が、本リポジトリ外で管理される約 20 コンテナ・複数サービスの汎用 Web アプリケーションのような実運用クラスタを事前知識なしで安全に操作できるよう、`schema`・`plan`・`diff`・`explain` と構造化エラー診断（`K101`–`K604`）を一貫した簡潔な出力と非衝突な終了コードで提供する必要がある。
5. **コンテナログ取得の信頼境界（[[0112]]・[[0114]]）**：ワーカーノード上の `lk-node` が記録するコンテナログへ `lk logs` から到達する際、クライアントからノードへの直接接続や別系統の認証を持ち込まず、`lk-gate` の認証・Cedar `GetLogs` 認可・テナント境界を一貫させる必要がある。

## 決定

> 本決定は設計（`proposed`）であり、以下に示す `cmd/lk` バイナリ・設定スキーマ・サーバ側ドライラン／ログ中継ルート・試験は未実装である。

### 1. クライアント設定ファイル（LKAL・`.schema.lkal`）とコンテキスト解決（データ構造）

YAML の kubeconfig は採用せず、CLI 専用のクライアント設定を LKAL 文書（`config.lkal`）で宣言し、埋め込み LKAL v0.3 スキーマ `cmd/lk/config.schema.lkal`（`id = "nayutar:config/lk/0.1"`、[[0027]]・[[0095]]）で起動時に `lkal.Parse`・`Validate`・`Complete` する。

1. **設定ファイルの解決優先順位**：`--config <path>` フラグ > 環境変数 `LK_CONFIG` > `$XDG_CONFIG_HOME/nayutar/config.lkal`（`XDG_CONFIG_HOME` 未設定時は `$HOME/.config/nayutar/config.lkal`）。設定ファイルが存在しない・スキーマ違反・未知欄を含む場合は fail-closed（終了コード `2`）で拒否する。
2. **コンテキストの解決優先順位**：`--context <name>` フラグ > 環境変数 `LK_CONTEXT` > 設定ファイルの `currentContext`。
3. **スキーマ構造（`cmd/lk/config.schema.lkal`）**：
   - `currentContext`：必須文字列（`contexts` マップに存在するキーであることを Go 側でクロス検査する）。
   - `contexts`（必須 `.map`、`min-entries = 1`、キーは `[a-z0-9]([a-z0-9_-]*[a-z0-9])?`）：各エントリは閉じたレコードとして次の欄を持つ。
     - `server`（必須文字列）：`lk-gate` のベース URL。**`https://`（TLS 1.3 + HTTP/2 `h2` mTLS）のみ**を許可する。プロダクト全体で `h2c` は禁止（[[0111]]・[[0112]]）であり、`http://` URL はループバックであっても fail-closed（終了コード `2`）で拒否する。
     - `trustDomain`（必須文字列）：`identity.ParseTrustDomain` に適合するクラスタトラストドメイン。
     - `caFile`（必須文字列）：クラスタ信頼バンドル PEM のパス（[[0111]]）。
     - `certFile`・`keyFile`（必須文字列）：利用者の X.509-SVID 証明書および秘密鍵 PEM のパス（[[0111]]）。相対パスは設定ファイルの親ディレクトリ基準で解決する。
     - `defaultTenant`（任意文字列、RFC 1123 ラベル）：省略時はテナント対象サブコマンドで `-t` / `--tenant` を必須とし、暗黙の `"default"` 補完は行わない。
     - `fieldManager`（任意文字列、小文字 RFC 1123 ラベル 1〜63 バイト）：後述の所有権サブ識別子の既定値。
   - 秘密鍵や証明書の中身を CLI フラグで渡す経路は設けない（プロセス一覧経由の漏洩防止）。

```lkal
@lkal "0.1"

currentContext = "prod"

contexts {
  prod {
    server = "https://gate.cluster.example:6443"
    trustDomain = "cluster.example"
    caFile = "./ca-bundle.pem"
    certFile = "./user-alice.crt"
    keyFile = "./user-alice.key"
    defaultTenant = "app"
  }
}
```

### 2. 主体識別（SPIFFE ユーザー ID）と所有権 `ActorID` / field manager

1. **認証主体（SPIFFE ユーザー ID）**：
   - `lk` はコンテキストの `certFile`・`keyFile` が示す X.509-SVID（URI SAN に `spiffe://<trust-domain>/user/<user>` を持つ、[[0111]]）を TLS 1.3 mTLS ハンドシェイクで `lk-gate` へ提示する。
   - `lk-gate` は [[0112]] に従いピア証明書 SAN から `identity.Principal{Type: "Nayutar::User", ID: "spiffe://<trust-domain>/user/<user>"}` を確定する。クライアントが HTTP ヘッダ等で主体名を自己申告する方式は採用しない。
2. **所有権 `ActorID` と `--field-manager` の束縛**：
   - 認証主体（SVID）と葉パス所有権 `ActorID` は別個の概念であり（[[0111]]）、`core/resource/objects.go:41, 163, 183` が定める「`spiffe://` 接頭辞 `ActorID` は検証済み `unit` 主体専用」（[[0093]]）に厳密準拠する。
   - 葉パス所有権（[[0013]]・[[0030]]）の `ActorID` は、`lk-gate` 側の `resource.ScopeResolver`（`core/resource/objects.go:46`）が認証済み `Principal` から一意に決定する。既定では **`user:<user>`** を `ActorID` とする（[[0111]]・[[0112]]）。
   - 同一ユーザー配下で複数ツールや CI パイプラインの所有葉を分離したい場合に限り、`lk apply` / `lk prune` / `lk adopt` / `lk release` / `lk plan` / `lk diff` は任意の **`--field-manager <label>`** フラグ（省略時は設定ファイル `contexts.<ctx>.fieldManager`、文法は小文字 RFC 1123 ラベル 1〜63 バイト）を HTTP ヘッダ `Nayutar-Field-Manager` として送信できる。
   - `lk-gate` の `ScopeResolver` は、この値をそのまま `ActorID` に採用せず、**認証済みユーザー名の配下に名前空間化した `user:<user>/<fieldManager>`** へ束縛する（SPIFFE ID にも `ActorID` にも URI フラグメント `#` は一切使用しない）。これにより、利用者が他ユーザー・`controller:*`・`node:*`・`unit`（`spiffe://...`）の `ActorID` を詐称することをサーバ境界で完全に防ぐ（[[0112]]）。
   - **`--force` / `--force-conflicts` フラグは提供しない**（[[0013]]・[[0081]] の不変条件）。所有権衝突（`K201`–`K206`）や外部ドリフトの解消は、`lk explain` で現状と `expect`/`ownerRev` トークンを取得したうえで `lk adopt` または `lk release` を明示実行する 2 段階手順に限る。

### 3. サブコマンド体系と意味論（[[0081]] 低トークン内省との整合）

グローバルフラグは `--config`・`--context`・`-t` / `--tenant`・`-o` / `--output`（`lkal` | `lkal-json` | `table`）・`--timeout` とする。`<kind>` 引数は修飾つき kind（`workload.work.nayutar`・`unit.work.nayutar`・`secret`・`configmap`・`networkpolicy.net.nayutar` 等）に加え、サーバの `GET /sys/schemas` で一意に解決できる短縮名（`workload`・`unit`・`networkpolicy` 等）を許す。複数グループに同名 kind が存在して曖昧な短縮名は fail-closed（終了コード `2`）で拒否し、修飾つき kind の指定を促す。

1. **宣言適用・削除・所有権操作**：
   - **`lk apply -f <file.lkal | dir | -> [--exact] [--create-only] [--expect <token>] [--owner-rev <rev>] [--field-manager <label>] [--break-glass-reason <text>]`**：
     - 入力は LKAL 文書のみ受理する（YAML 入力は構文検査で即座に拒否し、[[0081]] 決定 3 の取り込み CLI を案内する）。ディレクトリ指定時は直下の `*.lkal` をファイル名辞書順で走査する（再帰は `--recursive` 明示時のみ）。`-f -` は標準入力から 1 文書を読む。
     - 封筒の `meta/group`（不在は `core`、`meta/group = "core"` は [[0025]] に従い拒否）・`meta/kind`・`meta/name` を `lkal.Parse` 後に抽出して送信先 URL を組み立てる。
     - **既定（`--exact` なし）**：`wire.Client.Apply`（`PUT .../apply`、[[0013]]・[[0030]]）を呼ぶ。宣言葉のみを設定・更新し、宣言から省略された葉は一切削除しない安全な既定とする。
     - **`--exact` 指定時**：`wire.Client.ApplyExact`（`PUT .../apply-exact`、[[0094]]）を呼ぶ。宣言葉の設定と、同一 `ActorID` が過去に `.created` で所有していた退役葉の削除を単一 CAS `Txn` で原子実行する。
     - **`--create-only` 指定時**：`ApplyOptions{CreateOnly: true}`（[[0052]] D3）を送る。`--exact` と `--create-only` の併用、および `--create-only` と `meta/revision`・`--expect`・`--owner-rev` の併用は、クライアント側検査およびサーバ側（`K101`、`core/wire/AGENTS.md`）の双方で拒否する。
     - **ホストポート認可とブレイクグラス**：`work.nayutar/unit`・`work.nayutar/workload`・`work.nayutar/job` の宣言に `hostPort` の新規追加・変更が含まれる場合、`lk-gate` は通常の書き込みアクションに加えて各 `(hostIP, hostPort, protocol)` エントリ（`hostIP` 省略時は既定 `127.0.0.1`）ごとに Cedar **`BindHostPort`** を必須評価する（[[0112]]・[[0116]]）。また `--break-glass-reason <text>` 指定時は `Nayutar-Break-Glass-Reason` ヘッダを送信し、コントローラ所有スコープへの管理者緊急介入（`BreakGlassWrite`、[[0112]]）に用いる。
     - 複数ファイル適用中に 1 件でもエラー（`K201`–`K206`・`K502`・検証失敗等）が返った場合、残りのファイルを暗黙適用せず直ちに停止し、処理済み・失敗箇所・`diagnostics` を報告する。
   - **`lk prune -f <file.lkal | -> [--expect <token>] [--owner-rev <rev>] [--field-manager <label>]`**：`wire.Client.Prune`（`POST .../prune`）で自己 `.created` 退役葉を保守的削除する。
   - **`lk adopt <kind>/<name> --path <leaf/path> --expect <token> --owner-rev <rev> [--field-manager <label>] [--break-glass-reason <text>]`** および **`lk release <kind>/<name> --path <leaf/path> --expect <token> --owner-rev <rev> [--field-manager <label>]`**：`wire.Client.Adopt` / `Release`（[[0030]]）を呼び、更新後の `Explanation` を表示する。`--break-glass-reason` は管理者がコントローラ所有スコープへ緊急介入する際に `Nayutar-Break-Glass-Reason` ヘッダとして送信し、サーバ側の `BreakGlassWrite` 認可・強制監査ログの対象となる（[[0112]]）。
   - **`lk delete (<kind>/<name> | -f <file.lkal>) [--rev <rev>]`**：`wire.Client.Delete`（`DELETE ...`）を呼ぶ。`--rev` 指定時は楽観的ロック CAS 削除（`?rev=<rev>`）を行う。
2. **読み取り・監視**：
   - **`lk get <kind> [<name>] [--at-rev <rev>] [--limit <n>]`**：`<name>` 指定時は `wire.Client.Get`、省略時は `wire.Client.List`（`--limit 0` は `Client.List` による単一スナップショット自動ページング、`core/wire/client.go:183-232`）を呼ぶ。
   - **`lk watch <kind> [<name>] [--from-rev <rev>] [--initial-events] [--reconnect]`**：`wire.Client.Watch`（`core/wire/client.go:501-542`）を開き、`EventPut`・`EventDelete`・`EventBookmark` を逐次出力する。既定では終端 `.error`（`410 Gone` 等）を受信したら暗黙に再接続せず `stderr` へ構造化エラーを出して終了コード `1` で終わる（イベント欠落の隠蔽防止）。`--reconnect` 明示時のみ、再同期境界イベントを出力したうえで `sendInitialEvents=true` による再リストから再開する。
3. **コンテナログ取得（`lk-gate` 経由・`GetLogs` 認可）**：
   - **`lk logs <unit-name> [-c <container>] [-f | --follow] [--tail <lines>] [--since <duration> | --since-time <rfc3339>] [--previous] [--limit-bytes <bytes>] [--timestamps]`**
   - 通信経路は **`lk` → `lk-gate`（`GET /t/{tenant}/o/work.nayutar/unit/{name}/logs`、Cedar アクション `GetLogs` 認可 [[0112]]）→ 配置先 `lk-node`（`/sys/node-inventory/<node>` の `address` へ `lk-gate` SVID で `GET /v1/t/{tenant}/units/{unit}/containers/{container}/logs` を中継 [[0114]]）** の制御面プロキシ方式のみに固定する。利用者が `lk-node` へ直接接続する経路は一切設けない（`lk-node` も `Nayutar::Gate` 以外の SVID を拒否する）。
   - **ワイヤ契約（`application/x-ndjson` と許可クエリ）**：`lk-gate` は `/logs` ルートにおいて `core/wire/handler.go:263,288` の `application/vnd.nayutar.lkal+json` `Accept` 検査と既定クエリ検査を明示バイパスし、以下のホワイトリストクエリのみを受理する：`container`（任意文字列）、`follow`（`bool`）、`tailLines`（`int >= 0`、`--tail`）、`sinceTime`（RFC 3339 nano UTC、`--since-time` または `--since <duration>` を `sim.Clock` 基準で変換；両者併用は終了コード `2`）、`previous`（`bool`）、`limitBytes`（`int > 0`、`--limit-bytes`）。応答メディアタイプは `lk-node` が生成する **`application/x-ndjson`**（`{timestamp, stream, partialFlag, message}`）の透過ストリームとする（[[0109]]・[[0114]]）。
   - **コンテナ選択規則**：`-c` 省略時、対象 `unit` の `spec/containers`（[[0089]]）が **1 件のみ**であれば `lk-gate` がそのコンテナを自動選択する（`spec/initContainers` は既定選択の件数に含めない）。`spec/containers` が **2 件以上**のときは `lk-gate` が `400 Bad Request` を返し、`-c <container>` を必須とする（`lk` は対象 `unit` のコンテナ名一覧を `stderr` へ出力して終了コード `2` で終了）。`-c <container>` を明示指定した場合は、`spec/containers` に加えて **`spec/initContainers`（[[0119]]）のコンテナ名も受理**する。
   - **出力整形**：`lk logs` は `application/x-ndjson` の各レコードを逐次パースし、既定では生 `message` をそのまま `stdout` へ出力し、`--timestamps` 指定時は各行先頭に RFC 3339 `timestamp`（空白区切り）を付与する。API エラー（未配置・ノード到達不能・認可拒否・複数コンテナ未指定 `400`）は構造化エラーとして `stderr` へ出力する。
4. **低トークン内省・計画サブコマンド（[[0081]] 決定 2 との整合）**：
   - **`lk explain <kind>/<name> [--path <prefix>] [--at-rev <rev>]`**：`wire.Client.Explain`（`GET .../explain`、[[0030]]）を呼び、各葉パスの所有者（`owner`）・状態（`.owned`/`.unowned`/`.defaulted`）・`expect` トークン・`ownerRev` を低トークン形式で表示する。`--path` 指定時は該当接頭辞の葉のみに絞り込む。
   - **`lk schema [<kind> | --list]`**：`GET /sys/schemas` または `GET /sys/schemas/{group}/{kind}`（[[0109]]・[[0112]]）を呼び、対象 kind の LKAL v0.3 スキーマと `.ref` 参照規則（`targets`）を返す（[[0081]] 決定 2(1)）。
   - **`lk plan -f <file.lkal | dir | -> [--exact] [--detailed-exitcode] [--field-manager <label>] [--break-glass-reason <text>]`** および **`lk diff -f <file.lkal | dir | -> [--exact] [--field-manager <label>] [--break-glass-reason <text>]`**（[[0081]] 決定 2(2)）：
     - どちらも副作用なしの決定論的ドライランとして、`lk-gate` の `?dryRun=true`（`PUT .../apply?dryRun=true`・`PUT .../apply-exact?dryRun=true`、[[0109]]）を呼ぶ。サーバは `Store.Txn` を一切発行せず、**実書き込みと同一の認可集合**（`Get`＋`Apply`/`ApplyExact`、および該当時の `Reference`・`hostPort` 宣言に対する **`BindHostPort`**［[[0112]]・[[0116]]］・`--break-glass-reason` を `Nayutar-Break-Glass-Reason` ヘッダで送信したときの **`BreakGlassWrite`**［[[0112]]］）と現行状態に対する CAS 前提条件（`expect`・`ownerRev`、実書き込みと同一の事前検査）を評価したうえで、`schema.Complete`・封筒遷移・`SpecValidator`（[[0101]]）・`Ref` 検査・`ownership.PlanApply` / `PlanApplyExact` を現行状態に対して評価し（とりわけ `apply-exact?dryRun=true` は、[[0107]] が定めるストア非依存の純粋計画関数 `core/resource.PlanApplyExactDocument`——`lk-gate` の実 `ApplyExact` と同一の関数であり、[[0123]] の非活性未所有空レコード除去・スキーマ補完・スキーマおよびセマンティック検証を含む——を CAS 前提条件検査の後に呼び出し、`Store.Txn` は実行しない）、予定結果文書・変更葉リスト・診断（`K101`–`K604`）を返す。クライアント側でスキーマや所有権計算を再実装しない。これにより、実書き込みが拒否される宣言についてドライランが余分な情報を漏洩させず、`BindHostPort` や `BreakGlassWrite` の可否も適用前に同一条件で確認できる。
     - `lk plan` は各対象オブジェクトの操作種別（`create`・`update`・`noop`・`conflict`）・追加／変更／削除される葉パス・所有権衝突診断と `nextAction` をコンパクトな計画表（または `-o lkal-json`）で出力する。
     - `lk diff` は現行オブジェクトとドライラン適用後オブジェクトの差分（`core/resource/patch.Diff` による決定論的パス差分を既定、`--unified` 指定時は正規化 LKAL の unified diff）を出力する。
5. **クラスタ管理・ローカル設定サブコマンド**：
   - **`lk tenant list | get <name> | create <name> | delete <name>`**（`/sys/tenants`）
   - **`lk tenant-network list | get <tenant> | put <tenant> -f <file.lkal | -> | delete <tenant>`**（`/sys/tenant-networks`、[[0124]]；入力は LKAL 文書のみ）
   - **`lk node list | get <name> | cordon <name> --reason <text> | uncordon <name> | revoke <name> | delete <name>`**（`/sys/nodes`・`/sys/node-health`・`/sys/node-identities`、[[0092]]・[[0111]]・[[0112]]；`revoke <name>` は `POST /sys/node-identities/{node}/revoke`［Cedar アクション `RevokeNode`］を呼び、`/sys/nodes/<name>` の有無を問わずアイデンティティ存在時に `revoked = true` トゥームストーン書込と `/sys/nodes`・`/sys/node-inventory`・`/sys/node-health` 削除を原子実行する。`delete <name>` は `DELETE /sys/nodes/{node}` を呼び失効を含意する。管理者はノード登録 `PUT` を行わず `lk join-token create` のみ発行する）
   - **`lk volume force-release <name> --rev <rev> --reason <text>`**（`POST /t/{tenant}/o/storage.nayutar/volume/{name}/force-release`、バインド先ノード恒久喪失時の管理者専用強制解放、Cedar `ForceReleaseVolume`、[[0112]]・[[0117]]）
   - **`lk join-token create --node <name> [--ttl <dur>] [--replace-existing] | list | revoke <id>`**（`/sys/join-tokens`、[[0111]]・[[0112]]；`--node <name>` は **必須**、1〜63 バイトの RFC 1123 ラベル）
   - **`lk policy list | get <name> | put <name> -f <file.lkal | -> | delete <name>`**（`/sys/policies`、[[0112]]）および **`lk policy-entity list | get <name> | put <name> -f <file.lkal | -> | delete <name>`**（`/sys/policy-entities`、[[0112]]；入力は LKAL 文書のみ）
   - **`lk csr submit -f <file.lkal | -> | get <id> | approve <id> | deny <id>`**（`/sys/csr`、[[0111]]・[[0112]]）
   - **`lk context list | current | use <name>`**：ローカル LKAL 設定の閲覧および `currentContext` 切替（書き換えは `lkal` パーサ／フォーマッタ経由で行い、スキーマ再検証を通過した後に原子的置換する）。

### 4. 出力形式

| 形式（`-o`） | 用途・既定適用先 | 仕様 |
| --- | --- | --- |
| `lkal` | `get <kind> <name>`・`schema <kind>` の既定 | 正準 `@lkal "0.1"` 構文（`lkal` 標準フォーマット）。そのままファイルに保存して `lk apply -f` できる可逆表現。YAML は出力しない |
| `lkal-json` | 非対話（パイプ）時の機械出力・AI エージェント向け明示指定 | 空白なしの単一行 `@lkal "0.1"` LKAL-JSON（先頭 `"$lkal":"0.1"`、[[0012]] ワイヤ表現と同一）。`watch` は 1 行 1 イベントの NDJSON。エラー時も `-o lkal-json` 指定時は `stderr` へ構造化 `wire.Error` LKAL-JSON（`kind`・`status`・`code`・`path`・`message`・`diagnostics`）を出力する |
| `table` | 対話端末（TTY）での `get <kind>` 一覧・`explain`・`plan`・`tenant list`・`tenant-network list`・`node list`・`join-token list`・`policy list`・`policy-entity list` の既定 | 固定列・装飾最小のコンパクト表形式（[[0081]] の低トークン方針に適合） |

### 5. 終了コード規約

全サブコマンドで一貫し、エラーと「差分あり」が衝突しない終了コード表を固定する。

| 終了コード | 意味 | 代表例 |
| --- | --- | --- |
| `0` | 正常終了（`lk diff`・`lk plan --detailed-exitcode` で差分なし） | `apply`/`get`/`delete`/`watch`/`logs` 正常完了、差分なし `diff`/`plan` |
| `1` | 実行時・通信・認証認可・サーバ・結果不明エラー | ネットワーク断、TLS/mTLS 失敗、`401`、`403`、`404`、`410 Gone`、`5xx`、`K502`（結果不明） |
| `2` | クライアント入力・フラグ・設定・LKAL 構文／スキーマ・検証誤り | 不正フラグ、YAML 入力、設定ファイル違反、`http://` サーバ URL 指定、`--exact`+`--create-only` 併用、`join-token create` の `--node` 欠落または 63B 超過、`400`、`422`、`K101`/`K102`、`KindRefKind`/`KindRefNotFound`（`cmd/lk-node/main.go:111-125` と一貫） |
| `3` | 所有権衝突・版競合・外部ドリフト | `409 Conflict`、`KindCasConflict`、`K201`–`K206`（`explain`＋`adopt`/`release` または再読込が必要） |
| `4` | 差分あり（エラーではない） | `lk diff` で差分が 1 件以上あるとき、および `lk plan --detailed-exitcode` で変更計画があるとき |
| `130` | `SIGINT` によるユーザー中断 | `lk watch`・`lk logs -f` の Ctrl-C 中断 |

### 6. 検証オラクル・検証コマンド・Lean 定理の扱い

本 ADR の実装完了は、次の 2 層のオラクルがすべて緑になることで判定する。

1. **ゴールデン試験（`cmd/lk`、実ソケット・実時間・etcd 不要）**：
   - `cmd/lk` の入口を `runMain(ctx, args, stdin, stdout, stderr, deps)` として `sim.Net`・`sim.Disk`・`sim.Clock` を注入可能にし、`testing/synctest`＋`sim.MemNet` 上の TLS 1.3 mTLS インメモリ `wire.Handler`（およびテスト用 `/sys`・`/logs` スタブ）に対して全サブコマンドを駆動する。
   - ゴールデンファイルと完全一致で検証する対象：
     - `apply`（既定の非削除）と `apply --exact`（自己 `.created` 退役葉の原子的削除）および `apply --create-only` の結果差分。
     - `get`（単体 `lkal` / `lkal-json`・一覧 `table` / `lkal-json`）・`delete`（`--rev` 有無）・`watch`（初期イベント・ブックマーク・`410 Gone` 終端エラー）・`logs`（`application/x-ndjson` パース・既定生 `message`・`--timestamps`・`--limit-bytes`・`--since`/`--since-time`・単一コンテナ省略・複数コンテナ省略拒否 `400`→終了コード `2`・`spec/initContainers` `-c` 指定・エラー返却）。
     - `explain`・`plan`（`create`/`update`/`noop`/`conflict`）・`diff`（差分なし終了コード `0`・差分あり終了コード `4`）・`schema`・`tenant-network list/get/put/delete`・`node revoke/delete/cordon/uncordon`・`join-token create/list/revoke`・`volume force-release`・`policy`/`policy-entity` `list/get/put/delete`・`csr submit/get/approve/deny`・`apply`/`adopt`/`plan`/`diff` での `--break-glass-reason` ヘッダ送信、および `hostPort` 宣言に対する `apply`/`plan`/`diff` の `BindHostPort` `403` 拒否。
     - 全終了コード（`0`/`1`/`2`/`3`/`4`）と構造化 `K101`–`K604` `diagnostics` の `-o lkal-json` 出力。
     - fail-closed 拒否群：YAML 入力拒否、`--force` フラグ非存在、`--exact`+`--create-only` 併用拒否、`http://`（`h2c`）設定拒否、`join-token create` の `--node` 必須検査、曖昧な短縮 kind 名拒否、`--field-manager` のサーバ側 `user:<user>/<fieldManager>` 束縛（他ユーザー・`controller:*`・`node:*`・`spiffe://...` 詐称不能）。
2. **実 3 メンバー etcd 結合 E2E 試験（`-tags etcd`）**：
   - `etcdtest.Start`＋`lk-gate`＋`lk-reconciler`＋`lk-scheduler`＋`lk-live`（[[0109]]）に対し、`cmd/lk` の `runMain` を SPIFFE TLS 1.3 mTLS で駆動し、`lk tenant create` → `lk apply -f workload.lkal` → `lk diff`（終了コード `0`）→ 変更後 `lk diff`（終了コード `4`）→ `lk plan --detailed-exitcode`（終了コード `4`）→ `lk apply --exact` → 別 `--field-manager`（`user:<user>/<other>`）からの衝突（終了コード `3`）→ `lk explain` → `lk adopt` → `lk watch` → `lk delete` の一連のシナリオを通す（実コンテナ上の `lk logs` E2E は [[0114]]・[[0122]] と連携して検証する）。

検証コマンド：

```sh
lkal schema check cmd/lk/config.schema.lkal
go test ./cmd/lk/...
go test -tags etcd ./cmd/lk/...
```

**Lean 4 定理主張の扱い**：`cmd/lk` は既存の `core/wire`・`core/resource/ownership`・`core/resource/patch`・`LKAL` ライブラリを呼び出すクライアント CLI であり、形式モデルや不変条件を変更しないため、**本 ADR によりユーザーが `spec/Nayutar/Statements/` へ追加すべき新規 Lean 定理主張はなく、保護対象 Lean ファイルの変更もない**。

## 根拠（調査結果・出典）

### 内部不変条件・既存実装の検証

- **ワイヤクライアントの既存契約**：`core/wire/client.go:38-55, 132-542` が `Create`・`Get`・`List`（単一スナップショット自動ページング、`core/wire/client.go:183-232`）・`Update`・`Patch`・`Delete`・`Apply`・`ApplyExact`・`Prune`・`Explain`・`Adopt`・`Release`・`Watch`（`core/wire/client.go:501-542`）をすべて提供しており、`cmd/lk` は独自の HTTP 組み立てを行わず `wire.Client` を直接利用できる。
- **構造化診断と所有権契約**：`core/wire/errors.go:36, 149-165, 513-577` が `K101`–`K604`・`KindCasConflict`・`Diagnostics{Code, Path, Reason, NextAction}` を LKAL-JSON で運んでおり、`lk plan`/`lk apply`/`lk explain` の機械可読エラー表示と終了コード分類（`2` vs `3` vs `1`）をサーバ応答から無損失に導出できる。
- **SPIFFE 主体と `ActorID` 規則**：`core/identity/identity.go:19-36, 128-207` および `core/resource/objects.go:41-47, 163-185` が「`spiffe://` 接頭辞 `ActorID` は検証済み `unit` 主体専用」と `ScopeResolver` によるサーバ側解決の契約を定めている。利用者の `ActorID` を `user:<user>` / `user:<user>/<fieldManager>` とすることで、この契約と `SPIFFE-ID.md` §2.2 のフラグメント禁止規則の双方を満たす。
- **既存 CLI の引数誤り終了コード**：`cmd/lk-node/main.go:111-125` が引数・入力検証エラーに終了コード `2` を用いており、`lk` の終了コード表（`2`＝入力／構文誤り、`4`＝差分あり）は既存 CLI と整合しつつ POSIX 慣習とも衝突しない。
- **低トークン内省の方向性**：[[0081]] 決定 2 が定める 4 機能（コンパクトスキーマ照会、副作用なしドライラン `plan`/`diff`、`explain`、構造化エラー診断）と `lk schema`/`plan`/`diff`/`explain` が 1 対 1 に対応する。

### 一次資料（外部出典）

- Kubernetes 公式ドキュメント（v1.37 系基準）「Organizing Cluster Access Using kubeconfig Files」：複数クラスタ・ユーザー・デフォルト対象を `contexts` と `current-context` で整理し、`--kubeconfig` > `$KUBECONFIG` > 既定パスおよび `--context` で解決する設計モデル（Nayutar では形式を LKAL＋スキーマ検証へ置き換え、namespace を tenant に置換）。
  - https://kubernetes.io/docs/concepts/configuration/organize-cluster-access-kubeconfig/
- Kubernetes 公式ドキュメント「Server-Side Apply」：宣言適用とフィールド所有者追跡をクライアント側アノテーションではなくサーバ側で一元管理する設計（Nayutar では `--force-conflicts` を排除し [[0013]]・[[0030]]・[[0094]] の葉パス所有権 `Apply`/`ApplyExact`/`Adopt`/`Release` でより厳密に実現）。
  - https://kubernetes.io/docs/reference/using-api/server-side-apply/
- Kubernetes 公式ドキュメント「`kubectl diff`」：適用前のドライラン比較概念と終了コード規約（`kubectl diff` は `0`=差分なし・`1`=差分あり・`>1`=エラーだが、CI パイプラインで一般エラー `1` と混同される既知の罠があるため、本 ADR では差分ありを独立の `4` に分離した）。
  - https://kubernetes.io/docs/reference/kubectl/generated/kubectl_diff/

## 検討した代替案

1. **`lk apply` の既定を `ApplyExact` にし、宣言から消えた葉を常に自動削除する案**
   - **不採用理由**：[[0013]] 決定 4 および保護定理 `apply_never_deletes_leaves`（`spec/Nayutar/Statements/Ownership.lean:108`）が定める「`Apply` は葉を削除しない」契約と利用者の期待を裏切る。部分宣言をうっかり `lk apply -f` したときに既存の自己作成葉が消える事故を防ぐため、既定を安全な `Apply` とし、退役葉の原子的削除は `--exact`（`ApplyExact`）または `lk prune` の明示指定とする。
2. **`lk plan` / `lk diff` をクライアント側ローカル計算のみで実装する案**
   - **不採用理由**：既定値補完（`schema.Complete`）・`SpecValidator`（[[0101]]）・`Ref` 認可と存在検査（[[0026]]）・葉パス所有権判定（[[0030]]・[[0094]]）・Cedar 認可（[[0112]]）を CLI に二重実装することになり、`lk-gate` との版ずれや認可情報の欠落で「`plan` は通ったが `apply` で落ちる」乖離を生む。サーバ側 `?dryRun=true` により真実源を `lk-gate` に一元化する。
3. **`lk logs` で CLI から配置先 `lk-node` へ直接接続する案**
   - **不採用理由**：利用者の端末から全ワーカーノードのネットワークへ直接到達できる前提を要求してしまい、ネットワーク分離と最小権限に反する。また `lk-node` 側に全ユーザー・全テナントの Cedar 認可と `unit` 所属検査を持ち込むことになり、[[0109]]・[[0112]] の「全 API 呼び出しを `lk-gate` で認証・認可する」不変条件を破る。
4. **`--field-manager` の値をそのまま `ActorID` として信頼する案、または SPIFFE URI に `#<label>` フラグメントを付ける案**
   - **不採用理由**：前者は他ユーザー・`controller:workload`・`node:*` の `ActorID` 詐称を許す。後者は `core/resource/objects.go:183` の「`spiffe://` `ActorID` は `unit` 専用」規則と `SPIFFE-ID.md` §2.2 のフラグメント禁止規則の双方に反する。`lk-gate` が `user:<user>` / `user:<user>/<fieldManager>` へ束縛することで安全かつ仕様整合的に解決できる。
5. **`lk diff` の「差分あり」終了コードを `kubectl diff` と同じ `1`（または `kisage` と同じ `2`）にする案**
   - **不採用理由**：`1` は一般実行時エラーと、`2` は POSIX・`cmd/lk-node` の引数／構文誤りと衝突し、CI や AI エージェントの終了コード判定を曖昧にする。非衝突な `4` を割り当てることで、`0`（差分なし）・`4`（差分あり）・`3`（所有権衝突）・`2`（入力誤り）・`1`（実行時障害）を一意に識別できる。
6. **ローカル開発向けに `allowInsecureH2C` 設定欄を残す案**
   - **不採用理由**：プロダクト全体で `h2c` を排除する方針（[[0111]]・[[0112]]）に反し、認証バイパスや誤設定による平文接続の余地を製品設定スキーマに残してしまう。開発・試験環境でも [[0111]] の組み込み CA が即座に短命 SVID を発行できるため、CLI は常時 TLS 1.3 mTLS のみとする。

## 影響とトレードオフ

- **得るもの**：
  - LKAL 統一・YAML ゼロ・`--force` ゼロ・`h2c` ゼロの原則を損なわず、Kubernetes の `kubectl` に相当する操作系（適用・取得・監視・削除・内省・差分・ログ・管理）が揃う。
  - 構造化 `lkal-json` 出力と非衝突な終了コード（`0`/`1`/`2`/`3`/`4`）により、人間・CI・AI 運用エージェントが同一の CLI を曖昧さなく駆動できる。
  - `lk-gate` への `?dryRun=true` とログ中継により、クライアントを薄く保ちつつセキュリティ境界とスキーマ真実源を一元化できる。
- **失うもの・コスト**：
  - `lk-gate` に `?dryRun=true` と `unit/{name}/logs` 中継エンドポイントの実装が必要になる（[[0109]]・[[0112]]・[[0114]] と協調して実装する）。
  - `kubectl` 経験者にとっては、YAML 不可・`--force` 不可・`diff` 終了コード `4` の違いを学ぶ必要がある（ただし `lk` のエラーメッセージとヘルプで明示案内する）。
- **引き受けるリスクと今後の検証ゲート**：
  - 大規模クラスタでの大量オブジェクト一覧や同時 `logs -f` ストリーム時の `lk-gate` 中継帯域負荷は G1 物理オラクル（[[0082]]）で計測し、必要に応じて接続数上限やレート制限（`core/wire/AGENTS.md` の未実装項目）を調整する。
  - G2 の LKAL-CBOR（[[0012]]）および検証済み KRM 取り込み CLI（[[0081]] 決定 3）は、`lk` の設定・コンテキスト・認証基盤を共有しつつ別 ADR で拡張する。

## 関連ADR

- [[0001]]：動かさない前提（Kubernetes 本格代替・LKAL 統一・YAML 禁止）
- [[0012]]・[[0029]]：HTTP/2 LKAL-JSON ワイヤ形式、`core/wire.Client`、`core/resource/patch.Diff`
- [[0013]]・[[0030]]・[[0052]]・[[0094]]：葉パス所有権（`--force` 禁止）、`Apply`/`ApplyExact`/`Prune`/`Explain`/`Adopt`/`Release`、`K101`–`K604`、`CreateOnly`
- [[0025]]：リソース封筒（`meta/group`・`meta/kind`・`meta/name` 規則）
- [[0027]]・[[0095]]：LKAL v0.3 スキーマによる設定・リソース検証
- [[0081]]：低トークン内省・計画インターフェース（`schema`/`plan`/`diff`/`explain`）と検証済み KRM 変換の分離
- [[0089]]：複数コンテナ `unit`（`lk logs -c` 必須規則の根拠）
- [[0092]]：`/sys/node-health/<node>` による `cordon`/`uncordon`
- [[0093]]：SPIFFE ID・Cedar 主体・`ActorID` の 1 対 1 写像と `unit` 専用 `spiffe://` 接頭辞保護
- [[0101]]：種別固有 `SpecValidator`（`?dryRun=true` 評価に含む）
- [[0107]]：`lk-gate` の実 `ApplyExact` と `apply-exact?dryRun=true` が共有するストア非依存計画関数 `core/resource.PlanApplyExactDocument`
- [[0109]]：制御面プロセス分離（`lk-gate`・`lk-reconciler`・`lk-scheduler`・`lk-live`）、`lk-gate` の `/sys`・`?dryRun=true`・`/logs` ルート定義
- [[0111]]：組み込み CA・X.509-SVID 証明書／鍵・ワンタイム join トークン・SVID → `ActorID` 対応（`lk` クライアント設定と `lk join-token` の前提）
- [[0112]]：SPIFFE TLS 1.3 mTLS 認証・サーバ側 Cedar 認可（`GetLogs`・`BindHostPort`・`BreakGlassWrite`・`?dryRun=true` 実書込同等認可）・`ScopeResolver` による `user:<user>[/<fieldManager>]` 束縛
- [[0114]]：`lk-node` デーモンモードとコンテナログ記録（`address`・`application/x-ndjson`）・`lk-gate` 向けログ取得エンドポイント
- [[0116]]：ホストポート公開と `unit`/`workload`/`job` の `hostPort` 宣言に対する `BindHostPort` 必須認可（`lk apply`/`plan`/`diff` の対象）
- [[0117]]：`storage.nayutar/volume` のノード恒久喪失時強制解放（`lk volume force-release`、`ForceReleaseVolume`）
- [[0119]]：`spec/initContainers`（`lk logs -c` 明示指定の対象）
- [[0122]]：汎用マルチサービス標本アプリを用いた G1 前 E2E オラクル（`lk` を用いた E2E 検証）
- [[0123]]：弁別子切替時の非活性未所有空レコード除去（`apply-exact?dryRun=true` が呼び出す `core/resource.PlanApplyExactDocument` に含まれる）
- [[0124]]：`/sys/tenant-networks` のクラスタ全体テナント CIDR（`lk tenant-network` 管理サブコマンドの対象）
