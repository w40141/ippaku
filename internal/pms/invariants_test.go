package pms_test

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/w40141/ippaku/internal/pms"
)

// TestInvariants は、でたらめな順に操作を続けても、docs/domain.md の約束が破れないことを確かめる。
// 操作が成功したときは、その操作の条件を満たしていたかを確かめる。
// 操作のたびに、売りすぎや部屋の二重割り当てがないかを確かめる。
// ときどきデータを書き出して読み直し、保存をはさんでも約束が破れないことも確かめる。
func TestInvariants(t *testing.T) {
	const seeds, steps = 50, 500
	for seed := range uint64(seeds) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			w := newWorld(t, seed)
			for step := range steps {
				if step%50 == 0 {
					w.h = reload(t, w.h)
				}
				w.step()
				if t.Failed() {
					t.Fatalf("seed %d の %d 手目で約束が破れた", seed, step)
				}
			}
		})
	}
}

// world は、ホテルと、テストの側で覚えておく事実を持つ。
type world struct {
	t   *testing.T
	h   *pms.Hotel
	rnd *rand.Rand
	now time.Time

	types       []pms.RoomTypeID
	rates       map[pms.RoomTypeID]int
	rooms       []string
	roomType    map[string]pms.RoomTypeID
	guests      []pms.GuestID
	ids         []pms.ReservationID
	assignments []*pms.Assignment
	exited      map[pms.ReservationID]pms.Date // 退室した営業日
	inUse       map[string]pms.ReservationID   // 入室中の部屋
	requests    int
}

func newWorld(t *testing.T, seed uint64) *world {
	w := &world{
		t:        t,
		h:        pms.NewHotel(),
		rnd:      rand.New(rand.NewPCG(seed, seed)), //nolint:gosec // 失敗をシードで再現するため
		now:      at(19, 10),
		rates:    map[pms.RoomTypeID]int{},
		roomType: map[string]pms.RoomTypeID{},
		exited:   map[pms.ReservationID]pms.Date{},
		inUse:    map[string]pms.ReservationID{},
	}
	for i, rate := range []int{8000, 12000} {
		id, err := w.h.AddRoomType(fmt.Sprint("タイプ", i), rate, 2)
		if err != nil {
			t.Fatal(err)
		}
		w.types = append(w.types, id)
		w.rates[id] = rate
	}
	for _, name := range []string{"A", "B", "C"} {
		g, err := w.h.AddGuest(name, "")
		if err != nil {
			t.Fatal(err)
		}
		w.guests = append(w.guests, g)
	}
	w.addRoom()
	w.addRoom()
	return w
}

func (w *world) today() pms.Date { return pms.BusinessDate(w.now) }

func pick[T any](w *world, xs []T) T { return xs[w.rnd.IntN(len(xs))] }

// target は、たいていは状態 want の予約を、ときどき状態を問わない予約を選ぶ。
// 状態の合わない予約で、操作が断られることも確かめるため。
func (w *world) target(want pms.ReservationStatus) pms.Reservation {
	var matched []pms.Reservation
	for _, id := range w.ids {
		if r, _ := w.h.Reservation(id); r.Status == want {
			matched = append(matched, r)
		}
	}
	if len(matched) == 0 || w.rnd.IntN(5) == 0 {
		r, _ := w.h.Reservation(pick(w, w.ids))
		return r
	}
	return pick(w, matched)
}

func (w *world) step() {
	switch n := w.rnd.IntN(100); {
	case n < 3 && len(w.rooms) < 5:
		w.addRoom()
	case n < 25:
		w.reserve()
	case n < 29 && len(w.ids) > 0:
		w.cancel()
	case n < 41 && len(w.ids) > 0:
		w.assign()
	case n < 45 && len(w.ids) > 0:
		w.reassign()
	case n < 58 && len(w.ids) > 0:
		w.checkIn()
	case n < 68 && len(w.ids) > 0:
		w.pay()
	case n < 78 && len(w.ids) > 0:
		w.checkOut()
	case n < 87:
		w.clean()
	case n < 90 && len(w.ids) > 0:
		w.addCharge()
	default:
		w.now = w.now.Add(time.Duration(1+w.rnd.IntN(12)) * time.Hour)
	}
	w.check()
}

