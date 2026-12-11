package budgetskill

import (
	"strings"
	"testing"
	"time"

	"simpleAI/internal/budget"
)

func TestFindDebtByName(t *testing.T) {
	debts := []budget.Debt{
		{Name: "Тинькофф кредитка"},
		{Name: "Сбербанк ипотека"},
	}

	t.Run("case-insensitive substring match", func(t *testing.T) {
		d, err := findDebtByName(debts, "тиньк")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if d.Name != "Тинькофф кредитка" {
			t.Errorf("got %q, want Тинькофф кредитка", d.Name)
		}
	})

	t.Run("not found", func(t *testing.T) {
		_, err := findDebtByName(debts, "альфа")
		if err == nil || err.Error() != "not_found" {
			t.Errorf("err = %v, want not_found", err)
		}
	})

	t.Run("ambiguous", func(t *testing.T) {
		both := []budget.Debt{{Name: "Тинькофф кредитка"}, {Name: "Тинькофф рассрочка"}}
		_, err := findDebtByName(both, "тинькофф")
		if err == nil || !strings.HasPrefix(err.Error(), "ambiguous") {
			t.Errorf("err = %v, want ambiguous prefix", err)
		}
	})
}

func TestWholeMonthsBetween(t *testing.T) {
	cases := []struct {
		name     string
		from, to time.Time
		want     int
	}{
		{"exact month", time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC), time.Date(2026, 3, 15, 0, 0, 0, 0, time.UTC), 2},
		{"day not reached yet: rounds down", time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC), time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC), 1},
		{"to before from clamps to 0", time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), 0},
		{"same instant", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := wholeMonthsBetween(tc.from, tc.to); got != tc.want {
				t.Errorf("wholeMonthsBetween() = %d, want %d", got, tc.want)
			}
		})
	}
}

// AC-F1: совпадает с ожиданием по плану → "идёт по плану".
func TestFormatDebtProgress_OnTrack(t *testing.T) {
	fixedAt := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	startBalance := 100000.0
	monthly := 10000.0
	// Через 2 месяца без процентов ожидаемый остаток 80000 — задаём текущий таким же.
	d := budget.Debt{
		Name: "Тест", TotalAmount: 80000, PaidAmount: 0,
		PlannedMonthly: &monthly, PlanFixedAt: &fixedAt, PlanStartBalance: &startBalance,
	}
	now := func() time.Time { return time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC) }
	got := formatDebtProgress(d, now)
	if !strings.Contains(got, "идёт по плану") {
		t.Errorf("formatDebtProgress() = %q, want substring 'идёт по плану'", got)
	}
}

// AC-F2: остаток меньше ожидаемого → "опережает план".
func TestFormatDebtProgress_AheadOfPlan(t *testing.T) {
	fixedAt := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	startBalance := 100000.0
	monthly := 10000.0
	// Ожидаемый остаток через 2 месяца — 80000; фактический — 50000 (заплатили больше).
	d := budget.Debt{
		Name: "Тест", TotalAmount: 50000, PaidAmount: 0,
		PlannedMonthly: &monthly, PlanFixedAt: &fixedAt, PlanStartBalance: &startBalance,
	}
	now := func() time.Time { return time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC) }
	got := formatDebtProgress(d, now)
	if !strings.Contains(got, "опережает план") {
		t.Errorf("formatDebtProgress() = %q, want substring 'опережает план'", got)
	}
}

// AC-F3: остаток больше ожидаемого → "отстаёт от плана".
func TestFormatDebtProgress_BehindPlan(t *testing.T) {
	fixedAt := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	startBalance := 100000.0
	monthly := 10000.0
	// Ожидаемый остаток через 2 месяца — 80000; фактический — 95000 (платили меньше плана).
	d := budget.Debt{
		Name: "Тест", TotalAmount: 95000, PaidAmount: 0,
		PlannedMonthly: &monthly, PlanFixedAt: &fixedAt, PlanStartBalance: &startBalance,
	}
	now := func() time.Time { return time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC) }
	got := formatDebtProgress(d, now)
	if !strings.Contains(got, "отстаёт от плана") {
		t.Errorf("formatDebtProgress() = %q, want substring 'отстаёт от плана'", got)
	}
}

// AC-H3: все пути payoffErrorText несут тег ошибки в скобках.
func TestPayoffErrorText_CarriesTag(t *testing.T) {
	cases := []struct {
		name string
		err  error
		tag  string
	}{
		{"below accrual", &budget.PaymentBelowAccrualError{MinRequired: 2001}, "(payment_below_accrual)"},
		{"insufficient cashflow", &budget.InsufficientCashflowError{Deficit: 500}, "(insufficient_cashflow)"},
		{"payoff too long", budget.ErrPayoffTooLong, "(payoff_too_long)"},
		{"invalid rate", budget.ErrInvalidRate, "(invalid_rate)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := payoffErrorText(tc.err, "₽")
			if !strings.Contains(got, tc.tag) {
				t.Errorf("payoffErrorText(%v) = %q, want substring %q", tc.err, got, tc.tag)
			}
		})
	}
}

// Авто-подстановка max_payment из свободного кэшфлоу допустима только когда ВСЕ активные
// долги в рублях — иначе Σ min_payments (в их нативных валютах) смешалась бы с RUB-кэшфлоу.
func TestAllActiveDebtsRUB(t *testing.T) {
	rub := []budget.Debt{{Name: "A", Currency: "RUB"}, {Name: "B", Currency: ""}}
	if !allActiveDebtsRUB(rub) {
		t.Error("allActiveDebtsRUB() = false, want true for RUB-only debts (empty currency defaults to RUB)")
	}
	mixed := []budget.Debt{{Name: "A", Currency: "RUB"}, {Name: "B", Currency: "THB"}}
	if allActiveDebtsRUB(mixed) {
		t.Error("allActiveDebtsRUB() = true, want false when a non-RUB debt is present")
	}
}
