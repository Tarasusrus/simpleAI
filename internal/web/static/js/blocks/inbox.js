import { h } from '../dom.js';
import { money } from '../fmt.js';
import { row } from './row.js';

// Платежи без даты и окна: в расчёт не входят.
export function render(view, cur, ctx) {
  const items = view.inbox || [];
  if (!items.length) return h('div');
  const card = h('div', { class: 'card' }, items.map((r) => row(r, cur, ctx, false, { assignDate: true })));
  return h('section', { class: 'undated' },
    h('h2', null, 'Платежи без даты', h('span', { class: 'undated-sum' }, money(view.kpi.undatedSum, cur))),
    h('div', { class: 'hint undated-note' }, 'Пока не вычтены из «Свободно»'),
    card);
}
