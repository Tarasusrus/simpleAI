package plan

import "sort"

// earlyCloseDays — за сколько дней до конца окна включительно пришедшая зарплата открывает новое окно (ADR-023):
// выплата, выпавшая на выходные, приходит в пятницу, и это уже следующий период, а не прибавка к текущему.
const earlyCloseDays = 3

// windowDays — длина нового окна по умолчанию: поступления у владельца приходят примерно раз в две недели.
// Сохранённое окно может быть другой длины (ADR-020, ADR-021).
const windowDays = 14

// Window — окно плана (ADR-021): сохранённое (ID не пуст) или расчётное — ещё не начавшееся окно, которое
// открыло поступление и которое сохранится в день начала. Хранит только поступления: платежи по окнам раскладывает
// Compute.
type Window struct {
	FixedBalanceRUBMinor int64 // signed opening adjustment, in kopecks
	// ID — id сохранённого окна; пусто — окно расчётное.
	ID      string
	Start   Date
	Incomes []Event
	// Length — заданная длина в днях (сохранённая или стандартная); 0 — по умолчанию (windowDays).
	Length int
	// FixedEnd — конец поставил владелец: окно само не растёт в зазор до следующего (ADR-022).
	FixedEnd bool
	// Extra — на сколько дней окно само выросло до следующего поступления (ADR-022).
	Extra int
	// Ongoing — последнее окно закончилось, а новой зарплаты нет: окно идёт и растёт до сегодня (ADR-022).
	Ongoing bool
	// shortened — окно закрыто ранней зарплатой (ADR-023): сохранённое окно надо переписать с новым концом.
	shortened bool
}

// baseDays — заданная длина без автоматического роста.
func (w Window) baseDays() int {
	if w.Length > 0 {
		return w.Length
	}
	return windowDays
}

// Days — длина окна в днях вместе с автоматическим ростом.
func (w Window) Days() int { return w.baseDays() + w.Extra }

// BaseEnd — заданный конец окна, без автоматического роста: его хранит база и его правит владелец.
func (w Window) BaseEnd() Date { return w.Start.AddDays(w.baseDays() - 1) }

// Adjusted — конец окна поставил владелец (±день, «до даты»). Окно, которое выросло само или закрылось ранней
// зарплатой, поправленным не считается.
func (w Window) Adjusted() bool { return w.FixedEnd }

// Stored — окно сохранено в базе.
func (w Window) Stored() bool { return w.ID != "" }

// End — последний день окна включительно (Start + Days − 1).
func (w Window) End() Date { return w.Start.AddDays(w.Days() - 1) }

// AnchorPlanned — окно открыто ожидаемым, а не пришедшим поступлением.
func (w Window) AnchorPlanned() bool {
	return len(w.Incomes) > 0 && w.Incomes[0].State == StatePlanned
}

// StoredWindow — окно из базы. Deleted — владелец удалил окно: на его датах окно само больше не появляется,
// а поступления этих дат попадают в соседние окна по дате, как обычный приход.
type StoredWindow struct {
	FixedBalanceRUBMinor int64
	ID                   string
	Start, End           Date
	Deleted              bool
	// FixedEnd — конец поставил владелец (ADR-022).
	FixedEnd bool
}

func (sw StoredWindow) contains(d Date) bool {
	return d.Compare(sw.Start) >= 0 && d.Compare(sw.End) <= 0
}

