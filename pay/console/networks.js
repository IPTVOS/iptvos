"use strict";
// Wallets: an overview of every network that the store receives on, and one
// page per network. Receiving addresses themselves are managed by loadTronPool.

// A console has either the test networks or the main ones. The browser cannot
// supply payment evidence, change a receiving address or settle an invoice.
const poolChains = {
  Shasta: { title:"TRON · Shasta", assets:["TRX"], tip:"tron" },
  Sepolia: { title:"Ethereum · Sepolia", chain:"0xaa36a7", assets:["USDT","USDC","ETH"], tip:"eth" },
  "BSC Testnet": { title:"BNB Smart Chain · Testnet", chain:"0x61", assets:["USDT","USDC","BNB"], tip:"bsc" },
  TRON: { title:"TRON", live:true, assets:["TRX"], tip:"tron" },
  Ethereum: { title:"Ethereum", live:true, chain:"0x1", assets:["USDT","USDC","ETH"], tip:"eth" },
  BSC: { title:"BNB Smart Chain", live:true, chain:"0x38", assets:["USDT","USDC","BNB"], tip:"bsc" },
};
const keyCoins = { BTC: "Bitcoin", LTC: "Litecoin" };
const poolTips = {
  tron: { coins:"Recommended: USDT. It follows the US dollar. The price of TRX moves.", fee:"TRX" },
  eth: { coins:"Recommended: USDT and USDC. Network fees can be high, so it suits larger amounts.", fee:"ETH" },
  bsc: { coins:"Recommended: USDT and USDC. They follow the US dollar. The price of BNB moves.", fee:"BNB" },
};
// Public pages about an address. Opening one shows the address to that site.
const explorers = {
  TRON: "https://tronscan.org/#/address/",
  Shasta: "https://shasta.tronscan.org/#/address/",
  Ethereum: "https://etherscan.io/address/",
  Sepolia: "https://sepolia.etherscan.io/address/",
  BSC: "https://bscscan.com/address/",
  "BSC Testnet": "https://testnet.bscscan.com/address/",
};
const addressLimit = 64;
const isArchived = s => !!s.Info?.Archived;
const addressStates = {
  Available: ["available", "green"], Reserved: ["in use", "blue"], Monitoring: ["in use", "blue"],
  Paused: ["paused", "amber"], Review: ["review", "amber"], "Catching up": ["catching up", ""],
};
const addressName = s => s.Info?.Label || "Address " + s.Number;
const poolCoins = n => poolChains[n].chain ? poolChains[n].assets : ["USDT", ...poolChains[n].assets];
const coinOn = (n, coin) => !(data.coinsOff || []).includes(n + "/" + coin);
const poolNetworks = () => data.tronPool && !staff() ? (data.poolNetworks || ["Shasta"]).filter(n => poolChains[n]) : [];
const walletIds = () => [...Object.keys(keyCoins), ...poolNetworks()];
const walletTitle = id => keyCoins[id] || poolChains[id]?.title || id;
const walletLink = id => "#wallets/" + encodeURIComponent(id);
const walletMark = id => {
  const native = keyCoins[id] ? id : poolChains[id].assets.at(-1);
  return coinMark(native, { ETH:"Ξ", BNB:"B", TRX:icon("tron", 18) }[native]);
};

// Transfers of a tracking feed.
const rowWaiting = r => ["Waiting","Monitoring"].includes(r.State);
const rowReview = r => !rowWaiting(r) && !["Observed","Expired","Dust"].includes(r.State);
// Transfers of the last week that the owner may have to settle by hand. A part
// payment counts once its invoice can no longer be completed.
const rowOpen = (r, now) => r.Transfer && r.Observed > now - 7 * 86400 && rowReview(r) && r.State !== "Excess" && (r.State !== "Partial" || now >= r.Until);
// The network that Payment tracking opens with.
let trackNetwork = "";
const trackLink = (id, text, style = "btn") => `<a class="${style}" href="#tron-pool" data-track="${esc(id)}">${text}</a>`;
document.addEventListener("click", e => {
  const link = e.target.closest?.("[data-track]");
  if (link) trackNetwork = link.dataset.track;
}, true);
const assetName = a => a === "TRC20" ? "USDT" : a;

