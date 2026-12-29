"use strict";
// Home: what came in today, by coin and over 30 days, and what needs a person.
const money = (cents, currency) =>
  new Intl.NumberFormat(displayLocale(), { style: "currency", currency }).format(cents / 100);
// Midnight of a day in the zone that the user chose. 0 is today, 1 is tomorrow.
function midnight(offset) {
  const d = new Date(data.now);
  if (data.display?.zone === "UTC") return Date.UTC(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate() + offset);
  return new Date(d.getFullYear(), d.getMonth(), d.getDate() + offset).getTime();
}
const dayName = (time, options) =>
  new Date(time).toLocaleDateString(displayLocale(), { ...options, timeZone: clockOptions().timeZone });
// Paid orders as [time, cents, count, coin], oldest first.
const receipts = () =>
  Object.entries(data.activitySummary.received || {})
    .flatMap(([coin, minutes]) => Object.entries(minutes).map(([minute, v]) => [Number(minute) * 60000, v.cents, v.count, coin]))
    .sort((a, b) => a[0] - b[0]);
const between = (rows, from, to) =>
  rows.reduce((sum, [time, cents]) => (time >= from && time < to ? sum + cents : sum), 0);

let day; // what the chart shows, for the pointer
function dayPath(rows, start, end, until, top) {
  const x = (t) => (((t - start) / (end - start)) * 1000).toFixed(1);
  let sum = 0, path = "M0 229";
  for (const [time, cents] of rows) {
    if (time < start || time > until) continue;
    sum += cents;
    path += `H${x(time)}V${(229 - (sum / top) * 205).toFixed(1)}`;
  }
  return path + "H" + x(until);
}
function todayPanel() {
  const rows = receipts(), currency = account().currency, now = Date.parse(data.now);
  const [before, start, end] = [midnight(-1), midnight(0), midnight(1)];
  const today = between(rows, start, end), yesterday = between(rows, before, start);
  const top = Math.max(today, yesterday, 1);
  day = { rows, before, start, end, now, currency, today, yesterday };
  const line = dayPath(rows, start, end, now, top);
  const right = (((now - start) / (end - start)) * 1000).toFixed(1);
  return `<section class="card" aria-label="Received today"><div class="day-head">
    <div><span class="muted" id="day-label">Received from today's orders</span><b id="day-now">${esc(money(today, currency))}</b></div>
    <div class="yesterday"><small>Yesterday</small><b id="day-before">${esc(money(yesterday, currency))}</b></div></div>
    <svg class="day-chart" viewBox="0 0 1000 230" preserveAspectRatio="none" role="img" aria-label="Paid orders during the day, today compared with yesterday">
    <defs><linearGradient id="day-fill" x1="0" y1="0" x2="0" y2="1"><stop offset="0"/><stop offset="1"/></linearGradient></defs>
    <path class="grid-lines" d="M0 77H1000M0 153H1000"/><path class="area" d="${line}V229H0Z"/>
    <path class="before" d="${dayPath(rows, before, start, start, top)}"/><path class="now" d="${line}"/><path class="cross" d="M${right} 0V229" visibility="hidden"/></svg>
    <div class="day-hours" aria-hidden="true"><span>00:00</span><span>06:00</span><span>12:00</span><span>18:00</span><span>24:00</span></div></section>`;
}
function followDay(e) {
  const chart = e.target.closest?.(".day-chart");
  if (!chart && !$(".day-chart [visibility=visible]")) return;
  const cross = $(".day-chart .cross");
  if (!cross) return;
  let label = "Received from today's orders", now = day.today, before = day.yesterday;
  if (chart) {
    const box = chart.getBoundingClientRect();
    const share = Math.max(0, Math.min(1, (e.clientX - box.left) / box.width));
    const time = Math.min(day.start + share * (day.end - day.start), day.now);
    label = "Today by " + new Date(time).toLocaleTimeString(displayLocale(), { ...clockOptions(), hour: "2-digit", minute: "2-digit" });
    now = between(day.rows, day.start, time + 1);
    before = between(day.rows, day.before, day.before + share * (day.start - day.before));
    cross.setAttribute("d", `M${share * 1000} 0V229`);
  }
  cross.setAttribute("visibility", chart ? "visible" : "hidden");
  $("#day-label").textContent = label;
  $("#day-now").textContent = money(now, day.currency);
  $("#day-before").textContent = money(before, day.currency);
}
for (const type of ["pointerdown", "pointermove"]) document.addEventListener(type, followDay);

