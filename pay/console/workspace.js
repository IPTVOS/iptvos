"use strict";
const workspaceIcons = {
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
};
function availablePages() {
  const accountPage = {
    account: [
      "Account",
      "person",
      "Manage your password, two-factor authentication and active sessions.",
    ],
  };
  if (data.setup) return accountPage;
  return {
    overview: ["Overview", "dashboard", "Monitor payment activity."],
    invoices: [
      "Invoices",
      "payments",
      "Find an order and check its latest status.",
    ],
    transactions: [
      "Transactions",
      "transfer",
      "Transaction IDs reported by Bitcart for recent invoices.",
    ],
    review: [
      "Payment review",
      "security",
      "Check partial, excess, failed and refunded payments.",
    ],
    ...(admin()
      ? {
          stores: [
            "Stores",
            "store",
            "Control access to new payments across stores.",
          ],
          users: [
            "Users",
            "team",
            "Review identities, roles and authentication methods.",
          ],
        }
      : {
          links: [
            "Payment links",
            "chain",
            "Share a checkout link for an individual invoice.",
          ],
          register: [
            "Point of sale",
            "store",
            "Add products, review the total and show one checkout code to your buyer.",
          ],
          ...(data.digital
            ? {
                files: [
                  "Files",
                  "data",
                  "Manage private files for paid products.",
                ],
              }
            : {}),
          products: [
            "Products",
            "package",
            "Save reusable items and create individual invoices.",
          ],
          discounts: [
            "Discounts",
            "percent",
            "Apply a percentage discount to a product before creating its invoice.",
          ],
          refunds: [
            "Refunds",
            "arrow",
            "Record refunds you handle from your own wallet.",
          ],
        }),
    reports: [
      "Reports",
      "report",
      "Filter your invoice history and export the matching records.",
    ],
    ...(admin()
      ? {
          system: [
            "System health",
            "pulse",
            "Check network sync, Bitcart and webhook delivery.",
          ],
          mailboxes: [
            "Email services",
            "mail",
            "Review which stores have configured an SMTP server.",
          ],
          backups: [
            "Backups",
            "data",
            "Compare offline copies and review recovery checks.",
          ],
          rules: [
            "Rules",
            "gear",
            "Review deployment policies and access boundaries.",
          ],
        }
      : {
          team: [
            "Team",
            "team",
            "Invite people and manage access to this store.",
          ],
          settings: [
            "Store settings",
            "store",
            "Set your store identity, checkout appearance and support details.",
          ],
          wallets: ["Wallets", "wallet", "Manage receiving wallets."],
          ...(data.tronPool ? { "tron-pool": ["Payment tracking", "tron", "Follow incoming transfers of the wallets that use fixed addresses."] } : {}),
          rates: [
            "Exchange rates",
            "arrows",
            "Check the BTC and LTC rates resolved by your store.",
          ],
          developers: [
            "Developers",
            "code",
            "Manage payment integrations and signed webhooks.",
          ],
          email: [
            "Email server",
            "mail",
            "Manage this store’s outgoing mail settings.",
          ],
          templates: [
            "Templates",
            "payments",
            "Preview and edit messages for buyer email.",
          ],
        }),
    alerts: ["Alerts", "bell", "Review issues that need attention."],
    deliveries: [
      "Webhook deliveries",
      "chain",
      "Follow payment notifications and inspect response codes.",
    ],
    activity: ["Activity", "pulse", "Recent actions and webhook attempts."],
    ...(data.apps
      ? {
          applications: [
            "Applications",
            "code",
            admin()
              ? "Register trusted applications and manage their access."
              : "Approve and revoke third-party access for this store.",
          ],
        }
      : {}),
    ...(data.plan ? {
      subscription: ["Subscription", "payments", "Hosted service for the selected store."],
    } : {}),
    ...accountPage,
  };
}
function navigation(pages, key) {
  const groups = [
    ["Checkout", "package", ["register","links","products","discounts","files","refunds"]],
    ["Finance", "wallet", ["wallets","rates","reports","subscription"]],
    ["Store", "store", ["settings","team","email","templates"]],
    ["Operations", "gear", ["system","mailboxes","backups","rules"]],
    ["Integrations", "code", ["developers","applications","deliveries"]],
    ["Monitoring", "pulse", ["alerts","activity"]],
  ];
  const link = k => `<a href="#${k}" ${key===k ? 'aria-current="page" class="current"' : ""}>${icon(pages[k][1],17)}${pages[k][0]}</a>`;
  const grouped = new Set(groups.flatMap(g=>g[2]));
  const main = Object.keys(pages).filter(k=>!grouped.has(k) && k!=="account");
  const folders = groups.map(([label,symbol,items])=>{
    const entries=items.filter(k=>Object.hasOwn(pages,k));
    if(!entries.length) return "";
    return `<details name="navigation" ${entries.includes(key) ? "open" : ""}>
      <summary>${icon(symbol,17)}${label}${icon("right",14)}</summary>
      <div>${entries.map(link).join("")}</div></details>`;
  }).join("");
  return `<nav class="nav" aria-label="Workspace">${main.map(link).join("")}
    ${folders ? '<div class="nav-divider"></div>'+folders : ""}
    ${pages.account ? link("account") : ""}</nav>`;
}

function menuOpen(open) {
  const side=$("aside");
  if(!side) return;
  side.classList.toggle("open",open);
  $(".work-area").inert=open;
  const toggle=$('[data-do="menu"]');
  toggle?.setAttribute("aria-expanded",String(open));
  if(open) side.querySelector('[data-do="close"]')?.focus();
  else if(toggle && !toggle.disabled) toggle.focus();
}

