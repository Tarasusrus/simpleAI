package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"simpleAI/internal/budget"

	"github.com/google/uuid"
)

// Карточка «Долги и сбережения» на главном экране (окно): активные долги и активные
// цели накоплений с прогресс-баром каждый. Показ/скрытие на главном — чисто клиентская
// настройка (localStorage), сервер всегда отдаёт данные.
//
// Редактирование (CRUD) пока только для долгов: добавить/изменить/удалить через
// /api/plan/debts — цели накоплений в этой карточке по-прежнему только для чтения.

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

// DebtEditor — то, что вебу нужно от budget.Store, чтобы добавлять/менять/удалять
// долги (ISP, отдельно от чтения — DebtSavingsViewer).
type DebtEditor interface {
	GetDebt(ctx context.Context, id uuid.UUID) (*budget.Debt, error)
	AddDebt(ctx context.Context, d budget.Debt) error
	PatchDebt(ctx context.Context, id uuid.UUID, p budget.DebtPatch) (*budget.Debt, error)
	DeleteDebt(ctx context.Context, id uuid.UUID) error
}

// WithDebtEditor подключает добавление/правку/удаление долгов. Без него маршруты
// POST/PATCH/DELETE /api/plan/debts(/{id}) отвечают 404; список (GET .../debts-savings)
// продолжает работать через DebtSavingsViewer независимо от этого.
func (s *Server) WithDebtEditor(e DebtEditor) *Server {
	s.debtEditor = e
	return s
}

