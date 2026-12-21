package plan

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// lookbackDays — на сколько дней назад разворачиваются сроки правил без факта.
// Дальше ждать «пришло» или воркера смысла нет; число то же, что у догона воркера.
const lookbackDays = 62

// horizonMonths — сколько месяцев вперёд видит «позже» (m0..m5).
const horizonMonths = 6

// ErrInvariant — итог расчёта не сходится с его слагаемыми. Это ошибка кода, а не
// данных: экран не должен показывать число, которому нельзя верить (C28).
var ErrInvariant = errors.New("plan: итог не сходится со слагаемыми")

// Clock отдаёт «сегодня» — календарный день в зоне плана. Один источник для
// экрана, бота и воркера; домен часов не читает.
type Clock func() Date

// Meta — служебные сведения к расчёту.
type Meta struct {
	Today       Date
	RatesManual bool
	HasRate     bool
	// RubPerThbMicro — действующий курс бата, 0 если курса нет.
	RubPerThbMicro int64
	// LastEnd — конец последнего окна, когда оно закончилось, а нового нет (State=ended
	// без окна в View). Иначе nil.
	LastEnd *Date
	// Skipped — записи, не вошедшие в план (чужая валюта, поступление без даты).
	Skipped int
}

// Result — расчёт окна вместе со служебными сведениями.
type Result struct {
	View View
	Meta Meta
}

// Service — единственная точка входа для экрана и бота: читает данные, разворачивает
// повторы, считает окно. Ни веб, ни Telegram «можно тратить» сами не считают.
type Service struct {
	reader Reader
	writer Writer        // nil — запись отключена
	facts  FactWriter    // nil — правка и возврат закрытых записей отключены
	limits LimitWriter   // nil — запись лимитов отключена (WithLimitWriter)
	txs    TxLister      // nil — список трат категории отключён (WithTxLister)
	hider  CategoryHider // nil — скрытие категорий отключено (WithCategoryHider)
	rules  RuleLister    // nil — список правил отключён (WithRuleLister)
	// windows — хранение окон (WithWindowStore, ADR-021); nil — окна только считаются, правка отключена.
	windows     WindowStore
	adjustments WindowAdjustmentStore
	today       Clock
	scope       Scope
	// carryDebt — пользователь разрешил переносить минус прошлых окон. По умолчанию нет: дефицит
	// прошлого окна не висит на новом (WithCarryDebt).
	carryDebt bool
}

// WithCarryDebt — перенос минуса прошлых окон разрешён пользователем. Без него переносится только плюс.
func WithCarryDebt(allowed bool) Option { return func(s *Service) { s.carryDebt = allowed } }

// NewService собирает сервис; все зависимости приходят снаружи. Writer может быть
// nil: тогда команды записи возвращают ErrReadOnly.
func NewService(r Reader, w Writer, today Clock, sc Scope, opts ...Option) *Service {
	s := &Service{reader: r, writer: w, today: today, scope: sc}
	for _, o := range opts {
		o(s)
	}
	return s
}

// ForScope возвращает сервис с другой областью чатов; зависимости общие. Область — параметр запроса,
// а не свойство процесса: бот многочатовый, а сервис собирается один раз (ADR-016 §2). Выбрана копия
// сервиса, а не параметр у каждого метода: публичный API plan не меняется, а область по-прежнему
// принудительно ограничивает чтение, запись, правку и удаление.
func (s *Service) ForScope(sc Scope) *Service {
	c := *s
	c.scope = sc
	return &c
}

// state — снимок и окна, посчитанные от одной «сегодня»; общий для расчёта и
// для команд, которым нужно знать, какое окно сейчас на экране.
type state struct {
	snap    Snapshot
	today   Date
	windows []Window
	events  []Event // платежи: факты, разовые и развёрнутые повторы
	incomes []Event // все поступления, из которых построены окна (нужны, чтобы примерить правку окна)
	limits  []Limit
	st      WindowState
	// carryDebt — разрешён перенос минуса прошлых окон (Service.carryDebt).
	carryDebt bool
}

