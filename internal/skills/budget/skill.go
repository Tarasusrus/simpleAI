package budgetskill

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"simpleAI/internal/analytics"
	"simpleAI/internal/botlimits"
	"simpleAI/internal/budget"
	"simpleAI/internal/categories"
	"simpleAI/internal/plugin"
	"simpleAI/internal/txedit"
)

// BudgetSkill управляет личными финансами: транзакции, сводка, цели, долги.
type BudgetSkill struct {
	store   *budget.Store
	buckets BucketConfig
	// pendingFn — источник прогноза recurring для итогов; nil — s.pendingRecurring. Поле нужно тесту, у стора нет интерфейса.
	pendingFn func(ctx context.Context, chatID int64, p budget.Period, rates map[string]float64) (pendingForecast, error)
	// shareStore — тот же store, но суженный до чтения конверта и долей.
	// Отдельным полем, чтобы тест мог подменить его падающим стором и доказать,
	// что сбой расчёта не ломает запись траты (ADR-008, задача 7/8).
	shareStore shareWarningStore
	// limits — лимиты из плана (ADR-016); при limitsFromPlan предупреждение о трате берётся из плана, а не из долей
	// конверта. nil или выключено — прежний путь.
	limits         botlimits.Reader
	limitsFromPlan bool
	limitsWriter   botlimits.Writer // запись лимитов через план (set_share_limit/clear); nil — старый путь
	// chooser выбирает категорию (ADR-012); nil — прежнее поведение: имя из запроса через
	// GetOrCreateCategory, без классификатора.
	chooser   CategoryChooser
	proposals ProposalSink
	// categoryNames даёт имена назначаемых категорий расходов для схемы инструмента (ADR-012 §2);
	// nil — запасной список в коде. Ответ кэшируется на categoryTTL.
	categoryNames func(ctx context.Context) ([]string, error)
	catMu         sync.Mutex
	catCache      []string
	catCacheUntil time.Time
	catRetryAt    time.Time // после сбоя БД не ходим в неё до этого момента
	now           func() time.Time
}

// categoryTTL — как долго схема помнит список категорий из БД. Короткий срок нужен, чтобы новая
// категория появилась в подсказке модели без перезапуска; длинный — чтобы не ходить в БД на каждый
// запрос списка инструментов.
const categoryTTL = 5 * time.Minute

// categoryRetry — пауза после сбоя чтения списка: без неё каждый запрос схемы ждал бы таймаут БД.
const categoryRetry = 30 * time.Second

// fallbackExpenseCategories — список, если БД недоступна или провайдера имён нет.
var fallbackExpenseCategories = []string{"Продукты", "Рестораны", "Транспорт", "Жильё", "Здоровье", "Красота", "Развлечения", "Подписки", "Одежда", "Переводы", "Прочее"}

// WithCategoryNames подключает источник имён категорий для схемы инструмента.
func (s *BudgetSkill) WithCategoryNames(f func(ctx context.Context) ([]string, error)) *BudgetSkill {
	s.categoryNames = f
	return s
}

