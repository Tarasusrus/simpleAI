package budgetskill

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"simpleAI/internal/budget"
)

// activeOwedDebts возвращает долги со статусом "active" и направлением "owe" (я должен) —
// это единственные долги, для которых имеет смысл план закрытия (debt_plan/debt_progress).
func (s *BudgetSkill) activeOwedDebts(ctx context.Context) ([]budget.Debt, error) {
	all, err := s.store.ListDebts(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]budget.Debt, 0, len(all))
	for _, d := range all {
		if d.Status == "active" && d.Direction == "owe" {
			out = append(out, d)
		}
	}
	return out, nil
}

// ErrDebtNotFound / ErrDebtAmbiguous — сентинелы findDebtByName (не строковое сравнение,
// чтобы будущая правка текста ошибки не тихо ломала ветвление на вызове).
var ErrDebtNotFound = errors.New("not_found")

// AmbiguousDebtError несёт список совпавших имён для ErrDebtAmbiguous (errors.Is работает
// через Unwrap).
type AmbiguousDebtError struct {
	Names []string
}

func (e *AmbiguousDebtError) Error() string {
	return fmt.Sprintf("ambiguous: %s", strings.Join(e.Names, ", "))
}
func (e *AmbiguousDebtError) Unwrap() error { return errDebtAmbiguous }

var errDebtAmbiguous = errors.New("ambiguous")

// findDebtByName ищет активный долг по регистронезависимой подстроке имени среди активных
// "owe"-долгов. Пусто/несколько совпадений/не найдено — понятная ошибка для пользователя.
func findDebtByName(debts []budget.Debt, name string) (*budget.Debt, error) {
	needle := strings.ToLower(strings.TrimSpace(name))
	var matches []budget.Debt
	for _, d := range debts {
		if strings.Contains(strings.ToLower(d.Name), needle) {
			matches = append(matches, d)
		}
	}
	switch len(matches) {
	case 0:
		return nil, ErrDebtNotFound
	case 1:
		return &matches[0], nil
	default:
		names := make([]string, 0, len(matches))
		for _, m := range matches {
			names = append(names, m.Name)
		}
		return nil, &AmbiguousDebtError{Names: names}
	}
}

// debtLookupErrorText — человекочитаемый ответ на ошибку findDebtByName (AC-E4 и аналоги
// для debt_plan/debt_progress).
func debtLookupErrorText(name string, err error) string {
	if errors.Is(err, ErrDebtNotFound) {
		return fmt.Sprintf("Не нашёл активный долг «%s» (not_found)", name)
	}
	return fmt.Sprintf("Уточни, какой долг: %v", err)
}

// ratesWithFallback — те же курсы, что и в forecastAction: из БД, с добавлением дефолтных
// для валют без ручного курса.
func (s *BudgetSkill) ratesWithFallback(ctx context.Context) map[string]float64 {
	rates, err := s.store.GetExchangeRates(ctx)
	if err != nil || len(rates) == 0 {
		return rubRates
	}
	for k, v := range rubRates {
		if _, ok := rates[k]; !ok {
			rates[k] = v
		}
	}
	return rates
}

// allActiveDebtsRUB сообщает, что ВСЕ активные "owe"-долги в рублях. FreeCashflowThisMonth
// суммирует DefaultMinPayment по ВСЕМ активным долгам в их НАТИВНОЙ валюте — если среди них
// есть не-RUB долг, автоматический max_payment от свободного кэшфлоу (который сам в RUB,
// см. EstimateMonthlyIncomeExpense) смешал бы валюты. Поэтому авто-подстановку разрешаем
// только когда абсолютно все активные долги в RUB; иначе просим указать max_payment явно.
func allActiveDebtsRUB(debts []budget.Debt) bool {
	for _, d := range debts {
		if d.Currency != "" && d.Currency != "RUB" {
			return false
		}
	}
	return true
}

// freeCashflowRUB — свободный кэшфлоу месяца в рублях (FR7.3), hasData=false означает
// "нет данных для прогноза" (AC-D8) ИЛИ что среди активных долгов есть не-RUB валюта
// (см. allActiveDebtsRUB) — в обоих случаях авто-подстановка max_payment недоступна.
func (s *BudgetSkill) freeCashflowRUB(ctx context.Context) (free float64, hasData bool, err error) {
	activeDebts, err := s.activeOwedDebts(ctx)
	if err != nil {
		return 0, false, err
	}
	if !allActiveDebtsRUB(activeDebts) {
		return 0, false, nil
	}
	rates := s.ratesWithFallback(ctx)
	income, expense, hasData, err := s.store.EstimateMonthlyIncomeExpense(ctx, 3, rates)
	if err != nil {
		return 0, false, err
	}
	if !hasData {
		return 0, false, nil
	}
	return budget.FreeCashflowThisMonth(income, expense, activeDebts), true, nil
}

