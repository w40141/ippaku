package pms_test

import (
	"errors"
	"testing"
	"time"

	"github.com/w40141/ippaku/internal/pms"
)

var jst = time.FixedZone("JST", 9*60*60)

// booked は、宿泊日より前に予約するときの現在時刻。
var booked = at(19, 12)

func at(day, hour int) time.Time {
	return time.Date(2026, time.December, day, hour, 0, 0, 0, jst)
}

func date(day int) pms.Date {
	return pms.NewDate(2026, time.December, day)
}

func stay(from, to int) pms.Stay {
	return pms.Stay{From: date(from), To: date(to)}
}

// addCleanRoom は部屋を足し、清掃を済ませる。
func addCleanRoom(t *testing.T, h *pms.Hotel, number string, typeID pms.RoomTypeID) {
	t.Helper()
	if err := h.AddRoom(number, typeID); err != nil {
		t.Fatal(err)
	}
	if err := h.StartCleaning(number); err != nil {
		t.Fatal(err)
	}
	if err := h.FinishCleaning(number); err != nil {
		t.Fatal(err)
	}
}

// setup は、清掃済みのシングル1室だけのホテルと宿泊者2人を用意する。
func setup(t *testing.T) (h *pms.Hotel, single pms.RoomTypeID, alice, bob pms.GuestID) {
	t.Helper()
	h = pms.NewHotel()
	single, err := h.AddRoomType("シングル", 8000, 1)
	if err != nil {
		t.Fatal(err)
	}
	addCleanRoom(t, h, "101", single)
	alice, err = h.AddGuest("Alice", "alice@example.com")
	if err != nil {
		t.Fatal(err)
	}
	bob, err = h.AddGuest("Bob", "bob@example.com")
	if err != nil {
		t.Fatal(err)
	}
	return h, single, alice, bob
}

func vacancy(t *testing.T, h *pms.Hotel, s pms.Stay, now time.Time) map[pms.Date]int {
	t.Helper()
	got := map[pms.Date]int{}
	for _, v := range h.Availability(s, now) {
		got[v.Date] = v.Rooms
	}
	return got
}

