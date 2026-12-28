package analytics

import (
	"context"
	"simpleAI/internal/plan"
	"simpleAI/internal/txedit"
	"testing"
)

type pages map[string]txedit.Page

func (p pages) List(_ context.Context, q txedit.ListQuery) (txedit.Page, error) {
	return p[q.Cursor], nil
}
func TestJournal(t *testing.T) {
	today := plan.Date{Year: 2026, Month: 1, Day: 2}
	tx := func(id string, cur plan.Currency, n int64, kind string) txedit.Tx {
		return txedit.Tx{ID: id, Date: today, Kind: kind, Amount: plan.Money{Cur: cur, Minor: n}}
	}
	reader := pages{"": {Rows: []txedit.Tx{tx("a", "RUB", 152, "expense"), tx("b", "THB", 99, "expense")}, Next: "next"}, "next": {Rows: []txedit.Tx{tx("c", "RUB", 300, "income")}}}
	for _, detail := range []bool{false, true} {
		r, e := Build(context.Background(), reader, today, detail)
		if e != nil || len(r.Months) != 12 || r.Months[0].Period != "2025-02" || (len(r.Entries) == 3) != detail {
			t.Fatal(e, r)
		}
		m := r.Months[11]
		if m.Count != 3 || m.Income["RUB"] != 300 || m.Expenses["RUB"] != 152 || m.Categories["THB"]["Без категории"] != 99 {
			t.Fatal(m)
		}
	}
	reader["next"] = reader[""]
	if _, e := Build(context.Background(), reader, today, true); e == nil {
		t.Fatal("duplicate page accepted")
	}
}

func TestComparableDays(t *testing.T) {
	today := plan.Date{Year: 2026, Month: 3, Day: 31}
	rows := make([]txedit.Tx, 0, 5)
	for i, n := range []int64{900, 100, 400, 200, 9999} {
		d := today.AddMonths(-i % 4)
		d.Day = 14
		if i == 4 {
			d.Day = 29
		}
		rows = append(rows, txedit.Tx{ID: string(rune('a' + i)), Kind: "expense", Date: d, Category: "Еда", Amount: plan.Money{Cur: "THB", Minor: n}})
	}
	r, err := Build(context.Background(), pages{"": {Rows: rows}}, today, false)
	c := r.Pace["THB"]
	if err != nil || c.History != 3 || c.Through != 28 || c.Current != 900 || c.Median != 200 || c.Changes[0].Median != 200 || r.Months[11].Expenses["THB"] != 10899 {
		t.Fatal(err, c)
	}
}
