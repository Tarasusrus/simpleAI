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
	"simpleAI/internal/plan"

	"github.com/google/uuid"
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
		t.Errorf("debt amount/total/pct = %.0f/%.2f/%d, want 24500/40000/39", debt.Amount, debt.Total, debt.PercentDone)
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
	if got := debtItemDTO(d, nil, time.Now()).PercentDone; got != 100 {
		t.Errorf("overpaid debt PercentDone = %d, want 100", got)
	}
	g := budget.Goal{TargetAmount: 10000, CurrentAmount: 15000}
	if got := goalItemDTO(g, time.Now()).PercentDone; got != 100 {
		t.Errorf("over-funded goal PercentDone = %d, want 100", got)
	}
}

// fakeDebtStore — DebtSavingsViewer и DebtEditor поверх карты в памяти: позволяет
// проверить CRUD-хендлеры (add/patch/delete/get) без реальной БД, так же как
// fakeDebtSavingsViewer проверяет чтение.
type fakeDebtStore struct {
	debts     map[uuid.UUID]budget.Debt
	addErr    error
	patchErr  error
	deleteErr error
	getErr    error
}

func newFakeDebtStore() *fakeDebtStore { return &fakeDebtStore{debts: map[uuid.UUID]budget.Debt{}} }

func (f *fakeDebtStore) ListDebts(_ context.Context) ([]budget.Debt, error) {
	out := make([]budget.Debt, 0, len(f.debts))
	for _, d := range f.debts {
		out = append(out, d)
	}
	return out, nil
}
func (f *fakeDebtStore) ListGoals(_ context.Context) ([]budget.Goal, error) { return nil, nil }

func (f *fakeDebtStore) AddDebt(_ context.Context, d budget.Debt) error {
	if f.addErr != nil {
		return f.addErr
	}
	if d.ID == uuid.Nil {
		d.ID = uuid.New()
	}
	d.Status = "active"
	f.debts[d.ID] = d
	return nil
}

func (f *fakeDebtStore) GetDebt(_ context.Context, id uuid.UUID) (*budget.Debt, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	d, ok := f.debts[id]
	if !ok {
		return nil, budget.ErrDebtNotFound
	}
	return &d, nil
}

func (f *fakeDebtStore) PatchDebt(_ context.Context, id uuid.UUID, p budget.DebtPatch) (*budget.Debt, error) {
	if f.patchErr != nil {
		return nil, f.patchErr
	}
	d, ok := f.debts[id]
	if !ok {
		return nil, budget.ErrDebtNotFound
	}
	if p.InterestRate != nil && (*p.InterestRate < 0 || *p.InterestRate > 1) {
		return nil, budget.ErrInvalidInterestRate
	}
	if p.Name != "" {
		d.Name = p.Name
	}
	if p.TotalAmount != nil {
		d.TotalAmount = *p.TotalAmount
	}
	if p.PaidAmount != nil {
		d.PaidAmount = *p.PaidAmount
	}
	if p.Currency != "" {
		d.Currency = p.Currency
	}
	if p.Direction != "" {
		d.Direction = p.Direction
	}
	if p.Counterparty != nil {
		d.Counterparty = *p.Counterparty
	}
	if p.InterestRate != nil {
		d.InterestRate = p.InterestRate
	}
	if p.MonthlyPayment != nil {
		d.MonthlyPayment = p.MonthlyPayment
	}
	if p.DueDate != nil {
		d.DueDate = p.DueDate
	}
	if p.RepaymentRuleID != nil {
		d.RepaymentRuleID = p.RepaymentRuleID
		if *p.RepaymentRuleID == uuid.Nil {
			d.RepaymentRuleID = nil
		}
	}
	f.debts[id] = d
	return &d, nil
}

func (f *fakeDebtStore) DeleteDebt(_ context.Context, id uuid.UUID) error {
	if f.deleteErr != nil {
		return f.deleteErr
	}
	if _, ok := f.debts[id]; !ok {
		return budget.ErrDebtNotFound
	}
	delete(f.debts, id)
	return nil
}

func debtEditorServer(t *testing.T, store *fakeDebtStore) *Server {
	t.Helper()
	s, _ := newServer(t, &fakePlanner{})
	s.WithDebtsSavings(store).WithDebtEditor(store)
	return s
}