// payoffErrorText — человекочитаемая строка с тегом ошибки в скобках (AC-H3). symbol —
// символ валюты долга (currencySymbol(d.Currency)), чтобы не путать юзера суммой в "чужой"
// валюте.
func payoffErrorText(err error, symbol string) string {
	var belowAccrual *budget.PaymentBelowAccrualError
	if errors.As(err, &belowAccrual) {
		return fmt.Sprintf("Платёж не покрывает начисленные проценты. Минимальный платёж: %.0f %s (payment_below_accrual)", belowAccrual.MinRequired, symbol)
	}
	var insufficient *budget.InsufficientCashflowError
	if errors.As(err, &insufficient) {
		return fmt.Sprintf("Свободных денег не хватает даже на минимальные платежи. Не хватает: %.0f %s (insufficient_cashflow)", insufficient.Deficit, symbol)
	}
	if errors.Is(err, budget.ErrPayoffTooLong) {
		return "При таком платеже долг не закроется за 50 лет — слишком маленький платёж (payoff_too_long)"
	}
	if errors.Is(err, budget.ErrInvalidRate) {
		return "Ставка долга должна быть от 0 до 1 (invalid_rate)"
	}
	return fmt.Sprintf("Не удалось посчитать план: %v", err)
}

func formatSingleScenario(label string, payment float64, symbol string, res budget.PlanSingleResult) string {
	years := res.Months / 12
	months := res.Months % 12
	var dur string
	switch {
	case years > 0 && months > 0:
		dur = fmt.Sprintf("%d г %d мес", years, months)
	case years > 0:
		dur = fmt.Sprintf("%d г", years)
	default:
		dur = fmt.Sprintf("%d мес", res.Months)
	}
	return fmt.Sprintf("  %s (платёж %.0f %s/мес): закрытие через %s, переплата %.0f %s, всего выплачено %.0f %s",
		label, payment, symbol, dur, res.Overpayment, symbol, res.TotalPaid, symbol)
}

func (s *BudgetSkill) debtPlan(ctx context.Context, req budgetInput) (string, error) {
	if req.Name != "" {
		return s.debtPlanSingle(ctx, req)
	}
	return s.debtPlanPortfolio(ctx, req)
}

func (s *BudgetSkill) debtPlanSingle(ctx context.Context, req budgetInput) (string, error) {
	if req.MinPayment < 0 || req.MaxPayment < 0 {
		return "Сумма платежа не может быть отрицательной", nil
	}
	debts, err := s.activeOwedDebts(ctx)
	if err != nil {
		return "", fmt.Errorf("list debts: %w", err)
	}
	d, err := findDebtByName(debts, req.Name)
	if err != nil {
		return debtLookupErrorText(req.Name, err), nil
	}

	balance := d.TotalAmount - d.PaidAmount
	rate := interestRateOf(*d)
	symbol := currencySymbol(d.Currency)

	minPayment := req.MinPayment
	minSource := "указан пользователем"
	if minPayment <= 0 {
		minPayment = budget.DefaultMinPayment(*d)
		minSource = "по умолчанию (ставка/5 лет)"
	}

	maxPayment := req.MaxPayment
	maxSource := "указан пользователем"
	if maxPayment <= 0 {
		free, hasData, err := s.freeCashflowRUB(ctx)
		if err != nil {
			return "", fmt.Errorf("free cashflow: %w", err)
		}
		if !hasData {
			return "Недостаточно данных по доходам/расходам за последние месяцы, чтобы предложить максимальный платёж, либо среди активных долгов есть не-рублёвые (no_cashflow_data). Укажи max_payment явно.", nil
		}
		maxPayment = free
		maxSource = "свободный кэшфлоу месяца (доход − расход − минимумы по долгам)"
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "📊 План по долгу «%s»: остаток %.0f %s", d.Name, balance, symbol)
	if rate > 0 {
		fmt.Fprintf(&sb, ", ставка %.2f%%/мес", rate*100)
	}
	sb.WriteString("\n\n")

	minRes, minErr := budget.PlanSingleDebt(balance, rate, minPayment)
	fmt.Fprintf(&sb, "Минимальный сценарий (%.0f %s, %s):\n", minPayment, symbol, minSource)
	if minErr != nil {
		sb.WriteString("  " + payoffErrorText(minErr, symbol) + "\n")
	} else {
		sb.WriteString(formatSingleScenario("план", minPayment, symbol, minRes) + "\n")
	}

	maxRes, maxErr := budget.PlanSingleDebt(balance, rate, maxPayment)
	fmt.Fprintf(&sb, "\nМаксимальный сценарий (%.0f %s, %s):\n", maxPayment, symbol, maxSource)
	if maxErr != nil {
		sb.WriteString("  " + payoffErrorText(maxErr, symbol) + "\n")
	} else {
		sb.WriteString(formatSingleScenario("план", maxPayment, symbol, maxRes) + "\n")
	}

	return sb.String(), nil
}