// BuildWindows строит окна из сохранённых окон и поступлений (платежи и события без даты пропускает).
//
// Сохранённые окна главные (ADR-021): их даты не зависят от поступлений, и это история — от начала первого до конца
// последнего сохранённого окна. Новые расчётные окна появляются только вне истории: после её конца — как раньше; до её
// начала — только если все 14 дней окна помещаются до первого сохранённого (так окна до выкатки ADR-021 считаются и
// сохраняются при первом чтении, а не сливаются с перенесённым окном; а зарплата чуть раньше сдвинутого начала окна
// остаётся в нём). Открывающее поступление (JoinsWindow=false) внутри сохранённого окна
// добавляется к нему; позже последнего сохранённого окна — открывает расчётное окно на 14 дней (как до ADR-021).
// История — все сохранённые окна, включая удалённые. Открывающее поступление внутри истории (в зазоре, до начала
// сдвинутого окна, на датах удалённого окна) окно не открывает и ведёт себя как обычный приход: иначе сдвиг начала окна плодил бы рядом крошечные окна. Обычные приходы (JoinsWindow=true, ADR-019) кладутся в окно по дате:
// внутри окна — в него, в зазоре — в следующее, после последнего — в последнее, до первого — в первое. Если окон нет
// вовсе и нет истории, первое поступление открывает окно: иначе деньги исчезли бы с экрана. Обычные добавляются после открывающих,
// поэтому Incomes[0] остаётся якорем окна.
//
// Сортировка (дата, факт раньше плана, ключ) делает результат независимым от порядка входа. Вызывающий отдаёт ВСЕ
// поступления с начала: цепочка расчётных окон зависит от точки отсечки истории.
func BuildWindows(incomes []Event, stored ...StoredWindow) []Window {
	return buildWindows(incomes, stored, false)
}

// BuildGrowingWindows — то же, что BuildWindows, но окна сами дотягиваются до следующего (growIntoGaps, ADR-022).
// Так строит окна сервис; BuildWindows без роста остаётся основой расчёта и его тестов.
func BuildGrowingWindows(incomes []Event, stored ...StoredWindow) []Window {
	return buildWindows(incomes, stored, true)
}

func buildWindows(incomes []Event, stored []StoredWindow, grow bool) []Window {
	var active, deleted []StoredWindow
	for _, sw := range stored {
		if sw.Deleted {
			deleted = append(deleted, sw)
		} else if sw.End.Compare(sw.Start) >= 0 {
			active = append(active, sw)
		}
	}
	sort.SliceStable(active, func(i, j int) bool { return active[i].Start.Compare(active[j].Start) < 0 })
	ws := make([]Window, 0, len(active))
	for _, sw := range active {
		w := Window{ID: sw.ID, Start: sw.Start, Length: DaysBetween(sw.Start, sw.End) + 1, FixedEnd: sw.FixedEnd, FixedBalanceRUBMinor: sw.FixedBalanceRUBMinor}
		if n := len(ws); n > 0 && sw.Start.Compare(ws[n-1].End()) <= 0 {
			prev := &ws[n-1]
			// Окна пересекаются. Если следующее начинается в последние дни прежнего — это окно ранней зарплаты
			// (ADR-023), а прежнее не успели переписать: оно заканчивается накануне. Иначе (окна разных чатов области,
			// конец владельца) остаётся раннее, расчёт не падает.
			early := sw.Start.Compare(prev.Start) > 0 && DaysBetween(sw.Start, prev.BaseEnd()) <= earlyCloseDays
			if !grow || prev.FixedEnd || !early {
				continue
			}
			prev.Length = DaysBetween(prev.Start, sw.Start)
		}
		ws = append(ws, w)
	}
	// История — все сохранённые окна, и удалённые тоже: удаление окна не должно освобождать его зарплату, чтобы та
	// открыла окно заново.
	var historyStart, historyEnd *Date
	for _, sw := range stored {
		if sw.Deleted || sw.End.Compare(sw.Start) >= 0 {
			if historyStart == nil || sw.Start.Compare(*historyStart) < 0 {
				start := sw.Start
				historyStart = &start
			}
			if historyEnd == nil || sw.End.Compare(*historyEnd) > 0 {
				end := sw.End
				historyEnd = &end
			}
		}
	}

	var opening, joining []Event
	for _, e := range incomes {
		if e.Kind != KindIncome || e.Date == nil {
			continue
		}
		inHistory := historyEnd != nil && e.Date.AddDays(windowDays-1).Compare(*historyStart) >= 0 && e.Date.Compare(*historyEnd) <= 0
		if !e.JoinsWindow && (inDeleted(deleted, *e.Date) || inHistory && !inAny(ws, *e.Date)) {
			e.JoinsWindow = true // ведёт себя как обычный приход: в окно по дате, и Compute не ждёт его в границах окна
		}
		if e.JoinsWindow {
			joining = append(joining, e)
		} else {
			opening = append(opening, e)
		}
	}
	sortIncomes(opening)
	sortIncomes(joining)
	for _, e := range opening {
		if i, ok := containing(ws, *e.Date); ok {
			if grow && closesEarly(ws, i, e) {
				ws[i].Length = DaysBetween(ws[i].Start, *e.Date) // окно кончается накануне зарплаты
				ws[i].shortened = true
				ws = append(ws, provisional(*e.Date, e))
				continue
			}
			ws[i].Incomes = append(ws[i].Incomes, e)
			continue
		}
		ws = insertWindow(ws, provisional(*e.Date, e))
	}
	// Окон нет вовсе и истории нет — первое поступление открывает окно, иначе деньги исчезли бы с экрана. С историей
	// (например, все окна удалены) окно само не воскресает.
	if len(ws) == 0 && historyEnd == nil && len(joining) > 0 {
		ws = append(ws, provisional(*joining[0].Date, joining[0]))
		joining = joining[1:]
	}
	if len(ws) == 0 {
		return ws // все окна удалены: поступлениям некуда встать, экран покажет «окон нет»
	}
	if grow {
		growIntoGaps(ws)
	}
	for _, e := range joining {
		i := windowIndexFor(ws, *e.Date)
		ws[i].Incomes = append(ws[i].Incomes, e)
	}
	return ws
}

