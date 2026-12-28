import { h } from '../dom.js';
import { money } from '../fmt.js';

const PERIODS = [30, 90, 180];
const DAY = 24 * 60 * 60 * 1000;
const atMidnight = (date) => new Date(date + 'T00:00:00Z');
const daysIn = (period) => (atMidnight(period.end) - atMidnight(period.start)) / DAY + 1;

export function render(view, cur, ctx) {
  const cats = view.categories || [];
  if (!cats.length) return h('div');
  const avgDays = view.avgDays || 90;
  // В состояниях ended и between view.window может описывать прошлое окно.
  const active = view.state === 'current';
  const upcoming = view.state === 'upcoming';
  const current = active || upcoming ? view.window : null;
  const previous = view.lastWindow;
  const compare = !!(active && current && previous);
  const years = new Set([previous?.start, previous?.end, current?.start, current?.end]
    .filter(Boolean).map((date) => date.slice(0, 4)));
  const dates = new Intl.DateTimeFormat('ru-RU', {
    day: 'numeric', month: 'short', timeZone: 'UTC', year: years.size > 1 ? 'numeric' : undefined,
  });
  const period = (title, w, empty) => h('span', null, title,
    h('span', { class: 'compare-period' }, w
      ? dates.formatRange(atMidnight(w.start), atMidnight(w.end)) + ' · ' + daysIn(w) + ' дн.'
      : empty));
  const notes = [];
  if (!previous) notes.push('Прошлого периода нет.');
  if (upcoming) notes.push('Будущий период ещё не начался.');
  else if (!current) notes.push('Текущего периода нет.');
  else if (current.ongoing) notes.push('Текущий период неполный и продолжается до следующего поступления.');
  else notes.push('Текущий период ещё не завершён. Показаны фактические траты.');
  if (previous && current && daysIn(previous) !== daysIn(current)) {
    notes.push('Периоды разной длины. Разница считается по суммам за каждый период.');
  }
  const picker = h('span', { class: 'seg' }, PERIODS.map((d) => h('button', {
    type: 'button', class: d === avgDays ? 'on' : '', 'aria-pressed': String(d === avgDays),
    title: 'Обычные траты — среднее за 14 дней по последним ' + d + ' дням',
    onclick: () => { if (ctx && ctx.onAvg) ctx.onAvg(d); },
  }, d + ' дн.')));
  const card = h('div', { class: 'card comparison' }, h('div', { class: 'compare-line compare-head' },
    h('span', null, 'Категория'), period('Прошлый', previous, 'Нет периода'),
    period(upcoming ? 'Будущий' : 'Текущий', current, 'Нет периода'), h('span', null, 'Разница')));
  cats.forEach((c) => {
    const diff = compare ? c.now - c.last : null;
    const change = diff === null ? '—' : diff === 0 ? 'Без изменений' : (diff > 0 ? '+' : '') + money(diff, cur);
    card.append(h('details', null,
      h('summary', { class: 'compare-line' },
        h('b', { class: 'compare-name' }, c.name),
        h('span', null, previous ? money(c.last, cur) : '—'),
        h('b', null, current ? money(c.now, cur) : '—'),
        h('span', { class: diff > 0 ? 'rise' : diff < 0 ? 'fall' : 'even' }, change)),
      h('div', { class: 'usual' }, 'Обычно за 14 дней · ', h('b', null, money(c.free, cur)),
        c.planned ? h('div', null, 'Среднее ' + money(c.avg, cur) + ' · плановые платежи ' + money(c.planned, cur)) : null)));
  });
  return h('section', { class: 'category-comparison' },
    h('h2', null, 'Расходы по категориям'),
    h('div', { class: 'hint' }, notes.join(' ')),
    h('div', { class: 'hint' }, 'Обычные траты за 14 дней без обязательных платежей. История за ', picker),
    card);
}
