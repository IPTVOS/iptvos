function rotationAction(coin) {
  if (!data.rotationEnabled || staff() || account().paused)
    return "<small>Watch-only</small>";
  if (!data.security.password)
    return "<small>Set a password in Account before changing wallets.</small>";
  if (data.walletPending && data.walletPending.coin !== coin) return "";
  return button(
    "rotate-wallet",
    data.walletPending ? "Finish wallet change" : "Change wallet",
    "btn",
    coin,
  );
}

function startRotation(coin) {
  const current = account().wallets.find((w) => w.coin === coin);
  if (!data.rotationEnabled || staff()) return;
  if (data.walletPending) {
    if (data.walletPending.coin === coin)
      confirmRotation(
        coin,
        current?.fingerprint || "Not linked",
        data.walletPending.next,
      );
    return;
  }
  if (!current) return;
  modal(
    "Change " + coin + " wallet",
    submit(
      "wallet-preview",
      hidden("coin", coin) +
        hidden("store", account().id) +
        line("Current fingerprint", current.fingerprint) +
        message(
          "Watch-only · " + network,
          "Wait for all open invoices to close. Use a new extended public key you control. Never enter a private key or recovery phrase.",
          "warn",
        ) +
        field(
          "New extended public key",
          "public",
          "",
          "required type=password maxlength=111 autocomplete=off spellcheck=false",
        ),
      "Review change",
    ),
  );
}

function confirmRotation(coin, old, next, request = null) {
  modal(
    request ? "Confirm receiving wallet" : "Finish wallet change",
    submit(
      request ? "replace-wallet" : "recover-wallet",
      hidden("store", account().id) +
        hidden("coin", coin) +
        (request
          ? hidden("public", request.public) +
            hidden("revision", request.revision)
          : "") +
        line("Store", account().name) +
        line("Network", coin + " · " + network) +
        line("Current fingerprint", old) +
        line("New fingerprint", next) +
        message(
          "Check the receiving account",
          "New invoices will use the new wallet. Keep the old wallet for earlier payments. Check your first new address before sharing it.",
          "warn",
        ) +
        field(
          "Last 6 characters of the new fingerprint",
          "confirm",
          "",
          "required minlength=6 maxlength=6 autocomplete=off spellcheck=false",
        ) +
        proof(),
      request ? "Change receiving wallet" : "Verify and finish",
    ),
  );
}

async function rotationSubmit(action, body, currentForm) {
  let result;
  try {
    result = await api(action, body);
  } catch (e) {
    if (currentForm() && e.code === "wallet_pending") {
      dialog.close();
      await refresh();
      toast("Check Wallets to finish the pending change.");
      return;
    }
    throw e;
  }
  if (!currentForm()) return;
  if (action === "wallet-preview") {
    const old = account().wallets.find((w) => w.coin === body.coin);
    if (!old || old.fingerprint !== result.old)
      throw Error("Refresh Wallets to see the latest receiving account.");
    confirmRotation(body.coin, result.old, result.next, {
      public: body.public,
      revision: result.revision,
    });
    return;
  }
  dialog.close();
  await refresh();
  toast("Wallet updated. Verify the first new checkout address.");
}