// growIntoGaps — окно само дотягивается до дня перед следующим окном (ADR-022): зарплата пришла позже конца окна
// (конец на выходных, деньги в понедельник), и дни между ними — всё ещё это окно. Окно, конец которого поставил
// владелец, не растёт. Рост считается до раскладки обычных приходов: приход в бывшем зазоре идёт в выросшее окно.
func growIntoGaps(ws []Window) {
	for i := 0; i+1 < len(ws); i++ {
		if ws[i].FixedEnd {
			continue
		}
		if gap := DaysBetween(ws[i].End(), ws[i+1].Start) - 1; gap > 0 {
			ws[i].Extra += gap
		}
	}
}

// ExtendLast — последнее окно закончилось, а новой зарплаты нет: окно идёт дальше и растёт до сегодня (ADR-022).
// Свободные деньги остаются в нём, и в него можно вносить. Как только появится зарплата (пришедшая или ожидаемая),
// окно встанет до дня перед ней (growIntoGaps). Действует и при конце, поставленном владельцем: иначе на экране не
// было бы окна вовсе.
func ExtendLast(ws []Window, today Date) {
	if len(ws) == 0 {
		return
	}
	last := &ws[len(ws)-1]
	if d := DaysBetween(last.End(), today); d > 0 {
		last.Extra += d
		last.Ongoing = true
	}
}

// closesEarly — пришедшая зарплата не более чем за earlyCloseDays дней до конца последнего окна закрывает его (ADR-023): выплата
// раньше срока из-за выходных. Ожидаемая зарплата окно не режет — деньги могут и не прийти. Не трогаем окно с концом
// владельца и не режем окно в день его собственного начала.
func closesEarly(ws []Window, i int, e Event) bool {
	w, d := ws[i], *e.Date
	return e.State == StateDone && i == len(ws)-1 && !w.FixedEnd && d.Compare(w.Start) > 0 &&
		DaysBetween(d, w.BaseEnd()) <= earlyCloseDays
}

func inAny(ws []Window, d Date) bool {
	_, ok := containing(ws, d)
	return ok
}

func inDeleted(deleted []StoredWindow, d Date) bool {
	for _, sw := range deleted {
		if sw.contains(d) {
			return true
		}
	}
	return false
}