window.matchMedia("(max-width:820px)").addEventListener("change",()=>{
  if($("aside.open")) menuOpen(false);
});
function jumpToPage() {
  if(!data || dialog.open || !$("aside")) return;
  if($("aside.open")) menuOpen(false);
  const items=Object.entries(visiblePages());
  modal("Go to page", '<input type="search" aria-label="Find a page" placeholder="Find a page…" autocomplete="off" id="find-page"><div class="jump-results"></div>');
  const search=$("#find-page"), results=$(".jump-results");
  search.oninput=()=>{
    const term=search.value.trim().toLowerCase();
    results.innerHTML=items.filter(([k,[label]])=>(label+" "+k).toLowerCase().includes(term))
      .map(([k,[label,i]])=>`<a href="#${k}">${icon(i,17)}${esc(label)}</a>`).join("") || '<p role="status">No matching pages.</p>';
    results.scrollTop=0;
  };
  results.onclick=e=>{if(e.target.closest("a")) dialog.close();};
  search.onkeydown=e=>{
    if(e.key==="Enter") {
      e.preventDefault();
      results.querySelector("a")?.click();
    }
  };
  search.oninput();
  search.focus();
}
document.addEventListener("keydown",e=>{
  if(!data || dialog.open) return;
  if(e.key==="Escape" && $("aside.open")) menuOpen(false);
  if((e.ctrlKey || e.metaKey) && e.key.toLowerCase()==="k" && $("aside")){
    e.preventDefault();
    jumpToPage();
  }
});
function storePicker() {
  if (!data.managed || data.managed.length < 2) return "";
  return `<select id="choose-store" aria-label="Active store">${data.managed.map((x) => `<option value="${esc(x.id)}" ${account().id === x.id ? "selected" : ""}>${esc(x.name)} · ${esc(x.currency)}</option>`).join("")}</select>`;
}
function pageActions(k) {
  if ((k === "team" || k === "users") && data.canInvite)
    return button(
      "invite",
      icon("plus") + (admin() ? " Invite merchant" : " Invite member"),
      "btn primary",
    );
  if (staff()) return "";
  if (k === "stores" && data.canOwn)
    return button("own-store", icon("plus") + " Create my store", "btn primary");
  if (k === "discounts" && !account().paused)
    return button("discount", icon("plus") + " New discount", "btn primary");
  if (k === "rates" || k === "wallets")
    return button("sync", icon("sync") + " Refresh", "btn");
  if (k === "products")
    return button("product", icon("plus") + " New product", "btn primary");
  if (k === "settings" && data.canAdd)
    return button("add-store", "Add store", "btn primary");
  if (k === "reports" && recentPaid().length)
    return button("recheck", "Recheck latest paid");
  if (k === "system") return button("sync", "Check now", "btn primary");
  return "";
}
function chainReports(v) {
  const snapshot = v.chains.find((x) => x.imported)?.imported;
  const hints = {
    "No report": "Import a fresh Bitcart report.",
    Stale: "Check the monitor and refresh the report.",
    Unavailable: "Check the daemon and its RPC connection.",
    Disconnected: "Check the upstream node connection.",
    Unknown: "Check for missing sync data.",
    Syncing: "Wait for the next report.",
  };
  function row(x) {
    const tone = x.state === "Synced" ? "green"
      : ["Unavailable", "Disconnected"].includes(x.state) ? "failed" : "amber";
    const gap = x.serverHeight != null && x.height != null
      ? x.serverHeight - x.height : 0;
    const tip = x.state === "Syncing" && gap > 0
      ? `${gap} block${gap === 1 ? "" : "s"} behind`
      : hints[x.state];
    const height = x.height != null ? "Block " + x.height : "";
    const detail = [height, tip].filter(Boolean).join(" · ");
    return `<li><div class="between"><strong>${esc(x.coin)}</strong>
      <span class="pill ${tone}">${esc(x.state)}</span></div>
      <div class="muted">${esc(detail)}</div></li>`;
  }
  const section = (title, chains, note) =>
    chains.length
      ? card(title, `<ul class="chain-list">${chains.map(row).join("")}</ul>
          <p class="chain-note muted">${esc(note)}</p>`)
      : "";
  if (!v.chains.length) return empty("No monitored chains.");
  return grid(
    section("Gateway networks", v.chains.filter((x) => !x.monitorOnly),
      "Verify payments in your wallet. Sync status alone cannot confirm receipt."),
    section("Monitoring only", v.chains.filter((x) => x.monitorOnly),
      "These reports track daemon health. They do not change which networks accept payments."),
  ) + message(
    snapshot ? "Report imported " + stamp(snapshot) : "No report imported",
    "Reports expire after five minutes. Check now reads the last import and checks the services.",
  );
}

const card = (title, body) =>
  `<section class="card pad section"><h2>${esc(title)}</h2>${body}</section>`;
const grid = (...cells) => `<div class="groupgrid">${cells.join("")}</div>`;
const actionRow = (...actions) =>
  `<div class="actions row">${actions.join("")}</div>`;
const empty = (t) => `<div class="empty">${esc(t)}</div>`;
const list = (heads, rows, zero = "No records yet.") =>
  rows.length
    ? `<section class="card"><div class="scroll"><table><thead><tr>${heads.map((h) => `<th>${esc(h)}</th>`).join("")}</tr></thead><tbody>${rows.map((cells) => `<tr>${cells.map((cell) => `<td>${cell}</td>`).join("")}</tr>`).join("")}</tbody></table></div></section>`
    : `<section class="card">${empty(zero)}</section>`;
const stamp = (v) => new Date(v).toLocaleString(displayLocale(), clockOptions());
function displayCard() {
  const choose = (name, label, items) =>
    `<label>${label}<select name="${name}">${items.map(([value, text]) =>
      `<option value="${value}"${data.display?.[name] === value ? " selected" : ""}>${text}</option>`,
    ).join("")}</select></label>`;
  return card("Date and time", submit("display",
    choose("locale", "Date format", [
      ["en-GB", "English (UK)"], ["en-US", "English (US)"],
      ["de-DE", "Deutsch"], ["tr-TR", "Türkçe"], ["fr-FR", "Français"], ["es-ES", "Español"],
    ]) +
    choose("zone", "Time zone", [["device", "This device"], ["UTC", "UTC"]]) +
    choose("clock", "Clock", [["24", "24 hours"], ["12", "12 hours"]]) +
    line("Current display", stamp(data.now)) +
    '<p class="hint">Only your console dates and dashboard change. Report periods and exports stay in UTC.</p>',
    "Save display preferences"));
}
const field = (label, name, value = "", opts = "") =>
  `<label>${esc(label)}<input name="${name}" value="${esc(value)}" ${opts}></label>`;
const hidden = (name, value) =>
  `<input type="hidden" name="${name}" value="${esc(value)}">`;
const submit = (id, fields, title) =>
  `<form id="${id}">${fields}<p class="error" role="alert"></p><button class="btn primary">${esc(title)}</button></form>`;
const currencyPicker = () =>
  `<label>Currency<select name="currency"><option>EUR</option><option>USD</option></select></label>`;
const alertText = () =>
  message(
    "Manual refund",
    "Send the refund yourself from your wallet. This record does not send funds or change the invoice status.",
    "warn",
  );