func (s *Service) load(ctx context.Context) (state, error) {
	snap, err := s.reader.Read(ctx, s.scope)
	if err != nil {
		return state{}, err
	}
	today := s.today()
	if !today.Valid() {
		return state{}, fmt.Errorf("%w: сегодня %v", ErrBadDate, today)
	}
	from := today.AddDays(-lookbackDays)
	// Последнее окно может идти дольше горизонта догона (давно без зарплаты, ADR-022): сроки повторов разворачиваются
	// с его начала, иначе ранние платежи окна пропали бы из расчёта.
	if s := lastStoredStart(snap.Windows); s != nil && s.Compare(from) < 0 {
		from = *s
	}
	to := Date{today.Year, today.Month, 1}.AddMonths(horizonMonths).AddDays(-1)
	expanded, err := Expand(snap.Rules, from, to)
	if err != nil {
		return state{}, err
	}
	expanded = dropCoveredTerms(expanded, snap.Incomes, snap.Payments)

	var incomes, payments []Event
	incomes = append(incomes, snap.Incomes...)
	payments = append(payments, snap.Payments...)
	for _, e := range expanded {
		if e.Kind == KindIncome {
			incomes = append(incomes, e)
		} else {
			payments = append(payments, e)
		}
	}
	ws := BuildGrowingWindows(incomes, snap.Windows...)
	if err := s.materialize(ctx, ws, today); err != nil {
		return state{}, err
	}
	ExtendLast(ws, today)
	return state{snap: snap, today: today, windows: ws, events: payments, incomes: incomes, limits: snap.Limits, st: Locate(ws, today), carryDebt: s.carryDebt}, nil
}

// lastStoredStart — начало последнего действующего сохранённого окна; nil, если таких нет.
func lastStoredStart(ws []StoredWindow) *Date {
	var last *Date
	for _, w := range ws {
		if !w.Deleted && (last == nil || w.Start.Compare(*last) > 0) {
			start := w.Start
			last = &start
		}
	}
	return last
}

// focus — окно, которое описывает экран, и «сегодня» для его расчёта. В зазоре
// между окнами (прошлое закончилось, следующее ещё не началось) экран показывает
// СЛЕДУЮЩЕЕ окно: именно в нём владелец планирует расходы. Расчёт ведётся от его
// первого дня, поэтому платежи с датой в зазоре попадают в него.
func (st state) focus() (idx int, asOf Date, upcoming bool) {
	switch st.st.Kind {
	case StateBetween:
		return st.st.Index + 1, st.windows[st.st.Index+1].Start, true
	case StateUpcoming:
		return 0, st.today, true
	default:
		return st.st.Index, st.today, false
	}
}

// View считает окно, которое видит владелец, в валюте показа cur. Если последнее
// окно закончилось, а нового нет, показывается не оно, а «нового окна ещё нет»:
// владелец планирует будущее, и прошлые траты ему по умолчанию не нужны.
func (s *Service) View(ctx context.Context, cur Currency) (Result, error) {
	return s.ViewWith(ctx, cur, ViewOptions{})
}

// ViewPast — то же, но закончившееся последнее окно показывается как есть.
func (s *Service) ViewPast(ctx context.Context, cur Currency) (Result, error) {
	return s.ViewWith(ctx, cur, ViewOptions{ShowPast: true})
}

// ViewOptions — настройки показа окна.
type ViewOptions struct {
	// ShowPast — показать закончившееся последнее окно как есть.
	ShowPast bool
	// AvgDays — за сколько дней считать «обычные» траты (7..730, 0 = 90).
	AvgDays int
}

// ViewWith — View с настройками показа.
func (s *Service) ViewWith(ctx context.Context, cur Currency, opt ViewOptions) (Result, error) {
	ld, err := s.load(ctx)
	if err != nil {
		return Result{}, err
	}
	return viewOf(ld, cur, opt)
}

