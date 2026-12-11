package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"simpleAI/internal/budget"
)

type fakeDebtSavingsViewer struct {
	debts    []budget.Debt
	goals    []budget.Goal
	debtsErr error
	goalsErr error
}

func (f *fakeDebtSavingsViewer) ListDebts(_ context.Context) ([]budget.Debt, error) {
	return f.debts, f.debtsErr
}
func (f *fakeDebtSavingsViewer) ListGoals(_ context.Context) ([]budget.Goal, error) {
	return f.goals, f.goalsErr
}

func TestDebtsSavings_NotWired_404(t *testing.T) {
	s, _ := newServer(t, &fakePlanner{})
	if rec := send(s, "GET", "/api/plan/debts-savings", "", goodToken); rec.Code != http.StatusNotFound {
		t.Fatalf("%d, ждали 404", rec.Code)
	}
}

// Без токена карточка не доходит до стора.
//
// Мутация: убрать s.auth(...) у маршрута — тест краснеет.
func TestDebtsSavings_RequireToken(t *testing.T) {
	v := &fakeDebtSavingsViewer{}
	for _, tok := range []string{"", "wrong"} {
		s, _ := newServer(t, &fakePlanner{})
		s.WithDebtsSavings(v)
		if rec := send(s, "GET", "/api/plan/debts-savings", "", tok); rec.Code != http.StatusUnauthorized {
			t.Errorf("токен %q: %d, ждали 401", tok, rec.Code)
		}
	}
}

// Только активные "owe"-долги и активные цели попадают в ответ; закрытые/погашенные — нет.
//
// Мутация: убрать фильтр Status/Direction в handleDebtsSavings — тест краснеет.
func TestDebtsSavings_FiltersInactive(t *testing.T) {
	rate := 0.024
	monthly := 5000.0
	v := &fakeDebtSavingsViewer{
		debts: []budget.Debt{
			{Name: "Активный", TotalAmount: 40000, PaidAmount: 15500, Status: "active", Direction: "owe", InterestRate: &rate, MonthlyPayment: &monthly, Currency: "RUB"},
			{Name: "Погашен", TotalAmount: 1000, PaidAmount: 1000, Status: "paid", Direction: "owe"},
			{Name: "Мне должны", TotalAmount: 1000, PaidAmount: 0, Status: "active", Direction: "owed"},
		},
		goals: []budget.Goal{
			{Name: "Подушка", TargetAmount: 150000, CurrentAmount: 42000, Status: "active"},
			{Name: "Отменённая", TargetAmount: 1000, CurrentAmount: 0, Status: "cancelled"},
		},
	}
	s, _ := newServer(t, &fakePlanner{})
	s.WithDebtsSavings(v)
	rec := send(s, "GET", "/api/plan/debts-savings", "", goodToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("%d: %s", rec.Code, rec.Body.String())
	}
	var out DebtSavingsDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out.Items) != 2 {
		t.Fatalf("items = %d, want 2 (got %+v)", len(out.Items), out.Items)
	}
	var debt, goal *DebtSavingsItemDTO
	for i := range out.Items {
		switch out.Items[i].Kind {
		case "debt":
			debt = &out.Items[i]
		case "savings":
			goal = &out.Items[i]
		}
	}
	if debt == nil || debt.Name != "Активный" {
		t.Fatalf("debt item = %+v", debt)
	}
	if debt.Amount != 24500 || debt.Total != 40000 || debt.PercentDone != 39 {
		t.Errorf("debt amount/total/pct = %.0f/%d/%d, want 24500/40000/39", debt.Amount, debt.Total, debt.PercentDone)
	}
	if goal == nil || goal.Name != "Подушка" || goal.PercentDone != 28 {
		t.Fatalf("goal item = %+v", goal)
	}
}

// Сбой хранилища — 500, без деталей инфраструктуры в ответе.
func TestDebtsSavings_StoreError_500(t *testing.T) {
	s, _ := newServer(t, &fakePlanner{})
	s.WithDebtsSavings(&fakeDebtSavingsViewer{debtsErr: errors.New("db down")})
	rec := send(s, "GET", "/api/plan/debts-savings", "", goodToken)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("%d, ждали 500", rec.Code)
	}
}

// Переплата долга или перевыполнение цели не должны отдавать PercentDone > 100 —
// DTO документирует поле как 0..100 (найдено слепым ревью диффа).
func TestDebtGoalDTO_PercentClamped(t *testing.T) {
	d := budget.Debt{TotalAmount: 10000, PaidAmount: 12000}
	if got := debtItemDTO(d, time.Now()).PercentDone; got != 100 {
		t.Errorf("overpaid debt PercentDone = %d, want 100", got)
	}
	g := budget.Goal{TargetAmount: 10000, CurrentAmount: 15000}
	if got := goalItemDTO(g, time.Now()).PercentDone; got != 100 {
		t.Errorf("over-funded goal PercentDone = %d, want 100", got)
	}
}

// Зафиксированный план отражается в detail-строке (в срок/опережение/отставание) — та же
// логика, что у debt_progress в боте (budget.ExpectedBalanceAfterMonths).
func TestDebtDetailText_PlanProgress(t *testing.T) {
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	fixedAt := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	startBalance := 100000.0
	monthly := 10000.0

	ahead := budget.Debt{TotalAmount: 50000, PaidAmount: 0, PlannedMonthly: &monthly, PlanFixedAt: &fixedAt, PlanStartBalance: &startBalance}
	if got := debtDetailText(ahead, now); !strings.Contains(got, "опережение плана") {
		t.Errorf("detail = %q, want substring 'опережение плана'", got)
	}

	behind := budget.Debt{TotalAmount: 95000, PaidAmount: 0, PlannedMonthly: &monthly, PlanFixedAt: &fixedAt, PlanStartBalance: &startBalance}
	if got := debtDetailText(behind, now); !strings.Contains(got, "отставание от плана") {
		t.Errorf("detail = %q, want substring 'отставание от плана'", got)
	}

	noPlan := budget.Debt{TotalAmount: 10000, PaidAmount: 0}
	if got := debtDetailText(noPlan, now); strings.Contains(got, "план") {
		t.Errorf("detail = %q, want no plan-progress mention without a fixed plan", got)
	}
}