// Без WithDebtEditor маршруты добавления/правки/удаления отвечают 404 (как и у чтения).
func TestDebtEditor_NotWired_404(t *testing.T) {
	s, _ := newServer(t, &fakePlanner{})
	s.WithDebtsSavings(newFakeDebtStore()) // чтение включено, правка — нет
	cases := []struct{ method, path string }{
		{"POST", "/api/plan/debts"},
		{"GET", "/api/plan/debts/" + uuid.New().String()},
		{"PATCH", "/api/plan/debts/" + uuid.New().String()},
		{"DELETE", "/api/plan/debts/" + uuid.New().String()},
	}
	for _, c := range cases {
		if rec := send(s, c.method, c.path, "", goodToken); rec.Code != http.StatusNotFound {
			t.Errorf("%s %s: %d, ждали 404", c.method, c.path, rec.Code)
		}
	}
}

// Добавить долг: обязательны только name и totalAmount — «легко и непринуждённо».
func TestDebtAdd(t *testing.T) {
	store := newFakeDebtStore()
	s := debtEditorServer(t, store)

	if rec := send(s, "POST", "/api/plan/debts", `{"name":"","totalAmount":1000}`, goodToken); rec.Code != http.StatusBadRequest {
		t.Errorf("пустое имя: %d, ждали 400", rec.Code)
	}
	if rec := send(s, "POST", "/api/plan/debts", `{"name":"Кредит","totalAmount":0}`, goodToken); rec.Code != http.StatusBadRequest {
		t.Errorf("нулевая сумма: %d, ждали 400", rec.Code)
	}

	rec := send(s, "POST", "/api/plan/debts", `{"name":"Кредит","totalAmount":50000,"currency":"THB"}`, goodToken)
	if rec.Code != http.StatusCreated {
		t.Fatalf("%d: %s", rec.Code, rec.Body.String())
	}
	var out DebtSavingsDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out.Items) != 1 || out.Items[0].Name != "Кредит" || out.Items[0].Currency != "THB" {
		t.Fatalf("items = %+v", out.Items)
	}
	if len(store.debts) != 1 {
		t.Fatalf("store.debts = %d, want 1", len(store.debts))
	}
}

// PATCH — это и «увеличить» (totalAmount выше), и «уменьшить»/«скорректировать»
// (totalAmount/paidAmount ниже или на любое другое число), и «редактировать» (name,
// currency, ...) — всё одним и тем же эндпойнтом.
func TestDebtPatch(t *testing.T) {
	store := newFakeDebtStore()
	id := uuid.New()
	store.debts[id] = budget.Debt{ID: id, Name: "Кредит", TotalAmount: 40000, PaidAmount: 15500, Currency: "RUB", Status: "active", Direction: "owe"}
	s := debtEditorServer(t, store)

	if rec := send(s, "PATCH", "/api/plan/debts/"+uuid.New().String(), `{"name":"x"}`, goodToken); rec.Code != http.StatusNotFound {
		t.Errorf("чужой id: %d, ждали 404", rec.Code)
	}
	if rec := send(s, "PATCH", "/api/plan/debts/"+id.String(), `{"interestRate":1.5}`, goodToken); rec.Code != http.StatusBadRequest {
		t.Errorf("ставка вне 0..1: %d, ждали 400", rec.Code)
	}

	// Скорректировать остаток (увеличить сумму долга и подправить выплаченное).
	rec := send(s, "PATCH", "/api/plan/debts/"+id.String(), `{"totalAmount":45000,"paidAmount":10000,"name":"Кредит (новая покупка)"}`, goodToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("%d: %s", rec.Code, rec.Body.String())
	}
	got := store.debts[id]
	if got.TotalAmount != 45000 || got.PaidAmount != 10000 || got.Name != "Кредит (новая покупка)" {
		t.Errorf("после правки: %+v", got)
	}
	var out DebtSavingsDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out.Items) != 1 || out.Items[0].Amount != 35000 {
		t.Errorf("items = %+v, want остаток 35000", out.Items)
	}
}

