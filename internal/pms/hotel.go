// Package pms は、1館のホテルの予約、部屋、明細、清掃をメモリ上で管理する。
package pms

import (
	"errors"
	"sync"
	"time"
)

var (
	ErrNotFound            = errors.New("pms: not found")
	ErrInvalidInput        = errors.New("pms: invalid input")
	ErrInvalidStay         = errors.New("pms: invalid stay")
	ErrStayEnded           = errors.New("pms: after the last night")
	ErrPastStay            = errors.New("pms: stay starts before today")
	ErrTooEarly            = errors.New("pms: before the first night")
	ErrTooLate             = errors.New("pms: cancellation after the first day")
	ErrInvalidState        = errors.New("pms: invalid state")
	ErrNoVacancy           = errors.New("pms: no vacancy")
	ErrOverlapNotConfirmed = errors.New("pms: overlapping reservation not confirmed by guest")
	ErrRoomTypeMismatch    = errors.New("pms: room type differs from reservation")
	ErrAlreadyAssigned     = errors.New("pms: period already assigned")
	ErrRoomTaken           = errors.New("pms: room assigned to another reservation")
	ErrNotAssigned         = errors.New("pms: room not assigned")
	ErrRoomNotClean        = errors.New("pms: room not clean")
	ErrRoomInUse           = errors.New("pms: room in use")
	ErrNoReadyRoom         = errors.New("pms: no room ready to enter")
	ErrUnpaid              = errors.New("pms: unpaid charges remain")
	ErrAlreadyPaid         = errors.New("pms: charge already paid")
)

type (
	RoomTypeID     int
	GuestID        int
	ReservationID  int
	AssignmentID   int
	ChargeID       int
	CleaningTaskID int
)

// RoomType は部屋タイプ。料金は1部屋1泊の円。
type RoomType struct {
	ID       RoomTypeID
	Name     string
	Rate     int
	Capacity int
}

// CleaningStatus は部屋の清掃状態。
type CleaningStatus string

const (
	Clean    CleaningStatus = "clean"    // 清掃済み
	Dirty    CleaningStatus = "dirty"    // 要清掃
	Cleaning CleaningStatus = "cleaning" // 清掃中
)

// Room は部屋。使用中かどうかは割り当てから判断する。
type Room struct {
	Number     string
	RoomTypeID RoomTypeID
	Cleaning   CleaningStatus
}

// Guest は宿泊者。
type Guest struct {
	ID      GuestID
	Name    string
	Contact string
}

// ReservationStatus は予約の状態。
type ReservationStatus string

const (
	Confirmed  ReservationStatus = "confirmed"   // 確定
	Staying    ReservationStatus = "staying"     // 滞在中
	CheckedOut ReservationStatus = "checked_out" // 退室済み
	Cancelled  ReservationStatus = "cancelled"   // 取消
)

// NightlyRate は予約時に写した1泊の料金。
type NightlyRate struct {
	Date   Date
	Amount int
}

// Reservation は予約。1つの予約が一連の宿泊を表す。
type Reservation struct {
	ID         ReservationID
	RequestID  string
	GuestID    GuestID
	Guests     int
	RoomTypeID RoomTypeID
	Stay       Stay
	Rates      []NightlyRate
	Status     ReservationStatus
}

// Assignment は予約の一部の期間に部屋を割り当てたもの。
// EnteredAt、ExitedAt はゼロ値なら未入室、未退室。
type Assignment struct {
	ID            AssignmentID
	ReservationID ReservationID
	RoomNumber    string
	Period        Stay
	EnteredAt     time.Time
	ExitedAt      time.Time
}

// InUse は、入室していて、まだ退室していないかを返す。
func (a *Assignment) InUse() bool {
	return !a.EnteredAt.IsZero() && a.ExitedAt.IsZero()
}

