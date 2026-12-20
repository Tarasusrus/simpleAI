import test from 'node:test';
import assert from 'node:assert/strict';
import { upcomingPayments } from '../static/js/blocks/next.js';
import { timelineRows } from '../static/js/blocks/timeline.js';

const payment = (key, date, amount) => ({ kind: 'payment', key, date, amount });

test('nearby payments include today and day seven across year-end without appearing in later groups', () => {
  const today = payment('today', '2030-12-28', 10);
  const last = payment('last', '2031-01-04', null);
  const after = payment('after', '2031-01-05', 40);
  const undated = payment('undated', null, 20);
  const unpriced = payment('unpriced', '2031-01-06', null);
  const view = {
    meta: { today: '2030-12-28' },
    next: { items: [today, undated], count: 2, sum: 30 },
    later: [{ month: 1, year: 2031, items: [last, after, unpriced], count: 3, sum: 40 }],
  };
  const { nearby, next, later } = upcomingPayments(view);
  assert.deepEqual(nearby, [today, last]);
  assert.deepEqual(next, { items: [undated], count: 1, sum: 20 });
  assert.deepEqual(later, [{ month: 1, year: 2031, items: [after, unpriced], count: 2, sum: 40 }]);
  assert.equal(view.next.count, 2);
  assert.deepEqual(view.later[0].items, [last, after, unpriced]);
});

test('timeline retains overdue, future and undated rows and marks payments outside the balance window', () => {
  const overdue = { ...payment('overdue', '2030-12-20', 30), overdueDays: 8 };
  const income = { kind: 'income', date: '2030-12-29', expected: true };
  const added = payment('added', '2030-12-29', 10);
  const existing = payment('existing', '2031-01-08', 40);
  const undated = payment('undated', null, 20);
  const view = {
    meta: { today: '2030-12-28' },
    state: 'current',
    timeline: [overdue, income, existing, undated],
    next: { items: [added], count: 1, sum: 10 },
  };
  assert.deepEqual(timelineRows(view).map(({ item, outsideWindow }) => [item, outsideWindow]), [
    [overdue, false], [income, false], [added, true], [existing, false], [undated, false],
  ]);
  assert.equal(upcomingPayments(view).next.count, 0);
  assert.equal(upcomingPayments(view).next.sum, 0);
  assert.equal(timelineRows({ ...view, state: 'none' })[0].outsideWindow, true);
});
