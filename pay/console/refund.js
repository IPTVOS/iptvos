"use strict";
const link = location.hash.slice(1);
history.replaceState(null, "", location.pathname);
const get = (s) => document.querySelector(s),
  form = get("form");
let info;
async function show(address) {
  const error = get(".error"),
    status = get("#status");
  const button = form.querySelector("button");
  button.disabled = true;
  error.textContent = "";
  try {
    const res = await fetch("api/claim-" + (address ? "submit" : "status"), {
      method: "POST",
      credentials: "omit",
      redirect: "error",
      headers: { "Content-Type": "application/json", "X-11Pay": "console" },
      body: JSON.stringify({ link, address }),
    });
    if (!res.ok) {
      error.textContent =
        res.status === 422
          ? "Check the network and receiving address. Contact the seller if already submitted."
          : "This request is unavailable. Contact the seller.";
      status.textContent = "";
      return;
    }
    if (address) {
      form.reset();
      form.hidden = true;
      status.textContent = "Address received. Awaiting manual transfer.";
      return;
    }
    info = await res.json();
    get("#seller").textContent = info.merchant;
    get("#value").textContent =
      info.amount +
      " " +
      info.currency +
      " · " +
      info.coin +
      " · " +
      info.network;
    form.hidden = info.status !== "requested";
    status.textContent =
      info.status === "recorded"
        ? "Seller reported a transfer · " + info.transaction
        : info.status === "received"
          ? "Address received. Awaiting manual transfer."
          : "Enter a receiving address starting with " +
            info.prefix +
            "1 for " +
            info.coin +
            " " +
            info.network +
            ".";
  } catch {
    status.textContent = "Reopen the original link to check this request.";
  } finally {
    button.disabled = false;
  }
}
form.addEventListener("submit", (e) => {
  e.preventDefault();
  const raw = form.elements.address.value.trim();
  if (
    !info ||
    !raw.startsWith(info.prefix + "1") ||
    !/^([a-z]+)1[qp][023456789acdefghjklmnpqrstuvwxyz]{38,58}$/.test(raw) ||
    raw !== form.elements.repeat.value.trim()
  ) {
    form.reset();
    get(".error").textContent =
      "Enter the same valid public receiving address twice. Nothing was sent.";
    return;
  }
  show(raw);
});
show();
