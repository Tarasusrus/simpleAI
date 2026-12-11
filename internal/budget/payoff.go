package budget

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"time"
)

// Strategy — порядок приоритизации долгов в портфельном плане (FR3.1).
type Strategy string

const (
	StrategyAvalanche Strategy = "avalanche" // сначала долг с максимальной ставкой
	StrategySnowball  Strategy = "snowball"  // сначала долг с минимальным остатком
)

// maxPayoffMonths — защита от бесконечного цикла (FR2.4): 50 лет.
const maxPayoffMonths = 600

// Сентинел-ошибки калькулятора (CMP-3). Оборачивать через fmt.Errorf("...: %w", err)
// на месте вызова; сами структуры ниже несут дополнительные числовые детали и
// разворачиваются (Unwrap) до соответствующего сентинела.
var (
	ErrPaymentBelowAccrual  = errors.New("payment_below_accrual")
	ErrPayoffTooLong        = errors.New("payoff_too_long")
	ErrInsufficientCashflow = errors.New("insufficient_cashflow")
	ErrInvalidRate          = errors.New("invalid_rate")
)

// PaymentBelowAccrualError — платёж не покрывает начисления за месяц (AC-B2).
type PaymentBelowAccrualError struct {
	MinRequired float64
}

func (e *PaymentBelowAccrualError) Error() string {
	return fmt.Sprintf("payment_below_accrual: min_required=%.2f", e.MinRequired)
}
func (e *PaymentBelowAccrualError) Unwrap() error { return ErrPaymentBelowAccrual }

// InsufficientCashflowError — свободных денег не хватает даже на минимумы (AC-C2).
type InsufficientCashflowError struct {
	Deficit float64
}

func (e *InsufficientCashflowError) Error() string {
	return fmt.Sprintf("insufficient_cashflow: deficit=%.2f", e.Deficit)
}
func (e *InsufficientCashflowError) Unwrap() error { return ErrInsufficientCashflow }

// PlanSingleResult — план закрытия одного долга при фиксированном платеже.
type PlanSingleResult struct {
	Months      int
	TotalPaid   float64
	Overpayment float64
}

// PlanSingleDebt считает план закрытия одного долга flat-моделью:
// balance_{n+1} = balance_n * (1 + monthlyRate) - payment, закрытие при balance <= 0.
// monthlyRate — месячная ставка 0..1; 0 означает беспроцентный долг (рассрочка).
func PlanSingleDebt(balance, monthlyRate, payment float64) (PlanSingleResult, error) {
	if monthlyRate < 0 || monthlyRate > 1 {
		return PlanSingleResult{}, ErrInvalidRate
	}
	if balance <= 0 {
		return PlanSingleResult{Months: 0, TotalPaid: 0, Overpayment: 0}, nil
	}

	accrual := balance * monthlyRate
	if payment <= accrual {
		minRequired := math.Floor(accrual) + 1
		if minRequired <= 0 {
			minRequired = 1
		}
		return PlanSingleResult{}, &PaymentBelowAccrualError{MinRequired: minRequired}
	}

	remaining := balance
	totalPaid := 0.0
	months := 0
	for remaining > 0 {
		months++
		if months > maxPayoffMonths {
			return PlanSingleResult{}, ErrPayoffTooLong
		}
		remaining = remaining*(1+monthlyRate) - payment
		paid := payment
		if remaining < 0 {
			// последний платёж меньше обычного: remaining уже ушёл в минус на эту сумму.
			paid = payment + remaining
			remaining = 0
		}
		totalPaid += paid
	}

	return PlanSingleResult{
		Months:      months,
		TotalPaid:   totalPaid,
		Overpayment: totalPaid - balance,
	}, nil
}

// PortfolioDebt — вход для PlanPortfolio: один активный долг.
type PortfolioDebt struct {
	Name       string
	Balance    float64
	Rate       float64 // месячная ставка 0..1
	MinPayment float64
}

// PortfolioDebtResult — результат по одному долгу в портфельном плане.
type PortfolioDebtResult struct {
	Name           string
	MonthsToPayoff int
	TotalPaid      float64
	Overpayment    float64
}

// PortfolioResult — результат PlanPortfolio.
type PortfolioResult struct {
	NoActiveDebts    bool // AC-C1: пустой список — не ошибка
	PerDebt          []PortfolioDebtResult
	TotalMonths      int
	TotalOverpayment float64
	// MonthlyPayments[i][j] — сколько заплачено в месяц i+1 долгу debts[j] (порядок входного списка, не приоритета).
	MonthlyPayments [][]float64
}

