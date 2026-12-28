package budget

import (
	"errors"
	"math"
	"testing"
	"time"
)

func almostEqual(a, b, tol float64) bool {
	return math.Abs(a-b) <= tol
}

// AC-B1: нормальный план, месяцы считаются точно по рекуррентности из proposal.md
// (balance_{n+1} = balance_n*(1+rate) - payment). Эталон 112703.28 посчитан вручную
// по той же формуле — расходится с «≈12300» в acceptance_criteria.md (там грубая
// оценка автора спеки), поэтому сверяем с точным значением, а не с «≈».
func TestPlanSingleDebt_Normal(t *testing.T) {
	res, err := PlanSingleDebt(100000, 0.02, 10000)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Months != 12 {
		t.Errorf("months = %d, want 12", res.Months)
	}
	wantOverpayment := 12703.28
	if !almostEqual(res.Overpayment, wantOverpayment, 1) {
		t.Errorf("overpayment = %.2f, want ≈%.2f", res.Overpayment, wantOverpayment)
	}
}

// AC-B2: payment <= balance*rate (100000*0.02=2000) → payment_below_accrual, min_required=2001.
func TestPlanSingleDebt_PaymentBelowAccrual(t *testing.T) {
	_, err := PlanSingleDebt(100000, 0.02, 2000)
	if !errors.Is(err, ErrPaymentBelowAccrual) {
		t.Fatalf("err = %v, want wraps ErrPaymentBelowAccrual", err)
	}
	var detail *PaymentBelowAccrualError
	if !errors.As(err, &detail) {
		t.Fatalf("err = %v, want *PaymentBelowAccrualError", err)
	}
	if detail.MinRequired != 2001 {
		t.Errorf("min_required = %.2f, want 2001", detail.MinRequired)
	}
}

// AC-B3: rate=0 (беспроцентная рассрочка) сводится к ceil(balance/payment), overpayment=0.
func TestPlanSingleDebt_ZeroRate(t *testing.T) {
	res, err := PlanSingleDebt(60000, 0, 10000)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Months != 6 {
		t.Errorf("months = %d, want 6", res.Months)
	}
	if res.Overpayment != 0 {
		t.Errorf("overpayment = %.2f, want 0", res.Overpayment)
	}
}

// AC-B4: ставка/платёж таковы, что план не сходится за 50 лет → payoff_too_long,
// а не бесконечный цикл. payment чуть выше accrual (на 0.1) даёт ~617 месяцев
// по той же рекуррентности — посчитано отдельным скриптом, не подогнано на глаз.
func TestPlanSingleDebt_TooLong(t *testing.T) {
	_, err := PlanSingleDebt(1_000_000, 0.02, 20000.1) // accrual=20000, payment едва выше
	if !errors.Is(err, ErrPayoffTooLong) {
		t.Fatalf("err = %v, want wraps ErrPayoffTooLong", err)
	}
}

func TestPlanSingleDebt_InvalidRate(t *testing.T) {
	for _, rate := range []float64{-0.01, 1.01} {
		if _, err := PlanSingleDebt(1000, rate, 100); !errors.Is(err, ErrInvalidRate) {
			t.Errorf("rate=%v: err = %v, want wraps ErrInvalidRate", rate, err)
		}
	}
}

// AC-C1: пустой список долгов — не ошибка, явный маркер no_active_debts.
func TestPlanPortfolio_NoActiveDebts(t *testing.T) {
	res, err := PlanPortfolio(nil, 10000, StrategyAvalanche)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.NoActiveDebts {
		t.Error("NoActiveDebts = false, want true for empty debts list")
	}
}

// AC-C2: сумма минимумов превышает свободные деньги → insufficient_cashflow с deficit.
func TestPlanPortfolio_InsufficientCashflow(t *testing.T) {
	debts := []PortfolioDebt{
		{Name: "A", Balance: 100000, Rate: 0.02, MinPayment: 6000},
		{Name: "B", Balance: 50000, Rate: 0.01, MinPayment: 5000},
	}
	_, err := PlanPortfolio(debts, 10000, StrategyAvalanche) // sumMin=11000 > 10000
	var detail *InsufficientCashflowError
	if !errors.As(err, &detail) {
		t.Fatalf("err = %v, want *InsufficientCashflowError", err)
	}
	if !almostEqual(detail.Deficit, 1000, 0.01) {
		t.Errorf("deficit = %.2f, want 1000", detail.Deficit)
	}
}