func (w *world) addRoom() {
	number := fmt.Sprint(100 + len(w.rooms))
	typeID := pick(w, w.types)
	if err := w.h.AddRoom(number, typeID); err != nil {
		w.t.Fatal(err)
	}
	w.rooms = append(w.rooms, number)
	w.roomType[number] = typeID
}

// randomStay は、今日の少し前から数日先までの日程を作る。
func (w *world) randomStay() pms.Stay {
	from := w.today().AddDays(w.rnd.IntN(8) - 2)
	return pms.Stay{From: from, To: from.AddDays(1 + w.rnd.IntN(3))}
}

func (w *world) reserve() {
	req := pms.ReserveRequest{
		RequestID:        fmt.Sprint("req-", w.requests),
		GuestID:          pick(w, w.guests),
		Guests:           1,
		RoomTypeID:       pick(w, w.types),
		Stay:             w.randomStay(),
		OverlapConfirmed: w.rnd.IntN(2) == 0,
	}
	w.requests++
	before := w.h.Availability(req.Stay, w.now)
	r, err := w.h.Reserve(req, w.now)
	if err != nil {
		return
	}
	if req.Stay.From.Before(w.today()) {
		w.t.Errorf("今日 %v より前に始まる日程 %v を予約できた", w.today(), req.Stay)
	}
	for _, v := range before {
		if v.RoomTypeID == req.RoomTypeID && v.Rooms < 1 {
			w.t.Errorf("空きのない夜 %v を予約できた", v.Date)
		}
	}
	nights := req.Stay.Nights()
	if r.Status != pms.Confirmed || len(r.Rates) != len(nights) {
		w.t.Errorf("予約 = %+v, want 確定で %d 泊分の料金", r, len(nights))
	}
	for _, rate := range r.Rates {
		if rate.Amount != w.rates[req.RoomTypeID] {
			w.t.Errorf("1泊の料金 = %d, want %d", rate.Amount, w.rates[req.RoomTypeID])
		}
	}
	w.ids = append(w.ids, r.ID)
}

func (w *world) assign() {
	r := w.target(pms.Confirmed)
	nights := r.Stay.Nights()
	from := w.rnd.IntN(len(nights))
	period := pms.Stay{From: nights[from], To: nights[from].AddDays(1 + w.rnd.IntN(len(nights)-from))}
	a, err := w.h.AssignRoom(r.ID, pick(w, w.rooms), period)
	if err != nil {
		return
	}
	if r.Status != pms.Confirmed && r.Status != pms.Staying {
		w.t.Errorf("状態 %v の予約に部屋を割り当てられた", r.Status)
	}
	w.assignments = append(w.assignments, &a)
}

// ready は、部屋が清掃済みで、誰も入っていないかを返す。
func (w *world) ready(number string) bool {
	room, _ := w.h.Room(number)
	_, inUse := w.inUse[number]
	return room.Cleaning == pms.Clean && !inUse
}

// free は、a 以外の割り当てが、a の期間に部屋を押さえていないかを返す。
func (w *world) free(number string, a *pms.Assignment) bool {
	for _, b := range w.assignments {
		held := w.held(b)
		if b != a && b.RoomNumber == number &&
			held.From.Before(a.Period.To) && a.Period.From.Before(held.To) {
			return false
		}
	}
	return true
}

