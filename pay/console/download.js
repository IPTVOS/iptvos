"use strict";
const link = location.hash.slice(1),
  button = document.querySelector("button"),
  statusLine = document.querySelector("#status");
history.replaceState(null, "", location.pathname);
button.disabled = !link;
if (!link) statusLine.textContent = "Open the complete link from the seller.";
button.onclick = async () => {
  button.disabled = true;
  statusLine.textContent = "Verifying payment…";
  try {
    const result = await fetch("api/download", {
      method: "POST",
      credentials: "omit",
      redirect: "error",
      cache: "no-store",
      headers: { "Content-Type": "application/json", "X-11Pay": "console" },
      body: JSON.stringify({ link }),
    });
    if (!result.ok) throw Error();
    const file = await result.json();
    const bytes = Uint8Array.from(atob(file.body), (c) => c.charCodeAt(0));
    const a = document.createElement("a");
    a.href = URL.createObjectURL(
      new Blob([bytes], { type: "application/octet-stream" }),
    );
    a.download = file.name;
    document.body.append(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(a.href), 60000);
    statusLine.textContent =
      "Download requested. If your browser blocked it, ask the seller for a new link.";
  } catch {
    statusLine.textContent =
      "Download unavailable. Contact the seller to verify payment or request another link.";
  }
};
