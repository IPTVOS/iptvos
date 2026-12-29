"use strict";
const $ = (s) => document.querySelector(s),
  root = $("#root"),
  dialog = $("#dialog"),
  notice = $("#notice");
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
    ? `<div class="segments view-switch" role="group" aria-label="View">${[["", "My store"], ["admin", "Administration"]]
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
  root.innerHTML = `<div class="login"><main><div class="between">${logo}${badge}</div><h1>Sign in</h1><p>Open your 11Pay workspace.</p>
 <form id="login"><label>Username<input name="name" autocomplete="username" required placeholder="Your username" maxlength="64"></label>
 <label>Password or access code<input type="password" name="code" required autocomplete="current-password" placeholder="Your password or initial code" maxlength="256"></label>
 <div class="second" hidden><label>Verification code<input name="otp" autocomplete="one-time-code" maxlength="16" placeholder="Authenticator or recovery code"></label></div>
 <p class="hint">First sign-in? Use your private access code, then set a password in Account.</p>
 <p role="alert" class="error"></p><button class="btn primary">Sign in</button></form><div id="access-options" class="row actions"></div>
 ${live ? message("Real payments", "This workspace takes real payments on the main networks. Never share your recovery phrase or private key.", "warn") : message("Test network only", "Use test BTC or LTC. Never enter a wallet recovery phrase or private key.")}${themeSwitch()}</main>
 <section class="promise" aria-label="About 11Pay"><h2>Your customers pay you, not us.</h2><ul>${[["BTC", "Bitcoin and Litecoin", "To your own wallet"], ["USDT", "USDT and USDC", "TRON, BNB Smart Chain, Ethereum"], ["ETH", "ETH, BNB and TRX", "On their own networks"]]
   .map(([coin, name, note]) => `<li>${coinMark(coin)}<strong>${name}</strong><span>${note}</span></li>`).join("")}</ul></section></div>`;
  showAccess().catch(error);
}
const walletLocked = () => data.platform && !data.security.otp && !data.security.passkey;
const nameFor = (id) => data.stores.find((x) => x.id === id)?.name || "—";
const shownStatus = (x) => (x.Refunded ? "refunded" : x.Status);
function statusTabs() {
  const count = (s) => data.invoices.filter((x) => (!s || s === shownStatus(x)) && (!storeFilter || storeFilter === x.Store)).length;
  const states = ["pending", "confirming", "paid", "expired", "failed", "refunded"].filter((s) => s === filter || count(s));
  return tabs("Status", [["", "All", count("")], ...states.map((s) => [s, s[0].toUpperCase() + s.slice(1), count(s)])], filter);
}
function invoices(full) {
  return `<section class="card"${full ? ' id="statuses" aria-label="All invoices"' : ""}><div class="between tablebar">${full ? statusTabs() : "<h2>Latest invoices</h2>"}${full ? `<input id="search" type="search" aria-label="Search invoices" placeholder="Search orders…" value="${esc(query)}">` : '<a class="link" href="#invoices">View all</a>'}</div>${storeFilter ? `<div class="pad">${button("clear", esc(nameFor(storeFilter)) + " ×")}</div>` : ""}<div id="results"></div></section>`;
}
function results() {
  const full = location.hash === "#invoices",
    size = full ? 12 : 5;
  const rows = data.invoices.filter(
    (x) =>
      !full ||
      ((!filter || filter === shownStatus(x)) &&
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
            `<tr><td>${button("invoice", esc(x.Order), "link name", x.ID)}</td>${admin() ? `<td><span class="name">${esc(nameFor(x.Store))}</span></td>` : ""}<td>${pill(x.Refunded ? "refunded" : x.Status)}</td><td class="num">${esc(x.Amount || "—")} ${esc(x.Currency)}</td><td class="muted">${date(x.Created)}</td><td>${button("invoice", "Details", "link", x.ID)}</td></tr>`,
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
function setup() {
  document.title = "Create store · 11Pay Mainnet";
  root.innerHTML = `<main class="setup">
    <div class="between">${logo}<div class="row">${badge}${data.platform ? button("view", "Administration", "link", "admin") : ""}${button("first-password", "Account", "link")}${ib("logout", "Sign out", "exit")}</div></div>
    <section class="card pad">
      <h1>Create your store</h1>
      <p>Step 1 of 2. Choose a name for checkout and a currency for your invoices. Next, connect your receiving wallet.</p>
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
 <div class="row workspace"><div class="square">${admin()?icon("security",16):esc(st.name[0]?.toUpperCase()||"")}</div><div><strong>${esc(admin()?"Operations":st.name)}</strong><small>${role}</small></div></div>
 ${viewSwitch()}${storePicker()}
 <button type="button" data-do="jump" class="jump" aria-label="Go to page" aria-keyshortcuts="Control+K Meta+K">${icon("find",16)}<span>Go to page</span><kbd>${/Mac/.test(navigator.platform)?"⌘":"Ctrl+"}K</kbd></button>
 ${navigation(pages,key)}
 <div class="side-foot"><div class="side-note">${icon(live?"security":"info",15)}${live?"Mainnet · Real funds":"Testnet · Test coins only"}</div>${themeSwitch()}
 <div class="row"><a href="#account" class="profile ${key==="account"?"current":""}" title="Account" ${key==="account"?'aria-current="page"':""}><span class="avatar">${esc(data.name[0].toUpperCase())}</span><strong>${esc(data.name)}</strong></a>${ib("sync","Refresh")}${ib("logout","Sign out","exit")}</div></div></aside>
 <button class="nav-shade" data-do="close" aria-label="Dismiss navigation" tabindex="-1"></button>
 <div class="work-area"><header class="top between">${ib("menu","Open menu")}${logo}${badge}</header>
 <main class="content">${shown ? `<a class="link back" href="#${shown.page}">Back to ${pages[key][0]}</a>` : ""}<div class="heading between"><div><h1>${title}</h1><p>${desc}</p></div>
 ${!shown || key === "wallets" ? pageActions(key) : ""}${admin() || blocked || planBlocked(st) || data.access === "viewer" || (staff() && noWallet) || !["overview", "invoices", "links"].includes(key) ? "" : noWallet ? '<a class="btn primary" href="#wallets">Connect a wallet</a>' : button("new", icon("plus") + " New invoice", "btn primary")}</div>${shown ? "" : sectionTabs(pages, key)}
 ${data.setup ? '<a class="btn" href="#overview">Return to store setup</a>' : key === "account" ? "" : blocked ? message("Store paused", "You can still review existing invoices.", "warn") : !staff() && noWallet && ["overview", "invoices", "links"].includes(key) && !(key === "overview" && starting()) ? data.receiving ? message("Shop payments only", "Your shop can use the addresses you added. To create invoices here, also connect a BTC or LTC wallet.") : message("Connect your first wallet", "Add your own BTC or LTC wallet before creating an invoice.") : ""}
 ${!admin() && !blocked && planBlocked(st) && key !== "subscription" && key !== "account" ?
 message("Hosted access inactive", data.plan ? "Open Subscription to activate this store." : "Ask the store owner to check the subscription.", "warn") : ""}
 ${key !== "reports" && data.count > 500 ? message("Latest 500 invoices", "Invoice search here covers the 500 most recent records. Dashboard totals and activity include all matching records.") : ""}
 ${shown ? shown.page === "wallets" ? networkPage(shown.id) : detailView() : key === "overview" ? homePage() : key === "invoices" ? invoices(true) : key === "stores" ? stores() : key === "wallets" ? walletPage() : workspacePage(key)}</main></div></div>`;
  const toggle=$('[data-do="menu"]');
  toggle.setAttribute("aria-expanded","false");
  toggle.setAttribute("aria-controls","sidebar");
  if ($("#results")) results();
  if (shown) return (shown.page === "wallets" ? loadNetwork(shown.id) : loadDetail()).catch(error);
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
function modal(title, body, kind = "") {
  dialog.className = kind;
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
 ${actionRow(
   !staff() && !admin() ? button("draft", "Message draft", "btn", v.id) : "",
   !staff() && !admin() && v.status === "paid" ? button("refund", "Log refund", "btn", v.id) : "",
   button("invoice", icon("sync", 15) + " Check status", "btn", v.id),
 )}`,
    "sheet",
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
  if (e.target.closest("aside a") && $("aside.open")) menuOpen(false);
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
document.addEventListener("click", (e) => {
  const tab = e.target.closest?.("#statuses [data-tab]");
  if (!tab) return;
  filter = tab.dataset.tab;
  current = 1;
  for (const x of tab.parentElement.children) x.setAttribute("aria-pressed", String(x === tab));
  results();
});
document.addEventListener("input", (e) => {
  if (e.target.id === "search") {
    query = e.target.value;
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
