"use strict";

// Basket state belongs to one signed-in operator and one store. It is never
// persisted in the browser or shared with the next session.
let till = null;
function currentTill() {
  const id = account().id;
  if (till?.id !== id || till?.actor !== data.name)
    till = { id, actor: data.name, quick: false, items: new Map() };
  return till;
}
function basketPrice(cents) {
  return (
    (cents / 100n).toString() + "." + (cents % 100n).toString().padStart(2, "0")
  );
}
function available(x) {
  return x.Capacity == null
    ? 999
    : Math.min(999, Math.max(0, x.Capacity - x.Allocated));
}
function basketQuote() {
  const rows = [];
  let total = 0n,
    units = 0,
    saved = 0n,
    problem = "";
  for (const [id, choice] of currentTill().items) {
    const x = data.products?.find((p) => p.ID === id);
    const promo =
      choice.Discount &&
      data.discounts?.find((d) => d.Code === choice.Discount);
    if (
      !x ||
      x.Archived ||
      x.Revision !== choice.Revision ||
      (choice.Discount &&
        (!promo ||
          promo.Revision !== choice.DiscountRevision ||
          promotionState(promo) !== "active"))
    ) {
      problem =
        "Catalog changed. Remove the affected items and add them again.";
      rows.push({ ...choice, Name: x?.Name || "Unavailable", changed: true });
      continue;
    }
    const [whole, fraction = ""] = x.Amount.split(".");
    const gross =
      BigInt(whole + fraction.padEnd(2, "0")) * BigInt(choice.Quantity);
    const percent = promo?.Percent || 0;
    const value = (gross * BigInt(100 - percent) + 50n) / 100n;
    if (choice.Quantity > available(x))
      problem = "Reduce the quantity to match available stock.";
    if (value < 1n)
      problem = "Each item must total at least 0.01 after discounts.";
    saved += gross - value;
    total += value;
    units += choice.Quantity;
    rows.push({
      ...choice,
      Name: x.Name,
      File: x.File,
      Unit: x.Amount,
      Total: basketPrice(value),
      Percent: percent,
      max: available(x),
    });
  }
  if (rows.filter((x) => x.File).length > 1)
    problem = "Sell items with separate downloads on separate invoices.";
  if (total > 99999999999n) problem = "Split this sale into smaller invoices.";
  return {
    rows,
    units,
    problem,
    amount: basketPrice(total),
    saved: basketPrice(saved),
  };
}
function basketPanel() {
  const state = currentTill();
  if (state.sent) {
    const ref = state.sent.Order;
    const issued = data.invoices?.find((x) => x.Order === ref);

    return (
      "<h2>Check previous sale</h2>" +
      line("Order", ref) +
      basketReceipt(state.sent.Sale.Items, account().currency) +
      message(
        "Check before selling again",
        "Use the original reference to avoid a duplicate invoice.",
      ) +
      actionRow(
        issued
          ? button("basket-issued", "View invoice", "btn primary", issued.ID)
          : button("basket-retry", "Retry original sale", "btn primary"),
        button("basket-clear", "Clear basket"),
      )
    );
  }
  const { rows, units, problem, amount, saved } = basketQuote();
  const currency = esc(account().currency);
  const body = rows
    .map((x) => {
      const id = esc(x.Product);
      const remove = button("basket-remove", "Remove", "btn", x.Product);
      const header = `<div class="between"><strong>${esc(x.Name)}</strong>${remove}</div>`;
      if (x.changed)
        return `<div class="basket-item">${header}<small>Changed or unavailable</small></div>`;
      const discounts = (data.discounts || []).filter(
        (d) =>
          promotionState(d) === "active" &&
          (!d.Product || d.Product === x.Product),
      );
      return `<div class="basket-item">${header}
    <small>${esc(x.Unit)} ${currency} each${x.File ? " · Download" : ""}</small>
    <div class="between"><div class="stepper">
    <button type="button" data-do="basket-less" data-id="${id}" aria-label="Decrease ${esc(x.Name)}" ${x.Quantity === 1 ? "disabled" : ""}>−</button>
    <input type="number" aria-label="Quantity for ${esc(x.Name)}" data-quantity="${id}" required min="1" max="${x.max}" value="${x.Quantity}">
    <button type="button" data-do="basket-more" data-id="${id}" aria-label="Increase ${esc(x.Name)}" ${x.Quantity >= x.max ? "disabled" : ""}>+</button></div>
    <strong class="item-total">${esc(x.Total)} ${currency}</strong></div>
    ${discounts.length ? `<select aria-label="Discount for ${esc(x.Name)}" data-discount="${id}"><option value="">No discount</option>${discounts.map((d) => `<option value="${esc(d.Code)}" ${x.Discount === d.Code ? "selected" : ""}>${esc(d.Code)} · ${d.Percent}% off</option>`).join("")}</select>` : ""}</div>`;
    })
    .join("");
  return (
    `<div class="between"><h2>Basket</h2>${rows.length ? button("basket-clear", "Clear") : ""}</div>` +
    (rows.length ? body : empty("Select a product to add it to the basket.")) +
    (problem
      ? message("Review basket", problem, "warn")
      : `<div aria-live="polite" class="basket-summary">${saved !== "0.00" ? line("Savings", saved + " " + account().currency) : ""}<div class="between"><span>${units} ${units === 1 ? "unit" : "units"}</span><strong>${amount} ${currency}</strong></div></div>`) +
    `<button class="btn primary basket-pay" data-do="basket-review" ${!rows.length || problem ? "disabled" : ""}>Review sale</button>`
  );
}
function syncCounts() {
  const { items } = currentTill();
  for (const badge of document.querySelectorAll(".tile-count")) {
    const tile = badge.closest("button");
    badge.textContent = items.get(tile.dataset.id)?.Quantity || "+";
  }
  const jump = $("#basket-jump");
  if (jump) jump.textContent = jumpLabel();
}
function jumpLabel() {
  const q = basketQuote();
  return q.units && !q.problem
    ? "View basket · " + q.amount + " " + account().currency
    : "View basket";
}
function updateTill(focusId = "") {
  const panel = $("#basket");
  if (!panel) return;
  const last = document.activeElement;
  const action = last?.dataset.do;
  panel.innerHTML = basketPanel();
  syncCounts();
  if (focusId) {
    const next = Array.from(panel.querySelectorAll("button,input,select")).find(
      (el) =>
        (el.dataset.id === focusId && el.dataset.do === action) ||
        (el.dataset.quantity === focusId && last?.dataset.quantity) ||
        (el.dataset.discount === focusId && last?.dataset.discount),
    );
    if (next && !next.disabled) next.focus({ preventScroll: true });
  }
}
// Update totals as the operator types without replacing the focused input
// or the button about to receive a click.
document.addEventListener("input", (e) => {
  const input = e.target;
  const panel = input.closest("#basket");
  if (!panel || !input.dataset.quantity || !data) return;
  const entry = currentTill().items.get(input.dataset.quantity);
  if (!entry) return;
  const pay = panel.querySelector(".basket-pay");
  if (!input.validity.valid) {
    pay.disabled = true;
    input.setAttribute("aria-invalid", "true");
    return;
  }
  input.removeAttribute("aria-invalid");
  entry.Quantity = Number(input.value);
  syncCounts();
  const updated = document.createElement("div");
  updated.innerHTML = basketPanel();
  const index = Array.from(panel.querySelectorAll("[data-quantity]")).indexOf(
    input,
  );
  const row = input.closest(".basket-item");
  const next = updated
    .querySelectorAll("[data-quantity]")
    [index]?.closest(".basket-item");
  if (!next) return;
  row.querySelector(".item-total").textContent =
    next.querySelector(".item-total").textContent;
  for (const el of row.querySelectorAll(".stepper button"))
    el.disabled = next.querySelector(
      '[data-do="' + el.dataset.do + '"]',
    ).disabled;
  pay.previousElementSibling.replaceWith(
    updated.querySelector(".basket-pay").previousElementSibling,
  );
  pay.disabled =
    !!panel.querySelector("input:invalid") ||
    updated.querySelector(".basket-pay").disabled;
});
document.addEventListener("change", (e) => {
  const input = e.target;
  if (!input.closest("#basket") || !data || !input.dataset.discount) return;
  const entry = currentTill().items.get(input.dataset.discount);
  if (!entry) return;
  entry.Discount = input.value;
  entry.DiscountRevision =
    data.discounts.find((d) => d.Code === input.value)?.Revision || "";
  updateTill(input.dataset.discount);
});