// 予約→部屋の割り当て→チェックイン→支払いの記録→チェックアウト→清掃→再び予約、を一周する。
func TestOneNightCycle(t *testing.T) {
	h, single, alice, bob := setup(t)

	// 予約：12/20〜12/22 は2泊
	if got := vacancy(t, h, stay(20, 22), booked); got[date(20)] != 1 || got[date(21)] != 1 {
		t.Fatalf("空室 = %v, want 1室ずつ", got)
	}
	res, err := h.Reserve(pms.ReserveRequest{
		RequestID: "req-1", GuestID: alice, Guests: 1, RoomTypeID: single, Stay: stay(20, 22),
	}, booked)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != pms.Confirmed {
		t.Fatalf("状態 = %v, want %v", res.Status, pms.Confirmed)
	}
	if len(res.Rates) != 2 || res.Rates[0].Amount != 8000 || res.Rates[1].Amount != 8000 {
		t.Fatalf("1泊ごとの料金 = %v", res.Rates)
	}
	got := vacancy(t, h, stay(20, 23), booked)
	if got[date(20)] != 0 || got[date(21)] != 0 || got[date(22)] != 1 {
		t.Fatalf("予約後の空室 = %v, want 20日と21日が0、22日が1", got)
	}

	// 部屋の割り当て
	if _, err := h.AssignRoom(res.ID, "101", stay(20, 22)); err != nil {
		t.Fatal(err)
	}

	// チェックイン：宿泊料金の明細行が1泊ごとにできる
	res, err = h.CheckIn(res.ID, at(20, 15))
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != pms.Staying {
		t.Fatalf("状態 = %v, want %v", res.Status, pms.Staying)
	}
	charges := h.Charges(res.ID)
	if len(charges) != 2 {
		t.Fatalf("明細行 = %v, want 2行", charges)
	}
	for _, c := range charges {
		if c.Amount != 8000 || c.Paid {
			t.Fatalf("明細行 = %+v, want 8000円の未払い", c)
		}
	}

	// 未払いがあるとチェックアウトできない
	if _, err := h.CheckOut(res.ID, at(22, 10)); !errors.Is(err, pms.ErrUnpaid) {
		t.Fatalf("未払いでのチェックアウト: err = %v, want %v", err, pms.ErrUnpaid)
	}

	// 支払いの記録
	for _, c := range charges {
		paid, err := h.RecordPayment(c.ID, "現金", at(22, 9))
		if err != nil {
			t.Fatal(err)
		}
		if !paid.Paid || !paid.PaidAt.Equal(at(22, 9)) || paid.Method != "現金" {
			t.Fatalf("支払い済みの明細行 = %+v", paid)
		}
	}

	// チェックアウト：部屋が要清掃になり、清掃タスクができる
	res, err = h.CheckOut(res.ID, at(22, 10))
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != pms.CheckedOut {
		t.Fatalf("状態 = %v, want %v", res.Status, pms.CheckedOut)
	}
	room, _ := h.Room("101")
	if room.Cleaning != pms.Dirty {
		t.Fatalf("清掃状態 = %v, want %v", room.Cleaning, pms.Dirty)
	}
	tasks := h.CleaningTasks()
	if len(tasks) != 1 || tasks[0].RoomNumber != "101" || tasks[0].Status != pms.TaskOpen {
		t.Fatalf("清掃タスク = %+v", tasks)
	}

	// 清掃が終わるまで、22日の夜は当日売りできない
	walkIn := pms.ReserveRequest{
		RequestID:  "req-2",
		GuestID:    bob,
		Guests:     1,
		RoomTypeID: single,
		Stay:       stay(22, 23),
	}
	if got := vacancy(t, h, stay(22, 23), at(22, 11)); got[date(22)] != 0 {
		t.Fatalf("清掃前の当日の空室 = %v, want 0", got[date(22)])
	}
	if _, err := h.Reserve(walkIn, at(22, 11)); !errors.Is(err, pms.ErrNoVacancy) {
		t.Fatalf("清掃前の当日売り: err = %v, want %v", err, pms.ErrNoVacancy)
	}

	// 清掃
	if err := h.StartCleaning("101"); err != nil {
		t.Fatal(err)
	}
	if room, _ := h.Room("101"); room.Cleaning != pms.Cleaning {
		t.Fatalf("清掃状態 = %v, want %v", room.Cleaning, pms.Cleaning)
	}
	if err := h.FinishCleaning("101"); err != nil {
		t.Fatal(err)
	}
	if room, _ := h.Room("101"); room.Cleaning != pms.Clean {
		t.Fatalf("清掃状態 = %v, want %v", room.Cleaning, pms.Clean)
	}
	if tasks := h.CleaningTasks(); tasks[0].Status != pms.TaskDone {
		t.Fatalf("清掃タスク = %+v, want 完了", tasks[0])
	}

	// 再び予約：清掃済みになれば、22日の夜を当日売りできる
	if got := vacancy(t, h, stay(22, 23), at(22, 13)); got[date(22)] != 1 {
		t.Fatalf("清掃後の当日の空室 = %v, want 1", got[date(22)])
	}
	next, err := h.Reserve(walkIn, at(22, 13))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.AssignRoom(next.ID, "101", stay(22, 23)); err != nil {
		t.Fatal(err)
	}
	next, err = h.CheckIn(next.ID, at(22, 15))
	if err != nil {
		t.Fatal(err)
	}
	if next.Status != pms.Staying {
		t.Fatalf("状態 = %v, want %v", next.Status, pms.Staying)
	}
}