// Amounts are decimal text with up to six places. Never floating point.
const toMicro = v => {
  const [, whole, part = ""] = /^(\d+)(?:\.(\d{1,6}))?$/.exec(v) || [, "0"];
  return BigInt(whole) * 1000000n + BigInt(part.padEnd(6, "0"));
};
const fromMicro = n => {
  const part = String(n % 1000000n).padStart(6, "0").replace(/0+$/, "");
  return (n / 1000000n).toLocaleString("en-US") + (part && "." + part);
};
const stable = a => a === "USDT" || a === "USDC";
// Totals of some receivers as [asset, micro], dollars first.
function receivedBy(slots) {
  const sums = {};
  for (const s of slots) for (const t of s.Received || []) sums[t.Asset] = (sums[t.Asset] || 0n) + toMicro(t.Amount);
  return Object.entries(sums).sort(([a], [b]) => stable(b) - stable(a));
}
const amountCell = (totals, note = "") => {
  if (!totals.length) return "—";
  const [first, ...more] = totals.map(([asset, n]) => esc(fromMicro(n) + " " + asset));
  return `<strong>${first}</strong>${more.length ? `<small>+ ${more.join(", ")}</small>` : ""}${note ? `<small>${note}</small>` : ""}`;
};

// What the monitors said last, for one store. A page starts with it and is
// painted again when the new answer arrives.
const newWalletCache = scope => ({ scope, views: {}, drafts: {}, funds: null });
let walletCache = newWalletCache("");
function walletState() {
  const scope = data.name + "/" + account()?.id;
  if (walletCache.scope !== scope) walletCache = newWalletCache(scope);
  return walletCache;
}
function poolSummary(n) {
  const view = walletState().views[n], slots = (view?.Slots || []).filter(s => s.Verified || isArchived(s));
  const listed = slots.filter(s => !isArchived(s)), paused = listed.filter(s => s.State === "Paused");
  const rows = view?.Tracking || [];
  return {
    view, slots, listed, rows,
    unverified: (view?.Slots || []).filter(s => s.State === "Verify address" && !isArchived(s)).length,
    paused: paused.length, usable: listed.length - paused.length,
    ready: listed.filter(s => s.State === "Available").length,
    taken: listed.filter(s => ["Reserved","Monitoring"].includes(s.State)).length,
    review: rows.filter(r => rowOpen(r, view.Now)).length,
  };
}
// A word and its colour for the state of one network.
function walletStatus(id) {
  if (keyCoins[id]) {
    if (data.walletPending?.coin === id) return ["change unfinished", "amber"];
    return account().wallets.some(w => w.coin === id) ? ["active", "green"] : ["not set up", ""];
  }
  const p = poolSummary(id);
  if (p.view === undefined) return ["checking", ""];
  if (!p.view) return ["unavailable", "failed"];
  if (!p.listed.length) return p.unverified ? ["not verified", "amber"] : ["not set up", ""];
  if (!poolCoins(id).some(c => coinOn(id, c))) return ["no coin on", "amber"];
  if (!p.usable) return ["paused", "amber"];
  return p.view.Current ? ["active", "green"] : ["delayed", "amber"];
}

// Everything the owner should act on, for some networks.
function walletAlerts(ids) {
  const out = [], open = (id, text) => `<a class="btn" href="${walletLink(id)}">${text}</a>`;
  if (walletLocked()) out.push(["Protect your account first", "It also runs the installation. Set up an authenticator or a passkey before you add a wallet.", '<a class="btn" href="#account">Open Account</a>']);
  if (data.walletPending && ids.includes(data.walletPending.coin))
    out.push([walletTitle(data.walletPending.coin) + " wallet change unfinished", "New payments are on hold until you finish it.", ids.length > 1 ? open(data.walletPending.coin, "Finish") : ""]);
  for (const id of ids.filter(id => poolChains[id])) {
    const p = poolSummary(id), title = walletTitle(id), more = ids.length > 1;
    if (p.view === undefined) continue;
    if (!p.view) out.push([title + " does not answer", "Its addresses could not be checked. Buyers may not be able to choose it.", ""]);
    else if (p.unverified) out.push([`${p.unverified} ${title} ${p.unverified === 1 ? "address has" : "addresses have"} to be verified`, "They take no payments until you confirm that they are yours.", more ? open(id, "Verify") : ""]);
    else if (p.slots.length && !p.usable) out.push([title + " has no active address", "Buyers cannot choose it until you add or resume one.", more ? open(id, "Manage") : ""]);
    else if (p.usable && !p.view.Current) out.push([title + " is catching up", "New invoices wait until the latest blocks are checked.", ""]);
    else if (p.usable && !p.ready && p.taken) out.push([`Every ${title} address is in use`, "The next buyer has to wait. Add more addresses to serve more buyers at the same time.", more ? open(id, "Add addresses") : ""]);
    if (p.usable && !poolCoins(id).some(c => coinOn(id, c))) out.push([title + " has no coin switched on", "Buyers cannot choose it.", more ? open(id, "Choose coins") : ""]);
  }
  const due = ids.filter(id => poolChains[id] && poolSummary(id).review), review = due.reduce((n, id) => n + poolSummary(id).review, 0);
  if (review) out.push([review === 1 ? "1 payment matches no invoice" : review + " payments match no invoice", "From the last 7 days. Check whether you have to deliver or refund.", trackLink(due[0], "Review")]);
  return alerts("Needs attention", out);
}

