# Nayutar

[English](README.md) | **日本語**

Nayutar は、**Kubernetes の本格的な代替**を目指すコンテナオーケストレータです。まだ初期の段階です。中核のライブラリ群、最小ワークロード／コントローラライブラリ、および単一ユニットのコンテナ実行は作って検証してありますが、コントロールプレーンのサーバ実行ファイル、フルスケジューラ、クラスタ操作用 CLI はこれから作ります。

> [!IMPORTANT]
> **Nayutar でクラスタにワークロードをデプロイすることは、まだできません。** API サーバの実行ファイル、クラスタ操作用の CLI、フルスケジューラはなく、ワークロード／配置コントローラも現在は Go ライブラリとしてのみ存在します。
>
> いまの Nayutar は Go のライブラリ群（ストア、テナントの隔離、watch キャッシュ、ノードの障害検知、葉パス所有権つきのリソースモデル、HTTP/2 ワイヤ層、シミュレーション境界、containerd の直接駆動、既定拒否の `nftables` ネットワークポリシー、最小ワークロード種別、2 層コントローラ SDK、KRM ↔ LKAL 変換）と、手元の `.lkal` ファイルから 1 つのコンテナユニットを動かす `lk-node` です。Go からライブラリを呼び出すことと、それらを検証する検査を実行することができます。この README はその手順を示します。

## 目次

