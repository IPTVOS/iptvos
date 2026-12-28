"use strict";

function promotionState(d) {
  if (d.Disabled) return "disabled";
  if (d.Ends && d.Ends < new Date(data.now).toISOString().slice(0, 10))
    return "expired";
  if (
    d.Product &&
    !data.products?.some((x) => x.ID === d.Product && !x.Archived)
  )
    return "archived";
  return "active";
}
function discountTable() {
  const rows = (data.discounts || []).map((d) => [
    button("discount", esc(d.Code), "link", d.Code),
    d.Percent + "%",
    d.Product
      ? esc(
          data.products?.find((x) => x.ID === d.Product)?.Name || "Unavailable",
        )
      : "Any product",
    esc(d.Ends || "No expiry"),
    pill(promotionState(d)),
    button("discount", "Edit", "btn", d.Code),
  ]);
  return (
    list(
      ["Code", "Discount", "Applies to", "Last day · UTC", "Status", ""],
      rows,
      "Create a discount to offer a lower price on a product invoice.",
    ) +
    message(
      "Applying a discount",
      "Choose New invoice in Products and select a discount before sharing the link. Customers see the final price at checkout. Existing invoices keep their original price.",
    )
  );
}
function editDiscount(code) {
  const d = data.discounts?.find((x) => x.Code === code) || {};
  const options = (data.products || [])
    .filter((x) => !x.Archived || x.ID === d.Product)
    .map(
      (x) =>
        `<option value="${esc(x.ID)}" ${x.ID === d.Product ? "selected" : ""}>${esc(x.Name)}${x.Archived ? " · archived" : ""}</option>`,
    )
    .join("");
  modal(
    code ? "Edit discount" : "New discount",
    submit(
      "discount",
      hidden("revision", d.Revision || "") +
        field(
          "Code",
          "code",
          code,
          'required minlength="2" maxlength="32" autocomplete="off" ' +
            (code ? "readonly" : ""),
        ) +
        '<p class="hint">Use letters, numbers, hyphens or underscores.</p>' +
        field(
          "Percentage off",
          "percent",
          d.Percent,
          'type="number" required min="1" max="99" step="1"',
        ) +
        `<label>Applies to<select name="product"><option value="">Any product</option>${options}</select></label>` +
        field(
          "Last valid day · UTC (optional)",
          "ends",
          d.Ends,
          'type="date"',
        ) +
        `<label class="check"><input type="checkbox" name="disabled" ${d.Disabled ? "checked" : ""}>Disable for new invoices</label>`,
      "Save discount",
    ),
  );
}
function sellProduct(x) {
  const options = (data.discounts || [])
    .filter(
      (d) =>
        promotionState(d) === "active" && (!d.Product || d.Product === x.ID),
    )
    .map(
      (d) =>
        `<option value="${esc(d.Code)}">${esc(d.Code)} · ${d.Percent}% off</option>`,
    )
    .join("");
  modal(
    "New invoice",
    submit(
      "create",
      line("Product", x.Name) +
        line("Unit price", x.Amount + " " + account().currency) +
        field(
          "Quantity",
          "quantity",
          "1",
          "type=number required min=1 step=1 max=" +
            Math.min(
              999,
              x.Capacity == null ? 999 : Math.max(0, x.Capacity - x.Allocated),
            ),
        ) +
        customerField() +
        hidden("product", x.ID) +
        hidden("amount", x.Amount) +
        `<label>Discount<select name="discount"><option value="">No discount</option>${options}</select></label><output class="quote" aria-live="polite"></output>` +
        field(
          "Order reference",
          "order",
          "INV-" + crypto.randomUUID().slice(0, 8).toUpperCase(),
          'required maxlength="64"',
        ),
      "Create invoice",
    ),
  );
  const f = $("#create"),
    select = f.elements.discount;
  const update = () => {
    const percent =
      data.discounts?.find((d) => d.Code === select.value)?.Percent || 0;
    const [whole, fraction = ""] = x.Amount.split(".");
    const cents = Number(whole + fraction.padEnd(2, "0"));
    const units = Number(f.elements.quantity.value);
    const valid =
      Number.isInteger(units) &&
      units >= 1 &&
      units <= Number(f.elements.quantity.max);
    const amount = valid
      ? Number(
          (BigInt(cents) * BigInt(units) * BigInt(100 - percent) + 50n) / 100n,
        )
      : 0;
    const validTotal = amount > 0 && amount <= 99999999999;
    f.elements.amount.value = (amount / 100).toFixed(2);
    f.querySelector("output").textContent = validTotal
      ? "Total due · " + f.elements.amount.value + " " + account().currency
      : "Check quantity and total price.";
    f.querySelector("button").disabled = !validTotal;
  };
  f.elements.quantity.addEventListener("input", update);
  select.addEventListener("change", update);
  update();
}

