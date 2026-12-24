"use strict";
const link = location.hash.slice(1);
history.replaceState(null, "", location.pathname);
const get = (s) => document.querySelector(s);
const form = get("#offer"),
  confirmButton = get("#confirm"),
  errorText = get(".error");
let amount = "",
  loading = false;
async function quote(confirm = false) {
  if (loading) return;
  loading = true;
  confirmButton.disabled = true;
  errorText.textContent = "";
  const code = form.elements.discount;
  code.disabled = true;
  try {
    const response = await fetch(
      "api/buyer-" + (confirm ? "confirm" : "quote"),
      {
        method: "POST",
        credentials: "omit",
        redirect: "error",
        headers: { "Content-Type": "application/json", "X-11Pay": "console" },
        body: JSON.stringify({ link, discount: code.value, amount }),
      },
    );
    const info = await response.json();
    if (!response.ok) {
      errorText.textContent =
        response.status === 404
          ? "This private order is unavailable or has expired."
          : info.error?.message || "Please try again.";
      return;
    }
    get("#merchant").textContent = info.Merchant;
    get("#product").textContent = info.Product;
    get("#units").textContent =
      "Quantity · " +
      info.Quantity +
      (info.Discount ? " · Discount applied · " + info.Discount : "");
    amount = info.Amount;
    get("#total").textContent = amount + " " + info.Currency;
    code.value = info.Discount;
    form.hidden = Boolean(info.Checkout);
    if (info.Checkout) {
      const url = new URL(info.Checkout);
      if (url.protocol !== "https:") throw Error();
      get("#checkout").href = url.href;
      get("#checkout").hidden = false;
    } else confirmButton.disabled = false;
  } catch {
    errorText.textContent =
      "Could not load the order. Reopen your original link to try again.";
  } finally {
    code.disabled = false;
    loading = false;
  }
}
form.addEventListener("submit", (e) => {
  e.preventDefault();
  quote();
});
form.addEventListener("input", () => {
  confirmButton.disabled = true;
  get("#total").textContent = "Update the total to continue.";
});
confirmButton.addEventListener("click", () => quote(true));
quote();
