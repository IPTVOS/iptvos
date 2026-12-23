// Apply the saved theme before first paint to avoid a flash (an external
// file: the pages allow no inline scripts).
try {
  var t = localStorage.getItem('iptvos.theme') || 'light';
  if (t === 'system') t = matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
  document.documentElement.dataset.theme = t;
} catch (e) { document.documentElement.dataset.theme = 'light'; }