// DebtSavingsItemDTO — одна строка карточки: долг ИЛИ цель накопления.
type DebtSavingsItemDTO struct {
	// ID — только у долгов (пусто у цели накопления): нужен для изменить/удалить.
	ID   string `json:"id"`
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

// DebtSavingsDTO — ответ GET /api/plan/debts-savings (и любой команды ниже — отдают
// свежий список тем же способом, каким это делают команды /api/plan/* окна).
type DebtSavingsDTO struct {
	Items []DebtSavingsItemDTO `json:"items"`
}

// debtsSavingsSnapshot строит DebtSavingsDTO по текущим данным — общая точка и для
// простого GET, и для ответа каждой команды добавить/изменить/удалить.
func (s *Server) debtsSavingsSnapshot(ctx context.Context) (DebtSavingsDTO, error) {
	debts, err := s.debtsSavings.ListDebts(ctx)
	if err != nil {
		return DebtSavingsDTO{}, fmt.Errorf("list debts: %w", err)
	}
	goals, err := s.debtsSavings.ListGoals(ctx)
	if err != nil {
		return DebtSavingsDTO{}, fmt.Errorf("list goals: %w", err)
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
	return out, nil
}

// respondDebtsSavings отдаёт свежий снимок карточки с заданным статусом (200 у списка
// и правки, 201 у добавления) — тот же приём, что respondView у команд окна.
func (s *Server) respondDebtsSavings(w http.ResponseWriter, r *http.Request, status int) {
	out, err := s.debtsSavingsSnapshot(r.Context())
	if err != nil {
		s.logger.Error("debts/savings: snapshot", "err", err)
		writeError(w, http.StatusInternalServerError, "Не удалось обновить список.")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(out) //nolint:errcheck // клиент мог уйти
}

func (s *Server) handleDebtsSavings(w http.ResponseWriter, r *http.Request) {
	if s.debtsSavings == nil {
		writeError(w, http.StatusNotFound, "Карточка «Долги и сбережения» не включена.")
		return
	}
	s.respondDebtsSavings(w, r, http.StatusOK)
}

// debtAddBody — тело POST /api/plan/debts. Нужны только name и totalAmount (как у
// add_debt в боте) — остальное необязательно, чтобы добавить долг можно было
// «легко и непринуждённо», без заполнения всех полей сразу.
type debtAddBody struct {
	Name           string   `json:"name"`
	TotalAmount    float64  `json:"totalAmount"`
	Currency       string   `json:"currency"`
	Direction      string   `json:"direction"` // "owe" | "owed", пусто — owe
	Counterparty   string   `json:"counterparty"`
	InterestRate   *float64 `json:"interestRate"`
	MonthlyPayment *float64 `json:"monthlyPayment"`
	// DueDate — дата возврата долга, "YYYY-MM-DD"; пусто — не указана.
	DueDate string `json:"dueDate"`
}

// handleDebtAdd: POST /api/plan/debts — добавить долг.
func (s *Server) handleDebtAdd(w http.ResponseWriter, r *http.Request) {
	if s.debtEditor == nil {
		writeError(w, http.StatusNotFound, "Управление долгами не включено.")
		return
	}
	var b debtAddBody
	if !decode(w, r, &b) {
		return
	}
	name := strings.TrimSpace(b.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "Нужно название долга.")
		return
	}
	if b.TotalAmount <= 0 {
		writeError(w, http.StatusBadRequest, "Сумма долга должна быть больше нуля.")
		return
	}
	dueDate, ok := parseDueDate(b.DueDate)
	if !ok {
		writeError(w, http.StatusBadRequest, "Дата возврата: укажи в формате ГГГГ-ММ-ДД.")
		return
	}
	d := budget.Debt{
		Name: name, TotalAmount: b.TotalAmount,
		Currency:       strings.ToUpper(strings.TrimSpace(b.Currency)),
		Direction:      strings.TrimSpace(b.Direction),
		Counterparty:   strings.TrimSpace(b.Counterparty),
		InterestRate:   b.InterestRate,
		MonthlyPayment: b.MonthlyPayment,
		DueDate:        dueDate,
	}
	if d.Direction == "" {
		d.Direction = "owe"
	}
	if err := s.debtEditor.AddDebt(r.Context(), d); err != nil {
		s.writeDebtError(w, err)
		return
	}
	s.logger.Info("plan web command", "command", "debt_add", "added_by", "web")
	s.respondDebtsSavings(w, r, http.StatusCreated)
}

// DebtEditDTO — долг для формы «изменить»: исходные поля, не отображаемые проекции
// (в отличие от DebtSavingsItemDTO, где Amount/Total/PercentDone уже посчитаны).
type DebtEditDTO struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	TotalAmount    float64  `json:"totalAmount"`
	PaidAmount     float64  `json:"paidAmount"`
	Currency       string   `json:"currency"`
	Direction      string   `json:"direction"`
	Counterparty   string   `json:"counterparty"`
	InterestRate   *float64 `json:"interestRate"`
	MonthlyPayment *float64 `json:"monthlyPayment"`
	// DueDate — "YYYY-MM-DD", пусто — не указана.
	DueDate string `json:"dueDate"`
}

func debtEditDTO(d budget.Debt) DebtEditDTO {
	dueDate := ""
	if d.DueDate != nil {
		dueDate = d.DueDate.Format("2006-01-02")
	}
	return DebtEditDTO{
		ID: d.ID.String(), Name: d.Name, TotalAmount: d.TotalAmount, PaidAmount: d.PaidAmount,
		Currency: d.Currency, Direction: d.Direction, Counterparty: d.Counterparty,
		InterestRate: d.InterestRate, MonthlyPayment: d.MonthlyPayment, DueDate: dueDate,
	}
}

// parseDueDate разбирает дату возврата долга из формы ("YYYY-MM-DD"). Пустая строка —
// «не указана/не менять» (nil, ok=true); некорректный формат — ok=false.
func parseDueDate(s string) (*time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, true
	}
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return nil, false
	}
	return &t, true
}

// handleDebtGet: GET /api/plan/debts/{id} — долг для формы «изменить».
func (s *Server) handleDebtGet(w http.ResponseWriter, r *http.Request) {
	if s.debtEditor == nil {
		writeError(w, http.StatusNotFound, "Управление долгами не включено.")
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Некорректный id долга.")
		return
	}
	d, err := s.debtEditor.GetDebt(r.Context(), id)
	if err != nil {
		s.writeDebtError(w, err)
		return
	}
	writeJSON(w, debtEditDTO(*d))
}