// expenseCategoryNames — имена из БД (с кэшем) либо запасной список. Сбой БД не ломает схему.
func (s *BudgetSkill) expenseCategoryNames() []string {
	if s.categoryNames == nil {
		return fallbackExpenseCategories
	}
	now := time.Now
	if s.now != nil {
		now = s.now
	}
	s.catMu.Lock()
	defer s.catMu.Unlock()
	if len(s.catCache) > 0 && now().Before(s.catCacheUntil) {
		return s.catCache
	}
	if now().Before(s.catRetryAt) {
		return s.staleOrFallback()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	names, err := s.categoryNames(ctx)
	if err != nil || len(names) == 0 {
		if err != nil {
			slog.Warn("category names for tool schema unavailable, using fallback", "err", err)
		}
		s.catRetryAt = now().Add(categoryRetry)
		return s.staleOrFallback()
	}
	s.catCache, s.catCacheUntil = names, now().Add(categoryTTL)
	return names
}

// staleOrFallback — последний удачный список из БД лучше запасного. Вызывать под catMu.
func (s *BudgetSkill) staleOrFallback() []string {
	if len(s.catCache) > 0 {
		return s.catCache
	}
	return fallbackExpenseCategories
}

// categoryFieldDescription — описание поля category для модели. Главное правило (ADR-012 §3):
// категорию называет только пользователь; иначе поле пустое, а система определяет её по описанию.
func categoryFieldDescription(expense []string) string {
	return "Category the USER NAMED in their message. Pass it ONLY when the user explicitly named a category " +
		"('запиши в транспорт', 'категория развлечения', 'на еду' as the category itself) — pass it as-is. " +
		"If the user only described what they bought or paid for ('поход в кафе', 'Пятёрочка', 'такси домой'), " +
		"LEAVE category EMPTY and put the text into description: the system picks the category from the description. " +
		"Never guess a category and never use 'прочее' as a guess. " +
		"Existing expense categories: " + strings.Join(expense, ", ") + ". " +
		"Income categories: зарплата, фриланс, прочее. " +
		"A category that does not exist yet is created only when the user explicitly named it."
}

// CategoryChooser — то, что навык берёт у модуля категорий (реализует *categories.Chooser).
type CategoryChooser interface {
	Choose(ctx context.Context, in categories.ChooseInput) (categories.Choice, error)
}

// ProposalSink принимает то, что бот не смог определить (реализует *categories.Store).
type ProposalSink interface {
	AddProposal(ctx context.Context, p categories.Proposal, transactionID uuid.UUID) error
}

// WithCategoryChooser подключает выбор категории с памятью описаний и классификатором.
func (s *BudgetSkill) WithCategoryChooser(ch CategoryChooser, sink ProposalSink) *BudgetSkill {
	s.chooser, s.proposals = ch, sink
	return s
}

// NewBudgetSkill создаёт BudgetSkill с дефолтной конфигурацией корзин.
func NewBudgetSkill(store *budget.Store) *BudgetSkill {
	s := &BudgetSkill{store: store, buckets: defaultBuckets()}
	// Присваивать интерфейсное поле безусловно нельзя: nil-указатель, положенный
	// в интерфейс, даёт typed nil — сравнение `shareStore == nil` становится
	// false, и guard в shareOverspendWarning пропускает вызов по nil-стору
	// (паника вместо тихого пропуска). Так вызывают evals/cmd/routing.
	if store != nil {
		s.shareStore = store
	}
	return s
}

// WithBuckets заменяет конфигурацию корзин. Возвращает ошибку если config невалиден.
func (s *BudgetSkill) WithBuckets(cfg BucketConfig) (*BudgetSkill, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	s.buckets = cfg
	return s, nil
}

// Manifest возвращает описание скилла для registry и LLM.
func (s *BudgetSkill) Manifest() plugin.Manifest {
	return plugin.Manifest{
		ID:          "budget",
		DirectReply: true,
		Name:        "Budget Tracker",
		Description: "Personal finance TRACKER: record COMPLETED expenses/income (past tense: 'купил', 'потратил', 'заплатил', 'получил'), get spending summaries, manage savings goals, debts, and recurring payments. " +
			"Use when user RECORDS a transaction or asks to SHOW data (summary, list, forecast, debt status). " +
			"action='summary' shows aggregate totals for a period. Pass transaction_type='income' when user asks ONLY about income ('покажи доходы за <период>', 'сколько я заработал'); pass transaction_type='expense' when user asks ONLY about expenses ('покажи траты / расходы за <период>'); omit transaction_type for a general overview ('итоги за <период>', 'сводка'). " +
			"action='analytics' returns 12 calendar months of journal totals in minor units by currency and category without bank balances. action='list_transactions' shows individual transaction entries; pass transaction_type='income' or 'expense' when the user explicitly asks to LIST income or expense entries ('перечисли все доходы за апрель'). " +
			"Do NOT use for purchase advice / affordability questions / planning a future purchase ('планирую купить', 'хочу купить', 'стоит ли', 'можем ли позволить', 'хватит ли денег') — use the advisor skill for those. " +
			"Do NOT use for free-form spending analysis / anomalies / trends / savings advice ('проанализируй траты', 'найди аномалии', 'обзор трат', 'дай советы по экономии') — use advisor.analyze. " +
			"action='add_planned_expense' records a FUTURE planned one-off expense the user wants to set aside ('запланируй трату X на Y', 'будет трата X', 'отложи X на Z', 'плановая трата X') — it is NOT a completed transaction. " +
			"action='set_share_limit' CORRECTS the LIMIT of a category (a limit on the plan window; people also call it an envelope limit) by hand ('на еду хватит 15000', 'на транспорт закладывай 5000', 'лимит на развлечения 3000', 'ставь на еду 15000') — pass name=<категория>, amount, currency. " +
			"It is NOT a transaction: nothing was spent, the user is fixing the PLAN. The limit repeats every plan window until removed. " +
			"action='clear_share_limit' REMOVES that manual limit ('убери лимит на еду', 'сними лимит с транспорта', 'считай лимит на еду сам') — the category has no limit any more; pass name=<категория>. " +
			"action='set_rate' SETS the ฿→₽ EXCHANGE RATE by hand ('курс 2,7', 'ставь курс 2.65', 'курс бата 2,7') — pass amount=<rate>. " +
			"It is NOT a transaction and NOT a limit: the number is rubles per one baht, not money spent or planned. " +
			"action='clear_rate' returns to the automatic rate ('курс авто', 'верни автоматический курс', 'бери курс сам'). " +
			"action='rate_status' answers 'какой сейчас курс', 'по какому курсу считаешь'. " +
			"action='debt_plan' COMPUTES a payoff plan/scenarios for a debt — 'покажи план по долгу', 'сколько платить чтобы закрыть долг быстрее', 'план по всем долгам'. Pass name=<долг> for one debt (shows min/max payment scenarios); omit name for a portfolio plan across all debts (shows avalanche AND snowball). Read-only, does not change the debt row. Разграничение с debt_status: debt_status показывает ТЕКУЩЕЕ состояние (сколько уже выплачено), debt_plan — план/прогноз на будущее. " +
			"action='debt_fix_plan' FIXES a chosen monthly payment as the official plan for a debt ('зафиксируй план <сумма> на <долг>', 'буду платить <сумма> по <долг>') — pass name=<долг>, monthly=<сумма>. Overwrites any previous plan for that debt. " +
			"action='debt_progress' compares actual debt payoff against the fixed plan ('опережаю ли я план по долгам', 'как у меня дела с долгом <имя>') — pass name=<долг> for one, omit for all debts with a fixed plan. " +
			"Use budget.summary for plain numerical totals only.",
		Version: "1.0.0",
		InputSchema: &plugin.Schema{
			Name:    "BudgetInput",
			Version: "1.0.0",
			JSON: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action": map[string]any{
						"type":        "string",
						"description": "Action to perform: add_expense, add_income, summary, analytics, list_transactions, edit_transaction, add_goal, update_goal, goal_status, add_debt, pay_debt, debt_status, debt_plan, debt_fix_plan, debt_progress, set_reminder, get_reminder, add_recurring, list_recurring, disable_recurring, forecast, add_planned_expense, set_share_limit, clear_share_limit, set_rate, clear_rate, rate_status",
					},
					"amount": map[string]any{
						"type":        "number",
						"description": "Transaction amount (positive number)",
					},
					"category": map[string]any{
						"type":        "string",
						"description": categoryFieldDescription(s.expenseCategoryNames()),
					},
					"description": map[string]any{
						"type":        "string",
						"description": "Transaction description or note. For category='прочее' always fill from the user's message text (item or service name).",
					},
					"period": map[string]any{
						"type":        "string",
						"description": "Period for summary/list_transactions: 'month' (current month, default) or 'YYYY-MM' (specific month). Do NOT use for a specific day — use the 'date' field instead.",
					},
					"name": map[string]any{
						"type":        "string",
						"description": "Name of a savings goal, debt, or recurring payment. For set_share_limit / clear_share_limit — the name of the category envelope whose limit is corrected ('еда', 'транспорт', 'развлечения').",
					},
					"target_amount": map[string]any{
						"type":        "number",
						"description": "Target amount for a savings goal",
					},
					"deadline": map[string]any{
						"type":        "string",
						"description": "Goal deadline in YYYY-MM-DD format",
					},
					"goal_id": map[string]any{
						"type":        "string",
						"description": "UUID of the savings goal to top up (used in update_goal)",
					},
					"debt_id": map[string]any{
						"type":        "string",
						"description": "UUID of the debt to pay (used in pay_debt)",
					},
					"total": map[string]any{
						"type":        "number",
						"description": "Total debt amount",
					},
					"monthly": map[string]any{
						"type":        "number",
						"description": "Monthly payment amount for a debt (add_debt: initial fact payment; debt_fix_plan: the payment to fix as the plan)",
					},
					"interest_rate": map[string]any{
						"type":        "number",
						"description": "Monthly interest rate of a debt, 0..1 (e.g. 0.024 for 2.4%/month). Used in add_debt. Omit if unknown — treated as 0 in calculations.",
					},
					"min_payment": map[string]any{
						"type":        "number",
						"description": "Minimum monthly payment scenario for debt_plan (single debt_name). Omit to use the debt's default minimum (its interest accrual or a 5-year payoff).",
					},
					"max_payment": map[string]any{
						"type":        "number",
						"description": "Maximum monthly payment scenario for debt_plan, or the total free cashflow for a portfolio plan (no debt_name). Omit to auto-compute from income/expense forecast.",
					},
					"counterparty": map[string]any{
						"type":        "string",
						"description": "Who owes whom (person or organization name)",
					},
					"direction": map[string]any{
						"type":        "string",
						"description": "'owe' — I owe someone, 'owed' — someone owes me",
					},
					"currency": map[string]any{
						"type":        "string",
						"description": "Currency of the AMOUNT in the message: THB (default — Thai baht), RUB, USD, EUR, etc. (ISO 4217). If the user did NOT name a currency ('кафе 405', 'на еду хватит 5000'), leave this field EMPTY — the system uses THB. Pass RUB only when roubles are named ('405 рублей', '₽'), THB when baht are named ('бат', '฿').",
					},
					"display_currency": map[string]any{
						"type":        "string",
						"description": "Currency to SHOW envelopes in: THB (default, 'в батах') or RUB ('разложи и покажи в рублях', 'покажи конверты в рублях'). Affects only the printed answer, never the stored amounts. Not the same as currency, which describes the amount in the message.",
					},
					"transaction_id": map[string]any{
						"type":        "string",
						"description": "Short transaction ID (first 8 characters from list) for edit_transaction. IMPORTANT: before calling edit_transaction always show the found transaction and proposed changes to the user and wait for confirmation.",
					},
					"keyword": map[string]any{
						"type":        "string",
						"description": "Keyword to search transactions by description (used in list_transactions)",
					},
					"date": map[string]any{
						"type":        "string",
						"description": "Specific date in YYYY-MM-DD or DD.MM.YYYY format. For add_expense, add_income, edit_transaction — the operation date. For list_transactions — filter by a specific day (e.g. 'March 8' → '2026-03-08'). Always use 'date' for a specific day, never 'period'.",
					},
					"date_from": map[string]any{
						"type":        "string",
						"description": "Start of an arbitrary date range for list_transactions (YYYY-MM-DD or DD.MM.YYYY). Use together with date_from/date_to when the user asks for a custom range like '1–10 апреля' or 'с 5 по 20 марта'. Do NOT use 'period' for custom ranges. Inclusive.",
					},
					"date_to": map[string]any{
						"type":        "string",
						"description": "End of an arbitrary date range for list_transactions (YYYY-MM-DD or DD.MM.YYYY). Pair with date_from. Inclusive.",
					},
					"reminder_enabled": map[string]any{
						"type":        "boolean",
						"description": "Enable (true) or disable (false) daily reminder. Used in set_reminder.",
					},
					"reminder_hour": map[string]any{
						"type":        "integer",
						"description": "Hour to send the daily reminder (0–23). Used in set_reminder.",
					},
					"reminder_minute": map[string]any{
						"type":        "integer",
						"description": "Minute to send the daily reminder (0–59), default 0. Used in set_reminder.",
					},
					"reminder_timezone": map[string]any{
						"type":        "string",
						"description": "User's timezone in IANA format (e.g. Asia/Bangkok, Europe/Moscow). Used in set_reminder.",
					},
					"recurring_id": map[string]any{
						"type":        "string",
						"description": "Short recurring payment ID (first 8 characters from list_recurring output). Used in disable_recurring.",
					},
					"day_of_month": map[string]any{
						"type":        "integer",
						"description": "Day of month (1–31) for monthly recurring payment. Used in add_recurring.",
					},
					"transaction_type": map[string]any{
						"type":        "string",
						"description": "Transaction type filter. For add_recurring: 'expense' (default) or 'income' (e.g. monthly salary). For list_transactions: pass 'income' to list ONLY income transactions, 'expense' to list ONLY expenses; omit to list all. Use when user explicitly asks to LIST income/expense entries (e.g. 'перечисли все доходы за апрель').",
					},
					"months": map[string]any{
						"type":        "integer",
						"description": "Number of past months to use for forecast calculation (default: all available). Used in forecast action.",
					},
				},
				"required": []string{"action"},
			},
		},
	}
}

