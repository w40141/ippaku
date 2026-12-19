package pms

import (
	"slices"
)

// Vacancy は、ある部屋タイプのある夜に売れる部屋の数。
type Vacancy struct {
	RoomTypeID RoomTypeID
	Date       Date
	Rooms      int
}

// Availability は日程の夜ごと、部屋タイプごとの空きを返す。
func (h *Hotel) Availability(s Stay) []Vacancy {
	h.mu.Lock()
	defer h.mu.Unlock()
	ids := make([]RoomTypeID, 0, len(h.roomTypes))
	for id := range h.roomTypes {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	var vs []Vacancy
	for _, id := range ids {
		for _, d := range s.Nights() {
			vs = append(vs, Vacancy{RoomTypeID: id, Date: d, Rooms: h.vacancy(id, d)})
		}
	}
	return vs
}

func (h *Hotel) vacancy(typeID RoomTypeID, d Date) int {
	n := 0
	for _, r := range h.rooms {
		if r.RoomTypeID == typeID {
			n++
		}
	}
	for _, r := range h.reservations {
		if r.RoomTypeID == typeID && r.Stay.contains(d) {
			n--
		}
	}
	return n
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
func (h *Hotel) Reserve(req ReserveRequest) (Reservation, error) {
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
	nights := req.Stay.Nights()
	for _, d := range nights {
		if h.vacancy(rt.ID, d) < 1 {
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

func (h *Hotel) guestHasOverlap(g GuestID, s Stay) bool {
	for _, r := range h.reservations {
		if r.GuestID == g && (r.Status == Confirmed || r.Status == Staying) && r.Stay.overlaps(s) {
			return true
		}
	}
	return false
}

// AssignRoom は予約の期間に部屋を割り当てる。
// 部屋タイプが予約と違う部屋、すでに割り当てた期間の割り当て直しは、まだ扱わない。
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
		if !a.Period.overlaps(period) {
			continue
		}
		if a.ReservationID == id {
			return Assignment{}, ErrAlreadyAssigned
		}
		if a.RoomNumber == number {
			return Assignment{}, ErrRoomTaken
		}
	}
	a := &Assignment{ID: AssignmentID(h.next()), ReservationID: id, RoomNumber: number, Period: period}
	h.assignments = append(h.assignments, a)
	return *a, nil
}