// reassign は、割り当て直した部屋にすぐ入れることと、断られたら本当に部屋がないことを確かめる。
func (w *world) reassign() {
	r := w.target(pms.Confirmed)
	var first *pms.Assignment
	for _, a := range w.assignments {
		if a.ReservationID == r.ID && a.Period.From == r.Stay.From {
			first = a
		}
	}
	got, err := w.h.ReassignRoom(r.ID, w.now)
	if errors.Is(err, pms.ErrNoReadyRoom) {
		for _, number := range w.rooms {
			if w.roomType[number] == r.RoomTypeID && w.ready(number) && w.free(number, first) {
				w.t.Errorf("部屋 %s に入れるのに、割り当て直しを断られた", number)
			}
		}
	}
	if err != nil {
		return
	}
	switch {
	case r.Status != pms.Confirmed:
		w.t.Errorf("状態 %v の予約の部屋を割り当て直せた", r.Status)
	case w.today().Before(r.Stay.From) || !w.today().Before(r.Stay.To):
		w.t.Errorf("日程 %v の外の %v に割り当て直せた", r.Stay, w.today())
	case first == nil:
		w.t.Errorf("初日の部屋がないまま割り当て直せた")
	case got.Period != first.Period:
		w.t.Errorf("割り当て直しで期間が %v から %v に変わった", first.Period, got.Period)
	case w.roomType[got.RoomNumber] != r.RoomTypeID:
		w.t.Errorf("違う部屋タイプの部屋 %s に割り当て直した", got.RoomNumber)
	case !w.ready(got.RoomNumber):
		w.t.Errorf("まだ入れない部屋 %s に割り当て直した", got.RoomNumber)
	case w.ready(first.RoomNumber) && got.RoomNumber != first.RoomNumber:
		w.t.Errorf("もう入れる部屋 %s から %s に替えた", first.RoomNumber, got.RoomNumber)
	default:
		*first = got
	}
}

// cancel は、取消した予約の夜が在庫に戻ることも確かめる。
func (w *world) cancel() {
	r := w.target(pms.Confirmed)
	before := w.h.Availability(r.Stay, w.now)
	started := r.Stay.From.Before(w.today())
	got, err := w.h.Cancel(r.ID, w.now)
	if err != nil {
		if r.Status == pms.Confirmed && !started {
			w.t.Errorf("初日を過ぎていない確定の予約を取消できない: %v", err)
		}
		return
	}
	if started {
		w.t.Errorf("初日 %v を過ぎた %v に取消できた", r.Stay.From, w.today())
	}
	if r.Status != pms.Confirmed {
		w.t.Errorf("状態 %v の予約を取消できた", r.Status)
	}
	if got.Status != pms.Cancelled {
		w.t.Errorf("取消した予約の状態 = %v, want %v", got.Status, pms.Cancelled)
	}
	if cs := w.h.Charges(r.ID); len(cs) != 0 {
		w.t.Errorf("取消した予約に明細行 %+v がある", cs)
	}
	for i, v := range w.h.Availability(r.Stay, w.now) {
		want := before[i].Rooms
		if v.RoomTypeID == r.RoomTypeID && v.Date != w.today() {
			want++
		}
		// 今日の夜の空きは清掃済みの部屋の数にもよるので、減らないことだけを確かめる
		if v.Rooms < want || (v.Date != w.today() && v.Rooms != want) {
			w.t.Errorf("取消後の空き = %+v, 取消前 = %+v", v, before[i])
		}
	}
	w.assignments = slices.DeleteFunc(w.assignments, func(a *pms.Assignment) bool {
		return a.ReservationID == r.ID
	})
}

// firstRoom は、予約の初日に割り当てた部屋を返す。
func (w *world) firstRoom(r pms.Reservation) (string, bool) {
	for _, a := range w.assignments {
		if a.ReservationID == r.ID && a.Period.From == r.Stay.From {
			return a.RoomNumber, true
		}
	}
	return "", false
}

