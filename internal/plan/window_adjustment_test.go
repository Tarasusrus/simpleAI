package plan

import (
	"context"
	"errors"
	"testing"
)

type fakeWindowAdjustmentStore struct {
	windows map[Date]string
	byID    map[string]int64
	scope   Scope
}

func (f *fakeWindowAdjustmentStore) PutWindowAdjustment(_ context.Context, scope Scope, start Date, rubMinor int64) (string, error) {
	f.scope = scope
	id, ok := f.windows[start]
	if !ok {
		return "", ErrNotFound
	}
	f.byID[id] = rubMinor
	return id, nil
}

func TestFixedAdjustmentReplacesExactKopecksForOneWindow(t *testing.T) {
	ctx := context.Background()
	start := d(2027, 1, 1)
	store := &fakeWindowAdjustmentStore{windows: map[Date]string{start: "stored"}, byID: map[string]int64{}}
	s := svc(&fakeReader{}, d(2027, 1, 5)).WithWindowAdjustmentStore(store)
	for _, cents := range []int64{10025, -149, 0, 602} {
		id, err := s.PutWindowAdjustment(ctx, start, cents)
		if err != nil || id != "stored" || store.byID[id] != cents || len(store.byID) != 1 {
			t.Fatalf("PUT %d: id=%s err=%v store=%v", cents, id, err, store.byID)
		}
	}
	if len(store.scope.ChatIDs) != 1 || store.scope.ChatIDs[0] != 42 {
		t.Fatalf("scope: %+v", store.scope)
	}
	if _, err := s.PutWindowAdjustment(ctx, start.AddDays(1), 200); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing window: %v", err)
	}
	if _, err := s.PutWindowAdjustment(ctx, start, -maxAmountMinor-1); !errors.Is(err, ErrAmountTooLarge) {
		t.Fatalf("out-of-range: %v", err)
	}
	// Moving dates does not change the record's identity.
	delete(store.windows, start)
	store.windows[start.AddDays(2)] = "stored"
	if store.byID["stored"] != 602 {
		t.Fatal("moving window lost the adjustment")
	}
}

func TestFixedAdjustmentDoesNotCoverFactsAndCarriesOnce(t *testing.T) {
	jan := func(day int) Date { return d(2027, 1, day) }
	checks := []StoredWindow{
		{ID: "a", Start: jan(1), End: jan(14), FixedEnd: true, FixedBalanceRUBMinor: 12025},
		{ID: "b", Start: jan(15), End: jan(28), FixedEnd: true},
		{ID: "c", Start: jan(29), End: d(2027, 2, 11), FixedEnd: true, FixedBalanceRUBMinor: -5001},
	}
	windows := BuildWindows([]Event{salary("a", jan(1)), salary("b", jan(15)), salary("c", jan(29))}, checks...)
	in := ComputeInput{Windows: windows, Cur: CurRUB, Today: jan(5), Carry: true,
		Rate: &Rate{RubPerThbMicro: 2_500_000}, ReservePct: 10,
		Events: []Event{spend("same-day", jan(5), 30), spend("next", jan(6), 40)},
	}
	current, err := Compute(in)
	if err != nil || current.Income.Received != 1000 || current.Spent != 70 || current.Reserve != 100 ||
		current.FixedBalanceRUBMinor != 12025 || current.FixedBalanceAdjustment != 120 || current.CanSpend != 950 {
		t.Fatalf("current: %+v %v", current, err)
	}
	// A new fact changes free money by its full amount even though a fixed
	// adjustment already exists in the window.
	in.Events = append(in.Events, spend("new", jan(8), 20))
	in.Today = jan(8)
	newFact, err := Compute(in)
	if err != nil || newFact.CanSpend != 930 || newFact.Spent != 90 || newFact.FixedBalanceAdjustment != 120 {
		t.Fatalf("new fact: %+v %v", newFact, err)
	}
	in.Today = jan(15)
	next, err := Compute(in)
	if err != nil || next.Carry != 930 || next.FixedBalanceAdjustment != 0 || next.CanSpend != 1830 {
		t.Fatalf("next window: %+v %v", next, err)
	}
	in.Today = jan(29)
	third, err := Compute(in)
	if err != nil || third.Carry != 1830 || third.FixedBalanceAdjustment != -50 || third.CanSpend != 2680 {
		t.Fatalf("third window: %+v %v", third, err)
	}
	in.Today, in.Cur = jan(8), CurTHB
	bat, err := Compute(in)
	if err != nil || bat.FixedBalanceAdjustment != 48 || bat.FixedBalanceRUBMinor != 12025 || bat.CanSpend != 372 {
		t.Fatalf("converted: %+v %v", bat, err)
	}
}

func TestFixedAdjustmentUsesOrdinaryDeficitCarryPolicy(t *testing.T) {
	jan := func(day int) Date { return d(2027, 1, day) }
	in := ComputeInput{
		Windows: BuildWindows([]Event{salary("a", jan(1)), salary("b", jan(15))},
			StoredWindow{ID: "a", Start: jan(1), End: jan(14), FixedBalanceRUBMinor: -110020}),
		Today: jan(16), Cur: CurRUB, Carry: true,
	}
	withoutDebt, err := Compute(in)
	if err != nil || withoutDebt.Carry != 0 || withoutDebt.CanSpend != 1000 {
		t.Fatalf("normal carry policy: %+v %v", withoutDebt, err)
	}
	in.CarryDebt = true
	withDebt, err := Compute(in)
	if err != nil || withDebt.Carry != -100 || withDebt.CanSpend != 900 {
		t.Fatalf("negative carry enabled: %+v %v", withDebt, err)
	}
}
