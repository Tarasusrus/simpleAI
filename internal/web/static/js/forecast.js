const historySize = 3;
function adequate(entries, days, snapshot) {
  const min = snapshot?.tactics?.minCoverage || 0;
  return new Set(entries.map((e) => e.Date)).size >= Math.ceil(days * min);
}
const format = new Intl.NumberFormat("ru-RU", { maximumFractionDigits: 2 });
const thb = (n) => format.format(n / 100) + " ฿";
const change = (n) => (n === null ? "—" : (n > 0 ? "+" : "") + thb(n));
const monthOf = (date) => date.slice(0, 7);
const dayOf = (date) => Number(date.slice(8, 10));
const monthDate = (month, offset) =>
  new Date(
    Date.UTC(Number(month.slice(0, 4)), Number(month.slice(5)) - 1 + offset, 1),
  );
const daysInMonth = (month) =>
  new Date(monthDate(month, 1).getTime() - 86400000).getUTCDate();
const median = (values) => {
  const sorted = [...values].sort((a, b) => a - b);
  const middle = Math.floor(sorted.length / 2);
  return sorted.length % 2
    ? sorted[middle]
    : Math.round((sorted[middle - 1] + sorted[middle]) / 2);
};
const matches = (entry, date, category, amount) =>
  entry.Date === date && entry.Category === category && entry.Minor === amount;
const sum = (items, amount) =>
  items.reduce((total, item) => total + amount(item), 0);

function rentFor(month, tactics) {
  const historical = [...(tactics.rentHistory || [])]
    .filter(([start]) => start <= month)
    .sort(([a], [b]) => b.localeCompare(a))[0];
  return historical?.[1] ?? tactics.rent ?? 0;
}

function classify(entries, month, snapshot, current) {
  const tactics = snapshot?.tactics || {};
  const pending = [];
  const available = [...entries];
  const reserve = (name, index, amount) => {
    if (index >= 0) {
      const [entry] = available.splice(index, 1);
      pending.push({
        name,
        actual: entry.Minor,
        remaining: 0,
        status: "В журнале",
      });
    } else {
      pending.push({
        name,
        actual: 0,
        remaining: amount,
        status: "Оплата требует сверки",
      });
    }
  };

  const rent = current ? tactics.rent : rentFor(month, tactics);
  if (rent > 0) {
    const rentIndex = available.findIndex(
      (e) => e.Category === "Жильё" && e.Minor === rent,
    );
    if (current && rentIndex < 0 && month === tactics.rentPaid)
      pending.push({
        name: "Аренда жилья",
        actual: rent,
        remaining: 0,
        status: "Оплачено по сверке семьи",
      });
    else reserve("Аренда жилья", rentIndex, rent);
  }

  for (const [
    date,
    name,
    amount,
    currency,
    category = name,
  ] of snapshot?.events || []) {
    if (currency !== "THB" || monthOf(date) !== month || amount <= 0) continue;
    const index = available.findIndex((e) =>
      matches(e, date, category, amount),
    );
    if (index < 0 && !current) continue;
    reserve(name, index, amount);
    if (
      index < 0 &&
      available.some((e) => e.Date === date && e.Minor === amount)
    )
      pending.at(-1).status = "Есть запись на ту же сумму. Проверь категорию";
  }

  const exceptions = [];
  for (const [date, category, amount] of tactics.exceptions || []) {
    if (monthOf(date) !== month) continue;
    const index = available.findIndex((e) =>
      matches(e, date, category, amount),
    );
    if (index >= 0) exceptions.push(...available.splice(index, 1));
  }
  return { spending: available, pending, exceptions };
}

function byCategory(entries) {
  const result = new Map();
  for (const { Category, Minor } of entries)
    result.set(Category, (result.get(Category) || 0) + Minor);
  return result;
}

function journalRecords(journal) {
  const records = new Map();
  for (const entry of journal.Entries || []) {
    if (
      entry.Date > journal.AsOf ||
      entry.Currency !== "THB" ||
      entry.Kind !== "expense"
    )
      continue;
    const period = monthOf(entry.Date);
    if (!records.has(period))
      records.set(period, { entries: [], transfers: 0, recorded: 0 });
    const record = records.get(period);
    if (!Number.isSafeInteger(entry.Minor)) continue;
    record.recorded += entry.Minor;
    const category = entry.Category?.trim() || "Без категории";
    if (/^(внутренние )?переводы?$/iu.test(category))
      record.transfers += entry.Minor;
    else record.entries.push({ ...entry, Category: category });
  }

  const months = new Map((journal.Months || []).map((m) => [m.Period, m]));
  const coverageMismatch = (period) => {
    const expected = months.get(period)?.Expenses?.THB;
    return (
      expected !== undefined &&
      expected !== (records.get(period)?.recorded || 0)
    );
  };
  return { records, coverageMismatch };
}