// viewOf считает окно по уже загруженному состоянию: по нему же считается предпросмотр лимита.
func viewOf(ld state, cur Currency, opt ViewOptions) (Result, error) {
	showPast := opt.ShowPast
	asOf, upcoming := ld.today, false
	if ld.st.Kind == StateBetween {
		_, asOf, upcoming = ld.focus()
	}
	var lastEnd *Date
	hide := ld.st.Kind == StateEnded && !showPast
	if hide {
		end := ld.windows[ld.st.Index].End()
		lastEnd = &end
	}
	v, err := Compute(ComputeInput{
		Windows:    ld.windows,
		HideEnded:  hide,
		AvgDays:    opt.AvgDays,
		Events:     ld.events,
		Rate:       ld.snap.Rate,
		Cur:        cur,
		Today:      asOf,
		ReservePct: ld.snap.ReservePct,
		Limits:     ld.limits,
		Dismissed:  ld.snap.Dismissed,
		Carry:      true,
		CarryDebt:  ld.carryDebt,
	})
	if err != nil {
		return Result{}, err
	}
	if upcoming {
		v.State = StateUpcoming
	}
	if lastEnd != nil {
		v.State = StateEnded
	}
	if err := checkInvariant(v); err != nil {
		return Result{}, err
	}
	return Result{
		View: v,
		Meta: Meta{Today: ld.today, RatesManual: ld.snap.RateManual, HasRate: ld.snap.Rate != nil, RubPerThbMicro: rateMicro(ld.snap.Rate), LastEnd: lastEnd, Skipped: ld.snap.Skipped},
	}, nil
}

func rateMicro(r *Rate) int64 {
	if r == nil {
		return 0
	}
	return r.RubPerThbMicro
}

// maxRateMicro — потолок ручного курса: 1000 ₽ за бат. Опечатка вроде 25 вместо 2,5
// ещё проходит, а 25000 — нет.
const maxRateMicro = 1_000 * 1_000_000

// SetRate задаёт ручной курс «рублей за бат» (микроединицы: 2,5 ₽ = 2_500_000).
func (s *Service) SetRate(ctx context.Context, rubPerThbMicro int64) error {
	if err := s.canWrite(); err != nil {
		return err
	}
	if rubPerThbMicro <= 0 || rubPerThbMicro > maxRateMicro {
		return ErrBadRate
	}
	return s.writer.SetRate(ctx, rubPerThbMicro)
}

// dropCoveredTerms убирает плановые сроки правил, для которых уже есть факт:
// на срок остаётся либо план, либо факт (иначе Compute вернул бы ErrDuplicateTerm).
func dropCoveredTerms(planned []Event, facts ...[]Event) []Event {
	covered := map[termKey]bool{}
	for _, list := range facts {
		for _, e := range list {
			if e.RuleID != "" && e.ScheduledFor != nil {
				covered[termKey{e.RuleID, e.ScheduledFor.String()}] = true
			}
		}
	}
	out := planned[:0:0]
	for _, e := range planned {
		if e.ScheduledFor != nil && covered[termKey{e.RuleID, e.ScheduledFor.String()}] {
			continue
		}
		out = append(out, e)
	}
	return out
}

// checkInvariant: canSpend = income − payments − spent − reserve.
func checkInvariant(v View) error {
	if v.State == StateNone || v.Window == nil {
		return nil
	}
	want := v.Income.Received + v.Income.Expected + v.Carry + v.FixedBalanceAdjustment - v.Payments - v.Spent - v.Reserve - v.LimitHold
	if v.CanSpend != want {
		return fmt.Errorf("%w: canSpend=%d, по слагаемым %d", ErrInvariant, v.CanSpend, want)
	}
	if v.PerDay != nil && (v.CanSpend < 0 || *v.PerDay < 0) {
		return fmt.Errorf("%w: perDay при недостаче", ErrInvariant)
	}
	return nil
}

