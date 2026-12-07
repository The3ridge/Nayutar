---
title: CRI 不採用を維持し、G1 以降の core/node を containerd 2.3 の Sandbox API・Shim v2 選択・CDI 注入へ拡張する
status: proposed
date: 2026-12-01
depends-on: ["0001", "0014", "0027", "0031", "0035", "0037"]
---

# 0077: CRI 不採用を維持し、G1 以降の core/node を containerd 2.3 の Sandbox API・Shim v2 選択・CDI 注入へ拡張する

## コンテキスト

[[0014]] は、[[0001]] の前提 4（既存データプレーン資産の活用）と前提 5（Kubernetes のつらさを引き受けない）に基づき、CRI と `PodSandbox` を使わず containerd 2.3 LTS の Go クライアントをノードエージェントから直接駆動すると定めた。[[0031]] はその初期実現として、`runc` を用いた単一コンテナの純粋ライフサイクル核（`core/node/lifecycle`・Lean モデル `spec/Nayutar/Node.lean`）・Linux `netns`・CNI 連鎖を整備し、[[0035]] は依存を containerd 2.3 LTS 系列（現行 `go.mod` は `github.com/containerd/containerd/v2 v2.3.7`）へ固定した。

一方、[[0014]] の決定 4・5 は複数コンテナによる `netns` 共有、異種隔離ランタイム（Kata Containers・Firecracker・Cloud Hypervisor・gVisor・WebAssembly）、アクセラレータ注入、Linux User Namespaces、およびコンテナの in-place 更新をすべて初期範囲から外していた。また [[0014]] の影響節は、将来ランタイムを多様化する際に抽象境界の修正が必要になるリスクを記録している。

現行の `core/node/containerd` のように裸の `NewContainer` / `NewTask` 呼び出しだけで単一 `runc` コンテナを扱う構造のまま G1 以降の複数コンテナ・GPU・高隔離ランタイムへ進むと、次の問題が生じる。

- **複数コンテナと VM 系サンドボックスの境界欠如**：複数コンテナが `netns`・IPC・ライフサイクルを共有する単位や、MicroVM のようにサンドボックス本体を先に起動してから内側へコンテナを配置するランタイムを、単一コンテナ起動の延長では表現できない。
- **アクセラレータ注入の散乱**：GPU・NPU 等のデバイス設定をランタイムごとに独自実装すると、ベンダー依存のデバイスノード・環境変数・フック管理を `core/node` が抱え込むことになる。
- **CRI 回帰の誘惑**：異種ランタイムやデバイスの要求が増えた段階で抽象境界が未設計のままだと、[[0014]] で退けた CRI と `PodSandbox` 意味論へ逆戻りする圧力がかかる。

本 ADR は [[0014]] および [[0031]] を置き換えない。CRI 非経由と containerd 2.3 LTS 固定、ならびに G0 の単一 `runc` 実現はそのまま有効とした上で、G1〜G3 に向けた `core/node` のランタイム抽象・デバイス注入・OS 隔離の拡張境界を定める。各ランタイムの個別実装・CSI Node・具体的なスキーマ変更はそれぞれの実現 ADR で定める。

## 決定

1. **`core/node` の下層抽象を containerd 2.3 の Sandbox API へ拡張し、1 `unit` を 1 Sandbox に対応づける。**
   - `[[0014]]` の CRI 不採用を維持したまま、containerd Go クライアントの公開 Sandbox API（`client.Client.NewSandbox` および `client.Sandbox`）を G1 以降の標準実行境界とする。
   - 1 つの `work.nayutar/unit`（[[0037]]）を 1 つの Sandbox に対応させ、複数コンテナ・サイドカー間での Linux `netns` 共有と、「Sandbox 先行起動 → 内包コンテナ起動 → コンテナ停止 → Sandbox 終了」という厳密な LIFO 解放順序を `core/node/lifecycle` と `spec/Nayutar/Node.lean` に取り込む。
   - G0 の単一コンテナ `unit` は、内包コンテナ数 1 の Sandbox として上位互換を維持する。

2. **`unit` の実行仕様に `runtimeClass` を導入し、containerd Shim v2 経由で異種隔離ランタイムを統一駆動する。**
   - 既定ランタイムは引き続き `runc` とし、`runtimeClass` によりノード側で許可された containerd Shim v2 ランタイムを選択できる拡張境界を G1 で用意する。
   - G3 までの対応候補として、ユーザー空間カーネル隔離（gVisor `runsc`）、MicroVM 隔離（Kata Containers 上の Firecracker および Cloud Hypervisor）、ハードウェア TEE 隔離（Confidential Containers：AMD SEV-SNP / Intel TDX）、および WebAssembly（`runwasi` / WASI）を同一の Sandbox / Shim v2 抽象の下に位置づける。
   - 各候補ランタイムの適合性・カーネル要件・性能・故障モードは本 ADR では保証せず、導入する個別 ADR ごとに実機 Linux 環境での結合試験と否定試験を通過させてから有効化する。

