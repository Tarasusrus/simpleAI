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
	"simpleAI/internal/plan"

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
	// Total — исходная сумма долга либо целевая сумма накопления, с копейками:
	// клиент считает «погашено» как Total-Amount, и округлённый Total давал минус.
	Total float64 `json:"total"`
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
	rules := s.linkedRepaymentRules(ctx, debts)
	out := DebtSavingsDTO{Items: make([]DebtSavingsItemDTO, 0, len(debts)+len(goals))}
	for _, d := range debts {
		if d.Status != "active" || d.Direction != "owe" {
			continue
		}
		var rule *plan.RuleRow
		if d.RepaymentRuleID != nil {
			if r, ok := rules[d.RepaymentRuleID.String()]; ok {
				rule = &r
			}
		}
		out.Items = append(out.Items, debtItemDTO(d, rule, now))
	}
	for _, g := range goals {
		if g.Status != "active" {
			continue
		}
		out.Items = append(out.Items, goalItemDTO(g, now))
	}
	return out, nil
}

// linkedRepaymentRules — графики, связанные с активными долгами, по id. Подпись карточки
// без них просто вернётся к прежнему тексту, поэтому ошибка не роняет снимок, а пишется в лог.
func (s *Server) linkedRepaymentRules(ctx context.Context, debts []budget.Debt) map[string]plan.RuleRow {
	need := false
	for _, d := range debts {
		if d.RepaymentRuleID != nil && d.Status == "active" && d.Direction == "owe" {
			need = true
			break
		}
	}
	if !need || s.ruleView == nil {
		return nil
	}
	rows, err := s.ruleView.ListRules(ctx, plan.CurRUB)
	if err != nil {
		s.logger.Warn("debts/savings: linked repayment rules", "err", err)
		return nil
	}
	out := make(map[string]plan.RuleRow, len(rows))
	for _, r := range rows {
		out[r.ID] = r
	}
	return out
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
	RepaymentRuleID string   `json:"repaymentRuleId"`
	Name            string   `json:"name"`
	TotalAmount     float64  `json:"totalAmount"`
	Currency        string   `json:"currency"`
	Direction       string   `json:"direction"` // "owe" | "owed", пусто — owe
	Counterparty    string   `json:"counterparty"`
	InterestRate    *float64 `json:"interestRate"`
	MonthlyPayment  *float64 `json:"monthlyPayment"`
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
	if strings.TrimSpace(b.RepaymentRuleID) != "" {
		ruleID, ok := s.debtRepaymentRule(w, r, b.RepaymentRuleID)
		if !ok {
			return
		}
		d.RepaymentRuleID = &ruleID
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
	RepaymentRuleID *uuid.UUID `json:"repaymentRuleId,omitempty"`
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	TotalAmount     float64    `json:"totalAmount"`
	PaidAmount      float64    `json:"paidAmount"`
	Currency        string     `json:"currency"`
	Direction       string     `json:"direction"`
	Counterparty    string     `json:"counterparty"`
	InterestRate    *float64   `json:"interestRate"`
	MonthlyPayment  *float64   `json:"monthlyPayment"`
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
		InterestRate: d.InterestRate, MonthlyPayment: d.MonthlyPayment, DueDate: dueDate, RepaymentRuleID: d.RepaymentRuleID,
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
	// Missing leaves the link alone; an empty string explicitly removes it.
	RepaymentRuleID *string  `json:"repaymentRuleId"`
	Name            *string  `json:"name"`
	TotalAmount     *float64 `json:"totalAmount"`
	PaidAmount      *float64 `json:"paidAmount"`
	Currency        *string  `json:"currency"`
	Direction       *string  `json:"direction"`
	Counterparty    *string  `json:"counterparty"`
	InterestRate    *float64 `json:"interestRate"`
	MonthlyPayment  *float64 `json:"monthlyPayment"`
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
	if b.RepaymentRuleID != nil {
		// Форма может вернуть текущую связь вместе с другими полями: график на паузе или
		// закончившийся связь сохраняет, поэтому её же id не проверяем на «действующий».
		if same, ok := s.sameRepaymentRule(w, r, id, *b.RepaymentRuleID); !ok {
			return
		} else if same != nil {
			p.RepaymentRuleID = same
		} else {
			ruleID, ok := s.debtRepaymentRule(w, r, *b.RepaymentRuleID)
			if !ok {
				return
			}
			p.RepaymentRuleID = &ruleID
		}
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

// debtRepaymentRule uses the existing rule viewer, already scoped to the chats
// available to this plan. Next incorporates the series end date and skipped terms.
func (s *Server) debtRepaymentRule(w http.ResponseWriter, r *http.Request, raw string) (uuid.UUID, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return uuid.Nil, true
	}
	id, err := uuid.Parse(raw)
	if err != nil || id == uuid.Nil {
		writeError(w, http.StatusBadRequest, "Некорректный id регулярного платежа.")
		return uuid.Nil, false
	}
	if s.ruleView == nil {
		writeError(w, http.StatusServiceUnavailable, "Проверка регулярных платежей недоступна.")
		return uuid.Nil, false
	}
	rules, err := s.ruleView.ListRules(r.Context(), plan.CurRUB)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "Не удалось проверить регулярный платёж.")
		return uuid.Nil, false
	}
	for _, rule := range rules {
		if rule.ID == id.String() && rule.Kind == plan.KindPayment && !rule.Invalid && !rule.Paused && rule.Next != nil {
			return id, true
		}
	}
	writeError(w, http.StatusBadRequest, "Нужен действующий регулярный расход из этого плана.")
	return uuid.Nil, false
}