function coinPanel() {
  // The same 30 calendar days as the panel beside it.
  const sums = {}, from = midnight(-29), to = midnight(1);
  for (const [time, cents, count, coin] of receipts()) {
    if (time < from || time >= to) continue;
    const v = (sums[coin] ||= { cents: 0, count: 0 });
    v.cents += cents;
    v.count += count;
  }
  const coins = Object.entries(sums).sort((a, b) => b[1].cents - a[1].cents);
  return panel("Landed in your wallets", staff() ? "" : '<a class="link" href="#wallets">Wallets</a>',
    coins.length
      ? `<ul class="coin-rows">${coins.slice(0, 4).map(([coin, v]) => `<li>${coinMark(coin)}<div><strong>${esc(coinNames[coin] || coin)}</strong><small>${v.count} paid, last 30 days</small></div><span class="num">${esc(money(v.cents, account().currency))}</span></li>`).join("")}</ul>`
      : empty("No paid orders in the last 30 days."));
}
function monthPanel() {
  const rows = receipts();
  const days = Array.from({ length: 30 }, (_, i) => {
    const from = midnight(i - 29);
    return [dayName(from, { day: "numeric", month: "short" }), between(rows, from, midnight(i - 28))];
  });
  const total = days.reduce((sum, d) => sum + d[1], 0), show = (cents) => money(cents, account().currency);
  return panel("Last 30 days", "", `<div class="panel-body"><b id="bar-value">${esc(show(total))}</b><span class="muted" id="bar-label">Received, by day of the order</span>
    ${bars("Received per day in the last 30 days", days.map(([name, cents]) => [name, cents, show(cents)]), ["Received, by day of the order", show(total)])}</div>`);
}
function decisionPanel() {
  // A refund by the provider and a failed invoice are final: nothing to decide.
  const rows = data.invoices.filter((x) => !["", "Failed", "Refunded by provider"].includes(exceptionLabel(x)));
  return panel("Needs a decision", rows.length > 2 ? `<a class="link" href="#review">All ${rows.length}</a>` : "",
    rows.length
      ? `<ul class="decisions">${rows.slice(0, 2).map((x) => `<li><strong>${esc(x.Order)}</strong><span class="muted">${esc(exceptionLabel(x))} · ${esc(x.Paid || "0")} of ${esc(x.Amount)} ${esc(x.Currency)}</span>${button("invoice", "Review payment", "link", x.ID)}</li>`).join("")}</ul>`
      : empty("Nothing to decide right now."));
}

// The installation: numbers of invoices, never sums of several currencies.
function countPanel() {
  const utc = data.display?.zone === "UTC";
  const key = (d) => (utc ? d.toISOString().slice(0, 10) : d.toDateString());
  const counts = new Map();
  for (const [minute, total] of Object.entries(data.activitySummary.minutes)) {
    const name = key(new Date(Number(minute) * 60000));
    counts.set(name, (counts.get(name) || 0) + total);
  }
  const days = Array.from({ length: 7 }, (_, i) => {
    const from = midnight(i - 6), n = counts.get(key(new Date(from))) || 0;
    return [dayName(from, { weekday: "short", day: "numeric" }), n, n + (n === 1 ? " invoice" : " invoices")];
  });
  const total = days.reduce((sum, d) => sum + d[1], 0);
  return panel("Invoice activity", "<small>Last 7 days</small>", `<div class="panel-body"><b id="bar-value">${total}</b><span class="muted" id="bar-label">Invoices in total</span>
    ${bars("Invoices per day in the last 7 days", days, ["Invoices in total", String(total)])}
    ${data.activitySummary.missingDate ? "<small>Earlier invoices without dates are excluded.</small>" : ""}</div>`);
}
function storesPanel() {
  const paused = data.stores.filter((st) => st.paused).length;
  const inactive = data.stores.filter((st) => !st.paused && planBlocked(st)).length;
  return `<section class="card pad"><div class="between"><h2>Store overview</h2><a class="link" href="#stores">Manage</a></div>${
    line("Active stores", data.stores.length - paused - inactive) + line("Paused stores", paused) +
    (inactive ? line("Inactive subscriptions", inactive) : "") +
    line("Connected wallets", data.stores.reduce((n, st) => n + st.wallets.length, 0)) + line("Network", network)}</section>`;
}
// What a new store still needs, in place of empty charts. It leaves with the
// first invoice.
const starting = () => !admin() && !staff() && !data.count && !account().paused;
function firstSteps() {
  const open = (href, text) => `<a class="btn" href="${href}">${text}</a>`;
  const steps = [
    [data.security.otp || data.security.passkey, "Protect your account", "Add a passkey or an authenticator app.", open("#account", "Open Account")],
    ...(poolNetworks().length ? [[data.receiving, "Accept USDT and USDC", "Add an address of your own wallet on TRON, Ethereum or BNB Smart Chain.", open("#wallets", "Add address")]] : []),
    [account().wallets.length, "Accept Bitcoin or Litecoin", "Connect the public key of your own wallet. It cannot spend anything.", open("#wallets", "Connect wallet")],
    ...(data.apiEnabled ? [[data.connections?.length || data.integrations?.some((v) => Date.parse(v.expires) > Date.now()) || data.apiActive, "Connect your shop", "Create a key for your IPTV OS panel.", open("#developers", "Create key")]] : []),
  ];
  const done = steps.filter(([ok]) => ok).length;
  return `<section class="card pad start"><div class="between"><h2>Get your first payment</h2><span class="muted">${done} of ${steps.length} done</span></div>
    <progress max="${steps.length}" value="${done}" aria-label="Steps done"></progress>
    <p>One way to be paid is enough to start. Your receipts appear here after the first invoice.</p>
    <ol class="steps">${steps.map(([ok, title, note, action]) => `<li><span class="square ${ok ? "green" : "blue"}">${icon(ok ? "ok" : "right", 16)}</span><div><strong>${title}</strong><small>${note}</small></div>${ok ? '<span class="pill paid">Done</span>' : action}</li>`).join("")}</ol></section>`;
}
function homePage() {
  const sums = data.activitySummary;
  if (admin())
    return stats([
      ["Invoices", data.count, "All recorded invoices"],
      ["Awaiting payment", sums.waiting, "Pending or confirming"],
      ["Marked paid", sums.paid, "All time"],
    ]) + `<div class="home-cards two">${countPanel()}${storesPanel()}</div>` + invoices(false);
  if (starting()) return firstSteps();
  return todayPanel() + `<div class="home-cards">${coinPanel()}${monthPanel()}${decisionPanel()}</div>` + invoices(false);
}