function basketReceipt(rows, currency) {
  return rows
    .map(
      (x) =>
        `<div class="basket-item"><div class="between"><strong>${esc(x.Name)}</strong><strong>${esc(x.Total + " " + currency)}</strong></div><small>${esc(x.Quantity + " × " + x.Unit + " " + currency)}${x.Discount ? " · " + esc(x.Discount) + " (−" + x.Percent + "%)" : ""}</small></div>`,
    )
    .join("");
}
function basketReview(held) {
  const state = currentTill();
  const quote = basketQuote();
  if (!held && (quote.problem || !quote.rows.length)) return;
  const rows = held
    ? held.Sale.Items || [
        {
          ...held.Sale,
          Unit: held.Sale.Original,
          Total: held.Amount,
          Discount: held.Sale.Code,
        },
      ]
    : quote.rows;
  const amount = held?.Amount || quote.amount;
  const order = held?.Order || "POS-" + crypto.randomUUID();
  const items = rows.map(
    ({ Product, Quantity, Revision, Discount, DiscountRevision }) => ({
      Product,
      Quantity,
      Revision,
      Discount,
      DiscountRevision,
    }),
  );
  modal(
    held ? "Recover sale" : "Review sale",
    submit(
      "basket-payment",
      line("Store", account().name) +
        basketReceipt(rows, account().currency) +
        line("Total due", amount + " " + account().currency) +
        (held
          ? line("Order", order) +
            (held.Local && held.Contact
              ? field(
                  "Original buyer email",
                  "email",
                  "",
                  "required type=email autocomplete=off maxlength=254",
                )
              : "")
          : customerField() + line("Order", order)),
      held ? "Retry original invoice" : "Create invoice",
    ),
  );
  $("#basket-payment").sale = { state, amount, items, order, held, rows };
}
async function basketPayment(form, body, currentForm) {
  const { state, items, amount, order, held } = form.sale;
  if (currentTill() !== state || state.busy) throw Error("Reopen the sale.");
  state.busy = true;
  try {
    if (!held)
      state.sent = {
        Local: true,
        Order: order,
        Amount: amount,
        Contact: !!body.email,
        Sale: { Items: form.sale.rows },
      };
    const result = await api(
      "create",
      held && !held.Local
        ? { resume: true, order }
        : {
            items,
            amount,
            order,
            email: body.email || "",
          },
    );
    if (state.lookup === order) state.lookup = null;
    if (state.sent?.Order === order) {
      state.items.clear();
      state.sent = null;
    }
    if (currentForm()) openRegister(result.id);
  } catch (e) {
    if (
      !held &&
      [
        "basket_changed",
        "quantity",
        "duplicate",
        "stock",
        "discount",
        "invalid",
        "delivery",
        "basket",
        "mail",
      ].includes(e.code)
    )
      state.sent = null;
    if (currentForm()) error(e);
  } finally {
    state.busy = false;
    if (till === state && data && !root.inert) {
      if (currentForm())
        dialog.addEventListener(
          "close",
          () => {
            if (till === state && data) refresh().catch(error);
          },
          { once: true },
        );
      else await refresh();
    }
  }
}
function basketAction(action, id) {
  if (!action.startsWith("basket-")) return false;
  const state = currentTill();
  if (state.busy) return true;
  const items = state.items;
  const x = data.products?.find((p) => p.ID === id);
  const item = items.get(id);
  if (action === "basket-lookup") {
    state.lookup = null;
    render();
    if (id) openRegister(id);
    return true;
  }
  if (action === "basket-issued") {
    items.clear();
    state.sent = null;
    updateTill();
    openRegister(id);
    return true;
  }
  if (action === "basket-retry" && state.sent) {
    basketReview(
      data.heldBaskets?.find((b) => b.Order === state.sent.Order) || state.sent,
    );
    return true;
  }
  if (action === "basket-clear") {
    items.clear();
    state.sent = null;
    updateTill();
    return true;
  }
  if (state.sent && !["basket-recover", "basket-mode"].includes(action)) {
    toast("Check the previous sale first.");
    return true;
  }
  if (action === "basket-jump") {
    const panel = $("#basket");
    if (panel) {
      panel.focus({ preventScroll: true });
      panel.scrollIntoView({ block: "start" });
    }
    return true;
  }
  if (action === "basket-mode") {
    state.quick = !state.quick;
    render();
    return true;
  }
  if (action === "basket-review") {
    basketReview();
    return true;
  }
  if (action === "basket-recover") {
    const held = data.heldBaskets?.find((b) => b.Order === id);
    if (held) basketReview(held);
    return true;
  }

  if (action === "basket-remove") items.delete(id);
  if (action === "basket-less" && item?.Quantity > 1) item.Quantity--;
  if ((action === "basket-more" || action === "basket-add") && x) {
    if ((item?.Quantity || 0) >= available(x))
      toast("Available quantity reached.");
    else if (item) item.Quantity++;
    else if (items.size >= 20)
      toast("Use up to 20 different products per sale.");
    else
      items.set(id, {
        Product: id,
        Revision: x.Revision,
        Quantity: 1,
        Discount: "",
        DiscountRevision: "",
      });
  }
  updateTill(action === "basket-add" ? "" : id);
  return true;
}

