import { h } from '../dom.js';
import { money } from '../fmt.js';

// Карточка «Долги и сбережения» на главном экране. Данные приходят через ctx.debtsSavings()
// (отдельный запрос в main.js, не часть view окна). Показ/скрытие — чисто клиентская
// настройка в localStorage, сервер её не знает.
const KEY = 'debts_savings_shown';

function isShown() {
  try { return localStorage.getItem(KEY) !== '0'; } catch (e) { return true; }
}
function setShown(v) {
  try { localStorage.setItem(KEY, v ? '1' : '0'); } catch (e) { /* не страшно: останется показанным */ }
}

export function render(view, cur, ctx) {
  const items = (ctx && ctx.debtsSavings && ctx.debtsSavings()) || [];
  if (!items.length) return h('div');

  const shown = isShown();
  const redraw = () => { if (ctx && ctx.redraw) ctx.redraw(); };
  const toggle = h('div', { class: 'toggle-wrap' },
    h('span', { class: 'toggle-label' }, shown ? 'показано на главном' : 'скрыто с главного'),
    h('button', {
      type: 'button', class: 'tgl' + (shown ? ' on' : ''),
      title: shown ? 'Скрыть с главного' : 'Показать на главном',
      onclick: () => { setShown(!shown); redraw(); },
    }, h('i')));

  if (!shown) {
    return h('div', { class: 'hidden-pill show' },
      'Блок «Долги и сбережения» скрыт с главного экрана.',
      h('a', { onclick: () => { setShown(true); redraw(); } }, 'показать'));
  }

  const card = h('div', { class: 'card' }, items.map((it) => {
    const tagClass = it.kind === 'debt' ? 'db' : 'sv';
    const tagText = it.kind === 'debt' ? 'долг' : 'сбережения';
    const pct = Math.max(0, Math.min(100, it.percentDone || 0));
    return h('div', { class: 'it' },
      h('div', { class: 'd' }, it.icon),
      h('div', null, h('b', null, it.name), ' ', h('span', { class: 'tag ' + tagClass }, tagText)),
      h('div', { class: 'a' }, money(it.amount, it.currency), h('small', null, 'из ' + money(it.total, it.currency))),
      it.detail ? h('div', { class: 'r' }, it.detail) : null,
      h('div', { class: 'bar2' }, h('i', { class: tagClass, 'data-w': String(pct) })));
  }));

  return h('section', null,
    h('h2', null, 'Долги и сбережения', toggle),
    card,
    h('div', { class: 'note' },
      'Платёж по долгу и отчисление в сбережения не считаются обычным расходом в прогнозе — свои строки.'));
}
