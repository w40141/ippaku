package pms

import (
	"cmp"
	"maps"
	"slices"
)

// Snapshot は、ある時点のホテルの全データの写し。一覧の表示と保存に使う。
type Snapshot struct {
	LastID        int
	RoomTypes     []RoomType
	Rooms         []Room
	Guests        []Guest
	Reservations  []Reservation
	Assignments   []Assignment
	Charges       []Charge
	CleaningTasks []CleaningTask
}

// Snapshot は全データの写しを返す。
// 部屋は番号順、割り当て、明細行、清掃タスクは作った順、ほかはID順に並べる。
func (h *Hotel) Snapshot() Snapshot {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := Snapshot{
		LastID:        h.seq,
		RoomTypes:     sortedValues(h.roomTypes),
		Rooms:         sortedValues(h.rooms),
		Guests:        sortedValues(h.guests),
		Reservations:  sortedValues(h.reservations),
		Assignments:   values(h.assignments),
		Charges:       values(h.charges),
		CleaningTasks: values(h.tasks),
	}
	for i := range s.Reservations {
		s.Reservations[i] = s.Reservations[i].clone()
	}
	return s
}

// Restore は Snapshot で書き出したデータからホテルを作る。中身が業務ルールに合うかは確かめない。
func Restore(s Snapshot) *Hotel {
	h := NewHotel()
	h.seq = s.LastID
	for _, t := range s.RoomTypes {
		h.roomTypes[t.ID] = &t
	}
	for _, r := range s.Rooms {
		h.rooms[r.Number] = &r
	}
	for _, g := range s.Guests {
		h.guests[g.ID] = &g
	}
	for i := range s.Reservations {
		r := s.Reservations[i].clone()
		h.reservations[r.ID] = &r
		h.byRequest[r.RequestID] = r.ID
	}
	h.assignments = pointers(s.Assignments)
	h.charges = pointers(s.Charges)
	h.tasks = pointers(s.CleaningTasks)
	return h
}

func sortedValues[K cmp.Ordered, V any](m map[K]*V) []V {
	vs := make([]V, 0, len(m))
	for _, k := range slices.Sorted(maps.Keys(m)) {
		vs = append(vs, *m[k])
	}
	return vs
}

func values[V any](ps []*V) []V {
	vs := make([]V, len(ps))
	for i, p := range ps {
		vs[i] = *p
	}
	return vs
}

func pointers[V any](vs []V) []*V {
	ps := make([]*V, len(vs))
	for i, v := range vs {
		ps[i] = &v
	}
	return ps
}