- [使い始める](#使い始める)
- [出てくる言葉](#出てくる言葉)
- [あるものと、まだ無いもの](#あるものとまだ無いもの)
- [検証のしかた](#検証のしかた)
- [ロードマップ](#ロードマップ)
- [ディレクトリ構成](#ディレクトリ構成)
- [さらに知るには](#さらに知るには)
- [先行研究と関連プロジェクト](#先行研究と関連プロジェクト)

## 使い始める

手順 1 と 2 に必要なのは、Go 1.27.3 以上だけです。手順 3 と 4 は任意で、それぞれツールがもう 1 つ要ります。

### 1. コードを取得して試験を走らせる

```sh
git clone https://github.com/Kaikei-e/Nayutar.git
cd Nayutar
go test ./...
```

すべてのパッケージが `ok` で終われば成功です。この手順に etcd と Lean は要りません。

### 2. 最初のオブジェクトを保存する

次のプログラムは、テナントを登録し、リソースの kind を 2 つ宣言し、それぞれのオブジェクトを 1 つずつ保存します。インメモリのストアを使うので、何も起動しておく必要はありません。

clone したディレクトリの中に、`tour/main.go` として保存します。

```go
package main

import (
	"context"
	"fmt"
	"log"

	lkal "github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/refs"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
)

// A schema says what a kind of resource may contain.
const workloadSchema = `@lkal "0.1"
lkal-schema = "0.3"

root {
  field "spec" {
    type = .record
    field "replicas" { type = .int, min = 0, default = 2 }
    field "image" { type = .string, required = true }
    field "creds" { type = .ref, targets = [&secret] }
  }
}
`

const secretSchema = `@lkal "0.1"
lkal-schema = "0.3"

root {
  field "spec" {
    type = .record
    field "data" { type = .string }
  }
}
`

// A declaration is what a person writes.
const secret = `@lkal "0.1"

meta { kind = "secret", name = "db-creds" }
spec { data = "s3cr3t" }
`

const workload = `@lkal "0.1"

meta { kind = "workload", name = "web" }
spec {
  image = "ghcr.io/acme/web:1.5.0"
  creds = &secret/%s
}
`

type allowAll struct{}

func (allowAll) Authorize(refs.Request) bool { return true }

func main() {
	ctx := context.Background()

	registry := tenant.NewRegistry(memstore.New())
	must(registry.Register(ctx, "acme"))
	view, err := registry.View(ctx, "acme")
	must(err)

	objects := resource.NewObjects(view, resource.Config{
		Tenant: "acme",
		Schemas: resource.Schemas{
			"workload": kind("workload.schema.lkal", workloadSchema),
			"secret":   kind("secret.schema.lkal", secretSchema),
		},
		Authorizer: allowAll{},
	})
	alice := identity.Principal{Type: "User", ID: "alice"}

	// A reference to an object that does not exist is rejected.
	_, err = objects.Create(ctx, alice, parse(fmt.Sprintf(workload, "missing")))
	fmt.Println("dangling reference:", err)

	_, err = objects.Create(ctx, alice, parse(secret))
	must(err)
	created, err := objects.Create(ctx, alice, parse(fmt.Sprintf(workload, "db-creds")))
	must(err)

	out, err := resource.Encode(created)
	must(err)
	fmt.Printf("created: %s\n", out)
}

func kind(name, src string) *resource.KindSchema {
	ks, err := resource.CompileKindSchema(name, []byte(src))
	must(err)
	return ks
}

func parse(src string) lkal.Record {
	f, err := lkal.Parse("input.lkal", []byte(src))
	must(err)
	return f.Data()
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
```

実行します。

```sh
go run ./tour
```

```text
dangling reference: refs: notFound: spec/creds &secret/missing: target object not found
created: {"$lkal":"0.1","meta":{"kind":"workload","name":"web","uid":"bad176a3-5652-4b0b-92a2-fe9ad3e8b27c","generation":1,"revision":4},"spec":{"image":"ghcr.io/acme/web:1.5.0","creds":{"$ref":"secret/db-creds"},"replicas":2}}
```

`uid` は実行のたびに変わります。ここでは、宣言に書いていないことが 3 つ起きています。

- **壊れた参照は拒否されました。** 最初の workload は存在しない secret を指していたので、書き込みは失敗し、何も保存されませんでした。
- **既定値が補われました。** 宣言に `replicas` はありません。スキーマが既定値を 2 と定めているので、保存されたオブジェクトは `replicas: 2` を持ちます。
- **サーバが決める欄が入りました。** `uid`・`generation`・`revision` はストアが決めます。これらを設定しようとする書き込みは拒否されます。

この例は、すべての参照を許可しています。[`core/resource/refcedar`](core/resource/refcedar) に、[Cedar](https://docs.cedarpolicy.com/) のポリシーで判定する認可の実装があります。

終わったら `tour` ディレクトリを消してください。API は安定しておらず、これから変わります。

### 3. 同じプログラムを etcd で動かす（任意）

ストアは契約であり、etcd はその実装の 1 つです。この手順には etcd v3.6.16 が要ります。

etcd をダウンロードし、その場所を Nayutar に伝えます（Linux x86-64 の例）。

```sh
curl -fsSL https://github.com/etcd-io/etcd/releases/download/v3.6.16/etcd-v3.6.16-linux-amd64.tar.gz | tar xz
export NAYUTAR_ETCD_BIN="$PWD/etcd-v3.6.16-linux-amd64/etcd"
```

3 メンバーのクラスタを手元で起動し、そのまま動かしておきます。メンバーは [`config/dev.lkal`](config/dev.lkal) に宣言してあります。

```sh
go run ./cmd/dev-etcd -data-dir "$(mktemp -d)"
```

`tour/main.go` の `memstore` の import を、次の 2 行に置き換えます。

```go
	"github.com/Kaikei-e/Nayutar/core/store/etcdstore"
	clientv3 "go.etcd.io/etcd/client/v3"
```

登録簿を作っている行を、次のように置き換えます。

```go
	client, err := clientv3.New(clientv3.Config{Endpoints: []string{"http://127.0.0.1:12379"}})
	must(err)
	defer client.Close()
	registry := tenant.NewRegistry(etcdstore.New(client))
```

別のターミナルで `go run ./tour` を実行します。出力は同じで、キーは etcd に入っています。

```sh
etcd-v3.6.16-linux-amd64/etcdctl --endpoints=http://127.0.0.1:12379 get --prefix / --keys-only
```

```text
/sys/tenants/acme
/t/acme/o/core/secret/db-creds
/t/acme/o/core/workload/web
/t/acme/own/core/secret/db-creds
/t/acme/own/core/workload/web
/t/acme/ref/secret/db-creds/workload/web
```

テナントが持つものは、すべて `/t/acme/` の下にあります。`o/` がオブジェクト本体、`own/` が同じトランザクションで書かれた葉パスごとの所有権、`ref/` が `web` から `db-creds` への参照を記録する逆参照索引です。

etcd があれば、メンバーを停止させたりネットワークを分断したりする試験も実行できます。

```sh
go test -tags etcd ./core/store/... ./core/liveness/ ./core/resource/ ./core/wire/ ./core/controller/
```

### 4. 仕様を検査する（任意）

手順 2 で見た振る舞いは、Lean 4 で仕様として書いてあります。この手順には、[`elan`](https://github.com/leanprover/elan) で入れた Lean が要ります。elan は、リポジトリが固定している版を自動で入れます。

```sh
# Lean のモデルと証明をビルドする
(cd spec && lake build)

# 乱数で作った操作を Go のコードと Lean のモデルの両方で実行し、結果を比べる
go test -tags drt ./core/drt/...
```

もう 1 つの検査は、それぞれの証明が、メンテナが書いたとおりの定理を証明していることを確かめます。これには `bwrap`（非特権ユーザー名前空間を使える [bubblewrap](https://github.com/containers/bubblewrap)）が要ります。

```sh
(cd spec && lake comparator)
```

検証コマンドの全体は [`AGENTS.md`](AGENTS.md#検証コマンド) にあります。

## 出てくる言葉

| 言葉 | 意味 |
| --- | --- |
| **LKAL** | 宣言と設定を書く言語（`.lkal`）です。Kubernetes が YAML を使うところで、Nayutar は LKAL を使います。[LKAL](https://github.com/Kaikei-e/LKAL) を参照してください。 |
| **テナント** | 隔離の単位です。テナントが持つキーは、すべて `/t/<tenant>/` の下にあります。 |
| **kind** | リソースの種類です。`workload` や `secret` などがあり、それぞれをスキーマで定義します。 |
| **封筒** | すべてのリソースに共通の形です。`meta`（識別）、`spec`（望む状態）、`status`（観測した状態）から成ります。 |
| **参照** | あるオブジェクトから別のオブジェクトを指す、型のついたポインタです。`&secret/db-creds` と書きます。書き込み時に検査され、テナントの外は指せません。 |
| **葉パス所有権** | `meta/labels` と `spec` の末端の欄ごとに所有者を最大 1 つ記録する仕組みです。`/t/<tenant>/own/...` に分けて保存し、複数のアクターが互いの欄を上書きせずに `apply` や `prune` できるようにします。 |
| **ストア契約** | すべてのバックエンドが実装するインターフェースです。etcd v3 API から Lease を除いたサブセットで、`memstore` と `etcdstore` が実装しています。 |
| **DRT** | 差分ランダム試験です。同じランダムな操作を Go のコードと Lean のモデルの両方で実行し、結果が一致することを確かめます。 |
| **検証ゲート** | プロジェクトの段階です。G0 から G4 まであり、測定できる合格条件を満たすと合格です。 |
| **ADR** | [`docs/ADR/`](docs/ADR/) にある決定記録です。設計判断はすべて、コードを書く前にここに書きます。 |

## あるものと、まだ無いもの

次のものは、試験つきの Go ライブラリと、手元の `.lkal` ファイルから単一のコンテナユニットを動かす `lk-node` です。API サーバの実行ファイルはまだありません。

| 領域 | 何をするか | コード |
| --- | --- | --- |
| ストア契約 | etcd v3 API から Lease を除いたサブセットです。インメモリの実装と etcd v3.6 のアダプタがあります（`ErrTooLarge`・`ErrInvalidArgument` の未適用を保証）。 | [`core/store`](core/store) |
| 保存時暗号化 | `store.Store` を包み、`NYTRENC1` 単一エンベロープ AES-256-GCM で対象キー（既定はテナントの `core/secret` と `/sys/ca/signers/`）を透過暗号化・復号し、ローカル KEK 鍵リングと再暗号化補助を備えます。 | [`core/store/crypto`](core/store/crypto) |
| テナントのキー空間 | テナントのキーをすべて 1 つの接頭辞の下に置きます。登録簿が書き込みをフェンスするので、テナントの削除後に届いた書き込みは拒否されます。 | [`core/store/keyspace`](core/store/keyspace)、[`core/store/tenant`](core/store/tenant) |
| watch キャッシュ | 読み取り、リビジョン指定のスナップショット、watch をメモリから返します。キャッシュはテナントと kind の組ごとに 1 つです。 | [`core/store/watchcache`](core/store/watchcache) |
| Lease なしリーダ選出 | `/sys/leaders` 下の Lease なし 2 キー CAS リーダ選出、`term` の `modRev` フェンス、およびゲートレプリカの心拍追跡を備えます（[ADR 0110](docs/ADR/0110-decide-how-control-plane-controllers-and-the-scheduler-run-replicated-without-store-leases.md)、`accepted`）。 | [`core/leader`](core/leader) |
| 組み込み CA と参加トークン | 組み込み 2 層 PKI、X.509-SVID の発行と検証、PKCS #10 CSR の検証、ワンタイムノード参加トークン、4 段階の CA ローテーション、更新スケジューリング補助を備えます。 | [`core/ca`](core/ca) |
| ワークロード主体と SPIFFE ID | 7 種別の正準 SPIFFE ID の解析・整形、Cedar `Principal` への 1 対 1 写像、全 8 所有権書き込み入口で強制する予約接頭辞付き単射 `ActorID` 写像（`DefaultActorID`・`ValidateActorBinding`）および非 `Nayutar::Unit` 静的 Cedar エンティティの `Nayutar::Tenant` 祖先禁止（[ADR 0131](docs/ADR/0131-enforce-injective-prefix-partitioned-actorid-mapping-at-ownership-entrances-and-forbid-non-unit-cedar-tenant-ancestors.md)、`accepted`）、`CheckTenant`、予約主体判定 `IsReservedPrincipalType` を純粋関数で提供します（Lean モデルと DRT 対照つき）。 | [`core/identity`](core/identity) |
| ノードの死活監視 | メモリに持った心拍から故障したノードを検知し、確定した状態の変化だけをストアに書きます。 | [`core/liveness`](core/liveness) |
| ノード健全性と cordon | `/sys/node-health/<node>` 下のクラスタ共通ノードデバイス・リンク健全性と新規配置除外（cordon）を CAS 遷移と空レコード自動削除で管理します。 | [`core/nodehealth`](core/nodehealth) |
| ホストポート登録簿 | unit 配置向けの `/sys/host-ports/...` 競合なしホストポート割当記録、許可範囲検査、および CAS 差分計画を管理します。 | [`core/hostport`](core/hostport) |
| リソースの封筒と Patch | すべてのリソースの形（`meta`・`spec`・`status`）を固定し、意図の書き込みと状態の書き込みを分け、両方の入口に対するパス単位の Patch と Diff を備えます。 | [`core/resource/envelope`](core/resource/envelope)、[`core/resource/patch`](core/resource/patch) |
| kind のスキーマと順序付き集合 | LKAL v0.3 スキーマで kind ごとに内容を検査（作成経路限定の `meta` 部分スキーマ検査 `KindSchema.validateMeta` を含む）し、既定値を補い、参照の規則を導き、順序付きレコード集合（`order` 葉）を検査します。 | [`core/resource`](core/resource)、[`core/resource/orderedset`](core/resource/orderedset) |
| 参照の検査 | 追加された参照（および任意の Cedar ポリシー）を書き込み時に検査し、オブジェクト本体および逆参照索引と同じトランザクションで書きます。 | [`core/resource/refs`](core/resource/refs)、[`core/resource/refcedar`](core/resource/refcedar) |
| 葉パス所有権と書き込み契約 | 葉パスごとの所有権を圧縮トライとして `/t/<tenant>/own/...` に格納し、本体・所有権・逆参照を 1 回の CAS トランザクションで更新します（`apply`・`apply-exact`・`prune`・`adopt`・`release`・`explain`）。全 11 書き込み入口（`Create`・`Update`・`UpdateStatus`・`Patch`・`PatchStatus`・`Apply`・`Prune`・`ApplyExact`・`Adopt`・`Release`・`Delete`；`ApplyExact` は [ADR 0094](docs/ADR/0094-add-an-atomic-apply-and-prune-entrance-to-leaf-path-ownership-and-use-it-in-the-workload-controller.md) で追加）で、失敗した `Txn` は [ADR 0126](docs/ADR/0126-map-post-rejection-tenant-and-leader-fence-read-failures-to-errreadfailed-instead-of-k502-across-all-eleven-write-entrances.md) が確定した 5 類除外（`leader.ErrStaleTerm`［[ADR 0110](docs/ADR/0110-decide-how-control-plane-controllers-and-the-scheduler-run-replicated-without-store-leases.md)］、`tenant.ErrFenced`、フェンス再読込障害 `tenant.ErrFenceReadFailed`・`leader.ErrFenceReadFailed`［`ErrReadFailed` に写像］、`store.ErrTooLarge`、`store.ErrInvalidArgument`）を除き結果不明 `K502` を返し、`Txn` 前の読み取り失敗は `ErrReadFailed`、対象不在の版付き `Apply`/`ApplyExact`/`Prune` は版競合として返し、`Apply` に `CreateOnly` 前提を備えます（[ADR 0052](docs/ADR/0052-extend-object-writes-with-indeterminate-outcomes-on-every-entrance-a-revision-conflict-for-absent-targets-and-a-create-only-apply-precondition.md)・0094・0110・0126、いずれも `accepted`）。 | [`core/resource/ownership`](core/resource/ownership)、[`core/resource`](core/resource) |
| HTTP/2 ワイヤ層 | リソース、Patch、所有権サブリソースの読み書きと watch を、単一行 LKAL-JSON の HTTP/2（`h2` と prior-knowledge `h2c`）で扱うハンドラと Go クライアントです。`K502` をコード付き HTTP 503、`ErrReadFailed` をコードなし HTTP 503、`leader.ErrStaleTerm` を HTTP 412 `staleTerm`、対象不在の版付き `Apply`/`ApplyExact`/`Prune` や `createOnly` 衝突を HTTP 409 `casConflict` に写します。 | [`core/wire`](core/wire) |
| ノードのコンテナ実行 | CRI と `PodSandbox` を使わず containerd v2.3（LTS 系列）を直接駆動し、Linux `netns` と CNI プラグインの連鎖を管理し、失敗時は逆順（LIFO）で解放します。ワークロードの `mounts` は `bind`/`tmpfs` に制限し、`nosuid`/`nodev` 強制・テナント別 `mountPolicy` 許可リスト・Linux `openat2` ホストパス検証を強制します（[ADR 0127](docs/ADR/0127-restrict-workload-mount-types-options-host-bind-paths-with-a-tenant-scoped-node-allowlist-and-reject-k8smap-hostpath.md)、`accepted`）。 | [`core/node`](core/node)、[`cmd/lk-node`](cmd/lk-node) |
| 既定拒否のネットワークポリシー | `br_netfilter` に頼らずテナント別ブリッジ（`nbr-*`）でテナントを分け、異テナント間は送信・受信の双方向許可を求め、`nft -f -` で `nftables` の規則（送信元・ブリッジ族・ホスト入力ガード、および特定 `hostIP` hostPort DNAT 規則の `fib daddr type local` と `sim.Net.InterfaceAddrs()` ローカルアドレス事前検査［[ADR 0128](docs/ADR/0128-require-local-address-locality-in-hostport-dnat-rules-and-node-preflight-via-sim-net.md)、`accepted`］を含む）を原子的に適用します。 | [`core/netpol`](core/netpol) |
| シミュレーション境界 | 時計・通信・ディスク・乱数を `core/sim` のインターフェースに通し（AST 検査で強制）、決定論的イベントキューで複数サブシステムの障害シナリオを再生します。 | [`core/sim`](core/sim)、[`core/sim/clustersim`](core/sim/clustersim) |
| ワークロード種別 | `workload`・`unit`・`secret`・`configmap` の最小 LKAL v0.3 スキーマ（派生 unit 名が 63 バイトのノードユニット ID 上限に収まるよう `workload.schema.lkal` に作成経路限定の 59 バイト `meta/name` 上限を含む；[ADR 0071](docs/ADR/0071-bound-workload-names-to-59-bytes-so-that-every-derived-unit-name-is-a-valid-node-unit-id-and-object-name.md)・[ADR 0088](docs/ADR/0088-enforce-kind-level-meta-schema-validation-on-creation-and-apply-max-length-59-to-workload-meta-name.md)、`accepted`）を定義し、親所有部分木と配置部分木を分離してノード定義へ写像します。 | [`core/work`](core/work) |
| コントローラ SDK | Go の `specRank` 単調性性質試験を備えた 2 層の純粋調整核（`workload`・`placement`）、クライアント境界限定の fail-closed な `InScope`（深いコピーと `RefSourceKinds`）、読み取り失敗と分離した 3 類の書き込み失敗処理（版競合／結果不明 `K502`／fail-closed）、依存入力の再評価と `CreateOnly` を備えた 5 入口 RoC、キーごとの指数バックオフ再投入と定期再同期を担う同期的な `RunnerCore`、および純粋核による status 理由記録つきの fail-closed 継続実行を備えます（[ADR 0051](docs/ADR/0051-redefine-the-controller-sdk-contract-with-client-side-scoping-three-class-write-failure-handling-with-requeue-and-a-stated-progress-assumption.md)・[ADR 0069](docs/ADR/0069-factor-the-controller-runner-s-enqueue-mapping-per-key-step-and-requeue-decision-into-a-synchronous-part-shared-by-the-production-runner-and-the-clustersim-harness.md)、`accepted`；製品実行ファイルには未配線）。 | [`core/controller`](core/controller) |
| KRM ↔ LKAL 変換 | Kubernetes v1.37 の 5 種別の KRM と Nayutar 封筒を純粋に往復変換し、strict モードでは暗黙の損失を拒否、oracle モードでは破棄欄を記録します（`hostPath` ボリュームは未対応機能として拒否；[ADR 0127](docs/ADR/0127-restrict-workload-mount-types-options-host-bind-paths-with-a-tenant-scoped-node-allowlist-and-reject-k8smap-hostpath.md)、`accepted`）。 | [`core/k8smap`](core/k8smap) |

まだ作っていないもの：

- **API サーバの実行ファイル、認証・認可配線、クラスタ操作用の CLI。** HTTP/2 のハンドラとクライアント（`core/wire`）、組み込み CA・X.509-SVID ライブラリ（`core/ca`）、SPIFFE ID・Cedar 主体写像ライブラリ（`core/identity`）、および手元の `.lkal` ファイルを読む `lk-node` はありますが、コントロールプレーンのサーバ実行ファイル、サーバ側の mTLS 認証と Cedar 認可配線（[ADR 0112](docs/ADR/0112-authenticate-every-api-call-with-spiffe-mtls-and-authorize-it-server-side-with-cedar-including-node-restriction.md)、`proposed`）、`/x/` へのスキーマ保存、クラスタ CLI はまだありません。
- **テナント間の `Export` と `Binding`**（`identityHash` の検証つき）。テナント内の参照検証つき読み取りは `core/controller` にあり、テナント越境 `Binding` の検証は拡張点として残しています。
- **フルスケジューラ、実行可能なコントロールプレーン結線、ADR 0046 の残件（`ClassifyWriteError` 統合）、および実クラスタ検証済みの Kubernetes 差分オラクル。** `core/work` と `core/controller` に最小ワークロード／配置ライブラリ、`core/sim/clustersim` に `iter.Pull` コントローラ実行時検証スイート（ADR 0062〜0066・0070・0073・0074 は `accepted`、ADR 0066 の rank/述語 `esr` DRT 実照合は CI/`lake` 待ち）、`core/k8sdiff` に Kubernetes v1.37 向け 33 シナリオの未検証骨格があります（シナリオ別の ADR 0058〜0061・0068・0083〜0086 は `accepted` ですが、[ADR 0048](docs/ADR/0048-withdraw-the-realized-status-of-the-kubernetes-differential-oracle-until-every-scenario-passes-on-a-real-cluster.md) の CI 実クラスタ合格記録はまだありません）。強化した Lean ESR モデルの 19 定理（`Nayutar.Esr`；ADR 0053〜0057・0067・0071・0072 は `accepted`）は証明され `lake comparator` で検査済みですが、[ADR 0046](docs/ADR/0046-correct-the-esr-and-core-claims-of-adr-0039-to-the-model-actually-proved-and-fix-the-conditions-for-strengthening-it.md) に従い、決定 2(e)（本番の `ClassifyWriteError` と DRT 照合対象の判定関数の統合）と置換 ADR（決定 4）が揃うまで強い ESR/CORE の主張は名乗りません。資源量スケジューリング、`lk-node` とコントロールプレーンの接続もまだありません。
- **ノードのストレージ（`CSI Node`）、複数コンテナでの `netns` 共有、複数ノード間の経路制御。**
- **YAML の取り込み CLI**：Helm チャート、Kubernetes のマニフェスト、Compose ファイル（`core/k8smap` は 5 種別のプレーン JSON KRM 木のみを扱い、YAML ファイルは扱いません）。

## 検証のしかた

Nayutar は、1 人の開発者が AI コーディングエージェントと一緒に作っています。エージェントが書いたものを 1 人ですべてレビューすることはできないので、仕様はメンテナが所有し、コードが仕様に合っているかは機械が検査します。

| 検査 | 内容 | いまの範囲 |
| --- | --- | --- |
| **Lean 4 の証明** | 中核の状態機械のモデルを [`spec/`](spec) に置き、それについての定理を証明します。`lake comparator` が、各証明が主張どおりの定理を `[propext, Quot.sound, Classical.choice]` のみで証明していることを確かめます。 | 118 定理：ESR 19（強化モデル：ストア全体の単調 `rev`・kind 別スナップショットキャッシュ・操作単位の呼び出し規律・弱公平性のみの 2 層モデル収束・開いた `envBudget` 仕様・機械閉包・非 stutter 証人・純粋調整核の直接 `InScope` 定理；ADR 0053〜0057・0067・0071・0072 は `accepted`；[ADR 0046](docs/ADR/0046-correct-the-esr-and-core-claims-of-adr-0039-to-the-model-actually-proved-and-fix-the-conditions-for-strengthening-it.md) により決定 2(e) と置換 ADR まで強い ESR/CORE の主張は名乗らない）、所有権 16、ノードライフサイクル 15、封筒・Patch・ネットワークポリシー 各 10、死活監視・順序付き集合 各 9、参照 8、KRM 変換 5、watch キャッシュ 4、枠組みのフィクスチャ 3 |
| **差分ランダム試験** | ランダムな操作を Go のコードと Lean のモデルの両方で実行し、各ステップの結果を比べます。 | 15 スイート、PR では各 1,000 ケース、`main` への push では各 10,000 ケース（etcd `store` DRT は 4 シャード並列、`esr` スイートの既知モデル乖離は 0 件） |
| **線形化可能性検査と障害の注入** | Porcupine で操作の履歴を検査します。毎回の `go test` ではメモリ上で、実物の 3 メンバー etcd クラスタではメンバーの停止、過半数の喪失、ネットワークの分断を起こしながら検査します。 | ストア、watch キャッシュ |
| **etcd 上の契約試験** | メモリ上で通る試験と同じものを、障害を起こさずに実物の 3 メンバー etcd クラスタにかけます。 | ノード登録簿、リソースのオブジェクト、HTTP/2 ワイヤ層、コントローラ SDK（CI の `store-etcd` に配線済み） |
| **決定論的シミュレーション** | `core/sim` を通してシード固定のイベントキュー上で複合障害シナリオを再生し、同一シード 100 回実行でのトレースハッシュ一致を、race 検出器の有無の両方で確かめます。 | クラスタ結合（2 層コントローラを含む `clustersim`）、ノードの死活監視（`livesim`）、ノードライフサイクル（`nodesim`） |
| **実カーネル・ランタイム結合試験** | CI の Linux 上で実物の `containerd` + `runc`、Linux `netns`、CNI ブリッジ、`nftables`（送信元詐称・ブリッジ内 L2・ホスト入力ガードを含む）を動かして確かめます。 | ノード実行（`containerd` 2.3 LTS）、ネットワークポリシー（`nftables` の試験 23 本） |
| **既知の脆弱性の検査** | `govulncheck` をモジュールとその試験に、`drt`・`etcd`・`containerd`・`nftables`・`k8sdiff` のビルドタグも含めてかけ、コードから到達できる脆弱性があれば失敗させます。 | すべての変更 |
| **Kubernetes をオラクルにする** | 振る舞いを Kubernetes v1.37 と比べます。 | `core/k8sdiff`（33 シナリオ）と `k8s-diff.yml` の骨格のみ。シナリオ別の ADR 0058〜0061・0068・0083〜0086 は `accepted` だが、CI の実クラスタでは未検証（[ADR 0048](docs/ADR/0048-withdraw-the-realized-status-of-the-kubernetes-differential-oracle-until-every-scenario-passes-on-a-real-cluster.md)） |

エージェントは証明を書けますが、定理の主張および `Statements/` から推移的に import される Lean モデルに加えて、エージェントハーネス本体・フック配線・`.github/`・定理保護と CI 形の検査は編集できません（[ADR 0130](docs/ADR/0130-protect-agent-harness-hooks-and-ci-workflows-locally-and-gate-harness-rebuilds-on-a-source-manifest.md)、`accepted`）。[`scripts/agent-harness/`](scripts/agent-harness) のフック（ユーザー記録の SHA-256 マニフェスト `scripts/agent-harness/sources.sha256` と一致するソースだけを隔離ステージングでビルドして動かす、差分試験で一致を保つ Go バイナリ [`cmd/nayutar-harness`](cmd/nayutar-harness)）が保護対象の編集を止めるとともに、[`internal/agentharness/policy`](internal/agentharness/policy) の Go/Python 共通回帰コーパスに基づく fail-closed シェルガードを強制し（[ADR 0129](docs/ADR/0129-harden-the-shell-guard-with-fail-closed-parsing-bypass-normalization-and-a-shared-regression-corpus.md)、`accepted`）、[`cmd/check-protected-theorems`](cmd/check-protected-theorems) が保護閉包を Lean 自身の import 解決と突き合わせて検査します（[ADR 0042](docs/ADR/0042-protect-lean-product-models-transitively-imported-by-statements-to-close-adr-0021-review-trigger-4.md)、[ADR 0049](docs/ADR/0049-derive-the-protected-model-closure-from-lean-import-resolution-and-fail-closed-on-unparsed-headers.md)）。GitHub 側では、[`CODEOWNERS`](.github/CODEOWNERS) が仕様・ワークフロー・ガードをメンテナに割り当て、CI・Lean・DRT のワークフローが `main` への PR と push のすべてで走ります。この 3 つのワークフローにパスやイベントの絞り込み、`main` 以外のブランチ、`if:` が入ると、[`core/ci_test.go`](core/ci_test.go) が失敗します。[ADR 0021](docs/ADR/0021-guard-the-trust-root-of-the-theorem-statements-on-the-server-and-run-the-lean-and-drt-workflows-on-every-change.md) は、`main` のルールセットがこれらの検査を必須にして初めて、このサーバ側の守りを成立したものと数えます。その設定はリポジトリの外にあります。

## ロードマップ

作業の単位はリリースではなく、検証ゲートです。

| ゲート | 主題 |
| --- | --- |
| **G0**（現在） | 仕様と試験のハーネス。進行中で、まだ合格していません。 |
| **G1** | 1 クラスタの規模：模擬 10,000 ノード |
| **G2** | 多数のテナントでの規模：模擬 50,000 ノードと 1,000 テナント |
| **G3〜G4** | その先の段階。合格条件はまだ書いていません。 |

ノード数は初期値で、変わることがあります。

### G0 の進み具合

G0 の合格条件は [ADR 0018](docs/ADR/0018-define-the-g0-verification-gate-pass-criteria.md) にあります。次の表は、条件ごとにいま何があるかを示します。ゲートやどの条件についても、満たしたとは主張しません。

| 条件 | いま |
| --- | --- |
| kind 上の Kubernetes v1.37 との差分試験：30 シナリオ以上、偽陽性 0 件 | `core/k8sdiff` と `k8s-diff.yml` に 33 シナリオの骨格あり。シナリオ別の ADR 0058〜0061・0068・0083〜0086 は `accepted` だが、CI の実クラスタ合格記録はまだ無い（[ADR 0048](docs/ADR/0048-withdraw-the-realized-status-of-the-kubernetes-differential-oracle-until-every-scenario-passes-on-a-real-cluster.md)） |
| ストア／watch の Lean–Go DRT：1,000 ケース | `store` と `watchcache` のスイートが CI で走る |
| 所有権 CAS の Lean–Go DRT：1,000 ケース | `ownership` のスイートが CI で走る |
| watch の不変条件 4 件の Lean での証明 | 証明済み：欠落なし、重複なし、順序保存、ブックマーク単調性 |
| 所有権の CAS 版プロトコルモデルの証明 | CAS の Plan とプロトコルについての保護定理 16 件 |
| Lean 4 の抽象状態機械での終端状態到達性（ESR）の証明 | 強化モデル（ストア全体の単調 `rev`・kind 別スナップショットキャッシュ・操作単位の呼び出し規律・弱公平性のみの 2 層モデル収束・開いた `envBudget` 仕様・機械閉包・非 stutter 証人・純粋調整核の直接 `InScope`；ADR 0053〜0057・0067・0071・0072 は `accepted`）で `Nayutar.Esr` の保護定理 19 件を証明し、`lake comparator`（許容公理 `[propext, Quot.sound, Classical.choice]`）で検証済み。`clustersim` コルーチン実行時検証（ADR 0062〜0066・0070・0073・0074 は `accepted`、ADR 0066 の rank/述語 `esr` DRT 実照合は CI/`lake` 待ち）も実装済み。ただし [ADR 0046](docs/ADR/0046-correct-the-esr-and-core-claims-of-adr-0039-to-the-model-actually-proved-and-fix-the-conditions-for-strengthening-it.md) により、決定 2(e)（本番の `ClassifyWriteError` と DRT 照合対象の判定関数の統合）と置換 ADR（決定 4）が揃うまで強い ESR/CORE の主張は名乗らない |
| CI での DRT の流量：PR で 1,000 ケース、マージ後 10,000 ケース | 設定済み |
| 決定論的シミュレータ（数値の条件なし） | `core/sim` と `clustersim`・`livesim`・`nodesim` |

## ディレクトリ構成

```text
.github/                CI のワークフロー、CODEOWNERS、Dependabot
cmd/                    dev-etcd の起動、lk-node の単体実行、保護対象の定理の検査、Go 版エージェントハーネス
config/                 LKAL で宣言した開発環境
core/
  ca/                   組み込み 2 層 PKI、X.509-SVID 発行・検証、ノード参加トークン、CA ローテーション
  controller/           コントローラ SDK：純粋調整核、InScope 制限、RoC、RunnerCore
  drt/                  Go と Lean の差分ランダム試験（etcd 並列シャードを含む）
  hostport/             ホストポート割当登録簿（/sys/host-ports/...）、範囲検査、CAS 差分計画
  identity/             正準 SPIFFE ID 解析、Cedar Principal への 1 対 1 写像と、所有権 ActorID への写像
  k8sdiff/              Kubernetes v1.37 差分オラクルの骨格（実クラスタ未検証）
  k8smap/               Kubernetes v1.37 KRM ↔ LKAL の双方向パス写像変換
  leader/               Lease なし 2 キー CAS リーダ選出と term フェンス
  liveness/             ノードの死活監視：判定、登録簿、シミュレータ
  netpol/               既定拒否のネットワークポリシー、LKAL スキーマ、nftables 適用
  node/                 containerd v2.3 の直接駆動、Linux netns、CNI 連鎖、シミュレータ
  nodehealth/           ノードのデバイス・リンク健全性と配置 cordon 登録簿（/sys/node-health/<node>）
  resource/             封筒、kind スキーマ、参照検査、順序付き集合、Patch、葉パス所有権
  sim/                  シミュレーション境界（Clock・Net・Disk・Rand）、イベントキュー、clustersim
  store/                ストア契約、memstore、etcdstore、crypto、keyspace、tenant、watchcache
  wire/                 HTTP/2 LKAL-JSON ハンドラとクライアント
  work/                 最小ワークロード種別（workload・unit・secret・configmap）とノード橋渡し
docs/ADR/               決定記録（日本語）
internal/agentharness/  nayutar-harness 用の Go ポリシーエンジンとフックアダプタ
scripts/agent-harness/  コーディングエージェント向けのガードのフック
scripts/tests/          ガードと comparator の拒否例の試験
spec/                   Lean 4 のモデル、定理の主張、証明
```

## さらに知るには

- **それぞれの設計を選んだ理由**：[`docs/ADR/`](docs/ADR/) の決定記録にあります。最初に読むのは[動かさない前提](docs/ADR/0001-aim-for-a-full-kubernetes-replacement-on-fixed-premises.md)です。日本語で書いてあります。
- **コードに手を入れる**：[`AGENTS.md`](AGENTS.md) がリポジトリの地図です。領域ごとの決まりと、検証コマンドの全体が載っています。コーディングエージェント向けに書いてありますが、人が読み始める場所としても最適です。
- **脆弱性を報告する**：[`SECURITY.md`](SECURITY.md)。

## 先行研究と関連プロジェクト

Nayutar は、宣言の [LKAL](https://github.com/Kaikei-e/LKAL)、所有権モデルの [kisage](https://github.com/Kaikei-e/kisage)、決定記録の [DocDag](https://github.com/Kaikei-e/DocDag)、[etcd](https://etcd.io/)、[containerd](https://containerd.io/)、[CNI](https://www.cni.dev/)、[nftables](https://www.netfilter.org/projects/nftables/)、[Lean 4](https://lean-lang.org/) と [`comparator`](https://github.com/leanprover/comparator)、[Cedar](https://github.com/cedar-policy/cedar-go)、[Porcupine](https://github.com/anishathalye/porcupine) の上に成り立っています。

個々の設計は、次の仕様と研究を参照しています。出典の詳細は決定記録にあります。

| 設計 | 出典 |
| --- | --- |
| watch キャッシュからの一貫した読み取り | [KEP-2340](https://github.com/kubernetes/enhancements/blob/master/keps/sig-api-machinery/2340-Consistent-reads-from-cache/README.md) |
| ストリーミングの watch list | [KEP-3157](https://github.com/kubernetes/enhancements/blob/master/keps/sig-api-machinery/3157-watch-list/README.md) |
| API の Export、Binding、identityHash | [kcp](https://docs.kcp.io/kcp/main/concepts/apis/exporting-apis/) |
| 隔離の境界を越える参照の攻撃 | ["Breaking the Bulkhead"、NDSS 2026](https://arxiv.org/abs/2507.03387) |
| φ accrual 障害検知器 | [Hayashibara ほか、SRDS 2004](https://doi.org/10.1109/RELDIS.2004.1353004)、[Apache Pekko](https://github.com/apache/pekko) |
| 間接的な確認 | [SWIM、Das ほか、DSN 2002](https://www.cs.cornell.edu/projects/Quicksilver/public_pdfs/SWIM.pdf) |
| 自分の健全性の認識 | [Lifeguard、Dadgar ほか、2017](https://arxiv.org/abs/1707.00788) |
| 再現可能な ChaCha8 乱数ストリーム | [C2SP `chacha8rand`](https://c2sp.org/chacha8rand) |
| 決定論的シミュレーションと障害注入 | [FoundationDB simulation testing](https://apple.github.io/foundationdb/testing.html)、[TigerBeetle VOPR](https://github.com/tigerbeetle/tigerbeetle/blob/main/docs/internals/vopr.md)（設計原則の参照だけで、クリーンルームの Go 実装） |
| コントローラの rely-guarantee 合成 | [Welder](https://doi.org/10.1145/3830418.3843868)（設計原則の参照だけで、コードにもツールチェーンにも依存しません） |

## ライセンス

Apache License 2.0。[LICENSE](LICENSE) を参照してください。
