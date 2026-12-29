package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/w40141/ippaku/internal/pms"
)

// command は1つの操作。業務ルールは持たず、引数を読んで pms の操作を呼ぶ。
type command struct {
	name, usage, summary string
	minArgs, maxArgs     int
	readOnly             bool
	run                  func(h *pms.Hotel, p *params, now time.Time) (string, error)
}

const overlapOK = "overlap-ok"

var commands = []command{
	{"status", "", "部屋、宿泊者、予約、明細、清掃タスクの今の状態を見る", 0, 0, true, status},
	{"vacancy", "初日 終了日", "夜ごとの空きを見る。終了日の夜は含まない", 2, 2, true, vacancy},
	{"add-room-type", "名前 1泊の料金 収容人数", "部屋タイプを足す", 3, 3, false, addRoomType},
	{"add-room", "部屋番号 部屋タイプID", "部屋を足す。要清掃から始まる", 2, 2, false, addRoom},
	{"add-guest", "名前 [連絡先]", "宿泊者を足す", 1, 2, false, addGuest},
	{
		"reserve", "依頼番号 宿泊者ID 部屋タイプID 人数 初日 終了日 [" + overlapOK + "]",
		"予約する。日程が重なる予約があってもよいと宿泊者に確かめたら " + overlapOK + " を付ける",
		6, 7, false, reserve,
	},
	{"cancel", "予約ID", "予約を取り消す", 1, 1, false, cancel},
	{
		"assign", "予約ID 部屋番号 [初日 終了日]", "部屋を割り当てる。期間を省くと全日程",
		2, 4, false, assign,
	},
	{"reassign", "予約ID", "初日の部屋に入れないとき、すぐ入れる部屋に替える", 1, 1, false, reassign},
	{"check-in", "予約ID", "チェックインする", 1, 1, false, checkIn},
	{"add-charge", "予約ID 項目 金額", "滞在中の予約に明細行を足す", 3, 3, false, addCharge},
	{"pay", "明細行ID 支払方法", "明細行の支払いを記録する", 2, 2, false, pay},
	{"check-out", "予約ID", "チェックアウトする", 1, 1, false, checkOut},
	{"start-cleaning", "部屋番号", "清掃を始める", 1, 1, false, startCleaning},
	{"finish-cleaning", "部屋番号", "清掃を終える", 1, 1, false, finishCleaning},
}

// params は引数を前から順に読む。最初の間違いを err に残す。
type params struct {
	rest []string
	err  error
}

func (p *params) text() string {
	if len(p.rest) == 0 {
		return ""
	}
	s := p.rest[0]
	p.rest = p.rest[1:]
	return s
}

func (p *params) number(name string) int {
	s := p.text()
	n, err := strconv.Atoi(s)
	if err != nil && p.err == nil {
		p.err = fmt.Errorf("%w: %sは数字で書いてください: %s", errUsage, name, s)
	}
	return n
}

func (p *params) stay() pms.Stay {
	return pms.Stay{From: p.date("初日"), To: p.date("終了日")}
}

func (p *params) date(name string) pms.Date {
	s := p.text()
	var d pms.Date
	if err := d.UnmarshalText([]byte(s)); err != nil && p.err == nil {
		p.err = fmt.Errorf("%w: %sは 2026-12-20 の形で書いてください: %s", errUsage, name, s)
	}
	return d
}

func (p *params) reservation() pms.ReservationID {
	return pms.ReservationID(p.number("予約ID"))
}

func vacancy(h *pms.Hotel, p *params, now time.Time) (string, error) {
	s := p.stay()
	if p.err != nil {
		return "", p.err
	}
	if len(s.Nights()) == 0 {
		return "", pms.ErrInvalidStay
	}
	names := roomTypeNames(h.Snapshot())
	var b strings.Builder
	for _, v := range h.Availability(s, now) {
		fmt.Fprintf(&b, "%s %s %d室\n", v.Date, names[v.RoomTypeID], v.Rooms)
	}
	if b.Len() == 0 {
		return "部屋タイプがありません", nil
	}
	return b.String(), nil
}

