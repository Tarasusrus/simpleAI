import { initToken, getAnalytics, getWindow } from "./api.js";
import { monitorView } from "./monitor.js";
import { renderForecast, estimateLiving } from "./forecast.js";
import { renderCalendar, additionalCalendarPayments } from "./calendar-view.js";
import { runway } from "./liquidity.js";
initToken();
const offline = false;
const el = (tag, text, cls) => {
  const x = document.createElement(tag);
  if (text != null) x.textContent = text;
  if (cls) x.className = cls;
  return x;
};
const content = document.querySelector("#content"),
  nav = document.querySelector("nav"),
  stamp = document.querySelector("#stamp");
const nf = new Intl.NumberFormat("ru-RU", { maximumFractionDigits: 2 });
const cash = (n, c = "RUB") =>
  nf.format(n / 100) + " " + (c === "THB" ? "฿" : "₽");
function box(parent, title, cls) {
  const x = el("section", null, cls);
  x.append(el("h2", title));
  parent.append(x);
  return x;
}
function line(parent, title, value) {
  const x = el("div", null, "line");
  x.append(el("span", title), el("b", value));
  parent.append(x);
  return x;
}
function table(parent, heads, rows) {
  const scroll = el("div", null, "scroll"),
    t = el("table");
  scroll.tabIndex = 0;
  for (const [i, row] of [heads, ...rows].entries()) {
    const tr = el("tr");
    for (const col of row) tr.append(el(i ? "td" : "th", col));
    t.append(tr);
  }
  scroll.append(t);
  parent.append(scroll);
}
function field(parent, name, initial) {
  const l = el("label", name),
    x = el("input");
  x.type = "number";
  x.min = 0;
  x.step = "any";
  x.value = initial;
  l.append(x);
  parent.append(l);
  return x;
}
function pick(parent, items) {
  const x = el("select");
  for (const [value, name] of items) x.add(new Option(name, value));
  parent.append(x);
  return x;
}
const val = (x) => Math.min(1e9, Math.max(0, x.valueAsNumber || 0));
function bridge(s, j, w) {
  const t = s.tactics;
  const nextPayment = s.payments.find(([d]) => d >= j.AsOf);
  if (nextPayment) {
    const [d, name, amount] = nextPayment;
    const priority = box(content, "Ближайший платёж · " + d, "priority");
    priority.append(
      el("strong", cash(amount)),
      el("p", name),
      el(
        "small",
        "Сумма по сверке от " +
          t.asOf +
          ". Проверь остаток платежа и зачисление в банке. Если уже оплачено, повторно не переводи.",
      ),
    );
  }
  const wrap = box(content, "До следующей зарплаты", "hero");
  const extra = additionalCalendarPayments(j, s, w);
  const base = runway(j, s, extra);
  if (!base) {
    wrap.append(
      el(
        "p",
        "Нужна новая сверка остатков и обязательств. Последний расчёт на " +
          t.asOf +
          ".",
      ),
    );
    return;
  }
  const shift = (date, n) =>
    new Date(Date.parse(date) + n * 86400000).toISOString().slice(0, 10);
  const first = shift(j.AsOf, 1),
    last = shift(base.end, -1);
  const estimate =
    first <= last
      ? estimateLiving(j, s, first, last)
      : { median: 0, samples: 0 };
  const out = el("div"),
    details = el("details"),
    c = el("div", null, "controls");
  details.append(el("summary", "Проверить расчёт и изменить сценарий"), c);
  wrap.append(
    el(
      "small",
      "Окно выплаты " +
        t.incomeWindow.join(" — ") +
        ". Будущая зарплата не включена.",
    ),
    out,
    details,
  );
  const fx = field(c, "₽ за бат", s.fx / 100),
    local = field(c, "Баты на дату сверки", s.baht / 100),
    additional = field(c, "Другие расходы, ฿", 0);
  const living = field(
    c,
    "На повседневные расходы, ฿",
    (estimate.median || 0) / 100,
  );
  if (estimate.median == null) living.value = "";
  function draw() {
    out.replaceChildren();
    const r = runway(
      j,
      s,
      extra,
      Math.round(val(fx) * 100),
      Math.round(val(local) * 100),
    );
    if (!r) {
      out.append(el("p", "Укажи курс больше нуля."));
      return;
    }
    const available = r.left - Math.round(val(additional) * 100);
    const balance = available - Math.round(val(living) * 100);
    const hasEstimate =
      first <= last && living.value !== "" && living.validity.valid;
    out.append(
      el(
        "p",
        hasEstimate
          ? "Сценарий к концу окна выплаты · " +
              (balance < 0 ? "возможная нехватка" : "возможный остаток")
          : "После известных платежей, до бытовых расходов",
      ),
      el(
        "strong",
        cash(hasEstimate ? Math.abs(balance) : available, "THB"),
        hasEstimate && balance < 0 ? "bad" : "",
      ),
    );
    line(out, "После кредитов, остатка карты и подписок", cash(r.afterRub));
    line(out, "Резерв в батах, включая жильё", cash(r.reserved, "THB"));
    line(out, "Учтено по журналу с " + r.start, cash(r.spent, "THB"));
    if (hasEstimate)
      line(
        out,
        "На жизнь с " + first + " по " + last,
        cash(Math.round(val(living) * 100), "THB"),
      );
    if (estimate.median != null && estimate.samples)
      out.append(
        el(
          "small",
          "Сумма медиан по категориям без подписок. Сопоставимых периодов (" +
            estimate.samples +
            ").",
        ),
      );
    if (!hasEstimate)
      out.append(
        el("p", "Недостаточно сопоставимых периодов. Введи сумму в сценарии."),
      );
    out.append(
      el(
        "p",
        "Расчёт по остаткам на " +
          r.start +
          ". Баты включают оценку кошелька и наличных. Сверь их перед решением о покупке.",
      ),
    );
    if (t.subscriptionReserve)
      out.append(
        el(
          "small",
          "Расчёт консервативный. Резерв на подписки в рублях может пересекаться с календарём. Проверь список в деталях.",
        ),
      );
    if (r.openingDay)
      out.append(
        el(
          "small",
          "Все траты дня сверки вычтены. Если они уже вошли в остатки, разница до " +
            cash(r.openingDay, "THB") +
            ".",
        ),
      );
    if (r.possible)
      out.append(
        el(
          "small",
          "Возможные совпадения с планом на " +
            cash(r.possible, "THB") +
            " учтены один раз. Проверь оплату.",
        ),
      );
    if (r.transfers)
      out.append(
        el(
          "small",
          "Отдельно проверь переводы на " + cash(r.transfers, "THB") + ".",
        ),
      );
    if (!w || r.pending)
      out.append(
        el(
          "p",
          !w
            ? "Использован только семейный план."
            : "В календаре есть платежи без даты, цены или с прошедшим сроком. Они требуют сверки.",
        ),
      );
  }
  c.oninput = draw;
  draw();
  for (const x of base.obligations)
    line(details, x.date + " · " + x.name, cash(x.n, "THB"));
  details.append(
    el(
      "small",
      "Изменения действуют только в этом сценарии. Рублёвые платежи и расходы в батах показаны раздельно.",
    ),
  );
}
function sourcesView(s, j) {
  const root = box(content, "Когда проверяли остатки");
  for (const [name, date, note] of s.tactics.sourceDates || [])
    line(root, name + " · " + note, date || "Уточнить").classList.add(
      !date || date < j.AsOf ? "soon" : "normal",
    );
  root.append(
    el(
      "small",
      "Журнал обновляется отдельно. Даты банков меняются после сверки. Неподтверждённые счета не прибавлены.",
    ),
  );
}
function patterns(j) {
  const root = box(content, "Как меняются расходы");
  const units = Object.keys(j.Pace || {}).sort((a, b) =>
    a === "THB" ? -1 : b === "THB" ? 1 : a.localeCompare(b),
  );
  if (!units.length) {
    root.append(el("p", "Пока нет расходов для сравнения"));
    return;
  }
  const unit = pick(
    root,
    units.map((x) => [x, x]),
  );
  unit.setAttribute("aria-label", "Валюта сравнения");
  const body = el("div");
  root.append(body);
  function render() {
    body.replaceChildren();
    const c = j.Pace[unit.value],
      money = (n) => nf.format(n / 100) + " " + unit.value;
    body.append(
      el(
        "p",
        "С 1 по " +
          c.Through +
          " число текущего месяца и те же дни трёх предыдущих. Учитываются только записи журнала.",
      ),
    );
    line(body, "Записано", money(c.Current));
    if (c.History < 3) {
      body.append(
        el(
          "p",
          "В одном из трёх прошлых периодов нет записей. Сравнение неполное.",
        ),
      );
      return;
    }
    line(body, "Медиана прошлых периодов", money(c.Median));
    const change = c.Current - c.Median;
    line(
      body,
      "Изменение",
      (change > 0 ? "+" : "") + money(change),
    ).classList.add(change > 0 ? "bad" : "good");
    table(
      body,
      ["Категория", "Сейчас", "Медиана", "Разница"],
      c.Changes.filter((r) => r.Current || r.Median).map((r) => [
        r.Category,
        ...[r.Current, r.Median, r.Current - r.Median].map(money),
      ]),
    );
    body.append(
      el(
        "small",
        "Медианы категорий считаются отдельно и могут не складываться в общую медиану. Разовые покупки и пропуски записей влияют на сравнение.",
      ),
    );
  }
  unit.onchange = render;
  render();
}
function ownership() {
  const panel = box(content, "Покупка или аренда");
  panel.append(
    el(
      "p",
      "Все суммы в одной валюте. Цены и срок вводятся для конкретной покупки. Возвратный залог влияет на деньги в момент сделки.",
    ),
  );
  const c = el("div", null, "controls"),
    out = el("div");
  panel.append(c, out);
  const price = field(c, "Цена покупки", 0),
    fees = field(c, "Оформление, проценты и ремонт", 0),
    resale = field(c, "Продажа в конце срока", 0),
    monthly = field(c, "Содержание в месяц", 0),
    rent = field(c, "Аренда в месяц", 0),
    deposit = field(c, "Возвратный залог", 0),
    term = field(c, "Месяцев", 12),
    available = field(c, "Свободно сверх резерва и платежей", 0);
  function draw() {
    out.replaceChildren();
    const n = val(term);
    if (!Number.isInteger(n) || !n || !val(price) || !val(rent)) {
      out.append(el("p", "Укажи цену покупки, аренду и целое число месяцев."));
      return;
    }
    const buy = val(price) + val(fees) + n * val(monthly) - val(resale),
      lease = n * val(rent),
      delta = lease - buy;
    line(out, "Расходы за срок владения", nf.format(buy));
    line(out, "Аренда за тот же срок", nf.format(lease));
    line(
      out,
      delta > 0
        ? "Покупка дешевле"
        : delta < 0
          ? "Аренда дешевле"
          : "Стоимость одинакова",
      nf.format(Math.abs(delta)),
    );
    for (const [name, needed] of [
      ["Покупка с запасом на расходы", val(price) + val(fees) + val(monthly)],
      ["Аренда с залогом", val(rent) + val(deposit)],
    ]) {
      const gap = val(available) - needed;
      line(
        out,
        name,
        (gap < 0 ? "Не хватает " : "Остаётся ") + nf.format(Math.abs(gap)),
      ).classList.add(gap < 0 ? "bad" : "good");
    }
  }
  c.oninput = draw;
  draw();
}

