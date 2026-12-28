const number = new Intl.NumberFormat("ru-RU", { maximumFractionDigits: 2 });
const monthOf = (date) => date?.slice(0, 7);
function nextMonth(month) {
  const d = new Date(month + "-01T00:00:00Z");
  d.setUTCMonth(d.getUTCMonth() + 1);
  return monthOf(d.toISOString());
}
function subject(name) {
  const label = name.toLowerCase().split("·")[0].trim();
  if (/аренд/.test(label) && /байк|мото|скутер/.test(label)) return "байк";
  if (/^(аренда|квартплата)$|аренд.*(квартир|жиль|дом)/.test(label))
    return "жильё";
  if (/^сбер(?:банк)?(?:$|[ ·:—-])|кредит.*сбербанк/.test(label)) return "сбер";
  if (/телефон|мобильная связь/.test(label)) return "телефон";
  return label;
}
function amountText(r) {
  return r.amount == null
    ? "Уточнить"
    : number.format(r.amount) + " " + r.currency;
}
function calendarRows(j, s, windowData) {
  const month = monthOf(windowData?.meta?.today || j.AsOf);
  const t = s?.tactics || {};
  let rows = (s?.events || []).map(
    ([date, name, minor, currency, category]) => {
      const paid =
        category &&
        minor > 0 &&
        j.Entries?.some(
          (e) =>
            e.Kind === "expense" &&
            e.Date === date &&
            e.Category === category &&
            e.Currency === currency &&
            e.Minor === minor,
        );
      return {
        date,
        name,
        amount: minor > 0 ? minor / 100 : null,
        currency,
        paid,
        note: "Семейный план",
      };
    },
  );
  const paidMonths = new Set([t.rentPaid]);
  for (const e of j.Entries || []) {
    if (
      e.Kind === "expense" &&
      e.Currency === "THB" &&
      e.Category === "Жильё" &&
      e.Minor === t.rent
    )
      paidMonths.add(monthOf(e.Date));
  }
  const rentDay = t.rentDay || Number(t.rentDate?.slice(8));
  const rentDate = (m) => m + "-" + String(rentDay).padStart(2, "0");
  const rent = (m) => ({
    date: rentDate(m),
    name: "Аренда жилья",
    amount: t.rent / 100,
    currency: "THB",
    note: "Семейный план",
  });
  if (rentDay && t.rent > 0) {
    let m = month;
    if (paidMonths.has(m)) m = nextMonth(m);
    rows = rows.filter(
      (r) =>
        subject(r.name) !== "жильё" ||
        (!paidMonths.has(monthOf(r.date)) && monthOf(r.date) !== m),
    );
    rows.push(rent(m));
  }
  const family = [...rows];
  const seen = new Set();
  for (const r of [
    ...(windowData?.timeline || []),
    ...(windowData?.next?.items || []),
    ...(windowData?.later || []).flatMap((m) => m.items || []),
    ...(windowData?.inbox || []),
  ]) {
    if (r.kind !== "payment" || (r.key && seen.has(r.key))) continue;
    seen.add(r.key);
    const kind = subject(r.name);
    const m = monthOf(r.date);
    if (kind === "жильё" && m && paidMonths.has(m)) continue;
    let match = family.find(
      (f) => subject(f.name) === kind && f.date === r.date,
    );
    if (!match && m && ["байк", "жильё", "телефон", "сбер"].includes(kind))
      match = family.find(
        (f) => subject(f.name) === kind && monthOf(f.date) === m,
      );
    if (!match && m && kind === "жильё" && rentDay && t.rent > 0) {
      match = rent(m);
      family.push(match);
      rows.push(match);
    }
    const live = {
      date: r.date,
      name: r.name,
      amount: r.amount,
      currency: windowData.meta.cur,
      note: "Календарь приложения",
    };
    if (match) {
      if (
        match.date !== r.date ||
        match.amount !== live.amount ||
        match.currency !== live.currency
      )
        match.note =
          "По семейному плану. В приложении " +
          r.date +
          ", " +
          amountText(live) +
          " в валюте показа. Сверить запись.";
    } else rows.push({ ...live, additional: true });
  }
  return rows.filter((r) => !r.paid);
}

export function additionalCalendarPayments(j, s, windowData) {
  return calendarRows(j, s, windowData).filter((r) => r.additional);
}

export function renderCalendar(
  j,
  s,
  windowData,
  { box, line, el, content, table },
) {
  const root = box(content, "Платёжный календарь");
  const today = windowData?.meta?.today || j.AsOf;
  if (!today) return;
  const month = monthOf(today);
  const day = Number(today.slice(8));
  const salaryMonth = day <= 20 ? month : nextMonth(month);
  const first = day <= 10 || day > 20;
  const planned = s?.tactics?.incomeWindow;
  const [start, end] =
    planned?.length === 2 && planned[1] >= today
      ? planned
      : [
          salaryMonth + (first ? "-05" : "-15"),
          salaryMonth + (first ? "-10" : "-20"),
        ];
  line(root, "Следующее окно зарплаты", start + " — " + end);
  root.append(
    el(
      "p",
      "Обычные даты выплат — 5–10 и 15–20 числа. Проверь фактическое зачисление. До подтверждения планируй расходы из текущих остатков.",
    ),
  );
  if (!windowData)
    root.append(
      el("p", "Календарь приложения недоступен. Показан семейный план."),
    );
  const rows = calendarRows(j, s, windowData);
  rows.sort((a, b) => (a.date || "~").localeCompare(b.date || "~"));
  const details = (r) => [
    r.date || "Без даты",
    r.name,
    amountText(r),
    r.note +
      (r.date && r.date < today ? " · срок прошёл, проверить оплату" : ""),
  ];
  for (const [title, group] of [
    [
      "До конца ближайшего окна зарплаты",
      rows.filter((r) => r.date && r.date <= end),
    ],
    ["Позже или без даты", rows.filter((r) => !r.date || r.date > end)],
  ]) {
    root.append(el("h3", title));
    if (group.length)
      table(
        root,
        ["Срок", "Что сделать", "Сумма", "Контроль"],
        group.map(details),
      );
    else root.append(el("p", "Записей нет."));
  }
}
