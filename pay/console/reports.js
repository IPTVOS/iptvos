"use strict";
function reportPage() {
  const choices = [
    "paid",
    "pending",
    "confirming",
    "expired",
    "failed",
    "refunded",
    "manual",
  ];
  const filters =
    field("From · UTC", "from", "", "type=date") +
    field("Through · UTC", "to", "", "type=date") +
    '<label>Status<select name="status"><option value="">Any status</option>' +
    choices
      .map(
        (v) =>
          '<option value="' +
          v +
          '">' +
          (v === "manual" ? "Manual refund" : v[0].toUpperCase() + v.slice(1)) +
          "</option>",
      )
      .join("") +
    "</select></label>" +
    (admin()
      ? '<label>Store<select name="store"><option value="">All stores</option>' +
        data.stores
          .map(
            (x) =>
              '<option value="' +
              esc(x.id) +
              '">' +
              esc(x.name) +
              " · " +
              esc(x.id) +
              "</option>",
          )
          .join("") +
        "</select></label>"
      : "") +
    field(
      "Invoice, order or transaction",
      "search",
      "",
      "maxlength=150 type=search",
    );
  return (
    card(
      "Invoice history",
      submit(
        "report",
        '<div class="report-filters">' + filters + "</div>",
        "Apply filters",
      ),
    ) + '<div id="report-result" aria-live="polite"></div>'
  );
}
async function showReport(filters, offset = 0, snapshot = "") {
  const dest = $("#report-result");
  if (!dest) return;
  const request = { filters, offset };
  dest.state = request;
  dest.innerHTML = empty("Reading invoice history…");
  try {
    const result = await api("report", { ...filters, offset, snapshot });
    if (!dest.isConnected || dest.state !== request) return;
    request.result = result;
    const { total, totals, rows, limit } = result;
    if (!total) {
      dest.innerHTML = empty("No matching invoices.");
      return;
    }
    const controls = actionRow(
      offset ? button("report-back", "Previous") : "",
      offset + limit < total ? button("report-next", "Next") : "",
      button("export", "Export " + total + " to CSV", "btn primary"),
    );
    dest.innerHTML =
      list(
        ["Currency", "Invoices", "Open", "Paid", "Paid invoice value"],
        totals.map((g) => [
          esc(g.Currency || "Unknown"),
          g.Count,
          g.Open,
          g.Paid,
          esc(g.Value) +
            (g.Unknown ? " · " + g.Unknown + " amounts missing" : ""),
        ]),
      ) +
      '<div class="between report-bar"><strong>' +
      (offset + 1) +
      "–" +
      (offset + rows.length) +
      " of " +
      total +
      "</strong>" +
      controls +
      "</div>" +
      list(
        [
          "Invoice",
          "Order",
          "Created · UTC",
          "Store",
          "Amount",
          "Status",
          "Manual refund",
        ],
        rows.map((x) => [
          button("invoice", esc(x.ID), "link", x.ID),
          esc(x.Order),
          x.Created
            ? new Date(x.Created * 1000)
                .toISOString()
                .slice(0, 16)
                .replace("T", " ")
            : "—",
          esc(nameFor(x.Store)),
          esc(x.Amount + " " + x.Currency),
          pill(x.Refunded ? "refunded" : x.Status),
          esc(x.ManualRefund || "—"),
        ]),
      ) +
      message(
        "Invoice totals",
        "Totals use recorded invoice values. Bitcart refunds are excluded. Manual refunds and fees are not deducted. Records without dates only appear with both date fields empty.",
      );
  } catch (err) {
    if (dest.isConnected && dest.state === request)
      dest.innerHTML = message("Could not load history", err.message, "warn");
  }
}
async function reportAction(action) {
  const dest = $("#report-result"),
    state = dest?.state;
  if (!state?.result) return;
  const { filters, offset, result } = state;
  if (action !== "export")
    return showReport(
      filters,
      offset + (action === "report-next" ? 1 : -1) * result.limit,
      result.snapshot,
    );
  const rows = [];
  for (let pos = 0; pos < result.total; pos += result.limit) {
    const page =
      pos === offset
        ? result
        : await api("report", {
            ...filters,
            offset: pos,
            snapshot: result.snapshot,
          });
    if (!dest.isConnected || dest.state !== state) return;
    rows.push(...page.rows);
  }
  if (rows.length !== result.total)
    throw Error("Refresh the report and try again.");
  exportRecords(rows);
}
