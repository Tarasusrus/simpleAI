# Контракт экрана плана окна (v1)

`GET /api/plan/window?cur=RUB|THB`, заголовок `Authorization: Bearer <токен>`. Деньги — целые единицы валюты показа (рубли или баты), даты — `YYYY-MM-DD`. Сервер ничего не форматирует. Тест структуры: `internal/web/server_test.go` (`TestWindow_ContractShape`).

Ответ `WindowView`:
- `v` — версия контракта (1);
- `meta` — `today`, `cur`, `ratesManual`, `hasRate`, `skipped` (записей, не вошедших в план);
- `state` — `current | upcoming | between | ended | none`;
- `window` — `{start, end, daysLeft, anchorPlanned}` или `null` при `none`;
- `kpi` — `canSpend` (знаковое), `perDay` (`null` при недостаче или 0 днях), `payments`, `spent`, `reserve`, `received`, `expectedIncome`, `unpriced`, `undatedCount`, `undatedSum`;
- `timeline[]` — полная лента окна (режет фронт);
- `next` — `{count, sum, items[]}` или `null`;
- `later[]` — по месяцам `{year, month, count, sum, items[]}`;
- `inbox[]` — платежи без даты (в расчёт не входят);
- `categories[]` — `{name, last, now, recent[]}`.

Строка (`row`): `key, date|null, name, kind (income|payment), amount|null, overdueDays, expected, notArrived, noAmount, windowMissing, windowPassed`.

Массивы всегда массивы (пустые — `[]`, не `null`). Ошибки: `{"error": "текст по-русски"}`; 400 — понятная причина (нет курса, неверная валюта), 401 — нет токена, 429 — много неверных попыток, 500 — без деталей.

Запись (POST/PUT/DELETE) в версию 1 не входит.

### Фиксированная поправка баланса окна

`PUT /api/plan/window/balance-adjustment`, заголовок `Authorization: Bearer <токен>`.
Тело запроса `{"windowStart":"2027-01-05","amountRub":-123.45}`. Сумма знаковая, с точностью до копеек. Дата должна совпадать с началом одного сохранённого окна в области доступа. Успешный ответ содержит `windowId`, `windowStart` и точную сумму `rubMinor` в копейках.

Повторный запрос заменяет сумму в том же окне. Ноль снимает поправку. Она не создаёт дохода или расхода и не покрывает фактические операции ни на одну дату. Сумма входит в «Свободно» окна и в обычный расчёт переноса в следующее окно, где её не прибавляют повторно. При удалении окна его поправка больше не действует.

Ненулевая поправка отражается в `kpi.fixedBalanceAdjustment`. Поле `amount` — знаковая сумма в целых единицах валюты показа по действующему курсу плана. Поле `rubMinor` — исходная сумма в копейках. В «Как посчитано» показаны исходные рубли с копейками и, когда отличается, округлённая сумма, которая входит в итог. Остальные суммы используют обычное округление плана.
