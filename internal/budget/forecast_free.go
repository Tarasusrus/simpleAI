package budget

// FreeCashflowThisMonth — свободные деньги месяца: прогноз_дохода - прогноз_расхода -
// Σ минимальных платежей по активным долгам (FR7.3). Pure-функция, без БД: income/expense
// уже должны быть усреднены и очищены от категории "Платёж по долгу" на стороне агрегации
// (constants.BudgetDebtPaymentCategory, FR7.1) — иначе платёж по долгу задвоится с Σ min.
//
// AC-G3: при income-expense <= 0 возвращает 0, а не отрицательное число — дефицит
// cashflow обрабатывается отдельно вызывающей стороной (insufficient_cashflow).
func FreeCashflowThisMonth(income, expense float64, activeDebts []Debt) float64 {
	if income-expense <= 0 {
		return 0
	}

	sumMin := 0.0
	for _, d := range activeDebts {
		sumMin += DefaultMinPayment(d)
	}

	free := income - expense - sumMin
	if free < 0 {
		return 0
	}
	return free
}