func addRoomType(h *pms.Hotel, p *params, _ time.Time) (string, error) {
	name, rate, capacity := p.text(), p.number("料金"), p.number("収容人数")
	if p.err != nil {
		return "", p.err
	}
	id, err := h.AddRoomType(name, rate, capacity)
	return fmt.Sprintf("部屋タイプID %d: %s", id, name), err
}

func addRoom(h *pms.Hotel, p *params, _ time.Time) (string, error) {
	number, typeID := p.text(), pms.RoomTypeID(p.number("部屋タイプID"))
	if p.err != nil {
		return "", p.err
	}
	return roomResult(h, number, h.AddRoom(number, typeID))
}

func addGuest(h *pms.Hotel, p *params, _ time.Time) (string, error) {
	name, contact := p.text(), p.text()
	id, err := h.AddGuest(name, contact)
	return fmt.Sprintf("宿泊者ID %d: %s", id, name), err
}

func reserve(h *pms.Hotel, p *params, now time.Time) (string, error) {
	req := pms.ReserveRequest{
		RequestID:  p.text(),
		GuestID:    pms.GuestID(p.number("宿泊者ID")),
		RoomTypeID: pms.RoomTypeID(p.number("部屋タイプID")),
		Guests:     p.number("人数"),
		Stay:       p.stay(),
	}
	if p.err != nil {
		return "", p.err
	}
	if s := p.text(); s != "" {
		if s != overlapOK {
			return "", fmt.Errorf("%w: 最後に書けるのは %s だけです: %s", errUsage, overlapOK, s)
		}
		req.OverlapConfirmed = true
	}
	r, err := h.Reserve(req, now)
	return reservationResult(h, r.ID, err)
}

func cancel(h *pms.Hotel, p *params, now time.Time) (string, error) {
	return onReservation(h, p, now, h.Cancel)
}

func checkIn(h *pms.Hotel, p *params, now time.Time) (string, error) {
	return onReservation(h, p, now, h.CheckIn)
}

func checkOut(h *pms.Hotel, p *params, now time.Time) (string, error) {
	return onReservation(h, p, now, h.CheckOut)
}

func onReservation(
	h *pms.Hotel,
	p *params,
	now time.Time,
	do func(pms.ReservationID, time.Time) (pms.Reservation, error),
) (string, error) {
	id := p.reservation()
	if p.err != nil {
		return "", p.err
	}
	_, err := do(id, now)
	return reservationResult(h, id, err)
}

func assign(h *pms.Hotel, p *params, _ time.Time) (string, error) {
	id, number := p.reservation(), p.text()
	if p.err != nil {
		return "", p.err
	}
	r, ok := h.Reservation(id)
	if !ok {
		return "", pms.ErrNotFound
	}
	period := r.Stay
	if len(p.rest) > 0 {
		period = p.stay()
	}
	if p.err != nil {
		return "", p.err
	}
	_, err := h.AssignRoom(id, number, period)
	return reservationResult(h, id, err)
}

func reassign(h *pms.Hotel, p *params, now time.Time) (string, error) {
	id := p.reservation()
	if p.err != nil {
		return "", p.err
	}
	_, err := h.ReassignRoom(id, now)
	return reservationResult(h, id, err)
}

func addCharge(h *pms.Hotel, p *params, now time.Time) (string, error) {
	id, item, amount := p.reservation(), p.text(), p.number("金額")
	if p.err != nil {
		return "", p.err
	}
	_, err := h.AddCharge(id, item, amount, now)
	return reservationResult(h, id, err)
}

func pay(h *pms.Hotel, p *params, now time.Time) (string, error) {
	id, method := pms.ChargeID(p.number("明細行ID")), p.text()
	if p.err != nil {
		return "", p.err
	}
	c, err := h.RecordPayment(id, method, now)
	return reservationResult(h, c.ReservationID, err)
}

func startCleaning(h *pms.Hotel, p *params, _ time.Time) (string, error) {
	number := p.text()
	return roomResult(h, number, h.StartCleaning(number))
}

func finishCleaning(h *pms.Hotel, p *params, _ time.Time) (string, error) {
	number := p.text()
	return roomResult(h, number, h.FinishCleaning(number))
}
