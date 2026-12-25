"use strict";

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
        ["Application", "Website", "Maximum permission", "Registered", ""],
        data.apps.map((a) => [
          esc(a.name),
          esc(a.site),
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
          choices.map((a) => [
            esc(a.name),
            esc(a.site),
            appScope(a.scope),
            enabled && !account().paused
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
  modal(
    "Review access",
    submit(
      action,
      summary +
        hidden("store", account().id) +
        line("Store", account().name) +
        accessOptions(app.scope) +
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
        (app.scope === "invoice"
          ? message(
              "Invoice creation",
              "If selected, the application can also create invoices on behalf of this store.",
            )
          : "") +
        proof(),
      "Approve and get code",
    ),
  );
}
async function applicationSubmit(action, body, currentForm) {
  if (action === "approve-app") body.days = Number(body.days);
  const result = await api(action, body);
  if (!currentForm()) return;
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