func (s *BudgetSkill) debtPlanPortfolio(ctx context.Context, req budgetInput) (string, error) {
	if req.MaxPayment < 0 {
		return "Сумма платежа не может быть отрицательной", nil
	}
	debts, err := s.activeOwedDebts(ctx)
	if err != nil {
		return "", fmt.Errorf("list debts: %w", err)
	}
	if len(debts) == 0 {
		return "Активных долгов нет 🎉", nil
	}

	if len(debts) >= 2 {
		firstCurrency := debts[0].Currency
		var mismatched []string
		for _, d := range debts[1:] {
			if d.Currency != firstCurrency {
				mismatched = append(mismatched, fmt.Sprintf("%s (%s)", d.Name, d.Currency))
			}
		}
		if len(mismatched) > 0 {
			return fmt.Sprintf("Портфельный план пока не поддерживает долги в разных валютах: %s против %s (multi_currency_not_supported)",
				strings.Join(mismatched, ", "), firstCurrency), nil
		}
	}

	symbol := currencySymbol(debts[0].Currency)

	free := req.MaxPayment
	freeSource := "указан пользователем"
	if free <= 0 {
		var hasData bool
		free, hasData, err = s.freeCashflowRUB(ctx)
		if err != nil {
			return "", fmt.Errorf("free cashflow: %w", err)
		}
		if !hasData {
			return "Недостаточно данных по доходам/расходам за последние месяцы, чтобы посчитать портфельный план, либо долги не в рублях (no_cashflow_data). Укажи max_payment явно.", nil
		}
		freeSource = "свободный кэшфлоу месяца"
	}

	pd := make([]budget.PortfolioDebt, 0, len(debts))
	for _, d := range debts {
		pd = append(pd, budget.PortfolioDebt{
			Name:       d.Name,
			Balance:    d.TotalAmount - d.PaidAmount,
			Rate:       interestRateOf(d),
			MinPayment: budget.DefaultMinPayment(d),
		})
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "📊 Портфельный план по долгам (свободно: %.0f %s/мес, %s):\n", free, symbol, freeSource)

	for _, strategy := range []budget.Strategy{budget.StrategyAvalanche, budget.StrategySnowball} {
		label := "Avalanche (сначала самая высокая ставка)"
		if strategy == budget.StrategySnowball {
			label = "Snowball (сначала самый маленький долг)"
		}
		fmt.Fprintf(&sb, "\n%s:\n", label)
		res, err := budget.PlanPortfolio(pd, free, strategy)
		if err != nil {
			sb.WriteString("  " + payoffErrorText(err, symbol) + "\n")
			continue
		}
		if res.NoActiveDebts {
			sb.WriteString("  Активных долгов нет.\n")
			continue
		}
		for _, pr := range res.PerDebt {
			fmt.Fprintf(&sb, "  • %s: закрытие через %d мес, переплата %.0f %s\n", pr.Name, pr.MonthsToPayoff, pr.Overpayment, symbol)
		}
		fmt.Fprintf(&sb, "  Итого: %d мес, переплата %.0f %s\n", res.TotalMonths, res.TotalOverpayment, symbol)
	}

	return sb.String(), nil
}

func interestRateOf(d budget.Debt) float64 {
	if d.InterestRate == nil {
		return 0
	}
	return *d.InterestRate
}

