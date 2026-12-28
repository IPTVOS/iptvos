"use strict";
const $ = (s) => document.querySelector(s),
  root = $("#root"),
  dialog = $("#dialog"),
  notice = $("#notice");
const paths = {
  ...workspaceIcons,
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
const logo = '<img src="logo.svg" alt="11Pay" class="logo">';
const live = document.documentElement.dataset.mainnet === "true";
const network = live ? "Mainnet" : "Testnet";
const badge = `<span class="pill ${live ? "active" : "test"}">${network}</span>`;
const keyPattern = (coin) =>
  !live
    ? /^[tuv]pub[1-9A-HJ-NP-Za-km-z]{107}$/
    : coin === "LTC"
      ? /^([xyz]pub|[LM]tub)[1-9A-HJ-NP-Za-km-z]{107}$/
      : /^[xyz]pub[1-9A-HJ-NP-Za-km-z]{107}$/;
const pill = (status) =>
  `<span class="pill ${esc(status)}">${esc(status)}</span>`;
const button = (action, text, style = "btn", id = "") =>
  `<button type="button" class="${style}" data-do="${action}" data-id="${esc(id)}">${text}</button>`;
const ib = (action, text, symbol = action) =>
  `<button class="icon" data-do="${action}" aria-label="${text}" title="${text}">${icon(symbol)}</button>`;
const displayLocale = () => data?.display?.locale || "en-GB";
const clockOptions = () => ({
  timeZone: data?.display?.zone === "UTC" ? "UTC" : undefined,
  hourCycle: data?.display?.clock === "12" ? "h12" : "h23",
});
const displayTime = (d) => d.toLocaleTimeString(displayLocale(), clockOptions());
const date = (t) =>
  t
    ? new Date(t * 1000).toLocaleString(displayLocale(), {
        ...clockOptions(),
        month: "short",
        day: "numeric",
        hour: "2-digit",
        minute: "2-digit",
      })
    : "—";
const message = (title, text, type = "") =>
  `<div class="msg ${type}">${icon("info")}<div><strong>${esc(title)}</strong><p>${esc(text)}</p></div></div>`;
const line = (name, value) =>
  `<div class="between line"><span class="muted">${name}</span><strong>${esc(value)}</strong></div>`;
// A public key in full, so it can be compared with the wallet.
const keyLine = (name, value) =>
  `<div class="key-line"><div class="between"><span class="muted">${name}</span>${value ? `<button type="button" class="link" data-copy-text="${esc(value)}">Copy</button>` : ""}</div><code>${esc(value || "—")}</code></div>`;
const keyInput = (label, placeholder = "") =>
  `<label>${label}<textarea class="key-input" name="public" rows="3" required autocomplete="off" autocapitalize="off" spellcheck="false" maxlength="140" placeholder="${placeholder}"></textarea></label>`;
document.addEventListener("click", async (e) => {
  const copy = e.target.closest?.("[data-copy-text]");
  if (!copy) return;
  try {
    await navigator.clipboard.writeText(copy.dataset.copyText);
    toast("Copied");
  } catch {
    toast("Select the text to copy it.");
  }
});
const account = () => data.stores[0],
  admin = () => data.role === "admin";
let activeStore = "",
  view = sessionStorage.getItem("11pay-view") || "",
  data,
  toastTimer,
  selected,
  version = 0,
  query = "",
  filter = "",
  storeFilter = "",
  current = 1;
async function api(action, body = {}, store = activeStore) {
  const res = await fetch("api/" + action, {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      "X-11Pay": "console",
      "X-11Pay-Store": store,
      "X-11Pay-View": view,
      "X-11Pay-Actor": data ? encodeURIComponent(data.name) : "",
    },
    body: JSON.stringify(body),
    cache: "no-store",
    redirect: "error",
  });
  if (res.status === 204) return;
  const result = await res.json().catch(() => null);
  if (!res.ok || !result) {
    if (res.status === 401 && action !== "login") {
      login();
      throw Error("Sign in to continue.");
    }
    if (action === "login" && result?.error?.code === "factor_required") {
      $("#login .second").hidden = false;
      $("#login input[name=otp]").focus();
    }
    const problem = Error(
      result?.error?.message || "Could not reach 11Pay. Try again.",
    );
    problem.code = result?.error?.code;
    throw problem;
  }
  return result;
}
function toast(text) {
  clearTimeout(toastTimer);
  notice.textContent = text;
  notice.hidden = false;
  toastTimer = setTimeout(() => (notice.hidden = true), 3700);
}
// One account can own a store and run the installation. The server grants the
// rights of an administrator only to requests from the administration view.
function setView(next) {
  view = next;
  if (next) sessionStorage.setItem("11pay-view", next);
  else sessionStorage.removeItem("11pay-view");
}
async function switchView(next) {
  const before = [view, activeStore];
  setView(next);
  activeStore = "";
  try {
    const overview = await api("overview");
    version++;
    data = overview;
  } catch (e) {
    // The page still shows the former view, so requests must keep it as well.
    if (data) {
      setView(before[0]);
      activeStore = before[1];
    }
    throw e;
  }
  storeFilter = "";
  history.replaceState(null, "", "#overview");
  render();
}
const viewSwitch = () =>
  data.platform
    ? `<div class="view-switch" role="group" aria-label="View">${[["", "My store"], ["admin", "Administration"]]
        .map(([id, name]) => `<button type="button" data-do="view" data-id="${id}" ${id === view ? 'aria-current="true"' : ""}>${name}</button>`)
        .join("")}</div>`
    : "";
