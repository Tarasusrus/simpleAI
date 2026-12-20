import { h } from '../dom.js';
import { row } from './row.js';
import { upcomingPayments } from './next.js';

const SHOWN = 8; // сколько строк видно сразу; остальное за кнопкой

export function timelineRows(view) {
  const { nearby } = upcomingPayments(view);
  const list = (view.timeline || []).map((item) => ({
    item,
    // В активном окне просроченные разовые платежи уже учтены.
    outsideWindow: item.kind === 'payment' && item.overdueDays > 0 && view.state !== 'current'
      && (!view.window || item.date < view.window.start || item.date > view.window.end),
  }));
  list.push(...nearby.map((item) => ({ item, outsideWindow: true })));
  // Сохраняем просроченные в начале, порядок существующих строк на одну дату
  // и платежи без даты в конце.
  return list.sort(({ item: a }, { item: b }) =>
    Number(b.overdueDays > 0) - Number(a.overdueDays > 0)
      || (a.date || '9999-99-99').localeCompare(b.date || '9999-99-99'));
}

export function render(view, cur, ctx) {
  const list = timelineRows(view);
  const renderRow = ({ item, outsideWindow }) => row(item, cur, ctx, outsideWindow);
  const card = h('div', { class: 'card' });
  if (!list.length) {
    card.append(h('div', { class: 'empty' }, 'Ближайших платежей нет.'));
  } else {
    list.slice(0, SHOWN).forEach((r) => card.append(renderRow(r)));
    if (list.length > SHOWN) {
      const rest = list.slice(SHOWN);
      const btn = h('button', { class: 'more', type: 'button' }, 'Показать ещё ' + rest.length);
      btn.addEventListener('click', () => {
        rest.forEach((r) => card.insertBefore(renderRow(r), btn));
        btn.remove();
      });
      card.append(btn);
    }
  }
  return h('section', null, h('h2', null, 'Ближайшие платежи'), card);
}
