import { h } from '../dom.js';
import { dismissCategory, restoreCategory } from '../api.js';
import { money, plural } from '../fmt.js';
import { txPanel } from './cat-tx.js';
import { planForm } from './plan-form.js';

// Блок «Расходы вне плана» (ADR-015 §3): категории без лимита, в которых уже есть траты окна.
// Нейтральный вид: это очередь на разнесение, а не предупреждение. Числа считает сервер.

const TOP = 2; // при трёх и более категориях видны две самые крупные
let expanded = false; // «ещё N» раскрыто
let showHidden = false; // раскрыт список «Скрытые · N»
const open = new Set(); // раскрытые категории: переживают перерисовку после команды

function chevron(isOpen) {
  return h('span', { class: 'chev' + (isOpen ? ' on' : ''), 'aria-hidden': 'true' });
}

function rowOf(r, cur, ctx) {
  const key = r.category.trim().toLowerCase();
  const isOpen = open.has(key);
  const head = h('button', {
    type: 'button', class: 'urow', 'aria-expanded': isOpen ? 'true' : 'false',
    'aria-label': (isOpen ? 'Свернуть' : 'Раскрыть') + ' траты категории «' + r.category + '»',
  },
  h('span', { class: 'un' }, chevron(isOpen), r.category),
  h('span', { class: 'ua' }, money(r.spent, cur)));
  const wrap = h('div', { class: 'unp' }, head);
  head.addEventListener('click', () => {
    if (open.has(key)) open.delete(key); else open.add(key);
    ctx.redraw();
  });
  if (isOpen) {
    wrap.append(h('div', { class: 'ubody' },
      planForm(r, cur, ctx, () => { open.delete(key); ctx.redraw(); }, () => open.delete(key)),
      txPanel(r.category, cur),
      h('div', { class: 'ufoot' },
        h('button', {
          type: 'button', class: 'lnk',
          onclick: () => once(ctx, () => dismissCategory(cur, r.category), 'Не удалось скрыть.'),
        }, 'Не планировать'),
        h('span', { class: 'mut' }, ' — скрыть из блока'))));
  }
  return wrap;
}

async function once(ctx, run, fallback) {
  try { ctx.show(await run()); } catch (e) { alert((e && e.message) || fallback); }
}

function hiddenRow(r, cur, ctx) {
  return h('div', { class: 'hrow' },
    h('span', { class: 'un' }, r.category),
    h('span', { class: 'ua' }, money(r.spent, cur)),
    h('button', {
      type: 'button', class: 'ghost hbtn', 'aria-label': 'Вернуть «' + r.category + '» в блок',
      onclick: () => once(ctx, () => restoreCategory(cur, r.category), 'Не удалось вернуть.'),
    }, 'Вернуть'));
}

export function render(view, cur, ctx) {
  if (view.state === 'none' || !view.window) return h('div');
  const rows = view.unplanned || [];
  const hidden = view.hidden || [];
  if (!rows.length && !hidden.length) return h('div');
  const nodes = [];
  if (rows.length) {
    // Сервер уже отсортировал категории по сумме расходов.
    const rest = rows.slice(TOP);
    const card = h('div', { class: 'card' }, rows.slice(0, TOP).map((r) => rowOf(r, cur, ctx)));
    if (rest.length) {
      const sum = rest.reduce((s, r) => s + r.spent, 0);
      const label = 'Ещё ' + rest.length + ' ' + plural(rest.length, 'категория', 'категории', 'категорий') + ' · ' + money(sum, cur);
      const extra = h('div');
      const button = h('button', { type: 'button', class: 'more-cats' });
      const update = () => {
        extra.replaceChildren(...(expanded ? rest.map((r) => rowOf(r, cur, ctx)) : []));
        button.setAttribute('aria-expanded', String(expanded));
        button.textContent = expanded ? 'Свернуть' : label;
      };
      button.addEventListener('click', () => { expanded = !expanded; update(); });
      update();
      card.append(extra, button);
    }
    const total = rows.reduce((s, r) => s + r.spent, 0);
    nodes.push(h('h2', null, 'Расходы вне плана', h('span', { class: 'sum-unplanned' }, money(total, cur))),
      h('div', { class: 'hint sub-unplanned' }, 'Уже вычтены из «Свободно»'), card);
  }
  if (hidden.length) {
    nodes.push(h('div', { class: 'hlink' },
      h('button', {
        type: 'button', class: 'lnk', 'aria-expanded': showHidden ? 'true' : 'false',
        onclick: () => { showHidden = !showHidden; ctx.redraw(); },
      }, 'Скрытые · ' + hidden.length)));
    if (showHidden) nodes.push(h('div', { class: 'card' }, hidden.map((r) => hiddenRow(r, cur, ctx))));
  }
  return h('section', { class: 'unplanned' }, nodes);
}