const paymentRows = ids => ids.flatMap(id => {
  const p = poolSummary(id);
  return p.rows.filter(r => r.Transfer && r.State !== "Dust").map(r => ({ ...r, id, name: addressName(p.slots.find(s => s.Number === r.Slot) || { Number: r.Slot }) }));
}).sort((a, b) => b.Observed - a.Observed);
function paymentsPanel(ids) {
  const rows = paymentRows(ids).slice(0, 5), wide = ids.length > 1;
  return panel("Latest payments", trackLink(ids.length === 1 ? ids[0] : rows[0]?.id || ids[0], "View all", "link"),
    table(["Amount", "Address", "Status"], rows.map(r => [
      `<strong>${esc(r.Received)} ${esc(assetName(r.Asset))}</strong><small>${esc(date(r.Observed))}</small>`,
      `<span class="name">${esc(r.name)}</span>${wide ? `<small>${esc(walletTitle(r.id))}</small>` : ""}`,
      pill(r.State === "Observed" ? "matched" : tronPaymentLabel(r.State), r.State === "Observed" ? "green" : "amber"),
    ]), { empty: "No payments yet.", labels: true }));
}

const changeTitle = r => ({ archived: "Archived", restored: "Restored", deleted: "Deleted" })[r.Event] || (!r.Old ? "Added" : r.New ? "Changed" : "Removed");
const changedBy = r => r.By || (r.Found ? "Person not recorded" : "API");
function changesPanel() {
  const rows = (data.receiverHistory || []).slice(0, 5);
  return panel("Latest changes", '<a class="link" href="#wallets/history">View all</a>',
    table(["Change", "Address or key", "By"], rows.map(r => [
      `<strong>${changeTitle(r)}</strong><small>${esc(walletTitle(r.Coin))}</small>`,
      `<code title="${esc(r.New || r.Old)}">${esc(shortKey(r.New || r.Old))}</code>`,
      `${esc(changedBy(r))}<small>${esc(date(Date.parse(r.At) / 1000))}</small>`,
    ]), { empty: "No changes yet.", labels: true }));
}
// The full record. id shows one network only.
function receiverHistory(id) {
  if (!data.receiverHistory) return "";
  const rows = data.receiverHistory.filter(r => !id || r.Coin === id);
  const value = (v, name) => v ? `<div class="history-key">${name ? `<small>${name}</small>` : ""}<code>${esc(v)}</code> <button type="button" class="link" data-copy-text="${esc(v)}">Copy</button></div>` : "";
  return `<div class="receiver-history" data-history="${esc(id || "")}">${panel("Change history", "",
    `<p class="hint panel-note">Newest first, from the latest 100 changes of this store. If you do not recognize one, stop taking payments and check your account.</p>` +
    table(["Change", "Address or key", "Note", "By"], rows.map(r => [
      `<strong>${changeTitle(r)}</strong><small>${esc(walletTitle(r.Coin))}</small>`,
      r.Old && r.New ? value(r.Old, "Before") + value(r.New, "After") : value(r.New || r.Old),
      `<span class="address-note">${esc(r.Note || "—")}</span>`,
      `${esc(changedBy(r))}<small>${esc(stamp(r.At))}</small>${r.Typed ? "<small>Entered by hand</small>" : ""}${r.Found ? "<small>Already listed at this time</small>" : ""}`,
    ]), { empty: "No changes recorded yet.", labels: true }))}</div>`;
}
async function syncHistory(store) {
  const scope = data;
  try {
    const next = await api("overview", {}, store);
    if (scope !== data) return;
    data.receiverHistory = next.receiverHistory;
    data.receiving = next.receiving;
    const old = $(".receiver-history");
    if (old) old.outerHTML = receiverHistory(old.dataset.history);
  } catch { /* the next refresh shows it */ }
}