// debtPatchBody — тело PATCH /api/plan/debts/{id}. Любое поле необязательно: нет
// поля — не меняем (как у TransactionPatch/DebtPatch). totalAmount и paidAmount —
// это и есть «увеличить/уменьшить/скорректировать»: шлём новое значение целиком.
type debtPatchBody struct {
	Name           *string  `json:"name"`
	TotalAmount    *float64 `json:"totalAmount"`
	PaidAmount     *float64 `json:"paidAmount"`
	Currency       *string  `json:"currency"`
	Direction      *string  `json:"direction"`
	Counterparty   *string  `json:"counterparty"`
	InterestRate   *float64 `json:"interestRate"`
	MonthlyPayment *float64 `json:"monthlyPayment"`
	// DueDate — nil: не менять; указатель на "YYYY-MM-DD": установить эту дату.
	// Указатель на "" пока не очищает дату (нет сигнала «очистить» в PatchDebt) —
	// как и у InterestRate/MonthlyPayment.
	DueDate *string `json:"dueDate"`
}

// patch переводит тело запроса в budget.DebtPatch. Возвращает ok=false, если dueDate
// задан, но не парсится как "YYYY-MM-DD" — вызывающий код должен ответить 400.
func (b debtPatchBody) patch() (budget.DebtPatch, bool) {
	p := budget.DebtPatch{
		TotalAmount: b.TotalAmount, PaidAmount: b.PaidAmount, Counterparty: b.Counterparty,
		InterestRate: b.InterestRate, MonthlyPayment: b.MonthlyPayment,
	}
	if b.Name != nil {
		p.Name = strings.TrimSpace(*b.Name)
	}
	if b.Currency != nil {
		p.Currency = strings.ToUpper(strings.TrimSpace(*b.Currency))
	}
	if b.Direction != nil {
		p.Direction = strings.TrimSpace(*b.Direction)
	}
	if b.DueDate != nil && strings.TrimSpace(*b.DueDate) != "" {
		dueDate, ok := parseDueDate(*b.DueDate)
		if !ok {
			return p, false
		}
		p.DueDate = dueDate
	}
	return p, true
}

// handleDebtPatch: PATCH /api/plan/debts/{id} — изменить/скорректировать долг.
func (s *Server) handleDebtPatch(w http.ResponseWriter, r *http.Request) {
	if s.debtEditor == nil {
		writeError(w, http.StatusNotFound, "Управление долгами не включено.")
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Некорректный id долга.")
		return
	}
	var b debtPatchBody
	if !decode(w, r, &b) {
		return
	}
	p, ok := b.patch()
	if !ok {
		writeError(w, http.StatusBadRequest, "Дата возврата: укажи в формате ГГГГ-ММ-ДД.")
		return
	}
	if _, err := s.debtEditor.PatchDebt(r.Context(), id, p); err != nil {
		s.writeDebtError(w, err)
		return
	}
	s.logger.Info("plan web command", "command", "debt_edit", "id", id, "added_by", "web")
	s.respondDebtsSavings(w, r, http.StatusOK)
}

// handleDebtDelete: DELETE /api/plan/debts/{id} — удалить долг.
func (s *Server) handleDebtDelete(w http.ResponseWriter, r *http.Request) {
	if s.debtEditor == nil {
		writeError(w, http.StatusNotFound, "Управление долгами не включено.")
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Некорректный id долга.")
		return
	}
	if err := s.debtEditor.DeleteDebt(r.Context(), id); err != nil {
		s.writeDebtError(w, err)
		return
	}
	s.logger.Info("plan web command", "command", "debt_delete", "id", id, "added_by", "web")
	s.respondDebtsSavings(w, r, http.StatusOK)
}