// Ошибки валидации сумм/направления — это 400 (ошибка пользователя), а не 500
// (как будто БД легла): нашло слепое ревью диффа, store.PatchDebt раньше отдавал
// обычный fmt.Errorf без сигнатуры, и writeDebtError валил всё в default→500.
func TestDebtPatch_ValidationErrors_Are400NotInfra(t *testing.T) {
	store := newFakeDebtStore()
	id := uuid.New()
	store.debts[id] = budget.Debt{ID: id, Name: "Кредит", TotalAmount: 40000, PaidAmount: 0, Currency: "RUB", Status: "active", Direction: "owe"}
	s := debtEditorServer(t, store)

	cases := []struct {
		name string
		body string
		err  error
	}{
		{"negative paid amount", `{"paidAmount":-1}`, budget.ErrDebtAmountInvalid},
		{"bad direction", `{"direction":"nope"}`, budget.ErrInvalidDirection},
		{"zero total amount", `{"totalAmount":0}`, budget.ErrDebtAmountInvalid},
		{"empty patch", `{}`, budget.ErrDebtPatchEmpty},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			store.patchErr = c.err
			rec := send(s, "PATCH", "/api/plan/debts/"+id.String(), c.body, goodToken)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("%d: %s, ждали 400", rec.Code, rec.Body.String())
			}
		})
	}
}

// GET /api/plan/debts/{id} — долг для формы «изменить», с исходными (не округлёнными) полями.
func TestDebtGet(t *testing.T) {
	store := newFakeDebtStore()
	id := uuid.New()
	rate := 0.024
	store.debts[id] = budget.Debt{ID: id, Name: "Кредит", TotalAmount: 40000.5, PaidAmount: 15500, Currency: "RUB", InterestRate: &rate}
	s := debtEditorServer(t, store)

	if rec := send(s, "GET", "/api/plan/debts/"+uuid.New().String(), "", goodToken); rec.Code != http.StatusNotFound {
		t.Errorf("чужой id: %d, ждали 404", rec.Code)
	}

	rec := send(s, "GET", "/api/plan/debts/"+id.String(), "", goodToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("%d: %s", rec.Code, rec.Body.String())
	}
	var out DebtEditDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out.TotalAmount != 40000.5 || out.InterestRate == nil || *out.InterestRate != rate {
		t.Errorf("out = %+v", out)
	}
}

// Удалить долг.
func TestDebtDelete(t *testing.T) {
	store := newFakeDebtStore()
	id := uuid.New()
	store.debts[id] = budget.Debt{ID: id, Name: "Кредит", TotalAmount: 1000, Status: "active", Direction: "owe"}
	s := debtEditorServer(t, store)

	if rec := send(s, "DELETE", "/api/plan/debts/"+uuid.New().String(), "", goodToken); rec.Code != http.StatusNotFound {
		t.Errorf("чужой id: %d, ждали 404", rec.Code)
	}

	rec := send(s, "DELETE", "/api/plan/debts/"+id.String(), "", goodToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("%d: %s", rec.Code, rec.Body.String())
	}
	if _, ok := store.debts[id]; ok {
		t.Error("долг не удалён из стора")
	}
	var out DebtSavingsDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out.Items) != 0 {
		t.Errorf("items = %+v, want empty after delete", out.Items)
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
	if got := debtDetailText(ahead, nil, now); !strings.Contains(got, "опережение плана") {
		t.Errorf("detail = %q, want substring 'опережение плана'", got)
	}

	behind := budget.Debt{TotalAmount: 95000, PaidAmount: 0, PlannedMonthly: &monthly, PlanFixedAt: &fixedAt, PlanStartBalance: &startBalance}
	if got := debtDetailText(behind, nil, now); !strings.Contains(got, "отставание от плана") {
		t.Errorf("detail = %q, want substring 'отставание от плана'", got)
	}

	noPlan := budget.Debt{TotalAmount: 10000, PaidAmount: 0}
	if got := debtDetailText(noPlan, nil, now); strings.Contains(got, "план") {
		t.Errorf("detail = %q, want no plan-progress mention without a fixed plan", got)
	}
}

// Без явного платежа и без даты возврата платёж — не выдумка, а помеченная оценка
// («оценка на 5 лет, дата не указана»), чтобы не выглядеть как число, которое
// пользователь сам задал (simpleAI: вопрос «как расчиталась жэта цифра»).
func TestDebtDetailText_NoPaymentNoDueDate_IsMarkedEstimate(t *testing.T) {
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	d := budget.Debt{TotalAmount: 100000, PaidAmount: 0}
	got := debtDetailText(d, nil, now)
	if !strings.Contains(got, "платёж ~1667/мес") {
		t.Errorf("detail = %q, want 'платёж ~1667/мес' (100000/60)", got)
	}
	if !strings.Contains(got, "оценка на 5 лет") {
		t.Errorf("detail = %q, want it marked as a 5-year estimate", got)
	}
}