3. **アクセラレータ・特殊デバイスの注入境界を CDI（Container Device Interface）に統一する。**
   - Kubernetes の旧来 Device Plugin 互換やベンダー固有のハードコード注入は採らず、ノード側のデバイス注入を標準の CDI 仕様に統一する。
   - `core/node/containerd` の実装時は `github.com/containerd/containerd/v2/pkg/cdi` の `WithCDIDevices`（CNCF CDI ライブラリ `tags.cncf.io/container-device-interface/pkg/cdi`）または等価の OCI Spec 変換境界を利用する。
   - CDI 注入は環境変数・マウント・フックを OCI Spec へ追加するため、注入後に上位の `oci.SpecOpts` が該当フィールドを上書き・初期化しない順序不変条件を `core/node/containerd` の契約試験で強制する。

4. **Linux 実行基盤を cgroup v2 前提とし、User Namespaces と in-place 資源更新を G1〜G2 の正式スコープに編入する。**
   - Linux ノードの資源制御は cgroup v2 を必須前提とし、cgroup v1 向けの後方互換経路は持たない。
   - [[0014]] 決定 5 で後回しにした Linux User Namespaces（コンテナ内 UID 0 の非特権ホスト UID 写像）および稼働中コンテナの CPU・メモリ資源の in-place 更新を、G1〜G2 の `core/node` 拡張対象に含める。

5. **NRI（Node Resource Interface）は G1 初期範囲に含めない。**
   - `containerd v2.3.7` のソース構造上、NRI 統合は `internal/nri` および `internal/cri/nri` 配下に置かれており、CRI プラグインを介さずに外部クライアントから接続する公開契約と保守負担が未確認である。ノード局所の動的変異プラグインが必要になった段階で別 ADR にて要否と接続境界を判断する。

## 根拠（調査結果・出典）

- **内部不変条件との整合**：
  - [[0001]] 前提 4・5 により、OCI・CNI・CSI・containerd を再利用しつつ kubelet 専用の CRI / `PodSandbox` 抽象に縛られない方針が確定している。
  - [[0031]] の `core/node/lifecycle` はセットアップ正順・解放厳密 LIFO を Lean 4 モデルと DRT で検証しており、Sandbox を資源階層の最外殻（`netns` / CNI の内側、個別コンテナの外側）として追加することで既存の証明・DRT 構造を保ったまま複数コンテナと VM サンドボックスへ拡張できる。
  - [[0027]]・[[0037]] の埋め込み LKAL v0.2 スキーマにより、`runtimeClass` やデバイス要求は型安全かつ閉じたレコードとして検証・既定値補完できる。
- **ローカル依存（`github.com/containerd/containerd/v2 v2.3.7`、Apache-2.0）の実ソース確認**：
  - `go.mod` に固定済みの `github.com/containerd/containerd/v2 v2.3.7` の実コードを直接確認した。`client/sandbox.go` は公開 API として `(*Client).NewSandbox(ctx, sandboxID, opts...) (Sandbox, error)` と `Sandbox` インターフェース（`ID`・`Metadata`・`NewContainer`・`Labels`・`Start`・`Stop`・`Wait`・`Shutdown`）を提供しており、CRI プラグインを介さず Go クライアントから直接利用できる。
  - 同バージョンの `pkg/cdi/oci_opt.go` は `WithCDIDevices(devices ...string) oci.SpecOpts` を提供し、`tags.cncf.io/container-device-interface/pkg/cdi`（現行 `go.mod` には未追加であり、実装時に依存追加と `govulncheck` 検証が要る）を呼び出して OCI Spec へデバイス・環境変数・フック・マウントを注入する。同ファイル内のコメントは、CDI 注入後に該当する OCI Spec フィールドを呼び出し側でリセットしてはならない旨を明記している。
  - 同バージョンにおいて NRI の統合コードは `internal/nri` と `internal/cri/nri` に配置されており、Go のパッケージ可視性規則上、外部モジュールから直接 import できないことを確認した。
- **外部一次資料と未確認境界**：
  - containerd の LTS 方針は [[0014]] で確認済みの `https://github.com/containerd/containerd/blob/main/RELEASES.md` に従う（2.3 系列は 2028-04-30 まで保守対象）。
  - containerd 2.x における Sandbox API・CDI の標準有効化、ならびに Kubernetes v1.35〜v1.37 における In-Place Pod Resize GA・User Namespaces GA・cgroup v1 拒否既定化は公式ドキュメントの検索要約で確認した。各機能の細かな仕様とエッジケースは、実装を扱う個別 ADR 起票時に上流ドキュメントおよび実カーネル試験で直接検証する。
  - Firecracker・Cloud Hypervisor・Kata Containers・gVisor・Confidential Containers・`runwasi` について、CRI 非経由の containerd Sandbox API 上での実機動作と性能は未確認であり、本 ADR は拡張境界の固定にとどめ、適合性の主張は行わない。

