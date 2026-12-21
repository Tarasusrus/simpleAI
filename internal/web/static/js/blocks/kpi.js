import { h } from '../dom.js';
import { money, plural, shortDate } from '../fmt.js';

function card(cls, k, v, s) {
  return h('div', { class: 'kpi ' + cls }, h('div', { class: 'k' }, k), h('div', { class: 'v' }, v), s ? h('div', { class: 's' }, s) : null);
}

const periodEnd = new Intl.DateTimeFormat('ru-RU', { day: 'numeric', month: 'long', timeZone: 'UTC' });

function fixedAdjustmentLine(adjustment, cur) {
  const signed = (amount, currency) => (amount > 0 ? '+' : '') + money(amount, currency);
  const exact = adjustment.rubMinor / 100;
  const shown = signed(adjustment.amount, cur);
  const native = signed(exact, 'RUB');
  let amount = native;
  if (cur !== 'RUB') amount = shown + ' (' + native + ')';
  else if (adjustment.amount !== exact) amount = native + ' (в расчёте ' + shown + ')';
  return h('div', { class: 'breakline' },
    h('span', null, 'Фиксированная поправка баланса'), h('b', null, amount));
}

function explain(k, cur) {
  const entry = (label, amount, total = false) =>
    h('div', { class: total ? 'breakline total' : 'breakline' },
      h('span', null, label), h('b', null, (!total && amount > 0 ? '+' : '') + money(amount, cur)));
  return h('details', { class: 'explain' },
    h('summary', null, 'Как посчитано'),
    entry('Поступило', k.received),
    entry('Ожидается', k.expectedIncome),
    entry('Перенос из прошлого окна', k.carry),
    entry('Плановые платежи', -k.payments),
    entry('Потрачено', -k.spent),
    entry('Резерв', -k.reserve),
    entry('Остатки лимитов', -k.limitHold),
    k.fixedBalanceAdjustment ? fixedAdjustmentLine(k.fixedBalanceAdjustment, cur) : null,
    entry('Итого', k.canSpend, true));
}

// Главное число и три вспомогательных. Все суммы уже посчитаны сервером.
export function render(view, cur) {
  const k = view.kpi;
  if (view.state === 'none' || !view.window) return h('div', { class: 'kpis' });
  const short = k.canSpend < 0;
  // Окно, которое уже закончилось, «до конца» не тратят: это итог окна.
  const closed = view.state === 'ended' || view.state === 'between';
  const current = view.state === 'current';
  const end = current ? periodEnd.format(new Date(view.window.end + 'T00:00:00Z')) : '';
  // С лимитами в герое только свободное вне лимитов (ADR-011): деньги в лимитах уже вычтены.
  const limited = (view.limits || []).length > 0;
  const title = closed
    ? (short ? 'Итог окна: перерасход' : 'Итог окна: остаток')
    : current
      ? (short ? 'Не хватает до ' : 'Свободно до ') + end + ' включительно'
      : (short ? 'В будущем окне не хватит' : 'Можно будет потратить в окне');
  const main = card('main',
    title,
    money(short ? -k.canSpend : k.canSpend, cur),
    closed ? 'добавь поступление — откроется новое окно'
    : current ? 'Платежи после ' + end + ' не вычтены'
    : (k.perDay != null && view.window)
      ? money(k.perDay, cur) + ' в день · ' + view.window.daysLeft + ' ' + plural(view.window.daysLeft, 'день', 'дня', 'дней')
      : (short ? (k.limitsExceedFree ? 'лимиты откладывают больше, чем было свободно' : 'платежи и траты больше поступлений') : ''));
  if (current || k.fixedBalanceAdjustment) {
    main.append(explain(k, cur));
  }
  if (!current && !closed) {
    if (k.unplannedSpent > 0) main.append(h('div', { class: 's note' }, 'В том числе ' + money(k.unplannedSpent, cur) + ' потрачено вне плана'));
    if (limited && !short) main.append(h('div', { class: 's note' }, 'свободные деньги вне лимитов: можно тратить на что угодно'));
  }
  const income = card('', 'Поступления', money(k.received + k.expectedIncome, cur),
    (k.expectedIncome > 0 ? 'из них ожидается ' + money(k.expectedIncome, cur) : 'получено') + carryNote(k, cur));
  const out = card('', 'Платежи и траты', money(k.payments + k.spent, cur),
    'платежи ' + money(k.payments, cur) + ' · потрачено ' + money(k.spent, cur)
      + (k.reserve ? ' · резерв ' + money(k.reserve, cur) : '')
      + (k.spentBefore > 0 ? ' · до начала окна (с ' + shortDate(k.spentBeforeFrom) + ') потрачено ' + money(k.spentBefore, cur) + ', в окно не входит' : ''));
  return h('div', { class: 'kpis' }, main, income, out);
}

// Подпись переноса остатка прошлых окон (ADR-023): плюс — неистраченное, минус — перерасход; уже учтён в главном числе.
export function carryNote(k, cur) {
  if (!k || !k.carry) return '';
  return ' · перенос из прошлого окна ' + (k.carry > 0 ? '+' : '−') + money(Math.abs(k.carry), cur);
}