// С указанной датой возврата платёж считается от неё, а не от скрытого 5-летнего
// допущения — это и есть ответ на «как мне указать дату возврата долга».
func TestDebtDetailText_WithDueDate_UsesIt(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	due := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC) // 10 полных месяцев
	d := budget.Debt{TotalAmount: 100000, PaidAmount: 0, DueDate: &due}
	got := debtDetailText(d, nil, now)
	if !strings.Contains(got, "платёж ~10000/мес") {
		t.Errorf("detail = %q, want 'платёж ~10000/мес' (100000/10)", got)
	}
	if !strings.Contains(got, "ноя 2026") {
		t.Errorf("detail = %q, want due date mentioned", got)
	}
	if strings.Contains(got, "оценка на 5 лет") {
		t.Errorf("detail = %q, should not fall back to the 5-year estimate when a due date is set", got)
	}
}

// Явно заданный платёж/мес важнее и расчёта по дате, и 5-летней оценки.
func TestDebtDetailText_ExplicitMonthlyPayment_WinsOverDueDate(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	due := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	monthly := 5000.0
	d := budget.Debt{TotalAmount: 100000, PaidAmount: 0, DueDate: &due, MonthlyPayment: &monthly}
	got := debtDetailText(d, nil, now)
	if !strings.Contains(got, "платёж 5000/мес") {
		t.Errorf("detail = %q, want explicit monthlyPayment to win", got)
	}
}

// POST /api/plan/debts с dueDate — долг сохраняется с датой возврата, видно через
// GET .../debts/{id}.
func TestDebtAdd_DueDate_RoundTrip(t *testing.T) {
	store := newFakeDebtStore()
	s := debtEditorServer(t, store)

	rec := send(s, "POST", "/api/plan/debts", `{"name":"тест","totalAmount":1000,"dueDate":"2027-03-01"}`, goodToken)
	if rec.Code != http.StatusCreated {
		t.Fatalf("add: %d: %s", rec.Code, rec.Body.String())
	}
	var id uuid.UUID
	for k := range store.debts {
		id = k
	}
	rec = send(s, "GET", "/api/plan/debts/"+id.String(), "", goodToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("get: %d: %s", rec.Code, rec.Body.String())
	}
	var got DebtEditDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.DueDate != "2027-03-01" {
		t.Errorf("dueDate = %q, want 2027-03-01", got.DueDate)
	}
}

// Некорректный формат даты — 400, а не 500/тихое игнорирование, и у add, и у patch.
func TestDebtDueDate_InvalidFormat_Is400(t *testing.T) {
	store := newFakeDebtStore()
	s := debtEditorServer(t, store)

	if rec := send(s, "POST", "/api/plan/debts", `{"name":"тест","totalAmount":1000,"dueDate":"not-a-date"}`, goodToken); rec.Code != http.StatusBadRequest {
		t.Errorf("add с плохой датой: %d, ждали 400", rec.Code)
	}

	id := uuid.New()
	store.debts[id] = budget.Debt{ID: id, Name: "д", TotalAmount: 1000, Status: "active"}
	if rec := send(s, "PATCH", "/api/plan/debts/"+id.String(), `{"dueDate":"not-a-date"}`, goodToken); rec.Code != http.StatusBadRequest {
		t.Errorf("patch с плохой датой: %d, ждали 400", rec.Code)
	}
}

// PATCH с dueDate действительно меняет сохранённую дату.
func TestDebtPatch_DueDate_Changes(t *testing.T) {
	store := newFakeDebtStore()
	s := debtEditorServer(t, store)
	id := uuid.New()
	store.debts[id] = budget.Debt{ID: id, Name: "д", TotalAmount: 1000, Status: "active"}

	rec := send(s, "PATCH", "/api/plan/debts/"+id.String(), `{"dueDate":"2027-06-15"}`, goodToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("%d: %s", rec.Code, rec.Body.String())
	}
	got := store.debts[id]
	if got.DueDate == nil || got.DueDate.Format("2006-01-02") != "2027-06-15" {
		t.Errorf("DueDate = %v, want 2027-06-15", got.DueDate)
	}
}