// PlanPortfolio распределяет свободный cashflow между долгами по приоритету strategy.
// Минимумы платятся всем открытым долгам каждый месяц; остаток (surplus) направляется
// одному приоритетному долгу; при его закрытии высвободившийся минимум и остаток
// перетекают на следующий по приоритету (rollover) — без этого шага avalanche/snowball
// не работают (см. ревью исследования практик, simpleAI-170 thread).
func PlanPortfolio(debts []PortfolioDebt, freeCashflow float64, strategy Strategy) (PortfolioResult, error) {
	if len(debts) == 0 {
		return PortfolioResult{NoActiveDebts: true}, nil
	}
	for _, d := range debts {
		if d.Rate < 0 || d.Rate > 1 {
			return PortfolioResult{}, ErrInvalidRate
		}
	}

	sumMin := 0.0
	for _, d := range debts {
		sumMin += d.MinPayment
	}
	if freeCashflow < sumMin {
		return PortfolioResult{}, &InsufficientCashflowError{Deficit: sumMin - freeCashflow}
	}
	surplus := freeCashflow - sumMin

	order := priorityOrder(debts, strategy)

	n := len(debts)
	balances := make([]float64, n)
	totalPaid := make([]float64, n)
	monthsToClose := make([]int, n)
	closed := make([]bool, n)
	for i, d := range debts {
		balances[i] = d.Balance
		if balances[i] <= 0 {
			closed[i] = true
		}
	}

	var matrix [][]float64
	month := 0
	for {
		allClosed := true
		for i := range debts {
			if !closed[i] {
				allClosed = false
				break
			}
		}
		if allClosed {
			break
		}

		month++
		if month > maxPayoffMonths {
			return PortfolioResult{}, ErrPayoffTooLong
		}

		extra := surplus
		row := make([]float64, n)

		// Начисление процентов на открытые долги; высвобождённый минимум закрытых
		// долгов и исходный surplus — в один общий пул extra.
		for i, d := range debts {
			if closed[i] {
				extra += d.MinPayment
				continue
			}
			balances[i] *= 1 + d.Rate
		}

		// Минимум — каждому открытому долгу.
		for i, d := range debts {
			if closed[i] {
				continue
			}
			pay := math.Min(d.MinPayment, balances[i])
			balances[i] -= pay
			row[i] += pay
			totalPaid[i] += pay
		}

		// Остаток (surplus + высвобожденные минимумы) — приоритетному долгу,
		// переполнение каскадом уходит следующему по приоритету в тот же месяц.
		for _, idx := range order {
			if closed[idx] || extra <= 0 {
				continue
			}
			pay := math.Min(extra, balances[idx])
			balances[idx] -= pay
			row[idx] += pay
			totalPaid[idx] += pay
			extra -= pay
		}

		for i := range debts {
			if !closed[i] && balances[i] <= 1e-9 {
				closed[i] = true
				monthsToClose[i] = month
			}
		}
		matrix = append(matrix, row)
	}

	perDebt := make([]PortfolioDebtResult, n)
	totalOverpayment := 0.0
	totalMonths := 0
	for i, d := range debts {
		overpayment := totalPaid[i] - d.Balance
		perDebt[i] = PortfolioDebtResult{
			Name:           d.Name,
			MonthsToPayoff: monthsToClose[i],
			TotalPaid:      totalPaid[i],
			Overpayment:    overpayment,
		}
		totalOverpayment += overpayment
		if monthsToClose[i] > totalMonths {
			totalMonths = monthsToClose[i]
		}
	}

	return PortfolioResult{
		PerDebt:          perDebt,
		TotalMonths:      totalMonths,
		TotalOverpayment: totalOverpayment,
		MonthlyPayments:  matrix,
	}, nil
}

// priorityOrder возвращает индексы debts в порядке приоритизации surplus:
// avalanche — по убыванию ставки, snowball — по возрастанию остатка. Сортировка
// стабильна (sort.SliceStable), поэтому при равенстве порядок детерминирован
// и совпадает с порядком входного списка (AC-J1).
func priorityOrder(debts []PortfolioDebt, strategy Strategy) []int {
	order := make([]int, len(debts))
	for i := range debts {
		order[i] = i
	}
	switch strategy {
	case StrategySnowball:
		sort.SliceStable(order, func(a, b int) bool {
			return debts[order[a]].Balance < debts[order[b]].Balance
		})
	default: // avalanche
		sort.SliceStable(order, func(a, b int) bool {
			return debts[order[a]].Rate > debts[order[b]].Rate
		})
	}
	return order
}

// DefaultMinPayment — правило A4: явный MonthlyPayment если задан; иначе при
// rate>0 минимум, покрывающий начисления (floor(balance*rate)+1); иначе —
// закрытие за 5 лет (balance/60) для беспроцентной рассрочки без указанного платежа.
func DefaultMinPayment(d Debt) float64 {
	balance := d.TotalAmount - d.PaidAmount
	if balance <= 0 {
		return 0
	}
	if d.MonthlyPayment != nil && *d.MonthlyPayment > 0 {
		return *d.MonthlyPayment
	}
	rate := 0.0
	if d.InterestRate != nil {
		rate = *d.InterestRate
	}
	if rate > 0 {
		minPay := math.Floor(balance*rate) + 1
		if minPay <= 0 {
			minPay = 1
		}
		return minPay
	}
	minPay := balance / 60
	if minPay < 1 {
		minPay = 1
	}
	return minPay
}

// ExpectedBalanceAfterMonths считает "чисто от плана" остаток долга через months полных
// месяцев после фиксации плана (debt_progress, AC-F1..F3): без истории фактических
// платежей, только startBalance + monthlyRate + payment (та же flat-модель, что в
// PlanSingleDebt). Отрицательное months трактуется как 0. Закрытый план даёт 0.
func ExpectedBalanceAfterMonths(startBalance, monthlyRate, payment float64, months int) float64 {
	if startBalance <= 0 || months <= 0 {
		if startBalance < 0 {
			return 0
		}
		return startBalance
	}
	remaining := startBalance
	for i := 0; i < months; i++ {
		remaining = remaining*(1+monthlyRate) - payment
		if remaining <= 0 {
			return 0
		}
	}
	return remaining
}

// WholeMonthsBetween — целое число полных месяцев между from и to (>=0). Используется
// debt_progress (боевой текст в budgetskill) и карточкой «Долги и сбережения» в internal/web —
// общая утилита дат для планирования долгов/целей.
func WholeMonthsBetween(from, to time.Time) int {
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
