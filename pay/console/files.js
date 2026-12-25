"use strict";
function filePage(st) {
  const files = data.files || [];
  const used = files.reduce((sum, a) => sum + a.Bytes, 0);
  return (
    grid(
      card(
        "Upload a file",
        st.paused
          ? "Store paused"
          : submit(
              "upload",
              '<label>PDF, PNG or JPEG · up to 2 MiB<input name="asset" type="file" required accept=".pdf,.png,.jpeg,.jpg"></label>' +
                message(
                  "For trusted content only",
                  "Use a short file name with letters, numbers, spaces, hyphens or underscores. Never upload keys, credentials or buyer data.",
                ),
              "Upload",
            ),
      ),
      card(
        "Storage",
        line("Files", files.length + " of 64") +
          line("Used", (used / 1048576).toFixed(2) + " of 32 MiB") +
          message(
            "Deliver after payment",
            "Attach a file in Products. Open the paid invoice to create a private link. Each link works once for 24 hours.",
          ),
      ),
    ) +
    list(
      ["File", "Size", "Added", ""],
      files.map((a) => [
        esc(a.Name),
        Math.ceil(a.Bytes / 1024) + " KiB",
        stamp(a.Added),
        st.paused ? "" : button("remove-file", "Remove", "link", a.ID),
      ]),
      "No files yet.",
    )
  );
}
function filePicker(x) {
  if (!data.digital) return x.File ? hidden("file", x.File) : "";
  return (
    '<label>Digital file<select name="file"><option value="">No file</option>' +
    (data.files || [])
      .map(
        (a) =>
          `<option value="${esc(a.ID)}" ${x.File === a.ID ? "selected" : ""}>${esc(a.Name)} · ${esc(stamp(a.Added))}</option>`,
      )
      .join("") +
    "</select></label>"
  );
}
function fileActions(v) {
  if (!data.digital || !v.product?.File) return "";
  const file = data.files?.find((a) => a.ID === v.product.File);
  if (!file) return "";
  const blocked =
    v.status !== "paid" ||
    v.exception ||
    v.refunded ||
    account()?.paused ||
    data.refunds?.some((x) => x.Invoice === v.id);
  return (
    line("Digital file", file.Name) +
    actionRow(
      blocked ? "" : button("file-link", "Create download link", "btn", v.id),
      button("revoke-download", "Revoke link", "link", v.id),
    )
  );
}
async function fileAction(action, invoice) {
  const scope = data;
  const panel = dialog.querySelector("#title");
  const result = await api(action, { invoice });
  if (scope !== data || !dialog.open || !panel?.isConnected) return;
  if (action === "revoke-download") {
    toast("Download link revoked");
    return;
  }
  modal(
    "Private download",
    message(
      "One use · expires " + stamp(result.expires),
      "Share privately with the buyer. The previous link is no longer valid.",
    ) +
      "<label>Download link<textarea readonly>" +
      esc(result.link) +
      "</textarea></label>" +
      button("copy-invite", "Copy link", "btn primary"),
  );
}