func (w *world) checkIn() {
	r := w.target(pms.Confirmed)
	number, assigned := w.firstRoom(r)
	room, _ := w.h.Room(number)
	_, inUse := w.inUse[number]
	if _, err := w.h.CheckIn(r.ID, w.now); err != nil {
		return
	}
	switch {
	case r.Status != pms.Confirmed:
		w.t.Errorf("状態 %v の予約がチェックインできた", r.Status)
	case w.today().Before(r.Stay.From):
		w.t.Errorf("初日 %v より前の %v にチェックインできた", r.Stay.From, w.today())
	case !w.today().Before(r.Stay.To):
		w.t.Errorf("終了日 %v 以降の %v にチェックインできた", r.Stay.To, w.today())
	case !assigned:
		w.t.Errorf("初日の部屋がないままチェックインできた")
	case room.Cleaning != pms.Clean:
		w.t.Errorf("清掃状態 %v の部屋 %s にチェックインできた", room.Cleaning, number)
	case inUse:
		w.t.Errorf("使用中の部屋 %s にチェックインできた", number)
	}
	w.inUse[number] = r.ID
	total := 0
	for _, c := range w.h.Charges(r.ID) {
		total += c.Amount
	}
	if want := w.rates[r.RoomTypeID] * len(r.Stay.Nights()); total != want {
		w.t.Errorf("チェックイン後の明細の合計 = %d, want %d", total, want)
	}
}

// addCharge は、滞在中の予約にだけ、未払いの明細行がちょうど1行増えることを確かめる。
func (w *world) addCharge() {
	r := w.target(pms.Staying)
	before := w.h.Charges(r.ID)
	amount := w.rnd.IntN(3000) - 500
	c, err := w.h.AddCharge(r.ID, "差額", amount, w.now)
	after := w.h.Charges(r.ID)
	if ok := r.Status == pms.Staying && amount > 0; ok != (err == nil) {
		w.t.Errorf("状態 %v の予約に %d 円の明細行を追加: err = %v", r.Status, amount, err)
	}
	if err != nil {
		if len(after) != len(before) {
			w.t.Errorf("断ったのに明細行が %d 行から %d 行になった", len(before), len(after))
		}
		return
	}
	if len(after) != len(before)+1 || after[len(after)-1] != c {
		w.t.Errorf("追加後の明細 = %+v, want 末尾に %+v だけが増える", after, c)
	}
	if c.Paid || c.Amount != amount || c.Date != w.today() {
		w.t.Errorf("追加した明細行 = %+v, want 今日 %v の未払いの %d 円", c, w.today(), amount)
	}
}

// pay は、予約の未払いの明細行をすべて支払い、支払い済みの明細行の二重払いを試す。
func (w *world) pay() {
	for _, c := range w.h.Charges(w.target(pms.Staying).ID) {
		_, err := w.h.RecordPayment(c.ID, "現金", w.now)
		if c.Paid && !errors.Is(err, pms.ErrAlreadyPaid) {
			w.t.Errorf("支払い済みの明細行を再び支払えた: err = %v", err)
		}
		if !c.Paid && err != nil {
			w.t.Errorf("未払いの明細行を支払えない: %v", err)
		}
	}
}

func (w *world) checkOut() {
	r := w.target(pms.Staying)
	id := r.ID
	unpaid := false
	for _, c := range w.h.Charges(id) {
		unpaid = unpaid || !c.Paid
	}
	if _, err := w.h.CheckOut(id, w.now); err != nil {
		return
	}
	if r.Status != pms.Staying {
		w.t.Errorf("状態 %v の予約がチェックアウトできた", r.Status)
	}
	if unpaid {
		w.t.Errorf("未払いのままチェックアウトできた")
	}
	for number, owner := range w.inUse {
		if owner == id {
			delete(w.inUse, number)
			if room, _ := w.h.Room(number); room.Cleaning != pms.Dirty {
				w.t.Errorf("退室した部屋 %s の清掃状態 = %v, want %v", number, room.Cleaning, pms.Dirty)
			}
		}
	}
	w.exited[id] = w.today()
}

