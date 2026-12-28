"use strict";

function customerField() {
  const rules = data.delivery;
  if (
    !data.canDeliver ||
    !rules ||
    !(rules.Invoice || rules.Receipt || rules.Refund)
  )
    return "";
  return (
    field(
      "Buyer email · optional",
      "email",
      "",
      "type=email maxlength=254 autocomplete=off",
    ) +
    '<span class="muted">Enter an address only if the buyer wants email for this order. Leave empty to skip delivery.</span>'
  );
}

function deliveryPanel() {
  const v = data.delivery,
    rows = data.mailHistory || [];
  const events = ["Invoice", "Receipt", "Refund"].filter((name) => v[name]);
  return (
    card(
      "Buyer email",
      line(
        "Automatic messages",
        data.canDeliver && events.length ? events.join(", ") : "Off",
      ) +
        message(
          "New orders only",
          "Add the buyer’s email when creating an invoice. Receipts follow confirmed payment. Refund notices follow a manually recorded transfer.",
        ) +
        (data.security.password && (data.canDeliver || events.length)
          ? button("delivery-settings", "Manage delivery", "btn primary")
          : message(
              "Delivery unavailable",
              data.security.password
                ? "Enable buyer mail on the server and connect an approved SMTP host."
                : "Set a password in Account first.",
            )),
    ) +
    card(
      "Recent deliveries",
      list(
        [
          "Invoice",
          "Message",
          "Status",
          "Attempts",
          "Last update",
          "Next attempt",
        ],
        rows.map((r) => [
          button("invoice", esc(r.Invoice), "link", r.Invoice),
          esc(r.Kind),
          pill(r.State),
          r.Attempts,
          stamp(r.Updated),
          r.State === "Retry" ? stamp(r.Next) : "—",
        ]),
        "No buyer mail attempts yet.",
      ) +
        message(
          "Delivery status",
          "Accepted means the mail server accepted the message. For Check delivery, inspect the seller’s SMTP log before sending another copy.",
        ),
    )
  );
}

function deliverySettings() {
  const v = data.delivery;
  const labels = {
    Invoice: "Invoice and checkout link",
    Receipt: "Payment receipt",
    Refund: "Manual refund confirmation",
  };
  modal(
    "Buyer email",
    submit(
      "buyer-preferences",
      hidden("generation", v.Generation) +
        Object.keys(labels)
          .map(
            (k) =>
              '<label class="check"><input type="checkbox" name="' +
              k +
              '" ' +
              (v[k] ? "checked" : "") +
              ">" +
              labels[k] +
              "</label>",
          )
          .join("") +
        message(
          "Confirm delivery settings",
          "Saving stops future messages for earlier invoices. Leave all three unchecked to disable delivery. Changing SMTP details also turns delivery off.",
        ) +
        proof(),
      "Save preferences",
    ),
  );
}

function templatePage() {
  const v = data.delivery;
  return (
    message(
      "Template fields",
      "Use {store}, {order}, {amount}, {currency} and {link}. The preview uses sample data. Active messages use the saved text when sent.",
    ) +
    grid(
      ...data.templates.map((x) =>
        card(
          x.Kind,
          line(
            "Automatic delivery",
            data.canDeliver && v[x.Kind] ? "On" : "Off",
          ) +
            submit(
              "template-" + x.Kind,
              hidden("kind", x.Kind) +
                field(
                  "Subject",
                  "subject",
                  x.Subject,
                  "required maxlength=150",
                ) +
                '<label>Message<textarea name="text" maxlength="3000" required>' +
                esc(x.Text) +
                "</textarea></label>",
              "Save template",
              button("preview-template", "Preview", "btn", x.Kind),
            ),
        ),
      ),
    )
  );
}
async function previewTemplate(kind) {
  const f = document.getElementById("template-" + kind);
  if (!f.reportValidity()) return;
  const v = await api("preview-template", Object.fromEntries(new FormData(f)));
  if (!f.isConnected) return;
  modal(
    kind + " preview",
    line("Subject", v.Subject) +
      '<pre class="secret">' +
      esc(v.Text) +
      "</pre>" +
      message("Sample data", "This preview did not send an email."),
  );
}
