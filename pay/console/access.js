"use strict";
function paymentRouting(selected = "all") {
  return (
    '<label>Send updates for<select name="route">' +
    [
      ["all", "All changes"],
      ["paid", "Paid"],
      ["final", "Paid, expired or failed"],
      ["review", "Failures, exceptions and refunds"],
    ]
      .map(
        ([id, name]) =>
          '<option value="' +
          id +
          '" ' +
          (id === selected ? "selected" : "") +
          ">" +
          name +
          "</option>",
      )
      .join("") +
    "</select></label>"
  );
}
const staff = () => ["viewer", "cashier"].includes(data?.access);
function visiblePages() {
  const pages = availablePages();
  if (!staff()) return pages;
  const allow = [
    "overview",
    "invoices",
    "transactions",
    "review",
    "reports",
    "account",
  ];
  if (data.access === "cashier") allow.push("products", "links", "register");
  return Object.fromEntries(
    Object.entries(pages).filter(([k]) => allow.includes(k)),
  );
}
const browserPasskeys = () =>
  typeof PublicKeyCredential !== "undefined" &&
  PublicKeyCredential.parseCreationOptionsFromJSON &&
  PublicKeyCredential.parseRequestOptionsFromJSON;
function registrationCard() {
  const open = data.openSignup;
  return card(
    "Merchant registration",
    line("Open registration", open ? "On" : "Off") +
      line("With an invitation", "Always possible") +
      `<p class="hint">${open ? "Anyone can create a merchant account on the sign-in page." : "Only people with your invitation code or link can create a merchant account."} Every merchant gets a separate store for BTC and LTC.</p>` +
      actionRow(button("registration", open ? "Turn off" : "Turn on", "btn", open ? "" : "on")),
  );
}
const inviteModal = (v, note) =>
  modal(
    "Invitation ready",
    note +
      `<p class="hint">Code for the sign-in page</p><pre class="secret invite-code">${esc(v.code)}</pre>` +
      `<p class="hint">Or the link</p><textarea readonly rows="3" aria-label="Invitation link">${esc(v.link)}</textarea>` +
      actionRow(button("copy-invite", "Copy link", "btn primary"), button("copy-code", "Copy code")),
  );
