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
        current?.fingerprint || "Not linked",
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
        line("Current fingerprint", current.fingerprint) +
        message(
          "Watch-only · " + network,
          "Wait for all open invoices to close. Use a new extended public key you control. Never enter a private key or recovery phrase.",
          "warn",
        ) +
        field(
          "New extended public key",
          "public",
          "",
          "required type=password maxlength=111 autocomplete=off spellcheck=false",
        ),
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
        line("Current fingerprint", old) +
        line("New fingerprint", next) +
        message(
          "Check the receiving account",
          "New invoices will use the new wallet. Keep the old wallet for earlier payments. Check your first new address before sharing it.",
          "warn",
        ) +
        field(
          "Last 6 characters of the new fingerprint",
          "confirm",
          "",
          "required minlength=6 maxlength=6 autocomplete=off spellcheck=false",
        ) +
        proof(),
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
    if (!old || old.fingerprint !== result.old)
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

// The pool is only attached to isolated test consoles. The browser cannot
// supply payment evidence, change a receiving address or settle an invoice.
async function loadTronPool(dest) {
  if (!dest || !data.tronPool || !account()) return;
  const store = account().id;
  const current = () => dest.isConnected && account()?.id === store;
  let busy = false;
  const control = (command, label, target = "", style = "") =>
    `<button type="button" class="btn ${style}" data-pool="${command}" data-target="${esc(target)}">${esc(label)}</button>`;
  const empty = (rows, text) => rows.length ? rows.join("") : `<p class="muted">${text}</p>`;
  function paint(view) {
    if (view.Store !== store) throw new Error("Store changed");
    const slots = view.Slots || [], reviews = view.Reviews || [];
    const count = (state) => slots.filter(s => s.State === state).length;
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
              ${proof()}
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
      form.onsubmit = e => {
        e.preventDefault();
        e.stopPropagation();
        if (busy || !current()) return;
        const body = new FormData(form);
        const Order = form.dataset.order;
        form.reset();
        if (body.get("order") !== Order) {
          form.querySelector("[role=alert]").textContent = "Order number did not match. Check the transfer again.";
          return;
        }
        run({ Action:"link", Revision:view.Revision, Case:form.dataset.case, Order,
          Reason:"verified-late", Current:body.get("current"), OTP:body.get("otp") || "" }, form);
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
      const view = await api(input ? "pool-change" : "pool-view", input || {Action:"view"}, store);
      if (current()) paint(view);
    } catch (err) {
      if (!current()) return;
      if (form && err.code === "credentials") {
        form.querySelector("[role=alert]").textContent = err.message;
        return;
      }
      dest.innerHTML = message("Refresh required", "The pool could not be verified. Check its latest state before retrying.", "warn") + control("view","Refresh");
      dest.querySelector("button").onclick = () => run();
    } finally {
      if (form) form.querySelector("button").disabled = false;
      busy = false;
      dest.removeAttribute("aria-busy");
    }
  }
  await run();
}
