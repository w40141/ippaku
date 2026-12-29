package pms_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/w40141/ippaku/internal/pms"
)

// reload は全データをJSONで書き出し、読み直したホテルを返す。
func reload(t *testing.T, h *pms.Hotel) *pms.Hotel {
	t.Helper()
	b, err := json.Marshal(h.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	var s pms.Snapshot
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	return pms.Restore(s)
}

func TestSnapshot(t *testing.T) {
	h, single, alice, bob := setup(t)
	req := pms.ReserveRequest{
		RequestID: "req-1", GuestID: alice, Guests: 1, RoomTypeID: single, Stay: stay(20, 22),
	}
	res, err := h.Reserve(req, booked)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.AssignRoom(res.ID, "101", res.Stay); err != nil {
		t.Fatal(err)
	}
	if _, err := h.CheckIn(res.ID, at(20, 15)); err != nil {
		t.Fatal(err)
	}
	payAll(t, h, res.ID, at(21, 9))
	if _, err := h.CheckOut(res.ID, at(21, 10)); err != nil {
		t.Fatal(err)
	}

	got := reload(t, h)
	// 時刻は地域の表し方が変わりうるので、JSONにそろえて比べる
	want, _ := json.Marshal(h.Snapshot())
	if b, _ := json.Marshal(got.Snapshot()); !bytes.Equal(b, want) {
		t.Fatalf("読み直したデータ = %s, want %s", b, want)
	}
	// 早く退室した営業日以降の夜が、読み直しても在庫に戻っている
	if err := got.StartCleaning("101"); err != nil {
		t.Fatal(err)
	}
	if err := got.FinishCleaning("101"); err != nil {
		t.Fatal(err)
	}
	if v := vacancy(t, got, stay(20, 22), at(21, 12)); v[date(20)] != 0 || v[date(21)] != 1 {
		t.Fatalf("空室 = %v, want 20日が0、21日が1", v)
	}
	// 同じ依頼番号なら、読み直しても最初の予約を返す
	again, err := got.Reserve(req, at(21, 12))
	if err != nil || again.ID != res.ID {
		t.Fatalf("同じ依頼番号の予約 = %v, %v, want 予約 %d", again, err, res.ID)
	}
	// 新しいIDは、使ったIDと重ならない
	next, err := got.Reserve(pms.ReserveRequest{
		RequestID: "req-2", GuestID: bob, Guests: 1, RoomTypeID: single, Stay: stay(21, 22),
	}, at(21, 12))
	if err != nil || int(next.ID) != h.Snapshot().LastID+1 {
		t.Fatalf("次の予約 = %v, %v, want 予約 %d", next, err, h.Snapshot().LastID+1)
	}
}

// 写しを書き換えても、ホテルのデータは変わらない。
func TestSnapshotIsCopy(t *testing.T) {
	h, single, alice, _ := setup(t)
	if _, err := h.Reserve(pms.ReserveRequest{
		RequestID: "req-1", GuestID: alice, Guests: 1, RoomTypeID: single, Stay: stay(20, 21),
	}, booked); err != nil {
		t.Fatal(err)
	}
	want := h.Snapshot()
	s := h.Snapshot()
	s.Rooms[0].Cleaning = pms.Dirty
	s.Reservations[0].Rates[0].Amount = 1
	if got := h.Snapshot(); !reflect.DeepEqual(got, want) {
		t.Fatalf("データ = %+v, want %+v", got, want)
	}
	if err := h.StartCleaning("101"); !errors.Is(err, pms.ErrInvalidState) {
		t.Fatalf("err = %v, want %v", err, pms.ErrInvalidState)
	}
}
