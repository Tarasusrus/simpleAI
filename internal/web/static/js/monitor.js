const format = new Intl.NumberFormat("ru-RU", { maximumFractionDigits: 2 });
const thb = (n) => format.format(n / 100) + " ฿";
export function spending(j, s) {
  const t = s.tactics,
    month = j.AsOf.slice(0, 7);
  const rows = (j.Entries || []).filter(
    (e) =>
      e.Date.startsWith(month) && e.Kind === "expense" && e.Currency === "THB",
  );
  const used = s.limits.map(() => 0);
  let rentFound = false;
  for (const e of rows) {
    let i = s.limits.findIndex((x) => x[2].includes(e.Category));
    if (!rentFound && e.Category === "Жильё" && e.Minor === t.rent) {
      i = 0;
      rentFound = true;
    }
    if (i < 0) i = s.limits.findIndex((x) => x[2].includes("*"));
    if (i >= 0) used[i] += e.Minor;
  }
  const missingRent = !rentFound && month === t.rentPaid;
  if (missingRent) used[0] = t.rent;
  const total = used.reduce((a, b) => a + b, 0),
    reserved = rentFound || missingRent ? 0 : t.rent;
  const day = +j.AsOf.slice(8),
    days = new Date(
      Date.UTC(+month.slice(0, 4), +month.slice(5), 0),
    ).getUTCDate();
  const left = month < t.start ? null : t.budget - total - reserved;
  const daily = Math.floor(Math.max(0, left) / (days - day + 1) / 100);
  return {
    total,
    used,
    missingRent,
    reserved,
    left,
    daily,
    day,
    days,
    month,
    rentFound,
  };
}
export function headline(j, s) {
  if (!s?.limits || !s.tactics) return "Открыть аналитику журнала";
  const v = spending(j, s);
  if (v.left === null)
    return (
      v.month + " · расходы " + thb(v.total) + " · бюджет с " + s.tactics.start
    );
  return (
    v.month +
    " · " +
    thb(v.total) +
    " из " +
    thb(s.tactics.budget) +
    " · " +
    (v.left < 0
      ? "сверх плана " + thb(-v.left)
      : "остаток после аренды " + thb(v.left))
  );
}
export function monitorView(j, s, m, { box, line, el, content, table }) {
  const root = box(content, "Мониторинг семьи");
  if (m) {
    const lag = Date.now() - Date.parse(m.Checked);
    root.append(
      el(
        "p",
        "Фоновая проверка журнала " +
          m.Checked.slice(0, 16).replace("T", " ") +
          " · Бангкок. Последняя запись " +
          (m.LastEntry || "отсутствует") +
          "." +
          (lag > 35 * 60000 ? " Проверка задерживается." : ""),
        lag > 35 * 60000 ? "bad" : "good",
      ),
    );
  } else
    root.append(el("p", "Сводка при открытии. Фоновый отчёт пока недоступен."));
  if (s?.limits && s.tactics) {
    const t = s.tactics,
      v = spending(j, s);
    root.append(el("strong", headline(j, s), v.left < 0 ? "bad" : "good"));
    root.append(
      el(
        "small",
        "По журналу в батах." +
          (v.missingRent
            ? " Добавлена оплаченная аренда по подтверждению семьи."
            : "") +
          (v.reserved
            ? " Аренда зарезервирована отдельно, оплата не подтверждена."
            : "") +
          (v.rentFound ? " Аренда определена по сумме в категории жилья." : ""),
      ),
    );
    const today = new Map();
    for (const e of j.Entries || []) {
      if (e.Date === j.AsOf && e.Kind === "expense" && e.Currency === "THB")
        today.set(e.Category, (today.get(e.Category) || 0) + e.Minor);
    }
    line(
      root,
      "Сегодня по журналу",
      thb([...today.values()].reduce((a, b) => a + b, 0)),
    );
    for (const [name, n] of today) line(root, name, thb(n));
    if (j.AsOf >= t.dailyStart && j.AsOf < t.rentDate) {
      const spent = (j.Entries || [])
        .filter(
          (e) =>
            e.Kind === "expense" &&
            e.Currency === "THB" &&
            e.Date >= t.dailyStart &&
            e.Date <= j.AsOf,
        )
        .reduce((a, e) => a + e.Minor, 0);
      const elapsed =
        1 +
        Math.round((Date.parse(j.AsOf) - Date.parse(t.dailyStart)) / 86400000);
      const room = elapsed * t.cautious - spent;
      line(
        root,
        "Отдельный лимит с " + t.dailyStart + " до аренды",
        thb(t.cautious) + " / день",
      );
      line(root, "Записано с начала периода", thb(spent));
      line(
        root,
        room < 0 ? "Превышение за период" : "Остаток лимита по сегодня",
        thb(Math.abs(room)),
      ).classList.add(room < 0 ? "bad" : "good");
      root.append(
        el(
          "small",
          "Этот лимит действует при сохранении оценочного остатка наличных. Он не добавляется к месячному бюджету.",
        ),
      );
    }
    if (j.AsOf > t.asOf)
      root.append(
        el(
          "p",
          "Остатки счетов на " +
            t.asOf +
            ". Новые операции в журнале не подтверждают банковский баланс.",
          "bad",
        ),
      );
    const categories = box(content, "План и факт · " + v.month);
    if (v.left === null)
      categories.append(
        el("small", "Факт за месяц. Бюджет начнёт действовать с " + t.start),
      );
    s.limits.forEach(([name, budget], i) => {
      const n = v.used[i],
        over = v.left !== null && n > budget;
      if (v.left === null) {
        line(categories, name, thb(n));
        return;
      }
      line(categories, name, thb(n) + " / " + thb(budget)).classList.add(
        over ? "bad" : "normal",
      );
      const bar = el("progress");
      bar.max = budget;
      bar.value = Math.min(n, budget);
      bar.setAttribute("aria-label", name);
      if (over) bar.className = "high";
      categories.append(bar);
    });
    categories.append(
      el(
        "small",
        "Нерегулярные расходы остаются в исходных категориях. Фонд показан как запас. Переводы и неполные записи могут влиять на итог.",
      ),
    );
    const dates = box(content, "Сроки для проверки");
    const next = new Date(j.AsOf + "T00:00:00Z");
    next.setUTCDate(t.rentDay);
    if (next.toISOString().slice(0, 10) < j.AsOf)
      next.setUTCMonth(next.getUTCMonth() + 1);
    const events = [
      ...(s.events || []),
      [next.toISOString().slice(0, 10), "Аренда", t.rent, "THB"],
    ];
    for (const [d, k, n, u] of events.sort((a, b) =>
      a[0].localeCompare(b[0]),
    )) {
      const distance = Math.round(
        (Date.parse(d) - Date.parse(j.AsOf)) / 86400000,
      );
      if (distance < -7) continue;
      line(
        dates,
        d + " · " + k + (distance < 0 ? " · дата прошла" : ""),
        n ? format.format(n / 100) + " " + u : "Уточнить",
      ).classList.add(distance >= 0 && distance <= 3 ? "soon" : "normal");
    }
    dates.append(
      el(
        "small",
        "Это календарь плана. Проверяй факт оплаты в банке. Срок сам по себе не означает просрочку.",
      ),
    );
  }
  if (!m) return;
  const reports = box(content, "Автоматические отчёты");
  const names = {
    day: "Сегодня",
    week: "Неделя",
    month: "Месяц",
    quarter: "Квартал",
    yesterday: "Вчера",
    previousWeek: "Прошлая неделя",
    previousMonth: "Прошлый месяц",
    previousQuarter: "Прошлый квартал",
  };
  const totals = (x) =>
    Object.entries(x)
      .map(([u, n]) => format.format(n / 100) + " " + u)
      .join(" · ") || "—";
  table(
    reports,
    ["Период", "Даты", "Записей", "Приход", "Расход"],
    m.Periods.map((p) => [
      names[p.Kind],
      p.From + " — " + p.To,
      p.Count,
      totals(p.Income),
      totals(p.Expenses),
    ]),
  );
  reports.append(
    el(
      "small",
      "Суммы по записям журнала, включая записанные переводы. Текущие периоды неполные. Обновление каждые 15 минут.",
    ),
  );
}