// checkedIn は、101号室に12/20から泊まるAliceの予約を作り、チェックインまで進める。
func checkedIn(
	t *testing.T,
	h *pms.Hotel,
	single pms.RoomTypeID,
	alice pms.GuestID,
	s pms.Stay,
) pms.ReservationID {
	t.Helper()
	res, err := h.Reserve(
		pms.ReserveRequest{
			RequestID:  "req-alice",
			GuestID:    alice,
			Guests:     1,
			RoomTypeID: single,
			Stay:       s,
		},
		booked,
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.AssignRoom(res.ID, "101", s); err != nil {
		t.Fatal(err)
	}
	if _, err := h.CheckIn(res.ID, at(20, 15)); err != nil {
		t.Fatal(err)
	}
	return res.ID
}

func payAll(t *testing.T, h *pms.Hotel, id pms.ReservationID, now time.Time) {
	t.Helper()
	for _, c := range h.Charges(id) {
		if _, err := h.RecordPayment(c.ID, "現金", now); err != nil {
			t.Fatal(err)
		}
	}
}

func TestEarlyCheckOut(t *testing.T) {
	// 12/20〜12/23 の3泊を、21日の朝に切り上げて退室する
	h, single, alice, _ := setup(t)
	id := checkedIn(t, h, single, alice, stay(20, 23))
	payAll(t, h, id, at(21, 9))
	if _, err := h.CheckOut(id, at(21, 10)); err != nil {
		t.Fatal(err)
	}

	// 翌日以降の夜は、清掃前でもすぐ在庫に戻る。当日の夜は清掃済みになるまで売れない
	got := vacancy(t, h, stay(21, 23), at(21, 11))
	if got[date(21)] != 0 || got[date(22)] != 1 {
		t.Fatalf("清掃前の空室 = %v, want 21日が0、22日が1", got)
	}
	if err := h.StartCleaning("101"); err != nil {
		t.Fatal(err)
	}
	if err := h.FinishCleaning("101"); err != nil {
		t.Fatal(err)
	}
	got = vacancy(t, h, stay(21, 23), at(21, 13))
	if got[date(21)] != 1 || got[date(22)] != 1 {
		t.Fatalf("清掃後の空室 = %v, want 1室ずつ", got)
	}
}

func TestSameDayVacancy(t *testing.T) {
	t.Run("当日着の予約が待つ要清掃の部屋とは別に、清掃済みの部屋を売れる", func(t *testing.T) {
		h, single, alice, bob := setup(t)
		if err := h.AddRoom("102", single); err != nil { // 要清掃のまま
			t.Fatal(err)
		}
		a, err := h.Reserve(
			pms.ReserveRequest{
				RequestID:  "req-1",
				GuestID:    alice,
				Guests:     1,
				RoomTypeID: single,
				Stay:       stay(22, 23),
			},
			booked,
		)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.AssignRoom(a.ID, "102", stay(22, 23)); err != nil {
			t.Fatal(err)
		}
		if got := vacancy(t, h, stay(22, 23), at(22, 11)); got[date(22)] != 1 {
			t.Fatalf("当日の空室 = %v, want 1", got[date(22)])
		}
		if _, err := h.Reserve(
			pms.ReserveRequest{
				RequestID:  "req-2",
				GuestID:    bob,
				Guests:     1,
				RoomTypeID: single,
				Stay:       stay(22, 23),
			},
			at(22, 11),
		); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("営業日は5時に切り替わる", func(t *testing.T) {
		h, single, _, _ := setup(t)
		if err := h.AddRoom("102", single); err != nil { // 要清掃のまま
			t.Fatal(err)
		}
		// 23日の深夜2時は22日の営業日なので、22日の夜は清掃済みの部屋の数まで売れる
		if got := vacancy(t, h, stay(22, 23), at(23, 2)); got[date(22)] != 1 {
			t.Fatalf("23日の深夜2時に見た22日の夜の空室 = %v, want 1", got[date(22)])
		}
		// 22日の深夜2時はまだ21日の営業日なので、22日の夜は清掃状態を問わず売れる
		night := time.Date(2026, time.December, 22, 2, 0, 0, 0, jst)
		if got := vacancy(t, h, stay(22, 23), night); got[date(22)] != 2 {
			t.Fatalf("22日の深夜2時に見た22日の夜の空室 = %v, want 2", got[date(22)])
		}
	})
}

func TestReserve(t *testing.T) {
	t.Run("同じ依頼番号なら最初の結果を返す", func(t *testing.T) {
		h, single, alice, _ := setup(t)
		req := pms.ReserveRequest{
			RequestID:  "req-1",
			GuestID:    alice,
			Guests:     1,
			RoomTypeID: single,
			Stay:       stay(20, 22),
		}
		first, err := h.Reserve(req, booked)
		if err != nil {
			t.Fatal(err)
		}
		again, err := h.Reserve(req, booked)
		if err != nil {
			t.Fatal(err)
		}
		if again.ID != first.ID {
			t.Fatalf("2回目の予約 = %v, want %v", again.ID, first.ID)
		}
	})

	t.Run("空きがなければ断る", func(t *testing.T) {
		h, single, alice, bob := setup(t)
		if _, err := h.Reserve(
			pms.ReserveRequest{
				RequestID:  "req-1",
				GuestID:    alice,
				Guests:     1,
				RoomTypeID: single,
				Stay:       stay(20, 22),
			},
			booked,
		); err != nil {
			t.Fatal(err)
		}
		_, err := h.Reserve(
			pms.ReserveRequest{
				RequestID:  "req-2",
				GuestID:    bob,
				Guests:     1,
				RoomTypeID: single,
				Stay:       stay(21, 23),
			},
			booked,
		)
		if !errors.Is(err, pms.ErrNoVacancy) {
			t.Fatalf("err = %v, want %v", err, pms.ErrNoVacancy)
		}
	})

	t.Run("日程が重なる予約は宿泊者の確認が要る", func(t *testing.T) {
		h, single, alice, _ := setup(t)
		twin, err := h.AddRoomType("ツイン", 12000, 2)
		if err != nil {
			t.Fatal(err)
		}
		addCleanRoom(t, h, "201", twin)
		if _, err := h.Reserve(
			pms.ReserveRequest{
				RequestID:  "req-1",
				GuestID:    alice,
				Guests:     1,
				RoomTypeID: single,
				Stay:       stay(20, 22),
			},
			booked,
		); err != nil {
			t.Fatal(err)
		}
		req := pms.ReserveRequest{
			RequestID:  "req-2",
			GuestID:    alice,
			Guests:     2,
			RoomTypeID: twin,
			Stay:       stay(21, 22),
		}
		if _, err := h.Reserve(req, booked); !errors.Is(err, pms.ErrOverlapNotConfirmed) {
			t.Fatalf("err = %v, want %v", err, pms.ErrOverlapNotConfirmed)
		}
		req.OverlapConfirmed = true
		if _, err := h.Reserve(req, booked); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("初日が今日より前なら断る", func(t *testing.T) {
		h, single, alice, _ := setup(t)
		_, err := h.Reserve(
			pms.ReserveRequest{
				RequestID:  "req-1",
				GuestID:    alice,
				Guests:     1,
				RoomTypeID: single,
				Stay:       stay(18, 20),
			},
			booked,
		)
		if !errors.Is(err, pms.ErrPastStay) {
			t.Fatalf("err = %v, want %v", err, pms.ErrPastStay)
		}
		// 20日の深夜2時は19日の営業日なので、19日からの予約は受けられる
		if _, err := h.Reserve(
			pms.ReserveRequest{
				RequestID:  "req-2",
				GuestID:    alice,
				Guests:     1,
				RoomTypeID: single,
				Stay:       stay(19, 20),
			},
			at(20, 2),
		); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("終了日が開始日より後でなければ断る", func(t *testing.T) {
		h, single, alice, _ := setup(t)
		_, err := h.Reserve(
			pms.ReserveRequest{
				RequestID:  "req-1",
				GuestID:    alice,
				Guests:     1,
				RoomTypeID: single,
				Stay:       stay(20, 20),
			},
			booked,
		)
		if !errors.Is(err, pms.ErrInvalidStay) {
			t.Fatalf("err = %v, want %v", err, pms.ErrInvalidStay)
		}
	})
}

func TestCancel(t *testing.T) {
	reserve := func(t *testing.T, h *pms.Hotel, requestID string, g pms.GuestID, typeID pms.RoomTypeID) pms.Reservation {
		t.Helper()
		res, err := h.Reserve(pms.ReserveRequest{
			RequestID: requestID, GuestID: g, Guests: 1, RoomTypeID: typeID, Stay: stay(20, 22),
		}, booked)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}

	t.Run("取消した夜と部屋は、次の予約が使える", func(t *testing.T) {
		h, single, alice, bob := setup(t)
		first := reserve(t, h, "req-1", alice, single)
		if _, err := h.AssignRoom(first.ID, "101", stay(20, 22)); err != nil {
			t.Fatal(err)
		}
		got, err := h.Cancel(first.ID, booked)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != pms.Cancelled {
			t.Fatalf("状態 = %v, want %v", got.Status, pms.Cancelled)
		}
		// 初日の当日に数えても、清掃済みの部屋が戻っている
		if v := vacancy(t, h, stay(20, 22), at(20, 12)); v[date(20)] != 1 || v[date(21)] != 1 {
			t.Fatalf("取消後の空室 = %v, want 1室ずつ", v)
		}
		second := reserve(t, h, "req-2", bob, single)
		if _, err := h.AssignRoom(second.ID, "101", stay(20, 22)); err != nil {
			t.Fatal(err)
		}
		if _, err := h.CheckIn(second.ID, at(20, 15)); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("取消した予約は、日程の重なりに数えない", func(t *testing.T) {
		h, single, alice, _ := setup(t)
		if _, err := h.Cancel(reserve(t, h, "req-1", alice, single).ID, booked); err != nil {
			t.Fatal(err)
		}
		reserve(t, h, "req-2", alice, single)
	})

	t.Run("取消した予約の依頼番号では、新しい予約を作らない", func(t *testing.T) {
		h, single, alice, _ := setup(t)
		first := reserve(t, h, "req-1", alice, single)
		if _, err := h.Cancel(first.ID, booked); err != nil {
			t.Fatal(err)
		}
		again := reserve(t, h, "req-1", alice, single)
		if again.ID != first.ID || again.Status != pms.Cancelled {
			t.Fatalf("予約 = %+v, want 取消した予約 %v", again, first.ID)
		}
	})

	t.Run("取消した予約は、取消も割り当てもチェックインもできない", func(t *testing.T) {
		h, single, alice, _ := setup(t)
		id := reserve(t, h, "req-1", alice, single).ID
		if _, err := h.Cancel(id, booked); err != nil {
			t.Fatal(err)
		}
		if _, err := h.Cancel(id, booked); !errors.Is(err, pms.ErrInvalidState) {
			t.Errorf("取消: err = %v, want %v", err, pms.ErrInvalidState)
		}
		if _, err := h.AssignRoom(id, "101", stay(20, 22)); !errors.Is(err, pms.ErrInvalidState) {
			t.Errorf("割り当て: err = %v, want %v", err, pms.ErrInvalidState)
		}
		if _, err := h.CheckIn(id, at(20, 15)); !errors.Is(err, pms.ErrInvalidState) {
			t.Errorf("チェックイン: err = %v, want %v", err, pms.ErrInvalidState)
		}
	})

	t.Run("初日の営業日のうちは取消でき、過ぎたら取消できない", func(t *testing.T) {
		for _, tt := range []struct {
			name string
			now  time.Time
			want error
		}{
			{"初日の昼", at(20, 12), nil},
			{"翌日の4時は、まだ初日の営業日", at(21, 4), nil},
			{"翌日の5時は、初日を過ぎている", at(21, 5), pms.ErrTooLate},
		} {
			t.Run(tt.name, func(t *testing.T) {
				h, single, alice, _ := setup(t)
				id := reserve(t, h, "req-1", alice, single).ID
				if _, err := h.Cancel(id, tt.now); !errors.Is(err, tt.want) {
					t.Fatalf("err = %v, want %v", err, tt.want)
				}
				want := pms.Cancelled
				if tt.want != nil {
					want = pms.Confirmed
				}
				if r, _ := h.Reservation(id); r.Status != want {
					t.Fatalf("状態 = %v, want %v", r.Status, want)
				}
			})
		}
	})

	t.Run("滞在中の予約とない予約は取消できない", func(t *testing.T) {
		h, single, alice, _ := setup(t)
		id := reserve(t, h, "req-1", alice, single).ID
		if _, err := h.AssignRoom(id, "101", stay(20, 22)); err != nil {
			t.Fatal(err)
		}
		if _, err := h.CheckIn(id, at(20, 15)); err != nil {
			t.Fatal(err)
		}
		if _, err := h.Cancel(id, at(20, 16)); !errors.Is(err, pms.ErrInvalidState) {
			t.Errorf("滞在中: err = %v, want %v", err, pms.ErrInvalidState)
		}
		if _, err := h.Cancel(9999, booked); !errors.Is(err, pms.ErrNotFound) {
			t.Errorf("ない予約: err = %v, want %v", err, pms.ErrNotFound)
		}
	})
}

func TestAssignRoom(t *testing.T) {
	t.Run("同じ部屋の他の予約と期間が重なれば断る", func(t *testing.T) {
		h, single, alice, bob := setup(t)
		addCleanRoom(t, h, "102", single)
		a, err := h.Reserve(
			pms.ReserveRequest{
				RequestID:  "req-1",
				GuestID:    alice,
				Guests:     1,
				RoomTypeID: single,
				Stay:       stay(20, 22),
			},
			booked,
		)
		if err != nil {
			t.Fatal(err)
		}
		b, err := h.Reserve(
			pms.ReserveRequest{
				RequestID:  "req-2",
				GuestID:    bob,
				Guests:     1,
				RoomTypeID: single,
				Stay:       stay(21, 23),
			},
			booked,
		)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.AssignRoom(a.ID, "101", stay(20, 22)); err != nil {
			t.Fatal(err)
		}
		if _, err := h.AssignRoom(b.ID, "101", stay(21, 23)); !errors.Is(err, pms.ErrRoomTaken) {
			t.Fatalf("err = %v, want %v", err, pms.ErrRoomTaken)
		}
		if _, err := h.AssignRoom(b.ID, "102", stay(21, 23)); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("予約の日程の外は割り当てられない", func(t *testing.T) {
		h, single, alice, _ := setup(t)
		a, err := h.Reserve(
			pms.ReserveRequest{
				RequestID:  "req-1",
				GuestID:    alice,
				Guests:     1,
				RoomTypeID: single,
				Stay:       stay(20, 22),
			},
			booked,
		)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.AssignRoom(a.ID, "101", stay(21, 23)); !errors.Is(err, pms.ErrInvalidStay) {
			t.Fatalf("err = %v, want %v", err, pms.ErrInvalidStay)
		}
	})
}

func TestReassignRoom(t *testing.T) {
	// late は、Alice の12/20〜12/22に、清掃が終わっていない102を割り当てる。101 は清掃済みで空いている。
	late := func(t *testing.T) (h *pms.Hotel, single pms.RoomTypeID, bob pms.GuestID, id pms.ReservationID) {
		t.Helper()
		h, single, alice, bob := setup(t)
		if err := h.AddRoom("102", single); err != nil {
			t.Fatal(err)
		}
		res, err := h.Reserve(pms.ReserveRequest{
			RequestID: "req-1", GuestID: alice, Guests: 1, RoomTypeID: single, Stay: stay(20, 22),
		}, booked)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.AssignRoom(res.ID, "102", stay(20, 22)); err != nil {
			t.Fatal(err)
		}
		return h, single, bob, res.ID
	}

	t.Run("清掃が遅れたら、空いている清掃済みの部屋に替えてチェックインできる", func(t *testing.T) {
		h, _, _, id := late(t)
		if _, err := h.CheckIn(id, at(20, 15)); !errors.Is(err, pms.ErrRoomNotClean) {
			t.Fatalf("err = %v, want %v", err, pms.ErrRoomNotClean)
		}
		// 2回目は、もう入れる部屋なので替えない
		for range 2 {
			a, err := h.ReassignRoom(id, at(20, 15))
			if err != nil {
				t.Fatal(err)
			}
			if a.RoomNumber != "101" || a.Period != stay(20, 22) {
				t.Fatalf("割り当て = %+v, want 101 で 12/20〜12/22", a)
			}
		}
		if _, err := h.CheckIn(id, at(20, 15)); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("期間の途中で他の予約が使う部屋には替えず、清掃が終われば元の部屋に入れる", func(t *testing.T) {
		h, single, bob, id := late(t)
		other, err := h.Reserve(pms.ReserveRequest{
			RequestID: "req-2", GuestID: bob, Guests: 1, RoomTypeID: single, Stay: stay(21, 22),
		}, booked)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.AssignRoom(other.ID, "101", stay(21, 22)); err != nil {
			t.Fatal(err)
		}
		if _, err := h.ReassignRoom(id, at(20, 15)); !errors.Is(err, pms.ErrNoReadyRoom) {
			t.Fatalf("err = %v, want %v", err, pms.ErrNoReadyRoom)
		}
		if err := h.StartCleaning("102"); err != nil {
			t.Fatal(err)
		}
		if err := h.FinishCleaning("102"); err != nil {
			t.Fatal(err)
		}
		if _, err := h.CheckIn(id, at(20, 16)); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("違う部屋タイプの部屋しか空いていなければ断る", func(t *testing.T) {
		h, _, alice, _ := setup(t)
		twin, err := h.AddRoomType("ツイン", 12000, 2)
		if err != nil {
			t.Fatal(err)
		}
		if err := h.AddRoom("201", twin); err != nil {
			t.Fatal(err)
		}
		res, err := h.Reserve(pms.ReserveRequest{
			RequestID: "req-1", GuestID: alice, Guests: 1, RoomTypeID: twin, Stay: stay(20, 21),
		}, booked)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.ReassignRoom(res.ID, at(20, 15)); !errors.Is(err, pms.ErrNotAssigned) {
			t.Fatalf("割り当て前: err = %v, want %v", err, pms.ErrNotAssigned)
		}
		if _, err := h.AssignRoom(res.ID, "201", stay(20, 21)); err != nil {
			t.Fatal(err)
		}
		if _, err := h.ReassignRoom(res.ID, at(20, 15)); !errors.Is(err, pms.ErrNoReadyRoom) {
			t.Fatalf("err = %v, want %v", err, pms.ErrNoReadyRoom)
		}
	})

	t.Run("チェックインできる日程の確定の予約だけが対象", func(t *testing.T) {
		h, _, _, id := late(t)
		if _, err := h.ReassignRoom(9999, at(20, 15)); !errors.Is(err, pms.ErrNotFound) {
			t.Errorf("ない予約: err = %v, want %v", err, pms.ErrNotFound)
		}
		if _, err := h.ReassignRoom(id, at(20, 4)); !errors.Is(err, pms.ErrTooEarly) {
			t.Errorf("初日の5時より前: err = %v, want %v", err, pms.ErrTooEarly)
		}
		if _, err := h.ReassignRoom(id, at(22, 5)); !errors.Is(err, pms.ErrStayEnded) {
			t.Errorf("終了日の5時: err = %v, want %v", err, pms.ErrStayEnded)
		}
		if _, err := h.ReassignRoom(id, at(20, 15)); err != nil {
			t.Fatal(err)
		}
		if _, err := h.CheckIn(id, at(20, 15)); err != nil {
			t.Fatal(err)
		}
		if _, err := h.ReassignRoom(id, at(20, 16)); !errors.Is(err, pms.ErrInvalidState) {
			t.Errorf("滞在中: err = %v, want %v", err, pms.ErrInvalidState)
		}
	})
}

func TestCheckIn(t *testing.T) {
	t.Run("初日の営業日より前なら断る", func(t *testing.T) {
		h, single, alice, _ := setup(t)
		a, err := h.Reserve(
			pms.ReserveRequest{
				RequestID:  "req-1",
				GuestID:    alice,
				Guests:     1,
				RoomTypeID: single,
				Stay:       stay(20, 22),
			},
			booked,
		)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.AssignRoom(a.ID, "101", stay(20, 22)); err != nil {
			t.Fatal(err)
		}
		// 20日の朝4時はまだ19日の営業日
		for _, now := range []time.Time{at(14, 15), at(20, 4)} {
			if _, err := h.CheckIn(a.ID, now); !errors.Is(err, pms.ErrTooEarly) {
				t.Fatalf("%v のチェックイン: err = %v, want %v", now, err, pms.ErrTooEarly)
			}
		}
		if _, err := h.CheckIn(a.ID, at(20, 5)); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("日程が終わっていれば断る", func(t *testing.T) {
		h, single, alice, _ := setup(t)
		a, err := h.Reserve(
			pms.ReserveRequest{
				RequestID:  "req-1",
				GuestID:    alice,
				Guests:     1,
				RoomTypeID: single,
				Stay:       stay(20, 22),
			},
			booked,
		)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.AssignRoom(a.ID, "101", stay(20, 22)); err != nil {
			t.Fatal(err)
		}
		for _, now := range []time.Time{at(22, 5), at(25, 15)} {
			if _, err := h.CheckIn(a.ID, now); !errors.Is(err, pms.ErrStayEnded) {
				t.Fatalf("%v のチェックイン: err = %v, want %v", now, err, pms.ErrStayEnded)
			}
		}
		// 22日の朝4時はまだ21日の営業日
		if _, err := h.CheckIn(a.ID, at(22, 4)); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("初日の部屋が割り当てられていなければ断る", func(t *testing.T) {
		h, single, alice, _ := setup(t)
		a, err := h.Reserve(
			pms.ReserveRequest{
				RequestID:  "req-1",
				GuestID:    alice,
				Guests:     1,
				RoomTypeID: single,
				Stay:       stay(20, 22),
			},
			booked,
		)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.CheckIn(a.ID, at(20, 15)); !errors.Is(err, pms.ErrNotAssigned) {
			t.Fatalf("err = %v, want %v", err, pms.ErrNotAssigned)
		}
	})

	t.Run("初日の部屋が清掃済みでなければ断る", func(t *testing.T) {
		h, single, alice, _ := setup(t)
		if err := h.AddRoom("102", single); err != nil { // 要清掃のまま
			t.Fatal(err)
		}
		a, err := h.Reserve(
			pms.ReserveRequest{
				RequestID:  "req-1",
				GuestID:    alice,
				Guests:     1,
				RoomTypeID: single,
				Stay:       stay(20, 21),
			},
			booked,
		)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.AssignRoom(a.ID, "102", stay(20, 21)); err != nil {
			t.Fatal(err)
		}
		if _, err := h.CheckIn(a.ID, at(20, 15)); !errors.Is(err, pms.ErrRoomNotClean) {
			t.Fatalf("err = %v, want %v", err, pms.ErrRoomNotClean)
		}
	})

	t.Run("初日の部屋が使用中なら断る", func(t *testing.T) {
		h, single, alice, bob := setup(t)
		// 前の宿泊者が退室しないまま、次の宿泊者が来た場合
		a, err := h.Reserve(
			pms.ReserveRequest{
				RequestID:  "req-1",
				GuestID:    alice,
				Guests:     1,
				RoomTypeID: single,
				Stay:       stay(20, 21),
			},
			booked,
		)
		if err != nil {
			t.Fatal(err)
		}
		b, err := h.Reserve(
			pms.ReserveRequest{
				RequestID:  "req-2",
				GuestID:    bob,
				Guests:     1,
				RoomTypeID: single,
				Stay:       stay(21, 22),
			},
			booked,
		)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.AssignRoom(a.ID, "101", stay(20, 21)); err != nil {
			t.Fatal(err)
		}
		if _, err := h.AssignRoom(b.ID, "101", stay(21, 22)); err != nil {
			t.Fatal(err)
		}
		if _, err := h.CheckIn(a.ID, at(20, 15)); err != nil {
			t.Fatal(err)
		}
		if _, err := h.CheckIn(b.ID, at(21, 15)); !errors.Is(err, pms.ErrRoomInUse) {
			t.Fatalf("err = %v, want %v", err, pms.ErrRoomInUse)
		}
	})
}

func TestAddCharge(t *testing.T) {
	h, single, alice, _ := setup(t)
	a, err := h.Reserve(
		pms.ReserveRequest{
			RequestID:  "req-1",
			GuestID:    alice,
			Guests:     1,
			RoomTypeID: single,
			Stay:       stay(20, 22),
		},
		booked,
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.AssignRoom(a.ID, "101", stay(20, 22)); err != nil {
		t.Fatal(err)
	}
	if _, err := h.AddCharge(a.ID, "差額", 2000, at(20, 14)); !errors.Is(err, pms.ErrInvalidState) {
		t.Fatalf("チェックイン前: err = %v, want %v", err, pms.ErrInvalidState)
	}
	if _, err := h.CheckIn(a.ID, at(20, 15)); err != nil {
		t.Fatal(err)
	}
	for _, c := range h.Charges(a.ID) {
		if _, err := h.RecordPayment(c.ID, "現金", at(20, 16)); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := h.AddCharge(9999, "差額", 2000, at(20, 17)); !errors.Is(err, pms.ErrNotFound) {
		t.Errorf("ない予約: err = %v, want %v", err, pms.ErrNotFound)
	}
	if _, err := h.AddCharge(a.ID, "", 2000, at(20, 17)); !errors.Is(err, pms.ErrInvalidInput) {
		t.Errorf("項目なし: err = %v, want %v", err, pms.ErrInvalidInput)
	}
	for _, amount := range []int{0, -2000} {
		if _, err := h.AddCharge(a.ID, "差額", amount, at(20, 17)); !errors.Is(err, pms.ErrInvalidInput) {
			t.Errorf("%d 円: err = %v, want %v", amount, err, pms.ErrInvalidInput)
		}
	}

	// 21日の深夜2時はまだ20日の営業日
	c, err := h.AddCharge(a.ID, "差額", 2000, at(21, 2))
	if err != nil {
		t.Fatal(err)
	}
	if c.Item != "差額" || c.Amount != 2000 || c.Date != date(20) || c.Paid {
		t.Fatalf("明細行 = %+v, want 20日の未払いの差額 2000 円", c)
	}

	// 追加した明細行も、払うまでチェックアウトできない
	if _, err := h.CheckOut(a.ID, at(22, 10)); !errors.Is(err, pms.ErrUnpaid) {
		t.Fatalf("未払いのままのチェックアウト: err = %v, want %v", err, pms.ErrUnpaid)
	}
	if _, err := h.RecordPayment(c.ID, "現金", at(22, 10)); err != nil {
		t.Fatal(err)
	}
	if _, err := h.CheckOut(a.ID, at(22, 10)); err != nil {
		t.Fatal(err)
	}
	if _, err := h.AddCharge(a.ID, "差額", 2000, at(22, 11)); !errors.Is(err, pms.ErrInvalidState) {
		t.Fatalf("退室後: err = %v, want %v", err, pms.ErrInvalidState)
	}
}

func TestRecordPayment(t *testing.T) {
	h, single, alice, _ := setup(t)
	a, err := h.Reserve(
		pms.ReserveRequest{
			RequestID:  "req-1",
			GuestID:    alice,
			Guests:     1,
			RoomTypeID: single,
			Stay:       stay(20, 21),
		},
		booked,
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.AssignRoom(a.ID, "101", stay(20, 21)); err != nil {
		t.Fatal(err)
	}
	if _, err := h.CheckIn(a.ID, at(20, 15)); err != nil {
		t.Fatal(err)
	}
	c := h.Charges(a.ID)[0]
	if _, err := h.RecordPayment(c.ID, "現金", at(20, 16)); err != nil {
		t.Fatal(err)
	}
	if _, err := h.RecordPayment(c.ID, "現金", at(20, 17)); !errors.Is(err, pms.ErrAlreadyPaid) {
		t.Fatalf("二重の支払い: err = %v, want %v", err, pms.ErrAlreadyPaid)
	}
}

func TestCleaning(t *testing.T) {
	h := pms.NewHotel()
	single, err := h.AddRoomType("シングル", 8000, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.AddRoom("101", single); err != nil {
		t.Fatal(err)
	}
	if room, _ := h.Room("101"); room.Cleaning != pms.Dirty {
		t.Fatalf("追加した部屋の清掃状態 = %v, want %v", room.Cleaning, pms.Dirty)
	}
	if err := h.FinishCleaning("101"); !errors.Is(err, pms.ErrInvalidState) {
		t.Fatalf("清掃中でない部屋の清掃完了: err = %v, want %v", err, pms.ErrInvalidState)
	}
	if err := h.StartCleaning("101"); err != nil {
		t.Fatal(err)
	}
	if err := h.StartCleaning("101"); !errors.Is(err, pms.ErrInvalidState) {
		t.Fatalf("清掃中の部屋の清掃開始: err = %v, want %v", err, pms.ErrInvalidState)
	}
}
