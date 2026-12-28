package budgetskill

import (
	"testing"

	"github.com/google/uuid"

	"simpleAI/internal/budget"
	"simpleAI/internal/plan"
)

func TestForecastLinkedDebtUsesScheduleOnce(t *testing.T) {
	id := uuid.New()
	monthly := 1200.0
	legacy := 500.0
	debts := []budget.Debt{
		{Status: "active", Direction: "owe", RepaymentRuleID: &id, MonthlyPayment: &monthly},
		{Status: "active", Direction: "owe", MonthlyPayment: &legacy},
	}
	linked, amount, count := forecastDebtObligations(debts)
	if fallback, ok := linked[id.String()]; !ok || fallback != 1200 || amount != 500 || count != 1 {
		t.Fatalf("standalone monthly amount = %.2f, count = %d, links = %v", amount, count, linked)
	}

	dec27 := plan.Date{Year: 2026, Month: 12, Day: 27}
	from := plan.Date{Year: 2027, Month: 1, Day: 1}
	to := plan.Date{Year: 2027, Month: 1, Day: 31}
	rule := plan.RuleRecord{RuleWithExceptions: plan.RuleWithExceptions{
		ID: id.String(), Kind: plan.KindPayment,
		Rule: plan.Rule{Anchor: dec27, N: 1, Unit: plan.UnitMonth, Amount: plan.Money{Minor: 120000, Cur: plan.CurRUB}},
	}}
	jan27 := from.AddDays(26)
	payments := forecastLinkedPayments([]plan.RuleRecord{rule}, linked, from, to)
	if len(payments) != 1 || payments[0].Amount.Minor != 120000 || *payments[0].Date != jan27 {
		t.Fatalf("expected only scheduled January payment, got %+v", payments)
	}

	for _, tc := range []struct {
		name   string
		update func(*plan.RuleRecord)
	}{
		{"paused", func(r *plan.RuleRecord) { r.Paused = true }},
		{"expired", func(r *plan.RuleRecord) { r.Rule.Until = &dec27 }},
		{"skipped", func(r *plan.RuleRecord) { r.Exceptions = []plan.Date{jan27} }},
		{"income", func(r *plan.RuleRecord) { r.Kind = plan.KindIncome }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := rule
			tc.update(&r)
			if got := forecastLinkedPayments([]plan.RuleRecord{r}, linked, from, to); len(got) != 0 {
				t.Fatalf("expected no scheduled payment, got %+v", got)
			}
		})
	}
	// A removed link (including when the rule is deleted) restores legacy handling.
	debts[0].RepaymentRuleID = nil
	if links, fallback, n := forecastDebtObligations(debts); len(links) != 0 || fallback != 1700 || n != 2 {
		t.Fatalf("legacy fallback = %.2f, count = %d, links = %v", fallback, n, links)
	}
}

// Связанный долг не должен выпадать из прогноза, когда график не прочитался
// (нет чата, сбой правил, график другого чата семьи), и не должен считаться дважды.
func TestLinkedDebtFallback(t *testing.T) {
	linked := map[string]float64{"a": 1000, "b": 2000, "c": 3000, "d": 0}
	scheduled := map[string]bool{"a": true}
	covered := map[string]bool{"b": true}
	amount, count := linkedDebtFallback(linked, scheduled, covered)
	if amount != 3000 || count != 1 {
		t.Fatalf("fallback = %.0f/%d, want only unresolved c: 3000/1", amount, count)
	}
	if amount, count := linkedDebtFallback(linked, nil, nil); amount != 6000 || count != 3 {
		t.Fatalf("no chat scope: fallback = %.0f/%d, want 6000/3", amount, count)
	}
}
