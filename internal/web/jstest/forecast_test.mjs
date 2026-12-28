import test from "node:test";
import assert from "node:assert/strict";
import {
  estimateLiving,
  forecastMonth,
  renderForecast,
} from "../static/js/forecast.js";

const expense = (Date, Category, Minor, Currency = "THB") => ({
  Date,
  Category,
  Minor,
  Currency,
  Kind: "expense",
});
const window = (period, before, after) => [
  expense(period + "-04", "Продукты", before),
  expense(period + "-24", "Продукты", after),
];
const june = {
  AsOf: "2026-06-15",
  Entries: [
    ...window("2026-03", 1000, 1500),
    ...window("2026-04", 1200, 1700),
    ...window("2026-05", 1100, 1600),
    ...window("2026-06", 1800, 9999),
    expense("2026-06-05", "Переводы", 9000),
    expense("2026-06-06", "Продукты", 9000, "RUB"),
    { ...expense("2026-06-06", "Продукты", 9000), Kind: "income" },
  ],
};

test("month uses recorded THB and typical historical tails by category", () => {
  const view = forecastMonth(june);
  assert.equal(view.through, 15);
  assert.equal(view.actual, 1800);
  assert.equal(view.transfers, 9000);
  assert.equal(view.forecast, 3300);
  assert.deepEqual(view.categories[0], {
    name: "Продукты",
    actual: 1800,
    typical: 1100,
    change: 700,
    remaining: 1500,
  });
});

test("rent, exceptions and planned payments consume at most one entry each", () => {
  const snapshot = {
    tactics: {
      rent: 4000,
      rentPaid: "2026-06",
      rentHistory: [["2026-03", 3000]],
      exceptions: [
        ["2026-05-24", "Продукты", 7000],
        ["2026-06-05", "Продукты", 1000],
      ],
    },
    events: [
      ["2026-06-07", "Аренда транспорта", 700, "THB", "Транспорт"],
      ["2026-06-17", "Техника", 2000, "THB"],
      ["2026-06-18", "Подписка", 5000, "RUB"],
    ],
  };
  const journal = {
    ...june,
    Entries: [
      ...june.Entries,
      ...["03", "04", "05"].map((month) =>
        expense("2026-" + month + "-09", "Жильё", 3000),
      ),
      expense("2026-05-24", "Продукты", 7000),
      expense("2026-06-05", "Продукты", 1000),
      expense("2026-06-05", "Продукты", 1000),
      expense("2026-06-07", "Транспорт", 700),
    ],
  };
  for (const hasRentEntry of [false, true]) {
    const view = forecastMonth(
      {
        ...journal,
        Entries: [
          ...journal.Entries,
          ...(hasRentEntry ? [expense("2026-06-09", "Жильё", 4000)] : []),
        ],
      },
      snapshot,
    );
    assert.equal(view.actual, 8500);
    assert.equal(view.exceptions, 1000);
    assert.equal(view.categories[0].actual, 2800);
    assert.equal(view.remaining, 1500);
    assert.equal(view.pending, 2000);
    assert.equal(view.forecast, 12000);
    assert.equal(
      view.obligations[0].status,
      hasRentEntry ? "В журнале" : "Оплачено по сверке семьи",
    );
  }
});

test("missing detail and insufficient history suppress the estimate", () => {
  const incomplete = forecastMonth({
    ...june,
    Months: [{ Period: "2026-06", Expenses: { THB: 11000 } }],
  });
  assert.equal(incomplete.missingDetails, true);
  assert.equal(incomplete.forecast, null);
  const empty = forecastMonth(
    { AsOf: "2026-06-15" },
    { tactics: { rent: 1000 } },
  );
  assert.equal(empty.actual, 0);
  assert.equal(empty.pending, 1000);
  assert.equal(empty.forecast, null);
});

test("a closed month uses actual spending and no historical projection", () => {
  const view = forecastMonth({
    AsOf: "2028-02-29",
    Entries: [expense("2028-02-29", "Продукты", 1234)],
  });
  assert.equal(view.remaining, 0);
  assert.equal(view.forecast, 1234);
});

test("living costs use equal-length historical windows crossing month ends", () => {
  const journal = {
    AsOf: "2026-06-25",
    Entries: [
      ...june.Entries,
      expense("2026-03-28", "Жильё", 4500),
      expense("2026-04-01", "Продукты", 2500),
      expense("2026-04-03", "Разное", 2000),
      expense("2026-04-29", "Продукты", 4500),
      expense("2026-05-01", "Транспорт", 3500),
      expense("2026-05-30", "Переводы", 2500),
    ],
  };
  const snapshot = {
    tactics: {
      rent: 5000,
      rentHistory: [["2026-03", 4500]],
      exceptions: [["2026-04-03", "Разное", 2000]],
    },
    events: [["2026-05-01", "Аренда", 3500, "THB", "Транспорт"]],
  };
  assert.deepEqual(
    estimateLiving(journal, snapshot, "2026-06-27", "2026-07-04"),
    { median: 4050, samples: 2 },
  );
  assert.deepEqual(
    estimateLiving(
      { AsOf: "2026-06-25" },
      snapshot,
      "2026-06-27",
      "2026-07-04",
    ),
    { median: null, samples: 0 },
  );
});

test("render exposes estimates, category drivers and excluded transfers", () => {
  const content = [];
  renderForecast(june, null, {
    content,
    el: (tag, value) => [tag, value],
    box: (parent, title) => {
      parent.push(title);
      return { append: (...elements) => parent.push(...elements) };
    },
    line: (parent, label, value) => parent.append([label, value]),
    table: (parent, headings, rows) => parent.append(headings, ...rows),
  });
  assert.match(JSON.stringify(content), /Оценка на конец месяца/);
  assert.match(JSON.stringify(content), /Продукты \+7 ฿/);
  assert.match(JSON.stringify(content), /Переводы отдельно/);
});