function overview(s, j) {
  const due = s.payments.reduce((n, p) => n + p[2], 0);
  const hero = box(
    content,
    "Покрытие платежей · " + (s.checks?.[0][1].slice(0, 10) || s.asOf),
    "hero",
  );
  const caption = el("small"),
    answer = el("strong"),
    controls = el("div", null, "controls");
  hero.append(
    caption,
    answer,
    el("p", "Счета в рублях " + cash(s.cash) + " · две цели " + cash(due)),
    controls,
  );
  const pay = field(controls, "Новое поступление до платежей, ₽", 0),
    reserve = field(controls, "Оставить на жизнь и резерв, ₽", 0);
  function calc() {
    const n =
      s.cash +
      Math.round(val(pay) * 100) -
      Math.round(val(reserve) * 100) -
      due;
    caption.textContent =
      n < 0
        ? "Не хватает до двух целей"
        : "После двух целей и резерва останется";
    answer.textContent = cash(Math.abs(n));
    answer.className = n < 0 ? "bad" : "";
  }
  controls.oninput = calc;
  calc();
  hero.append(
    el(
      "p",
      "Для полного покрытия использованного лимита добавь остаток сверх льготного платежа. Сценарий не выполняет платежи.",
    ),
  );
  if (s.checks) {
    const checks = box(content, "Последняя проверка");
    for (const [b, when, v, gap, note] of s.checks) {
      const unit = b === "TrueMoney" ? "THB" : "RUB";
      line(checks, b + " · " + when, cash(v, unit));
      checks.append(
        el("p", note + (gap ? " Разница с реестром " + cash(gap, unit) : "")),
      );
    }
    checks.append(
      el(
        "small",
        "Остальные остатки и история по месяцам основаны на выписках до " +
          s.asOf +
          ". Вводить уже учтённые поступления повторно не нужно.",
      ),
    );
    if (s.recent?.length)
      table(
        checks,
        ["Время", "Источник", "Сумма", "Операция", "Журнал"],
        s.recent.map(([d, b, v, k, t]) => [
          d,
          b,
          cash(v, b === "TrueMoney" ? "THB" : "RUB"),
          k,
          t || "Без пары",
        ]),
      );
  }
  const grid = el("div", null, "grid");
  content.append(grid);
  const cal = box(grid, "Платежи на дату сверки");
  for (const [d, k, n] of s.payments) line(cal, d + " · " + k, cash(n));
  if (s.tactics?.cardExtra)
    line(
      cal,
      "После двух целей и остатка карты",
      cash(s.cash - due - s.tactics.cardExtra),
    );
  if (s.creditCheck) cal.append(el("p", s.creditCheck));
  cal.append(
    el("p", "Сверь сроки и доступные остатки в банках перед оплатой."),
  );
  const assets = box(grid, "Отдельно от рублёвых счетов");
  line(assets, "Баты с наличными", cash(s.baht, "THB"));
  line(assets, "Инвестиции", cash(s.assets));
  line(assets, "Вернуть родителям", cash(s.parents));
  if (!s.months?.length) return;
  const trend = box(content, "От зарплаты до остатка");
  trend.append(
    el(
      "p",
      "Сальдо учитывает потоки по четырём рублёвым счетам, включая кредитку. Внутренние переводы остаются у семьи. Для оценки общих трат нужна вторая сторона.",
    ),
  );
  table(
    trend,
    [
      "Месяц",
      "Зарплата ₽",
      "Внутри семьи ₽",
      "Проценты карты ₽",
      "Сальдо ₽",
      "Журнал ฿",
    ],
    s.months.map((r) => [
      r[0],
      ...[1, 3, 5, 6, 7].map((i) => nf.format(r[i] / 100)),
    ]),
  );
  trend.append(
    el(
      "small",
      "Первый и последний месяцы могут быть неполными. В журнале показаны записанные расходы в батах.",
    ),
  );
}
function journal(j) {
  const months = j.Months.slice().reverse(),
    c = el("div", null, "controls");
  content.append(c);
  const cur = pick(c, [
    ["THB", "Баты"],
    ["RUB", "Рубли"],
  ]);
  cur.setAttribute("aria-label", "Валюта");
  const out = el("div");
  content.append(out);
  function render() {
    out.replaceChildren();
    const unit = cur.value;
    const max = Math.max(1, ...months.map((m) => m.Expenses[unit] || 0));
    for (const m of months) {
      const n = m.Expenses[unit] || 0;
      const det = el("details");
      det.open = m === months[0];
      out.append(det);
      const sum = el(
        "summary",
        m.Period +
          "　" +
          cash(n, unit) +
          (m === months[0] ? " · по дату журнала" : ""),
      );
      const p = el("progress");
      p.max = max;
      p.value = n;
      p.setAttribute("aria-label", "Расходы относительно максимума");
      det.append(
        sum,
        p,
        el("small", "Поступления " + cash(m.Income[unit] || 0, unit)),
      );
      for (const [cat, v] of Object.entries(m.Categories[unit] || {}).sort(
        (a, b) => b[1] - a[1],
      )) {
        const group = el("details");
        group.append(el("summary", cat + " · " + cash(v, unit)));
        det.append(group);
        for (const e of j.Entries || []) {
          if (
            e.Date.slice(0, 7) !== m.Period ||
            e.Currency !== unit ||
            e.Category !== cat ||
            e.Kind !== "expense"
          )
            continue;
          const row = line(group, e.Date, cash(e.Minor, unit));
          if (!offline) {
            const a = el("a", "Открыть");
            a.href = "/transactions?focus=" + encodeURIComponent(e.ID);
            row.append(a);
          }
        }
      }
    }
  }
  cur.onchange = render;
  render();
}
function strategy(s) {
  const title = box(content, "Как изменится план за 12 месяцев");
  title.append(
    el(
      "p",
      "Расчёт с января после декабрьского взноса кредита. Ставка " +
        s.annual / 100 +
        "% годовых. По умолчанию остаток карты нулевой — это условие, а не факт. При наличии долга внеси его и ставку ниже. Изменения действуют только на экране.",
    ),
  );
  const sel = pick(
    title,
    s.scenarios.map((p, i) => [i, p.title]),
  );
  sel.selectedIndex = 1;
  sel.setAttribute("aria-label", "Сценарий");
  const c = el("div", null, "controls");
  title.append(c);
  const income = field(c, "Доход в месяц, ₽", s.target / 100),
    fx = field(c, "Рублей за бат", s.fx / 100),
    life = field(c, "На жизнь с арендой, ฿", 0),
    extra = field(c, "Доплата по кредиту до, ₽", 0),
    card = field(c, "Долг карты на 1 января, ₽", 0),
    apr = field(c, "Ставка карты, % годовых", 0);
  const floor = field(
    c,
    "Сохранить до доплат, ₽",
    (s.tactics?.reserve || 0) / 100,
  );
  const result = el("div");
  content.append(result);
  function compute() {
    result.replaceChildren();
    if (!val(fx) || !val(life) || val(apr) > 1000) {
      result.append(el("p", "Проверь курс, лимит и ставку."));
      return;
    }
    let principal = s.starting,
      parents = s.parents,
      debt = Math.round(val(card) * 100),
      saved = 0,
      interest = 0,
      end = null,
      lowest = Infinity;
    const rows = [];
    for (let m = 1; m <= 12; m++) {
      const bankInterest = Math.round((principal * s.annual) / 120000),
        cardInterest = Math.round((debt * val(apr)) / 1200);
      debt += cardInterest;
      principal += bankInterest;
      interest += bankInterest + cardInterest;
      const family = Math.min(
        parents,
        Math.ceil(s.parents / (s.tactics?.familyMonths || 9)),
      );
      parents -= family;
      const due = Math.min(principal, s.payments[1][2]);
      principal -= due;
      let free =
        Math.round(val(income) * 100) -
        s.subscriptions -
        Math.round(val(life) * val(fx) * 100) -
        due -
        family;
      const toCard = Math.min(Math.max(0, free), debt);
      debt -= toCard;
      free -= toCard;
      const pre = Math.min(
        principal,
        Math.max(0, free),
        Math.max(0, saved + free - Math.round(val(floor) * 100)),
        Math.round(val(extra) * 100),
      );
      principal -= pre;
      free -= pre;
      saved += free;
      if (!principal && !end) end = m;
      lowest = Math.min(lowest, free);
      rows.push([
        m,
        ...[family, toCard, due + pre, free, principal, debt].map((n) =>
          nf.format(n / 100),
        ),
      ]);
    }
    const stats = box(result, "Итог сценария");
    if (s.tactics) {
      const variable = val(life) * 100 - s.tactics.rent - s.tactics.irregular;
      line(
        stats,
        "На месяц после аренды и фонда нерегулярных расходов",
        variable < 0
          ? "Лимит ниже фиксированных расходов"
          : cash(variable, "THB"),
      );
      stats.append(
        el(
          "small",
          "Аренда " +
            cash(s.tactics.rent, "THB") +
            ", фонд " +
            cash(s.tactics.irregular, "THB") +
            " в месяц. Доплаты не затрагивают выбранный запас.",
        ),
      );
    }

    line(stats, "Изменение запаса за год", cash(saved));
    line(stats, "Худший месяц", cash(lowest)).classList.add(
      lowest < 0 ? "bad" : "good",
    );
    line(stats, "Проценты по долгам", cash(interest));
    line(
      stats,
      "Кредит",
      end ? "Закрытие · месяц " + end : "Останется " + cash(principal),
    );
    line(stats, "Карта на конец года", cash(debt));
    stats.append(
      el(
        "p",
        "Подписки " +
          cash(s.subscriptions) +
          " в месяц. Родителям до конца сентября. Остаток сначала направляется на карту, затем на доплату по кредиту. Проценты по месячной ставке, без новых займов и доходности. График банка и минимум карты требуют отдельной сверки.",
      ),
    );
    if (lowest < 0 || debt || (val(card) && !val(apr)))
      stats.append(
        el(
          "p",
          "Проверь нехватку денег, платёж и ставку карты. Нулевую ставку нельзя предполагать без подтверждения.",
          "bad",
        ),
      );
    table(
      stats,
      [
        "Мес.",
        "Родителям ₽",
        "На карту ₽",
        "Кредит ₽",
        "В запас ₽",
        "Долг Кредит ₽",
        "Долг карты ₽",
      ],
      rows,
    );
  }
  function choose() {
    const p = s.scenarios[sel.selectedIndex];
    life.value = p.limit;
    extra.value = p.extra;
    compute();
  }
  sel.onchange = choose;
  c.oninput = compute;
  choose();
}
function review(s) {
  const wrap = box(content, "Операции банков");
  wrap.append(
    el(
      "p",
      "Общий номер пары связывает операции. Кандидаты требуют проверки. Банковские операции не добавляются в журнал автоматически.",
    ),
  );
  const c = el("div", null, "controls");
  wrap.append(c);
  const type = pick(c, [
    ["check", "TrueMoney без пары"],
    ["pair", "Вероятные связи"],
    ["wife", "Внутренние переводы"],
    ["all", "Все движения"],
  ]);
  type.setAttribute("aria-label", "Фильтр");
  const query = el("input");
  query.placeholder = "Дата, банк, сумма или № пары";
  query.setAttribute("aria-label", "Поиск");
  c.append(query);
  const result = el("div");
  wrap.append(result);
  function draw() {
    const matches = s.ledger
      .filter(([d, b, v, k, id, t]) => {
        const hit =
          type.value === "all" ||
          (type.value === "wife" && k === "Перевод жене") ||
          (type.value === "check" && b === "TrueMoney" && v < 0 && !t) ||
          (type.value === "pair" && /Кандидат|Возможн/.test(t));
        return (
          hit &&
          [d, b, v / 100, k, id ? "№" + id : "", t]
            .join(" ")
            .toLowerCase()
            .includes(query.value.trim().toLowerCase())
        );
      })
      .sort((a, b) => b[0].localeCompare(a[0]));
    result.replaceChildren(el("p", "Найдено " + matches.length));
    table(
      result,
      ["Дата", "Счёт", "Сумма", "Описание", "Пара", "Сверка"],
      matches.map(([d, b, v, k, id, t]) => [
        d,
        b,
        cash(v, b === "TrueMoney" ? "THB" : "RUB"),
        k,
        id ? "№" + id : "",
        t || "—",
      ]),
    );
  }
  type.onchange = draw;
  query.oninput = draw;
  draw();
}
Promise.all([
  getAnalytics(),
  offline ? null : getWindow("THB").catch(() => null),
])
  .then(([{ journal: j, snapshot: s, monitor: m }, w]) => {
    const ui = { box, line, el, content, table };
    stamp.textContent =
      "Журнал на " +
      j.AsOf +
      (s ? " · базовые выписки до " + s.asOf : " · выписки не подключены") +
      (offline ? " · локальная копия" : "");
    const tabs =
      s?.payments?.length >= 2 && s.scenarios?.length >= 2
        ? [
            [
              "Обзор",
              () => {
                if (s.tactics) bridge(s, j, w);
                monitorView(j, s, m, ui);
                if (s.tactics) sourcesView(s, j);
              },
            ],
            ["Прогноз", () => renderForecast(j, s, ui)],
            ["Календарь", () => renderCalendar(j, s, w, ui)],
            ["Счета", () => overview(s, j)],
            ["Динамика", () => patterns(j)],
            ["План", () => strategy(s)],
            ["Покупки", ownership],
            ["Журнал", () => journal(j)],
            ...(s.ledger?.length ? [["Сверка", () => review(s)]] : []),
          ]
        : [
            ["Журнал", () => journal(j)],
            ["Динамика", () => patterns(j)],
            ["Покупки", ownership],
          ];
    const keys = [
      "overview",
      "forecast",
      "calendar",
      "accounts",
      "trends",
      "strategy",
      "purchases",
      "journal",
    ];
    const labels = [
      "Сводка семьи",
      "Прогноз расходов",
      "Календарь платежей",
      "Счета и долги",
      "Динамика расходов",
      "План на год",
      "Сравнение покупок",
      "Журнал расходов",
    ];
    const full = tabs.length >= 8;
    const options = tabs.map(([name], i) => [
      full ? keys[i] || "review" : ["journal", "trends", "purchases"][i],
      full ? labels[i] || name : name,
    ]);
    const sections = pick(nav, options);
    sections.setAttribute("aria-label", "Другие разделы");
    function display() {
      const selected = new URLSearchParams(location.search).get("section");
      const index = Math.max(
        0,
        options.findIndex(([key]) => key === selected),
      );
      sections.selectedIndex = index;
      document.querySelector("h1").textContent = options[index][1];
      content.replaceChildren();
      tabs[index][1]();
    }
    sections.onchange = () => {
      if (!offline) {
        history.pushState(null, "", "?section=" + sections.value);
        display();
      } else {
        content.replaceChildren();
        document.querySelector("h1").textContent =
          options[sections.selectedIndex][1];
        tabs[sections.selectedIndex][1]();
      }
    };
    window.addEventListener("popstate", display);
    display();
  })
  .catch(() => {
    stamp.textContent =
      "Не удалось загрузить аналитику. Проверь доступ к плану и файл сверки.";
  });