const balanceOf = coin => walletState().funds?.balances?.find(b => b.Coin === coin);
function walletRow(id) {
  const [word, tone] = walletStatus(id), key = keyCoins[id];
  const wallet = key && account().wallets.find(w => w.coin === id), p = key ? null : poolSummary(id);
  const on = key ? [id] : poolCoins(id).filter(c => coinOn(id, c)), balance = key && balanceOf(id);
  const count = p?.listed.length, set = key ? wallet || data.walletPending?.coin === id : p.slots.length || p.unverified || !p.view;
  return {
    attrs: `data-wallet="${esc(id)}"`,
    cells: [
      `<div class="row">${walletMark(id)}<a class="link name" href="${walletLink(id)}">${esc(walletTitle(id))}</a></div>`,
      on.length ? esc(on.join(", ")) : '<span class="attention">None</span>',
      key ? wallet ? `<code>${esc(shortKey(wallet.key || ""))}</code><small>Public key</small>` : "—"
        : count ? `${count} ${count === 1 ? "address" : "addresses"}<small>${p.usable} ready${p.paused ? " · " + p.paused + " paused" : ""}</small>` : "—",
      key ? balance?.Available ? `<strong>${esc(balance.Confirmed)} ${id}</strong><small>Balance</small>` : "—"
        : amountCell(receivedBy(p.slots), p.slots.some(s => s.Received?.length) ? "Received" : ""),
      pill(word, tone),
      set ? `<a class="btn" href="${walletLink(id)}" aria-label="Manage ${esc(walletTitle(id))}">Manage</a>`
        : key ? data.walletPending || account().paused ? "" : button("add", "Connect " + id, "btn", id)
        : `<a class="btn" href="${walletLink(id)}" aria-label="Set up ${esc(walletTitle(id))}">Set up</a>`,
    ],
  };
}
function walletHome() {
  const ids = walletIds(), pools = poolNetworks(), all = pools.map(poolSummary);
  const sum = key => all.reduce((n, p) => n + p[key], 0), known = all.some(p => p.view);
  const active = ids.filter(id => walletStatus(id)[0] === "active").length;
  const dollars = receivedBy(all.flatMap(p => p.slots)).filter(([a]) => stable(a)).reduce((n, [, v]) => n + v, 0n);
  const taken = sum("taken"), paused = sum("paused"), review = sum("review");
  return (pools.length ? stats([
      ["Active networks", `${active} of ${ids.length}`, "Set up and switched on"],
      ["Free addresses", known ? sum("ready") : "—", [taken && taken + " in use", paused && paused + " paused"].filter(Boolean).join(" · ") || "One buyer each at a time"],
      ["USDT and USDC received", known ? fromMicro(dollars) : "—", "On the addresses listed here"],
      ["To review", known ? review : "—", "Unmatched, last 7 days", review ? "attention" : ""],
    ]) : "") + walletAlerts(ids) +
    panel("Networks", "", table(["Network", "Buyers can choose", "Receiving on", "Funds", "Status", "Actions"], ids.map(walletRow), { labels: true })) +
    grid(...(pools.length ? [paymentsPanel(pools)] : []), ...(data.receiverHistory ? [changesPanel()] : []));
}
const walletPage = () => `<div id="wallet-home" class="stack">${walletHome()}</div>`;