func (s *BudgetSkill) debtFixPlan(ctx context.Context, req budgetInput) (string, error) {
	if req.Name == "" {
		return "", fmt.Errorf("name is required for debt_fix_plan")
	}
	if req.Monthly <= 0 {
		return "Укажи сумму ежемесячного платежа одним сообщением, например: «зафиксируй план 30000 на Тинькофф»", nil
	}

	debts, err := s.activeOwedDebts(ctx)
	if err != nil {
		return "", fmt.Errorf("list debts: %w", err)
	}
	d, err := findDebtByName(debts, req.Name)
	if err != nil {
		return debtLookupErrorText(req.Name, err), nil
	}

	symbol := currencySymbol(d.Currency)
	balance := d.TotalAmount - d.PaidAmount
	res, err := budget.PlanSingleDebt(balance, interestRateOf(*d), req.Monthly)
	if err != nil {
		return payoffErrorText(err, symbol), nil
	}

	now := time.Now().UTC()
	target := now.AddDate(0, res.Months, 0)
	if err := s.store.UpdateDebtPlan(ctx, d.ID, req.Monthly, target, balance, now); err != nil {
		return "", fmt.Errorf("update debt plan: %w", err)
	}

	return fmt.Sprintf("✅ План по долгу «%s» зафиксирован: %.0f %s/мес, закрытие к %s (%d мес, переплата %.0f %s)",
		d.Name, req.Monthly, symbol, target.Format("02.01.2006"), res.Months, res.Overpayment, symbol), nil
}

func (s *BudgetSkill) debtProgress(ctx context.Context, req budgetInput) (string, error) {
	debts, err := s.activeOwedDebts(ctx)
	if err != nil {
		return "", fmt.Errorf("list debts: %w", err)
	}

	targets := debts
	if req.Name != "" {
		d, err := findDebtByName(debts, req.Name)
		if err != nil {
			return debtLookupErrorText(req.Name, err), nil
		}
		targets = []budget.Debt{*d}
	}
	if len(targets) == 0 {
		return "Активных долгов нет 🎉", nil
	}

	var sb strings.Builder
	sb.WriteString("📈 Прогресс по долгам:\n\n")
	for _, d := range targets {
		if d.PlannedMonthly == nil || d.PlanFixedAt == nil || d.PlanStartBalance == nil {
			fmt.Fprintf(&sb, "• %s: план не зафиксирован (no_plan_set)\n", d.Name)
			continue
		}
		sb.WriteString(formatDebtProgress(d, s.now) + "\n")
	}
	return sb.String(), nil
}

func formatDebtProgress(d budget.Debt, nowFn func() time.Time) string {
	now := time.Now
	if nowFn != nil {
		now = nowFn
	}
	symbol := currencySymbol(d.Currency)
	elapsed := wholeMonthsBetween(*d.PlanFixedAt, now())
	rate := interestRateOf(d)
	expected := budget.ExpectedBalanceAfterMonths(*d.PlanStartBalance, rate, *d.PlannedMonthly, elapsed)
	current := d.TotalAmount - d.PaidAmount
	delta := expected - current

	var status string
	switch {
	case delta > 1:
		status = fmt.Sprintf("на %.0f %s опережает план 🚀", delta, symbol)
	case delta < -1:
		status = fmt.Sprintf("на %.0f %s отстаёт от плана ⚠️", -delta, symbol)
	default:
		status = "идёт по плану ✅"
	}

	line := fmt.Sprintf("• %s: %s (остаток %.0f %s, ожидалось %.0f %s)", d.Name, status, current, symbol, expected, symbol)

	if res, err := budget.PlanSingleDebt(current, rate, *d.PlannedMonthly); err == nil {
		projected := now().AddDate(0, res.Months, 0)
		line += fmt.Sprintf(", прогноз закрытия %s", projected.Format("02.01.2006"))
		if d.TargetPayoffDate != nil {
			line += fmt.Sprintf(" (план: %s)", d.TargetPayoffDate.Format("02.01.2006"))
		}
	} else {
		line += fmt.Sprintf(" — внимание: текущий платёж больше не покрывает план (%s)", payoffErrorText(err, symbol))
	}
	return line
}

// wholeMonthsBetween — целое число полных месяцев между from и to (>=0).
func wholeMonthsBetween(from, to time.Time) int {
	if to.Before(from) {
		return 0
	}
	months := (to.Year()-from.Year())*12 + int(to.Month()) - int(from.Month())
	if to.Day() < from.Day() {
		months--
	}
	if months < 0 {
		return 0
	}
	return months
}
