"use strict";

function registerPage(st, rows) {
  if (st.paused || planBlocked(st) || !st.wallets.length)
    return message(
      "Register unavailable",
      "An active store with a receiving wallet is required.",
    );
  const items = (data.products || []).filter((x) => !x.Archived);
  const tiles = items
    .map((x) => {
      const left =
        x.Capacity == null ? null : Math.max(0, x.Capacity - x.Allocated);
      return `<button type="button" class="item-tile" data-do="sell" data-id="${esc(x.ID)}" ${left === 0 ? "disabled" : ""}><small>${esc(x.Category || "Product")}</small><strong>${esc(x.Name)}</strong><span>${esc(x.Amount + " " + st.currency)}</span><small>${left == null ? "Available" : left ? left + " left" : "Sold out"}</small></button>`;
    })
    .join("");
  return (
    card(
      "New sale",
      button("new", icon("plus") + " Custom amount", "btn primary") +
        (items.length
          ? '<label>Find a product<input type="search" id="find-item" placeholder="Name or category"></label><div class="register-grid">' +
            tiles +
            '</div><p id="empty-register" hidden>No matching products.</p>'
          : "<p>No active products. Use a custom amount to start a sale.</p>"),
    ) +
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