func TestDebtRepaymentRuleLifecycle(t *testing.T) {
	store := newFakeDebtStore()
	server := debtEditorServer(t, store)
	rule := uuid.New()
	viewer := &fakeRuleViewer{rows: []plan.RuleRow{
		{ID: rule.String(), Kind: plan.KindPayment, Next: dp(2027, 1, 27)},
	}}
	server.WithRuleViewer(viewer)
	body := `{"name":"Кредит","totalAmount":1000,"repaymentRuleId":"` + rule.String() + `"}`
	if rec := send(server, "POST", "/api/plan/debts", body, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized add returned %d", rec.Code)
	}
	if rec := send(server, "POST", "/api/plan/debts", body, goodToken); rec.Code != http.StatusCreated {
		t.Fatalf("linked add returned %d: %s", rec.Code, rec.Body)
	}
	if len(store.debts) != 1 {
		t.Fatalf("expected exactly one debt, got %d", len(store.debts))
	}
	var id uuid.UUID
	for key := range store.debts {
		id = key
	}
	path := "/api/plan/debts/" + id.String()
	check := func(want *uuid.UUID) {
		t.Helper()
		rec := send(server, "GET", path, "", goodToken)
		var debt DebtEditDTO
		if err := json.Unmarshal(rec.Body.Bytes(), &debt); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("get debt: %d %v", rec.Code, err)
		}
		if (want == nil) != (debt.RepaymentRuleID == nil) || want != nil && *want != *debt.RepaymentRuleID {
			t.Fatalf("expected link %v, got %v", want, debt.RepaymentRuleID)
		}
	}
	check(&rule)

	viewer.rows[0].Paused = true
	viewer.rows[0].Next = nil
	if rec := send(server, "PATCH", path, `{"name":"Переименован"}`, goodToken); rec.Code != http.StatusOK {
		t.Fatalf("unrelated edit while paused returned %d: %s", rec.Code, rec.Body)
	}
	check(&rule)
	// Форма, вернувшая текущую связь вместе с правкой, не должна упираться в паузу графика.
	if rec := send(server, "PATCH", path, `{"name":"Ещё раз","repaymentRuleId":"`+rule.String()+`"}`, goodToken); rec.Code != http.StatusOK {
		t.Fatalf("edit echoing current link while paused returned %d: %s", rec.Code, rec.Body)
	}
	check(&rule)
	if rec := send(server, "PATCH", path, `{"repaymentRuleId":""}`, goodToken); rec.Code != http.StatusOK {
		t.Fatalf("unlink while paused returned %d: %s", rec.Code, rec.Body)
	}
	check(nil)

	viewer.rows[0].Paused = false
	viewer.rows[0].Next = dp(2027, 1, 27)
	if rec := send(server, "PATCH", path, `{"repaymentRuleId":"`+rule.String()+`"}`, goodToken); rec.Code != http.StatusOK {
		t.Fatalf("relink returned %d: %s", rec.Code, rec.Body)
	}
	check(&rule)
	if rec := send(server, "DELETE", path, "", goodToken); rec.Code != http.StatusOK {
		t.Fatalf("delete returned %d: %s", rec.Code, rec.Body)
	}
	if len(viewer.rows) != 1 || viewer.rows[0].ID != rule.String() {
		t.Fatal("deleting a debt must not modify its rule")
	}
}

func TestDebtRepaymentRuleRejectsIneligibleRulesBeforeWrite(t *testing.T) {
	own := uuid.New()
	foreign := uuid.New()
	for _, tc := range []struct {
		name string
		id   string
		rows []plan.RuleRow
	}{
		{"malformed", "not-a-uuid", nil},
		{"foreign", foreign.String(), []plan.RuleRow{{ID: own.String(), Kind: plan.KindPayment, Next: dp(2027, 1, 27)}}},
		{"income", own.String(), []plan.RuleRow{{ID: own.String(), Kind: plan.KindIncome, Next: dp(2027, 1, 27)}}},
		{"paused", own.String(), []plan.RuleRow{{ID: own.String(), Kind: plan.KindPayment, Paused: true}}},
		{"expired", own.String(), []plan.RuleRow{{ID: own.String(), Kind: plan.KindPayment}}},
		{"invalid", own.String(), []plan.RuleRow{{ID: own.String(), Kind: plan.KindPayment, Invalid: true, Next: dp(2027, 1, 27)}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newFakeDebtStore()
			server := debtEditorServer(t, store).WithRuleViewer(&fakeRuleViewer{rows: tc.rows})
			body := `{"name":"Кредит","totalAmount":1000,"repaymentRuleId":"` + tc.id + `"}`
			rec := send(server, "POST", "/api/plan/debts", body, goodToken)
			if rec.Code != http.StatusBadRequest || len(store.debts) != 0 {
				t.Fatalf("expected no write and 400, got %d and %d debts", rec.Code, len(store.debts))
			}
		})
	}
}

