package pms

import "time"

// Date は営業日。暦の日付ではなく、朝の決まった時刻に切り替わる日を表す。
type Date struct {
	year  int
	month time.Month
	day   int
}

// dayStartHour は営業日が切り替わる時刻（仮に5時）。
const dayStartHour = 5

// BusinessDate は時刻 t が属する営業日を、t の地域の時刻で返す。
// 20日の深夜2時は20日の営業日になる。
func BusinessDate(t time.Time) Date {
	return fromTime(t.Add(-dayStartHour * time.Hour))
}

// NewDate は営業日を作る。範囲外の日は繰り上げて正規化する。
func NewDate(year int, month time.Month, day int) Date {
	return fromTime(time.Date(year, month, day, 0, 0, 0, 0, time.UTC))
}

func fromTime(t time.Time) Date {
	y, m, d := t.Date()
	return Date{year: y, month: m, day: d}
}

func (d Date) time() time.Time {
	return time.Date(d.year, d.month, d.day, 0, 0, 0, 0, time.UTC)
}

// AddDays は n 日後の営業日を返す。
func (d Date) AddDays(n int) Date {
	return fromTime(d.time().AddDate(0, 0, n))
}

// Before は d が o より前の営業日かを返す。
func (d Date) Before(o Date) bool {
	return d.time().Before(o.time())
}

func (d Date) String() string {
	return d.time().Format(time.DateOnly)
}

// MarshalText は営業日を 2026-12-20 の形で書く。
func (d Date) MarshalText() ([]byte, error) {
	return []byte(d.String()), nil
}

// UnmarshalText は 2026-12-20 の形の営業日を読む。
func (d *Date) UnmarshalText(text []byte) error {
	t, err := time.Parse(time.DateOnly, string(text))
	if err != nil {
		return err
	}
	*d = fromTime(t)
	return nil
}

// Stay は日程。終了日は含めない。12/20〜12/22 は2泊。
type Stay struct {
	From Date
	To   Date
}

// Nights は泊まる夜の営業日を順に返す。
func (s Stay) Nights() []Date {
	var nights []Date
	for d := s.From; d.Before(s.To); d = d.AddDays(1) {
		nights = append(nights, d)
	}
	return nights
}

func (s Stay) valid() bool {
	return s.From.Before(s.To)
}

func (s Stay) overlaps(o Stay) bool {
	return s.From.Before(o.To) && o.From.Before(s.To)
}

func (s Stay) contains(d Date) bool {
	return !d.Before(s.From) && d.Before(s.To)
}

func (s Stay) covers(o Stay) bool {
	return !o.From.Before(s.From) && !s.To.Before(o.To)
}
