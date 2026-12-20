import { h } from '../dom.js';
import { money, monthName, plural } from '../fmt.js';
import { row } from './row.js';
import { addDays } from './income-mode.js';

// Делим будущие платежи между лентой и сворачиваемыми группами.
export function upcomingPayments(view) {
  const today = view.meta?.today;
  const end = today && addDays(today, 7);
  const nearby = [];
  function split(group) {
    const items = [];
    let sum = 0;
    for (const r of group.items) {
      if (end && r.kind === 'payment' && r.date >= today && r.date <= end) {
        nearby.push(r);
      } else {
        items.push(r);
        sum += r.amount ?? 0;
      }
    }
    return { ...group, items, count: items.length, sum };
  }
  const next = view.next && split(view.next);
  const later = (view.later || []).map(split);
  return { nearby, next, later };
}

function fold(title, count, sum, items, cur, ctx) {
  const body = h('div', { class: 'hide' }, items.map((r) => row(r, cur, ctx, true)));
  const head = h('div', { class: 'it fold' },
    h('span', null, title, ' · ', h('b', null, count + ' ' + plural(count, 'платёж', 'платежа', 'платежей'))),
    h('span', null, sum ? money(sum, cur) : ''));
  head.addEventListener('click', () => body.classList.toggle('hide'));
  return [head, body];
}

// Следующее окно и «позже» по месяцам — сворачиваемые строки.
export function render(view, cur, ctx) {
  const { next, later } = upcomingPayments(view);
  const card = h('div', { class: 'card' });
  if (next?.count > 0) card.append(...fold('Следующее окно', next.count, next.sum, next.items, cur, ctx));
  later.forEach((m) => {
    if (m.count > 0) card.append(...fold(monthName(m.month) + ' ' + m.year, m.count, m.sum, m.items, cur, ctx));
  });
  if (!card.childNodes.length) return h('div');
  return h('section', null, h('h2', null, 'Дальше'), card);
}
