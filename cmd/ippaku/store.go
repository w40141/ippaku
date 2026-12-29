package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/w40141/ippaku/internal/pms"
)

// load はファイルからホテルを読む。ファイルがなければ空のホテルを返す。
// 知らない項目があれば断る。別のファイルを指定して上書きするのを防ぐため。
func load(path string) (*pms.Hotel, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return pms.NewHotel(), nil
	}
	if err != nil {
		return nil, fmt.Errorf("ファイルを開けません: %w", err)
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	var s pms.Snapshot
	if err := dec.Decode(&s); err != nil {
		return nil, fmt.Errorf("%s を ippaku のデータとして読めません: %w", path, err)
	}
	return pms.Restore(s), nil
}

// save はホテルの全データをファイルに書く。
// 途中で止まっても元のファイルが壊れないよう、別のファイルに書いてから置き換える。
func save(path string, h *pms.Hotel) (err error) {
	b, err := json.MarshalIndent(h.Snapshot(), "", "  ")
	if err != nil {
		return err
	}
	// CreateTemp は本人だけが読めるファイルを作る。宿泊者の名前と連絡先が入るため、それを保つ
	f, err := os.CreateTemp(filepath.Dir(path), ".ippaku-*.tmp")
	if err != nil {
		return fmt.Errorf("保存できません: %w", err)
	}
	defer func() {
		if err != nil {
			_ = os.Remove(f.Name())
			err = fmt.Errorf("保存できません: %w", err)
		}
	}()
	_, err = f.Write(append(b, '\n'))
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