function subscriptionPage(st, plan) {
  const active = plan.state === "active";
  const cost = plan.amount + " " + plan.currency;
  const label = active ? "Active" : plan.state === "expired" ? "Expired" : "Not activated";
  let next = button("plan-open", active ? "Add one month" : "Start one month", "btn primary");
  if (plan.review) {
    next = message("Payment under review", "Contact your operator before making another payment.", "warn");
  } else if (st.paused) {
    next = message("Paused by operator", "A subscription payment cannot remove an operator pause.", "warn");
  } else if (plan.pending) {
    next = plan.checkout
      ? `<a class="btn primary" target="_blank" rel="noopener noreferrer" href="${esc(plan.checkout)}">Open checkout ↗</a>`
      : button("plan-open", "Retry invoice", "btn primary");
  }
  return grid(
    card("Hosted 11Pay",
      line("Store", st.name) + line("Status", label) + line("Per month", cost) +
      (plan.until ? line(active ? "Paid through" : "Expired on", stamp(plan.until * 1000)) : "") +
      '<p class="hint">One store per subscription. There is no automatic charge. At expiry, new orders stop and existing invoices remain available.</p>'),
    card(plan.pending ? (plan.until ? "Renewal invoice" : "First invoice") : "Monthly access",
      '<p class="hint">Pay from your wallet on Bitcart Checkout. Each payment adds one calendar month after 11Pay verifies the full amount. Early renewal preserves remaining time.</p>' +
      actionRow(next, button("plan-check", "Check status"))),
  );
}

