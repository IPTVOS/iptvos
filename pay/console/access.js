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
function people() {
  const pending = data.pending.map((x) => [
    esc(x.role),
    esc(nameFor(x.store)),
    stamp(x.expires),
    button("cancel-invite", "Revoke", "link", x.id),
  ]);
  const rows = data.people.map((u) => [
    esc(u.Name),
    esc(u.Platform ? "admin · owner" : u.Access),
    esc(u.Access === "admin" ? "All stores" : nameFor(u.Store)),
    pill(u.Suspended ? "suspended" : "active") +
      (u.Suspended && !u.LocalStop
        ? admin()
          ? " by store"
          : " by platform"
        : ""),
    u.Keys + " passkeys · " + (u.OTP ? "2FA" : "No 2FA"),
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
          admin() && u.Unused ? button("remove-user", "Remove", "btn", u.Name) : "",
        ),
  ]);
  return (
    list(
      ["Username", "Role", "Store", "Access", "Security", ""],
      rows,
      "No team members yet.",
    ) +
    (pending.length
      ? card(
          "Pending invitations",
          list(["Role", "Store", "Expires", ""], pending),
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
      ? button("passkey-add", "Add passkey", "btn primary")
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
  const titles = {
    invite: admin() ? "Invite a merchant" : "Invite a team member",
    "change-role": "Change role",
    "suspend-user": "Suspend user",
    "resume-user": "Resume user",
    "remove-user": "Remove user",
    "own-store": "Create my store",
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
      message("New merchant", "One use. The invitation expires in 24 hours.");
  if (action === "change-role" || (action === "invite" && !admin())) {
    const who = data.people.find((u) => u.Name === id);
    fields = `<label>Access<select name="access"><option value="viewer">Viewer · Read only</option><option value="cashier" ${who?.Access === "cashier" ? "selected" : ""}>Cashier · Create invoices</option></select></label>`;
  }
  if (["change-role", "suspend-user", "resume-user", "remove-user"].includes(action))
    fields +=
      hidden("name", id) +
      line("Username", id) +
      (action === "remove-user"
        ? message("Remove this account?", "This user never opened a store. The login is deleted and cannot be restored.", "warn")
        : message("Sign-in access", "Existing sessions for this user will end."));
  if (action === "own-store")
    fields = message("One account for everything", "This account gets its own store and keeps running the installation. Switch between both in the menu. Open invitations are cancelled, and passkeys of this account must be added again.");
  if (["cancel-invite", "passkey-remove"].includes(action))
    fields += hidden("id", id);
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
      fields + proof(),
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
    /^#(join|signup|recover|verify-email)=([A-Za-z0-9_-]{43})$/,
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
      <div class="eyebrow">First setup</div>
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
      (opts.signup ? button("signup", "Register", "link") : ""),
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
  const result = await api(action, body);
  if (!current()) return true;
  if (action === "first-admin") {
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
    modal(
      "Invitation ready",
      message(
        "Shown once",
        "Share this private link directly with the intended recipient. It expires in 24 hours.",
      ) +
        `<textarea readonly rows="4" aria-label="Invitation link">${esc(result.link)}</textarea>` +
        button("copy-invite", "Copy link", "btn primary"),
    );
    await refresh();
    return true;
  }
  dialog.close();
  if (["signup", "recover", "verify-email"].includes(action)) {
    toast("If eligible, check your email for a link.");
    return true;
  }
  if (
    action === "accept" ||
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
