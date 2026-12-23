// The panel page is served under an access code (like XUI): the admin panel
// under /<admin-code>/, the reseller panel under /<reseller-code>/. The
// server puts it into the page as a JSON block (no inline scripts); the
// reseller page never learns the admin code.

export const PANEL: { base: string; kind: 'admin' | 'reseller'; reseller?: string } = ((): { base: string; kind: 'admin' | 'reseller'; reseller?: string } => {
  try { const el = document.getElementById('panel-data'); if (el) return JSON.parse(el.textContent || ''); } catch { /* no data: the dev server */ }
  return { base: '/admin', kind: 'admin' as const }; // dev server: admin
})();

/** The access code of this panel (sent with sign-in, setup, registration). */
export const ACCESS = PANEL.base.replace(/^\//, '');

/** Strips the panel base from a path ("/x7k2/lines/3" -> "/lines/3"). */
export const withoutBase = (path: string) => (path.startsWith(PANEL.base) ? path.slice(PANEL.base.length) || '/' : path);