function workspacePage(k) {
  const st = account(),
    cfg = data.settings || {},
    rows = data.invoices;
  switch (k) {
    case "tron-pool":
      return '<div id="tron-pool" aria-live="polite">Loading receivers…</div>';
    case "subscription":
      return subscriptionPage(st, data.plan);
    case "discounts":
      return discountTable();
    case "transactions":
      return transactionTable();
    case "review":
      return reconciliation();
    case "deliveries":
      return deliveryTable();
    case "rates":
      return st.wallets.length
        ? '<div id="finance" role="status">Checking exchange rates…</div>'
        : message(
            "Connect a wallet",
            "Your store can resolve rates after you connect a receiving wallet.",
          );
    case "account":
      return (
        grid(
          card(
            "Sign-in",
            line("Username", data.name) +
              line("Role", data.access) +
              line(
                "Sign-in method",
                data.security.password ? "Password" : "Initial access code",
              ) +
              actionRow(
                button(
                  "password",
                  data.security.password ? "Change password" : "Set password",
                  "btn primary",
                ),
              ),
          ),
          card(
            "Two-factor authentication",
            line("Authenticator app", data.security.otp ? "Enabled" : "Off") +
              (data.security.password
                ? data.security.otp
                  ? actionRow(
                      button("renew-recovery", "New recovery codes"),
                      button("disable-factor", "Disable 2FA"),
                    )
                  : actionRow(
                      button("begin-factor", "Set up 2FA", "btn primary"),
                    )
                : '<p class="hint">Set a password before adding an authenticator.</p>'),
          ),
        ) + displayCard() + '<div id="sessions" role="status">Checking sessions…</div>'
      );
    case "mailboxes":
      return list(
        ["Store", "SMTP", "Message templates"],
        data.stores.map((st) => [
          esc(st.name),
          pill(st.smtp ? "configured" : "off"),
          "Merchant managed",
        ]),
        "No stores yet.",
      );
    case "users":
    case "team":
      return people();
    case "links":
      return (
        (data.offers?.length
          ? card(
              "Unclaimed offers",
              list(
                ["Product", "Units", "Expires", ""],
                data.offers.map((x) => [
                  esc(x.Product),
                  x.Units,
                  x.Invalid ? "Product changed · invalid" : stamp(x.Expires),
                  button("cancel-offer", "Revoke", "link", x.ID),
                ]),
              ),
            )
          : "") +
        list(
          ["Order", "Amount", "Created", "Link"],
          rows
            .filter((x) => ["pending", "confirming"].includes(x.Status))
            .map((x) => [
              esc(x.Order),
              esc(x.Amount + " " + x.Currency),
              date(x.Created),
              button("invoice", "Check & share", "btn", x.ID),
            ]),
          "Create an invoice to share a checkout link.",
        )
      );
    case "applications":
      return applicationPage();
    case "files":
      return filePage(st);
    case "register":
      return registerPage(st, rows);
    case "products":
      return list(
        ["Product", "Category", "Unit price", "Available", "Status", ""],
        (data.products || []).map((x) => [
          esc(x.Name),
          esc(x.Category || "—"),
          esc(x.Amount + " " + st.currency),
          x.Capacity == null
            ? "Unlimited"
            : Math.max(0, x.Capacity - x.Allocated) + " of " + x.Capacity,
          pill(x.Archived ? "archived" : "active"),
          actionRow(
            staff() ? "" : button("product", "Edit", "link", x.ID),
            x.Archived ||
              (x.Capacity != null && x.Allocated >= x.Capacity) ||
              st.paused ||
              !st.wallets.length
              ? ""
              : actionRow(
                  button("sell", "New invoice", "btn", x.ID),
                  staff() || planBlocked(st) ? "" : button("offer", "Buyer link", "link", x.ID),
                ),
          ),
        ]),
        "Add your first product to reuse its name and price.",
      );
    case "refunds":
      return (
        alertText() +
        list(
          ["Invoice", "Amount", "Network", "State", "Details"],
          (data.refunds || []).map((x) => [
            esc(x.Invoice),
            esc(x.Amount + " " + x.Currency),
            esc(x.Coin),
            pill(x.Transaction ? "recorded" : "pending"),
            button("refund", "Review", "link", x.Invoice),
          ]),
          "Open a paid invoice to start a manual refund.",
        )
      );
    case "reports":
      return reportPage();
    case "settings": {
      const brand = cfg.Brand || (cfg.Logo ? "custom" : "bitcart");
      return grid(
        card(
          "Store profile",
          checkoutPreview(st.currency) +
            line("Store ID", st.id) +
            line("Invoice currency", st.currency) +
            line("Status", st.paused ? "Paused" : "Active") +
            line("Created", stamp(st.created)) +
            line("Required confirmations", cfg.Confirmations || 1) +
            message(
              "Checkout",
              "Changes are sent to this store in Bitcart. An active receiving wallet is required.",
            ),
        ),
        card(
          "Checkout & branding",
          submit(
            "settings",
            field("Store name", "name", st.name, 'required maxlength="100"') +
              `<label>Checkout logo<select name="brand">
                <option value="11pay" ${brand === "11pay" ? "selected" : ""}>11Pay</option>
                <option value="custom" ${brand === "custom" ? "selected" : ""}>My own logo</option>
                <option value="bitcart" ${brand === "bitcart" ? "selected" : ""}>Bitcart</option>
              </select></label>` +
              field(
                "Logo URL",
                "logo",
                cfg.Logo,
                'type="url" maxlength="1999" pattern="https://.+" placeholder="https://example.com/logo.svg"',
              ) +
              field("Support URL", "support", cfg.Support, 'type="url"') +
              field("Support email", "email", cfg.Email, 'type="email"') +
              field(
                "Expires after (minutes)",
                "expiration",
                cfg.Expiration || 15,
                'type="number" required min="5" max="1440"',
              ) +
              field(
                "Required confirmations",
                "confirmations",
                cfg.Confirmations || 1,
                'type="number" required min="1" max="10" step="1"',
              ) +
              `<label class="row"><input name="hideFee" type="checkbox" class="check" ${cfg.HideFee ? "checked" : ""}>Hide the recommended network fee</label>
              <label class="row"><input name="stayOnCheckout" type="checkbox" class="check" ${cfg.StayOnCheckout ? "checked" : ""}>Stay on checkout after payment</label>` +
              `<label class="row"><input name="dark" type="checkbox" class="check" ${cfg.Dark ? "checked" : ""}>Use a logo for dark backgrounds</label>`,
            "Save checkout settings",
          ),
        ),
      );
    }
    case "email": {
      const hosts = data.smtpHosts || [];
      return (
        grid(
          card(
            "Mail delivery",
            line("Host", cfg.MailHost || "Not configured") +
              line("Port", cfg.MailPort || "—") +
              line("From", cfg.Sender || "—") +
              (cfg.MailHost
                ? actionRow(
                    button("smtp-check", "Test connection"),
                    button("remove-smtp", "Disconnect"),
                  )
                : ""),
          ),
          card(
            "SMTP settings",
            hosts.length
              ? submit(
                  "smtp",
                  `<label>SMTP host<select name="host">${hosts.map((h) => `<option>${esc(h)}</option>`).join("")}</select></label><label>Encryption<select name="port"><option value="587">STARTTLS · 587</option><option value="465">TLS · 465</option></select></label>` +
                    field(
                      "Sender address",
                      "sender",
                      cfg.Sender,
                      'type="email" required',
                    ) +
                    field("Username", "user", "", "required") +
                    field(
                      "SMTP password",
                      "password",
                      "",
                      'type="password" required autocomplete="off"',
                    ),
                  "Save in Bitcart",
                )
              : message(
                  "No approved host",
                  "An operator must allow an SMTP host before it can be configured. You can still create message drafts.",
                ),
          ),
        ) + deliveryPanel()
      );
    }
    case "templates":
      return templatePage();
    case "developers":
      return (
        grid(
          card(
            "Payment API",
            line("Store", st.id) +
              line("API key", data.apiActive ? "Issued" : "None") +
              (data.apiEnabled
                ? actionRow(
                    button(
                      "api-key",
                      data.apiActive ? "Rotate key" : "Create key",
                      "btn primary",
                    ),
                    data.apiActive ? button("revoke-key", "Revoke") : "",
                  )
                : message(
                    "Console only",
                    "API key management is disabled in this console. Existing integrations are managed separately.",
                  )),
          ),
          card(
            "Signed webhooks",
            data.endpoints
              .map(
                (h) =>
                  line("Host", h.host) +
                  line("Updates", h.route || "all") +
                  button("remove-hook", "Remove endpoint", "link", h.id),
              )
              .join("") +
              actionRow(button("webhook", "Add endpoint", "btn primary")),
          ),
        ) +
        card(
          "Integration keys",
          list(
            ["Name", "Access", "Expires", ""],
            (data.integrations || []).map((v) => [
              esc(v.name),
              esc(v.scope),
              stamp(v.expires),
              button("remove-integration", "Revoke", "link", v.id),
            ]),
            "No integration keys yet.",
          ) +
            (data.apiEnabled && !st.paused && data.security.password
              ? button("integration", "Issue integration key", "btn primary")
              : "") +
            message(
              "Independent access",
              "Each key expires separately. Revoking a key does not remove registered webhook endpoints. Review those separately.",
            ),
        ) +
        card(
          "Delivery queue",
          list(
            ["Invoice", "Attempts", "Next attempt", ""],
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
            "No notifications waiting for delivery.",
          ),
        )
      );
    case "system":
      return '<div id="system" role="status">Checking Bitcart…</div>';
    case "rules":
      return grid(
        card(
          "Console access",
          line("Registration", "Provisioned accounts only") +
            line("Session lifetime", "8 hours") +
            line("Failed attempts", "30 per minute across the console") +
            line("Stores per merchant", data.limit),
        ),
        card(
          "Payments",
          line("Network", network) +
            line("Checkout", data.checkout) +
            line("New stores", "One confirmation") +
            line(
              "Private callbacks",
              data.privateHooks ? "Allowed" : "Blocked",
            ) +
            line("Payment check", "Every minute"),
        ),
      );
    case "backups":
      return recoveryPage();
    case "alerts":
    case "activity": {
      const items = data.activity.filter(
        (x) => k === "activity" || !["Success", "Delivered"].includes(x.Result),
      );
      return list(
        ["Time", "Actor", "Action", "Store", "Result"],
        items.map((e) => [
          stamp(e.At),
          esc(e.User || "11Pay"),
          esc(e.Action),
          esc(e.Store || "—"),
          esc(e.Result),
        ]),
        k === "alerts"
          ? "No issues in the recent activity log."
          : "No recent activity.",
      );
    }
  }
  return "";
}
function checkoutPreview(currency) {
  return `<div class="checkout-demo" aria-label="Checkout preview">
    <div class="demo-head"><strong>Checkout preview</strong><span>Sample invoice</span></div>
    <div class="demo-invoice">
      <div class="demo-head">
        <img id="demo-logo" alt="11Pay" width="92" height="39">
        <strong id="demo-brand"></strong>
        <span id="demo-time"></span>
      </div>
      <p>Pay <strong id="demo-shop"></strong></p>
      <div class="demo-total">25.00 <small>${esc(currency)}</small></div>
    </div>
    <p class="hint" id="demo-caption"></p>
  </div>`;
}

