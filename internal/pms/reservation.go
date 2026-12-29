package pms

import (
	"slices"
	"time"
)

// Vacancy は、ある部屋タイプのある夜に売れる部屋の数。
type Vacancy struct {
	RoomTypeID RoomTypeID
	Date       Date
	Rooms      int
}

// Availability は日程の夜ごと、部屋タイプごとの空きを返す。
// now の営業日の夜は、清掃済みの部屋の数までしか売らない。
func (h *Hotel) Availability(s Stay, now time.Time) []Vacancy {
	h.mu.Lock()
	defer h.mu.Unlock()
	ids := make([]RoomTypeID, 0, len(h.roomTypes))
	for id := range h.roomTypes {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	today := BusinessDate(now)
	var vs []Vacancy
	for _, id := range ids {
		for _, d := range s.Nights() {
			vs = append(vs, Vacancy{RoomTypeID: id, Date: d, Rooms: h.vacancy(id, d, today)})
		}
	}
	return vs
}

// vacancy は部屋タイプの部屋数から、夜 d を使う予約の数を引く。
// d が今日なら、清掃済みで、使用中でも割り当て済みでもない部屋の数を、
// 部屋が決まっていない予約の数より多く売らない。
func (h *Hotel) vacancy(typeID RoomTypeID, d, today Date) int {
	rooms, unassigned := 0, 0
	for _, r := range h.rooms {
		if r.RoomTypeID == typeID {
			rooms++
		}
	}
	for _, r := range h.reservations {
		if r.RoomTypeID == typeID && h.occupies(r, d) {
			rooms--
			if h.assignmentOn(r.ID, d) == nil {
				unassigned++
			}
		}
	}
	if d != today {
		return max(rooms, 0)
	}
	ready := 0
	for _, r := range h.rooms {
		if r.RoomTypeID == typeID && r.Cleaning == Clean && !h.roomInUse(r.Number) &&
			!h.roomHeldOn(r.Number, d) {
			ready++
		}
	}
	return max(min(rooms, ready-unassigned), 0)
}

// occupies は予約が夜 d の在庫を使うかを返す。
// 取消した予約は使わない。退室済みの予約は、退室した営業日以降の夜を在庫に戻す。
func (h *Hotel) occupies(r *Reservation, d Date) bool {
	if r.Status == Cancelled || !r.Stay.contains(d) {
		return false
	}
	if r.Status != CheckedOut {
		return true
	}
	var exited time.Time
	for _, a := range h.assignments {
		if a.ReservationID == r.ID && a.ExitedAt.After(exited) {
			exited = a.ExitedAt
		}
	}
	return d.Before(BusinessDate(exited))
}

func (h *Hotel) roomHeldOn(number string, d Date) bool {
	for _, a := range h.assignments {
		if a.RoomNumber == number && a.held().contains(d) {
			return true
		}
	}
	return false
}

// ReserveRequest は予約の依頼。
// OverlapConfirmed は、日程が重なる予約があることを宿泊者に確認済みかを表す。
type ReserveRequest struct {
	RequestID        string
	GuestID          GuestID
	Guests           int
	RoomTypeID       RoomTypeID
	Stay             Stay
	OverlapConfirmed bool
}

// Reserve は予約を「確定」で作り、その時点の料金を1泊ごとに写す。
// 同じ依頼番号の予約がすでにあれば、新しく作らずにそれを返す。
// now の営業日を今日とし、今日より前に始まる日程は断る。空きも今日を基準に数える。
func (h *Hotel) Reserve(req ReserveRequest, now time.Time) (Reservation, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if req.RequestID == "" || req.Guests < 1 {
		return Reservation{}, ErrInvalidInput
	}
	if id, ok := h.byRequest[req.RequestID]; ok {
		return h.reservations[id].clone(), nil
	}
	if _, ok := h.guests[req.GuestID]; !ok {
		return Reservation{}, ErrNotFound
	}
	rt, ok := h.roomTypes[req.RoomTypeID]
	if !ok {
		return Reservation{}, ErrNotFound
	}
	if !req.Stay.valid() {
		return Reservation{}, ErrInvalidStay
	}
	today := BusinessDate(now)
	if req.Stay.From.Before(today) {
		return Reservation{}, ErrPastStay
	}
	nights := req.Stay.Nights()
	for _, d := range nights {
		if h.vacancy(rt.ID, d, today) < 1 {
			return Reservation{}, ErrNoVacancy
		}
	}
	if !req.OverlapConfirmed && h.guestHasOverlap(req.GuestID, req.Stay) {
		return Reservation{}, ErrOverlapNotConfirmed
	}

	rates := make([]NightlyRate, len(nights))
	for i, d := range nights {
		rates[i] = NightlyRate{Date: d, Amount: rt.Rate}
	}
	r := &Reservation{
		ID:         ReservationID(h.next()),
		RequestID:  req.RequestID,
		GuestID:    req.GuestID,
		Guests:     req.Guests,
		RoomTypeID: rt.ID,
		Stay:       req.Stay,
		Rates:      rates,
		Status:     Confirmed,
	}
	h.reservations[r.ID] = r
	h.byRequest[r.RequestID] = r.ID
	return r.clone(), nil
}

// Cancel は「確定」の予約を「取消」にする。
// now の営業日が初日を過ぎていたら断る。
// 全日程の夜を在庫に戻し、割り当てた部屋も手放す。
func (h *Hotel) Cancel(id ReservationID, now time.Time) (Reservation, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	r, ok := h.reservations[id]
	if !ok {
		return Reservation{}, ErrNotFound
	}
	if r.Status != Confirmed {
		return Reservation{}, ErrInvalidState
	}
	if r.Stay.From.Before(BusinessDate(now)) {
		return Reservation{}, ErrTooLate
	}
	h.assignments = slices.DeleteFunc(h.assignments, func(a *Assignment) bool {
		return a.ReservationID == id
	})
	r.Status = Cancelled
	return r.clone(), nil
}

func (h *Hotel) guestHasOverlap(g GuestID, s Stay) bool {
	for _, r := range h.reservations {
		if r.GuestID == g && (r.Status == Confirmed || r.Status == Staying) && r.Stay.overlaps(s) {
			return true
		}
	}
	return false
}

// AssignRoom は予約の期間に部屋を割り当てる。
// 部屋タイプが予約と違う部屋、すでに割り当てた期間は扱わない。
// 初日の部屋に入れないときの割り当て直しは ReassignRoom で行う。
func (h *Hotel) AssignRoom(id ReservationID, number string, period Stay) (Assignment, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	r, ok := h.reservations[id]
	if !ok {
		return Assignment{}, ErrNotFound
	}
	if r.Status != Confirmed && r.Status != Staying {
		return Assignment{}, ErrInvalidState
	}
	room, ok := h.rooms[number]
	if !ok {
		return Assignment{}, ErrNotFound
	}
	if !period.valid() || !r.Stay.covers(period) {
		return Assignment{}, ErrInvalidStay
	}
	if room.RoomTypeID != r.RoomTypeID {
		return Assignment{}, ErrRoomTypeMismatch
	}
	for _, a := range h.assignments {
		if a.ReservationID == id && a.Period.overlaps(period) {
			return Assignment{}, ErrAlreadyAssigned
		}
		if a.RoomNumber == number && a.held().overlaps(period) {
			return Assignment{}, ErrRoomTaken
		}
	}
	a := &Assignment{ID: AssignmentID(h.next()), ReservationID: id, RoomNumber: number, Period: period}
	h.assignments = append(h.assignments, a)
	return *a, nil
}
