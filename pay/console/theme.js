"use strict";
// Light, dark or like the device. It runs before the first paint, so that the
// page does not flash. The choice stays in this browser.
const themes = [["light", "Light"], ["dark", "Dark"], ["auto", "Auto"]];
const themeChoice = () => {
  try {
    const saved = localStorage.getItem("11pay-theme");
    return themes.some(([id]) => id === saved) ? saved : "auto";
  } catch {
    return "auto";
  }
};
let theme = themeChoice();
const nightTime = matchMedia("(prefers-color-scheme: dark)");
function applyTheme() {
  document.documentElement.dataset.theme = theme === "auto" ? (nightTime.matches ? "dark" : "light") : theme;
  for (const b of document.querySelectorAll("[data-theme-choice]"))
    if (b.dataset.themeChoice === theme) b.setAttribute("aria-current", "true");
    else b.removeAttribute("aria-current");
}
const themeSwitch = () =>
  `<div class="segments theme-switch" role="group" aria-label="Appearance">${themes.map(([id, name]) => `<button type="button" data-theme-choice="${id}" ${id === "auto" ? 'title="Like this device"' : ""} ${id === theme ? 'aria-current="true"' : ""}>${name}</button>`).join("")}</div>`;
document.addEventListener("click", (e) => {
  const choice = e.target.closest?.("[data-theme-choice]")?.dataset.themeChoice;
  if (!choice) return;
  theme = choice;
  try { localStorage.setItem("11pay-theme", theme); } catch { /* this visit only */ }
  applyTheme();
});
nightTime.addEventListener("change", applyTheme);
// Another tab of the console changed it.
addEventListener("storage", (e) => { if (e.key === "11pay-theme") { theme = themeChoice(); applyTheme(); } });
applyTheme();