function login() {
  setView("");
  if (data) pendingAuthorization = null;
  version++;
  till = null;
  data = null;
  activeStore = "";
  selected = null;
  dialog.close();
  dialog.innerHTML = "";
  filter = query = storeFilter = "";
  current = 1;
  root.innerHTML = `<div class="login"><main><div class="between">${logo}${badge}</div><h1>Welcome back</h1><p>Sign in to your 11Pay workspace.</p>
 <form id="login"><label>Username<input name="name" autocomplete="username" required placeholder="Your username" maxlength="64"></label>
 <label>Password or access code<input type="password" name="code" required autocomplete="current-password" placeholder="Your password or initial code" maxlength="256"></label>
 <div class="second" hidden><label>Verification code<input name="otp" autocomplete="one-time-code" maxlength="16" placeholder="Authenticator or recovery code"></label></div>
 <p class="hint">First sign-in? Use your private access code, then set a password in Account.</p>
 <p role="alert" class="error"></p><button class="btn primary">Sign in ${icon("exit")}</button></form><div id="access-options" class="row actions"></div>
 ${live ? message("Real payments", "This workspace takes real payments on the main networks. Never share your recovery phrase or private key.", "warn") : message("Test network only", "Use test BTC or LTC. Never enter a wallet recovery phrase or private key.")}</main>
 <section class="art"><div><svg viewBox="0 0 500 320" aria-hidden="true"><defs>
 <linearGradient id="glass" x2="1" y2="1"><stop stop-color="#fff" stop-opacity=".34"/><stop offset="1" stop-color="#fff" stop-opacity=".05"/></linearGradient>
 <linearGradient id="card" x2="0.3" y2="1"><stop stop-color="white"/><stop offset="1" stop-color="#dce9ff"/></linearGradient></defs>
 <g fill="none" stroke="#fff" stroke-opacity=".28"><ellipse cx="250" cy="162" rx="252" ry="104" transform="rotate(-16 250 162)"/><ellipse cx="250" cy="162" rx="229" ry="86" transform="rotate(-16 250 162)"/></g>
 <g transform="rotate(-12 250 155)"><rect x="100" y="52" width="288" height="183" rx="24" fill="url(#glass)" stroke="#ffffff90"/><rect x="130" y="78" width="288" height="183" rx="24" fill="url(#card)"/><rect x="156" y="101" width="42" height="33" rx="8" fill="#2257df"/><path d="M164 118h24l-6-7m6 7-6 7" stroke="white" fill="none" stroke-width="3"/>
 <path d="M160 172h155M160 190h100" stroke="#b6cdf9" stroke-width="9" stroke-linecap="round"/>
 <g fill="#2257df"><circle cx="163" cy="229" r="6"/><circle cx="182" cy="229" r="6"/><circle cx="201" cy="229" r="6"/><circle cx="220" cy="229" r="6"/></g></g>
 <circle cx="105" cy="120" r="46" fill="#f5ad34" stroke="#ffce6c" stroke-width="5"/><text x="105" y="139" font-size="54" font-weight="700" text-anchor="middle" fill="white">₿</text>
 <circle cx="389" cy="232" r="41" fill="#17bc92" stroke="#94f2dc" stroke-width="4"/><path d="M370 232l12 12 26-28" stroke="white" stroke-width="8" stroke-linecap="round" stroke-linejoin="round" fill="none"/></svg>
 <h2>From invoice to confirmation.</h2><p>Follow every payment across your stores, from the first request to the last update.</p></div></section></div>`;
  showAccess().catch(error);
}
function metrics() {
  return (
    '<div class="metrics">' +
    [
      ["Invoices", data.count, "All recorded invoices", "payments", "blue"],
      [
        "Awaiting payment",
        data.activitySummary.waiting,
        "Pending or confirming",
        "clock",
        "amber",
      ],
      [
        "Marked paid",
        data.activitySummary.paid,
        "Status reported by Bitcart",
        "ok",
        "green",
      ],
    ]
      .map(
        ([name, n, caption, symbol, tone]) =>
          `<div class="card pad metric"><div class="between"><span class="label">${name}</span><span class="square ${tone}">${icon(symbol)}</span></div><b>${n}</b><small>${caption}</small></div>`,
      )
      .join("") +
    "</div>"
  );
}
function graph() {
  // Group once by calendar day in the same zone used by the invoice table.
  const utc = data.display?.zone === "UTC";
  const key = (d) => utc ? d.toISOString().slice(0, 10) : d.toDateString();
  const counts = new Map();
  for (const [minute, total] of Object.entries(data.activitySummary.minutes)) {
    const day = key(new Date(Number(minute) * 60000));
    counts.set(day, (counts.get(day) || 0) + total);
  }
  const days = Array.from({ length: 7 }, (_, i) => {
    const d = new Date(data.now);
    if (utc) d.setUTCDate(d.getUTCDate() - 6 + i);
    else d.setDate(d.getDate() - 6 + i);
    return {
      name: d.toLocaleDateString(displayLocale(), {
        weekday: "short", timeZone: clockOptions().timeZone,
      }),
      count: counts.get(key(d)) || 0,
    };
  });
  const max = Math.max(1, ...days.map((d) => d.count));
  return `<section class="card pad"><div class="between"><h2>Invoice activity</h2><small>Last 7 days</small></div><div class="chart">${days
    .map((d) => {
      const h = (d.count * 100) / max;
      return `<div class="day"><strong>${d.count}</strong><svg viewBox="0 0 32 104" preserveAspectRatio="none" aria-hidden="true"><rect fill="#f1f5fc" width="32" height="104" rx="6"/><rect y="${104 - h}" width="32" height="${h}" rx="5" fill="currentColor"/></svg><small>${d.name}</small></div>`;
    })
    .join(
      "",
    )}</div>${data.activitySummary.missingDate ? "<p><small>Earlier invoices without dates are excluded.</small></p>" : ""}</section>`;
}
function summary() {
  const paused = data.stores.filter((st) => st.paused).length;
  const inactive = data.stores.filter((st) => !st.paused && planBlocked(st)).length;
  const active = data.stores.length - paused - inactive;
  return `<section class="card pad"><div class="between"><h2>${admin() ? "Store overview" : "Store details"}</h2><a class="link" href="${admin() ? "#stores" : staff() ? "#invoices" : "#wallets"}">Manage →</a></div>${admin() ? line("Active stores", active) + line("Paused stores", paused) + (inactive ? line("Inactive subscriptions", inactive) : "") : line("Store", account().name) + line("Currency", account().currency)}${line(
    "Connected wallets",
    data.stores.reduce((n, st) => n + st.wallets.length, 0),
  )}${line("Network", network)}</section>`;
}
const walletLocked = () => data.platform && !data.security.otp && !data.security.passkey;
const nameFor = (id) => data.stores.find((x) => x.id === id)?.name || "—";
function invoices(full) {
  return `<section class="card"><div class="between tablebar"><h2>${full ? "All invoices" : "Recent invoices"}</h2>${full ? `<div class="row"><input id="search" type="search" aria-label="Search invoices" placeholder="Search orders…" value="${esc(query)}"><select id="filter" aria-label="Filter status"><option value="">All statuses</option>${["pending", "confirming", "paid", "expired", "failed", "refunded"].map((s) => `<option ${s === filter ? "selected" : ""} value="${s}">${s[0].toUpperCase() + s.slice(1)}</option>`).join("")}</select></div>` : '<a class="link" href="#invoices">View all →</a>'}</div>${storeFilter ? `<div class="pad">${button("clear", esc(nameFor(storeFilter)) + " ×")}</div>` : ""}<div id="results"></div></section>`;
}
function results() {
  const full = location.hash === "#invoices",
    size = full ? 12 : 5;
  const rows = data.invoices.filter(
    (x) =>
      !full ||
      ((!filter || filter === (x.Refunded ? "refunded" : x.Status)) &&
        (!storeFilter || storeFilter === x.Store) &&
        [
          x.Order,
          nameFor(x.Store),
          x.ID,
          x.Sale?.Name,
          x.Sale?.Code,
          x.Sale?.Items?.map((i) => [i.Name, i.Category, i.Discount]),
          x.Receipt?.Hashes,
        ]
          .join(" ")
          .toLowerCase()
          .includes(query.toLowerCase())),
  );
  const pages = Math.ceil(rows.length / size);
  current = Math.max(1, Math.min(current, pages));
  $("#results").innerHTML = rows.length
    ? `<div class="scroll"><table><thead><tr><th>Order</th>${admin() ? "<th>Store</th>" : ""}<th>Status</th><th>Amount</th><th>Created</th><th></th></tr></thead><tbody>${rows
        .slice((current - 1) * size, current * size)
        .map(
          (x) =>
            `<tr><td>${button("invoice", esc(x.Order), "link name", x.ID)}</td>${admin() ? `<td><span class="name">${esc(nameFor(x.Store))}</span></td>` : ""}<td>${pill(x.Refunded ? "refunded" : x.Status)}</td><td><strong>${esc(x.Amount || "—")} ${esc(x.Currency)}</strong></td><td class="muted">${date(x.Created)}</td><td>${button("invoice", "Details", "link", x.ID)}</td></tr>`,
        )
        .join(
          "",
        )}</tbody></table></div>${full && pages > 1 ? `<div class="between tablebar">${button("prev", "Previous")} Page ${current} of ${pages} ${button("next", "Next")}</div>` : ""}`
    : `<div class="empty">${data.count ? "No matching invoices." : "No invoices yet."}</div>`;
}
const planBlocked = (st) => st?.subscription && st.subscription.state !== "active";
function planStatus(st) {
  if (!st.subscription) return "";
  const p = st.subscription;
  const status = p.review ? "Review payment" : p.pending ? "Invoice pending" : p.state;
  return `<small>Plan · ${esc(status)}${p.until ? " · " + esc(stamp(p.until * 1000)) : ""}</small>`;
}
function stores() {
  return `<section class="card"><div class="between tablebar"><h2>All stores</h2><small>${data.stores.length} total</small></div><div class="scroll"><table><thead><tr><th>Store</th><th>Status</th><th>Networks</th><th>Webhooks</th><th>Actions</th></tr></thead><tbody>${data.stores.map((st) => `<tr><td><a class="link name" href="#store/${esc(st.id)}">${esc(st.name)}</a><small>${esc(st.currency)} · ${esc(st.id)}</small></td><td>${pill(st.paused ? "paused" : planBlocked(st) ? "inactive" : "active")}${planStatus(st)}</td><td>${esc(st.wallets.map((w) => w.coin).join(" · ") || "No wallets")}</td><td>${st.hooks}</td><td><div class="row">${button("store", "Invoices", "link", st.id)}${st.reviewInvoice ? button("plan-review", "Review", "btn", st.id) : ""}${button("pause", st.paused ? "Resume" : "Pause", "btn", st.id)}</div></td></tr>`).join("")}</tbody></table></div></section>`;
}
function wallets() {
  return `${walletLocked() ? message("Extra protection required", "This account also runs the installation. Set up an authenticator or a passkey in Account before you connect a wallet.", "warn") + '<p><a class="btn" href="#account">Open Account</a></p>' : ""}${data.walletPending ? message("Wallet change unfinished", "New payments are on hold. Verify the receiving wallet before resuming.", "warn") : ""}${account().wallets.length ? '<div id="finance" role="status">Checking balances…</div>' : ""}<div class="networks">${[
    "BTC",
    "LTC",
  ]
    .map((c) => {
      const existing = account().wallets.find((w) => w.coin === c);
      return `<section class="card pad"><div class="between"><div class="row"><span class="coin ${c}">${c === "BTC" ? "₿" : "Ł"}</span><h2>${c === "BTC" ? "Bitcoin" : "Litecoin"}</h2></div>${pill(existing ? "active" : "not linked")}</div>${line("Network", c + " " + network)}${keyLine("Public key", existing?.key)}<div class="actions">${existing || data.walletPending?.coin === c ? rotationAction(c) : data.walletPending ? "Wallet change pending" : account().paused ? "Store paused" : button("add", "Connect " + c + " wallet", "btn", c)}</div></section>`;
    })
    .join("")}${poolCards()}</div><div id="wallet-pool"></div>${receiverHistory()}${live ? message("Connect a dedicated wallet you control", "Use a fresh account for each network. An extended public key reveals address history. Never enter a recovery phrase or private key. Verify the first checkout address in your receiving wallet before paying.", "warn") : message("Only connect a test wallet you control", "Use an extended public key from a dedicated testnet wallet. It reveals address history. Never use a mainnet wallet, recovery phrase or private key.", "warn")}`;
}
function setup() {
  document.title = "Create store · 11Pay Mainnet";
  root.innerHTML = `<main class="setup">
    <div class="between">${logo}<div class="row">${badge}${data.platform ? button("view", "Administration", "link", "admin") : ""}${button("first-password", "Account", "link")}${ib("logout", "Sign out", "exit")}</div></div>
    <section class="card pad">
      <div class="eyebrow">Merchant setup · 1 of 2</div>
      <h1>Create your store</h1>
      <p>Choose a name for checkout and a currency for your invoices. Next, connect your receiving wallet.</p>
      <form id="setup">
       <label>Store name<input name="name" maxlength="100" required autocomplete="organization" placeholder="Business or store name"></label>
       <label>Invoice currency<select name="currency" required>
         <option value="">Choose currency</option><option value="EUR">EUR · Euro</option><option value="USD">USD · US dollar</option>
       </select></label>
       ${message("Before you continue", "You can create one store. Its currency cannot be changed here. Payments go directly to your wallet.")}
       <p role="alert" class="error"></p><button class="btn primary">Create store ${icon("right")}</button>
      </form>
    </section>
  </main>`;
}
function render() {
  if (!data) return;
  if (data.setup && location.hash !== "#account") return setup();
  const pages = visiblePages();
  const shown = detailPage();
  const key = shown ? shown.page : Object.hasOwn(pages, location.hash.slice(1))
    ? location.hash.slice(1)
    : "overview";
  const [title, , desc] = shown ? [esc(shown.title), "", shown.kind] : pages[key],
    st =
      account() ||
      (data.setup ? { name: "Store setup", wallets: [] } : undefined),
    role = admin() ? "Administrator" : staff() ? data.access : "Merchant";
  if (!admin() && !st) {
    login();
    toast("No assigned store. Contact your operator.");
    return;
  }
  const blocked = !admin() && st.paused,
    noWallet = !admin() && !st.wallets.length;
  document.title = (shown ? shown.title : title) + " · 11Pay " + network;
  root.innerHTML = `<div class="layout">
 <aside id="sidebar"><div class="between brand-line">${logo}<div class="mobile">${ib("close","Close menu")}</div></div>
 <div class="row workspace"><div class="square blue">${icon(admin()?"security":"store")}</div><div><strong>${esc(admin()?"Operations":st.name)}</strong><small>${role}</small></div></div>
 ${viewSwitch()}${storePicker()}${navigation(pages,key)}
 <div class="side-note">${icon(live?"security":"info",15)}${live?"Mainnet · Real funds":"Testnet · Test coins only"}</div></aside>
 <button class="nav-shade" data-do="close" aria-label="Dismiss navigation" tabindex="-1"></button>
 <div class="work-area"><header class="top between">
 <div class="row location"><div class="mobile">${ib("menu","Open menu")}</div>${logo}
 <div class="row crumb"><span class="muted">${role}</span>${icon("right",13)}<strong>${title}</strong></div></div>
 <div class="row tools">
 <button type="button" data-do="jump" class="jump" aria-label="Go to page" aria-keyshortcuts="Control+K Meta+K">${icon("find",16)}<span>Go to page</span><kbd>${/Mac/.test(navigator.platform)?"⌘":"Ctrl+"}K</kbd></button>
 ${badge}${ib("sync","Refresh")}<a href="#account" class="profile" title="Account" aria-label="Account settings"><span class="avatar">${esc(data.name[0].toUpperCase())}</span><strong>${esc(data.name)}</strong></a>${ib("logout","Sign out","exit")}</div></header>
 <main class="content">${shown ? `<a class="link back" href="#${shown.page}">← ${pages[key][0]}</a>` : ""}<div class="heading between"><div><h1>${title}</h1><p>${desc}</p></div>
 ${shown ? "" : pageActions(key)}${admin() || blocked || planBlocked(st) || data.access === "viewer" || (staff() && noWallet) || !["overview", "invoices", "links"].includes(key) ? "" : noWallet ? '<a class="btn primary" href="#wallets">Connect a wallet →</a>' : button("new", icon("plus") + " New invoice", "btn primary")}</div>
 ${data.setup ? '<a class="btn" href="#overview">Return to store setup</a>' : key === "account" ? "" : blocked ? message("Store paused", "You can still review existing invoices.", "warn") : !staff() && noWallet && ["overview", "invoices", "links"].includes(key) ? message("Connect your first wallet", "Add your own BTC or LTC wallet before creating an invoice.") : ""}
 ${!admin() && !blocked && planBlocked(st) && key !== "subscription" && key !== "account" ?
 message("Hosted access inactive", data.plan ? "Open Subscription to activate this store." : "Ask the store owner to check the subscription.", "warn") : ""}
 ${key !== "reports" && data.count > 500 ? message("Latest 500 invoices", "Invoice search here covers the 500 most recent records. Dashboard totals and activity include all matching records.") : ""}
 ${shown ? detailView() : key === "overview" ? metrics() + '<div class="panels">' + graph() + summary() + "</div>" + invoices(false) : key === "invoices" ? invoices(true) : key === "stores" ? stores() : key === "wallets" ? wallets() : workspacePage(key)}</main></div></div>`;
  const toggle=$('[data-do="menu"]');
  toggle.setAttribute("aria-expanded","false");
  toggle.setAttribute("aria-controls","sidebar");
  if ($("#results")) results();
  if (shown) return loadDetail().catch(error);
  loadWorkspace(key);
}
async function refresh() {
  const id = ++version,
    overview = await api("overview");
  if (version === id) {
    data = overview;
    render();
  }
}
function modal(title, body) {
  dialog.innerHTML = `<div class="between"><h2 id="title">${title}</h2>${ib("dismiss", "Close", "close")}</div>${body}<div class="error" role="alert"></div>`;
  if (!dialog.open) dialog.showModal();
}
function details(v) {
  selected = v;
  const link = String(v.checkout_url);
  const canOpen =
    !admin() &&
    ["pending", "confirming"].includes(v.status) &&
    link.startsWith("https://");
  modal(
    "Invoice details",
    `<div class="total"><div class="between">${pill(v.refunded ? "refunded" : v.status)}${badge}</div><h1>${esc(v.amount)} ${esc(v.currency)}</h1><small>Last checked with Bitcart at ${displayTime(new Date())}</small></div>
 ${line("Order", v.order_id)}${line("Invoice ID", v.id)}${line("Received", (v.paid_amount || "0") + " " + v.currency)}
 ${receiptInfo(v)} ${fileActions(v)}
 ${canOpen ? `<div class="row actions"><a class="btn primary" rel="noopener noreferrer" target="_blank" href="${esc(link)}">Open checkout ↗</a>${button("copy", icon("copy", 15) + " Copy link")}</div>` : ""}
 ${message(network, live ? "Real funds. Check the address against your receiving wallet before sending or sharing. Status is reported by Bitcart." : "Payment status comes from Bitcart. This screen does not independently verify the blockchain.")}
 ${!staff() && !admin() ? button("draft", "Message draft", "btn", v.id) : ""} ${!staff() && !admin() && v.status === "paid" ? button("refund", "Log refund", "btn", v.id) : ""}
 ${button("invoice", icon("sync", 15) + " Check status", "btn", v.id)}`,
  );
}
function error(e) {
  const label = dialog.open
    ? $("#dialog .error")
    : $("#login .error, .setup .error");
  if (label) label.textContent = e.message;
  else toast(e.message);
}
document.addEventListener("click", async (e) => {
  const el = e.target.closest("[data-do]");
  if (e.target.closest("nav a") && $("aside.open")) menuOpen(false);
  if (!el) return;
  const { do: action, id } = el.dataset;
  el.disabled = true;
  try {
    if (action === "dismiss") {
      dialog.close();
      return;
    }
    if (!data) {
      if (action === "passkey-login") await signWithKey();
      if (["recover", "signup"].includes(action))
        modal(
          action === "recover" ? "Recover password" : "Register",
          submit(action, emailField(), "Send verification link"),
        );
      if (action === "join")
        modal(
          "Join with an invitation",
          submit("accept", field("Invitation code", "token", "", 'required autocomplete=off spellcheck=false maxlength=64 placeholder="XXXX-XXXX-XXXX"') + newLogin(), "Create account"),
        );
      if (action === "open-account")
        modal("Create merchant account", submit("open-account", newLogin(), "Create account"));
      return;
    }
    if (action === "copy-code") {
      await navigator.clipboard.writeText(dialog.querySelector(".invite-code").textContent);
      toast("Copied");
      return;
    }
    if (action === "copy-invite") {
      await navigator.clipboard.writeText(
        dialog.querySelector("textarea").value,
      );
      toast("Copied");
      return;
    }
    if (accessDialog(action, id)) return;
    if (basketAction(action, id)) return;
    if (await workspaceAction(action, id)) return;
    switch (action) {
      case "prove-passkey":
        el.disabled = false;
        await provePasskey(el.closest("form"), id || el.closest("form").getAttribute("id"));
        break;
      case "view":
        await switchView(id);
        break;
      case "wallet-pool":
        await openPoolWallet(id);
        break;
      case "jump":
        jumpToPage();
        break;
      case "close":
      case "menu":
        menuOpen(action==="menu");
        break;
      case "logout":
        await api("logout");
        login();
        break;
      case "sync":
        await refresh();
        toast("Updated");
        break;
      case "dismiss":
        dialog.close();
        break;
      case "prev":
        current--;
        results();
        break;
      case "next":
        current++;
        results();
        break;
      case "clear":
        storeFilter = "";
        render();
        break;
      case "store":
        storeFilter = id;
        location.hash = "invoices";
        break;
      case "invoice": {
        const scope = data;
        const v = await api("invoice", { id });
        if (scope !== data || root.inert) break;
        const row = data.invoices.find((x) => x.ID === id);
        if (row) {
          Object.assign(row, {
            Amount: v.amount,
            Currency: v.currency,
            Status: v.status,
            Paid: v.paid_amount,
            Exception: v.exception,
            Refunded: v.refunded,
            Sale: v.product,
            Receipt: v.hashes?.length
              ? { Coin: v.coin, Hashes: v.hashes.join(",") }
              : null,
          });
          render();
        }
        details(v);
        break;
      }
      case "copy":
        await navigator.clipboard.writeText(selected.checkout_url);
        el.textContent = "Copied";
        break;
      case "new":
        modal(
          live ? "New invoice" : "New test invoice",
          `<p>${esc(account().name)} · ${network}</p><form id="create">
 <label>Amount (${esc(account().currency)})<input name="amount" type="number" inputmode="decimal" min="0.01" max="999999999" step="0.01" required placeholder="0.00"></label>
 <label>Order reference<input required name="order" maxlength="64" pattern="[A-Za-z0-9_\\-]+" value="INV-${crypto.randomUUID().slice(0, 8).toUpperCase()}"></label>
 <label>Description (optional)<input name="description" maxlength="160" placeholder="Order description"></label>
 ${customerField()}<button class="btn primary">Create invoice</button></form>`,
        );
        break;
      case "add":
        if (walletLocked()) {
          toast("Set up an authenticator or a passkey in Account first.");
          break;
        }
        modal(
          "Connect " + esc(id) + " wallet",
          `<form id="wallet"><input type="hidden" name="coin" value="${esc(id)}">
 ${live ? message("Watch-only wallet", "Use a dedicated mainnet account for " + esc(id) + ". Check the coin and account carefully. Never enter a private key or seed phrase.", "warn") : message("Watch-only wallet", "Only enter an extended public key for a testnet wallet you own. Never enter a private key or seed phrase.", "warn")}
 ${keyInput(network + " public key", live ? (id === "BTC" ? "xpub… / ypub… / zpub…" : "Litecoin extended public key") : "tpub… / upub… / vpub…")}
 <label class="row"><input type="checkbox" class="check" required> I control this ${network.toLowerCase()} wallet.</label>
 ${data.platform ? proof("wallet") : ""}
 <button class="btn primary">Connect wallet</button></form>`,
        );
        break;
      case "pause": {
        const st = data.stores.find((x) => x.id === id);
        modal(
          st.paused ? "Resume store?" : "Pause store?",
          `<form id="pause"><input type="hidden" name="store" value="${esc(id)}"><p>${esc(st.name)} ${st.paused ? (planBlocked(st) ? "will resume. New invoices also require an active subscription." : "will be able to create invoices again.") : "will stop accepting new invoices. Existing payments remain available."}</p><button class="btn primary">${st.paused ? "Resume" : "Pause"} store</button></form>`,
        );
        break;
      }
    }
  } catch (e) {
    error(e);
  } finally {
    el.disabled = false;
  }
});
document.addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = e.target,
    action = f.getAttribute("id"),
    body = Object.fromEntries(new FormData(f)),
    btn = f.querySelector("button:not([type=button])");
  const scope = data,
    inModal = dialog.contains(f);
  const currentForm = () =>
    scope === data && !root.inert && f.isConnected && (!inModal || dialog.open);
  if (btn.disabled) return;
  btn.disabled = true;
  try {
    const only = f.querySelector("[data-passkey-only]");
    if (only && !f.passkey) f.passkey = await askPasskey(only.dataset.passkeyOnly || action);
    if (f.passkey) {
      body.passkey = f.passkey;
      delete f.passkey;
      delete body.current;
      delete body.otp;
    }
    if (typeof body.public === "string") body.public = body.public.replace(/\s+/g, "");
    if (
      ["wallet", "wallet-preview", "replace-wallet"].includes(action) &&
      !keyPattern(body.coin).test(body.public)
    ) {
      f.elements.public.value = "";
      throw Error(
        `Only ${network.toLowerCase()} extended public keys are accepted. Nothing was sent.`,
      );
    }
    if (action === "login") {
      body.password = body.code;
      delete body.code;
    }
    if (action === "basket-payment") { await basketPayment(f, body, currentForm); return; }
    if (await accessSubmit(action, body, currentForm)) return;
    if (await workspaceSubmit(action, body, f, currentForm)) return;
    if (!currentForm()) return;
    if (action === "pause")
      body.paused = !data.stores.find((x) => x.id === body.store).paused;
    if (action === "create") {
      body.amount = Number(body.amount).toFixed(2);
      if (body.product) body.quantity = Number(body.quantity);
    }
    if (action === "create" && body.product && location.hash === "#register") {
      await quickPayment(body,currentForm);
      return;
    }
    const result = await api(action, body);
    if (!currentForm()) return;
    if (action === "display") {
      data.display = result;
      render();
      toast("Display preferences saved");
      return;
    }
    if (action === "login" || action === "setup") {
      data = result;
      if (action === "setup") location.hash = "wallets";
      render();
      return;
    }
    if (action === "create" && location.hash === "#register") {
      openRegister(result.id);
      await refresh();
      return;
    }
    dialog.close();
    if (action === "create") details(result);
    else toast(action === "pause" ? "Store updated" : "Wallet connected. Compare the public key with your wallet.");
    await refresh();
  } catch (e) {
    if (currentForm()) error(e);
  } finally {
    btn.disabled = false;
  }
});
document.addEventListener("input", (e) => {
  if (e.target.id === "search" || e.target.id === "filter") {
    query = $("#search").value;
    filter = $("#filter").value;
    current = 1;
    results();
  }
});
window.addEventListener("hashchange", async () => {
  if (
    await linkScreen().catch((e) => {
      error(e);
      return true;
    })
  )
    return;
  dialog.close();
  filter = query = "";
  current = 1;
  if (location.hash !== "#invoices") storeFilter = "";
  render();
  window.scrollTo(0, 0);
});
dialog.addEventListener("close", () => {
  if (!dialog.open) {
    selected = null;
    dialog.replaceChildren();
  }
});
window.addEventListener("pageshow", (e) => {
  if (e.persisted) {
    login();
    refresh().catch(error);
  }
});
setInterval(() => {
  if (
    data &&
    !data.setup &&
    !root.inert &&
    !document.hidden &&
    !dialog.open &&
    !document.querySelector("main.content form, .pool-wallet") &&
    !document.activeElement.matches("input,select") &&
    !$("aside.open")
  )
    refresh().catch(error);
}, 60000);
if (pendingAuthorization) setView(""); // only the store owner can approve it
refresh()
  .catch((e) => {
    // Another account signed in since this tab showed the administration.
    if (!view || $("#login")) throw e;
    setView("");
    return refresh();
  })
  .catch((e) => {
    if (!$("#login")) {
      login();
      error(e);
    }
  })
  .then(() => linkScreen())
  .catch((e) => {
    error(e);
  });