function exceptionLabel(x) {
  if (x.Refunded) return "Refunded by provider";
  const labels = {
    paid_over: "Overpayment",
    paid_partial: "Underpayment",
    failed_confirm: "Confirmation failed",
    paid_late: "Late payment",
    review: "Needs review",
  };
  if (Object.hasOwn(labels, x.Exception)) return labels[x.Exception];
  if (x.Status === "expired" && Number(x.Paid) > 0)
    return "Expired with payment";
  if (x.Status === "failed") return "Failed";
  if (x.Amount && Number(x.Paid) > Number(x.Amount)) return "Overpayment";
  if (
    x.Status === "pending" &&
    Number(x.Paid) > 0 &&
    Number(x.Paid) < Number(x.Amount)
  )
    return "Underpayment";
  return "";
}
function reconciliation() {
  const rows = data.invoices.filter((x) => exceptionLabel(x));
  return (
    list(
      [
        "Order",
        ...(admin() ? ["Store"] : []),
        "Review reason",
        "Invoiced",
        "Received",
        "Status",
      ],
      rows.map((x) => [
        button("invoice", esc(x.Order), "link", x.ID),
        ...(admin() ? [esc(nameFor(x.Store))] : []),
        esc(exceptionLabel(x)),
        esc(x.Amount + " " + x.Currency),
        esc((x.Paid || "0") + " " + x.Currency),
        pill(x.Refunded ? "refunded" : x.Status),
      ]),
      "No exceptions in the latest invoices.",
    ) +
    message(
      "Review before fulfillment",
      "Open an order to check its current status with Bitcart. Compare the transaction with your receiving wallet before taking any action.",
    )
  );
}
function transactionTable() {
  const rows = data.invoices
    .filter((x) => x.Receipt)
    .map((x) => [
      button("invoice", esc(x.Order), "link", x.ID),
      ...(admin() ? [esc(nameFor(x.Store))] : []),
      esc(x.Receipt.Coin || "—"),
      `<div class="hashes">${x.Receipt.Hashes.split(",")
        .map((h) => `<code>${esc(h)}</code>`)
        .join("")}</div>`,
      esc(x.Paid + " " + x.Currency),
      pill(x.Refunded ? "refunded" : x.Status),
    ]);
  return (
    list(
      [
        "Order",
        ...(admin() ? ["Store"] : []),
        "Coin",
        "Transaction IDs",
        "Invoice received",
        "Status",
      ],
      rows,
      "No transaction IDs reported for recent invoices.",
    ) +
    message(
      "Invoice-linked transfers",
      "Each row shows the combined payment for one invoice. Open an older invoice to check for transaction IDs. Unrelated wallet transfers are excluded.",
    )
  );
}
function receiptInfo(v) {
  const label = exceptionLabel({
    Exception: v.exception,
    Refunded: v.refunded,
    Status: v.status,
    Paid: v.paid_amount,
    Amount: v.amount,
  });
  const p = v.product;
  return (
    (label ? message("Payment review", label, "warn") : "") +
    (p?.Items ? basketReceipt(p.Items, v.currency) : p
      ? line("Product", p.Name) +
        line("Quantity", p.Quantity || 1) +
        (p.Category ? line("Category", p.Category) : "") +
        (p.Code
          ? line("Unit price", p.Original + " " + v.currency) +
            line("Discount", p.Code + " · " + p.Percent + "%")
          : "")
      : "") +
    (v.coin ? line("Coin", v.coin) : "") +
    (Number.isInteger(v.confirmations)
      ? line("Confirmations", v.confirmations + " / " + (v.required ?? "—"))
      : "") +
    (v.seconds != null && v.status === "pending"
      ? line(
          "Time left at last check",
          Math.max(0, Math.ceil(v.seconds / 60)) + " min",
        )
      : "") +
    (v.hashes || []).map((h) => line("Transaction ID", h)).join("")
  );
}
function deliveryTable() {
  const events = data.activity.filter((e) => e.Attempt);
  const cols = [
    "Time",
    ...(admin() ? ["Store"] : []),
    "Invoice",
    "Endpoint",
    "Attempt",
    "Response",
    "Result",
  ];
  return (
    list(
      cols,
      events.map((e) => {
        const a = e.Attempt;
        return [
          stamp(e.At),
          ...(admin() ? [esc(nameFor(e.Store))] : []),
          button("invoice", esc(a.Invoice), "link", a.Invoice),
          esc(data.endpoints?.find((x) => x.id === a.Hook)?.host || a.Hook),
          a.Number,
          a.HTTP ? "HTTP " + a.HTTP : "Connection failed",
          esc(e.Result),
        ];
      }),
      "No webhook attempts in recent activity.",
    ) +
    (admin()
      ? message(
          "Delivery history",
          "Results are drawn from the latest 150 activity entries. Endpoint credentials and payloads are excluded.",
        )
      : card(
          "Pending deliveries",
          list(
            ["Invoice", "Attempts", "Retry at", ""],
            data.queue.map((d) => [
              esc(d.payment),
              d.tries,
              stamp(d.next),
              d.tries
                ? button(
                    "retry-hook",
                    "Retry",
                    "link",
                    d.payment + "/" + d.hook,
                  )
                : "Queued",
            ]),
            "Queue is empty.",
          ),
        ))
  );
}
async function loadFinance(k) {
  const dest = $("#finance");
  if (!dest) return;
  try {
    const result = await api(k === "rates" ? "rates" : "balances");
    if (!dest.isConnected) return;
    const checked = `<p class="hint">Last request · ${esc(stamp(result.checked))}</p>`;
    if (k === "rates") {
      dest.innerHTML =
        ["BTC", "LTC"].map((coin) => rateCard(coin, result)).join("") +
        (result.custom
          ? message("Custom rules", "This store has its own Bitcart rules. They are kept and cannot be changed here.")
          : !result.sources
            ? message("Sources unavailable", "Bitcart did not report the source in use. Refresh to try again.", "warn")
            : "") +
        checked +
        message(
          "How invoices are priced",
          "Each new BTC or LTC invoice takes the price of the source in use at that moment. An open invoice keeps its price. USDT, USDC, TRX, ETH and BNB always compare CoinGecko with Coinbase.",
        );
    } else {
      dest.innerHTML = card(
        "Wallet balances",
        list(
          ["Coin", "Confirmed", "Unconfirmed", "Unmatured"],
          result.balances.map((b) => [
            esc(b.Coin),
            ...(b.Available
              ? [b.Confirmed, b.Unconfirmed, b.Unmatured].map(esc)
              : ["Unavailable", "—", "—"]),
          ]),
          undefined,
          true,
        ) +
          checked +
          '<p class="hint">Balances are in the original coin. Bitcart can report zero when a wallet is offline. Verify balances in your own wallet.</p>',
      );
    }
  } catch (e) {
    if (dest.isConnected) dest.textContent = e.message;
  }
}

