import test from "node:test";
import assert from "node:assert/strict";
import { renderCalendar } from "../static/js/calendar-view.js";
function render(windowData) {
  const tables = [];
  renderCalendar(
    { AsOf: "2030-12-19" },
    {
      tactics: { rent: 12000, rentPaid: "2030-12", rentDay: 10 },
      events: [["2030-12-22", "Аренда байка · план семьи", 5000, "THB"]],
    },
    windowData,
    {
      box: () => ({ append() {} }),
      line() {},
      el() {},
      table: (_, __, rows) => tables.push(...rows),
    },
  );
  return tables;
}
test("family plan carries across year end without charging paid rent", () => {
  assert.deepEqual(
    render(null).map((r) => r[0]),
    ["2030-12-22", "2031-01-10"],
  );
});
test("live discrepancy uses family date and currency, expected income excluded", () => {
  const rows = render({
    meta: { cur: "THB" },
    timeline: [
      { kind: "payment", name: "Аренда байка", date: "2030-12-25", amount: 80 },
      { kind: "income", name: "Аванс", expected: true, amount: 100 },
      { kind: "payment", date: "2030-12-12", name: "Аренда", amount: 120 },
    ],
  });
  assert.equal(rows.length, 2);
  assert.equal(rows[0][2], "50 THB");
  assert.match(rows[0][3], /2030-12-25, 80 THB/);
});

test("extra payments exclude reconciled and paid rows and retain unknown amounts", async () => {
  const { additionalCalendarPayments } = await import(
    "../static/js/calendar-view.js"
  );
  const journal = {
    AsOf: "2030-06-01",
    Entries: [
      {
        Kind: "expense",
        Date: "2030-06-01",
        Category: "Связь",
        Currency: "THB",
        Minor: 700,
      },
    ],
  };
  const family = { events: [["2030-06-01", "Телефон", 700, "THB", "Связь"]] };
  const live = {
    meta: { cur: "THB" },
    inbox: [
      { kind: "payment", key: "a", date: null, name: "Сервис", amount: null },
      { kind: "payment", key: "a", date: null, name: "Сервис", amount: null },
      {
        kind: "payment",
        key: "b",
        date: "2030-06-01",
        name: "Телефон",
        amount: 7,
      },
    ],
  };
  assert.deepEqual(
    additionalCalendarPayments(journal, family, live).map((r) => [
      r.name,
      r.amount,
    ]),
    [["Сервис", null]],
  );
  const rows = [];
  renderCalendar(journal, family, live, {
    box: () => ({ append() {} }),
    line() {},
    el() {},
    table: (_, __, items) => rows.push(...items),
  });
  assert.deepEqual(
    rows.map((r) => r[1]),
    ["Сервис"],
  );
});

test("bank loan keeps family currency and explicit salary dates override fallback", () => {
  const rows = [],
    lines = [];
  const s = {
    tactics: { incomeWindow: ["2031-01-05", "2031-01-10"] },
    events: [["2030-12-26", "Сбер · проверить списание", 9900, "RUB"]],
  };
  const ui = {
    box: () => ({ append() {} }),
    line: (_, __, text) => lines.push(text),
    el() {},
    table: (_, __, items) => rows.push(...items),
  };
  const w = {
    meta: { cur: "THB" },
    timeline: [
      {
        kind: "payment",
        name: "Кредит потребительский Сбербанк",
        date: "2030-12-24",
        amount: 45,
      },
    ],
  };
  renderCalendar({ AsOf: "2030-12-19" }, s, w, ui);
  assert.equal(rows.length, 1);
  assert.equal(rows[0][2], "99 RUB");
  assert.match(lines[0], /2031-01-05 — 2031-01-10/);
  renderCalendar({ AsOf: "2030-12-19" }, {}, null, ui);
  assert.match(lines[1], /2030-12-15 — 2030-12-20/);
});
