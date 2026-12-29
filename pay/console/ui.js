"use strict";
// Shared components, styled by ui.css. Pages build their markup from these, so
// that sizes and spacing stay the same everywhere.
// Not escaped, so never pass user text there without esc(): the text of
// button(), the name of line() and keyLine(), the label of keyInput(), the
// cells of list(), and every body or attrs argument.
const paths = {
  percent:
    "M5 19 19 5 M9 7a2 2 0 1 1-4 0 2 2 0 0 1 4 0 M19 17a2 2 0 1 1-4 0 2 2 0 0 1 4 0",
  arrows: "M3 7h17l-4-4m4 4-4 4M21 17H4l4 4m-4-4 4-4",
  transfer: "M2 5h20M2 12h20M2 19h20M7 2v6M17 9v6M10 16v6",
  person: "M16 7a4 4 0 1 1-8 0 4 4 0 0 1 8 0 M4 21v-2a8 6 0 0 1 16 0v2",
  team: "M14 7a4 4 0 1 1-8 0 4 4 0 0 1 8 0 M2 21v-2a8 6 0 0 1 16 0v2 M17 4a4 4 0 0 1 0 7 M19 14q4 1 3 7",
  pulse: "M2 12h5l3-9 4 18 3-9h5",
  report: "M4 3v18h17M9 16v-3m5 3V6m5 10V9",
  package: "m3 7 9-5 9 5v10l-9 5-9-5zM3 7l9 5 9-5m-9 5v10M7 5l9 5",
  arrow: "M9 4 3 10l6 6M3 10h12a6 6 0 0 1 0 12h-3",
  code: "M7 6l-5 6 5 6M17 6l5 6-5 6M14 3l-4 18",
  chain: "M10 8l4-4a5 5 0 0 1 7 7l-4 4M14 16l-4 4a5 5 0 0 1-7-7l4-4m1 7 8-8",
  mail: "M3 5h18v14H3zM3 6l9 7 9-7",
  gear: "M3 6h12m4 0h2M3 12h2m4 0h12M3 18h9m4 0h5M15 4v4M9 10v4M12 16v4",
  bell: "M4 17h16l-2-3V9a6 6 0 0 0-12 0v5zM10 20q2 2 4 0",
  data: "M3 6c0-5 18-5 18 0s-18 5-18 0v12c0 5 18 5 18 0V6M3 12c0 5 18 5 18 0",
  tether: "M4 4h16v3h-6v13h-4V7H4z M10 10C0 10 0 14 12 14s12-4 2-4",
  find: "M17 10a7 7 0 1 1-14 0 7 7 0 1 1 14 0M15 15l6 6",
  tron: "M3 3l14 3 4 4-11 12L3 3l10 8 8-1M13 11l4-5m-4 5-3 11",
  dashboard: "M3 3h7v7H3zM14 3h7v7h-7zM3 14h7v7H3zM14 14h7v7h-7z",
  payments: "M3 7h17l-4-4m5 14H4l4 4M3 7v4m18 6v-4",
  wallet:
    "M20 7H5a2 2 0 0 1 0-4h13v4M3 5v14q0 2 2 2h15V7m1 5h-5a2 2 0 1 0 0 4h5z",
  store:
    "M4 11v10h16V11M2 10l3-7h14l3 7q-2 4-5 0-2 4-5 0-3 4-5 0-2 4-5 0M9 21v-6h6v6",
  plus: "M12 4v16M4 12h16",
  clock: "M12 22a10 10 0 1 1 0-20 10 10 0 0 1 0 20M12 6v6l4 2",
  ok: "M12 22a10 10 0 1 1 0-20 10 10 0 0 1 0 20M7 12l3 3 7-7",
  sync: "M3 10a9 9 0 0 1 16-4l2 3m-6 0h6V3M21 14a9 9 0 0 1-16 4l-2-3m6 0H3v6",
  info: "M12 22a10 10 0 1 1 0-20 10 10 0 0 1 0 20M12 11v5m0-9v.5",
  exit: "M10 4H4v16h6M9 12h12l-4-4m4 4-4 4",
  close: "M5 5l14 14M5 19 19 5",
  menu: "M3 6h18M3 12h18M3 18h18",
  security: "M12 3 3 7v5q1 6 9 10 9-4 9-10V7z M8 12l3 3 5-6",
  right: "M8 5l7 7-7 7",
  copy: "M9 9h12v12H9zM5 15H3V3h12v2",
};
const icon = (name, size = 18) =>
  `<svg width="${size}" height="${size}" aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linejoin="round" stroke-linecap="round"><path d="${paths[name]}"/></svg>`;