// Historical windows begin on the same calendar day where possible and have equal length.
export function estimateLiving(journal, snapshot, from, to) {
  const { records, coverageMismatch } = journalRecords(journal);
  const duration = (Date.parse(to) - Date.parse(from)) / 86400000;
  if (!Number.isInteger(duration) || duration < 0)
    return { median: null, samples: 0 };
  const startMonth = monthOf(from);
  const amounts = [];
  for (
    let offset = 1;
    offset <= (snapshot?.tactics?.historyMonths || historySize);
    offset++
  ) {
    const start = monthDate(startMonth, -offset);
    const period = start.toISOString().slice(0, 7);
    start.setUTCDate(Math.min(dayOf(from), daysInMonth(period)));
    const first = start.toISOString().slice(0, 10);
    const last = new Date(start.getTime() + duration * 86400000)
      .toISOString()
      .slice(0, 10);
    if (last >= from || last >= journal.AsOf) continue;

    const entries = [];
    let purchaseCount = 0;
    let covered = true;
    for (let i = 0; ; i++) {
      const month = monthDate(period, i).toISOString().slice(0, 7);
      if (month > monthOf(last)) break;
      const recorded = records.get(month)?.entries || [];
      if (!recorded.length || coverageMismatch(month)) {
        covered = false;
        break;
      }
      purchaseCount += recorded.filter(
        (e) => e.Date >= first && e.Date <= last,
      ).length;
      entries.push(...classify(recorded, month, snapshot, false).spending);
    }
    const periodRows = entries.filter((e) => e.Date >= first && e.Date <= last);
    if (
      covered &&
      purchaseCount &&
      adequate(periodRows, duration + 1, snapshot)
    )
      amounts.push(
        byCategory(
          periodRows.filter(
            (e) =>
              !snapshot?.tactics?.subscriptionReserve ||
              e.Category !== "Подписки",
          ),
        ),
      );
  }
  return {
    median:
      amounts.length >= 2
        ? sum([...new Set(amounts.flatMap((m) => [...m.keys()]))], (k) =>
            median(amounts.map((m) => m.get(k) || 0)),
          )
        : null,
    samples: amounts.length,
  };
}

export function forecastMonth(journal, snapshot) {
  const asOf = journal.AsOf;
  const month = monthOf(asOf);
  const day = dayOf(asOf);
  const remainingDays = daysInMonth(month) - day;
  const { records, coverageMismatch } = journalRecords(journal);
  const current = records.get(month);
  const classified = classify(current?.entries || [], month, snapshot, true);
  const latest =
    current?.entries.reduce(
      (last, entry) => (entry.Date > last ? entry.Date : last),
      "",
    ) || null;
  const history = Array.from(
    { length: snapshot?.tactics?.historyMonths || historySize },
    (_, i) => {
      const period = monthDate(month, -i - 1)
        .toISOString()
        .slice(0, 7);
      const entries = records.get(period)?.entries || [];
      if (
        !entries.length ||
        coverageMismatch(period) ||
        !adequate(entries, daysInMonth(period), snapshot)
      )
        return null;
      return {
        period,
        days: daysInMonth(period),
        entries: classify(entries, period, snapshot, false).spending,
      };
    },
  ).filter(Boolean);

  const through = Math.min(day, ...history.map((item) => item.days));
  const comparable = history.map(({ entries }) =>
    byCategory(entries.filter((entry) => dayOf(entry.Date) <= through)),
  );
  const tails = history
    .filter(
      (item) =>
        item.days > day &&
        adequate(
          item.entries.filter((e) => dayOf(e.Date) > day),
          item.days - day,
          snapshot,
        ),
    )
    .map(({ days, entries }) => ({
      days: days - day,
      amounts: byCategory(entries.filter((entry) => dayOf(entry.Date) > day)),
    }));
  const actual = byCategory(classified.spending);
  const comparableActual = byCategory(
    classified.spending.filter((entry) => dayOf(entry.Date) <= through),
  );
  const names = new Set([
    ...actual.keys(),
    ...history.flatMap(({ entries }) => entries.map((e) => e.Category)),
  ]);
  const categories = [...names]
    .map((name) => {
      const used = actual.get(name) || 0;
      const typical =
        comparable.length >= 2
          ? median(comparable.map((item) => item.get(name) || 0))
          : null;
      const rest =
        remainingDays === 0
          ? 0
          : tails.length >= 2
            ? median(
                tails.map(({ days, amounts }) =>
                  Math.round(((amounts.get(name) || 0) * remainingDays) / days),
                ),
              )
            : null;
      return {
        name,
        actual: used,
        typical,
        change:
          typical === null ? null : (comparableActual.get(name) || 0) - typical,
        remaining: rest,
      };
    })
    .sort(
      (a, b) =>
        b.actual + (b.remaining || 0) - (a.actual + (a.remaining || 0)) ||
        a.name.localeCompare(b.name, "ru"),
    );

  const completeEstimate =
    (remainingDays === 0 || tails.length >= 2) && !coverageMismatch(month);
  const usual = sum(categories, (item) => item.actual);
  const remaining = completeEstimate
    ? sum(categories, (item) => item.remaining)
    : null;
  const exceptions = sum(classified.exceptions, (item) => item.Minor);
  const required = sum(classified.pending, (item) => item.actual);
  const pending = sum(classified.pending, (item) => item.remaining);
  return {
    asOf,
    month,
    day,
    through,
    remainingDays,
    latest,
    history: history.map((item) => item.period),
    tailSamples: tails.length,
    categories,
    obligations: classified.pending,
    exceptions,
    exceptionCategories: byCategory(classified.exceptions),
    transfers: current?.transfers || 0,
    actual: usual + exceptions + required,
    remaining,
    pending,
    forecast:
      remaining === null
        ? null
        : usual + exceptions + required + pending + remaining,
    missingDetails: coverageMismatch(month),
  };
}

