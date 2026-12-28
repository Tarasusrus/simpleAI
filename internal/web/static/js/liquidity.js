// Amounts are minor units. A payment covered by the opening reserve
// must not also reduce the balance as ordinary spending.
export function runway(j, s, extra = [], rate = s.fx, local = s.baht) {
  const t = s.tactics,
    start = t.asOf,
    end = t.incomeWindow?.[1];
  if (!end || start > j.AsOf || j.AsOf >= end || !(rate > 0)) return null;
  const obligations = (s.events || [])
    .filter(([d, , n, u]) => d >= start && d <= end && u === "THB" && n > 0)
    .map(([date, name, n, , category]) => ({ date, name, n, category }));
  if (
    t.rentDate >= start &&
    t.rentDate <= end &&
    t.rentDate.slice(0, 7) !== t.rentPaid
  )
    obligations.push({
      date: t.rentDate,
      name: "Жильё",
      n: t.rent,
      category: "Жильё",
      rent: true,
    });
  const pending = extra.filter(
    (x) =>
      !x.date ||
      (x.date <= end &&
        (x.amount == null || x.currency !== "THB" || x.date < start)),
  );
  for (const x of extra)
    if (
      x.date >= start &&
      x.date <= end &&
      x.amount > 0 &&
      x.currency === "THB"
    )
      obligations.push({
        date: x.date,
        name: x.name,
        n: Math.round(x.amount * 100),
      });
  const rub =
    s.payments
      .filter(([d]) => d >= start && d <= end)
      .reduce((n, x) => n + x[2], 0) +
    s.subscriptions +
    (t.cardExtra || 0);
  const reserved = obligations.reduce((n, x) => n + x.n, 0);
  let spent = 0,
    possible = 0,
    openingDay = 0,
    transfers = 0;
  for (const e of j.Entries || []) {
    if (
      e.Date < start ||
      e.Date > j.AsOf ||
      e.Kind !== "expense" ||
      e.Currency !== "THB"
    )
      continue;
    if (e.Category === "Переводы") {
      transfers += e.Minor;
      continue;
    }
    const pair = obligations.find(
      (x) =>
        !x.paired &&
        x.n === e.Minor &&
        (x.rent
          ? x.date.slice(0, 7) === e.Date.slice(0, 7)
          : x.date === e.Date) &&
        (x.category || x.name) === e.Category,
    );
    if (pair) {
      pair.paired = true;
      possible += e.Minor;
      continue;
    }
    spent += e.Minor;
    if (e.Date === start) openingDay += e.Minor;
  }
  const afterRub = s.cash - rub;
  const left = Math.floor((afterRub * 100) / rate) + local - reserved - spent;
  return {
    start,
    end,
    rub,
    afterRub,
    reserved,
    spent,
    openingDay,
    possible,
    transfers,
    left,
    pending: pending.length,
    obligations,
  };
}
