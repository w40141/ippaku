package pms_test

import (
	"errors"
	"testing"
	"time"

	"github.com/w40141/ippaku/internal/pms"
)

var jst = time.FixedZone("JST", 9*60*60)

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
func setup(t *testing.T) (*pms.Hotel, pms.RoomTypeID, pms.GuestID, pms.GuestID) {
	t.Helper()
	h := pms.NewHotel()
	single, err := h.AddRoomType("シングル", 8000, 1)
	if err != nil {
		t.Fatal(err)
	}
	addCleanRoom(t, h, "101", single)
	alice, err := h.AddGuest("Alice", "alice@example.com")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := h.AddGuest("Bob", "bob@example.com")
	if err != nil {
		t.Fatal(err)
	}
	return h, single, alice, bob
}

func vacancy(t *testing.T, h *pms.Hotel, s pms.Stay) map[pms.Date]int {
	t.Helper()
	got := map[pms.Date]int{}
	for _, v := range h.Availability(s) {
		got[v.Date] = v.Rooms
	}
	return got
}

// 予約→部屋の割り当て→チェックイン→支払いの記録→チェックアウト→清掃→再び予約、を一周する。
func TestOneNightCycle(t *testing.T) {
	h, single, alice, bob := setup(t)

	// 予約：12/20〜12/22 は2泊
	if got := vacancy(t, h, stay(20, 22)); got[date(20)] != 1 || got[date(21)] != 1 {
		t.Fatalf("空室 = %v, want 1室ずつ", got)
	}
	res, err := h.Reserve(pms.ReserveRequest{
		RequestID: "req-1", GuestID: alice, Guests: 1, RoomTypeID: single, Stay: stay(20, 22),
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != pms.Confirmed {
		t.Fatalf("状態 = %v, want %v", res.Status, pms.Confirmed)
	}
	if len(res.Rates) != 2 || res.Rates[0].Amount != 8000 || res.Rates[1].Amount != 8000 {
		t.Fatalf("1泊ごとの料金 = %v", res.Rates)
	}
	if got := vacancy(t, h, stay(20, 23)); got[date(20)] != 0 || got[date(21)] != 0 || got[date(22)] != 1 {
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

	// 再び予約：22日の夜は次の宿泊者に売れる
	next, err := h.Reserve(pms.ReserveRequest{
		RequestID: "req-2", GuestID: bob, Guests: 1, RoomTypeID: single, Stay: stay(22, 23),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.AssignRoom(next.ID, "101", stay(22, 23)); err != nil {
		t.Fatal(err)
	}

	// 清掃が終わるまでは、次の宿泊者はチェックインできない
	if _, err := h.CheckIn(next.ID, at(22, 15)); !errors.Is(err, pms.ErrRoomNotClean) {
		t.Fatalf("清掃前のチェックイン: err = %v, want %v", err, pms.ErrRoomNotClean)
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

	// 次の宿泊者がチェックインできる
	next, err = h.CheckIn(next.ID, at(22, 15))
	if err != nil {
		t.Fatal(err)
	}
	if next.Status != pms.Staying {
		t.Fatalf("状態 = %v, want %v", next.Status, pms.Staying)
	}
}

func TestReserve(t *testing.T) {
	t.Run("同じ依頼番号なら最初の結果を返す", func(t *testing.T) {
		h, single, alice, _ := setup(t)
		req := pms.ReserveRequest{RequestID: "req-1", GuestID: alice, Guests: 1, RoomTypeID: single, Stay: stay(20, 22)}
		first, err := h.Reserve(req)
		if err != nil {
			t.Fatal(err)
		}
		again, err := h.Reserve(req)
		if err != nil {
			t.Fatal(err)
		}
		if again.ID != first.ID {
			t.Fatalf("2回目の予約 = %v, want %v", again.ID, first.ID)
		}
	})

	t.Run("空きがなければ断る", func(t *testing.T) {
		h, single, alice, bob := setup(t)
		if _, err := h.Reserve(pms.ReserveRequest{RequestID: "req-1", GuestID: alice, Guests: 1, RoomTypeID: single, Stay: stay(20, 22)}); err != nil {
			t.Fatal(err)
		}
		_, err := h.Reserve(pms.ReserveRequest{RequestID: "req-2", GuestID: bob, Guests: 1, RoomTypeID: single, Stay: stay(21, 23)})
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
		if _, err := h.Reserve(pms.ReserveRequest{RequestID: "req-1", GuestID: alice, Guests: 1, RoomTypeID: single, Stay: stay(20, 22)}); err != nil {
			t.Fatal(err)
		}
		req := pms.ReserveRequest{RequestID: "req-2", GuestID: alice, Guests: 2, RoomTypeID: twin, Stay: stay(21, 22)}
		if _, err := h.Reserve(req); !errors.Is(err, pms.ErrOverlapNotConfirmed) {
			t.Fatalf("err = %v, want %v", err, pms.ErrOverlapNotConfirmed)
		}
		req.OverlapConfirmed = true
		if _, err := h.Reserve(req); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("終了日が開始日より後でなければ断る", func(t *testing.T) {
		h, single, alice, _ := setup(t)
		_, err := h.Reserve(pms.ReserveRequest{RequestID: "req-1", GuestID: alice, Guests: 1, RoomTypeID: single, Stay: stay(20, 20)})
		if !errors.Is(err, pms.ErrInvalidStay) {
			t.Fatalf("err = %v, want %v", err, pms.ErrInvalidStay)
		}
	})
}

func TestAssignRoom(t *testing.T) {
	t.Run("同じ部屋の他の予約と期間が重なれば断る", func(t *testing.T) {
		h, single, alice, bob := setup(t)
		addCleanRoom(t, h, "102", single)
		a, err := h.Reserve(pms.ReserveRequest{RequestID: "req-1", GuestID: alice, Guests: 1, RoomTypeID: single, Stay: stay(20, 22)})
		if err != nil {
			t.Fatal(err)
		}
		b, err := h.Reserve(pms.ReserveRequest{RequestID: "req-2", GuestID: bob, Guests: 1, RoomTypeID: single, Stay: stay(21, 23)})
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
		a, err := h.Reserve(pms.ReserveRequest{RequestID: "req-1", GuestID: alice, Guests: 1, RoomTypeID: single, Stay: stay(20, 22)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.AssignRoom(a.ID, "101", stay(21, 23)); !errors.Is(err, pms.ErrInvalidStay) {
			t.Fatalf("err = %v, want %v", err, pms.ErrInvalidStay)
		}
	})
}

func TestCheckIn(t *testing.T) {
	t.Run("初日の部屋が割り当てられていなければ断る", func(t *testing.T) {
		h, single, alice, _ := setup(t)
		a, err := h.Reserve(pms.ReserveRequest{RequestID: "req-1", GuestID: alice, Guests: 1, RoomTypeID: single, Stay: stay(20, 22)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.CheckIn(a.ID, at(20, 15)); !errors.Is(err, pms.ErrNotAssigned) {
			t.Fatalf("err = %v, want %v", err, pms.ErrNotAssigned)
		}
	})

	t.Run("初日の部屋が使用中なら断る", func(t *testing.T) {
		h, single, alice, bob := setup(t)
		// 前の宿泊者が退室しないまま、次の宿泊者が来た場合
		a, err := h.Reserve(pms.ReserveRequest{RequestID: "req-1", GuestID: alice, Guests: 1, RoomTypeID: single, Stay: stay(20, 21)})
		if err != nil {
			t.Fatal(err)
		}
		b, err := h.Reserve(pms.ReserveRequest{RequestID: "req-2", GuestID: bob, Guests: 1, RoomTypeID: single, Stay: stay(21, 22)})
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

func TestRecordPayment(t *testing.T) {
	h, single, alice, _ := setup(t)
	a, err := h.Reserve(pms.ReserveRequest{RequestID: "req-1", GuestID: alice, Guests: 1, RoomTypeID: single, Stay: stay(20, 21)})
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