export function renderForecast(j, s, { box, line, el, content, table }) {
  const v = forecastMonth(j, s);
  const root = box(content, "Прогноз расходов · " + v.month);
  line(root, "Учтено к " + v.asOf, thb(v.actual));
  if (v.forecast !== null)
    line(
      root,
      v.remainingDays ? "Оценка на конец месяца" : "Итог с учётом обязательств",
      thb(v.forecast),
    );
  if (v.remaining !== null)
    line(
      root,
      "Ожидаемые повседневные расходы до конца месяца",
      thb(v.remaining),
    );
  if (v.pending) line(root, "Обязательства к сверке", thb(v.pending));
  if (v.transfers) line(root, "Переводы отдельно", thb(v.transfers));
  if (v.latest)
    root.append(el("p", "Последняя покупка в журнале за " + v.latest + "."));
  else
    root.append(
      el("p", "В текущем месяце в журнале пока нет покупок в батах."),
    );
  if (v.missingDetails)
    root.append(
      el(
        "p",
        "Детализация журнала расходится со сводкой. Итог месяца пока не рассчитан.",
        "bad",
      ),
    );
  else if (v.remaining === null)
    root.append(
      el(
        "p",
        "Для оценки оставшихся трат нужны записи минимум за два сопоставимых прошлых периода.",
        "bad",
      ),
    );
  if (v.history.length)
    root.append(
      el(
        "p",
        "История за " +
          v.history.join(", ") +
          ". Сравнение с 1 по " +
          v.through +
          "-е число.",
      ),
    );
  if (v.remainingDays && v.remaining !== null)
    root.append(
      el(
        "p",
        "Остаток оценён по " +
          v.tailSamples +
          " прошлым периодам с поправкой на разную длину месяцев.",
      ),
    );
  if (v.history.length > 0 && v.history.length < historySize)
    root.append(
      el(
        "small",
        "В одном или нескольких прошлых месяцах мало данных для сравнения.",
      ),
    );
  root.append(
    el(
      "small",
      "Расчёт учитывает покупки из журнала и отмеченные семейные обязательства. Пропущенные записи могут менять итог.",
    ),
  );

  if (s?.tactics?.minCoverage)
    root.append(
      el(
        "small",
        "В расчёт берём периоды с записями хотя бы за половину дней. Это не гарантирует полноту журнала.",
      ),
    );
  if (v.categories.length) {
    const categories = box(content, "Повседневные расходы");
    table(
      categories,
      [
        "Категория",
        "Учтено",
        "Обычно за те же дни",
        "Разница за те же дни",
        "До конца месяца",
        "Оценка за месяц",
      ],
      v.categories.map((item) => [
        item.name,
        thb(item.actual),
        item.typical === null ? "—" : thb(item.typical),
        change(item.change),
        item.remaining === null ? "—" : thb(item.remaining),
        item.remaining === null ? "—" : thb(item.actual + item.remaining),
      ]),
    );
    const drivers = v.categories
      .filter((item) => item.change)
      .sort((a, b) => Math.abs(b.change) - Math.abs(a.change))
      .slice(0, 3);
    if (drivers.length)
      categories.append(
        el(
          "p",
          "Наибольшие изменения за те же дни · " +
            drivers
              .map((item) => item.name + " " + change(item.change))
              .join(" · ") +
            ".",
        ),
      );
  }
  if (v.obligations.length) {
    const obligations = box(content, "Обязательные платежи");
    table(
      obligations,
      ["Платёж", "Учтено", "К сверке", "Статус"],
      v.obligations.map((item) => [
        item.name,
        thb(item.actual),
        thb(item.remaining),
        item.status,
      ]),
    );
  }
  if (v.exceptionCategories.size) {
    const exceptions = box(content, "Разовые расходы · " + thb(v.exceptions));
    for (const [name, amount] of v.exceptionCategories)
      line(exceptions, name, thb(amount));
    exceptions.append(
      el(
        "small",
        "Разовые покупки входят в итог месяца. База сравнения повседневных расходов исключает отмеченные разовые покупки.",
      ),
    );
  }
}
