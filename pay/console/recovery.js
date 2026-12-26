"use strict";

const recoveryFields = [
  ["stores", "Stores"],
  ["invoices", "Invoices"],
  ["orders", "Order references"],
  ["pending", "Unresolved requests"],
  ["moves", "Unfinished wallet changes"],
  ["encrypted", "Encrypted records checked"],
];

function recoveryStatus(run) {
  const [label, why] = {
    matched: [
      "Matched",
      "Both gateway copies passed validation. The journal, settings, service credentials and product files matched.",
    ],
    different: [
      "Different",
      "At least one file or record differs. Keep both copies offline and check the archive and extraction before recovery.",
    ],
    "invalid-source": [
      "Source failed",
      "The source failed validation. Check its files, permissions and locks before comparing another copy.",
    ],
    "invalid-copy": [
      "Copy failed",
      "The restored copy failed validation. Extract it again into a separate empty directory and check its permissions.",
    ],
    unreadable: [
      "Comparison blocked",
      "The files could not be compared independently. Check permissions and make sure the two copies share no files.",
    ],
  }[run.result];
  return {
    label,
    why,
    tag:
      '<span class="pill ' +
      (run.result === "matched" ? "paid" : "failed") +
      '">' +
      label +
      "</span>",
  };
}
function recoveryComparison(run) {
  const status = recoveryStatus(run);
  const equalCounts =
    run.copy &&
    recoveryFields.every(([key]) => run.source[key] === run.copy[key]);
  return (
    message(
      run.result === "different" && equalCounts
        ? "Counts match, files differ"
        : status.label,
      status.why,
      run.result === "matched" ? "" : "warn",
    ) +
    (run.source
      ? '<table class="recovery-counts"><thead><tr><th>Records</th><th>Source</th><th>Copy</th></tr></thead><tbody>' +
        recoveryFields
          .map(([key, label]) => {
            const changed = run.copy && run.source[key] !== run.copy[key];
            return (
              "<tr><td>" +
              label +
              "</td><td>" +
              esc(run.source[key]) +
              "</td><td>" +
              (changed ? '<strong class="recovery-diff">' : "") +
              esc(run.copy?.[key] ?? "—") +
              (changed ? "</strong>" : "") +
              "</td></tr>"
            );
          })
          .join("") +
        "</tbody></table>"
      : "") +
    (run.copy?.pending || run.copy?.moves
      ? message(
          "Open work",
          "Reconcile pending requests and wallet changes with Bitcart before restarting payments.",
          "warn",
        )
      : "")
  );
}
function recoveryDialog(checked) {
  const run = data.recoveries?.find((r) => r.checked === checked);
  if (!run) return;
  modal(
    "Gateway comparison",
    line("Archive created", stamp(run.archived)) +
      line("Checked", stamp(run.checked)) +
      recoveryComparison(run),
  );
}
function recoveryCell(label, value) {
  return (
    '<span class="recovery-label muted" aria-hidden="true">' +
    label +
    " </span>" +
    esc(value)
  );
}
function recoveryPage() {
  const rows = data.recoveries || [],
    latest = rows[0],
    matched = rows.filter((r) => r.result === "matched");
  const newest = matched.reduce(
    (prev, r) =>
      !prev || Date.parse(r.archived) > Date.parse(prev.archived) ? r : prev,
    null,
  );
  const audit = data.backupAudit,
    operator = data.backup;
  return (
    (data.recoveryInvalid
      ? message(
          "History unavailable",
          "Ask the operator to check the saved recovery history. No comparison can be confirmed.",
          "warn",
        )
      : "") +
    (data.backupInvalid
      ? message(
          "Invalid operator report",
          "A separate archive check or audit was rejected. Verify the saved report on the host.",
          "warn",
        )
      : "") +
    grid(
      card(
        "Latest gateway comparison",
        latest
          ? line("Archive created", stamp(latest.archived)) +
              line("Checked", stamp(latest.checked)) +
              recoveryComparison(latest)
          : message(
              "No comparison available",
              "Run compare-backup against two isolated copies, then import the report on the gateway host.",
            ),
      ),
      card(
        "Recovery evidence",
        line(
          "Newest matched archive",
          newest ? stamp(newest.archived) : "None recorded",
        ) +
          line(
            "Archive checked by operator",
            operator ? stamp(operator.created) : "Not recorded",
          ) +
          line(
            "Restore reported by operator",
            operator?.restored ? stamp(operator.restored) : "Not recorded",
          ) +
          message(
            "Gateway files only",
            "Check Bitcart PostgreSQL, proxy rules and sign-in separately. A file match alone does not confirm a full restore.",
          ) +
          '<details class="recovery-guide"><summary>How to run a recovery check</summary><ol><li>Keep the source snapshot and restored copy offline and read-only.</li><li>Run <code>compare-backup</code> with the archive creation time. Import the report with <code>import-recovery</code>.</li><li>Restore the database in isolation. Compare payment records and test console access before switching hosts.</li></ol></details>' +
          (audit
            ? '<details class="recovery-guide"><summary>Separate offline audit</summary>' +
              line("Checked", stamp(audit.checked)) +
              recoveryFields
                .map(([key, label]) => line(label, audit[key]))
                .join("") +
              "</details>"
            : ""),
      ),
    ) +
    (rows.length
      ? '<div class="between"><h2>Comparison history</h2><span class="hint">' +
        matched.length +
        " of " +
        rows.length +
        " matched</span></div>" +
        list(
          ["Checked", "Archive created", "Result", "Stores", "Invoices", ""],
          rows.map((r) => [
            recoveryCell("Checked", stamp(r.checked)),
            recoveryCell("Archive created", stamp(r.archived)),
            recoveryStatus(r).tag,
            recoveryCell("Stores", r.copy?.stores ?? "—"),
            recoveryCell("Invoices", r.copy?.invoices ?? "—"),
            button("recovery-detail", "Details", "link", r.checked),
          ]),
        )
      : "")
  );
}
