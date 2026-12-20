// Токен приходит во фрагменте ссылки (#t=...): фрагмент не уходит на сервер и в
// логи. Кладём в sessionStorage и стираем из адресной строки.
const KEY = 'plan_token';

export function initToken() {
  const m = /[#&]t=([^&]+)/.exec(location.hash);
  if (m) {
    try { sessionStorage.setItem(KEY, decodeURIComponent(m[1])); } catch (e) { /* без хранилища токен живёт до перезагрузки */ }
    history.replaceState(null, '', location.pathname + location.search);
    initToken.mem = decodeURIComponent(m[1]);
  }
}

function token() {
  try { return sessionStorage.getItem(KEY) || initToken.mem || ''; } catch (e) { return initToken.mem || ''; }
}

export class ApiError extends Error {
  constructor(status, message) { super(message); this.status = status; }
}

async function call(method, path, payload) {
  // Без токена заголовок не шлём: за nginx с логином браузер сам подставит Basic-доступ,
  // а токен nginx добавит на своей стороне.
  const headers = {};
  if (token()) headers.Authorization = 'Bearer ' + token();
  const init = { method, headers };
  if (payload !== undefined) {
    headers['Content-Type'] = 'application/json';
    init.body = JSON.stringify(payload);
  }
  const res = await fetch(path, init);
  let body = null;
  try { body = await res.json(); } catch (e) { /* не JSON */ }
  if (!res.ok) throw new ApiError(res.status, (body && body.error) || 'Ошибка ' + res.status);
  return body;
}

// past — показать закончившееся последнее окно вместо «нового окна ещё нет».
let past = false;
export const setPast = (v) => { past = v; };
// avg — за сколько дней считать «обычные» траты (колонка «Обычно»).
let avg = 0;
export const setAvg = (v) => { avg = v; };
const q = (cur) => '?cur=' + encodeURIComponent(cur) + (past ? '&past=1' : '') + (avg ? '&avg=' + avg : '');

export const getWindow = (cur) => call('GET', '/api/plan/window' + q(cur));
export const getCategories = () => call('GET', '/api/plan/categories').then((b) => b.categories || []);
export const addIncome = (cur, body) => call('POST', '/api/plan/income' + q(cur), body);
export const addPayment = (cur, body) => call('POST', '/api/plan/payment' + q(cur), body);
export const deleteItem = (cur, key) => call('DELETE', '/api/plan/item/' + encodeURIComponent(key) + q(cur));
export const setRate = (cur, rate) => call('POST', '/api/plan/rate' + q(cur), { rate });
export const moveItem = (cur, key, body) => call('POST', '/api/plan/item/' + encodeURIComponent(key) + '/move' + q(cur), body);
export const settleItem = (cur, key, body) => call('POST', '/api/plan/item/' + encodeURIComponent(key) + '/done' + q(cur), body);
export const getItem = (key) => call('GET', '/api/plan/item/' + encodeURIComponent(key));
export const editItem = (cur, key, body) => call('PATCH', '/api/plan/item/' + encodeURIComponent(key) + q(cur), body);
export const reopenItem = (cur, key) => call('POST', '/api/plan/item/' + encodeURIComponent(key) + '/reopen' + q(cur));
export const skipItem = (cur, key) => call('POST', '/api/plan/item/' + encodeURIComponent(key) + '/skip' + q(cur));

// Правка окна (ADR-020, ADR-021): продлить или сократить на N дней, задать первый или последний день, удалить.
export const resizeWindow = (cur, days) => call('POST', '/api/plan/window/resize' + q(cur), { days });
export const setWindowEnd = (cur, end) => call('PUT', '/api/plan/window/end' + q(cur), { end });
export const setWindowStart = (cur, start) => call('PUT', '/api/plan/window/start' + q(cur), { start });
export const deleteWindow = (cur) => call('DELETE', '/api/plan/window' + q(cur));

// Регулярные платежи: список правил повтора, включая приостановленные.
export const getRecurring = (cur) => call('GET', '/api/plan/recurring' + q(cur));

// Карточка «Долги и сбережения» на главном экране: список активных долгов и целей накопления.
export const getDebtsSavings = () => call('GET', '/api/plan/debts-savings').then((b) => (b && b.items) || []);
// CRUD долгов: добавить/получить (форма «изменить»)/изменить (в т.ч. увеличить/уменьшить/
// скорректировать остаток)/удалить. Add/Patch/Delete отдают свежий список той же формы,
// что GET — вызывающему не нужен отдельный повторный запрос.
export const addDebt = (body) => call('POST', '/api/plan/debts', body).then((b) => (b && b.items) || []);
export const getDebt = (id) => call('GET', '/api/plan/debts/' + encodeURIComponent(id));
export const patchDebt = (id, body) => call('PATCH', '/api/plan/debts/' + encodeURIComponent(id), body).then((b) => (b && b.items) || []);
export const deleteDebt = (id) => call('DELETE', '/api/plan/debts/' + encodeURIComponent(id)).then((b) => (b && b.items) || []);

// Лимиты категорий (ADR-011). Эффект лимита (предпросмотр) и подсказку суммы считает сервер.
export const addLimit = (cur, body) => call('POST', '/api/plan/limits' + q(cur), body);
export const editLimit = (cur, id, body) => call('PUT', '/api/plan/limits/' + encodeURIComponent(id) + q(cur), body);
export const deleteLimit = (cur, id) => call('DELETE', '/api/plan/limits/' + encodeURIComponent(id) + q(cur));
export const previewLimit = (cur, body) => call('POST', '/api/plan/limits/preview' + q(cur), body);
// Траты вне плана (ADR-015): скрытие категории, возврат, список трат категории окна (страницами).
export const dismissCategory = (cur, category) => call('POST', '/api/plan/categories/dismissed' + q(cur), { category });
export const restoreCategory = (cur, category) => call('DELETE', '/api/plan/categories/dismissed' + q(cur) + '&category=' + encodeURIComponent(category));
export const getCategoryTransactions = (cur, category, cursor) => call('GET', '/api/plan/categories/transactions' + q(cur)
  + '&category=' + encodeURIComponent(category) + (cursor ? '&cursor=' + encodeURIComponent(cursor) : ''));
export const suggestLimit = (cur, category) => call('GET', '/api/plan/limits/suggest' + q(cur) + '&category=' + encodeURIComponent(category));

// Страница «Транзакции» (ADR-018). Суммы приходят и уходят десятичной строкой в валюте самой транзакции;
// version — версия строки: сервер откажет в правке, если строку успели изменить.
export const listTransactions = (params) => call('GET', '/api/plan/transactions?' + new URLSearchParams(
  Object.entries(params || {}).filter(([, v]) => v !== '' && v != null)).toString());
export const getTransaction = (id) => call('GET', '/api/plan/transactions/' + encodeURIComponent(id));
export const editTransaction = (id, body) => call('PATCH', '/api/plan/transactions/' + encodeURIComponent(id), body);
export const deleteTransaction = (id, version) => call('DELETE', '/api/plan/transactions/' + encodeURIComponent(id)
  + '?version=' + encodeURIComponent(version));

export const getAnalytics = () => call('GET', '/api/plan/analytics');