// sameRepaymentRule — id из запроса совпадает с уже сохранённой связью долга: тогда его
// и возвращает. nil — связь другая или её нет (проверять как новую).
func (s *Server) sameRepaymentRule(w http.ResponseWriter, r *http.Request, debtID uuid.UUID, raw string) (*uuid.UUID, bool) {
	ruleID, err := uuid.Parse(strings.TrimSpace(raw))
	if err != nil || ruleID == uuid.Nil {
		return nil, true
	}
	d, err := s.debtEditor.GetDebt(r.Context(), debtID)
	if err != nil {
		s.writeDebtError(w, err)
		return nil, false
	}
	if d.RepaymentRuleID != nil && *d.RepaymentRuleID == ruleID {
		return &ruleID, true
	}
	return nil, true
}

// writeDebtError переводит ошибку домена долгов в понятный ответ.
func (s *Server) writeDebtError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, budget.ErrDebtRepaymentRuleConflict):
		writeError(w, http.StatusConflict, "Платёж уже связан с долгом, недоступен или направление долга несовместимо.")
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

func debtItemDTO(d budget.Debt, rule *plan.RuleRow, now time.Time) DebtSavingsItemDTO {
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
		Amount: roundCents(d.TotalAmount - d.PaidAmount), Total: roundCents(d.TotalAmount),
		PercentDone: pct, Detail: debtDetailText(d, rule, now),
	}
}

// debtDetailText — «платёж 5 000/мес · 2.4%/мес · закрыть к мар 2027 · в срок».
// Платёж: заданный явно (MonthlyPayment) важнее всего; если его нет, но указана дата
// возврата (DueDate) — считаем платёж, нужный, чтобы закрыть долг к этой дате; если нет
// ни того ни другого, это оценка «закрыть за 5 лет» (DefaultMinPayment) — помечаем явно
// как оценку, чтобы не выглядела как платёж, который пользователь сам указал.
// Прогресс (в срок/опережение/отставание) считается только когда план зафиксирован
// (debt_fix_plan) — так же, как debt_progress в боте (budget.ExpectedBalanceAfterMonths).
//
// Связанный график (rule) — единственный источник платежа: его сумма и ближайший срок
// важнее MonthlyPayment и оценок.
func debtDetailText(d budget.Debt, rule *plan.RuleRow, now time.Time) string {
	rate := 0.0
	if d.InterestRate != nil {
		rate = *d.InterestRate
	}

	var paymentPart string
	switch {
	case rule != nil:
		paymentPart = linkedPaymentText(*rule)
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
		Amount: roundCents(g.CurrentAmount), Total: roundCents(g.TargetAmount),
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

// linkedPaymentText — «платёж 28393,50 ₽ по графику · следующий 27.12». Сумма берётся из
// самого правила в его валюте: Monthly — пересчёт в валюту показа без копеек.
func linkedPaymentText(r plan.RuleRow) string {
	amount := formatMinor(r.Rule.Amount.Minor) + " " + currencySign(string(r.Rule.Amount.Cur))
	switch {
	case r.Paused:
		return "платёж " + amount + " по графику · график на паузе"
	case r.Next == nil:
		return "платёж " + amount + " по графику · график закончился"
	default:
		return fmt.Sprintf("платёж %s по графику · следующий %02d.%02d", amount, r.Next.Day, r.Next.Month)
	}
}

func formatMinor(minor int64) string {
	sign := ""
	if minor < 0 {
		sign, minor = "-", -minor
	}
	if minor%100 == 0 {
		return fmt.Sprintf("%s%d", sign, minor/100)
	}
	return fmt.Sprintf("%s%d,%02d", sign, minor/100, minor%100)
}

func currencySign(cur string) string {
	switch cur {
	case "RUB", "":
		return "₽"
	case "THB":
		return "฿"
	case "USD":
		return "$"
	case "EUR":
		return "€"
	}
	return cur
}

func roundCents(v float64) float64 {
	return math.Round(v*100) / 100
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
