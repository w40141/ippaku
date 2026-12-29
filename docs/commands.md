# コマンド

人がコマンドで操作して、1泊を一周するための入口です。業務ルールは持たず、[domain.md](domain.md) の操作をそのまま呼びます。

## 準備

```bash
go install ./cmd/ippaku
```

`ippaku -h` で、すべてのコマンドと引数が出ます。インストールせずに使うなら、`ippaku` を `go run ./cmd/ippaku` に読み替えます。

## 決まり

- **保存**：データは、今いるフォルダの `ippaku.json` に残る。`-file` で変えられる。断られた操作では、ファイルは変わらない
- **日時**：省くと今の時刻になる。`-now 2026-12-20T15:00` を付けると、その日時に操作したことになる。時刻はどこで動かしても日本時間
- **ID**：部屋タイプ、宿泊者、予約、明細行を足すと、通し番号が付く。忘れたら `ippaku status` で見る
- **同時の操作**：同じファイルに2つのコマンドを同時に実行すると、片方の変更が消えることがある。1つずつ実行する

## 正例を一周する

[examples.md](examples.md) の例を、上から順に実行できます。空のファイルから始めると、IDは下のとおりになります。

### 前提

ツイン（ID 1）に101と102を足して清掃を済ませ、佐藤さん（ID 2）を登録します。

```bash
ippaku add-room-type ツイン 10000 2
ippaku add-room 101 1
ippaku start-cleaning 101
ippaku finish-cleaning 101
ippaku add-room 102 1
ippaku start-cleaning 102
ippaku finish-cleaning 102
ippaku add-guest 佐藤
```

### 流れ

佐藤さんの予約はID 3、明細行はID 5と6です。

```bash
ippaku -now 2026-12-01T10:00 vacancy 2026-12-20 2026-12-23
ippaku -now 2026-12-01T10:00 reserve req-1 2 1 1 2026-12-20 2026-12-22
ippaku -now 2026-12-19T15:00 assign 3 101
ippaku -now 2026-12-20T15:00 check-in 3
ippaku -now 2026-12-22T09:00 vacancy 2026-12-22 2026-12-23
ippaku -now 2026-12-22T10:00 pay 5 現金
ippaku -now 2026-12-22T10:00 pay 6 現金
ippaku -now 2026-12-22T10:00 check-out 3
ippaku -now 2026-12-22T11:00 start-cleaning 101
ippaku -now 2026-12-22T12:00 finish-cleaning 101
ippaku -now 2026-12-22T12:00 vacancy 2026-12-22 2026-12-23
```

101が今日の夜の在庫に戻ったので、鈴木さん（ID 8）が予約できます。

```bash
ippaku add-guest 鈴木
ippaku -now 2026-12-22T13:00 reserve req-2 8 1 1 2026-12-22 2026-12-23
ippaku -now 2026-12-22T13:00 status
```
