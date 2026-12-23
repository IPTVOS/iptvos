// Checks that the Artwork Studio's pictures (src/components/apps/appArt.ts)
// fit the 2 MiB the panel, the vendor and the app builder accept: the
// default design, the heaviest ones (gradients, patterns, vignette) and own
// logos (SVG, a photo-like picture) are drawn in a real browser and every
// PNG's size is printed. Exits 1 when one is over. Not part of `npm test`: run it after changing the drawing.
//
//   CHROME_PATH=/path/to/chrome node scripts/app-art-sizes.mjs
//
// Needs only a Chrome or Chromium (headless), driven over the DevTools
// protocol like og-images.mjs.
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { spawn } from 'node:child_process';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { build } from 'vite';

const ui = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const chrome = process.env.CHROME_PATH;
if (!chrome) { console.error('app-art-sizes: set CHROME_PATH to a Chrome or Chromium'); process.exit(1); }
const LIMIT = 2 << 20;

const base = {
  name: 'Example TV', mono: '', symbol: 'play', shape: 'squircle', background: 'linear', bg1: '#2546b8', bg2: '#0b1430', angle: 135, fg: '#ffffff',
  weight: 700, font: 'sans', caps: false, pattern: 'none', logoName: true, logoText: '#ffffff', layout: 'centred', tagline: '', image: null, tone: 'original',
};
// own logos (made in the page, see window.measure): a transparent SVG mark and wordmark, and a photo-like opaque picture (noise: the worst case for PNG)
const CASES = {
  default: {},
  'plain colour': { background: 'solid' },
  'gradient + dots': { pattern: 'dots' },
  'gradient + lines': { pattern: 'lines' },
  'warm + dots': { pattern: 'dots', bg1: '#ff8a3d', bg2: '#d6246e' },
  'light + dots 45°': { pattern: 'dots', bg1: '#fcd34d', bg2: '#d97706', fg: '#1c1308', angle: 45 },
  'cyan + lines 90°': { pattern: 'lines', bg1: '#22d3ee', bg2: '#1d4ed8', angle: 90 },
  monogram: { symbol: 'mono', pattern: 'dots', name: 'A Much Longer Example Name' },
  'radial + grid': { background: 'radial', pattern: 'grid' },
  'mesh + rings': { background: 'mesh', pattern: 'rings', bg1: '#ff8a3d', bg2: '#4c1d95' },
  'mesh + dots, left': { background: 'mesh', pattern: 'dots', layout: 'left', caps: true, font: 'mono' },
  'tagline, serif': { layout: 'tagline', tagline: 'Your TV, everywhere', font: 'serif', pattern: 'grid' },
  'svg mark': { symbol: 'image', logo: 'mark', tone: 'light', background: 'mesh' },
  'svg wordmark': { symbol: 'image', logo: 'wordmark', tone: 'light', layout: 'tagline', tagline: 'Your TV, everywhere', pattern: 'dots' },
  'photo logo': { symbol: 'image', logo: 'noise', background: 'mesh', pattern: 'dots' },
  'photo wordmark': { symbol: 'image', logo: 'noise-wide', background: 'radial', pattern: 'grid' },
};

