import { h, togglePanel } from '../dom.js';
import { money, shortDate, plural } from '../fmt.js';
import { editable } from './edit.js';
import { txLink } from '../txlink.js';
import { statusMark } from './status.js';

// Подпись к строке по флагам, которые выставил сервер.
function note(r) {
  if (r.overdueDays > 0) return 'просрочен ' + r.overdueDays + ' ' + plural(r.overdueDays, 'день', 'дня', 'дней');
  if (r.notArrived) return 'ещё не пришло';
  if (r.windowPassed) return 'окно прошло, не оплачено';
  if (r.windowMissing) return 'окна ещё нет';
  return '';
}

// Одна строка ленты / списка. Название только текстом.
export function row(r, cur, ctx, outsideWindow = false, { assignDate = false } = {}) {
  const tags = [];
  if (r.expected) tags.push(h('span', { class: 'tag ex' }, 'ожидается'));
  if (r.kind === 'income' && !r.expected) tags.push(h('span', { class: 'tag ex' }, 'получено'));
  if (outsideWindow && r.kind === 'payment') tags.push(h('span', { class: 'tag ex' }, 'не вычтен из остатка'));
  const amount = r.amount == null
    ? h('span', { class: 'a' }, h('small', null, 'без суммы'))
    : h('span', { class: 'a' }, (r.kind === 'income' ? '+' : '') + money(r.amount, cur));
  const n = note(r);
  // Подпись и действия — отдельной строкой под названием: в колонке они не помещаются
  // (до четырёх действий), а на телефоне колонку приходилось прятать вместе с ними.
  const extras = [n || null, movable(r, ctx, assignDate), txLink(r.key) || editable(r, cur, ctx), skippable(r, ctx), removable(r, ctx)].filter(Boolean);
  return h('div', { class: 'it st' + (r.noAmount ? ' dim' : '') },
    statusMark(r, cur, ctx),
    h('span', { class: 'd' }, shortDate(r.date)),
    h('span', null, r.name, tags),
    amount,
    extras.length ? h('div', { class: 'r' + (r.overdueDays > 0 ? ' bad' : '') }, extras) : null);
}

// Плановую запись (её ключ planned:...) можно убрать; факты и повторы — нет.
function removable(r, ctx) {
  if (!ctx || !ctx.onDelete || !String(r.key).startsWith('planned:')) return null;
  return h('a', {
    class: 'x', href: '#', title: 'Убрать из плана',
    onclick: (e) => { e.preventDefault(); if (confirm('Убрать «' + r.name + '» из плана?')) ctx.onDelete(r.key); },
  }, 'убрать');
}

// «Пропустить этот раз»: срок повторяющегося правила (ключ recurring:...).
function skippable(r, ctx) {
  if (!ctx || !ctx.onSkip || !String(r.key).startsWith('recurring:')) return null;
  return h('a', {
    class: 'x', href: '#', title: 'Пропустить только этот срок',
    onclick: (e) => { e.preventDefault(); if (confirm('Пропустить «' + r.name + '» в этот раз?')) ctx.onSkip(r.key); },
  }, 'пропустить');
}

// «Перенести»: плановый платёж можно поставить в текущее или следующее окно, на дату
// или вернуть в «без даты». Редактор раскрывается под строкой.
function movable(r, ctx, assignDate) {
  if (!ctx || !ctx.onMove || r.kind !== 'payment' || !String(r.key).startsWith('planned:')) return null;
  if (assignDate) {
    return h('button', {
      type: 'button', class: 'assign-date',
      onclick: (e) => {
        const trigger = e.currentTarget;
        const panel = togglePanel(trigger.closest('.it'), 'move', () => moveEditor(r, ctx, trigger));
        panel?.querySelector('input[type="date"]').focus();
      },
    }, 'Назначить дату');
  }
  return h('a', {
    class: 'x', href: '#', title: 'Перенести в другое окно или на другую дату',
    onclick: (e) => {
      e.preventDefault();
      togglePanel(e.target.closest('.it'), 'move', () => moveEditor(r, ctx));
    },
  }, 'перенести');
}

function moveEditor(r, ctx, assignButton) {
  const windows = ctx.canWindow && ctx.canWindow();
  const when = h('select', { name: 'when' },
    windows ? h('option', { value: 'current' }, 'в это окно') : null,
    windows ? h('option', { value: 'next' }, 'в следующее окно') : null,
    h('option', { value: 'date', selected: !!assignButton }, 'на дату'),
    h('option', { value: 'none' }, 'пока без даты'));
  const date = h('input', { type: 'date', class: assignButton ? 'md' : 'md hide', 'aria-label': 'Дата платежа' });
  when.addEventListener('change', () => date.classList.toggle('hide', when.value !== 'date'));
  const save = h('button', { type: 'button' }, assignButton ? 'Сохранить' : 'Перенести');
  save.addEventListener('click', () => {
    const body = {};
    if (when.value === 'date') {
      if (!date.value) return;
      body.date = date.value;
    } else if (when.value !== 'none') {
      body.window = when.value;
    }
    ctx.onMove(r.key, body);
  });
  const panel = h('div', { class: 'it ed' });
  const cancel = assignButton ? h('button', {
    type: 'button', class: 'ghost',
    onclick: () => { panel.remove(); assignButton.focus(); },
  }, 'Отмена') : null;
  panel.append(h('div', { class: 'row' },
    h('span', null, (assignButton ? 'Когда оплатить «' : 'Куда перенести «') + r.name + '»:'),
    when, date, save, cancel));
  return panel;
}
