# ippaku

A thought experiment: a minimal hotel PMS operated by AI agents via MCP.

ippaku（一泊）は、AIエージェントが操作できる最小限のホテル管理システム（PMS）を考える思考実験です。

## 目的

- 宿泊者が、自分のAIとの会話の中で予約まで終えられる
- ホテル側も、同じようにAIを通して予約や客室を管理できる

## 最小範囲

1泊が一周することを最小範囲とします。

予約 → チェックイン → 滞在 → チェックアウト → 清掃 → 再び販売可

## 進め方

1. **PMS**：AIなしで、人が操作して1泊を一周できる
2. **MCP**：同じ操作をMCPで公開し、権限と承認を付ける
3. **シナリオ**：早めのチェックインと清掃遅れを試す

2で新しい業務ロジックが必要になったら、PMSの設計が足りていないとみなし、1に戻ります。

## 文書

- [docs/scope.md](docs/scope.md)：登場人物、シナリオ、作らないもの
- [docs/domain.md](docs/domain.md)：データ、状態、操作
- [docs/examples.md](docs/examples.md)：1泊が一周する正例
- [docs/commands.md](docs/commands.md)：コマンドでの操作のしかた
- [AGENTS.md](AGENTS.md)：AIエージェント向けのルール

Goで作ります。UIはまだ考えません。
