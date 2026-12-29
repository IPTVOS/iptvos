function rotationAction(coin) {
  if (!data.rotationEnabled || staff() || account().paused)
    return "<small>Watch-only</small>";
  if (!data.security.password)
    return "<small>Set a password in Account before changing wallets.</small>";
  if (data.walletPending && data.walletPending.coin !== coin) return "";
  return button(
    "rotate-wallet",
    data.walletPending ? "Finish wallet change" : "Change wallet",
    "btn",
    coin,
  );
}

function startRotation(coin) {
  const current = account().wallets.find((w) => w.coin === coin);
  if (!data.rotationEnabled || staff()) return;
  if (data.walletPending) {
    if (data.walletPending.coin === coin)
      confirmRotation(
        coin,
        current?.key || "",
        data.walletPending.next,
      );
    return;
  }
  if (!current) return;
  modal(
    "Change " + coin + " wallet",
    submit(
      "wallet-preview",
      hidden("coin", coin) +
        hidden("store", account().id) +
        keyLine("Current public key", current.key) +
        message(
          "Watch-only · " + network,
          "Wait for all open invoices to close. Use a new extended public key you control. Never enter a private key or recovery phrase.",
          "warn",
        ) +
        keyInput("New extended public key"),
      "Review change",
    ),
  );
}

function confirmRotation(coin, old, next, request = null) {
  modal(
    request ? "Confirm receiving wallet" : "Finish wallet change",
    submit(
      request ? "replace-wallet" : "recover-wallet",
      hidden("store", account().id) +
        hidden("coin", coin) +
        (request
          ? hidden("public", request.public) +
            hidden("revision", request.revision)
          : "") +
        line("Store", account().name) +
        line("Network", coin + " · " + network) +
        keyLine("Current public key", old) +
        keyLine("New public key", next) +
        message(
          "Check the receiving account",
          "Compare the new key with the one your wallet shows. New invoices will use the new wallet. Keep the old wallet for earlier payments. Check your first new address before sharing it.",
          "warn",
        ) +
        field(
          "Last 6 characters of the new public key, from your wallet",
          "confirm",
          "",
          "required minlength=6 maxlength=6 autocomplete=off autocapitalize=off autocorrect=off spellcheck=false",
        ) +
        proof(request ? "replace-wallet" : "recover-wallet"),
      request ? "Change receiving wallet" : "Verify and finish",
    ),
  );
}

async function rotationSubmit(action, body, currentForm) {
  let result;
  try {
    result = await api(action, body);
  } catch (e) {
    if (currentForm() && e.code === "wallet_pending") {
      dialog.close();
      await refresh();
      toast("Check Wallets to finish the pending change.");
      return;
    }
    throw e;
  }
  if (!currentForm()) return;
  if (action === "wallet-preview") {
    const old = account().wallets.find((w) => w.coin === body.coin);
    if (!old || old.key !== result.old)
      throw Error("Refresh Wallets to see the latest receiving account.");
    confirmRotation(body.coin, result.old, result.next, {
      public: body.public,
      revision: result.revision,
    });
    return;
  }
  dialog.close();
  await refresh();
  toast("Wallet updated. Verify the first new checkout address.");
}

function receiverHistory() {
  const rows = data.receiverHistory;
  if (!rows) return "";
  const title = r => r.Event ? r.Event === "archived" ? "Archived" : "Restored" : !r.Old ? "Added" : r.New ? "Changed" : "Removed";
  return `<section class="card pad receiver-history"><h2>Change history</h2><p class="hint">Changes of public keys and receiving addresses, newest first, up to 100. If you do not recognize one, stop taking payments and check your account.</p>${rows.length ? rows.map(r =>
    `<article><div class="between"><strong>${esc(poolChains[r.Coin]?.title || (r.Coin === "BTC" ? "Bitcoin" : r.Coin === "LTC" ? "Litecoin" : r.Coin))} · ${title(r)}</strong><small>${esc(stamp(r.At))} · ${esc(r.By || (r.Found ? "Person not recorded" : "API"))}${r.Typed ? " · Entered by hand" : ""}${r.Found ? " · Already listed at this time" : ""}</small></div>${r.Old ? keyLine(r.New ? "Before" : "Removed", r.Old) : ""}${r.New ? keyLine(r.Old ? "After" : poolChains[r.Coin] ? "Address" : "Public key", r.New) : ""}${r.Note ? line("Note", r.Note) : ""}</article>`).join("") : "<p>No changes recorded yet.</p>"}</section>`;
}

async function syncHistory(store) {
  const scope = data;
  try {
    const next = await api("overview", {}, store);
    if (scope !== data) return;
    data.receiverHistory = next.receiverHistory;
    data.receiving = next.receiving;
    const old = $(".receiver-history");
    if (old) old.outerHTML = receiverHistory();
  } catch { /* the next refresh shows it */ }
}

function watchBalances(slots, when) {
  const verified=slots.filter(s=>s.Verified);
  if (!verified.length) return {summary:"",address:()=>""};
  const amount=(b,key)=>b && typeof b[key]==="string" && /^[0-9]{1,78}$/.test(b[key]) ? BigInt(b[key]) : null;
  const format=n=>{
    if(n===null) return "—";
    const decimals=String(n%1000000n).padStart(6,"0").replace(/0+$/,"");
    return (n/1000000n).toLocaleString("en-US")+(decimals ? "."+decimals : "");
  };
  const stale=b=>!b || b.Stale || !b.At || (Date.now()/1000-b.At)>300;
  const card=(key,symbol,description)=>{
    const balances=verified.map(s=>s.Balance);
    const amounts=balances.map(b=>amount(b,key));
    const known=amounts.filter(n=>n!==null);
    const total=known.length ? known.reduce((a,b)=>a+b,0n) : null;
    const partial=known.length<verified.length;
    const isOld=balances.some(b=>b && stale(b));
    const oldest=Math.min(...balances.filter(Boolean).map(b=>b.At));
    const time=total===null ? "Balance unavailable" :
      (partial ? `Partial · ${known.length}/${verified.length} · ` : "")+
      (isOld ? "Last known · " : "Updated ") + when(oldest);
    return `<article class="card chain-card ${key.toLowerCase()}">
      <div class="asset-mark">${icon(symbol,24)}</div>
      <div><small>${description}</small><strong>${format(total)} <span>${key}</span></strong>
      <small class="${isOld||partial?"attention":""}">${esc(time)}</small></div></article>`;
  };
  return {
    summary:`<div class="chain-grid">${card("TRX","tron","Shasta · Native balance")}${card("USDT","tether","Shasta · Test USDT")}</div>
      <small class="asset-caption">${verified.length} verified ${verified.length===1?"address":"addresses"} · Test tokens only. Balances do not confirm orders.</small>`,
    address:s=>s.Verified ? `<small class="receiver-funds">${format(amount(s.Balance,"TRX"))} TRX · ${format(amount(s.Balance,"USDT"))} USDT · ${s.Balance?.At ? (stale(s.Balance)?"Last known ":"")+esc(when(s.Balance.At)) : "Unavailable"}</small>` : "",
  };
}

