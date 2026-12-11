// Единственное место форматирования: сервер отдаёт целые числа и ISO-даты.
const SIGN = { RUB: '₽', THB: '฿', USD: '$', EUR: '€' };
const nf = new Intl.NumberFormat('ru-RU');

export function money(n, cur) {
  if (n == null) return '—';
  const body = nf.format(Math.abs(n)) + ' ' + (SIGN[cur] || cur);
  return n < 0 ? '−' + body : body;
}

// «2026-10-05» → «05.10»
export function shortDate(iso) {
  if (!iso) return '';
  const [, m, d] = iso.split('-');
  return d + '.' + m;
}

export function longDate(iso) {
  if (!iso) return '';
  const [y, m, d] = iso.split('-');
  return d + '.' + m + '.' + y;
}

const MONTHS = ['январь', 'февраль', 'март', 'апрель', 'май', 'июнь', 'июль', 'август', 'сентябрь', 'октябрь', 'ноябрь', 'декабрь'];
export function monthName(m) { return MONTHS[m - 1] || String(m); }

export function plural(n, one, few, many) {
  const a = Math.abs(n) % 100, b = a % 10;
  if (a > 10 && a < 20) return many;
  if (b > 1 && b < 5) return few;
  if (b === 1) return one;
  return many;
}

// Как часто повторяется платёж: «каждый месяц», «каждые 2 недели», «каждые 5 лет».
const EVERY = {
  day: ['каждый день', 'день', 'дня', 'дней'],
  week: ['каждую неделю', 'неделю', 'недели', 'недель'],
  month: ['каждый месяц', 'месяц', 'месяца', 'месяцев'],
  year: ['каждый год', 'год', 'года', 'лет'],
};

export function every(n, unit) {
  const u = EVERY[unit];
  if (!u) return '—';
  if (n === 1) return u[0];
  return 'каждые ' + n + ' ' + plural(n, u[1], u[2], u[3]);
}
