package pms

import (
	"maps"
	"slices"
	"time"
)

const roomChargeItem = "宿泊料金"

// CheckIn は初日の部屋に入室し、予約を「滞在中」にする。
// now の営業日が初日より前か、終了日以降なら断る。
// 宿泊料金の明細行を、予約に写した1泊ごとの料金から作る。
func (h *Hotel) CheckIn(id ReservationID, now time.Time) (Reservation, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	r, first, err := h.arriving(id, now)
	if err != nil {
		return Reservation{}, err
	}
	if h.rooms[first.RoomNumber].Cleaning != Clean {
		return Reservation{}, ErrRoomNotClean
	}
	if h.roomInUse(first.RoomNumber) {
		return Reservation{}, ErrRoomInUse
	}

	first.EnteredAt = now
	r.Status = Staying
	for _, rate := range r.Rates {
		h.charges = append(h.charges, &Charge{
			ID:            ChargeID(h.next()),
			ReservationID: id,
			Date:          rate.Date,
			Item:          roomChargeItem,
			Amount:        rate.Amount,
		})
	}
	return r.clone(), nil
}

// arriving は、now にチェックインできる日程の「確定」の予約と、その初日の割り当てを返す。
// 部屋に入れるかどうかは確かめない。
func (h *Hotel) arriving(id ReservationID, now time.Time) (*Reservation, *Assignment, error) {
	r, ok := h.reservations[id]
	if !ok {
		return nil, nil, ErrNotFound
	}
	if r.Status != Confirmed {
		return nil, nil, ErrInvalidState
	}
	today := BusinessDate(now)
	if today.Before(r.Stay.From) {
		return nil, nil, ErrTooEarly
	}
	if !today.Before(r.Stay.To) {
		return nil, nil, ErrStayEnded
	}
	first := h.assignmentOn(id, r.Stay.From)
	if first == nil {
		return nil, nil, ErrNotAssigned
	}
	return r, first, nil
}

// ReassignRoom は、初日の部屋にまだ入れない予約を、すぐ入れる同じ部屋タイプの部屋に割り当て直す。
// 部屋は番号順で最初のものを選び、期間は変えない。
// 今の部屋にもう入れるなら何も変えない。入れる部屋がなければ、今の割り当てのまま断る。
func (h *Hotel) ReassignRoom(id ReservationID, now time.Time) (Assignment, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	r, first, err := h.arriving(id, now)
	if err != nil {
		return Assignment{}, err
	}
	if h.roomReady(first.RoomNumber) {
		return *first, nil
	}
	for _, number := range slices.Sorted(maps.Keys(h.rooms)) {
		if h.rooms[number].RoomTypeID == r.RoomTypeID && h.roomReady(number) &&
			!h.roomHeldDuring(number, first.Period) {
			first.RoomNumber = number
			return *first, nil
		}
	}
	return Assignment{}, ErrNoReadyRoom
}

// roomReady は、部屋が清掃済みで使用中でないかを返す。
func (h *Hotel) roomReady(number string) bool {
	return h.rooms[number].Cleaning == Clean && !h.roomInUse(number)
}

func (h *Hotel) roomHeldDuring(number string, period Stay) bool {
	for _, a := range h.assignments {
		if a.RoomNumber == number && a.held().overlaps(period) {
			return true
		}
	}
	return false
}

func (h *Hotel) assignmentOn(id ReservationID, d Date) *Assignment {
	for _, a := range h.assignments {
		if a.ReservationID == id && a.Period.contains(d) {
			return a
		}
	}
	return nil
}

func (h *Hotel) roomInUse(number string) bool {
	for _, a := range h.assignments {
		if a.RoomNumber == number && a.InUse() {
			return true
		}
	}
	return false
}

// Charges は予約の明細行を返す。
func (h *Hotel) Charges(id ReservationID) []Charge {
	h.mu.Lock()
	defer h.mu.Unlock()
	var cs []Charge
	for _, c := range h.charges {
		if c.ReservationID == id {
			cs = append(cs, *c)
		}
	}
	return cs
}

// AddCharge は「滞在中」の予約に、宿泊料金以外の未払いの明細行を足す。
// 明細行の日付は now の営業日とする。金額は1円以上に限り、割引や返金には使えない。
func (h *Hotel) AddCharge(
	id ReservationID,
	item string,
	amount int,
	now time.Time,
) (Charge, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if item == "" || amount < 1 {
		return Charge{}, ErrInvalidInput
	}
	r, ok := h.reservations[id]
	if !ok {
		return Charge{}, ErrNotFound
	}
	if r.Status != Staying {
		return Charge{}, ErrInvalidState
	}
	c := &Charge{
		ID:            ChargeID(h.next()),
		ReservationID: id,
		Date:          BusinessDate(now),
		Item:          item,
		Amount:        amount,
	}
	h.charges = append(h.charges, c)
	return *c, nil
}

// RecordPayment は明細行が支払われた事実を残す。決済そのものは行わない。
func (h *Hotel) RecordPayment(id ChargeID, method string, now time.Time) (Charge, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if method == "" {
		return Charge{}, ErrInvalidInput
	}
	for _, c := range h.charges {
		if c.ID != id {
			continue
		}
		if c.Paid {
			return Charge{}, ErrAlreadyPaid
		}
		c.Paid = true
		c.PaidAt = now
		c.Method = method
		return *c, nil
	}
	return Charge{}, ErrNotFound
}

// CheckOut は今いる部屋を退室し、予約を「退室済み」にする。
// 退室した部屋は「要清掃」になり、清掃タスクができる。
func (h *Hotel) CheckOut(id ReservationID, now time.Time) (Reservation, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	r, ok := h.reservations[id]
	if !ok {
		return Reservation{}, ErrNotFound
	}
	if r.Status != Staying {
		return Reservation{}, ErrInvalidState
	}
	for _, c := range h.charges {
		if c.ReservationID == id && !c.Paid {
			return Reservation{}, ErrUnpaid
		}
	}

	for _, a := range h.assignments {
		if a.ReservationID == id && a.InUse() {
			a.ExitedAt = now
			h.rooms[a.RoomNumber].Cleaning = Dirty
			h.tasks = append(h.tasks, &CleaningTask{
				ID:         CleaningTaskID(h.next()),
				RoomNumber: a.RoomNumber,
				Status:     TaskOpen,
			})
		}
	}
	r.Status = CheckedOut
	return r.clone(), nil
}