// Explicit and serial so a report review cannot fan out over the whole account.
function recentPaid() {
  return data.invoices.filter((x) => x.Status === "paid").slice(0, 10);
}
async function recheckRecent() {
  const scope = data,
    progress = $("#recheck-progress"),
    items = recentPaid();
  let failed = 0;
  for (const [i, row] of items.entries()) {
    if (!progress.isConnected || !dialog.open || root.inert || data !== scope)
      return;
    progress.textContent = "Checking " + (i + 1) + " of " + items.length;
    try {
      await api("invoice", { id: row.ID });
    } catch {
      failed++;
    }
  }
  if (!progress.isConnected || !dialog.open || root.inert || data !== scope)
    return;
  dialog.close();
  await refresh();
  toast(
    "Checked " +
      (items.length - failed) +
      " invoices. " +
      failed +
      " unavailable.",
  );
}

const rateSources = {
  coingecko: ["CoinGecko", "Average of many exchanges"],
  kraken: ["Kraken", "Last trade on the exchange"],
  coinbase: ["Coinbase", "For comparison only"],
};
const coinNames = { BTC: "Bitcoin", LTC: "Litecoin" };
const price = (value) =>
  Number(value).toLocaleString(displayLocale(), { minimumFractionDigits: 2, maximumFractionDigits: 2 });
