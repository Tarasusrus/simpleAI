import { h } from '../dom.js';
import { longDate, plural } from '../fmt.js';

const dateOptions = { day: 'numeric', month: 'long', timeZone: 'UTC' };
const dateRange = new Intl.DateTimeFormat('ru-RU', dateOptions);
const dateRangeWithYear = new Intl.DateTimeFormat('ru-RU', { ...dateOptions, year: 'numeric' });
let datesOpen = false; // Не закрываем настройки после изменения даты.

// Окно можно править (ADR-020), пока оно на экране: текущее, будущее или следующее в зазоре.
export function canEditWindow(view) {
  return !!view && !!view.window && ['current', 'upcoming', 'between'].includes(view.state);
}

// Подпись длины: стандартное окно молчит, поправленное говорит, сколько в нём дней. Идущее окно (закончилось, а
// зарплаты нет) про длину не говорит: она растёт каждый день (ADR-022).
export function lengthNote(w) {
  if (!w || w.ongoing || !w.adjusted || !w.days) return '';
  return 'окно ' + w.days + ' ' + plural(w.days, 'день', 'дня', 'дней') + ' (изменено)';
}

// Дата из поля годится к отправке: полная (пока год набирается, браузер шлёт change с «годом» 0002, 0020…) и
// отличается от текущей.
export function dateReady(value, current) {
  return /^[12]\d{3}-\d{2}-\d{2}$/.test(value || '') && value !== current;
}

// Кнопки правки окна: на день короче / длиннее, начало и конец датой, удалить окно.
function editControls(w, ctx) {
  const start = h('input', { type: 'date', class: 'sm', value: w.start, max: w.end, 'aria-label': 'первый день окна' });
  start.addEventListener('change', () => { if (dateReady(start.value, w.start)) ctx.onWindowStart(start.value); });
  const end = h('input', { type: 'date', class: 'sm', value: w.end, min: w.start, 'aria-label': 'последний день окна' });
  end.addEventListener('change', () => { if (dateReady(end.value, w.end)) ctx.onWindowEnd(end.value); });
  const btn = (label, title, run) => h('button', { type: 'button', class: 'x', title, onclick: run }, label);
  return h('div', { class: 'win-edit' },
    // У идущего окна конец — сегодня: сократить его некуда.
    w.ongoing ? null : btn('−1 день', 'Сократить окно на день', () => ctx.onWindowResize(-1)),
    btn('+1 день', 'Продлить окно на день', () => ctx.onWindowResize(1)),
    h('label', null, 'с ', start),
    h('label', null, 'до ', end),
    ctx.onWindowDelete ? btn('удалить окно', 'Удалить это окно', () => ctx.onWindowDelete()) : null);
}

export function render(view, cur, ctx) {
  if (view.state === 'ended' && !view.window) {
    datesOpen = false;
    // Прошлое окно по умолчанию не показываем: владелец планирует будущее.
    return h('div', { class: 'win' },
      'Окно закончилось ' + longDate(view.meta.lastEnd) + ', нового ещё нет. Добавь ожидаемое поступление — откроется новое окно.',
      ctx && ctx.onShowPast ? h('a', { class: 'x', href: '#', onclick: (e) => { e.preventDefault(); ctx.onShowPast(); } }, 'показать прошлое окно') : null);
  }
  if (view.state === 'none' || !view.window) {
    datesOpen = false;
    return h('div', { class: 'win' }, 'Окна пока нет: добавь поступление, и план посчитается.');
  }
  const w = view.window;
  const left = w.daysLeft + ' ' + plural(w.daysLeft, 'день', 'дня', 'дней');
  const state = {
    current: w.ongoing ? 'идёт до следующего поступления' : 'осталось ' + left,
    upcoming: 'окно ещё не началось',
    between: 'окно закончилось, следующее ещё не открыто',
    ended: 'окно закончилось',
  }[view.state] || '';
  const formatter = w.start.slice(0, 4) === w.end.slice(0, 4) ? dateRange : dateRangeWithYear;
  const range = formatter.formatRange(new Date(w.start), new Date(w.end));
  const parts = [state, lengthNote(w)];
  if (w.anchorPlanned) parts.push('открыто ожидаемым поступлением');
  const status = parts.filter(Boolean).join(' · ');
  const heading = h('span', null, h('b', null, range), status ? ' · ' + status : null);
  const back = view.state === 'ended' && ctx && ctx.onHidePast
    ? h('a', { class: 'x', href: '#', onclick: (e) => { e.preventDefault(); ctx.onHidePast(); } }, 'к будущему окну')
    : null;
  if (!canEditWindow(view) || !ctx?.onWindowResize) {
    datesOpen = false;
    return h('div', { class: 'win' }, heading, back);
  }
  const toggle = h('span', { class: 'toggle-dates' }, datesOpen ? 'Свернуть' : 'Изменить даты');
  const fold = h('details', { class: 'dates-fold', open: datesOpen },
    h('summary', null, heading, toggle), editControls(w, ctx));
  fold.addEventListener('toggle', () => {
    if (!fold.isConnected) return;
    datesOpen = fold.open;
    toggle.textContent = datesOpen ? 'Свернуть' : 'Изменить даты';
  });
  return fold;
}