// containing — индекс окна, в которое попадает d.
func containing(ws []Window, d Date) (int, bool) {
	for i, w := range ws {
		if d.Compare(w.Start) >= 0 && d.Compare(w.End()) <= 0 {
			return i, true
		}
	}
	return -1, false
}

// provisional — расчётное окно с d на 14 дней.
func provisional(d Date, anchor Event) Window { return Window{Start: d, Incomes: []Event{anchor}} }

// insertWindow вставляет окно, сохраняя порядок по началу: окно до истории встаёт перед сохранёнными.
func insertWindow(ws []Window, w Window) []Window {
	i := sort.Search(len(ws), func(i int) bool { return ws[i].Start.Compare(w.Start) > 0 })
	ws = append(ws, Window{})
	copy(ws[i+1:], ws[i:])
	ws[i] = w
	return ws
}

func sortIncomes(src []Event) {
	sort.SliceStable(src, func(i, j int) bool {
		if c := src[i].Date.Compare(*src[j].Date); c != 0 {
			return c < 0
		}
		if src[i].State != src[j].State {
			return src[i].State == StateDone // факт раньше плана
		}
		return src[i].Key < src[j].Key
	})
}

// windowIndexFor — окно для обычного прихода с датой d (ws непусто): содержащее d; в зазоре — следующее; после
// последнего — последнее; до первого — первое.
func windowIndexFor(ws []Window, d Date) int {
	for i, w := range ws {
		if d.Compare(w.Start) < 0 {
			return i // до первого окна или в зазоре перед окном i
		}
		if d.Compare(w.End()) <= 0 {
			return i
		}
	}
	return len(ws) - 1
}

// StateKind — положение «сегодня» относительно окон.
type StateKind string

const (
	StateCurrent  StateKind = "current"  // сегодня внутри окна
	StateUpcoming StateKind = "upcoming" // первое окно ещё не началось
	StateBetween  StateKind = "between"  // зазор между закончившимся и следующим окном
	StateEnded    StateKind = "ended"    // последнее окно закончилось
	StateNone     StateKind = "none"     // поступлений нет вообще
)

// WindowState — какое окно описывать и сколько в нём осталось дней.
// Index: current → i; upcoming → 0; between → последнее закончившееся (следующее
// k+1); ended → последнее; none → −1.
type WindowState struct {
	Kind     StateKind
	Index    int
	DaysLeft int
}

// Locate определяет состояние по сегодняшней дате. DaysLeft считается с сегодняшним
// днём включительно: в последний день окна остаётся 1, после конца — 0.
func Locate(ws []Window, today Date) WindowState {
	if len(ws) == 0 {
		return WindowState{StateNone, -1, 0}
	}
	if today.Compare(ws[0].Start) < 0 {
		return WindowState{StateUpcoming, 0, ws[0].Days()}
	}
	last := len(ws) - 1
	for i, w := range ws {
		if today.Compare(w.Start) >= 0 && today.Compare(w.End()) <= 0 {
			left := DaysBetween(today, w.End()) + 1
			return WindowState{StateCurrent, i, left}
		}
	}
	if today.Compare(ws[last].End()) > 0 {
		return WindowState{StateEnded, last, 0}
	}
	// Зазор: последнее закончившееся окно — то, чей End раньше сегодня.
	k := 0
	for i, w := range ws {
		if w.End().Compare(today) < 0 {
			k = i
		}
	}
	return WindowState{StateBetween, k, 0}
}

// ResolveWindow — окно для платежа, у которого владелец выбрал «в это/следующее
// окно»: первое окно, чей заданный конец (без автоматического роста, ADR-022) не раньше
// выбранной даты. ok=false, если такого окна ещё нет.
func ResolveWindow(ws []Window, windowStart Date) (int, bool) {
	for i, w := range ws {
		if w.BaseEnd().Compare(windowStart) >= 0 {
			return i, true
		}
	}
	return -1, false
}
