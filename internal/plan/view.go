package plan

// View — готовая модель окна для экрана и бота. Все суммы — целые единицы валюты
// показа; домен ничего не форматирует, текст («не хватает N», «просрочен N дн.»)
// собирают BFF и фронт по этим числам и флагам.
type View struct {
	State  StateKind
	Window *WindowInfo // nil при State=none
	// LastWindow — окно, по которому считается колонка «Прошлое окно» (с датами, чтобы
	// экран подписал, о каком периоде речь); nil, если такого окна нет.
	LastWindow *WindowInfo
	// AvgDays — период усреднения колонки «Обычно».
	AvgDays int

	Income IncomeSum
	// Carry — остаток прошлых окон, перенесённый в это (ADR-023), знаковый: минус — перерасход прошлых окон.
	Carry                  int64
	FixedBalanceAdjustment int64 // signed amount in display currency
	FixedBalanceRUBMinor   int64 // exact saved amount, independent of display currency
	// CanSpend знаковое: отрицательное значение — недостача.
	CanSpend, Payments, Spent, Reserve int64
	// LimitHold — сумма остатков лимитов категорий: отложена и из CanSpend вычтена.
	LimitHold int64
	// LimitsExceedFree — лимиты откладывают больше, чем было свободно до них.
	LimitsExceedFree bool
	Limits           []LimitView
	// Unplanned — категории без действующего лимита с тратами окна; UnplannedSpent — их сумма.
	// Часть Spent, в формулу не входит (ADR-015 §2).
	Unplanned []UnplannedRow
	// Hidden — те же строки по категориям, скрытым владельцем («Не планировать»); в UnplannedSpent входят.
	Hidden         []UnplannedRow
	UnplannedSpent int64
	// SpentBefore — траты в зазоре между окнами, пока описываемое окно ещё не началось; в окно не входят.
	SpentBefore     int64
	SpentBeforeFrom *Date
	// PerDay nil при daysLeft=0 или недостаче: «0» и «∞» тут были бы ложью.
	PerDay *int64
	// Unpriced — платежи окна без суммы (число); в расчёт не входят.
	Unpriced int

	Undated    UndatedBlock
	Timeline   []Row // полный; режет фронт — это не расчёт
	Next       *NextBlock
	Later      []MonthBucket
	Categories []CategoryRow
}

// IncomeSum — поступления окна отдельно по состоянию.
type IncomeSum struct{ Received, Expected int64 }

// WindowInfo — описание окна.
type WindowInfo struct {
	Start, End    Date
	DaysLeft      int
	AnchorPlanned bool
	// Days — длина окна; Adjusted — длина не равна 14 (поправлена или выросла сама, ADR-020/022).
	Days     int
	Adjusted bool
	// Ongoing — окно закончилось, а зарплаты нет: идёт до следующего поступления (ADR-022).
	Ongoing bool
}

// Row — строка ленты, «без даты», следующего окна и деталей категории.
type Row struct {
	Key         string
	Date        *Date
	Name        string
	Kind        Kind
	Amount      *int64 // целые единицы показа; nil — суммы нет
	OverdueDays int    // только у плановых разовых платежей
	Expected    bool   // ожидаемое поступление
	NotArrived  bool   // ожидаемое поступление, дата которого прошла
	NoAmount    bool
	// WindowMissing — выбрано «в следующее окно», которого ещё нет.
	WindowMissing bool
	// WindowPassed — выбранное окно уже прошло, а платёж не оплачен.
	WindowPassed bool
	// Editable и Reopenable — права строки (Event.Actions): «изменить» и «вернуть в план».
	// Фронт их не выводит, а берёт готовыми.
	Editable, Reopenable bool
}

// UndatedBlock — платежи без даты и без окна: лежат здесь и в расчёт не входят.
type UndatedBlock struct {
	Count       int   // все платежи списка
	PricedCount int   // из них с суммой
	Sum         int64 // сумма только пунктов с суммой
	Items       []Row
}

// NextBlock — платежи следующего окна. Count включает платежи без суммы, Sum — нет.
type NextBlock struct {
	Count int
	Sum   int64
	Items []Row
}

// MonthBucket — платежи более дальних месяцев (горизонт: шесть месяцев).
type MonthBucket struct {
	Year, Month int
	Count       int
	Sum         int64
	Items       []Row
}

// CategoryRow — траты категории: в прошлом окне и в текущем.
type CategoryRow struct {
	Name string
	// Avg — обычные траты за окно (14 дней): сумма за AvgDays дней, приведённая к 14.
	Avg       int64
	Last, Now int64
	// Planned — неоплаченные плановые платежи категории в окне «Сейчас»; Free — что остаётся
	// от обычных трат: max(0, Avg−Planned). Сопоставление только по категории.
	Planned, Free int64
	Recent        []Row
}