const esc = (value) =>
  String(value ?? "").replace(
    /[&<>"']/g,
    (c) =>
      ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[
        c
      ],
  );
const pill = (status, tone = status) =>
  `<span class="pill ${esc(tone)}">${esc(status)}</span>`;
const button = (action, text, style = "btn", id = "") =>
  `<button type="button" class="${style}" data-do="${action}" data-id="${esc(id)}">${text}</button>`;
const ib = (action, text, symbol = action) =>
  `<button class="icon" data-do="${action}" aria-label="${text}" title="${text}">${icon(symbol)}</button>`;
// action: markup of one button or link that solves it
const message = (title, text, type = "", action = "") =>
  `<div class="msg ${type}">${icon("info")}<div><strong>${esc(title)}</strong><p>${esc(text)}</p>${action}</div></div>`;
const line = (name, value) =>
  `<div class="between line"><span class="muted">${name}</span><strong>${esc(value)}</strong></div>`;
// A public key in full, so it can be compared with the wallet.
const keyLine = (name, value) =>
  `<div class="key-line"><div class="between"><span class="muted">${name}</span>${value ? `<button type="button" class="link" data-copy-text="${esc(value)}">Copy</button>` : ""}</div><code>${esc(value || "—")}</code></div>`;
const keyInput = (label, placeholder = "") =>
  `<label>${label}<textarea class="key-input" name="public" rows="3" required autocomplete="off" autocapitalize="off" spellcheck="false" maxlength="140" placeholder="${placeholder}"></textarea></label>`;
// The ends of a long public value. Show it in full where it is checked.
const shortKey = (v) => (v.length > 20 ? v.slice(0, 8) + "…" + v.slice(-6) : v);
// Ask for a text before something that cannot be undone. The server checks it
// too. confirmTyped keeps the button off until the text matches.
const typeToConfirm = (name, text, what) =>
  `<label>Type ${esc(text)}, ${what}, to confirm<input name="${name}" data-expect="${esc(text)}" required autocomplete="off" autocapitalize="off" spellcheck="false" maxlength="${text.length}"></label>`;
const confirmTyped = (form, send) => {
  const box = form.querySelector("[data-expect]");
  form.oninput = () => { send.disabled = box.value.trim().toLowerCase() !== box.dataset.expect.toLowerCase(); };
  form.oninput();
};
const card = (title, body) =>
  `<section class="card pad section"><h2>${esc(title)}</h2>${body}</section>`;
const grid = (...cells) => `<div class="groupgrid">${cells.join("")}</div>`;
const actionRow = (...actions) =>
  `<div class="actions row">${actions.join("")}</div>`;
const empty = (t) => `<div class="empty">${esc(t)}</div>`;
// Rows are arrays of cells, or { cells, attrs }. labels: a phone shows the
// column name above each value, for rows of numbers.
const table = (heads, rows, { empty: zero = "No records yet.", labels = false } = {}) =>
  rows.length
    ? `<div class="scroll"><table><thead><tr>${heads.map((h) => `<th>${esc(h)}</th>`).join("")}</tr></thead><tbody>${rows.map((row) => `<tr ${row.attrs || ""}>${(row.cells || row).map((cell, i) => `<td${labels ? ` data-label="${esc(heads[i])}"` : ""}>${cell}</td>`).join("")}</tr>`).join("")}</tbody></table></div>`
    : empty(zero);
const list = (heads, rows, zero = "No records yet.", labels = false) =>
  `<section class="card">${table(heads, rows, { empty: zero, labels })}</section>`;
// A card with a heading, an action beside it and a table to its edges.
const panel = (title, action, body) =>
  `<section class="card panel"><div class="between tablebar"><h2>${esc(title)}</h2>${action}</div>${body}</section>`;
// Key figures side by side. items: [label, value, note, tone], value is markup
const stats = (items) =>
  `<dl class="card stats">${items.map(([label, value, note = "", tone = ""]) => `<div><dt>${esc(label)}</dt><dd class="${tone}">${value}</dd><dd class="note">${esc(note)}</dd></div>`).join("")}</dl>`;
// Open tasks. items: [title, text, action], action is markup. None, no card.
const alerts = (title, items) =>
  items.length
    ? `<section class="card pad alerts"><h2>${esc(title)}</h2><ul>${items.map(([name, text, action = ""]) => `<li><span class="square amber">${icon("info", 16)}</span><div><strong>${esc(name)}</strong><small>${esc(text)}</small></div>${action}</li>`).join("")}</ul></section>`
    : "";
// New markup for a part of the page. The keyboard focus stays where it was.
const repaint = (dest, html) => {
  if (!dest) return;
  const at = dest.contains(document.activeElement) && document.activeElement;
  const mark = at && ["href", "data-coin-switch", "data-id"].map((k) => at.hasAttribute(k) && `[${k}="${CSS.escape(at.getAttribute(k))}"]`).find(Boolean);
  dest.innerHTML = html;
  if (mark) dest.querySelector(mark)?.focus({ preventScroll: true });
};
const field = (label, name, value = "", opts = "") =>
  `<label>${esc(label)}<input name="${name}" value="${esc(value)}" ${opts}></label>`;
const hidden = (name, value) =>
  `<input type="hidden" name="${name}" value="${esc(value)}">`;
// more: markup of further buttons next to the main one
const submit = (id, fields, title, more = "") =>
  `<form id="${id}">${fields}<p class="error" role="alert"></p>${more ? '<div class="actions">' : ""}<button class="btn primary">${esc(title)}</button>${more ? more + "</div>" : ""}</form>`;
const stack = (...parts) => `<div class="stack">${parts.join("")}</div>`;
const coinSigns = { BTC: "₿", LTC: "Ł", ETH: "Ξ", USDT: "₮", USDC: "$", BNB: "B", TRX: "T" };
const coinNames = { BTC: "Bitcoin", LTC: "Litecoin", ETH: "Ethereum", TRX: "TRON" };
const coinMark = (coin, mark) => `<span class="coin ${esc(coin)}" aria-hidden="true">${mark || esc(coinSigns[coin] || coin[0])}</span>`;
// Views of one list. items: [id, text, count]
const tabs = (label, items, now) =>
  `<div class="tabs" role="group" aria-label="${esc(label)}">${items.map(([id, text, count]) => `<button type="button" data-tab="${esc(id)}" aria-pressed="${id === now}">${esc(text)} <span>${esc(count)}</span></button>`).join("")}</div>`;
// Pages of one section. items: [href, text]
const linkTabs = (label, items, now) =>
  `<nav class="tabs section-tabs" aria-label="${esc(label)}">${items.map(([href, text]) => `<a href="${esc(href)}" ${href === now ? 'class="current" aria-current="page"' : ""}>${esc(text)}</a>`).join("")}</nav>`;
// Bars with the first and last name below. rows: [name, number, text]. The
// pointer shows one of them in #bar-value and #bar-label. rest: [label, value]
const bars = (label, rows, rest) => {
  const top = Math.max(1, ...rows.map((r) => r[1])), step = 100 / rows.length;
  return `<svg class="bars" viewBox="0 0 100 100" preserveAspectRatio="none" role="img" aria-label="${esc(label)}" data-label="${esc(rest[0])}" data-value="${esc(rest[1])}">${rows.map(([name, n, text], i) => {
    const h = n ? Math.max(3, (n / top) * 100) : 1;
    const x = `x="${(i * step + step * 0.1).toFixed(3)}" width="${(step * 0.8).toFixed(3)}"`;
    return `<g data-label="${esc(name)}" data-value="${esc(text)}"><rect ${x} height="100" fill="transparent"/><rect ${x} y="${(100 - h).toFixed(2)}" height="${h.toFixed(2)}" fill="currentColor"/></g>`;
  }).join("")}</svg><ul class="unseen">${rows.map(([name, , text]) => `<li>${esc(name)}: ${esc(text)}</li>`).join("")}</ul><div class="bars-legend" aria-hidden="true"><span>${esc(rows[0][0])}</span><span>${esc(rows.at(-1)[0])}</span></div>`;
};
const followBars = (e) => {
  const chart = document.querySelector(".bars");
  if (!chart) return;
  const bar = e.target.closest?.(".bars g");
  const from = bar || chart, value = document.querySelector("#bar-value");
  if (value.textContent === from.dataset.value && !bar === !chart.querySelector(".off")) return;
  value.textContent = from.dataset.value;
  document.querySelector("#bar-label").textContent = from.dataset.label;
  for (const g of chart.children) g.classList.toggle("off", Boolean(bar) && g !== bar);
};
// A tap on a phone sends no pointermove.
for (const type of ["pointerdown", "pointermove"]) document.addEventListener(type, followBars);
// An on/off setting that applies at once. attrs is markup.
const switchBox = (label, attrs, on) =>
  `<label class="switch"><input type="checkbox" role="switch" ${attrs} ${on ? "checked" : ""}>${esc(label)}</label>`;
