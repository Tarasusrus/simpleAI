import { h, field } from '../dom.js';
import { money } from '../fmt.js';
import { addDebt, getDebt, patchDebt, deleteDebt } from '../api.js';

// Карточка «Долги и сбережения» на главном экране. Данные приходят через ctx.debtsSavings()
// (отдельный запрос в main.js, не часть view окна). Показ/скрытие — чисто клиентская
// настройка в localStorage, сервер её не знает.
//
// CRUD — только для долгов (кнопка «+ Долг», «изменить»/«удалить» у каждой строки-долга):
// добавить, увеличить/уменьшить/скорректировать сумму (totalAmount/paidAmount в форме
// «изменить» — то же самое поле, просто другое число), переименовать, сменить валюту/ставку/
// контрагента, удалить. Цели накоплений в этой карточке по-прежнему только для чтения.
const KEY = 'debts_savings_shown';

function isShown() {
  try { return localStorage.getItem(KEY) !== '0'; } catch (e) { return true; }
}
function setShown(v) {
  try { localStorage.setItem(KEY, v ? '1' : '0'); } catch (e) { /* не страшно: останется показанным */ }
}

// editingId/editingData — какой долг сейчас открыт в форме «изменить» и его исходные поля
// (null → ещё не загружены с сервера). openAdd — открыта ли форма «+ Долг». Переживают
// перерисовку блока (как `open` в forms.js), но не переживают полный редрол страницы —
// это тот же компромисс, что и у «перенести»/«изменить» в row.js.
let openAdd = false;
let editingId = null;
let editingData = null;
let editingRequest = null;
let focusPaidId = null;

function curSelect(name, value) {
  return h('select', { name }, ['RUB', 'THB', 'USD', 'EUR'].map((c) => h('option', { value: c, selected: c === value }, c)));
}

// debtForm — одна форма и под «+ Долг», и под «изменить»: поля те же, разница — showPaid
// (поле «уже выплачено» нужно только у правки: новый долг не бывает частично оплаченным
// в момент добавления) и то, что делает submit.
function debtForm({ values, showPaid, title, submitLabel, onSubmit, onClose }) {
  const v = values || {};
  const name = h('input', { name: 'name', value: v.name || '', required: true, placeholder: 'название' });
  const totalAmount = h('input', {
    name: 'totalAmount', type: 'number', step: '0.01', min: '0.01', inputmode: 'decimal', class: 'md', required: true,
    value: v.totalAmount != null ? String(v.totalAmount) : '',
  });
  const paidAmount = h('input', {
    name: 'paidAmount', type: 'number', step: '0.01', min: '0', inputmode: 'decimal', class: 'md',
    value: v.paidAmount != null ? String(v.paidAmount) : '',
  });
  const currency = curSelect('currency', v.currency || 'RUB');
  const direction = h('select', { name: 'direction' },
    h('option', { value: 'owe', selected: (v.direction || 'owe') === 'owe' }, 'я должен'),
    h('option', { value: 'owed', selected: v.direction === 'owed' }, 'мне должны'));
  const counterparty = h('input', { name: 'counterparty', class: 'wide', value: v.counterparty || '', placeholder: 'кому/от кого (необязательно)' });
  const interestRate = h('input', {
    name: 'interestRate', type: 'number', step: '0.001', min: '0', max: '1', class: 'sm', placeholder: '0.024',
    value: v.interestRate != null ? String(v.interestRate) : '',
  });
  const monthlyPayment = h('input', {
    name: 'monthlyPayment', type: 'number', step: '0.01', min: '0', class: 'md', placeholder: 'платёж/мес',
    value: v.monthlyPayment != null ? String(v.monthlyPayment) : '',
  });
  const dueDate = h('input', {
    name: 'dueDate', type: 'date', class: 'md',
    value: v.dueDate || '',
  });
  const status = h('div', { class: 'hint' });
  const save = h('button', { type: 'submit' }, submitLabel);
  const form = h('form', { class: 'top' },
    h('div', { class: 'row' }, h('b', null, title)),
    h('div', { class: 'row' },
      field('Название', name, 'wide'), field('Сумма долга', totalAmount), field('Валюта', currency)),
    showPaid ? h('div', { class: 'row' }, field('Уже выплачено', paidAmount)) : null,
    h('div', { class: 'row' },
      field('Направление', direction), field('Контрагент', counterparty, 'wide')),
    h('div', { class: 'row' },
      field('Ставка в месяц, 0..1', interestRate), field('Платёж/мес', monthlyPayment), field('Дата возврата', dueDate)),
    status,
    h('div', { class: 'row' }, save, h('button', { type: 'button', class: 'ghost', onclick: onClose }, 'Закрыть')));
  form.addEventListener('submit', async (e) => {
    e.preventDefault();
    status.textContent = '';
    status.classList.remove('err');
    save.disabled = true;
    const body = {
      name: name.value.trim(), currency: currency.value, direction: direction.value,
      counterparty: counterparty.value.trim(),
    };
    if (totalAmount.value !== '') body.totalAmount = Number(totalAmount.value);
    if (showPaid && paidAmount.value !== '') body.paidAmount = Number(paidAmount.value);
    if (interestRate.value !== '') body.interestRate = Number(interestRate.value);
    if (monthlyPayment.value !== '') body.monthlyPayment = Number(monthlyPayment.value);
    if (dueDate.value !== '') body.dueDate = dueDate.value;
    try {
      await onSubmit(body);
    } catch (err) {
      status.textContent = err.message || 'Не удалось сохранить.';
      status.classList.add('err');
      save.disabled = false;
    }
  });
  return form;
}