// The invoice and transfer feeds use different codes for the same amount gap.
function tronPaymentLabel(value) {
  if (value === "Partial" || value === "Underpaid") return "Underpayment";
  if (value === "Excess" || value === "Overpaid") return "Overpayment";
  return value;
}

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
// TRON, Ethereum and BNB Smart Chain use a few fixed addresses instead of an
// extended public key. The owner still finds every wallet on one page.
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
const isArchived = s => !!s.Info?.Archived;
const addressStates = {
  Available: ["available", "green"], Reserved: ["in use", "blue"], Monitoring: ["in use", "blue"],
  Paused: ["paused", "amber"], Review: ["review", "amber"], "Catching up": ["catching up", ""],
};
const addressName = s => s.Info?.Label || "Address " + s.Number;
const poolCoins = n => poolChains[n].chain ? poolChains[n].assets : ["USDT", ...poolChains[n].assets];
const coinOn = (n, coin) => !(data.coinsOff || []).includes(n + "/" + coin);
document.addEventListener("change", async e => {
  const box = e.target.closest?.("[data-coin-switch]");
  if (!box) return;
  const [n, coin] = box.dataset.coinSwitch.split("/"), on = box.checked, scope = data;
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
  }
});
const poolNetworks = () => data.tronPool && !staff() ? (data.poolNetworks || ["Shasta"]).filter(n => poolChains[n]) : [];
function poolCards() {
  return poolNetworks().map(n => {
    const { title, chain, assets } = poolChains[n];
    const native = assets.at(-1);
    return `<section class="card pad" data-pool-card="${esc(n)}"><div class="between"><div class="row">${coinMark(native, chain ? native==="ETH" ? "Ξ" : "B" : icon("tron",18))}<h2>${esc(title)}</h2></div><span class="pool-state">${pill("checking")}</span></div>
      ${switchGroup("Coins for buyers", poolCoins(n).map(coin => switchBox(coin, `data-coin-switch="${esc(n+"/"+coin)}"`, coinOn(n,coin))))}
      <p class="hint">${poolTips[poolChains[n].tip].coins}</p>
      <div class="between line"><span class="muted">Receiving addresses</span><strong class="pool-ready">—</strong></div>
      <div class="actions">${button("wallet-pool","Checking…","btn",n)}</div></section>`;
  }).join("");
}
function paintPoolCard(n, view) {
  const card = [...document.querySelectorAll("[data-pool-card]")].find(c => c.dataset.poolCard === n);
  if (!card) return;
  const all = (view?.Slots || []).filter(s => s.Verified), listed = all.filter(s => !isArchived(s));
  const paused = listed.filter(s => s.State === "Paused").length, ready = listed.length - paused;
  card.querySelector(".pool-state").innerHTML = pill(!view ? "unavailable" : !listed.length ? "not linked" : !ready ? "paused" : view.Current ? "active" : "delayed");
  card.querySelector(".pool-ready").textContent = !view ? "—" : !listed.length ? "None" : ready + " ready" + (paused ? " · " + paused + " paused" : "");
  card.querySelector("button").textContent = all.length || !view ? "Manage addresses" : "Add addresses";
}
async function loadPoolCards() {
  const store = account()?.id;
  await Promise.all(poolNetworks().map(async n => {
    const view = await api("pool-view", {Action:"view",Network:n}, store).catch(() => null);
    if (account()?.id === store) paintPoolCard(n, view);
  }));
}
function openPoolWallet(n) {
  const dest = $("#wallet-pool");
  if (!dest) return;
  dest.innerHTML = '<div class="pool-wallet" aria-live="polite"></div>';
  return loadTronPool(dest.firstChild, n).then(() => dest.scrollIntoView({block:"nearest"}));
}
async function loadTronPool(dest, only) {
  if (!dest || !data.tronPool || !account()) return;
  const store = account().id;
  const current = () => dest.isConnected && account()?.id === store;
  let busy = false;
  const networks = only ? [only] : (data.poolNetworks || ["Shasta"]).filter(n => poolChains[n]);
  let network = networks[0] || "Shasta";
  const evm = () => poolChains[network].chain;
  const real = () => poolChains[network].live;
  const walletName = () => evm() ? "your browser wallet" : "TronLink";
  const picker = () => networks.length < 2 ? "" : `<nav class="row pool-networks" aria-label="Network">${networks.map(n =>
    `<button type="button" class="btn ${n===network?"primary":""}" data-network="${esc(n)}" ${n===network?'aria-current="true"':""}>${esc(poolChains[n].title)}</button>`).join("")}</nav>`;
  const bindPicker = () => {
    for (const btn of dest.querySelectorAll("[data-network]")) btn.onclick = () => {
      if (busy || btn.dataset.network === network) return;
      network = btn.dataset.network;
      filter = "All"; search = ""; shelf = "active"; adding = false; draft = "";
      run();
    };
  };
  // A message signature only. No transaction is ever requested.
  async function evmAccount() {
    const [address] = await window.ethereum.request({method:"eth_requestAccounts"});
    if (String(await window.ethereum.request({method:"eth_chainId"})).toLowerCase() !== evm()) {
      toast(`Switch your wallet to ${poolChains[network].title}.`);
      return "";
    }
    return /^0x[0-9a-fA-F]{40}$/.test(address) ? address : "";
  }
  const control = (command, label, target = "", style = "") =>
    `<button type="button" class="btn ${style}" data-pool="${command}" data-target="${esc(target)}">${esc(label)}</button>`;
  const empty = (rows, text) => rows.length ? rows.join("") : `<p class="muted">${text}</p>`;
  // An account that also runs the installation proves every new address.
  function enrollWith(input) {
    if (!data.platform && !real() && !input.Addresses) return run(input);
    if (walletLocked()) return toast("Set up an authenticator or a passkey in Account first.");
    modal(input.Addresses?.length > 1 ? "Add receiving addresses" : "Add receiving address", `<form>${line("Network", poolChains[network].title)}${(input.Addresses || [input.Candidate]).map(a => `<p class="watch-address typed-address">${esc(a)}</p>`).join("")}${input.Addresses ? message("Compare every address", "Payments go straight to these addresses and cannot be recalled. 11Pay cannot check who owns them. A smart contract wallet may exist on one network only.", "warn") + `<label class="row"><input class="check" type="checkbox" required> These addresses are in my own wallet. None is a deposit address of an exchange.</label>` : ""}${proof("pool-change")}<p class="error" role="alert"></p><button class="btn primary">${input.Addresses?.length > 1 ? "Add " + input.Addresses.length + " addresses" : "Add address"}</button></form>`);
    const form = dialog.querySelector("form");
    form.onsubmit = async e => {
      e.preventDefault();
      e.stopPropagation();
      const v = new FormData(form);
      let Passkey = form.passkey;
      delete form.passkey;
      if (!Passkey && form.querySelector("[data-passkey-only]")) {
        try { Passkey = await askPasskey("pool-change"); }
        catch (e) { return error(e); }
        if (!form.isConnected) return;
      }
      dialog.close();
      run(Passkey ? {...input, Passkey} : {...input, Current:v.get("current"), OTP:v.get("otp") || ""});
    };
  }
  // Names, archives or restores an address. The dialog stays open on an error.
  function addressDialog(kind, slot, last) {
    const [title, label, done] = {
      name: ["Name this address", "Save name", "Name saved."],
      archive: ["Archive address", "Archive address", "Address archived."],
      restore: ["Restore address", "Restore address", "Address restored. It is paused."],
    }[kind];
    const about = kind === "archive"
      ? message("New invoices no longer use it", "11Pay keeps watching the address, so a late payment still appears under Payment tracking. You can restore it at any time. It still counts toward the 64 addresses of this network.") +
        (last ? message("This is the last active address", `Buyers cannot choose ${poolChains[network].title} until you add or resume an address.`, "warn") : "")
      : kind === "restore" ? message("It comes back paused", "Check that you still control this address. Then select Resume to receive payments again.") : "";
    modal(title, `<form>${line("Network", esc(poolChains[network].title))}${keyLine(esc(addressName(slot)), slot.Address)}${about}${
      kind === "name" ? field("Name", "Label", slot.Info?.Label, 'maxlength="40" autocomplete="off" placeholder="For example: Ledger, account 1"') :
      kind === "archive" ? field("Note (optional)", "Note", "", 'maxlength="200" autocomplete="off" placeholder="For example: replaced by a new wallet"') : ""
    }<p class="error" role="alert"></p><button class="btn primary">${label}</button></form>`);
    const form = dialog.querySelector("form"), send = form.querySelector(".btn.primary");
    form.onsubmit = async e => {
      e.preventDefault();
      e.stopPropagation();
      if (busy) return;
      let stale = false;
      busy = send.disabled = true;
      try {
        const view = await api("address", { Action:kind, Network:network, Address:slot.Address, ...Object.fromEntries(new FormData(form)) }, store);
        if (form.isConnected) dialog.close();
        if (current()) {
          paint(view);
          (dest.querySelector("[data-tab][aria-pressed=true]") || dest.querySelector("button"))?.focus({ preventScroll:true });
        }
        toast(done);
        if (kind !== "name") syncHistory(store);
      } catch (err) {
        if (form.isConnected) form.querySelector("[role=alert]").textContent = err.message;
        else error(err);
        stale = ["address_open", "pool_changed"].includes(err.code); // it may be paused now
      } finally {
        busy = send.disabled = false;
        if (stale) run();
      }
    };
  }
  let shelf = "active", adding = false, draft = "";
  let filter = "All", search = "", auto = false, timer;
  function watch(view, slots, count, action) {
    const rows = view.Tracking || [];
    const when = seconds => new Date(seconds * 1000).toLocaleString(undefined, {
      month:"short", day:"numeric", hour:"2-digit", minute:"2-digit"
    });
    const waiting = r => ["Waiting","Monitoring"].includes(r.State);
    const review = r => !waiting(r) && !["Observed","Expired","Dust"].includes(r.State);
    const open = count("Available"), pending = count("Pending signature");
    const rightTron = () => (real() ? /^https:\/\/api\.trongrid\.io\/?$/i : /^https:\/\/api\.shasta\.trongrid\.io\/?$/i)
      .test(window.tronWeb?.fullNode?.host || "");
    const switchNetwork = real() ? "Switch TronLink to the TRON main network (api.trongrid.io)." :
      "Switch TronLink to the Shasta test network (api.shasta.trongrid.io).";
    const range = (label, name, value, min) => field(label, name, value,
      `required type="number" min="${min}" max="1440" step="1"`);
    const funds = watchBalances(view.BalancesEnabled && view.Mode==="Shasta" ? slots : [],when);
    const live = view.Mode === network;
    const header = picker() + `<div class="between pool-bar">
      <div><strong class="${view.Current ? "ready" : "attention"}">${esc(view.Mode)} · ${view.Current ? "Up to date" : "Scanner delayed"}</strong>
      <small>${view.Height ? `Block ${esc(view.Height)} · ${esc(when(view.Scanned))}` : "Waiting for first block"}</small></div>
      <div class="row"><label><input type="checkbox" id="watch-auto" ${auto ? "checked" : ""}> Auto 30s</label>${control("view","Refresh")}</div>
      </div>
      ${funds.summary}
      <div class="card pool-counts">
        <div><small>Available</small><strong>${open} / ${slots.filter(s => !isArchived(s)).length-pending}</strong></div>
        <div><small>Waiting</small><strong>${rows.filter(waiting).length}</strong></div>
        <div><small>Review</small><strong class="attention">${rows.filter(review).length}</strong></div>
      </div>`;
    const canBill=view.InvoiceEnabled && live && !real();
    const bills=canBill ? (view.Bills||[]) : [];
    const invoiceForm=canBill && view.Current && open ? `<details ${action==="invoice"?"open":""}>
      <summary>Create test invoice</summary>
      <form data-watch="invoice" method="post">
        ${field("Invoice reference","Order","","required maxlength=32 pattern='[A-Za-z0-9][A-Za-z0-9_\\-]{0,31}'")}
        <div class="watch-fields">
          <label>Asset<select name="Asset">${view.Token==="TG3XXyExBkPp9nzdajDZsozEu4BkaSJozs" ? '<option value="TRC20">USDT · TRC20</option>' : ""}${poolChains[network].assets.map(a=>`<option>${a}</option>`).join("")}</select></label>
          ${field("Exact amount","Expected","","required inputmode=decimal maxlength=16 placeholder='2.01'")}
        </div>
        <label>Payment + monitoring<select name="Window">
          <option value="quickInvoice">Quick test · 5 min + 1 min</option>
          <option value="invoice">Store default · ${view.Minutes} min + ${view.Grace} min</option>
        </select></label>
        <small>Choose a new amount for each test. One payment per invoice. Exact payments close as soon as the network confirms them.</small>
        <button class="btn primary" type="submit">Create checkout</button>
      </form></details>`:"";
    const invoiceList=bills.length ? `<section class="card pad test-bills">
      <h2>Test invoices</h2><small>${esc(network)} · Latest 100 · Simulated delivery only</small>
      ${bills.map(b=>{
        const url=b.Link && /^[a-f0-9]{48}$/.test(b.Link) ? new URL("shasta.html#"+b.Link,location.href).href : "";
        const status=({Waiting:"Pending",Received:"Processing",Review:"Needs review",Monitoring:"Expired"})[b.State] || b.State;
        const exception=b.Exception || tronPaymentLabel(b.Reason);
        const summary=b.Excess ? b.Excess+" "+b.Asset+" extra" :
          b.State==="Pending" && b.Due ? b.Due+" "+b.Asset+" remaining" :
          b.Delivered ? "Test delivery recorded" : b.State==="Monitoring" ? "Monitoring until "+when(b.Until) :
          b.State==="Review" || exception==="Late payment" ? "Check payment tracking" :
          b.State==="Expired" ? "Payment window closed" : "Waiting for payment";
        return `<article>
          <div class="between"><strong>${esc(b.Order)}</strong><strong class="${exception||b.State==="Review"?"attention":b.Delivered?"ready":""}">${esc(status)}${exception?" · "+esc(exception):""}</strong></div>
          <div>${esc(b.Expected)} ${esc(b.Asset)} · ${esc(summary)}</div>
          <small>${b.Received?"Received "+esc(b.Received)+" "+esc(b.Asset)+" · ":""}${b.Delivered?"Paid at "+esc(when(b.Delivered)):"Due "+esc(when(b.Expires))}</small>
          ${url?`<div class="row"><a class="btn" target="_blank" rel="noreferrer" href="${esc(url)}">Open checkout</a><button class="btn" data-copy-bill>Copy link</button></div>`:""}
        </article>`;
      }).join("")}</section>`:"";
    const place = real() ? "Wallets" : "Receiving addresses";
    const options = `<section class="card pad watch-settings">
      ${invoiceForm}
      <details><summary>Payment window · ${view.Minutes} min + ${view.Grace} min</summary>
        <form data-watch="windows" method="post">
          <small>New orders only. Paid test invoices release their receiver immediately.</small>
          <div class="watch-fields">${range("Pay within (min)", "Minutes", view.Minutes,5)}${range("Monitor after (min)", "Grace",view.Grace,1)}</div>
          <button class="btn" type="submit">Save windows</button>
        </form>
      </details>
      ${!view.Current || !open ? `<p class="attention">${!view.Current ? "Tracking paused until the scanner catches up." : pending ? "Sign the message under " + place + " to finish connecting." : !slots.length && view.Enrollment ? "Add an address under " + place + "." : count("Verify address") ? "Verify an address under " + place + " to start tracking." : "All receivers are busy or paused."}</p>` :
        real() ? "" : `<details><summary>Track an order</summary>
          <form data-watch="track" method="post">
          ${field("Order reference","Order","","required maxlength=32 pattern='[A-Za-z0-9][A-Za-z0-9_\\-]{0,31}'")}
          <div class="watch-fields">
          <label>Asset<select name="Asset">${poolChains[network].assets.map(a=>`<option>${a}</option>`).join("")}${view.Token ? "<option>TRC20</option>" : ""}</select></label>
          ${field("Expected amount","Expected","","required inputmode=decimal maxlength=16 placeholder='50.00'")}
          </div>
          ${view.Token ? `<small>Test token · ${esc(view.Token)} · 6 decimals</small>` : ""}
          <small>Use a decimal point and up to six decimals. Only use test funds.</small>
          <button class="btn primary" type="submit">Reserve address</button>
          </form>
        </details>`}
      <small>${view.Mode === "Demo" ? "Local simulation" : esc(poolChains[network].title)} · ${real() ? "Real payments." : "No real charges or product delivery."} Auto refresh pauses while details are open.</small>
      </section>`;
    const verification = s => {
      if (!live) return "";
      const address = `<small class="watch-address">${esc(s.Address)}</small>`;
      if (s.Verified) return address + funds.address(s) + (s.Typed ? '<small>Entered by you, not signed</small>' : '<small class="ready">Address verified</small>');
      return address + `<small>Sign a message with this address in ${walletName()}. No payment or transaction is requested.</small>
        ${s.Message ? `<pre class="watch-proof">${esc(s.Message)}</pre>${control("prove",evm() ? "Sign with wallet" : "Sign with TronLink",s.Number)}` : ""}
        ${control("challenge",s.Message ? "New message" : "Verify address",s.Number)}`;
    };
    const signed = slots.filter(s => s.Verified || isArchived(s)), unsigned = slots.filter(s => !signed.includes(s));
    const listed = signed.filter(s => !isArchived(s)), stored = signed.filter(isArchived);
    const usable = listed.filter(s => s.State !== "Paused");
    if (["add","prove"].includes(action)) { adding = false; draft = ""; }
    if (!stored.length) shelf = "active";
    const showForm = adding || !signed.length || action === "enroll";
    const enroll = view.Enrollment ? `<div class="watch-receiver address-add" ${showForm ? "" : "hidden"}>
      <form data-typed method="post">
        <label>Receiving addresses, one per line<textarea name="addresses" rows="4" required spellcheck="false" autocomplete="off" placeholder="${evm() ? "0x…" : "T…"}">${esc(draft)}</textarea></label>
        <small>Recommended: 5 addresses. Copy them from your wallet, for example Ledger. Each must be a separate account that you use for nothing else${evm() ? ", on this network only" : ""}. To send tokens on later, an address needs some ${poolTips[poolChains[network].tip].fee} for the network fee.</small>
        <button class="btn primary" type="submit">Review addresses</button>
      </form>
      <h3>Or connect a wallet</h3>
      <small>Select a fresh ${real() ? "" : "test "}account in ${walletName()}. Verify the address before using it. ${real() ? "Use it for this network and this store only. 11Pay never asks for its recovery words." : "Never send mainnet funds."}</small>
      ${control("enroll",evm() ? "Connect wallet" : "Connect TronLink")}</div>` : "";
    const proofs = unsigned.map(s => `<div class="watch-receiver"><div class="between"><h3>${esc(addressName(s))}</h3>${pill(s.State, "amber")}</div>${verification(s)}</div>`).join("");
    // The address in full, so it can be compared with the wallet.
    const cell = s => `<div class="address-cell"><strong>${esc(addressName(s))}</strong>${verification(s)}
      <div class="row wrap"><button type="button" class="link" data-copy-text="${esc(s.Address)}">Copy</button><a class="link" target="_blank" rel="noreferrer noopener" href="${esc(explorers[network] + s.Address)}">View on explorer</a></div></div>`;
    const lastPaid = s => {
      const row = rows.filter(r => r.Slot === s.Number && r.Transfer && r.State !== "Dust").sort((x, y) => y.Observed - x.Observed)[0];
      return row ? `${esc(row.Received)} ${esc(row.Asset === "TRC20" ? "USDT" : row.Asset)}<small>${esc(when(row.Observed))}</small>` : "None recently";
    };
    const act = (kind, label, s) => `<button type="button" class="link" data-address-act="${kind}" data-target="${s.Number}" aria-label="${esc(label + " " + addressName(s))}">${label}</button>`;
    const book = !signed.length ? "" : tabs("Addresses", [["active", "Active", listed.length], ["archived", "Archive", stored.length]], shelf) + (shelf === "archived"
      ? list(["Address", "Note", "Archived", "Actions"], stored.map(s => [cell(s), `<span class="address-note">${esc(s.Info.Note || "—")}</span>`,
          `${esc(when(Date.parse(s.Info.Archived) / 1000))}<small>${esc(s.Info.By)}</small>`,
          `<div class="row">${s.Verified && s.State !== "Paused" ? control("pause", "Pause", s.Number, "small") : ""}${act("restore", "Restore", s)}</div>`]), "", true)
      : list(["Address", "Status", "Last payment", "Actions"], listed.map(s => [cell(s), pill(...(addressStates[s.State] || [s.State, "amber"])), lastPaid(s),
          `<div class="row">${s.State === "Paused" ? control("resume", "Resume", s.Number, "small") : control("pause", "Pause", s.Number, "small")}${act("name", "Name", s)}${act("archive", "Archive", s)}</div>`]),
          "The list is empty.", true));
    const blocked = signed.length && !usable.length ? message("No active address", `Buyers cannot choose ${poolChains[network].title} until you add or resume an address.`, "warn") : "";
    const addButton = view.Enrollment && signed.length ? `<button type="button" class="btn primary" data-add-toggle aria-expanded="${!!showForm}">${icon("plus", 16)} Add addresses</button>` : "";
    const addressCard = title => `<section class="card pad watch-inventory"><div class="between"><h2>${title}</h2><div class="actions">${control("view","Refresh")}${addButton}</div></div>
        <p class="hint">Each open invoice keeps one address for up to ${view.Minutes+view.Grace} minutes. More addresses let more buyers pay at the same time.</p>${enroll}${proofs}${blocked}${book}</section>`;
    if (only) {
      paintPoolCard(only, view);
      dest.innerHTML = addressCard(esc(poolChains[only].title) + " addresses");
    } else dest.innerHTML = header + `<div class="pool-columns watch-layout">
      <div>${invoiceList}<section class="card pad"><h2>Payment tracking</h2><small>Latest 200 entries · Each transfer is shown separately.</small>
        <div class="watch-fields"><input type="search" aria-label="Search payments" placeholder="Order or transfer" value="${esc(search)}">
          <select aria-label="Payment status">${["All","Review","Waiting","Observed","Expired","Dust","Flagged"].map(s => `<option ${filter===s?"selected":""}>${s}</option>`).join("")}</select></div>
        <div class="watch-list"></div>
      </section></div>
      <div class="watch-controls">${options}</div>
      </div>${real() ? `<section class="card pad"><div class="between"><div><h2>Receiving addresses</h2><p class="hint">Add, pause or archive them under Wallets.</p></div><a class="btn" href="#wallets">Open Wallets</a></div></section>` : addressCard("Receiving addresses")}`;
    const box = dest.querySelector("form[data-typed] textarea");
    if (box) box.oninput = () => { draft = box.value; };
    const toggle = dest.querySelector("[data-add-toggle]");
    if (toggle) toggle.onclick = () => {
      const form = dest.querySelector(".address-add");
      adding = form.hidden;
      form.hidden = !adding;
      toggle.setAttribute("aria-expanded", adding);
      if (adding) form.querySelector("textarea").focus();
    };
    for (const tab of dest.querySelectorAll("[data-tab]")) tab.onclick = () => {
      if (busy) return;
      shelf = tab.dataset.tab;
      paint(view);
      dest.querySelector(`[data-tab="${shelf}"]`)?.focus();
    };
    for (const btn of dest.querySelectorAll("[data-address-act]")) btn.onclick = () => {
      const slot = slots.find(s => s.Number === Number(btn.dataset.target));
      if (!busy && slot) addressDialog(btn.dataset.addressAct, slot, usable.length === 1 && usable[0] === slot);
    };
    bindPicker();
    // Update age labels without re-rendering forms or making network calls.
    const grid = dest.querySelector(".chain-grid");
    if (grid) {
      const ageLabels = () => {
        if (!current() || !grid.isConnected) return;
        const updated = watchBalances(slots,when);
        const box = document.createElement("div");
        box.innerHTML = updated.summary;
        grid.innerHTML = box.querySelector(".chain-grid").innerHTML;
        const verified = shelf === "archived" ? stored : listed;
        dest.querySelectorAll(".receiver-funds").forEach((label,i)=>{
          label.outerHTML = updated.address(verified[i]);
        });
        if (verified.some(s=>s.Balance && Date.now()/1000-s.Balance.At<=300))
          setTimeout(ageLabels,15000);
      };
      setTimeout(ageLabels,15000);
    }
    for (const button of dest.querySelectorAll("[data-copy-bill]")){
      button.onclick=async()=>{
        try { await navigator.clipboard.writeText(button.previousElementSibling.href);toast("Test checkout link copied."); }
        catch {toast("Use Open checkout to copy the URL.");}
      };
    }
    const entries = only ? document.createElement("div") : dest.querySelector(".watch-list");
    function draw() {
      const filtered = rows.filter(r => (filter==="All" || filter===r.State ||
        (filter==="Review" && review(r)) || (filter==="Waiting" && waiting(r)) ||
        (filter==="Flagged" && r.Flagged)) &&
        [r.Order,r.Transfer,r.Address,r.Asset].join(" ").toLowerCase().includes(search.toLowerCase()));
      entries.innerHTML = empty(filtered.map(r => {
        const status = r.State === "Observed" ? "ready" : review(r) ? "attention" : "";
        return `<details class="watch-entry">
          <summary><span><strong>${esc(r.Order || "Unassigned")}</strong>
            <small>${esc(r.Received || "0")}${r.Expected ? " / "+esc(r.Expected) : ""} ${esc(r.Asset)}</small></span>
            <span class="${status}">${r.Flagged ? "⚑ " : ""}${esc(tronPaymentLabel(r.State))}</span></summary>
          ${r.Expires ? `<small>Due ${esc(when(r.Expires))} · Monitor until ${esc(when(r.Until))}</small>` : ""}
          ${r.Observed ? `<small>Seen ${esc(when(r.Observed))} · ${esc(r.Transfer)}</small>` : ""}
          <small>Receiver ${r.Slot} · ${esc(r.Address)}</small>
          ${r.Transfer ? control(r.Flagged ? "unflag" : "flag",r.Flagged ? "Remove flag" : "Flag for follow-up",r.Transfer) : ""}
        </details>`;
      }),"No matching payments.");
      for (const btn of entries.querySelectorAll("button")) {
        btn.onclick = () => run({Action:btn.dataset.pool, Case:btn.dataset.target, Revision:view.Revision});
      }
    }
    draw();
    if (!only) {
      dest.querySelector("input[type=search]").oninput = e => {search=e.target.value;draw();};
      dest.querySelector("select[aria-label]").onchange = e => {filter=e.target.value;draw();};
    }
    for (const form of dest.querySelectorAll("form[data-watch]")) {
      form.onsubmit = e => {
        e.preventDefault();
        e.stopPropagation();
        const values = Object.fromEntries(new FormData(form));
        if (form.dataset.watch==="windows") {
          values.Minutes=Number(values.Minutes);
          values.Grace=Number(values.Grace);
        } else {
          values.Expected=values.Expected.trim();
          filter="All";search="";
        }
        const command=values.Window || form.dataset.watch;
        delete values.Window;
        run({Action:command,Revision:view.Revision,...values}, form);
      };
    }
    const typed = dest.querySelector("form[data-typed]");
    if (typed) typed.onsubmit = e => {
      e.preventDefault();
      e.stopPropagation();
      const Addresses = typed.elements.addresses.value.split(/[\s,;]+/).filter(Boolean);
      const wrong = Addresses.find(a => !(evm() ? /^0x[0-9a-fA-F]{40}$/ : /^T[1-9A-HJ-NP-Za-km-z]{33}$/).test(a));
      if (wrong) return toast(`${wrong.slice(0,12)}… is not a ${poolChains[network].title} address.`);
      if (!Addresses.length || Addresses.length > 10) return toast("Enter one to ten addresses.");
      enrollWith({ Action:"add", Revision:view.Revision, Addresses, Owned:true });
    };
    for (const btn of dest.querySelectorAll("[data-pool]")) {
      if (entries.contains(btn)) continue;
      const Action = btn.dataset.pool, Slot = Number(btn.dataset.target);
      const receiver = slots.find(s=>s.Number===Slot);
      function expired() {
        if (Date.now() < receiver.Deadline*1000) return false;
        btn.disabled = true;
        btn.textContent = "Message expired";
        return true;
      }
      if (Action === "prove" && !expired())
        setTimeout(expired, receiver.Deadline*1000 - Date.now() + 1);
      btn.onclick = async () => {
        if (Action === "view") return run();
        const input = {Action, Slot, Revision:view.Revision};
        if (Action === "enroll" && evm()) {
          if (!window.ethereum?.request) return toast("Open this page in a browser with an Ethereum wallet.");
          btn.disabled = true;
          try {
            const Candidate = await evmAccount();
            if (!Candidate) return;
            if (slots.some(s=>s.Address.toLowerCase()===Candidate.toLowerCase() && s.State!=="Pending signature"))
              return toast("This address is already listed. Select another account.");
            if (current() && btn.isConnected) await enrollWith({...input,Candidate});
          } catch {
            if (current()) toast("Could not connect to your wallet. Unlock it and try again.");
          } finally {
            btn.disabled = false;
          }
          return;
        }
        if (Action === "enroll") {
          if (!window.tronLink?.request) return toast("Open this page in a browser with TronLink.");
          btn.disabled = true;
          try {
            const approval = await window.tronLink.request({method:"tron_requestAccounts"});
            if (approval?.code !== 200) return toast("Connection was declined.");
            if (!rightTron()) return toast(switchNetwork);
            const Candidate = window.tronWeb?.defaultAddress?.base58;
            if (typeof Candidate !== "string" || !/^T[1-9A-HJ-NP-Za-km-z]{33}$/.test(Candidate))
              return toast("Select an account in TronLink first.");
            if (slots.some(s=>s.Address===Candidate && s.State!=="Pending signature"))
              return toast("This address is already listed. Select another account.");
            if (current() && btn.isConnected) await enrollWith({...input,Candidate});
          } catch {
            if (current()) toast("Could not connect to TronLink. Unlock your wallet and try again.");
          } finally {
            btn.disabled = false;
          }
          return;
        }
        if (Action !== "prove") return run(input);
        if (!receiver?.Message || busy || !current() || expired()) return;
        if (evm()) {
          if (!window.ethereum?.request) return toast("Open this page in a browser with an Ethereum wallet.");
          btn.disabled = true;
          try {
            const selected = await evmAccount();
            if (!selected || !current() || !btn.isConnected || expired()) return;
            if (selected.toLowerCase() !== receiver.Address.toLowerCase())
              return toast("Select the receiving address in your wallet first.");
            const hex = "0x"+Array.from(new TextEncoder().encode(receiver.Message),b=>b.toString(16).padStart(2,"0")).join("");
            const sig = await window.ethereum.request({method:"personal_sign",params:[hex,selected]});
            if (typeof sig !== "string" || !/^0x[a-fA-F0-9]{130}$/.test(sig)) throw Error();
            if (current() && btn.isConnected && !expired()) await run({...input, Signature:sig});
          } catch {
            if (current()) toast("Message signing was cancelled or unavailable.");
          } finally {
            if (!expired()) btn.disabled = false;
          }
          return;
        }
        if (!window.tronLink?.request) return toast("Open this page in a browser with TronLink.");
        btn.disabled = true;
        try {
          const approval = await window.tronLink.request({method:"tron_requestAccounts"});
          if (approval?.code !== 200) return toast("Connection was declined.");
          if (!rightTron()) return toast(switchNetwork);
          const wallet = window.tronWeb;
          if (!current() || !btn.isConnected || expired()) return;
          if (wallet?.defaultAddress?.base58 !== receiver.Address)
            return toast("Select the receiving address in TronLink first.");
          const sig = await wallet.trx.signMessageV2(receiver.Message);
          if (!rightTron()) return toast(switchNetwork);
          if (typeof sig !== "string" || !/^(0x)?[a-fA-F0-9]{130}$/.test(sig)) throw Error();
          if (current() && btn.isConnected && !expired()) await run({...input, Signature:sig});
        } catch {
          if (current()) toast("Message signing was cancelled or unavailable.");
        } finally {
          if (!expired()) btn.disabled = false;
        }
      };
    }
    function schedule() {
      clearTimeout(timer);
      if (auto) timer=setTimeout(() => {
        if (!current()) return;
        if (document.hidden || busy || dest.querySelector("details[open],.address-add:not([hidden]),[data-pool=prove]:enabled,input:focus:not(#watch-auto),select:focus")) schedule();
        else run();
      },30000);
    }
    if (only) return;
    dest.querySelector("#watch-auto").onchange=e=>{auto=e.target.checked;schedule();};
    schedule();
  }
  function paint(view, action) {
    if (view.Store !== store) throw new Error("Store changed");
    const slots = view.Slots || [], reviews = view.Reviews || [];
    const count = (state) => slots.filter(s => s.State === state).length;
    if (view.Mode) return watch(view, slots, count, action);
    const rows = slots.map(s => {
      const id = esc(s.Number);
      const action = s.State === "Available" ? control("pause", "Pause", id)
        : s.State === "Paused" ? control("resume", "Resume", id) : "";
      const amount = s.Order ? `${esc(s.Amount)} ${esc(s.Asset)} due` : "No active order";
      const state = s.State === "Available" ? "ready" : s.State === "Review" ? "attention" : "";
      return `<div class="pool-slot">
        <div><strong>Receiver ${id}</strong><small>${esc(s.Uses)} ${s.Uses === 1 ? "assignment" : "assignments"}</small></div>
        <div><strong class="${state}">${esc(s.State)}</strong><small>${amount}</small></div>
        <div>${action}</div></div>`;
    });
    const history = (view.Links || []).map(l =>
      `<div class="pool-match"><div><strong>${esc(l.Order)}</strong><small>Linked by ${esc(l.Actor)}</small><small>Transfer ${esc(l.Case)}</small></div>
        <div><strong>${esc(l.Amount)} ${esc(l.Asset)}</strong><small>Delivery on hold</small></div></div>`);
    const cases = reviews.map(r => {
      const status = r.FollowUp ? "Follow-up saved" : "Needs review";
      const candidates = r.Candidates || [];
      const late = candidates.some(o => o.Exact && o.State === "Expired");
      const verified = candidates.filter(o => o.Verified && o.Exact && o.State === "Expired");
      const order = verified.length === 1 ? verified[0].Order : "";
      const link = !r.FollowUp ? "" : !view.Current || !order
        ? '<p class="pool-locked">Linking requires a current scan and independent order verification.</p>'
        : `<details class="pool-confirm">
            <summary>Link to ${esc(order)}</summary>
            <form data-case="${esc(r.ID)}" data-order="${esc(order)}" method="post">
              <strong>Verified late payment · ${esc(r.Amount)} ${esc(r.Asset)}</strong>
              <small>Test evidence matches ${esc(order)}. This records the match only. Delivery stays on hold.</small>
              ${field("Type " + order + " to confirm", "order", "", 'required maxlength="128" autocomplete="off"')}
              ${proof("pool-change")}
              ${data.security.otp ? "<small>A recovery code is single-use even if the pool changes before the link is saved.</small>" : ""}
              <small role="alert"></small>
              <button type="submit" class="btn primary">Confirm simulated link</button>
            </form>
          </details>`;
      const matches = candidates.map(o =>
        `<div class="pool-match"><div><strong>${esc(o.Order)}</strong><small>${esc(o.State)}</small></div>
          <div><strong>${esc(o.Amount)} ${esc(r.Asset)}</strong>
          <small class="${o.Exact ? "ready" : ""}">${o.Exact ? "Exact amount" : "Different amount"}</small>
          ${o.Reference ? "<small>Reference matches</small>" : ""}</div></div>`);
      return `<article class="pool-case">
        <div class="between"><strong>Receiver ${esc(r.Slot)}</strong><small class="attention">${status}</small></div>
        <small>Transfer ${esc(r.ID)}</small>
        <h2>${esc(r.Amount)} ${esc(r.Asset)} received</h2>
        <p>${late ? "Possible late payment" : esc(r.Reason)} · Delivery on hold</p>
        ${empty(matches,"No matching orders. Check the original transfer.")}
        <div class="pool-foot"><small>Verify the buyer’s order independently. A flag never releases credit.</small>
        ${r.FollowUp ? control("unflag","Remove flag",r.ID) : control("flag","Flag for follow-up",r.ID,"primary")}</div>
        ${link}
      </article>`;
    });
    dest.innerHTML = `<div class="between pool-bar"><small>Simulation · ${esc(view.Minutes)} min to pay + ${esc(view.Grace)} min monitoring</small>${control("view","Refresh")}</div>
      ${view.Current ? "" : message("Scanner delayed","New reservations are on hold.","warn")}
      <section class="card pool-counts">
        <div><small>Available</small><strong>${count("Available")} / ${slots.length}</strong></div>
        <div><small>Reserved</small><strong>${count("Reserved")}</strong></div>
        <div><small>In review</small><strong class="attention">${reviews.length}</strong></div>
      </section>
      <div class="pool-columns">
        <section class="card pad"><h2>Transfer review</h2>${empty(cases,"No transfers need review.")}
          ${history.length ? `<h2 class="pool-history">Linked payments</h2>${history.join("")}` : ""}</section>
        <section class="card pad"><h2>Receiving addresses</h2>${empty(rows,"No addresses configured.")}</section>
      </div>`;
    for (const form of dest.querySelectorAll(".pool-confirm form")) {
      form.closest("details").ontoggle = e => {
        if (!e.target.open) {
          form.reset();
          form.querySelector("[role=alert]").textContent = "";
        }
      };
      form.onsubmit = async e => {
        e.preventDefault();
        e.stopPropagation();
        if (busy || !current()) return;
        const body = new FormData(form);
        const Order = form.dataset.order;
        let Passkey = form.passkey;
        delete form.passkey;
        if (!Passkey && form.querySelector("[data-passkey-only]") && body.get("order") === Order) {
          try { Passkey = await askPasskey("pool-change"); }
          catch (e) { form.querySelector("[role=alert]").textContent = e.message; return; }
          if (busy || !current() || !form.isConnected) return;
        }
        form.reset();
        if (body.get("order") !== Order) {
          form.querySelector("[role=alert]").textContent = "Order number did not match. Check the transfer again.";
          return;
        }
        run({ Action:"link", Revision:view.Revision, Case:form.dataset.case, Order,
          Reason:"verified-late", ...(Passkey ? {Passkey} : {Current:body.get("current"), OTP:body.get("otp") || ""}) }, form);
      };
    }
    for (const btn of dest.querySelectorAll("[data-pool]")) {
      btn.onclick = () => {
        const {pool: Action, target} = btn.dataset;
        if (Action === "view") return run();
        const input = { Action, Revision: view.Revision };
        if (Action === "pause" || Action === "resume") input.Slot = Number(target);
        else input.Case = target;
        return run(input);
      };
    }
  }
  async function run(input, form) {
    if (busy || !current()) return;
    busy = true;
    dest.setAttribute("aria-busy", "true");
    if (form) form.querySelector("button").disabled = true;
    try {
      const view = await api(input ? "pool-change" : "pool-view", {...(input || {Action:"view"}),Network:network}, store);
      if (current()) {
        paint(view, input?.Action);
        if (input?.Action === "prove" && view.Slots?.some(s=>s.Number===input.Slot && s.Verified))
          toast("Receiving address verified.");
        if (input?.Action === "add") toast(input.Addresses.length > 1 ? input.Addresses.length + " addresses added." : "Address added.");
      }
    } catch (err) {
      if (!current()) return;
      if (["receiver_proof","receiver_used","receiver_address","address_archived","password","proof","factor_setup","busy"].includes(err.code)) {
        toast(err.message);
        return;
      }
      if (form && form.dataset.watch && ["duplicate_order","no_receiver"].includes(err.code)) {
        toast(err.code==="no_receiver" && form.dataset.watch==="invoice" ? "No eligible receiver. Try a new amount or wait for monitoring to end." : err.message);
        return;
      }
      if (form && form.dataset.watch && err.code === "pool_command") {
        toast("Check the order reference, amount (up to six decimal places) and time limits.");
        return;
      }
      clearTimeout(timer);
      if (err.code === "receiver_partial") {
        toast(err.message);
        setTimeout(run);
        return;
      }
      if (input?.Action === "add") return toast(err.message); // keeps the typed text
      if (form && err.code === "credentials") {
        form.querySelector("[role=alert]").textContent = err.message;
        return;
      }
      dest.innerHTML = picker() + message("Refresh required", "The pool could not be verified. Check its latest state before retrying.", "warn") + control("view","Refresh");
      bindPicker();
      dest.querySelector("[data-pool]").onclick = () => run();
    } finally {
      if (form) form.querySelector("button").disabled = false;
      if (["add","prove"].includes(input?.Action)) syncHistory(store);
      busy = false;
      dest.removeAttribute("aria-busy");
    }
  }
  await run();
}
