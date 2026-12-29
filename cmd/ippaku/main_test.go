package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/w40141/ippaku/internal/pms"
)

// exec はコマンドを1つ実行する。毎回ファイルを読み直すので、別々に実行したのと同じになる。
func exec(t *testing.T, path, line string) (string, error) {
	t.Helper()
	var out strings.Builder
	args := append([]string{"-file", path}, strings.Fields(line)...)
	err := run(args, time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC), &out)
	return out.String(), err
}

func mustExec(t *testing.T, path, line string) string {
	t.Helper()
	out, err := exec(t, path, line)
	if err != nil {
		t.Fatalf("%s: %v", line, err)
	}
	return out
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// docs/commands.md に書いたコマンドを順に実行し、docs/examples.md の正例のとおりに変わるかを確かめる。
func TestDocsExample(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hotel.json")
	var outs []string
	for line := range strings.Lines(read(t, "../../docs/commands.md")) {
		if cmd, ok := strings.CutPrefix(line, "ippaku "); ok {
			outs = append(outs, mustExec(t, path, cmd))
		}
	}
	all := strings.Join(outs, "")
	rest := all
	for _, want := range []string{
		"部屋タイプID 1: ツイン",
		"101 清掃済み",
		"102 清掃済み",
		"宿泊者ID 2: 佐藤",
		"2026-12-20 ツイン 2室\n2026-12-21 ツイン 2室\n2026-12-22 ツイン 2室",
		"予約ID 3: 佐藤 ツイン 1名 2026-12-20〜2026-12-22 確定",
		"部屋 101 2026-12-20〜2026-12-22\n",
		"滞在中",
		"明細行ID 5: 2026-12-20 宿泊料金 10000円 未払い",
		"明細行ID 6: 2026-12-21 宿泊料金 10000円 未払い",
		"2026-12-22 ツイン 1室",
		"明細行ID 6: 2026-12-21 宿泊料金 10000円 支払い済み 2026-12-22 10:00 現金",
		"退室済み",
		"101 清掃中",
		"101 清掃済み",
		"2026-12-22 ツイン 2室",
		"宿泊者ID 8: 鈴木",
		"予約ID 9: 鈴木 ツイン 1名 2026-12-22〜2026-12-23 確定",
		"ID 7: 101 完了",
	} {
		_, after, ok := strings.Cut(rest, want)
		if !ok {
			t.Fatalf("%q が順番どおりに出ていない。出力:\n%s", want, all)
		}
		rest = after
	}
}

// 断られた操作と使い方の間違いでは、ファイルが変わらない。
func TestRejected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hotel.json")
	for _, line := range []string{
		"add-room-type ツイン 10000 2", "add-room 101 1", "add-guest 佐藤",
		"reserve req-1 2 1 1 2026-12-20 2026-12-22",
	} {
		mustExec(t, path, line)
	}
	before := read(t, path)
	for _, tt := range []struct {
		line string
		want error
	}{
		{"", errUsage},
		{"unknown", errUsage},
		{"-unknown status", errUsage},
		{"-now 12/20 status", errUsage},
		{"cancel", errUsage},
		{"cancel abc", errUsage},
		{"assign 3 101 2026-12-20", errUsage},
		{"vacancy 2026-12-20 12/22", errUsage},
		{"vacancy 2026-12-22 2026-12-20", pms.ErrInvalidStay},
		{"reserve req-2 2 1 1 2026-12-22 2026-12-23 yes", errUsage},
		{"reserve req-2 2 1 1 2026-12-21 2026-12-23", pms.ErrNoVacancy},
		{"assign 99 101", pms.ErrNotFound},
		{"check-in 3", pms.ErrTooEarly},
		{"check-out 3", pms.ErrInvalidState},
	} {
		if _, err := exec(t, path, tt.line); !errors.Is(err, tt.want) {
			t.Errorf("%q: err = %v, want %v", tt.line, err, tt.want)
		}
	}
	if after := read(t, path); after != before {
		t.Errorf("ファイルが変わった:\n%s", after)
	}
}

func TestOverlapOK(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hotel.json")
	for _, line := range []string{
		"add-room-type ツイン 10000 2", "add-room 101 1", "add-room 102 1", "add-guest 佐藤",
		"reserve req-1 2 1 1 2026-12-20 2026-12-22",
	} {
		mustExec(t, path, line)
	}
	line := "reserve req-2 2 1 1 2026-12-20 2026-12-22"
	if _, err := exec(t, path, line); !errors.Is(err, pms.ErrOverlapNotConfirmed) {
		t.Fatalf("err = %v, want %v", err, pms.ErrOverlapNotConfirmed)
	}
	mustExec(t, path, line+" overlap-ok")
}

// ippaku のデータでないファイルは、読まず、書き換えもしない。
func TestForeignFile(t *testing.T) {
	for _, content := range []string{"", "壊れている", `{"name": "other"}`} {
		path := filepath.Join(t.TempDir(), "other.json")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := exec(t, path, "add-guest 佐藤"); err == nil {
			t.Errorf("%q: 断られなかった", content)
		}
		if got := read(t, path); got != content {
			t.Errorf("ファイルが %q に変わった, want %q", got, content)
		}
	}
}

// 営業日は、動かす場所の時刻によらず、日本時間の朝5時に切り替わる。
func TestBusinessDateInJST(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hotel.json")
	var out strings.Builder
	now := time.Date(2026, time.December, 20, 20, 0, 0, 0, time.UTC)
	if err := run([]string{"-file", path, "status"}, now, &out); err != nil {
		t.Fatal(err)
	}
	if want := "日時 2026-12-21 05:00（営業日 2026-12-21）"; !strings.Contains(out.String(), want) {
		t.Fatalf("出力 = %s, want %s", out.String(), want)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("見るだけのコマンドがファイルを作った: %v", err)
	}
}
