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
      "Review the latest invoices by currency and export the records.",
    ],
    ...(admin()
      ? {
          system: [
            "System health",
            "pulse",
            "Check the Bitcart connection and webhook queue.",
          ],
          mailboxes: [
            "Email services",
            "mail",
            "Review which stores have configured an SMTP server.",
          ],
          backups: [
            "Backups",
            "data",
            "Check the last recorded backup and restore procedure.",
          ],
          rules: [
            "Rules",
            "gear",
            "Review deployment policies and access boundaries.",
          ],
        }
      : {
          settings: [
            "Store settings",
            "store",
            "Set your store identity, checkout appearance and support details.",
          ],
          wallets: ["Wallets", "wallet", "Manage receiving wallets."],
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
            "Prepare messages to copy and send yourself.",
          ],
        }),
    alerts: ["Alerts", "bell", "Review issues that need attention."],
    deliveries: [
      "Webhook deliveries",
      "chain",
      "Follow payment notifications and inspect response codes.",
    ],
    activity: ["Activity", "pulse", "Recent actions and webhook attempts."],
    ...accountPage,
  };
}
function navGroup(k) {
  const label = {
    system: "Operations",
    settings: "Configuration",
    alerts: "Monitoring",
  }[k];
  return label ? `<div class="eyebrow group">${label}</div>` : "";
}
function storePicker() {
  if (!data.managed || data.managed.length < 2) return "";
  return `<select id="choose-store" aria-label="Active store">${data.managed.map((x) => `<option value="${esc(x.id)}" ${account().id === x.id ? "selected" : ""}>${esc(x.name)} · ${esc(x.currency)}</option>`).join("")}</select>`;
}
function pageActions(k) {
  if (k === "discounts" && !account().paused)
    return button("discount", icon("plus") + " New discount", "btn primary");
  if (k === "rates" || k === "wallets")
    return button("sync", icon("sync") + " Refresh", "btn");
  if (k === "products")
    return button("product", icon("plus") + " New product", "btn primary");
  if (k === "settings" && data.canAdd)
    return button("add-store", "Add store", "btn primary");
  if (k === "reports" && data.invoices.length)
    return actionRow(
      recentPaid().length ? button("recheck", "Recheck paid") : "",
      button("export", "Export CSV", "btn primary"),
    );
  if (k === "system") return button("sync", "Check now", "btn primary");
  return "";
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
const stamp = (v) => new Date(v).toLocaleString("en-GB");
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
function workspacePage(k) {
  const st = account(),
    cfg = data.settings || {},
    rows = data.invoices;
  switch (k) {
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
              line("Role", admin() ? "Administrator" : "Merchant") +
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
        ) + '<div id="sessions" role="status">Checking sessions…</div>'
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
      return (
        list(
          ["Username", "Role", "Assigned store", "Login", "2FA"],
          data.users.map((u) => [
            esc(u.name),
            esc(u.role),
            esc(u.store ? nameFor(u.store) || u.store : "All stores"),
            esc(u.password ? "Password" : "Access code"),
            pill(u.otp ? "active" : "off"),
          ]),
        ) +
        message(
          "Managed access",
          "Accounts are provisioned on the server. Public registration is closed.",
        )
      );
    case "links":
      return list(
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
      );
    case "products":
      return list(
        ["Product", "Price", "Status", ""],
        (data.products || []).map((x) => [
          esc(x.Name),
          esc(x.Amount + " " + st.currency),
          pill(x.Archived ? "archived" : "active"),
          actionRow(
            button("product", "Edit", "link", x.ID),
            x.Archived || st.paused || !st.wallets.length
              ? ""
              : button("sell", "New invoice", "btn", x.ID),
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
    case "reports": {
      const groups = new Map();
      for (const x of rows) {
        if (!groups.has(x.Currency))
          groups.set(x.Currency, { count: 0, total: 0n, paid: 0, open: 0 });
        const v = groups.get(x.Currency);
        v.count++;
        if (x.Status === "paid") {
          v.paid++;
          const [whole, part = ""] = x.Amount.split(".");
          if (/^\d+$/.test(whole))
            v.total += BigInt(whole + part.padEnd(2, "0").slice(0, 2));
        }
        if (["pending", "confirming"].includes(x.Status)) v.open++;
      }
      return (
        list(
          ["Currency", "Invoices", "Open", "Paid", "Paid invoice value"],
          [...groups].map(([unit, g]) => [
            esc(unit),
            g.count,
            g.open,
            g.paid,
            esc(
              String(g.total / 100n) +
                "." +
                String(g.total % 100n).padStart(2, "0"),
            ),
          ]),
        ) +
        message(
          "Invoice totals",
          "Latest 500 invoices. Totals exclude known Bitcart refunds, but include manual refund records and do not deduct fees. Recheck the 10 latest paid invoices or open an individual invoice to update its status.",
        )
      );
    }
    case "settings":
      return grid(
        card(
          "Store profile",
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
              field(
                "Logo URL",
                "logo",
                cfg.Logo,
                'type="url" placeholder="https://"',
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
              `<label class="row"><input name="dark" type="checkbox" class="check" ${cfg.Dark ? "checked" : ""}>Dark checkout theme</label>`,
            "Save checkout settings",
          ),
        ),
      );
    case "email": {
      const hosts = data.smtpHosts || [];
      return grid(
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
      );
    }
    case "templates":
      return (
        grid(
          ...data.templates.map((x) =>
            card(
              x.Kind,
              submit(
                "save-template",
                hidden("kind", x.Kind) +
                  field("Subject", "subject", x.Subject, 'maxlength="150"') +
                  `<label>Message<textarea name="text" maxlength="3000" required>${esc(x.Text)}</textarea></label>`,
                "Save draft",
              ),
            ),
          ),
        ) +
        message(
          "Message fields",
          "Use {store}, {order}, {amount}, {currency} and {link}. Open an invoice to copy the draft. No email is sent automatically.",
        )
      );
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
                  button("remove-hook", "Remove endpoint", "link", h.id),
              )
              .join("") +
              actionRow(button("webhook", "Add endpoint", "btn primary")),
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
      return (
        card(
          "Last operator check",
          data.backup?.created
            ? line("Archive checked", stamp(data.backup.created)) +
                line(
                  "Restore verified",
                  data.backup.restored
                    ? stamp(data.backup.restored)
                    : "Pending",
                ) +
                line("Scope", "Local snapshot · no off-site copy verified")
            : message(
                "No recorded backup",
                "Ask the operator to verify a recent archive and a restore.",
              ),
        ) +
        grid(
          card(
            "Backup scope",
            line("Payment records", "Bitcart PostgreSQL") +
              line("Store settings", "11Pay journal") +
              line("Account security", "Journal and service secrets") +
              line("Proxy rules", "Separate deployment files"),
          ),
          card(
            "Restore checklist",
            "<p>Use the server backup utility. Keep encrypted copies off the payment host. Restore first into a network-isolated environment, then compare records and verify console access.</p>" +
              message(
                "Server access required",
                "The browser cannot start a backup or download secrets.",
              ),
          ),
        )
      );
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
async function loadWorkspace(k) {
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
            line("Waiting", v.pending) + line("Retrying", v.delayed),
          ),
        ) +
        message(
          "Health scope",
          "This check uses authenticated Bitcart access. Verify blockchain sync separately.",
        );
    else
      dest.innerHTML = card(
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
function proof() {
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
function exportRecords() {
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
    "Discount",
    "Exception",
    "TransactionIDs",
  ];
  const csv = [
    keys.join(","),
    ...data.invoices.map((x) =>
      keys
        .map((k) =>
          cell(
            k === "Created" && x[k]
              ? new Date(x[k] * 1000).toISOString()
              : k === "Product"
                ? x.Sale?.Name
                : k === "Discount"
                  ? x.Sale?.Code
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
      exportRecords();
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
            field("Product name", "name", x.Name, 'required maxlength="100"') +
            field(
              "Price · " + account().currency,
              "amount",
              x.Amount,
              'type="number" required step="0.01" min="0.01" max="999999999"',
            ) +
            field(
              "Description",
              "description",
              x.Description,
              'maxlength="160"',
            ) +
            (id
              ? `<label class="row"><input name="archived" type="checkbox" class="check" ${x.Archived ? "checked" : ""}>Archive product</label>`
              : ""),
          "Save product",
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
    case "refund": {
      const x = data.refunds?.find((v) => v.Invoice === id);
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
                  '<label>Refund network<select name="coin"><option>BTC</option><option>LTC</option></select></label>' +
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
          ) + field("HTTPS URL", "url", "", "type=url required"),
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
      "save-template",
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
  if (action === "product") {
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
