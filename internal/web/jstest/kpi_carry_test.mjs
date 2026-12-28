import assert from 'node:assert/strict';
import { carryNote } from '../static/js/blocks/kpi.js';

// Перенос показывается со знаком и только когда он есть.
assert.equal(carryNote({ carry: 0 }, 'RUB'), '');
assert.match(carryNote({ carry: 1500 }, 'RUB'), /перенос из прошлого окна \+/);
assert.match(carryNote({ carry: -700 }, 'RUB'), /перенос из прошлого окна −/);
console.log('ok');

const { render } = await import('../static/js/blocks/kpi.js');
globalThis.document = {
  createElement() {
    return {
      children: [],
      setAttribute() {},
      append(child) { this.children.push(child); },
      get textContent() { return this.children.map(child => typeof child === 'string' ? child : child.textContent).join(' '); },
    };
  },
};
const view = {
  state: 'current',
  window: { end:'2027-01-14',daysLeft:3 },
  kpi: { canSpend:80,received:100,expectedIncome:0,carry:0,payments:20,spent:0,reserve:0,limitHold:0 },
};
assert.doesNotMatch(render(view, 'RUB').textContent, /Фиксированная поправка баланса/);
for (const rubMinor of [12345,-12345]) {
  const kpi = { ...view.kpi, fixedBalanceAdjustment:{ amount:Math.trunc(rubMinor/100),rubMinor } };
  const correction = render({ ...view,kpi },'RUB').textContent;
  assert.match(correction,new RegExp('Фиксированная поправка баланса ' + (rubMinor>0?'\\+':'−') + '123,45'));
  assert.match(correction,/в расчёте/);
}
const thbView = { ...view, kpi: { ...view.kpi,fixedBalanceAdjustment:{amount:-49,rubMinor:-12345} } };
assert.match(render(thbView,'THB').textContent,/Фиксированная поправка баланса −49\s฿ \(−123,45\s₽\)/);
const next = { ...view,kpi: { ...view.kpi,carry:203 } };
assert.doesNotMatch(render(next,'RUB').textContent,/Фиксированная поправка баланса/);
