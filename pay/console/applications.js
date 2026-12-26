"use strict";

// A request lives only in the initiating tab. The server verifies every field
// again at approval and supplies the only allowed return address.
let pendingAuthorization = (() => {
  const prefix = "#authorize=";
  if (!location.hash.startsWith(prefix)) return null;
  const raw = location.hash.slice(prefix.length);
  history.replaceState(null, "", "/console/#applications");
  const q = new URLSearchParams(raw);
  return {
    raw,
    id: q.get("client_id"),
    scope: q.get("scope"),
    redirect: q.get("redirect_uri"),
  };
})();
function requestedAccess(a) {
  const req = pendingAuthorization;
  return a.redirect &&
    req &&
    req.id === a.id &&
    req.redirect === a.redirect &&
    (req.scope === "read" || (req.scope === "invoice" && a.scope === "invoice"))
    ? req
    : null;
}
const callbackLine = (url) =>
  '<div class="between line callback-line"><span class="muted">Return to</span><strong>' +
  esc(url) +
  "</strong></div>";

function requestCard(enabled, choices) {
  if (!pendingAuthorization) return "";
  const a = data.apps.find(requestedAccess);
  if (!a || !data.appEnabled)
    return message(
      "Connection unavailable",
      "Restart the connection from the application.",
      "warn",
    );
  const connected = !choices.includes(a);
  return card(
    "Connection request",
    line("Application", a.name) +
      callbackLine(a.redirect) +
      line("Store", account().name) +
      line("Requested permission", appScope(pendingAuthorization.scope)) +
      (connected
        ? message(
            "Already connected",
            "Revoke the existing connection below before approving a new one.",
          )
        : account().paused
          ? message("Store paused", "Select an active store to grant access.")
          : "") +
      actionRow(
        enabled && !connected && !account().paused
          ? button("approve-app", "Review access", "btn primary", a.id)
          : "",
        button("deny-app", "Decline", "btn", a.id),
      ),
  );
}

const appScope = (scope) =>
  scope === "invoice" ? "Read and create invoices" : "Read only";
function accessOptions(maximum) {
  return (
    '<label>Permission<select name="scope"><option value="read">Read only</option>' +
    (maximum === "invoice"
      ? '<option value="invoice">Read and create invoices</option>'
      : "") +
    "</select></label>"
  );
}
function applicationPage() {
  const enabled = data.appEnabled && data.security.password;
  const head = !data.appEnabled
    ? message(
        "Connections disabled",
        "Existing authorizations can still be revoked.",
      )
    : !data.security.password
      ? message(
          "Set a password first",
          "Open Account and set a password before managing applications.",
        )
      : "";
  if (admin())
    return (
      head +
      card(
        "Application registry",
        message(
          "Verify the publisher",
          "Check domain ownership before registration. A store owner must approve access separately.",
        ) +
          (enabled
            ? button(
                "register-app",
                icon("plus") + " Register application",
                "btn primary",
              )
            : ""),
      ) +
      list(
        [
          "Application",
          "Website or callback",
          "Maximum permission",
          "Registered",
          "",
        ],
        data.apps.map((a) => [
          esc(a.name),
          esc(a.redirect || a.site),
          appScope(a.scope),
          stamp(a.created),
          data.security.password
            ? button("delete-app", "Remove", "link", a.id)
            : "",
        ]),
        "No registered applications.",
      )
    );
  const connected = data.connections;
  const choices = data.apps.filter(
    (a) => !connected.some((v) => v.client === a.id && v.state !== "Expired"),
  );
  return (
    head +
    requestCard(enabled, choices) +
    card(
      "Access to " + account().name,
      list(
        ["Application", "Permission", "Status", "Expires", ""],
        connected.map((v) => [
          esc(v.name) + "<small>" + esc(v.site) + "</small>",
          appScope(v.scope),
          pill(v.state),
          stamp(v.expires),
          data.security.password
            ? button("remove-integration", "Revoke", "link", v.id)
            : "",
        ]),
        "No applications have access to this store.",
      ),
    ) +
    card(
      "Available applications",
      message(
        "Choose what to share",
        "Read access includes store details and the status of invoices by ID. Applications cannot change wallets, issue refunds, or manage webhooks.",
      ) +
        list(
          ["Application", "Website", "Maximum permission", ""],
          choices
            .filter((a) => !requestedAccess(a))
            .map((a) => [
              esc(a.name),
              esc(a.site),
              appScope(a.scope),
              a.redirect
                ? "Start from the app"
                : enabled && !account().paused
                  ? button("approve-app", "Review access", "btn", a.id)
                  : "",
            ]),
          "No other applications are available.",
        ),
    )
  );
}