async function quickPayment(body, currentForm) {
  const state = currentTill();
  if (state.busy) throw Error("A sale is already being checked.");
  state.busy = true;
  state.lookup = body.order;
  try {
    const invoice = await api("create", body);
    state.lookup = null;
    if (currentForm()) openRegister(invoice.id);
  } catch (e) {
    if (currentForm()) {
      if (
        !e.code ||
        ["payment_server", "no_coin_ready", "internal"].includes(e.code)
      ) {
        dialog.close();
        toast("Check the original sale before opening another invoice.");
      } else {
        state.lookup = null;
        error(e);
        return;
      }
    }
  } finally {
    state.busy = false;
    if (
      till === state &&
      data &&
      !root.inert &&
      (!currentForm() || state.lookup)
    ) {
      render();
      await refresh();
    }
  }
}
function registerPage(st, rows) {
  const state = currentTill();
  if (st.paused || planBlocked(st) || !st.wallets.length)
    return message(
      "Register unavailable",
      "An active store with a receiving wallet is required.",
    );
  if (state.lookup) {
    const order = state.lookup;
    const invoice = rows.find((row) => row.Order === order);
    const pending = data.heldBaskets?.find((b) => b.Order === order);
    return card(
      "Check previous sale",
      line("Order", order) +
        message(
          "Check the invoice first",
          "Do not create a second invoice while the first result is unknown.",
        ) +
        actionRow(
          invoice
            ? button("basket-lookup", "View invoice", "btn primary", invoice.ID)
            : pending
              ? button("basket-recover", "Recover", "btn primary", order)
              : button("sync", "Refresh"),
          button("basket-lookup", "Back to register"),
        ),
    );
  }
  const items = (data.products || []).filter((x) => !x.Archived);
  const tiles = items
    .map((x) => {
      const left =
        x.Capacity == null ? null : Math.max(0, x.Capacity - x.Allocated);
      return `<button type="button" class="item-tile" data-do="${state.quick ? "sell" : "basket-add"}" data-id="${esc(x.ID)}" ${left === 0 ? "disabled" : ""}><div class="between"><small>${esc(x.Category || "Product")}</small>${state.quick ? "" : `<b class="tile-count" aria-hidden="true">${state.items.get(x.ID)?.Quantity || "+"}</b>`}</div><strong>${esc(x.Name)}</strong><span>${esc(x.Amount + " " + st.currency)}</span><small>${left == null ? "Available" : left ? left + " left" : "Sold out"}</small></button>`;
    })
    .join("");
  return (
    (data.heldBaskets?.length
      ? card(
          "Interrupted sales",
          "<p>Retry the original invoice to reconcile reserved stock.</p>" +
            data.heldBaskets
              .map(
                (h) =>
                  `<div class="between line"><span>${esc(h.Order)} · ${esc(h.Amount + " " + st.currency)}</span>${button("basket-recover", "Recover", "btn", h.Order)}</div>`,
              )
              .join(""),
        )
      : "") +
    '<div class="register-layout' +
    (state.quick || !items.length ? " single" : "") +
    '">' +
    card(
      state.quick ? "Quick sale" : "New sale",
      '<div class="till-tools">' +
        (items.length
          ? button(
              "basket-mode",
              state.quick ? "Switch to basket" : "Quick sale",
            )
          : "") +
        button("new", icon("plus") + " Custom amount") +
        "</div>" +
        (items.length
          ? (state.quick
              ? ""
              : `<button type="button" id="basket-jump" class="btn" data-do="basket-jump">${esc(jumpLabel())}</button>`) +
            '<label>Find a product<input type="search" id="find-item" placeholder="Name or category"></label><div class="register-grid">' +
            tiles +
            '</div><p id="empty-register" hidden>No matching products.</p>'
          : "<p>No active products. Use a custom amount to start a sale.</p>"),
    ) +
    (!state.quick && items.length
      ? '<section id="basket" tabindex="-1" class="card pad">' +
        basketPanel() +
        "</section>"
      : "") +
    "</div>" +
    card(
      "Resume checkout",
      list(
        ["Order", "Total", "Status", ""],
        (rows || [])
          .filter((x) => x.Status === "pending" || x.Status === "confirming")
          .slice(0, 10)
          .map((x) => [
            esc(x.Order),
            esc(x.Amount + " " + x.Currency),
            pill(x.Status),
            button("show-code", "View", "btn", x.ID),
          ]),
        "No recent open invoices.",
      ),
    )
  );
}
document.addEventListener("input", (e) => {
  if (e.target.id !== "find-item") return;
  const q = e.target.value.trim().toLowerCase();
  let found = false;
  for (const tile of document.querySelectorAll(".item-tile")) {
    tile.hidden = !tile.textContent.toLowerCase().includes(q);
    if (!tile.hidden) found = true;
  }
  document.querySelector("#empty-register").hidden = found;
});