function people() {
  const pending = data.pending.map((x) => [
    esc(x.role),
    x.shared ? "New store for each person" : esc(nameFor(x.store)),
    x.shared ? "Unlimited · " + x.used + " joined" : "One person",
    x.never ? "Never" : stamp(x.expires),
    (x.share ? button("show-invite", "Show link", "link", x.id) + " " : "") + button("cancel-invite", "Revoke", "link", x.id),
  ]);
  const rows = data.people.map((u) => [
    admin() ? `<a class="link name" href="#user/${encodeURIComponent(u.Name)}">${esc(u.Name)}</a>` : esc(u.Name),
    esc(u.Platform ? "admin · owner" : u.Access),
    u.Access === "admin" ? "All stores" : admin() && nameFor(u.Store) !== "—" ? `<a class="link" href="#store/${esc(u.Store)}">${esc(nameFor(u.Store))}</a>` : esc(nameFor(u.Store)),
    pill(u.Suspended ? "suspended" : "active") +
      (u.Suspended && !u.LocalStop
        ? admin()
          ? " by store"
          : " by platform"
        : ""),
    u.Keys + (u.Keys === 1 ? " passkey · " : " passkeys · ") + (u.OTP ? "Authenticator" : "No authenticator"),
    u.Platform
      ? "This installation"
      : u.Access === "admin"
      ? "Server managed"
      : actionRow(
          ["cashier", "viewer"].includes(u.Access)
            ? button("change-role", "Edit role", "link", u.Name)
            : "",
          button(
            u.LocalStop ? "resume-user" : "suspend-user",
            u.LocalStop ? "Resume" : "Suspend",
            "btn",
            u.Name,
          ),
          u.Unused ? button("remove-user", "Remove", "btn", u.Name) : "",
        ),
  ]);
  return (
    (admin() && data.canInvite ? registrationCard() : "") +
    list(
      ["Username", "Role", "Store", "Access", "Security", ""],
      rows,
      "No team members yet.",
    ) +
    (pending.length
      ? card(
          "Pending invitations",
          list(["Role", "Store", "Use", "Expires", ""], pending),
        )
      : "") +
    message(
      "Access boundaries",
      admin()
        ? "Invited owners create their own stores. Suspending a login ends its sessions. Pause a store separately to stop new payments."
        : "Viewers can inspect invoices and reports. Cashiers can also issue invoices. Only the owner can manage wallets, credentials and store settings.",
    )
  );
}
function identityCards(v) {
  const keys = v.keys
    .map(
      (x, i) =>
        line("Passkey " + (i + 1), stamp(x.added)) +
        button("passkey-remove", "Remove", "link", x.id),
    )
    .join("");
  const add =
    browserPasskeys() && v.password
      ? button("passkey-add", "Add passkey")
      : message(
          "Passkey enrollment",
          v.password
            ? "Use a browser that supports passkey enrollment."
            : "Set your password first.",
        );
  const email = v.mailer
    ? line("Verified email", v.email || "None") +
      (v.password
        ? actionRow(
            button("verify-email", v.email ? "Replace email" : "Verify email"),
            data.access === "owner" && v.email
              ? button(
                  "payment-alerts",
                  v.alerts ? "Manage payment alerts" : "Enable payment alerts",
                  "btn",
                  v.alerts ? v.alertRoute || "all" : "on",
                )
              : "",
          )
        : "")
    : message(
        "Account email",
        "Platform mail is disabled. Recovery links and email alerts require a configured server.",
      );
  return (
    card("Passkeys", keys + actionRow(add)) + card("Email and recovery", email)
  );
}
async function signWithKey() {
  const scope = version;
  const start = await api("passkey-options");
  const publicKey = PublicKeyCredential.parseRequestOptionsFromJSON(
    start.options.publicKey,
  );
  const key = await navigator.credentials.get({ publicKey });
  if (scope !== version || data) return;
  const result = await api("passkey-login", {
    id: start.id,
    response: key.toJSON(),
  });
  if (scope !== version || data) return;
  data = result;
  render();
}
function accessDialog(action, id) {
  if (action === "show-invite") {
    const x = data.pending.find((i) => i.id === id);
    if (x?.share)
      inviteModal(x.share, message("Unlimited use", `${x.used} joined so far. ${x.never ? "It never expires." : "It expires " + stamp(x.expires) + "."}`));
    return true;
  }
  const titles = {
    invite: admin() ? "Invite a merchant" : "Invite a team member",
    "change-role": "Change role",
    "suspend-user": "Suspend user",
    "resume-user": "Resume user",
    "remove-user": "Remove user",
    "own-store": "Create my store",
    registration: id ? "Turn on open registration" : "Turn off open registration",
    "cancel-invite": "Revoke invitation",
    "verify-email": "Verify email",
    "payment-alerts": "Payment alerts",
    "passkey-add": "Add passkey",
    "passkey-remove": "Remove passkey",
  };
  if (!Object.hasOwn(titles, action)) return false;
  if (!data.security.password) {
    toast("Set a password in Account first.");
    return true;
  }
  let fields = "";
  if (action === "invite" && admin())
    fields =
      hidden("access", "owner") +
      message("New merchant", "You get a code and a link. Both are the same invitation. Everyone who uses it gets an account and a store of their own.") +
      `<label>Who can use it<select name="uses"><option value="one">One person</option><option value="many">Unlimited · Anyone with the link</option></select></label>` +
      `<label>Valid for<select name="valid"><option value="7">7 days</option><option value="30">30 days</option><option value="never">Never expires</option></select></label>`;
  if (action === "change-role" || (action === "invite" && !admin())) {
    const who = data.people.find((u) => u.Name === id);
    fields = `<label>Access<select name="access"><option value="viewer">Viewer · Read only</option><option value="cashier" ${who?.Access === "cashier" ? "selected" : ""}>Cashier · Create invoices</option></select></label>`;
  }
  if (["change-role", "suspend-user", "resume-user", "remove-user"].includes(action))
    fields +=
      hidden("name", id) +
      line("Username", id) +
      (action === "remove-user"
        ? message("Remove this account?", "The login is deleted and cannot be restored. Invoices of the store stay.", "warn")
        : message("Sign-in access", "Existing sessions for this user will end."));
  if (action === "registration")
    fields =
      hidden("open", id) +
      (id
        ? message("Anyone can join", "Strangers will be able to create a merchant account and take payments to their own wallets through your server. New accounts are limited to 100 a day. You can suspend a user or pause a store at any time.", "warn")
        : message("Invitations only", "Existing merchants keep their accounts. New ones need your code or link."));
  if (action === "own-store")
    fields = message("One account for everything", "This account gets its own store and keeps running the installation. Switch between both in the menu. Open invitations are cancelled, and passkeys of this account must be added again.");
  if (["cancel-invite", "passkey-remove"].includes(action))
    fields += hidden("id", id);
  if (action === "passkey-add" && data.platform && !data.security.otp && !data.security.passkey)
    fields += message(
      "Keep a second way in",
      "Wallet and security changes will need this passkey. Add another one on a second device, or set up an authenticator, in case you lose it.",
      "warn",
    );
  if (action === "passkey-remove")
    fields += message(
      "Confirm removal",
      "Removing this passkey signs you out on all devices.",
    );
  if (action === "verify-email")
    fields = field("Email", "email", "", "type=email required maxlength=254");
  if (action === "payment-alerts")
    fields =
      '<label class="check"><input type="checkbox" name="enabled" checked>Email me payment updates</label>' +
      paymentRouting(id) +
      message(
        "Payment updates",
        "Uses your verified email for stores you own. Clear the checkbox to unsubscribe.",
      );
  modal(
    titles[action],
    submit(
      action,
      fields + proof(action),
      action === "invite" ? "Create invitation" : action === "own-store" ? "Continue" : "Confirm",
    ),
  );
  return true;
}
const emailField = () =>
  field(
    "Email",
    "email",
    "",
    "required type=email autocomplete=email maxlength=254",
  );