function previewBranding() {
  const form = $("#settings");
  if (!form) return;
  const { brand, logo, dark, expiration } = form.elements;
  const show = () => {
    const custom = brand.value === "custom";
    const builtin = brand.value === "11pay";
    logo.closest("label").hidden = !custom;
    logo.required = custom;
    logo.disabled = !custom;
    dark.closest("label").hidden = brand.value === "bitcart";
    $(".demo-invoice").classList.toggle("night", dark.checked && brand.value !== "bitcart");
    const img = $("#demo-logo");
    img.hidden = !builtin;
    if (builtin) {
      const src = dark.checked ? "/console/brand/11pay-dark.svg" : "/console/brand/11pay.svg";
      if (img.getAttribute("src") !== src) img.src = src;
    }
    $("#demo-brand").hidden = builtin;
    $("#demo-brand").textContent = custom ? "Your logo" : "Bitcart";
    $("#demo-shop").textContent = form.elements.namedItem("name").value.trim() || "Your store";
    $("#demo-time").textContent = expiration.validity.valid ? expiration.value + " min" : "—";
    $("#demo-caption").textContent = custom
      ? "External images are hidden in this preview. Choose the background that suits your logo."
      : "Buyers choose their checkout theme. This preview shows the logo background.";
  };
  form.addEventListener("input", show);
  show();
}