function openRegister(id) {
  const store = account().id;
  modal(
    "Point of sale",
    '<div id="payment-screen" class="payment-screen"><strong>' +
      esc(account().name) +
      '</strong><div class="screen-status" role="status">Checking invoice…</div><div class="screen-code"></div><div class="actions">' +
      button("check-sale", "Refresh") +
      button("dismiss", "Done", "btn primary") +
      "</div></div>",
  );
  const panel = $("#payment-screen"),
    status = panel.querySelector(".screen-status"),
    code = panel.querySelector(".screen-code"),
    check = panel.querySelector("[data-do=check-sale]");
  let timer,
    busy = false;
  const active = () =>
    panel.isConnected &&
    dialog.open &&
    data &&
    account()?.id === store &&
    !root.inert;
  async function update() {
    clearTimeout(timer);
    if (!active() || busy) return;
    if (document.hidden) {
      timer = setTimeout(update, 8000);
      return;
    }
    busy = true;
    check.disabled = true;
    try {
      const v = await api("register", { id });
      if (!active()) return;
      const notes = {
        pending: "Scan to open checkout",
        confirming: "Waiting for confirmations. Do not pay again.",
        paid: "Payment complete",
        expired: "Invoice expired",
        failed: "Payment failed",
        refunded: "Refunded",
        review: "Check payment details with the merchant.",
      };
      const heading = `<h2>${esc(v.Amount + " " + v.Currency)}</h2>${pill(v.Status)}<p>${esc(notes[v.Status])}</p>`;
      if (status.innerHTML !== heading) status.innerHTML = heading;
      if (v.Status === "pending" && v.QR) {
        if (!code.childElementCount)
          code.innerHTML =
            `<img class="sale-code" alt="Scan to open checkout" src="data:image/png;base64,${esc(v.QR)}"><small>${esc(network)} · ${esc(new URL(v.URL).host)}</small>` +
            button("copy-sale", "Copy checkout link", "btn");
        const copy = code.querySelector("button");
        copy.onclick = async (event) => {
          event.stopPropagation();
          try {
            await navigator.clipboard.writeText(v.URL);
            copy.textContent = "Copied";
          } catch {
            copy.textContent = "Copy unavailable";
          }
        };
      } else code.replaceChildren();
      if (["pending", "confirming"].includes(v.Status))
        timer = setTimeout(update, 8000);
    } catch {
      if (!active()) return;
      code.replaceChildren();
      status.textContent =
        "Status unavailable. Refresh before accepting payment.";
    } finally {
      busy = false;
      check.disabled = false;
    }
  }
  check.onclick = (event) => {
    event.stopPropagation();
    update();
  };
  dialog.addEventListener(
    "close",
    () => {
      clearTimeout(timer);
      if (location.hash === "#register" && data && account()?.id === store)
        refresh().catch(error);
    },
    { once: true },
  );
  update();
}