// WindowChoice — в какое окно поставить платёж без даты.
type WindowChoice string

const (
	WindowNone    WindowChoice = ""        // пока без даты, в расчёт не входит
	WindowCurrent WindowChoice = "current" // в окно, которое сейчас на экране
	WindowNext    WindowChoice = "next"    // в следующее за ним
)

// AddIncomeInput — ожидаемое поступление (дата обязательна: оно открывает окно).
type AddIncomeInput struct {
	Name   string
	Amount Money
	Date   Date
	// JoinsWindow — обычный приход (продажа вещи и т.п.): окно не открывает, попадает в окно по дате (ADR-019).
	// Ноль — зарплата/аванс, открывает окно, как раньше.
	JoinsWindow bool
}

// AddPaymentInput — плановый платёж: либо с датой, либо в выбранное окно, либо без
// даты. Сумма может быть неизвестна (nil).
type AddPaymentInput struct {
	Name     string
	Amount   *Money
	Date     *Date
	Window   WindowChoice
	Category string
}

func (s *Service) canWrite() error {
	if s.writer == nil {
		return ErrReadOnly
	}
	return nil
}

// AddIncome сохраняет ожидаемое поступление.
func (s *Service) AddIncome(ctx context.Context, in AddIncomeInput) (string, error) {
	if err := s.canWrite(); err != nil {
		return "", err
	}
	amount, date := in.Amount, in.Date
	n := NewItem{Kind: KindIncome, Name: in.Name, Amount: &amount, Date: &date, JoinsWindow: in.JoinsWindow}
	if err := n.Validate(); err != nil {
		return "", err
	}
	n.Name = strings.TrimSpace(n.Name)
	return s.writer.AddPlanned(ctx, s.scope, n)
}

// placement превращает выбор «дата / в окно / без даты» в то, что хранится: дату или
// дату начала окна. «В окно» без подходящего окна — ErrNoWindow.
func (s *Service) placement(ctx context.Context, date *Date, w WindowChoice) (*Date, *Date, error) {
	switch w {
	case WindowNone:
		return date, nil, nil
	case WindowCurrent, WindowNext:
		if date != nil {
			return nil, nil, fmt.Errorf("%w: дата и окно вместе", ErrInvalidEvent)
		}
		ld, err := s.load(ctx)
		if err != nil {
			return nil, nil, err
		}
		ws, err := ld.chosenWindowStart(w)
		if err != nil {
			return nil, nil, err
		}
		return nil, &ws, nil
	default:
		return nil, nil, fmt.Errorf("%w: неизвестный выбор окна %q", ErrInvalidEvent, w)
	}
}

// AddPayment сохраняет плановый платёж. «В окно» превращается в дату начала
// выбранного окна; если такого окна нет — ErrNoWindow.
func (s *Service) AddPayment(ctx context.Context, in AddPaymentInput) (string, error) {
	if err := s.canWrite(); err != nil {
		return "", err
	}
	date, ws, err := s.placement(ctx, in.Date, in.Window)
	if err != nil {
		return "", err
	}
	n := NewItem{Kind: KindPayment, Name: in.Name, Amount: in.Amount, Date: date, WindowStart: ws, Category: strings.TrimSpace(in.Category)}
	if err := n.Validate(); err != nil {
		return "", err
	}
	n.Name = strings.TrimSpace(n.Name)
	return s.writer.AddPlanned(ctx, s.scope, n)
}

// MoveInput — куда перенести плановый платёж: на дату, в окно, либо «без даты»
// (ничего не задано).
type MoveInput struct {
	Date   *Date
	Window WindowChoice
}

