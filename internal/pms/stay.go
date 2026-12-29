package pms

import "time"

const roomChargeItem = "宿泊料金"

// CheckIn は初日の部屋に入室し、予約を「滞在中」にする。
// now の営業日が初日より前か、終了日以降なら断る。
// 宿泊料金の明細行を、予約に写した1泊ごとの料金から作る。
func (h *Hotel) CheckIn(id ReservationID, now time.Time) (Reservation, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	r, ok := h.reservations[id]
	if !ok {
		return Reservation{}, ErrNotFound
	}
	if r.Status != Confirmed {
		return Reservation{}, ErrInvalidState
	}
	today := BusinessDate(now)
	if today.Before(r.Stay.From) {
		return Reservation{}, ErrTooEarly
	}
	if !today.Before(r.Stay.To) {
		return Reservation{}, ErrStayEnded
	}
	first := h.assignmentOn(id, r.Stay.From)
	if first == nil {
		return Reservation{}, ErrNotAssigned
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
		if a.RoomNumber == number && a.inUse() {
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
		if a.ReservationID == id && a.inUse() {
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