async function loadWorkspace(k) {
  if (k === "tron-pool") return loadTronPool($("#tron-pool"));
  if (k === "settings") return previewBranding();
  if (k === "reports") return showReport({});
  if (k === "wallets") loadPoolCards().catch(error);
  if (k === "rates" || k === "wallets") return loadFinance(k);
  const dest = $("#sessions") || $("#system");
  if (!dest) return;
  try {
    const v = await api(k);
    if (!dest.isConnected) return;
    if (k === "system")
      dest.innerHTML =
        grid(
          card(
            "Payment service",
            line("Bitcart API", v.backend ? "Connected" : "Unavailable") +
              line(
                "Database, Redis and coin services",
                v.ready ? "Ready" : "Check services",
              ) +
              line("Checked", stamp(v.checked)) +
              line("Network", network),
          ),
          card(
            "Webhook queue",
            line("Waiting for first attempt", v.pending - v.delayed) +
              line("Retrying", v.delayed),
          ),
        ) +
        chainReports(v);
    else
      dest.innerHTML =
        identityCards(v) +
        card(
          "Active sessions",
          v.sessions
            .map((x) =>
              line(
                x.current ? "This session" : "Other session",
                "Expires " + stamp(x.expires),
              ),
            )
            .join("") +
            (v.otp ? line("Recovery codes left", v.remaining) : "") +
            actionRow(button("revoke-sessions", "Sign out other sessions")),
        );
  } catch (e) {
    dest.textContent = e.message;
  }
}
// A passkey confirms an action in place of password and code. Without a name
// the action is the one of the form.
function proof(action = "") {
  const key = data.security.passkey && typeof PublicKeyCredential !== "undefined" && PublicKeyCredential.parseRequestOptionsFromJSON;
  if (data.platform && data.security.passkey && !data.security.otp)
    return key
      ? `<p class="hint" data-passkey-only="${action}">You confirm this with your passkey.</p>`
      : message("Passkey needed", "Continue in a browser that supports your passkey.", "warn");
  return (key ? `<button type="button" class="btn" data-do="prove-passkey" data-id="${action}">Confirm with passkey</button><p class="hint">Or use your password:</p>` : "") + passwordProof();
}
async function askPasskey(action) {
  const start = await api("passkey-proof", { for: action });
  const publicKey = PublicKeyCredential.parseRequestOptionsFromJSON(start.options.publicKey);
  const key = await navigator.credentials.get({ publicKey }).catch(() => {
    throw Error("The passkey was not confirmed. Try again.");
  });
  return { id: start.id, response: key.toJSON() };
}
// The other fields must be complete first. Then the form is sent as usual.
async function provePasskey(form, action) {
  const secrets = form.querySelectorAll("[name=current],[name=otp]");
  secrets.forEach((x) => (x.disabled = true));
  try {
    if (!form.reportValidity()) return;
    form.passkey = await askPasskey(action);
    if (form.isConnected) form.requestSubmit();
  } finally {
    secrets.forEach((x) => (x.disabled = false));
  }
}
function passwordProof() {
  return (
    field(
      data.security.password ? "Current password" : "Current access code",
      "current",
      "",
      'required type="password" autocomplete="current-password"',
    ) +
    (data.security.otp
      ? field(
          "Authenticator or recovery code",
          "otp",
          "",
          'required maxlength="16" autocomplete="one-time-code"',
        )
      : "")
  );
}
function exportRecords(rows) {
  const cell = (v) => {
    let value = String(v ?? "");
    if (/^[\s]*[=+@-]/.test(value) || /^[\r\n\t]/.test(value))
      value = "'" + value;
    return '"' + value.replaceAll('"', '""') + '"';
  };
  const keys = [
    "ID",
    "Order",
    "Store",
    "Created",
    "Status",
    "Amount",
    "Currency",
    "Paid",
    "Product",
    "Category",
    "Quantity",
    "Discount",
    "Exception",
    "TransactionIDs",
    "ManualRefund",
    "ManualAmount",
    "RefundTransaction",
  ];
  const csv = [
    keys.join(","),
    ...rows.map((x) =>
      keys
        .map((k) =>
          cell(
            k === "Created" && x[k]
              ? new Date(x[k] * 1000).toISOString()
              : k === "Product"
                ? x.Sale?.Items?.map(i => i.Quantity + " × " + i.Name + " (" + i.Total + ")").join(" | ") || x.Sale?.Name
                : k === "Category"
                  ? x.Sale?.Items?.map(i => i.Category).join(" | ") || x.Sale?.Category
                  : k === "Quantity"
                    ? x.Sale
                      ? x.Sale.Quantity || 1
                      : ""
                    : k === "Discount"
                      ? x.Sale?.Items?.map(i => i.Discount).join(" | ") || x.Sale?.Code
                      : k === "TransactionIDs"
                        ? x.Receipt?.Hashes
                        : k === "Status" && x.Refunded
                          ? "refunded"
                          : x[k],
          ),
        )
        .join(","),
    ),
  ].join("\r\n");
  const a = document.createElement("a");
  a.href = URL.createObjectURL(
    new Blob([csv], { type: "text/csv;charset=utf-8" }),
  );
  a.download = "11pay-invoices.csv";
  a.click();
  setTimeout(() => URL.revokeObjectURL(a.href), 1000);
}
async function workspaceAction(action, id) {
  if (action === "recovery-detail" && admin()) {
    recoveryDialog(id);
    return true;
  }
  if (action === "plan-review" && admin()) {
    const st = data.stores.find((x) => x.id === id);
    if (!st?.reviewInvoice) return true;
    if (!data.security.password) {
      toast("Set a password in Account before resolving a payment.");
      return true;
    }
    modal("Close subscription review", submit("plan-close",
      hidden("store", st.id) + hidden("invoice", st.reviewInvoice) +
      hidden("revision", st.subscription.revision) +
      line("Store", st.name) + line("Invoice", st.reviewInvoice) +
      message("Check the invoice first", "Closing the review allows another invoice. It grants no access and sends no funds.", "warn") +
      '<label class="row"><input class="check" type="checkbox" name="resolved" required> I resolved this payment with the merchant.</label>' +
      proof(), "Close without activation"));
    return true;
  }
  if (action === "plan-open" && data.plan) {
    const plan = data.plan;
    modal("One month of hosted 11Pay", submit("plan-invoice",
      hidden("revision", plan.revision) + hidden("store", account().id) +
      line("Store", account().name) + line("Total", plan.amount + " " + plan.currency) +
      message("Manual payment", "Creating this invoice does not transfer funds. Pay only after checking the store and amount."),
      plan.pending ? "Retry invoice" : "Create invoice"));
    return true;
  }
  if (action === "plan-check" && data.plan) {
    const scope = data;
    try {
      await api("plan-check", {revision: data.plan.revision});
    } finally {
      if (data === scope) await refresh();
    }
    return true;
  }
  if (action === "rotate-wallet") {
    startRotation(id);
    return true;
  }
  const titles = {
    password: data.security.password ? "Change password" : "Set password",
    "begin-factor": "Set up 2FA",
    "disable-factor": "Disable 2FA",
    "renew-recovery": "Replace recovery codes",
    "revoke-sessions": "Sign out other sessions",
    "api-key": "Issue payment API key",
    "revoke-key": "Revoke payment API key",
  };
  if (Object.hasOwn(titles, action)) {
    const notice =
      action === "password"
        ? message(
            "Your access code will stop working",
            "Use at least 12 characters. After saving, sign in with your username and new password.",
          ) +
          field(
            "New password",
            "new",
            "",
            'required minlength="12" maxlength="256" type="password" autocomplete="new-password"',
          ) +
          field(
            "Repeat password",
            "repeat",
            "",
            'required type="password" autocomplete="new-password"',
          )
        : action.endsWith("key")
          ? message(
              "Existing integrations",
              "This invalidates the current payment key. Update connected applications.",
              "warn",
            )
          : action === "begin-factor"
            ? ""
            : message(
                "Security change",
                "Confirm your credentials. All other sessions will be signed out.",
                "warn",
              );
    modal(titles[action], submit(action, proof() + notice, "Continue"));
    return true;
  }
  switch (action) {
    case "first-password":
      location.hash = "account";
      break;
    case "recheck":
      modal(
        "Recheck paid invoices",
        message(
          "Update " + recentPaid().length + " recent paid invoices",
          "11Pay will ask Bitcart for the latest status. Changes can trigger signed webhooks. Closing this dialog stops further checks.",
        ) +
          '<p id="recheck-progress" role="status"></p>' +
          button("run-recheck", "Check now", "btn primary"),
      );
      break;
    case "run-recheck":
      await recheckRecent();
      break;
    case "export":
    case "report-back":
    case "report-next":
      await reportAction(action);
      break;
    case "add-store":
      modal(
        "Create another store",
        submit(
          "add-store",
          field("Store name", "name", "", "required maxlength=100") +
            currencyPicker(),
          "Create store",
        ),
      );
      break;
    case "product": {
      const x = data.products?.find((v) => v.ID === id) || {};
      modal(
        id ? "Edit product" : "New product",
        submit(
          "product",
          hidden("id", id) +
            hidden("revision", x.Revision || "") +
            filePicker(x) +
            field("Product name", "name", x.Name, 'required maxlength="100"') +
            field(
              "Unit price · " + account().currency,
              "amount",
              x.Amount,
              'type="number" required step="0.01" min="0.01" max="999999999"',
            ) +
            field("Category", "category", x.Category, 'maxlength="60"') +
            field(
              "Total inventory · leave empty for unlimited",
              "capacity",
              x.Capacity ?? "",
              "type=number min=0 max=100000000 step=1",
            ) +
            message(
              (x.Allocated || 0) + " units allocated",
              "Enter total supply, including units already invoiced. Only expired invoices with zero paid release stock automatically.",
            ) +
            field(
              "Description",
              "description",
              x.Description,
              'maxlength="160"',
            ) +
            (id
              ? message(
                  "Existing buyer links",
                  "Saving this product invalidates its unclaimed links. Issued invoices keep their original terms.",
                ) +
                `<label class="row"><input name="archived" type="checkbox" class="check" ${x.Archived ? "checked" : ""}>Archive product</label>`
              : ""),
          "Save product",
        ),
      );
      break;
    }
    case "integration":
      modal(
        "Issue integration key",
        submit(
          action,
          field("Name", "name", "", "required maxlength=60") +
            '<label>Access<select name="scope"><option value="read">Read store and invoices</option><option value="invoice">Read and create invoices</option><option value="panel">Invoices and all store webhooks</option></select></label>' +
            field(
              "Days until expiration",
              "days",
              "90",
              "type=number required min=1 max=365 step=1",
            ) +
            proof(),
          "Issue key",
        ),
      );
      break;
    case "remove-integration":
      modal(
        "Revoke integration key",
        submit(
          action,
          hidden("id", id) +
            message(
              "Stop access",
              [...data.integrations, ...(data.connections || [])].find(
                (v) => v.id === id,
              ).name + " will lose API access immediately.",
            ) +
            proof(),
          "Revoke key",
        ),
      );
      break;
    case "cancel-offer":
      modal(
        "Revoke buyer link",
        submit(
          "cancel-offer",
          hidden("id", id) +
            message(
              "Revoke access",
              "This prevents new orders through the link. Existing invoices remain payable.",
            ),
          "Revoke link",
        ),
      );
      break;
    case "offer": {
      const x = data.products.find((v) => v.ID === id);
      modal(
        "Private buyer link",
        submit(
          "offer",
          line("Product", x.Name) +
            line("Unit price", x.Amount + " " + account().currency) +
            hidden("product", x.ID) +
            hidden("revision", x.Revision || "") +
            field(
              "Quantity",
              "quantity",
              "1",
              "type=number min=1 required step=1 max=" +
                Math.min(
                  999,
                  x.Capacity == null ? 999 : x.Capacity - x.Allocated,
                ),
            ) +
            message(
              "One order per link",
              "The buyer can apply a discount before creating the invoice. Stock is checked on confirmation. The link expires in 24 hours.",
            ),
          "Create link",
        ),
      );
      break;
    }
    case "sell":
      sellProduct(data.products.find((x) => x.ID === id));
      break;
    case "discount":
      editDiscount(id);
      break;
    case "delivery-settings":
      deliverySettings();
      break;
    case "edit-rates":
      editRates(id);
      break;
    case "register-app":
    case "delete-app":
    case "deny-app":
    case "approve-app":
      applicationDialog(action, id);
      break;
    case "remove-file":
      modal(
        "Remove unused file",
        submit(
          "remove-file",
          hidden("id", id) +
            message(
              "Permanent removal",
              "Only files without a product or invoice can be removed.",
            ),
          "Remove file",
        ),
      );
      break;
    case "file-link":
    case "revoke-download":
      await fileAction(action, id);
      break;
    case "show-code":
      openRegister(id);
      break;
    case "preview-template":
      await previewTemplate(id);
      break;
    case "smtp-check":
      await api("smtp-check");
      toast("SMTP connection verified. No email was sent.");
      break;
    case "draft": {
      const v = selected;
      const fields = {
        order: v.order_id,
        amount: v.amount,
        currency: v.currency,
        store: account().name,
        link: v.checkout_url,
      };
      const expand = (t) =>
        t.replace(
          /\{(order|amount|currency|store|link)\}/g,
          (_, k) => fields[k],
        );
      const drafts = data.templates.map(
        (t) => expand(t.Subject) + "\n\n" + expand(t.Text),
      );
      modal(
        "Message draft",
        `<label>Template<select id="kind">${data.templates.map((t, i) => `<option value="${i}">${esc(t.Kind)}</option>`).join("")}</select></label><textarea id="draft" rows="8" readonly>${esc(drafts[0])}</textarea>${button("copy-draft", "Copy draft")}`,
      );
      $("#kind").onchange = (e) => {
        $("#draft").value = drafts[e.target.value];
      };
      break;
    }
    case "copy-draft":
      await navigator.clipboard.writeText($("#draft").value);
      toast("Draft copied");
      break;
    case "confirm-revoke-claim":
      modal(
        "Revoke refund request",
        message(
          "Remove destination",
          "This invalidates the link and removes the saved receiving address from the current request.",
        ) + button("claim-revoke", "Revoke & clear", "btn", id),
      );
      break;
    case "claim-link":
    case "claim-revoke": {
      const scope = data;
      const result = await api(action, { invoice: id });
      if (scope !== data || root.inert || !dialog.open) return true;
      if (action === "claim-link")
        modal(
          "Private refund request",
          message(
            "Shown once",
            "Share directly with the buyer. This link expires in 24 hours and replaces earlier links.",
          ) +
            '<textarea aria-label="Refund link" readonly rows="4">' +
            esc(result.link) +
            "</textarea>" +
            button("copy-invite", "Copy link", "btn primary"),
        );
      else {
        dialog.close();
        toast("Link revoked. Saved destination removed.");
      }
      break;
    }
    case "refund": {
      const x = data.refunds?.find((v) => v.Invoice === id);
      const scope = data;
      const claim =
        x && !x.Transaction ? await api("claim-view", { invoice: id }) : null;
      if (scope !== data || root.inert) return true;
      if (claim?.closed) {
        modal(
          "Refund unavailable",
          message(
            "Check payment status",
            "This payment is no longer eligible for this refund.",
          ) +
            (claim.open
              ? button("confirm-revoke-claim", "Revoke & clear", "link", id)
              : ""),
        );
        return true;
      }
      const request = !claim
        ? ""
        : (claim.address
            ? message(
                "Verify with the buyer",
                "Independently confirm the address, network and amount before sending from your wallet. A private link does not prove buyer identity.",
                "warn",
              ) +
              '<code class="secret">' +
              esc(claim.address) +
              "</code>"
            : button(
                "claim-link",
                claim.open ? "Replace private link" : "Request address",
                "btn",
                id,
              )) +
          (claim.open || claim.address
            ? button("confirm-revoke-claim", "Revoke & clear", "link", id)
            : "");
      const info = hidden("invoice", id) + line("Invoice", id);
      modal(
        "Manual refund",
        alertText() +
          (x
            ? info +
              line("Requested", stamp(x.Requested)) +
              line("Value", x.Amount + " " + x.Currency) +
              line("Network", x.Coin) +
              line("Reason", x.Reason || "—") +
              request +
              (x.Transaction
                ? line("Reported transaction", x.Transaction)
                : submit(
                    "refund",
                    hidden("invoice", id) +
                      field(
                        "Transaction ID after sending",
                        "transaction",
                        "",
                        'required pattern="[a-fA-F0-9]{64}"',
                      ),
                    "Record transfer",
                  ))
            : submit(
                "refund",
                info +
                  field(
                    "Value · " + selected.currency,
                    "amount",
                    selected.amount,
                    'required type="number" step="0.01" min="0.01"',
                  ) +
                  (["BTC", "LTC"].includes(selected.coin)
                    ? line("Refund network", selected.coin) +
                      hidden("coin", selected.coin)
                    : '<label>Refund network<select name="coin" required><option value="">Select payment network</option><option>BTC</option><option>LTC</option></select></label>') +
                  field("Reason", "reason", "", "maxlength=240"),
                "Save refund request",
              )),
      );
      break;
    }
    case "remove-smtp":
      modal(
        "Disconnect email",
        submit("smtp", hidden("remove", "yes"), "Remove SMTP settings"),
      );
      break;
    case "webhook":
      modal(
        "Add endpoint",
        submit(
          "webhook",
          message(
            "Payment updates",
            "Only the payment ID and event type are delivered. Check the signature and retrieve the invoice separately.",
          ) +
            field("HTTPS URL", "url", "", "type=url required") +
            paymentRouting(),
          "Create endpoint",
        ),
      );
      break;
    case "remove-hook":
      modal(
        "Stop webhook delivery",
        submit("remove-hook", hidden("id", id), "Remove endpoint"),
      );
      break;
    case "retry-hook": {
      const [invoice, hook] = id.split("/");
      modal(
        "Retry notification",
        submit(
          action,
          hidden("invoice", invoice) +
            hidden("hook", hook) +
            line("Invoice", invoice),
          "Schedule retry",
        ),
      );
      break;
    }
    default:
      return false;
  }
  return true;
}
async function workspaceSubmit(action, body, f, currentForm) {
  if (action === "plan-close") {
    await api(action, {...body, revision: Number(body.revision), resolved: body.resolved === "on"});
    if (currentForm()) {
      dialog.close();
      await refresh();
    }
    return true;
  }
  if (action === "plan-invoice") {
    if (!data.plan || body.store !== account().id || Number(body.revision) !== data.plan.revision)
      throw Error("The selected store or plan changed. Reopen the form.");
    let failure;
    try {
      await api(action, {revision: data.plan.revision});
    } catch (e) {
      failure = e;
    }
    if (currentForm()) {
      dialog.close();
      try {
        await refresh();
      } catch (e) {
        failure ||= e;
      }
      if (failure && data && account()?.id === body.store) toast(failure.message);
    }
    return true;
  }
  if (["wallet-preview", "replace-wallet", "recover-wallet"].includes(action)) {
    await rotationSubmit(action, body, currentForm);
    return true;
  }
  if (["register-app", "delete-app", "approve-app", "deny-app"].includes(action)) {
    await applicationSubmit(action, body, currentForm);
    return true;
  }
  if (action === "upload") {
    const file = f.elements.asset.files[0];
    if (!file || !file.size || file.size > 2 * 1024 * 1024)
      throw Error("Choose a file up to 2 MiB.");
    const body64 = await new Promise((resolve, reject) => {
      const reader = new FileReader();
      reader.onload = () => resolve(reader.result.split(",")[1]);
      reader.onerror = () => reject(Error("Could not read the file."));
      reader.readAsDataURL(file);
    });
    if (!currentForm()) return true;
    await api(action, { name: file.name, body: body64 });
    if (currentForm()) {
      toast("File uploaded");
      await refresh();
    }
    return true;
  }
  if (action.startsWith("template-")) action = "save-template";
  if (action === "buyer-preferences") {
    for (const k of ["Invoice", "Receipt", "Refund"])
      body[k] = body[k] === "on";
  }
  if (action === "offer" || action === "cancel-offer") {
    if (action === "offer") body.quantity = Number(body.quantity);
    const result = await api(action, body);
    if (!currentForm()) return true;
    if (action === "offer")
      modal(
        "Private buyer link",
        message(
          "Shown once",
          "Share this link privately. Revoke unused links in Payment links.",
        ) +
          '<textarea readonly rows="4" aria-label="Buyer link">' +
          esc(result.link) +
          "</textarea>" +
          button("copy-invite", "Copy link", "btn primary"),
      );
    else dialog.close();
    await refresh();
    return true;
  }
  if (action === "report") {
    await showReport(body);
    return true;
  }
  if (
    ![
      "password",
      "begin-factor",
      "confirm-factor",
      "disable-factor",
      "renew-recovery",
      "revoke-sessions",
      "settings",
      "add-store",
      "product",
      "discount",
      "refund",
      "webhook",
      "remove-hook",
      "retry-hook",
      "api-key",
      "revoke-key",
      "integration",
      "remove-integration",
      "buyer-preferences",
      "rate-sources",
      "save-template",
      "remove-file",
      "smtp",
    ].includes(action)
  )
    return false;
  if (action === "password") {
    if (body.new !== body.repeat) throw Error("Passwords do not match.");
    delete body.repeat;
  }
  if (action === "discount") {
    body.percent = Number(body.percent);
    body.disabled = !!body.disabled;
    if (!body.code) throw Error("Choose a code.");
    if (
      !f.elements.code.readOnly &&
      data.discounts?.some((x) => x.Code === body.code.trim().toUpperCase())
    )
      throw Error("This discount already exists. Open it to edit.");
  }
  if (action === "integration") body.days = Number(body.days);
  if (action === "product") {
    body.capacity = body.capacity === "" ? null : Number(body.capacity);
    body.archived = !!body.archived;
    body.amount = Number(body.amount).toFixed(2);
  }
  if (action === "settings") {
    body.dark = !!body.dark;
    body.confirmations = Number(body.confirmations);
    body.hideFee = !!body.hideFee;
    body.stayOnCheckout = !!body.stayOnCheckout;
    body.expiration = Number(body.expiration);
  }
  if (action === "smtp") {
    body.remove = !!body.remove;
    if (!body.remove) body.port = Number(body.port);
  }
  const result = await api(action, body);
  if (!currentForm()) return true;
  if (action === "begin-factor") {
    modal(
      "Scan with your authenticator",
      submit(
        "confirm-factor",
        `<img class="qr" alt="Authenticator enrollment" src="data:image/png;base64,${esc(result.qr)}"><details><summary>Enter setup key manually</summary><code class="secret">${esc(result.secret)}</code></details>` +
          field(
            "Six-digit code",
            "otp",
            "",
            "required inputmode=numeric autocomplete=one-time-code maxlength=6",
          ),
        "Verify and enable",
      ),
    );
    return true;
  }
  if (result?.recovery || result?.secret || result?.key) {
    const recovery = !!result.recovery;
    modal(
      recovery ? "Save recovery codes" : "Save your key",
      message(
        "Shown once",
        recovery
          ? "Keep each single-use code in a safe place. Previous recovery codes are invalid."
          : "Store this credential securely. It will not be shown again.",
        "warn",
      ) +
        `<pre class="secret">${esc(recovery ? result.recovery.join("\n") : result.secret || result.key)}</pre>` +
        button("dismiss", "Done", "btn primary"),
    );
  } else {
    dialog.close();
    toast(action === "password" ? "Password updated" : "Saved");
  }
  if (action === "add-store") {
    await switchStore(result.id);
    location.hash = "overview";
    return true;
  }
  await refresh();
  return true;
}

async function switchStore(id) {
  if (root.inert) return;
  root.inert = true;
  dialog.close();
  const generation = ++version;
  try {
    const next = await api("overview", {}, id);
    if (generation !== version || next.stores[0]?.id !== id)
      throw Error("Store selection expired.");
    till = null;
    activeStore = id;
    data = next;
    filter = query = storeFilter = "";
    current = 1;
    selected = null;
    render();
  } finally {
    root.inert = false;
  }
}
document.addEventListener("change", async (e) => {
  if (e.target.id !== "choose-store") return;
  try {
    await switchStore(e.target.value);
  } catch (err) {
    render();
    error(err);
  }
});