const networkFacts = id => {
  const p = poolSummary(id), [word, tone] = walletStatus(id);
  return stats([
    ["Status", pill(word, tone), p.view?.Height ? "Checked up to " + date(p.view.Scanned) : "Waiting for the first block"],
    ["Free addresses", p.view ? `${p.ready} of ${p.listed.length}` : "—", [p.taken && p.taken + " in use", p.paused && p.paused + " paused"].filter(Boolean).join(" · ") || "One buyer each at a time"],
    ["Received", amountCell(receivedBy(p.slots)), "Since the addresses were added"],
    ["Places used", p.view ? `${p.slots.length + p.unverified} of ${addressLimit}` : "—", "The archive counts too"],
  ]) + walletAlerts([id]) + `<section class="card pad between coins"><div><h2>Coins for buyers</h2><p class="hint">${poolTips[poolChains[id].tip].coins}</p></div>
    <div class="switches">${poolCoins(id).map(coin => switchBox(coin, `data-coin-switch="${esc(id + "/" + coin)}"`, coinOn(id, coin))).join("")}</div></section>`;
};
const networkRest = id => paymentsPanel([id]) + receiverHistory(id);
function keyWallet(id) {
  const wallet = account().wallets.find(w => w.coin === id), pending = data.walletPending?.coin === id, b = balanceOf(id);
  const action = wallet || pending ? rotationAction(id) : data.walletPending ? "<small>Finish the other wallet change first.</small>" : account().paused ? "<small>Store paused</small>" : button("add", "Connect " + id + " wallet", "btn primary", id);
  return stats([
    ["Status", pill(...walletStatus(id)), network],
    ["Confirmed", b?.Available ? esc(b.Confirmed) + " " + id : "—", "Balance of this wallet"],
    ["Unconfirmed", b?.Available ? esc(b.Unconfirmed) + " " + id : "—", b?.Available && b.Unmatured && Number(b.Unmatured) ? esc(b.Unmatured) + " unmatured" : "Not final yet"],
  ]) + walletAlerts([id]) + card("Receiving wallet", `<p class="hint">Every invoice gets a new address from this public key. It cannot spend anything.</p>${keyLine("Public key", wallet?.key)}${actionRow(action)}`) +
    message(live ? "Connect a dedicated wallet you control" : "Only connect a test wallet you control", "An extended public key reveals the address history of its account. Never enter a recovery phrase or private key. Bitcart can report zero while a wallet is offline, so check balances in your own wallet.", "warn") +
    receiverHistory(id);
}
function networkPage(id) {
  if (id === "history") return receiverHistory();
  if (keyCoins[id]) return `<div id="key-wallet" class="stack">${keyWallet(id)}</div>`;
  return `<div id="network-facts" class="stack">${networkFacts(id)}</div><div class="pool-wallet" aria-live="polite"></div><div id="network-rest" class="stack">${networkRest(id)}</div>`;
}
// A new answer of one monitor, from wherever it was asked.
function gotPoolView(n, view) {
  walletState().views[n] = view;
  const page = detailPage();
  if (page?.kind === "Receiving wallet" && page.id === n) {
    repaint($("#network-facts"), networkFacts(n));
    repaint($("#network-rest"), networkRest(n));
  } else repaint($("#wallet-home"), walletHome());
}
async function loadFunds(paint) {
  if (!account().wallets.length) return;
  const state = walletState();
  const funds = await api("balances").catch(() => null);
  if (data && walletState() === state) { state.funds = funds; paint(); }
}
async function loadWallets() {
  const store = account()?.id;
  await Promise.all([
    loadFunds(() => repaint($("#wallet-home"), walletHome())),
    ...poolNetworks().map(async n => {
      const view = await api("pool-view", { Action:"view", Network:n }, store).catch(() => null);
      if (data && account()?.id === store && $("#wallet-home")) gotPoolView(n, view);
    }),
  ]);
}
async function loadNetwork(id) {
  if (id === "history") return;
  if (keyCoins[id]) return loadFunds(() => repaint($("#key-wallet"), keyWallet(id)));
  return loadTronPool($(".pool-wallet"), id);
}

document.addEventListener("change", async e => {
  const box = e.target.closest?.("[data-coin-switch]");
  if (!box) return;
  const [n, coin] = box.dataset.coinSwitch.split("/"), on = box.checked, scope = data, focused = document.activeElement === box;
  box.disabled = true;
  try {
    await api("coin", { network:n, asset:coin, on }, account().id);
    if (scope !== data) return;
    data.coinsOff = (data.coinsOff || []).filter(x => x !== n + "/" + coin).concat(on ? [] : [n + "/" + coin]);
    toast(on ? `Buyers can now choose ${coin} on ${poolChains[n].title}.` : `${coin} on ${poolChains[n].title} is off for new choices.`);
  } catch (err) {
    box.checked = !on;
    error(err);
  } finally {
    box.disabled = false;
    // The page may have been painted again while the answer was on its way.
    const page = data && detailPage();
    if (page?.page === "wallets" && page.id === n) {
      repaint($("#network-facts"), networkFacts(n));
      if (focused) document.querySelector(`[data-coin-switch="${CSS.escape(n + "/" + coin)}"]`)?.focus({ preventScroll: true });
    }
  }
});