// writeDebtError переводит ошибку домена долгов в понятный ответ.
func (s *Server) writeDebtError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, budget.ErrDebtNotFound):
		writeError(w, http.StatusNotFound, "Долг не найден.")
	case errors.Is(err, budget.ErrInvalidInterestRate):
		writeError(w, http.StatusBadRequest, "Ставка должна быть от 0 до 1 (например 0.024 для 2.4% в месяц).")
	case errors.Is(err, budget.ErrInvalidDirection):
		writeError(w, http.StatusBadRequest, "Направление: «owe» (я должен) или «owed» (мне должны).")
	case errors.Is(err, budget.ErrDebtAmountInvalid):
		writeError(w, http.StatusBadRequest, "Сумма долга должна быть больше нуля, выплачено — не больше суммы долга и не меньше нуля.")
	case errors.Is(err, budget.ErrDebtPatchEmpty):
		writeError(w, http.StatusBadRequest, "Нужно хотя бы одно поле для изменения.")
	default:
		s.logger.Error("debts/savings: command", "err", err)
		writeError(w, http.StatusInternalServerError, "Не удалось сохранить. Попробуй ещё раз.")
	}
}

func (s *Server) registerDebtsSavingsRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/plan/debts-savings", s.auth(http.HandlerFunc(s.handleDebtsSavings)))
	mux.Handle("POST /api/plan/debts", s.auth(http.HandlerFunc(s.handleDebtAdd)))
	mux.Handle("GET /api/plan/debts/{id}", s.auth(http.HandlerFunc(s.handleDebtGet)))
	mux.Handle("PATCH /api/plan/debts/{id}", s.auth(http.HandlerFunc(s.handleDebtPatch)))
	mux.Handle("DELETE /api/plan/debts/{id}", s.auth(http.HandlerFunc(s.handleDebtDelete)))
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
		ID: d.ID.String(), Kind: "debt", Icon: "💳", Name: d.Name, Currency: currency,
		Amount: d.TotalAmount - d.PaidAmount, Total: int(math.Round(d.TotalAmount)),
		PercentDone: pct, Detail: debtDetailText(d, now),
	}
}

// debtDetailText — «платёж 5 000/мес · 2.4%/мес · закрыть к мар 2027 · в срок».
// Платёж: заданный явно (MonthlyPayment) важнее всего; если его нет, но указана дата
// возврата (DueDate) — считаем платёж, нужный, чтобы закрыть долг к этой дате; если нет
// ни того ни другого, это оценка «закрыть за 5 лет» (DefaultMinPayment) — помечаем явно
// как оценку, чтобы не выглядела как платёж, который пользователь сам указал.
// Прогресс (в срок/опережение/отставание) считается только когда план зафиксирован
// (debt_fix_plan) — так же, как debt_progress в боте (budget.ExpectedBalanceAfterMonths).
func debtDetailText(d budget.Debt, now time.Time) string {
	rate := 0.0
	if d.InterestRate != nil {
		rate = *d.InterestRate
	}

	var paymentPart string
	switch {
	case d.MonthlyPayment != nil && *d.MonthlyPayment > 0:
		paymentPart = fmt.Sprintf("платёж %s/мес", formatAmount(*d.MonthlyPayment))
	case d.DueDate != nil:
		months := budget.WholeMonthsBetween(now, *d.DueDate)
		if months < 1 {
			months = 1
		}
		balance := d.TotalAmount - d.PaidAmount
		paymentPart = fmt.Sprintf("платёж ~%s/мес к %s", formatAmount(balance/float64(months)), ruMonthYear(*d.DueDate))
	default:
		paymentPart = fmt.Sprintf("платёж ~%s/мес (оценка на 5 лет, дата не указана)", formatAmount(budget.DefaultMinPayment(d)))
	}

	parts := []string{paymentPart}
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
		ID: g.ID.String(), Kind: "savings", Icon: "🎯", Name: g.Name, Currency: "RUB",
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