## 検討した代替案

- **異種ランタイム・複数コンテナ対応のため CRI 採用へ方針転換する**：CRI プラグイン内の `PodSandbox`・CDI・NRI・CNI 連携を丸ごと借りられる。しかし Nayutar の `unit`・テナント別ブリッジ・既定拒否 `nftables`（[[0033]]・[[0034]]）を kubelet 専用契約へ押し戻すことになり、[[0001]] 前提 5 と [[0014]] の根拠に反するため採らない。
- **単一 `runc` コンテナ駆動のまま維持し、VM や GPU は別ノードエージェントへ分離する**：`core/node` は単純に保てる。しかしスケジューラ・死活監視・ネットワーク隔離・所有権モデルをランタイムごとに二重管理することになり、本格的な Kubernetes 代替（[[0001]] 前提 1）として一貫したワークロード抽象を失うため採らない。
- **CDI を使わず Nayutar 独自のデバイスプラグイン RPC を策定する**：Nayutar のスキーマに完全一致する API を作れる。しかし GPU・NPU ベンダーが提供する既存 CDI 仕様資産を活かせず、[[0001]] 前提 4 に反するため採らない。
- **G1 から NRI まで同時に自前接続する**：ノード局所プラグインの柔軟性が増す。しかし `containerd v2.3.7` の NRI 実装が `internal/` にあり、CRI 非経由での安定した統合設計とセキュリティ境界（信頼境界外のプラグインによる OCI Spec 改変）が未確認であるため採らない。

## 影響とトレードオフ

- **得るもの**：CRI への依存を復活させることなく、複数コンテナ `unit`・GPU/NPU の CDI 注入・将来の MicroVM／TEE／Wasm ランタイムを単一の containerd 2.3 Sandbox API と Shim v2 境界の上に載せられる。
- **失うもの**：`core/node/lifecycle`・`spec/Nayutar/Node.lean`・`nodesim` に Sandbox 状態と複数コンテナ管理が加わり、単一コンテナ時代より状態機械と DRT の規模が増える。また実装時に `tags.cncf.io/container-device-interface` への外部依存が 1 つ増える。
- **引き受けるリスク**：containerd の Sandbox API は CRI プラグインが主たる利用者であり、CRI 非経由の直接利用では特定 Shim v2（特に VM 系や Wasm 系）が CRI 由来のアノテーションや拡張メッセージを暗黙に期待している可能性がある。また cgroup v2 専用化により古い Linux カーネル環境は対象外となる。
- **今後の検証ゲート**：
  - **G1**：複数コンテナ `unit` の Sandbox API 駆動・厳密 LIFO 解放の Lean 定理および DRT・実 `containerd v2.3` 結合試験、ならびに CDI 注入の順序不変条件試験（模擬 CDI 仕様を含む）を通過させる。
  - **G2〜G3**：User Namespaces・in-place 更新の Kubernetes v1.37 差分試験、および gVisor・Kata（Firecracker / Cloud Hypervisor）・Confidential Containers・`runwasi` の実機適合性試験を個別 ADR ごとに検証する。
  - **見直し条件**：主要な Shim v2 ランタイム（Kata または `runwasi`）が CRI プラグイン非経由の Sandbox API では実用に耐えないと実機検証で判明した場合、該当ランタイム専用のドライバ抽象（containerd 外の直接駆動）または CRI 境界の部分採用を別 ADR で再検討する。

## 関連ADR

- [[0001]]：既存データプレーン資産の活用（前提 4）と Kubernetes のつらさを引き受けない線引き（前提 5）を定める前提 ADR。
- [[0014]]：CRI 非経由で containerd 2.3 LTS を直接駆動する方針を定める ADR。本 ADR は決定 5 で先送りした拡張領域の境界を具体化する。
- [[0027]]：`unit` およびノード実行設定の検査・補完に用いる LKAL v0.2 スキーマ適用方針を定める ADR。
- [[0031]]：現行の単一 `runc` コンテナ実行・純粋ライフサイクル核・`nodesim`・`lk-node` の実現方式を定める ADR。
- [[0035]]：containerd の依存更新を 2.3 LTS 系列に固定する ADR。
- [[0037]]：G0 向けの最小 `workload`・`unit` スキーマと `ToNodeUnit` 変換境界を定める ADR。