function applicationDialog(action, id) {
  const app = data.apps.find((v) => v.id === id);
  if (action === "register-app") {
    modal(
      "Register application",
      submit(
        action,
        field("Application name", "name", "", "required maxlength=60") +
          field(
            "Verified website",
            "site",
            "",
            'required type="url" placeholder="https://billing.example.com"',
          ) +
          field(
            "OAuth callback URL (optional)",
            "redirect",
            "",
            'type="url" maxlength="512" placeholder="https://billing.example.com/oauth/callback"',
          ) +
          message(
            "Connection method",
            "Use a fixed path on the verified website for OAuth with PKCE. Leave blank for manual codes.",
          ) +
          accessOptions("invoice") +
          proof(),
        "Register",
      ),
    );
    return;
  }
  if (!app) return;
  const summary =
    hidden("id", app.id) +
    line("Application", app.name) +
    line("Website", app.site);
  if (action === "delete-app") {
    modal(
      "Remove application",
      submit(
        action,
        summary +
          message(
            "All stores",
            "All access and unused codes for this application will stop working. Registering it again requires new approvals.",
            "warn",
          ) +
          proof(),
        "Remove and revoke",
      ),
    );
    return;
  }
  const req = requestedAccess(app);
  if (app.redirect && !req) return;
  if (action === "deny-app") {
    if (!req) return;
    modal(
      "Decline access",
      submit(
        action,
        summary +
          hidden("store", account().id) +
          hidden("scope", req.scope) +
          callbackLine(app.redirect) +
          message("No new access", "Existing connections will not change."),
        "Decline and return",
      ),
    );
    return;
  }
  modal(
    "Review access",
    submit(
      action,
      summary +
        hidden("store", account().id) +
        line("Store", account().name) +
        (req
          ? callbackLine(app.redirect) +
            hidden("scope", req.scope) +
            line("Permission", appScope(req.scope))
          : accessOptions(app.scope)) +
        field(
          "Access duration in days",
          "days",
          "30",
          "type=number required min=1 max=90 step=1",
        ) +
        message(
          "Read access",
          "The application can view store details, order references, payment status and checkout links for invoices by ID.",
        ) +
        ((req?.scope || app.scope) === "invoice"
          ? message(
              "Invoice creation",
              req
                ? "The application can create invoices for this store."
                : "If selected, the application can also create invoices on behalf of this store.",
            )
          : "") +
        proof(),
      req ? "Approve and return" : "Approve and get code",
    ),
  );
}
async function applicationSubmit(action, body, currentForm) {
  if (action === "approve-app") body.days = Number(body.days);
  const app = data.apps.find((a) => a.id === body.id);
  const redirect =
    app?.redirect && (action === "approve-app" || action === "deny-app");
  if (redirect) body.request = requestedAccess(app)?.raw;
  const result = await api(action, body);
  if (!currentForm()) return;
  if (redirect) {
    if (!result.redirect?.startsWith(app.redirect + "?"))
      throw new Error("Invalid callback.");
    location.replace(result.redirect);
    return;
  }
  if (action === "delete-app") {
    dialog.close();
    toast("Application removed");
  } else {
    const register = action === "register-app";
    modal(
      register ? "Application credential" : "Connect application",
      message(
        register ? "Shown once" : "Use before " + stamp(result.deadline),
        register
          ? "Provide this credential only to the verified application operator through a secure channel. Keep it on the server."
          : "Enter this code only at " +
              result.site +
              ". Never send it in chat or email. Each code works once.",
        "warn",
      ) +
        (register ? line("Client ID", result.id) : "") +
        "<label>" +
        (register ? "Server credential" : "Connection code") +
        '<textarea readonly autocomplete="off" spellcheck="false">' +
        esc(result.credential || result.code) +
        "</textarea></label>" +
        actionRow(
          button("copy-invite", "Copy", "btn"),
          button("dismiss", "Done", "btn primary"),
        ),
    );
  }
  await refresh();
}