// AC-C3: avalanche — весь surplus сначала идёт долгу с максимальной ставкой (A, 24%),
// долг B первый месяц получает только минимум.
func TestPlanPortfolio_Avalanche_HighestRateFirst(t *testing.T) {
	debts := []PortfolioDebt{
		{Name: "A", Balance: 100000, Rate: 0.24 / 12, MinPayment: 3000},
		{Name: "B", Balance: 50000, Rate: 0.12 / 12, MinPayment: 2000},
	}
	res, err := PlanPortfolio(debts, 10000, StrategyAvalanche) // surplus = 10000-5000 = 5000
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res.MonthlyPayments) == 0 {
		t.Fatal("empty payment matrix")
	}
	firstMonth := res.MonthlyPayments[0]
	// A (индекс 0) получает минимум+surplus, B (индекс 1) — только минимум.
	if !almostEqual(firstMonth[0], 3000+5000, 0.01) {
		t.Errorf("month 1 payment to A = %.2f, want 8000", firstMonth[0])
	}
	if !almostEqual(firstMonth[1], 2000, 0.01) {
		t.Errorf("month 1 payment to B = %.2f, want 2000 (minimum only)", firstMonth[1])
	}
}

// AC-C4: snowball — тот же вход, но приоритет у долга с меньшим остатком (B, 50k < 100k),
// независимо от ставки.
func TestPlanPortfolio_Snowball_SmallestBalanceFirst(t *testing.T) {
	debts := []PortfolioDebt{
		{Name: "A", Balance: 100000, Rate: 0.24 / 12, MinPayment: 3000},
		{Name: "B", Balance: 50000, Rate: 0.12 / 12, MinPayment: 2000},
	}
	res, err := PlanPortfolio(debts, 10000, StrategySnowball)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	firstMonth := res.MonthlyPayments[0]
	if !almostEqual(firstMonth[1], 2000+5000, 0.01) {
		t.Errorf("month 1 payment to B (smallest balance) = %.2f, want 7000", firstMonth[1])
	}
	if !almostEqual(firstMonth[0], 3000, 0.01) {
		t.Errorf("month 1 payment to A = %.2f, want 3000 (minimum only)", firstMonth[0])
	}
}

// AC-C5: план возвращает per-debt payoff-месяцы, общую переплату и платёжную матрицу;
// при закрытии приоритетного долга его минимум перетекает следующему (rollover) —
// без этого шага avalanche/snowball не дают эффекта накопления.
func TestPlanPortfolio_RolloverAfterPayoff(t *testing.T) {
	debts := []PortfolioDebt{
		{Name: "Small", Balance: 10000, Rate: 0, MinPayment: 1000},
		{Name: "Big", Balance: 100000, Rate: 0, MinPayment: 1000},
	}
	// avalanche с равными ставками (0) — порядок стабилен по входному индексу, Small первым.
	res, err := PlanPortfolio(debts, 3000, StrategyAvalanche) // surplus=1000
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res.PerDebt) != 2 {
		t.Fatalf("len(PerDebt) = %d, want 2", len(res.PerDebt))
	}
	small := res.PerDebt[0]
	big := res.PerDebt[1]
	if small.MonthsToPayoff == 0 || small.MonthsToPayoff > big.MonthsToPayoff {
		t.Errorf("Small должен закрыться раньше Big: Small=%d, Big=%d", small.MonthsToPayoff, big.MonthsToPayoff)
	}
	// После закрытия Small (баланс 10000, получает 1000 мин + 1000 surplus = 2000/мес → 5 месяцев)
	// её минимум 1000 должен влиться в платёж Big начиная со следующего месяца.
	if small.MonthsToPayoff != 5 {
		t.Errorf("Small.MonthsToPayoff = %d, want 5", small.MonthsToPayoff)
	}
	monthAfterClose := res.MonthlyPayments[small.MonthsToPayoff] // следующий месяц, 0-indexed
	if !almostEqual(monthAfterClose[1], 3000, 0.01) {
		t.Errorf("payment to Big right after Small closes = %.2f, want 3000 (1000 min + 1000 surplus + 1000 rollover)", monthAfterClose[1])
	}
}

func TestPlanPortfolio_InvalidRate(t *testing.T) {
	debts := []PortfolioDebt{{Name: "A", Balance: 1000, Rate: 1.5, MinPayment: 100}}
	if _, err := PlanPortfolio(debts, 1000, StrategyAvalanche); !errors.Is(err, ErrInvalidRate) {
		t.Errorf("err = %v, want wraps ErrInvalidRate", err)
	}
}