async function linkScreen() {
  const first = location.hash.match(/^#setup=([A-Za-z0-9_-]{20,256})$/);
  if (first) {
    history.replaceState(null, "", location.pathname);
    setupCode = first[1];
    if (!data) await showAccess();
    return true;
  }
  const match = location.hash.match(
    /^#(join|signup|recover|verify-email)=([A-Za-z0-9_-]{12,43})$/,
  );
  if (!match) return false;
  history.replaceState(null, "", location.pathname);
  const [, kind, token] = match;
  const action = kind === "join" ? "accept" : "finish-" + kind;
  const newUser = kind === "join" || kind === "signup";
  if (data && kind !== "verify-email") {
    modal(
      "Already signed in",
      message(
        "Signed in as " + data.name,
        "Open the original link in a private window, or sign out and open it again.",
      ),
    );
    return true;
  }
  let body = hidden("token", token);
  if (kind === "verify-email") {
    const info = await api("link-details", { token });
    if (data && info.name !== data.name) {
      modal(
        "Different account",
        message("Check your account", "Open this link in a private window."),
      );
      return true;
    }
    body += message(
      "Account " + info.name,
      "Confirm " +
        info.email +
        " as the recovery address. Payment alerts must be enabled again after changing your email.",
    );
  }
  if (newUser)
    body += field(
      "Choose a username",
      "name",
      "",
      "required autocomplete=username minlength=3 maxlength=48",
    );
  if (newUser || kind === "recover")
    body +=
      field(
        "New password",
        "password",
        "",
        "type=password required autocomplete=new-password minlength=12 maxlength=256",
      ) +
      field(
        "Repeat password",
        "repeat",
        "",
        "type=password required autocomplete=new-password minlength=12 maxlength=256",
      );
  if (kind === "recover")
    body +=
      field(
        "Authenticator or recovery code (if enabled)",
        "otp",
        "",
        "autocomplete=one-time-code maxlength=16",
      ) +
      message(
        "Account security",
        "Recovery removes existing passkeys and ends active sessions. Your authenticator remains enabled.",
      );
  const title = newUser
    ? "Create account"
    : kind === "recover"
      ? "Reset password"
      : "Confirm email";
  modal(title, submit(action, body, title));
  return true;
}
const newLogin = () =>
  field(
    "Username",
    "name",
    "",
    "required autocomplete=username minlength=3 maxlength=48",
  ) +
  field(
    "Password",
    "password",
    "",
    "type=password required autocomplete=new-password minlength=12 maxlength=256",
  ) +
  field(
    "Repeat password",
    "repeat",
    "",
    "type=password required autocomplete=new-password minlength=12 maxlength=256",
  );
let setupCode = "";
function firstSetup() {
  const title = "Create your account";
  document.title = title + " · 11Pay";
  root.innerHTML = `<main class="setup">
    <div class="between">${logo}${badge}</div>
    <section class="card pad">
      <h1>${title}</h1>
      <p>This account runs the installation and owns your store. Merchants you invite later get their own accounts and stores.</p>
      <form id="first-admin">
        ${field("Setup code", "code", setupCode, "type=password required autocomplete=off maxlength=256")}
        ${newLogin()}
        ${message("Use a password manager", "At least 12 characters. There is no password reset by email yet. Set up two-factor sign-in in Account afterwards.")}
        <p role="alert" class="error"></p>
        <button class="btn primary">Create account ${icon("right")}</button>
      </form>
    </section>
  </main>`;
  $(setupCode ? "form [name=name]" : "form [name=code]")?.focus();
}
async function showAccess() {
  const dest = $("#access-options");
  if (!dest) return;
  if (browserPasskeys())
    dest.innerHTML = button("passkey-login", "Use passkey");
  const opts = await api("access-options");
  if (!dest.isConnected) return;
  if (opts.setup) return firstSetup();
  const hint = $("#login .hint");
  if (hint) hint.hidden = !opts.codes;
  dest.insertAdjacentHTML(
    "beforeend",
    (opts.recovery ? button("recover", "Forgot password?", "link") : "") +
      (opts.signup ? button("signup", "Register", "link") : "") +
      (opts.open ? button("open-account", "Create merchant account", "btn") : "") +
      button("join", "I have an invitation code", "link"),
  );
}
async function accessSubmit(action, body, current) {
  const actions = [
    "invite",
    "change-role",
    "suspend-user",
    "resume-user",
    "remove-user",
    "own-store",
    "registration",
    "open-account",
    "cancel-invite",
    "accept",
    "first-admin",
    "recover",
    "signup",
    "finish-recover",
    "finish-signup",
    "finish-verify-email",
    "verify-email",
    "payment-alerts",
    "passkey-add",
    "passkey-remove",
  ];
  if (!actions.includes(action)) return false;
  if (body.repeat != null) {
    if (body.password !== body.repeat) throw Error("Passwords do not match.");
    delete body.repeat;
  }
  if (action === "payment-alerts") body.enabled = body.enabled === "on";
  if (action === "registration") body.open = body.open === "on";
  const result = await api(action, body);
  if (!current()) return true;
  if (["first-admin", "accept", "open-account"].includes(action)) {
    setupCode = "";
    login();
    data = await api("login", { name: body.name, password: body.password });
    render();
    return true;
  }
  if (action === "passkey-add") {
    const publicKey = PublicKeyCredential.parseCreationOptionsFromJSON(
      result.options.publicKey,
    );
    const cred = await navigator.credentials.create({ publicKey });
    if (!current()) return true;
    await api("passkey-save", { id: result.id, response: cred.toJSON() });
    if (!current()) return true;
  }
  if (action === "invite") {
    const time = { 7: "expires in 7 days", 30: "expires in 30 days", never: "never expires" }[body.valid] || "expires in 24 hours";
    inviteModal(result, body.uses === "many"
      ? message("Unlimited use", `Anyone with this code or link can open a merchant account, up to 100 a day. It ${time}. You can show or revoke it under Pending invitations.`)
      : message("Shown once", `Send the code or the link to one person. It works once and ${time}.`));
    await refresh();
    return true;
  }
  dialog.close();
  if (["signup", "recover", "verify-email"].includes(action)) {
    toast("If eligible, check your email for a link.");
    return true;
  }
  if (
    action.startsWith("finish-") ||
    action === "passkey-remove"
  ) {
    login();
    toast("Saved. Sign in to continue.");
    return true;
  }
  await refresh();
  toast("Saved");
  return true;
}

// Detail pages of the administration: #user/NAME and #store/ID.
let detailHTML = "", detailKey = "";
function detailPage() {
  const m = location.hash.match(admin() ? /^#(user|store)\/(.{1,200})$/ : /^#(wallets)\/(.{1,40})$/);
  if (!m) return null;
  let id;
  try { id = decodeURIComponent(m[2]); } catch { return null; }
  if (m[1] === "wallets") {
    if (!Object.hasOwn(visiblePages(), "wallets") || ![...walletIds(), "history"].includes(id)) return null;
    return id === "history" ? { page: "wallets", kind: "Every change of where this store receives money.", id, title: "Change history" }
      : { page: "wallets", kind: "Receiving wallet", id, title: walletTitle(id) };
  }
  return m[1] === "user"
    ? { page: "users", kind: "User", id, title: id }
    : { page: "stores", kind: "Store", id, title: data.stores.find((s) => s.id === id)?.name || id };
}
// The minute refresh shows the last answer until the new one arrives.
const detailView = () =>
  `<div id="detail" class="stack" aria-live="polite">${detailKey === data.name + location.hash ? detailHTML : "Loading…"}</div>`;
async function loadDetail() {
  const page = detailPage(), dest = $("#detail"), key = data.name + location.hash;
  let html;
  try {
    const v = await api("detail", page.kind === "User" ? { user: page.id } : { store: page.id });
    html = page.kind === "User" ? userDetail(v) : storeDetail(v);
  } catch (e) {
    if (e.code !== "not_found") throw e;
    html = empty(page.kind === "User" ? "This user no longer exists." : "This store does not exist.");
  }
  if (!dest.isConnected || !data) return;
  detailKey = key;
  detailHTML = html;
  dest.innerHTML = html;
}
const activityCard = (rows, who) =>
  `<h2 class="detail-title">Recent activity</h2>` +
  list(["Time", who, "Action", "Result"], rows.map((e) => [esc(stamp(e.At)), esc((who === "User" ? e.User : nameFor(e.Store)) || "—"), esc(e.Action), esc(e.Result)]), "No activity yet.");
const storeLink = (s) => `<a class="link" href="#store/${esc(s.id)}">${esc(s.name)}</a>`;
function userDetail(v) {
  const role = v.platform ? "Administrator and store owner" : v.access === "admin" ? "Administrator" : v.access;
  const stop = v.platform || v.access === "admin" ? "" : button(v.stopped ? "resume-user" : "suspend-user", v.stopped ? "Resume" : "Suspend", "btn", v.name);
  return `<div class="detail-grid">` + grid(
    card("Account",
      `<div class="between line"><span class="muted">Status</span>${pill(v.suspended ? "suspended" : "active")}</div>` +
      line("Role", role) +
      line("Joined", v.created ? stamp(v.created) : "—") +
      line("Registration", v.open ? "Open registration" : v.shared ? "Shared invitation" : v.platform || v.access === "admin" ? "Setup" : "Invitation") +
      line("Email", v.email || "None") +
      (stop || v.unused ? actionRow(stop, v.unused ? button("remove-user", "Remove", "btn", v.name) : "") : "")),
    card("Sign-in security",
      line("Password", v.password ? "Set" : "Not set") +
      line("Authenticator", v.otp ? "On" : "Off") +
      line("Passkeys", v.keys) +
      line("Open sessions", v.sessions) +
      line("Last sign-in", v.started ? stamp(v.started) : "—")),
  ) + "</div>" +
    `<h2 class="detail-title">Stores</h2>` +
    list(["Store", "Currency", "Status"], v.stores.map((s) => [storeLink(s), esc(s.currency), pill(s.paused ? "paused" : "active")]), v.access === "admin" ? "This account manages all stores and owns none." : "No store opened yet.") +
    activityCard(v.activity, "Store");
}
function storeDetail(v) {
  const n = (k) => v.counts[k] || 0;
  const networks = v.wallets.map((w) => line(w.coin === "BTC" ? "Bitcoin" : "Litecoin", "Key " + w.fingerprint)).join("") +
    v.pools.filter((p) => poolChains[p]).map((p) => line(poolChains[p].title, "Address pool")).join("");
  return `<div class="detail-grid">` + grid(
    card("Store",
      `<div class="between line"><span class="muted">Status</span>${pill(v.paused ? "paused" : "active")}</div>` +
      line("Currency", v.currency) +
      line("Created", stamp(v.created)) +
      line("Store ID", v.id) +
      (v.parent ? `<div class="between line"><span class="muted">Belongs to</span>${storeLink(v.parent)}</div>` : "") +
      actionRow(button("pause", v.paused ? "Resume" : "Pause", "btn", v.id), button("store", "All invoices", "btn", v.id))),
    card("Invoices",
      line("Total", v.total) + line("Paid", n("paid")) + line("Waiting", n("pending") + n("confirming")) +
      line("Expired or failed", n("expired") + n("failed")) + line("Refunded", n("refunded"))),
    card("Receiving wallets", networks || '<p class="hint">No wallet connected yet.</p>'),
    card("Integrations",
      line("Payment API key", v.api ? "Issued" : "None") + line("Webhooks", v.hooks.join(", ") || "None") + line("Email server", v.smtp ? "Configured" : "None")),
  ) + "</div>" +
    `<h2 class="detail-title">People</h2>` +
    list(["Username", "Role", "Status"], v.people.map((p) => [`<a class="link" href="#user/${encodeURIComponent(p.name)}">${esc(p.name)}</a>`, esc(p.access), pill(p.suspended ? "suspended" : "active")]), "Nobody has access.") +
    `<h2 class="detail-title">Latest invoices</h2>` +
    list(["Order", "Status", "Amount", "Created"], v.invoices.map((x) => [esc(x.Order), pill(x.Refunded ? "refunded" : x.Status), esc((x.Amount || "—") + " " + x.Currency), date(x.Created)]), "No invoices yet.") +
    activityCard(v.activity, "User");
}
