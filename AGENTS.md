# ippaku のエージェント向けルール

## 最初に読むもの

作業を始める前に、必ず次の共通ルールを読むこと。このファイルはその補足であり、共通ルールと同じ内容は書かない。

- 手元に `~/agent-dotfiles` がある場合：`~/agent-dotfiles/agents/AGENTS.md`
- ない場合：<https://github.com/w40141/agent-dotfiles/blob/main/agents/AGENTS.md>

どちらも読めないときは、作業を始めずに人へ伝えること。
このファイルと共通ルールが食い違うときは、共通ルールを優先し、食い違いを人へ伝えること。

続けて、仕様の正本を読む。

- `docs/scope.md`：登場人物、シナリオ、作らないもの、保留リスト
- `docs/domain.md`：1泊の定義、データ、状態、操作、未決事項

## 不変条件

- 業務ルールは操作の中に閉じ込める。どこから呼んでも同じ結果になること
- 日程の終了日は含めない。12/20〜12/22 は2泊
- 日付は営業日で扱う
- 金額は円の整数で持つ
- 現在時刻は外から渡す。業務ルールの中で `time.Now()` を呼ばない

## 進め方

- Goで作る。UIは作らない
- 仕様を変えるときは、`docs/` も同じPRで直す
- 保留リストの機能は作らない。未決事項は推測で実装せず、人へ返す
- 業務ルールは `internal/pms` の1パッケージで、メモリ上に作る。`cmd/ippaku` は、コマンドの入口とファイルへの保存だけを持つ。DB、HTTP API、MCPは必要になった時点で足す

## コマンド

PRを出す前に、すべて通すこと（`go.mod` を作った後から適用）。

```bash
gofmt -l .      # 何も出力されないこと
go vet ./...
golangci-lint run ./...   # 設定は .golangci.yaml。整形は golangci-lint fmt ./...
go test ./...
```

同じものと、`staticcheck`、`go mod tidy` の差分、`govulncheck` による既知の脆弱性の検出、業務ルールでの `time.Now()` の検出を、CI（`.github/workflows/ci.yml`）がPRごとに回す。
依存パッケージと GitHub Actions の更新は、Dependabot（`.github/dependabot.yml`）が毎週PRで届ける。
CI は常に最新の安定版の Go で回す。`go.mod` の go 行が最新のマイナーバージョンより古くなったら、`.github/workflows/go-version.yml` が毎週 Issue を立てる。

人がレビューするのは、`docs/`、`internal/pms/invariants_test.go`、`.github/` の差分。CIを通すために、この3つの検査を消したり緩めたりしないこと。変えるときはPRの説明文に理由を書く。

## 報告

節目と完了は、PRの説明文に書く。
