import test from "node:test";
import assert from "node:assert/strict";
import { runway } from "../static/js/liquidity.js";
const d = "2025-04-15";
const s = {
  cash: 100000,
  baht: 0,
  fx: 200,
  subscriptions: 1000,
  payments: [[d, "A", 8000]],
  events: [
    [d, "B", 1200, "THB", "Связь"],
    [d, "A", 8000, "RUB"],
  ],
  tactics: {
    asOf: d,
    incomeWindow: ["2025-05-05", "2025-05-10"],
    cardExtra: 1000,
    rent: 3000,
    rentDate: "2025-05-10",
  },
};
const e = {
  Date: d,
  Category: "Связь",
  Minor: 1200,
  Kind: "expense",
  Currency: "THB",
};
test("reserves family obligations once and shows one ambiguous match", () => {
  const v = runway(
    {
      AsOf: d,
      Entries: [
        e,
        e,
        { ...e, Currency: "RUB" },
        { ...e, Kind: "income" },
        { ...e, Category: "Переводы" },
      ],
    },
    s,
    [
      { date: null, amount: 4, currency: "THB" },
      { date: d, amount: 5, currency: "THB" },
    ],
  );
  assert.equal(v.left, 45000 - 4200 - 500 - 1200);
  assert.equal(v.possible, 1200);
  assert.equal(v.pending, 1);
  assert.equal(v.transfers, 1200);
});
test("expired snapshots and missing rates do not produce a balance", () => {
  assert.equal(runway({ AsOf: "2025-05-10" }, s), null);
  assert.equal(runway({ AsOf: d }, s, [], 0), null);
});
test("early rent within the scheduled month is counted once", () => {
  const v = runway(
    {
      AsOf: "2025-05-04",
      Entries: [{ ...e, Category: "Жильё", Date: "2025-05-03", Minor: 3000 }],
    },
    s,
  );
  assert.equal(v.spent, 0);
  assert.equal(v.possible, 3000);
});
