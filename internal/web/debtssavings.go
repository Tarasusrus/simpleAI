package web

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"simpleAI/internal/budget"
)

// Карточка «Долги и сбережения» на главном экране (окно): активные долги и активные
// цели накоплений с прогресс-баром каждый. Показ/скрытие на главном — чисто клиентская
// настройка (localStorage), сервер всегда отдаёт данные.

// DebtSavingsViewer — то, что вебу нужно от budget.Store для этой карточки (ISP).
type DebtSavingsViewer interface {
	ListDebts(ctx context.Context) ([]budget.Debt, error)
	ListGoals(ctx context.Context) ([]budget.Goal, error)
}

// WithDebtsSavings подключает карточку «Долги и сбережения». Без неё маршрут отвечает 404.
func (s *Server) WithDebtsSavings(v DebtSavingsViewer) *Server {
	s.debtsSavings = v
	return s
}

// DebtSavingsItemDTO — одна строка карточки: долг ИЛИ цель накопления.
type DebtSavingsItemDTO struct {
	Kind string `json:"kind"` // "debt" | "savings"
	Icon string `json:"icon"`
	Name string `json:"name"`
	// Currency — код валюты (RUB/THB/USD/EUR); fmt.js сам подставляет символ.
	Currency string `json:"currency"`
	// Amount — остаток долга (TotalAmount-PaidAmount) либо накоплено (CurrentAmount).
	Amount float64 `json:"amount"`
	// Total — исходная сумма долга либо целевая сумма накопления.
	Total int `json:"total"`
	// PercentDone — ширина полосы: % выплачено (долг) или % накоплено (цель), 0..100.
	PercentDone int    `json:"percentDone"`
	Detail      string `json:"detail"`
}

// DebtSavingsDTO — ответ GET /api/plan/debts-savings.
type DebtSavingsDTO struct {
	Items []DebtSavingsItemDTO `json:"items"`
}

func (s *Server) handleDebtsSavings(w http.ResponseWriter, r *http.Request) {
	if s.debtsSavings == nil {
		writeError(w, http.StatusNotFound, "Карточка «Долги и сбережения» не включена.")
		return
	}
	debts, err := s.debtsSavings.ListDebts(r.Context())
	if err != nil {
		s.logger.Error("debts/savings: list debts", "err", err)
		writeError(w, http.StatusInternalServerError, "Не удалось загрузить долги.")
		return
	}
	goals, err := s.debtsSavings.ListGoals(r.Context())
	if err != nil {
		s.logger.Error("debts/savings: list goals", "err", err)
		writeError(w, http.StatusInternalServerError, "Не удалось загрузить сбережения.")
		return
	}

	now := time.Now().UTC()
	out := DebtSavingsDTO{Items: make([]DebtSavingsItemDTO, 0, len(debts)+len(goals))}
	for _, d := range debts {
		if d.Status != "active" || d.Direction != "owe" {
			continue
		}
		out.Items = append(out.Items, debtItemDTO(d, now))
	}
	for _, g := range goals {
		if g.Status != "active" {
			continue
		}
		out.Items = append(out.Items, goalItemDTO(g, now))
	}
	writeJSON(w, out)
}

func (s *Server) registerDebtsSavingsRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/plan/debts-savings", s.auth(http.HandlerFunc(s.handleDebtsSavings)))
}

func debtItemDTO(d budget.Debt, now time.Time) DebtSavingsItemDTO {
	currency := d.Currency
	if currency == "" {
		currency = "RUB"
	}
	pct := 0
	if d.TotalAmount > 0 {
		pct = clampPercent(d.PaidAmount / d.TotalAmount * 100)
	}
	return DebtSavingsItemDTO{
		Kind: "debt", Icon: "💳", Name: d.Name, Currency: currency,
		Amount: d.TotalAmount - d.PaidAmount, Total: int(math.Round(d.TotalAmount)),
		PercentDone: pct, Detail: debtDetailText(d, now),
	}
}

// debtDetailText — «платёж 5 000/мес · 2.4%/мес · закрыть к мар 2027 · в срок».
// Прогресс (в срок/опережение/отставание) считается только когда план зафиксирован
// (debt_fix_plan) — так же, как debt_progress в боте (budget.ExpectedBalanceAfterMonths).
func debtDetailText(d budget.Debt, now time.Time) string {
	rate := 0.0
	if d.InterestRate != nil {
		rate = *d.InterestRate
	}
	payment := budget.DefaultMinPayment(d)
	if d.MonthlyPayment != nil && *d.MonthlyPayment > 0 {
		payment = *d.MonthlyPayment
	}

	parts := []string{fmt.Sprintf("платёж %s/мес", formatAmount(payment))}
	if rate > 0 {
		parts = append(parts, fmt.Sprintf("%.1f%%/мес", rate*100))
	} else {
		parts = append(parts, "0%")
	}
	if d.TargetPayoffDate != nil {
		parts = append(parts, "закрыть к "+ruMonthYear(*d.TargetPayoffDate))
	}
	if d.PlannedMonthly != nil && d.PlanFixedAt != nil && d.PlanStartBalance != nil {
		elapsed := budget.WholeMonthsBetween(*d.PlanFixedAt, now)
		expected := budget.ExpectedBalanceAfterMonths(*d.PlanStartBalance, rate, *d.PlannedMonthly, elapsed)
		current := d.TotalAmount - d.PaidAmount
		delta := expected - current
		switch {
		case delta > 1:
			parts = append(parts, "опережение плана")
		case delta < -1:
			parts = append(parts, "отставание от плана")
		default:
			parts = append(parts, "в срок")
		}
	}
	return strings.Join(parts, " · ")
}

func goalItemDTO(g budget.Goal, now time.Time) DebtSavingsItemDTO {
	pct := 0
	if g.TargetAmount > 0 {
		pct = clampPercent(g.CurrentAmount / g.TargetAmount * 100)
	}
	return DebtSavingsItemDTO{
		Kind: "savings", Icon: "🎯", Name: g.Name, Currency: "RUB",
		Amount: g.CurrentAmount, Total: int(math.Round(g.TargetAmount)),
		PercentDone: pct, Detail: goalDetailText(g, now),
	}
}

func goalDetailText(g budget.Goal, now time.Time) string {
	if g.Deadline == nil {
		return ""
	}
	monthsLeft := budget.WholeMonthsBetween(now, *g.Deadline)
	if monthsLeft <= 0 {
		return "срок цели: " + ruMonthYear(*g.Deadline)
	}
	remaining := g.TargetAmount - g.CurrentAmount
	if remaining < 0 {
		remaining = 0
	}
	monthly := remaining / float64(monthsLeft)
	return fmt.Sprintf("откладывать ~%s/мес · цель к %s", formatAmount(monthly), ruMonthYear(*g.Deadline))
}

var ruMonths = [...]string{"янв", "фев", "мар", "апр", "май", "июн", "июл", "авг", "сен", "окт", "ноя", "дек"}

func ruMonthYear(t time.Time) string {
	return fmt.Sprintf("%s %d", ruMonths[t.Month()-1], t.Year())
}

func formatAmount(v float64) string {
	return fmt.Sprintf("%.0f", v)
}

// clampPercent округляет и ограничивает долю выполнения в 0..100: PercentDone в DTO
// документирован как 0..100, а переплата/перевыполнение цели в данных не должны
// превращать это в бессмысленные >100%.
func clampPercent(v float64) int {
	return int(math.Max(0, math.Min(100, math.Round(v))))
}