func (w *world) clean() {
	number := pick(w, w.rooms)
	if w.rnd.IntN(2) == 0 {
		_ = w.h.StartCleaning(number)
	} else {
		_ = w.h.FinishCleaning(number)
	}
}

// occupies は、予約が夜 d の在庫を使っているかを返す。
func (w *world) occupies(r *pms.Reservation, d pms.Date) bool {
	if d.Before(r.Stay.From) || !d.Before(r.Stay.To) {
		return false
	}
	switch r.Status {
	case pms.Confirmed, pms.Staying:
		return true
	case pms.CheckedOut:
		return d.Before(w.exited[r.ID])
	case pms.Cancelled:
		return false
	}
	return false
}

// held は、割り当てが部屋を押さえている期間を返す。退室した営業日以降は手放す。
func (w *world) held(a *pms.Assignment) pms.Stay {
	exit, ok := w.exited[a.ReservationID]
	if !ok || a.Period.To.Before(exit) {
		return a.Period
	}
	if exit.Before(a.Period.From) {
		exit = a.Period.From
	}
	return pms.Stay{From: a.Period.From, To: exit}
}

// check は、どの操作の後でも成り立つべき約束を確かめる。
func (w *world) check() {
	window := pms.Stay{From: w.today().AddDays(-3), To: w.today().AddDays(10)}
	reservations := make([]*pms.Reservation, len(w.ids))
	for i, id := range w.ids {
		r, _ := w.h.Reservation(id)
		reservations[i] = &r
	}

	// 売りすぎない
	for _, typeID := range w.types {
		rooms := 0
		for _, number := range w.rooms {
			if w.roomType[number] == typeID {
				rooms++
			}
		}
		for _, d := range window.Nights() {
			used := 0
			for _, r := range reservations {
				if r.RoomTypeID == typeID && w.occupies(r, d) {
					used++
				}
			}
			if used > rooms {
				w.t.Errorf("タイプ %v の %v の夜に %d 室分を売った。部屋は %d 室", typeID, d, used, rooms)
			}
		}
	}

	// 空きは負にならず、売った分を引いた数を超えない
	for _, v := range w.h.Availability(window, w.now) {
		if v.Rooms < 0 {
			w.t.Errorf("空き %+v が負", v)
		}
		free := 0
		for _, number := range w.rooms {
			if w.roomType[number] == v.RoomTypeID {
				free++
			}
		}
		for _, r := range reservations {
			if r.RoomTypeID == v.RoomTypeID && w.occupies(r, v.Date) {
				free--
			}
		}
		if v.Rooms > free {
			w.t.Errorf("空き %+v が、部屋数から売った分を引いた %d を超える", v, free)
		}
	}

	// 同じ部屋の同じ夜を、2つの割り当てで押さえない
	for i, a := range w.assignments {
		for _, b := range w.assignments[i+1:] {
			if a.RoomNumber != b.RoomNumber {
				continue
			}
			ha, hb := w.held(a), w.held(b)
			if ha.From.Before(hb.To) && hb.From.Before(ha.To) {
				w.t.Errorf("部屋 %s で割り当て %+v と %+v が重なる", a.RoomNumber, a, b)
			}
		}
	}

	// 滞在中の予約だけが部屋に入っている
	for number, id := range w.inUse {
		if r, _ := w.h.Reservation(id); r.Status != pms.Staying {
			w.t.Errorf("部屋 %s に入っている予約の状態 = %v, want %v", number, r.Status, pms.Staying)
		}
	}

	// 清掃済みの部屋に、終わっていない清掃タスクはない
	for _, task := range w.h.CleaningTasks() {
		room, _ := w.h.Room(task.RoomNumber)
		if room.Cleaning == pms.Clean && task.Status != pms.TaskDone {
			w.t.Errorf("清掃済みの部屋 %s の清掃タスクが %v のまま", task.RoomNumber, task.Status)
		}
	}
}
