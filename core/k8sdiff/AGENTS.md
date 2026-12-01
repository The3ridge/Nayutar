# core/k8sdiff — Kubernetes v1.37 差分オラクル

`core/k8sdiff/` で作業するときの指示。共通の指示はリポジトリのルートの `AGENTS.md` にあり、ここには繰り返さない。設計判断は ADR 0041・ADR 0045、実装済み扱いの取り下げと復帰条件は ADR 0048、ネットワークバリアの陰性対照要件は ADR 0075 を参照する。

- **現状（ADR 0048 決定 1）**：`core/k8sdiff` と `.github/workflows/k8s-diff.yml` は**骨格のみで、実クラスタでは未検証**である。ADR 0048 決定 2 の全条件（CI 実クラスタでの初回全件 PASS、既知欠陥の解消、製品経路の通過、バリアの充足と実行記録）を満たすまで実装済みとして扱わず、ADR 0018 決定 1 の達成や他変更の正しさの根拠にも使わない。
- **純粋コア（ビルドタグなし）**：`canonical.go`・`barrier.go`・`canonical_test.go` は通常の `go test ./...` で毎回走り、実時間・実ソケット・外部クラスタを一切使わない。`Eventually` / `Consistently` は `sim.Clock` 経由で駆動する。
- **統合オラクル（`//go:build k8sdiff`）**：`k8sclient_k8sdiff.go` と `scenarios_k8sdiff_test.go` は `k8sdiff` タグの後ろに隔離する。`k8s.io/client-go` や YAML パーサを `go.mod` に足さず、標準ライブラリ（`net/http`・`crypto/tls`・`encoding/json`）で直接 REST と生 NDJSON Watch ストリームを読む（`DeltaFIFO` によるイベント畳み込みを構造で防ぐ）。
- **二分類契約**：すべてのシナリオを `EQUIV`（正規化等価：`CompareEquiv`）か `DIVERGE-SPEC`（意図的乖離：`CompareDivergeSpec` で Kubernetes 側と Nayutar 側の双方を独立検証）へ明示分類する。
- **満たすべき目標規則（未達箇所は ADR 0048 根拠節の既知欠陥として管理）**：
  - `t.Skip` 系は一切禁止（`core/ci_test.go` が検査する）。クラスタ未起動・KWOK 未準備・CNI 未準備は即失敗させる（実装済み）。
  - 単一 `kind` v1.37.0 + `kwok` v0.8.0 クラスタを共有し、各シナリオは独立した Kubernetes Namespace ↔ Nayutar テナントへ隔離し `t.Cleanup` で後始末する。
  - `time.Sleep` および実時計固定待機を残さず、`observedGeneration == generation`・`Eventually`・`Consistently` で待つ（現行コードには実時計 `waitTick` 残存と `Consistently` 未呼び出し等の未達あり、ADR 0048 参照）。
  - ネットワークポリシー強制シナリオは `default-deny-all` 適用と、陽性対照＋陰性対照バリアの通過後に、`Consistently` 安定窓で拒否セルを判定し、プローブ実行基盤の失敗はテスト失敗とする（ADR 0048 決定 2(d)・ADR 0075；現行 `ProbeTCPFromPod` と S23〜S28 は未対応）。
- **検証**：
  - `go test -race -count=1 ./core/k8sdiff/...`（純粋コア）
  - `go vet -tags k8sdiff ./core/k8sdiff/... && go test -c -tags k8sdiff ./core/k8sdiff`（統合スイートの静的検査・コンパイル確認）
  - `NAYUTAR_K8S_KUBECONFIG=... go test -count=1 -v -tags k8sdiff ./core/k8sdiff/...`（実クラスタ実行）
