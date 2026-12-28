import { h } from '../dom.js';
import { money, monthName, plural } from '../fmt.js';
import { row } from './row.js';
import { addDays } from './income-mode.js';

const previewDate = new Intl.DateTimeFormat('ru-RU', { day: 'numeric', month: 'short', timeZone: 'UTC' });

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

function fold(title, { count, sum, items }, cur, ctx) {
  // Сервер отдаёт датированные записи по порядку, затем записи без даты.
  const first = items.find((r) => r.kind === 'payment' && r.date)
    || items.find((r) => r.kind === 'payment');
  const hint = first && h('span', { class: 'month-hint' }, [
    first.date ? previewDate.format(new Date(first.date + 'T00:00:00Z')).replace(/\.$/, '') : 'Без точной даты',
    first.name,
    first.amount == null ? 'без суммы' : money(first.amount, cur),
  ].join(' · '));
  return h('details', { class: 'month-fold' },
    h('summary', { class: 'month-toggle' },
      h('span', { class: 'month-copy' },
        h('span', null, h('b', null, title),
          h('span', { class: 'month-count' }, ' · ' + count + ' ' + plural(count, 'платёж', 'платежа', 'платежей'))),
        hint),
      h('b', { class: 'month-sum' }, items.some((r) => r.amount != null) ? money(sum, cur) : 'Без суммы'),
      h('span', { class: 'month-arrow', 'aria-hidden': 'true' }, '⌄')),
    h('div', null, items.map((r) => row(r, cur, ctx, true))));
}

// Следующее окно и «позже» по месяцам — сворачиваемые строки.
export function render(view, cur, ctx) {
  const { next, later } = upcomingPayments(view);
  const card = h('div', { class: 'card' });
  if (next?.count > 0) card.append(fold('Следующее окно', next, cur, ctx));
  later.forEach((m) => {
    if (m.count > 0) {
      const month = monthName(m.month);
      card.append(fold(month.charAt(0).toUpperCase() + month.slice(1) + ' ' + m.year, m, cur, ctx));
    }
  });
  if (!card.childNodes.length) return h('div');
  return h('section', null, h('h2', null, 'Платежи по месяцам'), card);
}
