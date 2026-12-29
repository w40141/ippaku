package main

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/w40141/ippaku/internal/pms"
)

const timeLayout = "2006-01-02 15:04"

var cleaningLabels = map[pms.CleaningStatus]string{
	pms.Clean:    "清掃済み",
	pms.Dirty:    "要清掃",
	pms.Cleaning: "清掃中",
}

var reservationLabels = map[pms.ReservationStatus]string{
	pms.Confirmed:  "確定",
	pms.Staying:    "滞在中",
	pms.CheckedOut: "退室済み",
	pms.Cancelled:  "取消",
}

var taskLabels = map[pms.CleaningTaskStatus]string{
	pms.TaskOpen:       "未着手",
	pms.TaskInProgress: "作業中",
	pms.TaskDone:       "完了",
}

// reasons は、操作を断った理由を人に伝える言葉。
var reasons = []struct {
	err  error
	text string
}{
	{pms.ErrNotFound, "指定したものが見つかりません。ID や部屋番号を status で確かめてください"},
	{pms.ErrInvalidInput, "入力が正しくありません。空の名前、使えない数、すでにある部屋番号などです"},
	{pms.ErrInvalidStay, "日程が正しくありません。終了日は初日より後で、割り当ては予約の日程の中にしてください"},
	{pms.ErrStayEnded, "日程が終わっています"},
	{pms.ErrPastStay, "初日が過ぎた日程は予約できません"},
	{pms.ErrTooEarly, "まだ日程の初日になっていません"},
	{pms.ErrTooLate, "日程の初日を過ぎた予約は取り消せません"},
	{pms.ErrInvalidState, "今の状態ではこの操作はできません。status で確かめてください"},
	{pms.ErrNoVacancy, "空きがありません"},
	{
		pms.ErrOverlapNotConfirmed,
		"同じ宿泊者に日程が重なる予約があります。宿泊者に確かめたら、最後に " + overlapOK + " を付けてください",
	},
	{pms.ErrRoomTypeMismatch, "予約と違う部屋タイプの部屋です"},
	{pms.ErrAlreadyAssigned, "その期間の部屋はもう決まっています"},
	{pms.ErrRoomTaken, "その部屋は他の予約に割り当てられています"},
	{pms.ErrNotAssigned, "初日の部屋が決まっていません"},
	{pms.ErrRoomNotClean, "部屋が清掃済みではありません"},
	{pms.ErrRoomInUse, "部屋が使用中です"},
	{pms.ErrNoReadyRoom, "すぐ入れる部屋がありません。今の部屋の清掃を待ってください"},
	{pms.ErrUnpaid, "未払いの明細行があります"},
	{pms.ErrAlreadyPaid, "もう支払い済みです"},
}

func message(err error) string {
	for _, r := range reasons {
		if errors.Is(err, r.err) {
			return r.text
		}
	}
	return err.Error()
}

func status(h *pms.Hotel, _ *params, now time.Time) (string, error) {
	s := h.Snapshot()
	names := roomTypeNames(s)
	var b strings.Builder
	fmt.Fprintf(&b, "日時 %s（営業日 %s）\n", now.Format(timeLayout), pms.BusinessDate(now))

	b.WriteString("\n部屋タイプ\n")
	for _, t := range s.RoomTypes {
		fmt.Fprintf(&b, "  ID %d: %s 1泊%d円 収容人数%d\n", t.ID, t.Name, t.Rate, t.Capacity)
	}
	inUse := map[string]bool{}
	for i := range s.Assignments {
		if s.Assignments[i].InUse() {
			inUse[s.Assignments[i].RoomNumber] = true
		}
	}
	b.WriteString("\n部屋\n")
	for _, r := range s.Rooms {
		fmt.Fprintf(&b, "  %s %s %s", r.Number, names[r.RoomTypeID], cleaningLabels[r.Cleaning])
		if inUse[r.Number] {
			b.WriteString(" 使用中")
		}
		b.WriteString("\n")
	}
	b.WriteString("\n宿泊者\n")
	for _, g := range s.Guests {
		b.WriteString(strings.TrimRight(fmt.Sprintf("  ID %d: %s %s", g.ID, g.Name, g.Contact), " "))
		b.WriteString("\n")
	}
	b.WriteString("\n予約\n")
	for i := range s.Reservations {
		writeReservation(&b, s, &s.Reservations[i], "  ")
	}
	b.WriteString("\n清掃タスク\n")
	for _, t := range s.CleaningTasks {
		fmt.Fprintf(&b, "  ID %d: %s %s\n", t.ID, t.RoomNumber, taskLabels[t.Status])
	}
	return b.String(), nil
}

// writeReservation は予約と、その割り当てと明細行を書く。
func writeReservation(b *strings.Builder, s pms.Snapshot, r *pms.Reservation, indent string) {
	guest := ""
	for _, g := range s.Guests {
		if g.ID == r.GuestID {
			guest = g.Name
		}
	}
	fmt.Fprintf(b, "%s予約ID %d: %s %s %d名 %s〜%s %s（依頼番号 %s）\n",
		indent, r.ID, guest, roomTypeNames(s)[r.RoomTypeID], r.Guests,
		r.Stay.From, r.Stay.To, reservationLabels[r.Status], r.RequestID)
	for i := range s.Assignments {
		a := &s.Assignments[i]
		if a.ReservationID != r.ID {
			continue
		}
		fmt.Fprintf(b, "%s  部屋 %s %s〜%s", indent, a.RoomNumber, a.Period.From, a.Period.To)
		if !a.EnteredAt.IsZero() {
			fmt.Fprintf(b, " 入室 %s", a.EnteredAt.In(jst).Format(timeLayout))
		}
		if !a.ExitedAt.IsZero() {
			fmt.Fprintf(b, " 退室 %s", a.ExitedAt.In(jst).Format(timeLayout))
		}
		b.WriteString("\n")
	}
	for i := range s.Charges {
		c := &s.Charges[i]
		if c.ReservationID != r.ID {
			continue
		}
		fmt.Fprintf(b, "%s  明細行ID %d: %s %s %d円 ", indent, c.ID, c.Date, c.Item, c.Amount)
		if c.Paid {
			fmt.Fprintf(b, "支払い済み %s %s\n", c.PaidAt.In(jst).Format(timeLayout), c.Method)
		} else {
			b.WriteString("未払い\n")
		}
	}
}

func roomTypeNames(s pms.Snapshot) map[pms.RoomTypeID]string {
	names := map[pms.RoomTypeID]string{}
	for _, t := range s.RoomTypes {
		names[t.ID] = t.Name
	}
	return names
}

// reservationResult は、操作が通れば予約の今の状態を返す。
func reservationResult(h *pms.Hotel, id pms.ReservationID, err error) (string, error) {
	if err != nil {
		return "", err
	}
	r, _ := h.Reservation(id)
	var b strings.Builder
	writeReservation(&b, h.Snapshot(), &r, "")
	return b.String(), nil
}

// roomResult は、操作が通れば部屋の今の状態を返す。
func roomResult(h *pms.Hotel, number string, err error) (string, error) {
	if err != nil {
		return "", err
	}
	r, _ := h.Room(number)
	return fmt.Sprintf("%s %s", r.Number, cleaningLabels[r.Cleaning]), nil
}