// budgetInput — входные данные от LLM.
type budgetInput struct {
	Action       string  `json:"action"`
	Amount       float64 `json:"amount,omitempty"`
	Category     string  `json:"category,omitempty"`
	Description  string  `json:"description,omitempty"`
	Period       string  `json:"period,omitempty"`
	Name         string  `json:"name,omitempty"`
	TargetAmount float64 `json:"target_amount,omitempty"`
	Deadline     string  `json:"deadline,omitempty"`
	GoalID       string  `json:"goal_id,omitempty"`
	DebtID       string  `json:"debt_id,omitempty"`
	Total        float64 `json:"total,omitempty"`
	Monthly      float64 `json:"monthly,omitempty"`
	Counterparty string  `json:"counterparty,omitempty"`
	Direction    string  `json:"direction,omitempty"`
	Currency     string  `json:"currency,omitempty"`
	// DisplayCurrency — валюта ПОКАЗА конвертов (THB по умолчанию). Хранение
	// долей не трогает: allocated/carried_in всегда в THB (ADR-008 §7).
	DisplayCurrency  string `json:"display_currency,omitempty"`
	TransactionID    string `json:"transaction_id,omitempty"`
	Keyword          string `json:"keyword,omitempty"`
	Date             string `json:"date,omitempty"`
	DateFrom         string `json:"date_from,omitempty"`
	DateTo           string `json:"date_to,omitempty"`
	ReminderEnabled  *bool  `json:"reminder_enabled,omitempty"`
	ReminderHour     *int   `json:"reminder_hour,omitempty"`
	ReminderMinute   *int   `json:"reminder_minute,omitempty"`
	ReminderTimezone string `json:"reminder_timezone,omitempty"`
	RecurringID      string `json:"recurring_id,omitempty"`
	DayOfMonth       *int   `json:"day_of_month,omitempty"`
	TransactionType  string `json:"transaction_type,omitempty"`
	Months           int    `json:"months,omitempty"`
	// InterestRate — месячная ставка долга (0..1), используется в add_debt/debt_plan/debt_fix_plan.
	InterestRate *float64 `json:"interest_rate,omitempty"`
	MinPayment   float64  `json:"min_payment,omitempty"`
	MaxPayment   float64  `json:"max_payment,omitempty"`
}