// held は部屋を押さえている期間を返す。退室したら、退室した営業日以降の夜を手放す。
func (a *Assignment) held() Stay {
	if a.ExitedAt.IsZero() {
		return a.Period
	}
	end := BusinessDate(a.ExitedAt)
	if end.Before(a.Period.From) {
		end = a.Period.From
	}
	if a.Period.To.Before(end) {
		end = a.Period.To
	}
	return Stay{From: a.Period.From, To: end}
}

// Charge は明細行。
type Charge struct {
	ID            ChargeID
	ReservationID ReservationID
	Date          Date
	Item          string
	Amount        int
	Paid          bool
	PaidAt        time.Time
	Method        string
}

// CleaningTaskStatus は清掃タスクの状態。
type CleaningTaskStatus string

const (
	TaskOpen       CleaningTaskStatus = "open"        // 未着手
	TaskInProgress CleaningTaskStatus = "in_progress" // 作業中
	TaskDone       CleaningTaskStatus = "done"        // 完了
)

// CleaningTask は清掃タスク。担当と期限はまだ決める操作がない。
type CleaningTask struct {
	ID         CleaningTaskID
	RoomNumber string
	Assignee   string
	Due        time.Time
	Status     CleaningTaskStatus
}

// Hotel は1館分のデータと操作を持つ。業務ルールはすべて操作の中で確かめる。
type Hotel struct {
	mu sync.Mutex

	seq          int
	roomTypes    map[RoomTypeID]*RoomType
	rooms        map[string]*Room
	guests       map[GuestID]*Guest
	reservations map[ReservationID]*Reservation
	byRequest    map[string]ReservationID
	assignments  []*Assignment
	charges      []*Charge
	tasks        []*CleaningTask
}

// NewHotel は空のホテルを作る。
func NewHotel() *Hotel {
	return &Hotel{
		roomTypes:    map[RoomTypeID]*RoomType{},
		rooms:        map[string]*Room{},
		guests:       map[GuestID]*Guest{},
		reservations: map[ReservationID]*Reservation{},
		byRequest:    map[string]ReservationID{},
	}
}

func (h *Hotel) next() int {
	h.seq++
	return h.seq
}

// AddRoomType は部屋タイプを足す。
func (h *Hotel) AddRoomType(name string, rate, capacity int) (RoomTypeID, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if name == "" || rate < 0 || capacity < 1 {
		return 0, ErrInvalidInput
	}
	id := RoomTypeID(h.next())
	h.roomTypes[id] = &RoomType{ID: id, Name: name, Rate: rate, Capacity: capacity}
	return id, nil
}

// AddRoom は部屋を足す。足した部屋は要清掃から始まる。
func (h *Hotel) AddRoom(number string, typeID RoomTypeID) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if number == "" {
		return ErrInvalidInput
	}
	if _, ok := h.rooms[number]; ok {
		return ErrInvalidInput
	}
	if _, ok := h.roomTypes[typeID]; !ok {
		return ErrNotFound
	}
	h.rooms[number] = &Room{Number: number, RoomTypeID: typeID, Cleaning: Dirty}
	return nil
}

// AddGuest は宿泊者を足す。
func (h *Hotel) AddGuest(name, contact string) (GuestID, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if name == "" {
		return 0, ErrInvalidInput
	}
	id := GuestID(h.next())
	h.guests[id] = &Guest{ID: id, Name: name, Contact: contact}
	return id, nil
}

// Room は部屋を返す。
func (h *Hotel) Room(number string) (Room, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	r, ok := h.rooms[number]
	if !ok {
		return Room{}, false
	}
	return *r, true
}

// Reservation は予約を返す。
func (h *Hotel) Reservation(id ReservationID) (Reservation, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	r, ok := h.reservations[id]
	if !ok {
		return Reservation{}, false
	}
	return r.clone(), true
}

func (r *Reservation) clone() Reservation {
	c := *r
	c.Rates = append([]NightlyRate(nil), r.Rates...)
	return c
}
