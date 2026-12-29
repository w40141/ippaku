// Command ippaku は、1館のホテルの予約、部屋、明細、清掃をコマンドで操作する。
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

// jst はホテルの時刻。どこで動かしても、営業日は日本の時刻で数える。
var jst = time.FixedZone("JST", 9*60*60)

const nowLayout = "2006-01-02T15:04"

var errUsage = errors.New("使い方が違います")

func main() {
	err := run(os.Args[1:], time.Now(), os.Stdout)
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, message(err))
		os.Exit(1)
	}
}

// run はファイルからホテルを読み、コマンドを1つ実行して、変わったデータを保存する。
// 断られた操作では、ファイルを書き換えない。
func run(args []string, now time.Time, out io.Writer) error {
	fs := flag.NewFlagSet("ippaku", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	path := fs.String("file", "ippaku.json", "")
	at := fs.String("now", "", "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(out, help())
			return err
		}
		return fmt.Errorf("%w: %w\n\n%s", errUsage, err, help())
	}
	if *at != "" {
		t, err := time.ParseInLocation(nowLayout, *at, jst)
		if err != nil {
			return fmt.Errorf("%w: -now は 2026-12-20T15:00 の形で書いてください: %s", errUsage, *at)
		}
		now = t
	}
	cmd, err := find(fs.Args())
	if err != nil {
		return err
	}

	h, err := load(*path)
	if err != nil {
		return err
	}
	p := &params{rest: fs.Args()[1:]}
	result, err := cmd.run(h, p, now.In(jst))
	if err != nil {
		return err
	}
	if !cmd.readOnly {
		if err := save(*path, h); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintln(out, strings.TrimRight(result, "\n"))
	return err
}

func find(args []string) (command, error) {
	if len(args) == 0 {
		return command{}, fmt.Errorf("%w: コマンドがありません\n\n%s", errUsage, help())
	}
	for _, c := range commands {
		if c.name != args[0] {
			continue
		}
		if n := len(args) - 1; n < c.minArgs || n > c.maxArgs {
			return command{}, fmt.Errorf("%w: ippaku %s %s", errUsage, c.name, c.usage)
		}
		return c, nil
	}
	return command{}, fmt.Errorf("%w: %s というコマンドはありません\n\n%s", errUsage, args[0], help())
}

func help() string {
	var b strings.Builder
	b.WriteString("使い方: ippaku [-file ファイル] [-now 日時] コマンド [引数]\n\n")
	b.WriteString("  -file  データを保存するファイル（省くと ippaku.json）\n")
	b.WriteString("  -now   操作した日時。日本時間で 2026-12-20T15:00 の形（省くと今）\n\nコマンド:\n")
	for _, c := range commands {
		fmt.Fprintf(&b, "  %s\n      %s\n", strings.TrimSpace(c.name+" "+c.usage), c.summary)
	}
	return b.String()
}