// AC-G1: income-expense-Σmin = 200000-120000-15000 = 65000.
func TestFreeCashflowThisMonth_Basic(t *testing.T) {
	min1, min2 := 10000.0, 5000.0
	debts := []Debt{
		{TotalAmount: 100000, PaidAmount: 0, MonthlyPayment: &min1, Status: "active"},
		{TotalAmount: 50000, PaidAmount: 0, MonthlyPayment: &min2, Status: "active"},
	}
	got := FreeCashflowThisMonth(200000, 120000, debts)
	if !almostEqual(got, 65000, 0.01) {
		t.Errorf("FreeCashflowThisMonth = %.2f, want 65000", got)
	}
}

// AC-G3: income-expense <= 0 → 0, а не отрицательное число.
func TestFreeCashflowThisMonth_NoIncomeSurplus(t *testing.T) {
	if got := FreeCashflowThisMonth(100000, 150000, nil); got != 0 {
		t.Errorf("FreeCashflowThisMonth = %.2f, want 0", got)
	}
	if got := FreeCashflowThisMonth(100000, 100000, nil); got != 0 {
		t.Errorf("FreeCashflowThisMonth = %.2f, want 0 (income==expense)", got)
	}
}

// Σ min > income-expense → свободных денег нет (0), а не отрицательное число.
func TestFreeCashflowThisMonth_MinExceedsSurplus(t *testing.T) {
	min1 := 90000.0
	debts := []Debt{{TotalAmount: 500000, PaidAmount: 0, MonthlyPayment: &min1, Status: "active"}}
	got := FreeCashflowThisMonth(200000, 120000, debts) // surplus=80000, min=90000
	if got != 0 {
		t.Errorf("FreeCashflowThisMonth = %.2f, want 0", got)
	}
}

// Правило A4 по умолчанию: MonthlyPayment если задан; иначе rate>0 → floor(balance*rate)+1;
// иначе закрытие за 5 лет (balance/60).
func TestDefaultMinPayment(t *testing.T) {
	explicit := 5000.0
	rate := 0.024
	cases := []struct {
		name string
		debt Debt
		want float64
	}{
		{"explicit MonthlyPayment wins", Debt{TotalAmount: 100000, MonthlyPayment: &explicit, InterestRate: &rate}, 5000},
		{"rate>0 no explicit payment", Debt{TotalAmount: 100000, InterestRate: &rate}, math.Floor(100000*0.024) + 1},
		{"zero rate, no payment: 5-year payoff", Debt{TotalAmount: 60000}, 60000.0 / 60},
		{"already paid off", Debt{TotalAmount: 1000, PaidAmount: 1000}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := DefaultMinPayment(tc.debt)
			if !almostEqual(got, tc.want, 0.01) {
				t.Errorf("DefaultMinPayment() = %.2f, want %.2f", got, tc.want)
			}
		})
	}
}

// ExpectedBalanceAfterMonths — "чисто от плана" остаток для debt_progress (AC-F1..F3):
// та же flat-модель, что в PlanSingleDebt, но без учёта фактических платежей.
func TestExpectedBalanceAfterMonths(t *testing.T) {
	cases := []struct {
		name                        string
		startBalance, rate, payment float64
		months                      int
		want                        float64
	}{
		{"zero months: unchanged", 100000, 0.02, 10000, 0, 100000},
		{"matches PlanSingleDebt at closing month", 100000, 0.02, 10000, 12, 0},
		{"halfway, zero rate", 60000, 0, 10000, 3, 30000},
		{"negative months clamp to 0 elapsed", 100000, 0.02, 10000, -1, 100000},
		{"already closed debt stays 0", 0, 0.02, 10000, 5, 0},
		{"overshoots closing month: clamps to 0, not negative", 100000, 0.02, 10000, 20, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ExpectedBalanceAfterMonths(tc.startBalance, tc.rate, tc.payment, tc.months)
			if !almostEqual(got, tc.want, 0.01) {
				t.Errorf("ExpectedBalanceAfterMonths() = %.2f, want %.2f", got, tc.want)
			}
		})
	}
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
			if got := WholeMonthsBetween(tc.from, tc.to); got != tc.want {
				t.Errorf("WholeMonthsBetween() = %d, want %d", got, tc.want)
			}
		})
	}
}