// Run выполняет действие и возвращает текстовый ответ.
func (s *BudgetSkill) Run(ctx context.Context, input string) (string, error) {
	var req budgetInput
	if err := json.Unmarshal([]byte(input), &req); err != nil {
		return "", fmt.Errorf("invalid input: %w", err)
	}

	slog.Default().InfoContext(ctx, "budget action",
		"action", req.Action,
		"amount", req.Amount,
		"category", req.Category,
		"date", req.Date,
		"period", req.Period,
		"keyword", req.Keyword,
	)

	switch req.Action {
	case "add_expense":
		return s.addTransaction(ctx, req, "expense")
	case "add_income":
		return s.addTransaction(ctx, req, "income")
	case "summary":
		return s.summary(ctx, req)
	case "analytics":
		if s.store == nil {
			return "", fmt.Errorf("journal unavailable")
		}
		report, err := analytics.Build(ctx, txedit.NewService(s.store, nil), analytics.Today(), false)
		if err != nil {
			return "", err
		}
		data, err := json.Marshal(report)
		return string(data), err
	case "list_transactions":
		return s.listTransactions(ctx, req)
	case "edit_transaction":
		return s.editTransaction(ctx, req)
	case "add_goal":
		return s.addGoal(ctx, req)
	case "update_goal":
		return s.updateGoal(ctx, req)
	case "goal_status":
		return s.goalStatus(ctx)
	case "add_debt":
		return s.addDebt(ctx, req)
	case "pay_debt":
		return s.payDebt(ctx, req)
	case "debt_status":
		return s.debtStatus(ctx)
	case "debt_plan":
		return s.debtPlan(ctx, req)
	case "debt_fix_plan":
		return s.debtFixPlan(ctx, req)
	case "debt_progress":
		return s.debtProgress(ctx, req)
	case "set_reminder":
		return s.setReminder(ctx, req)
	case "get_reminder":
		return s.getReminder(ctx)
	case "add_recurring":
		return s.addRecurring(ctx, req)
	case "list_recurring":
		return s.listRecurring(ctx)
	case "disable_recurring":
		return s.disableRecurring(ctx, req)
	case "forecast":
		return s.forecastAction(ctx, req)
	case "add_planned_expense":
		return s.addPlannedExpense(ctx, req)
	case "start_envelope":
		return s.startEnvelope(ctx, req)
	case "set_share_limit":
		return s.setShareLimit(ctx, req)
	case "clear_share_limit":
		return s.clearShareLimit(ctx, req)
	case "set_rate":
		return s.setRate(ctx, req)
	case "clear_rate":
		return s.clearRate(ctx)
	case "rate_status":
		return s.rateStatus(ctx)
	default:
		return "", fmt.Errorf("unknown action: %s", req.Action)
	}
}