// Move переносит плановый платёж (ключ "planned:<id>") в текущее или следующее окно,
// на дату или обратно в «без даты».
func (s *Service) Move(ctx context.Context, key string, in MoveInput) error {
	if err := s.canWrite(); err != nil {
		return err
	}
	id, ok := strings.CutPrefix(key, "planned:")
	if !ok {
		return fmt.Errorf("%w: переносить можно только плановый платёж", ErrInvalidEvent)
	}
	if in.Date != nil && !in.Date.Valid() {
		return fmt.Errorf("%w: %v", ErrBadDate, *in.Date)
	}
	date, ws, err := s.placement(ctx, in.Date, in.Window)
	if err != nil {
		return err
	}
	return s.writer.MovePlanned(ctx, s.scope, id, date, ws)
}

// chosenWindowStart — дата, по которой платёж привяжется к окну. Для «следующего»,
// которого ещё нет, берём день после конца текущего: окно появится, когда владелец
// добавит поступление, и платёж к нему присоединится.
func (st state) chosenWindowStart(c WindowChoice) (Date, error) {
	if len(st.windows) == 0 || st.st.Kind == StateEnded || st.st.Kind == StateNone {
		return Date{}, ErrNoWindow
	}
	idx, _, _ := st.focus()
	if c == WindowCurrent {
		return st.windows[idx].Start, nil
	}
	if idx+1 < len(st.windows) {
		return st.windows[idx+1].Start, nil
	}
	// От заданного конца, а не от выросшего: иначе день «после конца» оказался бы внутри растущего окна, и платёж
	// «в следующее» тихо попал бы в текущее (ADR-022).
	return st.windows[idx].BaseEnd().AddDays(1), nil
}

// Delete удаляет плановую запись по ключу вида "planned:<id>" или по самому id.
func (s *Service) Delete(ctx context.Context, key string) error {
	if err := s.canWrite(); err != nil {
		return err
	}
	return s.writer.DeletePlanned(ctx, s.scope, strings.TrimPrefix(key, "planned:"))
}

// Settle закрывает плановую запись («оплачено» / «пришло»): факт ложится на сегодня.
// Сумма нужна, если у записи её не было; если задана — заменяет плановую.
func (s *Service) Settle(ctx context.Context, key string, actual *Money) error {
	if err := s.canWrite(); err != nil {
		return err
	}
	id, ok := strings.CutPrefix(key, "planned:")
	if !ok {
		return fmt.Errorf("%w: закрыть можно только плановую запись", ErrInvalidEvent)
	}
	if actual != nil {
		if actual.Minor <= 0 {
			return ErrAmountNonPositive
		}
		if !actual.Cur.Supported() {
			return ErrUnsupportedCurrency
		}
		if actual.Minor > maxAmountMinor {
			return ErrAmountTooLarge
		}
	}
	today := s.today()
	if !today.Valid() {
		return fmt.Errorf("%w: сегодня %v", ErrBadDate, today)
	}
	return s.writer.SettlePlanned(ctx, s.scope, id, actual, today)
}

// Skip пропускает один срок повторяющегося правила («пропустить этот раз»); ключ
// вида "recurring:<ruleID>@YYYY-MM-DD".
func (s *Service) Skip(ctx context.Context, key string) error {
	if err := s.canWrite(); err != nil {
		return err
	}
	rest, ok := strings.CutPrefix(key, "recurring:")
	ruleID, termStr, found := strings.Cut(rest, "@")
	if !ok || !found || ruleID == "" {
		return fmt.Errorf("%w: пропустить можно только срок повтора", ErrInvalidEvent)
	}
	term, err := ParseDate(termStr)
	if err != nil {
		return err
	}
	return s.writer.SkipTerm(ctx, s.scope, ruleID, term)
}

// ExpenseCategories — названия категорий расходов для формы.
func (s *Service) ExpenseCategories(ctx context.Context) ([]string, error) {
	if err := s.canWrite(); err != nil {
		return nil, err
	}
	return s.writer.ExpenseCategories(ctx)
}
