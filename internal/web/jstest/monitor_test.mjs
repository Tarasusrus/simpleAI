import test from "node:test";
import assert from "node:assert/strict";
import { spending } from "../static/js/monitor.js";
const snapshot = {
  tactics: { budget: 10000, rent: 4000, rentPaid: "2026-01" },
  limits: [
    ["Rent", 4000, []],
    ["Home", 3000, ["Жильё"]],
    ["Other", 3000, ["*"]],
  ],
};
const expense = {
  Kind: "expense",
  Currency: "THB",
  Date: "2026-01-06",
  Minor: 4000,
  Category: "Жильё",
};
test("paid rent counted once, no currency mixing", () => {
  for (const entries of [
    [],
    [expense],
    [expense, { ...expense, Currency: "RUB" }, { ...expense, Kind: "income" }],
  ]) {
    const v = spending({ AsOf: "2026-01-26", Entries: entries }, snapshot);
    assert.equal(v.total, 4000);
    assert.equal(v.reserved, 0);
    assert.equal(v.left, 6000);
  }
});
test("missing rent is reserved but not reported as paid", () => {
  const v = spending(
    {
      AsOf: "2026-02-01",
      Entries: [{ ...expense, Date: "2026-02-01", Minor: 7200 }],
    },
    snapshot,
  );
  assert.equal(v.total, 7200);
  assert.equal(v.left, -1200);
  assert.equal(v.daily, 0);
});
test("future budget does not flag current expenses", () => {
  const s = { ...snapshot, tactics: { ...snapshot.tactics, start: "2026-02" } };
  const journal = {
    AsOf: "2026-01-06",
    Entries: [{ ...expense, Minor: 20000 }],
  };
  assert.equal(spending(journal, s).left, null);
  assert.equal(spending({ ...journal, AsOf: "2026-02-06" }, s).left, 6000);
});