// One coin: what the store uses now, then every source with its distance.
function rateCard(coin, result) {
  const used = result.sources?.[coin];
  const cell = (key, fiat) => {
    const pair = coin + "_" + fiat, value = result.market?.[key]?.[pair], base = result.market?.[used]?.[pair];
    if (!value) return '<div><strong>—</strong><small>No answer</small></div>';
    const gap = base && key !== used ? Math.round((value / base - 1) * 1e4) / 100 || 0 : null;
    return `<div><strong>${esc(price(value))} ${fiat}</strong><small class="${!gap ? "" : gap > 0 ? "up" : "down"}">${gap === null ? key === used ? "Your source" : used ? "Nothing to compare" : "" : (gap > 0 ? "+" : "") + gap.toFixed(2) + " %"}</small></div>`;
  };
  return `<section class="card pad"><div class="between"><div class="row">${coinMark(coin)}<h2>${coinNames[coin]}</h2></div>
    <span class="muted">Your store · ${["EUR", "USD"].map((fiat) => { const v = result.rates[coin + "_" + fiat]; return v ? esc(price(v)) + " " + fiat : fiat + " unavailable"; }).join(" · ")}</span></div>
    ${Object.entries(rateSources).map(([key, [name, note]]) => `<div class="source"><div><strong>${name}</strong><small>${note}</small></div>${cell(key, "EUR")}${cell(key, "USD")}<div>${
      key === used ? '<span class="pill active">In use</span>'
        : used && key !== "coinbase" && data.security.password
          ? button("edit-rates", "Use", "btn", [result.revision, result.sources.BTC, result.sources.LTC, coin, key].join(":")) : ""}</div></div>`).join("")}
    ${used && !data.security.password ? '<p class="hint">Set a password in Account to change the source.</p>' : ""}</section>`;
}
function editRates(id) {
  const [version, BTC, LTC, coin, source] = id.split(":");
  const next = { BTC, LTC, [coin]: source }, old = { BTC, LTC }[coin];
  modal(
    "Use " + rateSources[source][0] + " for " + coinNames[coin],
    submit(
      "rate-sources",
      hidden("revision", version) + hidden("BTC", next.BTC) + hidden("LTC", next.LTC) +
        line("Now", rateSources[old][0]) + line("New", rateSources[source][0]) +
        message("New invoices", "The amount due on new invoices can change a little. If the source stops answering, buyers cannot pay with this coin until it returns or you switch back.") +
        proof(),
      "Change source",
    ),
  );
}