func TestDebtRepaymentRuleConflictReturns409(t *testing.T) {
	store := newFakeDebtStore()
	store.addErr = budget.ErrDebtRepaymentRuleConflict
	rule := uuid.New()
	server := debtEditorServer(t, store).WithRuleViewer(&fakeRuleViewer{rows: []plan.RuleRow{
		{ID: rule.String(), Kind: plan.KindPayment, Next: dp(2027, 1, 27)},
	}})
	body := `{"name":"Кредит","totalAmount":1000,"repaymentRuleId":"` + rule.String() + `"}`
	if rec := send(server, "POST", "/api/plan/debts", body, goodToken); rec.Code != http.StatusConflict {
		t.Fatalf("conflicting link returned %d: %s", rec.Code, rec.Body)
	}
}

func debtsSavingsItems(t *testing.T, s *Server) []DebtSavingsItemDTO {
	t.Helper()
	rec := send(s, "GET", "/api/plan/debts-savings", "", goodToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("%d: %s", rec.Code, rec.Body.String())
	}
	var out DebtSavingsDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return out.Items
}

// Остаток с копейками: «погашено» на клиенте = total-amount, и округлённый до рубля
// total давал «Погашено −0,36 ₽» у нового долга.
func TestDebtsSavings_TotalKeepsKopecks(t *testing.T) {
	s, _ := newServer(t, &fakePlanner{})
	s.WithDebtsSavings(&fakeDebtSavingsViewer{debts: []budget.Debt{
		{Name: "Сбер", TotalAmount: 467187.36, Status: "active", Direction: "owe", Currency: "RUB"},
	}})
	items := debtsSavingsItems(t, s)
	if len(items) != 1 {
		t.Fatalf("items = %+v", items)
	}
	if items[0].Total != 467187.36 || items[0].Amount != 467187.36 || items[0].Total-items[0].Amount != 0 {
		t.Fatalf("total/amount = %v/%v, want 467187.36 both", items[0].Total, items[0].Amount)
	}
}

// Связанный график — единственный источник платежа в подписи, вместо оценки «на 5 лет».
func TestDebtsSavings_LinkedRuleDetail(t *testing.T) {
	rule := uuid.New()
	debts := []budget.Debt{{Name: "Сбер", TotalAmount: 467187.36, Status: "active", Direction: "owe", Currency: "RUB", RepaymentRuleID: &rule}}
	row := func(paused bool, next *plan.Date) plan.RuleRow {
		return plan.RuleRow{ID: rule.String(), Kind: plan.KindPayment, Paused: paused, Next: next,
			Rule: plan.Rule{N: 1, Unit: plan.UnitMonth, Amount: plan.Money{Minor: 2839350, Cur: plan.CurRUB}}}
	}
	cases := []struct {
		name   string
		viewer *fakeRuleViewer
		want   string
	}{
		{"active", &fakeRuleViewer{rows: []plan.RuleRow{row(false, dp(2026, 12, 27))}}, "платёж 28393,50 ₽ по графику · следующий 27.12"},
		{"paused", &fakeRuleViewer{rows: []plan.RuleRow{row(true, nil)}}, "платёж 28393,50 ₽ по графику · график на паузе"},
		{"ended", &fakeRuleViewer{rows: []plan.RuleRow{row(false, nil)}}, "платёж 28393,50 ₽ по графику · график закончился"},
		{"rule gone", &fakeRuleViewer{}, "оценка на 5 лет"},
		{"rules unavailable", &fakeRuleViewer{err: errors.New("db down")}, "оценка на 5 лет"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newServer(t, &fakePlanner{})
			s.WithDebtsSavings(&fakeDebtSavingsViewer{debts: debts}).WithRuleViewer(tc.viewer)
			items := debtsSavingsItems(t, s)
			if len(items) != 1 || !strings.Contains(items[0].Detail, tc.want) {
				t.Fatalf("detail = %+v, want %q", items, tc.want)
			}
			if tc.want != "оценка на 5 лет" && strings.Contains(items[0].Detail, "оценка") {
				t.Fatalf("linked debt still shows estimate: %q", items[0].Detail)
			}
		})
	}
}