const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'app-art-'));
const entry = path.join(tmp, 'entry.js');
fs.writeFileSync(entry, `import { loadArtImage, renderArt } from ${JSON.stringify(path.join(ui, 'src/components/apps/appArt.ts'))};
const svg = (w, h, body) => new File(['<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ' + w + ' ' + h + '">' + body + '</svg>'], 'logo.svg', { type: 'image/svg+xml' });
async function noise(w, h) {
  const c = document.createElement('canvas'); c.width = w; c.height = h;
  const ctx = c.getContext('2d'), d = ctx.createImageData(w, h);
  for (let i = 0; i < d.data.length; i++) d.data[i] = i % 4 === 3 ? 255 : Math.random() * 256;
  ctx.putImageData(d, 0, 0);
  return new File([await new Promise((r) => c.toBlob(r, 'image/png'))], 'photo.png', { type: 'image/png' });
}
const LOGOS = {
  mark: () => svg(100, 100, '<circle cx="50" cy="50" r="40" fill="#e11d48"/><path d="M40 30l30 20-30 20z" fill="#fff"/>'),
  wordmark: () => svg(400, 100, '<rect x="5" y="20" width="60" height="60" rx="14" fill="#0ea5e9"/><text x="80" y="72" font-size="56" font-family="sans-serif" fill="#0f172a">Example</text>'),
  noise: () => noise(1400, 1400),
  'noise-wide': () => noise(2000, 900),
};
window.measure = async (spec) => {
  if (spec.logo) { spec.image = await loadArtImage(await LOGOS[spec.logo]()); delete spec.logo; }
  const b = await renderArt(spec);
  const out = {};
  for (const [k, v] of Object.entries(b)) { const bm = await createImageBitmap(v); out[k] = { bytes: v.size, w: bm.width, h: bm.height }; }
  return out;
};`);
await build({
  root: tmp, configFile: false, logLevel: 'error', define: { 'process.env.NODE_ENV': '"production"' },
  build: { outDir: tmp, emptyOutDir: false, lib: { entry, formats: ['iife'], name: 'artSizes', fileName: () => 'art.js' } },
});
const font = pathToFileURL(path.join(ui, 'node_modules/@fontsource-variable/inter/files/inter-latin-wght-normal.woff2')).href;
fs.writeFileSync(path.join(tmp, 'index.html'), `<!doctype html><style>@font-face{font-family:"Inter Variable";src:url(${font}) format("woff2");font-weight:100 900}</style><script src="art.js"></script>`);

const proc = spawn(chrome, ['--headless=new', '--no-sandbox', '--allow-file-access-from-files', '--remote-debugging-port=0', `--user-data-dir=${path.join(tmp, 'profile')}`, 'about:blank'], { stdio: ['ignore', 'ignore', 'pipe'] });
const wsUrl = await new Promise((resolve, reject) => {
  let err = '';
  proc.stderr.on('data', (d) => { err += d; const m = err.match(/DevTools listening on (ws:\/\/\S+)/); if (m) resolve(m[1]); });
  proc.on('exit', () => reject(new Error('app-art-sizes: Chrome did not start\n' + err)));
});
const ws = new WebSocket(wsUrl);
await new Promise((r) => ws.addEventListener('open', r, { once: true }));
let id = 0;
const waiting = new Map();
ws.addEventListener('message', (e) => {
  const msg = JSON.parse(e.data);
  if (msg.id && waiting.has(msg.id)) { const { resolve, reject } = waiting.get(msg.id); waiting.delete(msg.id); msg.error ? reject(new Error(msg.error.message)) : resolve(msg.result); }
});
const send = (method, params = {}, sessionId) => new Promise((resolve, reject) => { const n = ++id; waiting.set(n, { resolve, reject }); ws.send(JSON.stringify({ id: n, method, params, sessionId })); });

let over = 0;
try {
  const { targetId } = await send('Target.createTarget', { url: pathToFileURL(path.join(tmp, 'index.html')).href });
  const { sessionId } = await send('Target.attachToTarget', { targetId, flatten: true });
  const evaluate = async (expression) => {
    const r = await send('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true }, sessionId);
    if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description ?? r.exceptionDetails.text);
    return r.result.value;
  };
  // the new target may still show about:blank: wait for the script
  for (let i = 0; !(await evaluate('typeof window.measure === "function"')); i++) {
    if (i === 100) throw new Error('app-art-sizes: the page did not load');
    await new Promise((r) => setTimeout(r, 100));
  }
  for (const [label, spec] of Object.entries(CASES)) {
    const sizes = await evaluate(`window.measure(${JSON.stringify({ ...base, ...spec })})`);
    const parts = Object.entries(sizes).map(([k, s]) => {
      if (s.bytes > LIMIT) over++;
      return `${k} ${s.w}×${s.h} ${(s.bytes / 1048576).toFixed(2)} MiB${s.bytes > LIMIT ? ' (OVER)' : ''}`;
    });
    console.log(`${label.padEnd(20)} ${parts.join('  ')}`);
  }
} finally {
  ws.close();
  proc.kill();
  fs.rmSync(tmp, { recursive: true, force: true });
}
if (over) { console.error(`app-art-sizes: ${over} picture(s) over 2 MiB`); process.exit(1); }
console.log('app-art-sizes: every picture fits 2 MiB');