export function render(view, cur, ctx) {
  const items = (ctx && ctx.debtsSavings && ctx.debtsSavings()) || [];
  const shown = isShown();
  const redraw = () => { if (ctx && ctx.redraw) ctx.redraw(); };
  const closeEdit = () => {
    editingId = null;
    editingData = null;
    editingRequest = null;
    focusPaidId = null;
  };
  const openEdit = (id, focusPaid = false) => {
    closeEdit();
    editingId = id;
    if (focusPaid) focusPaidId = id;
    const request = getDebt(id);
    editingRequest = request;
    request.then((data) => {
      if (editingRequest !== request) return;
      editingData = data;
      redraw();
    }, (err) => {
      if (editingRequest !== request) return;
      closeEdit();
      alert(err.message || 'Не удалось загрузить долг.');
      redraw();
    });
    redraw();
  };
  // afterChange — после добавить/изменить/удалить: сервер уже вернул свежий список,
  // подхватываем его тем же путём, что main.js использует для команд окна. Закрываем
  // только ту форму, которая и была источником действия: правка/удаление долга A не
  // должны молча захлопывать открытую форму правки долга B с несохранёнными правками.
  const afterChange = (newItems, affectedId) => {
    if (affectedId === undefined) {
      openAdd = false;
    } else if (editingId === affectedId) {
      closeEdit();
    }
    if (ctx && ctx.onDebtsChanged) ctx.onDebtsChanged(newItems); else redraw();
  };

  const toggle = h('div', { class: 'toggle-wrap' },
    h('span', { class: 'toggle-label' }, shown ? 'показано на главном' : 'скрыто с главного'),
    h('button', {
      type: 'button', class: 'tgl' + (shown ? ' on' : ''),
      title: shown ? 'Скрыть с главного' : 'Показать на главном',
      onclick: () => { setShown(!shown); redraw(); },
    }, h('i')));

  if (!shown) {
    // Кнопка «показать» нужна всегда, даже без единого долга/цели — иначе выключить
    // показ можно, а обратно включить через интерфейс уже нельзя (блок рендерит пусто).
    return h('div', { class: 'hidden-pill show' },
      'Блок «Долги и сбережения» скрыт с главного экрана.',
      h('a', { onclick: () => { setShown(true); redraw(); } }, 'показать'));
  }

  const addBtn = h('button', {
    type: 'button', class: 'add' + (openAdd ? ' on' : ''),
    onclick: () => { openAdd = !openAdd; redraw(); },
  }, '＋ Долг');

  const rows = [];
  items.forEach((it) => {
    const pct = Math.max(0, Math.min(100, it.percentDone || 0));
    if (it.kind !== 'debt') {
      rows.push(h('div', { class: 'it' },
        h('div', { class: 'd' }, it.icon),
        h('div', null, h('b', null, it.name), ' ', h('span', { class: 'tag sv' }, 'сбережения')),
        h('div', { class: 'a' }, money(it.amount, it.currency), h('small', null, 'из ' + money(it.total, it.currency))),
        h('div', { class: 'r' }, it.detail || null),
        h('div', { class: 'bar2' }, h('i', { class: 'sv', 'data-w': String(pct) }))));
      return;
    }

    const isEditingThis = !!it.id && editingId === it.id;
    const panel = isEditingThis ? h('div', { class: 'it ed' }, 'Загрузка…') : null;
    const close = () => { closeEdit(); redraw(); };
    const paidInput = () => panel?.querySelector('[name="paidAmount"]');
    const track = h('span', { class: 'debt-track', 'aria-hidden': 'true' }, h('i', { 'data-w': String(pct) }));
    const actions = it.id ? h('div', { class: 'debt-buttons' },
      h('button', {
        type: 'button', class: 'edit-debt', 'aria-expanded': String(isEditingThis),
        onclick: isEditingThis ? close : () => openEdit(it.id),
      }, isEditingThis ? 'Закрыть' : 'Изменить'),
      h('details', { class: 'debt-more' },
        h('summary', { 'aria-label': 'Действия с долгом «' + it.name + '»' }, '•••'),
        h('button', {
          type: 'button', class: 'debt-delete',
          onclick: () => {
            if (!confirm('Удалить долг «' + it.name + '»?')) return;
            deleteDebt(it.id).then((items) => afterChange(items, it.id)).catch((err) => alert(err.message || 'Не удалось удалить.'));
          },
        }, 'Удалить'))) : null;
    rows.push(h('div', { class: 'debt-card' },
      h('div', { class: 'debt-top' },
        h('b', { class: 'debt-name' }, it.name),
        h('b', { class: 'debt-balance' }, 'Осталось ' + money(it.amount, it.currency)),
        actions),
      it.detail ? h('div', { class: 'debt-sub' }, it.detail) : null,
      it.id ? h('button', {
        type: 'button', class: 'track-hit', title: 'Изменить выплаченную сумму',
        'aria-label': 'Изменить выплаченную сумму по долгу «' + it.name + '»',
        onclick: () => {
          if (!isEditingThis) openEdit(it.id, true);
          else if (editingData) paidInput().focus();
          else focusPaidId = it.id;
        },
      }, track) : track,
      h('div', { class: 'debt-sub debt-progress' },
        h('span', null, 'Погашено ' + money(it.total - it.amount, it.currency) + ' из ' + money(it.total, it.currency)),
        h('b', null, pct + '%'))));

    if (!isEditingThis) return;
    if (editingData) {
      panel.replaceChildren(debtForm({
        values: editingData, showPaid: true, title: 'Изменить долг', submitLabel: 'Сохранить',
        onClose: close,
        onSubmit: (body) => patchDebt(it.id, body).then((items) => afterChange(items, it.id)),
      }));
      if (focusPaidId === it.id) requestAnimationFrame(() => {
        if (!panel.isConnected || focusPaidId !== it.id) return;
        focusPaidId = null;
        paidInput().focus();
      });
    }
    rows.push(panel);
  });

  return h('section', null,
    h('h2', null, 'Долги и сбережения', toggle),
    h('div', { class: 'row' }, addBtn),
    openAdd ? debtForm({
      values: null, showPaid: false, title: 'Новый долг', submitLabel: 'Добавить',
      onClose: () => { openAdd = false; redraw(); },
      onSubmit: (body) => addDebt(body).then(afterChange),
    }) : null,
    rows.length ? h('div', { class: 'card' }, rows) : null,
    h('div', { class: 'note' },
      'Платёж по долгу и отчисление в сбережения не считаются обычным расходом в прогнозе — свои строки.'));
}
