// Draws the storefronts' pictures that ship with the panel. Not part of the
// build: run it when a design or a theme changes and commit the images.
//
//   CHROME_PATH=/path/to/chrome node scripts/storefront-art.mjs heroes [name...]
//     the demo pictures (internal/storefront/heroes/<name>.webp and .jpg,
//     1600×900): the hero pictures and the section pictures, drawn here in
//     SVG, so they are ours and free of any licence; all of them, or only
//     the ones named
//
//   CHROME_PATH=/path/to/chrome node scripts/storefront-art.mjs thumbs
//     the theme picker's thumbnails (internal/storefront/site/assets/thumbs/
//     <theme>.webp, 640×400): the real home page of every theme with its
//     sample content, as the storefront renders it (`go test` writes the
//     pages, so Go has to be on the PATH)
//
// Needs only a Chrome or Chromium (headless), driven over the DevTools
// protocol like og-images.mjs.
import fs from 'node:fs';
import http from 'node:http';
import os from 'node:os';
import path from 'node:path';
import { spawn, execFileSync } from 'node:child_process';
import { fileURLToPath, pathToFileURL } from 'node:url';

const ui = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const core = path.join(ui, '..');
const chrome = process.env.CHROME_PATH;
const job = process.argv[2];
if (!chrome || !['heroes', 'thumbs'].includes(job)) {
  console.error('storefront-art: CHROME_PATH=/path/to/chrome node scripts/storefront-art.mjs heroes [name...]|thumbs');
  process.exit(1);
}

// ---- the demo hero images ------------------------------------------------------------

const W = 1600, H = 900;

// a small seeded random, so every run draws the same pictures
function rand(seed) {
  let a = seed >>> 0;
  return () => { a = (a + 0x6d2b79f5) >>> 0; let t = a; t = Math.imul(t ^ (t >>> 15), t | 1); t ^= t + Math.imul(t ^ (t >>> 7), t | 61); return ((t ^ (t >>> 14)) >>> 0) / 4294967296; };
}

const blur = (id, sd) => `<filter id="${id}" x="-50%" y="-50%" width="200%" height="200%"><feGaussianBlur stdDeviation="${sd}"/></filter>`;
// a fine grain over the picture, against banding in the soft gradients
const grain = (op) => `<filter id="grain"><feTurbulence type="fractalNoise" baseFrequency=".9" numOctaves="2" seed="7" stitchTiles="stitch"/><feColorMatrix values="0 0 0 0 .5 0 0 0 0 .5 0 0 0 0 .5 0 0 0 ${op} 0"/></filter>`;
const grainRect = `<rect width="${W}" height="${H}" filter="url(#grain)"/>`;
const blobs = (list) => list.map(([x, y, r, c, o]) => `<circle cx="${x}" cy="${y}" r="${r}" fill="${c}" opacity="${o}"/>`).join('');
const svg = (defs, body) => `<svg xmlns="http://www.w3.org/2000/svg" width="${W}" height="${H}" viewBox="0 0 ${W} ${H}"><defs>${defs}</defs>${body}</svg>`;

// name → dark (a dark picture) and the drawing
const designs = {
  // warm reds and amber glowing out of the dark, with streaks of light
  ember: { dark: true, draw() {
    const r = rand(1);
    let streaks = '';
    for (let i = 0; i < 9; i++) {
      const x = 200 + r() * 1300, w = 2 + r() * 10, o = 0.05 + r() * 0.12;
      streaks += `<rect x="${x}" y="-300" width="${w}" height="1500" fill="url(#st)" opacity="${o.toFixed(2)}" transform="rotate(28 ${x} 450)"/>`;
    }
    return svg(blur('b', 110) + blur('s', 3) + grain(0.07) + '<linearGradient id="st" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="#fff" stop-opacity="0"/><stop offset=".5" stop-color="#ffd8b0"/><stop offset="1" stop-color="#fff" stop-opacity="0"/></linearGradient>',
      `<rect width="${W}" height="${H}" fill="#110909"/><g filter="url(#b)">${blobs([[300, 720, 380, '#e5484d', 0.9], [1270, 230, 300, '#f5a524', 0.75], [900, 650, 420, '#7f1d1d', 0.85], [720, 160, 220, '#fb7185', 0.4]])}</g><g filter="url(#s)">${streaks}</g>${grainRect}`);
  } },
  // stage curtains in deep red and violet under a spotlight
  velvet: { dark: true, draw() {
    let folds = '';
    for (let x = -60, i = 0; x < W + 60; x += 110, i++) {
      folds += `<rect x="${x}" y="0" width="${120 + (i % 3) * 18}" height="${H}" fill="url(#fold)" opacity="${(0.55 + (i % 4) * 0.12).toFixed(2)}"/>`;
    }
    return svg(blur('b', 90) + blur('f', 5) + grain(0.06) +
      '<linearGradient id="fold" x1="0" y1="0" x2="1" y2="0"><stop offset="0" stop-color="#1a0614"/><stop offset=".5" stop-color="#8a1c3f"/><stop offset="1" stop-color="#1a0614"/></linearGradient>' +
      '<linearGradient id="fall" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="#0c0612" stop-opacity="0"/><stop offset="1" stop-color="#0c0612"/></linearGradient>',
      `<rect width="${W}" height="${H}" fill="#0c0612"/><g filter="url(#f)">${folds}</g><rect width="${W}" height="${H}" fill="url(#fall)"/><g filter="url(#b)">${blobs([[820, 120, 260, '#ffd6e0', 0.32], [820, 860, 360, '#7c3aed', 0.45], [180, 300, 240, '#c026d3', 0.3]])}</g>${grainRect}`);
  } },
  // bands of teal, green and violet over a night sky
  aurora: { dark: true, draw() {
    const r = rand(3);
    let stars = '';
    for (let i = 0; i < 90; i++) stars += `<circle cx="${(r() * W).toFixed(0)}" cy="${(r() * H * 0.7).toFixed(0)}" r="${(0.6 + r() * 1.6).toFixed(1)}" fill="#fff" opacity="${(0.2 + r() * 0.5).toFixed(2)}"/>`;
    const band = (y, a, c, w, o) => `<path d="M-100 ${y} C 300 ${y - a}, 700 ${y + a}, 1000 ${y - a / 2} S 1500 ${y + a}, 1750 ${y - a}" fill="none" stroke="${c}" stroke-width="${w}" opacity="${o}"/>`;
    return svg(blur('b', 55) + blur('g', 120) + grain(0.06) + '<linearGradient id="sky" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="#020b12"/><stop offset="1" stop-color="#062a2e"/></linearGradient>',
      `<rect width="${W}" height="${H}" fill="url(#sky)"/>${stars}<g filter="url(#b)">${band(330, 160, '#14b8a6', 150, 0.75)}${band(470, 120, '#22c55e', 110, 0.55)}${band(250, 200, '#8b5cf6', 120, 0.55)}</g><g filter="url(#g)">${blobs([[1300, 800, 300, '#0f766e', 0.6]])}</g>${grainRect}`);
  } },
  // a floodlit pitch at night: mown stripes and two cones of light
  floodlight: { dark: true, draw() {
    let stripes = '';
    for (let i = 0; i < 12; i++) {
      const y0 = 470 + i * i * 4 + i * 6, y1 = 470 + (i + 1) * (i + 1) * 4 + (i + 1) * 6;
      stripes += `<rect x="0" y="${y0}" width="${W}" height="${y1 - y0}" fill="${i % 2 ? '#0d2a18' : '#0a2113'}"/>`;
    }
    const cone = (x, dir) => `<polygon points="${x},-40 ${x + dir * 120},-40 ${x + dir * 900},${H} ${x - dir * 300},${H}" fill="url(#cone)"/>`;
    return svg(blur('b', 100) + blur('c', 28) + grain(0.07) +
      '<linearGradient id="cone" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="#f4ffe0" stop-opacity=".42"/><stop offset="1" stop-color="#f4ffe0" stop-opacity="0"/></linearGradient>' +
      '<linearGradient id="air" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="#040b07"/><stop offset="1" stop-color="#0b2214"/></linearGradient>',
      `<rect width="${W}" height="${H}" fill="url(#air)"/>${stripes}<g filter="url(#b)">${blobs([[800, 700, 380, '#b6f23a', 0.28], [1350, 260, 220, '#38bdf8', 0.22]])}</g><g filter="url(#c)">${cone(160, 1)}${cone(1440, -1)}</g><path d="M0 ${H - 90} L ${W} ${H - 150}" stroke="#e8ffe0" stroke-opacity=".18" stroke-width="4"/>${grainRect}`);
  } },
  // lines of speed in electric blue
  velocity: { dark: true, draw() {
    const r = rand(5);
    let lines = '';
    for (let i = 0; i < 70; i++) {
      const y = r() * (H + 400) - 200, x = r() * W - 200, len = 250 + r() * 900, w = (1 + r() * 5).toFixed(1);
      const c = ['#3b82f6', '#22d3ee', '#e0f2fe'][Math.floor(r() * 3)];
      lines += `<rect x="${x.toFixed(0)}" y="${y.toFixed(0)}" width="${len.toFixed(0)}" height="${w}" rx="${w}" fill="${c}" opacity="${(0.15 + r() * 0.6).toFixed(2)}"/>`;
    }
    return svg(blur('b', 120) + blur('m', 1.5) + grain(0.06),
      `<rect width="${W}" height="${H}" fill="#060a18"/><g filter="url(#b)">${blobs([[1150, 380, 380, '#1d4ed8', 0.7], [350, 700, 300, '#0891b2', 0.45]])}</g><g filter="url(#m)" transform="rotate(-18 800 450)" style="mix-blend-mode:screen">${lines}</g>${grainRect}`);
  } },
  // bold stripes of lime and yellow on black
  volt: { dark: true, draw() {
    const band = (x, w, c) => `<polygon points="${x},${H + 50} ${x + w},${H + 50} ${x + w + 520},-50 ${x + 520},-50" fill="${c}"/>`;
    return svg(grain(0.08) + blur('b', 130),
      `<rect width="${W}" height="${H}" fill="#0a0a0a"/><g filter="url(#b)">${blobs([[1200, 450, 360, '#3f6212', 0.6]])}</g>${band(560, 150, '#b6f23a')}${band(760, 46, '#facc15')}${band(860, 300, '#1c1c1c')}${band(1210, 22, '#b6f23a')}${band(1290, 90, '#262626')}${band(1440, 220, '#facc15')}${grainRect}`);
  } },
  // a soft, light mesh in blue, cyan and lilac
  morning: { dark: false, draw() {
    return svg(blur('b', 150) + grain(0.035),
      `<rect width="${W}" height="${H}" fill="#f5f8ff"/><g filter="url(#b)">${blobs([[260, 200, 360, '#c4b5fd', 0.75], [1250, 180, 380, '#93c5fd', 0.9], [1050, 760, 360, '#a5f3fc', 0.85], [380, 820, 300, '#bfdbfe', 0.8], [800, 450, 260, '#ffffff', 0.9]])}</g>${grainRect}`);
  } },
  // calm shapes on warm paper: a green circle, a terracotta arc
  paper: { dark: false, draw() {
    return svg(blur('b', 140) + grain(0.09),
      `<rect width="${W}" height="${H}" fill="#f6f1e7"/><g filter="url(#b)">${blobs([[1300, 750, 360, '#e3cfa8', 0.8], [300, 150, 260, '#efe3cc', 0.9]])}</g><circle cx="1180" cy="380" r="250" fill="#1f5f4a"/><path d="M 820 760 A 420 420 0 0 1 1500 520" fill="none" stroke="#b4541a" stroke-width="38" stroke-linecap="round"/><circle cx="560" cy="330" r="70" fill="#d9c49c"/><circle cx="1440" cy="170" r="22" fill="#b4541a"/>${grainRect}`);
  } },
  // geometric blocks: violet, yellow and black, outlined
  blocks: { dark: false, draw() {
    const s = 'stroke="#111" stroke-width="8"';
    return svg(grain(0.05),
      `<rect width="${W}" height="${H}" fill="#f4f1fb"/>` +
      `<rect x="760" y="80" width="360" height="360" fill="#7c3aed" ${s}/><path d="M1120 440 A 360 360 0 0 1 1480 80 L 1480 440 Z" fill="#facc15" ${s}/>` +
      `<rect x="1120" y="440" width="360" height="360" fill="#111"/><circle cx="940" cy="620" r="180" fill="#facc15" ${s}/><path d="M760 800 L 760 440 L 1120 800 Z" fill="none" ${s}/>` +
      `<rect x="1300" y="560" width="120" height="120" fill="#f4f1fb"/><rect x="560" y="200" width="120" height="120" fill="#7c3aed" opacity=".25"/><circle cx="420" cy="660" r="60" fill="none" ${s}/>${grainRect}`);
  } },
  // hot pink to orange, a violet sun and a field of dots
  pop: { dark: false, draw() {
    let dots = '';
    for (let y = 30; y < H; y += 44) for (let x = 30; x < W; x += 44) {
      const d = Math.hypot(x - 1150, y - 430), rr = Math.max(0, 9 - d / 70);
      if (rr > 0.6) dots += `<circle cx="${x}" cy="${y}" r="${rr.toFixed(1)}" fill="#fff" opacity=".45"/>`;
    }
    return svg(grain(0.05) + '<linearGradient id="bg" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="#db2777"/><stop offset="1" stop-color="#fb923c"/></linearGradient><linearGradient id="sun" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="#7c3aed"/><stop offset="1" stop-color="#c026d3"/></linearGradient>',
      `<rect width="${W}" height="${H}" fill="url(#bg)"/>${dots}<circle cx="1150" cy="430" r="230" fill="url(#sun)"/><circle cx="1150" cy="430" r="300" fill="none" stroke="#fff" stroke-opacity=".5" stroke-width="3"/>${grainRect}`);
  } },
  // a quiet grid, cards and a line of amber, in navy on grey
  slate: { dark: false, draw() {
    let grid = '';
    for (let x = 0; x <= W; x += 80) grid += `<path d="M${x} 0V${H}" stroke="#1e3a8a" stroke-opacity=".07" stroke-width="1.5"/>`;
    for (let y = 0; y <= H; y += 80) grid += `<path d="M0 ${y}H${W}" stroke="#1e3a8a" stroke-opacity=".07" stroke-width="1.5"/>`;
    const card = (x, y, w, h) => `<rect x="${x}" y="${y}" width="${w}" height="${h}" rx="10" fill="#fff" stroke="#1e3a8a" stroke-opacity=".18" stroke-width="2"/>`;
    return svg(blur('b', 140) + grain(0.03),
      `<rect width="${W}" height="${H}" fill="#eef2f6"/><g filter="url(#b)">${blobs([[1300, 160, 360, '#1e3a8a', 0.28], [300, 820, 300, '#93a7cf', 0.35]])}</g>${grid}` +
      `${card(880, 240, 400, 240)}${card(1040, 400, 400, 280)}<rect x="1080" y="440" width="180" height="16" rx="8" fill="#1e3a8a" opacity=".55"/><rect x="1080" y="476" width="280" height="12" rx="6" fill="#1e3a8a" opacity=".2"/>` +
      `<path d="M 720 760 L 960 600 L 1120 680 L 1520 380" fill="none" stroke="#b45309" stroke-width="6" stroke-linejoin="round"/>${grainRect}`);
  } },
  // a dusk sky over layered hills, a low sun
  dusk: { dark: true, draw() {
    const hill = (y, a, c) => `<path d="M0 ${y} C 300 ${y - a}, 600 ${y + a / 2}, 900 ${y - a / 3} S 1400 ${y - a}, 1600 ${y - a / 2} V ${H} H 0 Z" fill="${c}"/>`;
    return svg(blur('b', 60) + grain(0.06) + '<linearGradient id="sky" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="#1e1b4b"/><stop offset=".45" stop-color="#7c3aed"/><stop offset=".75" stop-color="#f97316"/><stop offset="1" stop-color="#fdba74"/></linearGradient>',
      `<rect width="${W}" height="${H}" fill="url(#sky)"/><g filter="url(#b)"><circle cx="1080" cy="560" r="190" fill="#fde68a" opacity=".7"/></g><circle cx="1080" cy="560" r="120" fill="#fef3c7"/>${hill(640, 120, '#4c1d95')}${hill(720, 90, '#312e81')}${hill(800, 70, '#1e1b4b')}${grainRect}`);
  } },
};

// ---- the demo section pictures ---------------------------------------------------------
//
// For the features, devices, steps, rich text and call to action sections:
// scenes for the usual selling points, devices drawn as plain shapes, and
// screens of a made-up player app. They are shown as a 21:9 band and as a
// 4:3 tile, so what matters sits in the middle (x 200–1400, y 110–790).
// There is no text in them (they serve shops in every language): writing is
// drawn as bars, channel logos as plain shapes.

const pals = {
  dark: { bg: '#0b1020', bg2: '#151d3b', surface: '#141b33', surface2: '#1f2a4d', line: '#2c3866', text: '#e6ebff', muted: '#7f8bbd', accent: '#6d8bff', accent2: '#22d3ee', warm: '#f59e0b', live: '#f43f5e', frame: '#05070d' },
  light: { bg: '#eef2fa', bg2: '#dde5f6', surface: '#ffffff', surface2: '#e9eef8', line: '#d3dbec', text: '#1b2440', muted: '#a3aecb', accent: '#4f6bff', accent2: '#0ea5b7', warm: '#f59e0b', live: '#e11d48', frame: '#161b2b' },
};
// the colours of the made-up programmes and channels
const hues = [['#6d28d9', '#f472b6', '#fde68a'], ['#0e7490', '#22d3ee', '#ecfeff'], ['#b45309', '#f59e0b', '#fff7ed'], ['#15803d', '#86efac', '#f0fdf4'], ['#1d4ed8', '#93c5fd', '#eff6ff'], ['#be123c', '#fb7185', '#fff1f2'], ['#4338ca', '#a5b4fc', '#eef2ff'], ['#0f766e', '#5eead4', '#f0fdfa']];

let ids = 0;
const uid = (p) => `${p}${++ids}`;
const n = (v) => +v.toFixed(1);
// a line of writing
const bar = (x, y, w, h, c, o = 1) => `<rect x="${n(x)}" y="${n(y)}" width="${n(w)}" height="${n(h)}" rx="${n(h / 2)}" fill="${c}" opacity="${o}"/>`;
const box = (x, y, w, h, rx, fill, more = '') => `<rect x="${n(x)}" y="${n(y)}" width="${n(w)}" height="${n(h)}" rx="${rx}" fill="${fill}" ${more}/>`;
// a made-up programme still: a sky, a sun and hills in one of the hues
function scene(x, y, w, h, rx, k, sun = 0.3 + (k % 3) * 0.2) {
  const [a, b, c] = hues[k % hues.length], g = uid('sg'), cl = uid('sc');
  const hy = (f) => n(y + h * f);
  return `<defs><linearGradient id="${g}" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="${a}"/><stop offset="1" stop-color="${b}"/></linearGradient><clipPath id="${cl}"><rect x="${n(x)}" y="${n(y)}" width="${n(w)}" height="${n(h)}" rx="${rx}"/></clipPath></defs>` +
    `<g clip-path="url(#${cl})"><rect x="${n(x)}" y="${n(y)}" width="${n(w)}" height="${n(h)}" fill="url(#${g})"/>` +
    `<circle cx="${n(x + w * sun)}" cy="${hy(0.42)}" r="${n(h * 0.16)}" fill="${c}" opacity=".9"/>` +
    `<path d="M${n(x)} ${hy(0.7)} Q ${n(x + w * 0.3)} ${hy(0.48)} ${n(x + w * 0.55)} ${hy(0.68)} T ${n(x + w)} ${hy(0.6)} V ${n(y + h)} H ${n(x)} Z" fill="${a}" opacity=".85"/>` +
    `<path d="M${n(x)} ${hy(0.85)} Q ${n(x + w * 0.4)} ${hy(0.7)} ${n(x + w * 0.7)} ${hy(0.84)} T ${n(x + w)} ${hy(0.8)} V ${n(y + h)} H ${n(x)} Z" fill="#000" opacity=".25"/></g>`;
}
// a made-up channel logo: a plain shape
function glyph(k, cx, cy, s, c) {
  switch (k % 5) {
    case 0: return `<circle cx="${n(cx)}" cy="${n(cy)}" r="${n(s * 0.42)}" fill="${c}"/>`;
    case 1: return `<polygon points="${n(cx)},${n(cy - s * 0.45)} ${n(cx + s * 0.45)},${n(cy + s * 0.38)} ${n(cx - s * 0.45)},${n(cy + s * 0.38)}" fill="${c}"/>`;
    case 2: return `<rect x="${n(cx - s * 0.32)}" y="${n(cy - s * 0.32)}" width="${n(s * 0.64)}" height="${n(s * 0.64)}" rx="${n(s * 0.08)}" fill="${c}" transform="rotate(45 ${n(cx)} ${n(cy)})"/>`;
    case 3: return `<circle cx="${n(cx)}" cy="${n(cy)}" r="${n(s * 0.34)}" fill="none" stroke="${c}" stroke-width="${n(s * 0.16)}"/>`;
    default: return `<rect x="${n(cx - s * 0.42)}" y="${n(cy - s * 0.16)}" width="${n(s * 0.84)}" height="${n(s * 0.32)}" rx="${n(s * 0.16)}" fill="${c}"/>`;
  }
}
const play = (cx, cy, s, c) => `<polygon points="${n(cx - s * 0.32)},${n(cy - s * 0.42)} ${n(cx + s * 0.45)},${n(cy)} ${n(cx - s * 0.32)},${n(cy + s * 0.42)}" fill="${c}"/>`;
const check = (cx, cy, s, c, w) => `<path d="M${n(cx - s * 0.4)} ${n(cy)} L ${n(cx - s * 0.1)} ${n(cy + s * 0.3)} L ${n(cx + s * 0.45)} ${n(cy - s * 0.32)}" fill="none" stroke="${c}" stroke-width="${w}" stroke-linecap="round" stroke-linejoin="round"/>`;
// a soft background: the base, two glows and the grain
const backdrop = (p, glows) => `<rect width="${W}" height="${H}" fill="${p.bg}"/><g filter="url(#b)">${blobs(glows)}</g>`;
const shadow = (id, dy, sd, o) => `<filter id="${id}" filterUnits="userSpaceOnUse" x="-1600" y="-900" width="4800" height="2700"><feDropShadow dx="0" dy="${dy}" stdDeviation="${sd}" flood-color="#0a1030" flood-opacity="${o}"/></filter>`;
// the screen of the made-up app, drawn at 1600×900 and placed anywhere
const screenAt = (x, y, w, h, inner, align = 'xMid') => `<svg x="${n(x)}" y="${n(y)}" width="${n(w)}" height="${n(h)}" viewBox="0 0 1600 900" preserveAspectRatio="${align}YMin slice" overflow="hidden">${inner}</svg>`;

// the app's screens, 1600×900
const app = {
  // the home screen: a banner and rows of programmes
  home(p) {
    let s = box(0, 0, 1600, 900, 0, p.bg) + glyph(0, 70, 60, 44, p.accent) + bar(110, 50, 120, 20, p.text, 0.9);
    for (let i = 0; i < 4; i++) s += bar(420 + i * 150, 52, 100, 16, i ? p.muted : p.text, i ? 0.7 : 1);
    s += `<circle cx="1530" cy="60" r="24" fill="${p.surface2}"/>` + scene(60, 120, 1480, 420, 22, 0, 0.74) +
      `<rect x="60" y="120" width="1480" height="420" rx="22" fill="url(#hfade)"/>` +
      bar(120, 330, 420, 36, '#fff') + bar(120, 386, 300, 18, '#fff', 0.75) + bar(120, 416, 240, 18, '#fff', 0.75) + box(120, 460, 190, 54, 27, p.accent) + play(165, 487, 26, '#fff') + bar(195, 480, 90, 14, '#fff');
    s += bar(60, 586, 220, 20, p.text, 0.9);
    for (let i = 0; i < 5; i++) s += scene(60 + i * 302, 626, 280, 158, 14, i + 1);
    s += bar(60, 820, 200, 20, p.text, 0.9);
    for (let i = 0; i < 5; i++) s += box(60 + i * 302, 860, 280, 80, 14, p.surface2);
    return `<defs><linearGradient id="hfade" x1="0" y1="0" x2="1" y2="0"><stop offset="0" stop-color="#000" stop-opacity=".6"/><stop offset=".6" stop-color="#000" stop-opacity="0"/></linearGradient></defs>${s}`;
  },
  // the player: a programme playing, the controls over it
  player(p) {
    let s = scene(0, 0, 1600, 900, 0, 4, 0.24) + `<rect width="1600" height="900" fill="url(#pfade)"/>`;
    s += box(50, 44, 300, 76, 18, '#000', 'opacity=".35"') + box(66, 58, 48, 48, 12, '#fff', 'opacity=".95"') + glyph(2, 90, 82, 30, hues[4][0]) + bar(132, 66, 150, 16, '#fff') + bar(132, 92, 100, 12, '#fff', 0.7);
    s += box(1440, 52, 110, 40, 20, p.live) + `<circle cx="1466" cy="72" r="7" fill="#fff"/>` + bar(1482, 66, 52, 12, '#fff');
    s += bar(60, 720, 380, 30, '#fff') + bar(60, 764, 240, 16, '#fff', 0.7);
    s += bar(60, 820, 1480, 10, '#fff', 0.3) + bar(60, 820, 1000, 10, p.accent) + `<circle cx="1060" cy="825" r="16" fill="#fff"/>`;
    s += `<circle cx="800" cy="450" r="70" fill="#000" opacity=".35"/><circle cx="800" cy="450" r="70" fill="none" stroke="#fff" stroke-opacity=".8" stroke-width="4"/>` + play(806, 450, 64, '#fff');
    for (let i = 0; i < 5; i++) s += box(1330 + i * 24, 770 - i * 8, 14, 16 + i * 8, 4, '#fff', `opacity="${i < 3 ? 0.9 : 0.35}"`);
    return `<defs><linearGradient id="pfade" x1="0" y1="0" x2="0" y2="1"><stop offset=".55" stop-color="#000" stop-opacity="0"/><stop offset="1" stop-color="#000" stop-opacity=".75"/></linearGradient></defs>${s}`;
  },
  // the channel list beside a preview of the selected channel
  channels(p) {
    let s = box(0, 0, 1600, 900, 0, p.bg) + box(0, 0, 560, 900, 0, p.surface) + bar(50, 50, 200, 22, p.text) + box(50, 100, 460, 54, 27, p.surface2);
    for (let i = 0; i < 7; i++) {
      const y = 186 + i * 100, sel = i === 2;
      if (sel) s += box(30, y - 6, 500, 92, 18, p.accent, 'opacity=".14"') + box(30, y - 6, 8, 92, 4, p.accent);
      s += bar(62, y + 32, 34, 16, p.muted, 0.8) + box(118, y + 4, 72, 72, 16, hues[i % hues.length][0]) + glyph(i, 154, y + 40, 40, '#fff') +
        bar(214, y + 18, 150 + ((i * 47) % 120), 18, p.text, 0.9) + bar(214, y + 50, 110 + ((i * 31) % 90), 12, p.muted, 0.8) + bar(214, y + 70, 220, 5, p.line) + bar(214, y + 70, 40 + ((i * 53) % 170), 5, p.accent2);
    }
    s += scene(620, 50, 930, 523, 22, 2) + box(1460, 80, 60, 30, 15, p.live) + bar(620, 610, 460, 32, p.text) + bar(620, 662, 300, 18, p.muted) +
      bar(620, 716, 930, 8, p.line) + bar(620, 716, 560, 8, p.accent);
    for (let i = 0; i < 3; i++) s += box(620 + i * 318, 760, 296, 90, 16, p.surface) + bar(648 + i * 318, 790, 120, 14, p.text, 0.8) + bar(648 + i * 318, 818, 190, 10, p.muted, 0.8);
    return s;
  },
  // the programme guide: channels down, time across, now as a line
  guide(p) {
    const r = rand(21);
    let s = box(0, 0, 1600, 900, 0, p.bg) + scene(40, 36, 460, 258, 18, 6) + bar(540, 70, 480, 34, p.text) + bar(540, 126, 360, 16, p.muted) + bar(540, 156, 300, 16, p.muted) + box(540, 210, 180, 54, 27, p.accent) + box(740, 210, 180, 54, 27, p.surface2);
    for (let i = 0; i < 5; i++) s += bar(300 + i * 260, 334, 70, 14, p.muted);
    for (let i = 0; i < 5; i++) {
      const y = 370 + i * 104;
      s += box(40, y, 220, 92, 14, p.surface) + glyph(i + 1, 96, y + 46, 42, hues[(i + 3) % hues.length][1]) + bar(136, y + 38, 90, 16, p.text, 0.8);
      for (let x = 272; x < 1560;) {
        let w = Math.min(1560 - x, 170 + Math.floor(r() * 300));
        if (1560 - x - w < 140) w = 1560 - x;
        const on = x < 820 && x + w > 820;
        s += box(x, y, w - 12, 92, 14, on ? (i === 1 ? p.accent : p.surface2) : p.surface, on && i !== 1 ? `stroke="${p.line}" stroke-width="2"` : '');
        s += bar(x + 22, y + 28, Math.max(40, Math.min(w - 70, 90 + r() * 140)), 16, on && i === 1 ? '#fff' : p.text, on ? 0.95 : 0.6) + bar(x + 22, y + 56, Math.max(30, Math.min(w - 90, 60 + r() * 60)), 11, on && i === 1 ? '#fff' : p.muted, 0.7);
        x += w;
      }
    }
    s += `<path d="M820 326 V 880" stroke="${p.live}" stroke-width="4"/><circle cx="820" cy="326" r="10" fill="${p.live}"/>`;
    return s;
  },
};
// the app on a phone, upright (450×900)
function phoneApp(p) {
  let s = box(0, 0, 450, 900, 0, p.bg) + scene(0, 0, 450, 254, 0, 4, 0.2) + play(225, 127, 50, '#fff') + bar(24, 280, 260, 22, p.text) + bar(24, 316, 180, 14, p.muted);
  s += bar(24, 346, 402, 6, p.line) + bar(24, 346, 250, 6, p.accent);
  for (let i = 0; i < 5; i++) {
    const y = 384 + i * 100;
    s += box(24, y, 402, 86, 16, p.surface) + box(40, y + 15, 56, 56, 14, hues[(i + 1) % hues.length][0]) + glyph(i + 1, 68, y + 43, 30, '#fff') + bar(112, y + 26, 160 + ((i * 41) % 90), 15, p.text, 0.85) + bar(112, y + 52, 110, 11, p.muted);
  }
  return s;
}

// a window around a screen of the app (for the app pictures)
const appWindow = (p, inner) => `<g filter="url(#sh)">${box(232, 128, 1136, 644, 26, p.frame)}</g>${box(232, 128, 1136, 644, 26, p.frame)}${screenAt(244, 140, 1112, 620, inner)}`;
const devices = {
  tv: (p, x, y, w, inner) => {
    const h = w * 9 / 16;
    return `<g filter="url(#sh)">${box(x, y, w, h, 14, p.frame)}</g>${screenAt(x + 12, y + 12, w - 24, h - 24, inner)}` +
      box(x + w / 2 - w * 0.09, y + h, w * 0.18, w * 0.03, 4, p.frame) + box(x + w / 2 - w * 0.2, y + h + w * 0.03, w * 0.4, w * 0.012, 4, p.frame);
  },
  laptop: (p, x, y, w, inner) => {
    const h = w * 0.62;
    return `<g filter="url(#sh)">${box(x, y, w, h, w * 0.025, p.frame)}</g>${screenAt(x + w * 0.025, y + w * 0.025, w * 0.95, h - w * 0.05, inner)}` +
      `<path d="M${n(x - w * 0.09)} ${n(y + h)} H ${n(x + w * 1.09)} L ${n(x + w * 1.05)} ${n(y + h + w * 0.045)} H ${n(x - w * 0.05)} Z" fill="${p.frame}"/>` + box(x + w * 0.42, y + h, w * 0.16, w * 0.012, 3, '#3a4262');
  },
  tablet: (p, x, y, w, h, inner) => `<g filter="url(#sh)">${box(x, y, w, h, 34, p.frame)}</g>${screenAt(x + 18, y + 18, w - 36, h - 36, inner, 'xMin')}`,
  phone: (p, x, y, w, h) => {
    const cl = uid('pc');
    return `<g filter="url(#sh)">${box(x, y, w, h, 38, p.frame)}</g><defs><clipPath id="${cl}"><rect x="${x + 10}" y="${y + 10}" width="${w - 20}" height="${h - 20}" rx="30"/></clipPath></defs>` +
      `<g clip-path="url(#${cl})"><svg x="${x + 10}" y="${y + 10}" width="${w - 20}" height="${h - 20}" viewBox="0 0 450 900" preserveAspectRatio="xMidYMin slice">${phoneApp(p)}</svg></g>` + box(x + w / 2 - 30, y + 18, 60, 14, 7, p.frame);
  },
};
// a section picture: its purpose, dark or light, and the drawing
const section = (purpose, dark, draw) => ({ purpose, dark, draw() {
  ids = 0;
  const p = pals[dark ? 'dark' : 'light'];
  const [defs, body] = draw(p);
  return svg(blur('b', 130) + shadow('sh', 24, 28, dark ? 0.6 : 0.22) + grain(dark ? 0.05 : 0.03) + defs, body + grainRect);
} });

Object.assign(designs, {
  // ---- features
  // many channels: a wall of channel tiles, one lit up
  'feat-channels': section('features', true, (p) => {
    let tiles = '';
    for (let row = 0; row < 4; row++) for (let col = 0; col < 7; col++) {
      const x = 279 + col * 152, y = 225 + row * 118, k = row * 7 + col, d = Math.hypot(col - 3, (row - 1.5) * 1.6);
      if (row === 1 && col === 3) continue;
      tiles += `<g opacity="${Math.max(0.25, 1 - d * 0.2).toFixed(2)}">${box(x, y, 130, 96, 16, p.surface2)}${glyph(k, x + 65, y + 48, 44, hues[k % hues.length][1])}</g>`;
    }
    const lit = `<g filter="url(#sh)">${box(694, 307, 212, 156, 24, p.accent)}</g><circle cx="800" cy="385" r="150" fill="${p.accent}" opacity=".25" filter="url(#b)"/>${box(694, 307, 212, 156, 24, p.accent)}${glyph(0, 800, 385, 76, '#fff')}`;
    return ['', backdrop(p, [[420, 260, 300, '#3b2a8a', 0.6], [1200, 680, 320, '#0e4f6b', 0.6]]) + tiles + lit];
  }),
  // picture quality: the same picture coarse on the left and sharp on the right
  'feat-quality': section('features', true, (p) => {
    // the picture as colour at a point (u, v in 0..1)
    const mix = (a, b, t) => a.map((c, i) => c + (b[i] - c) * t);
    const sky = [[30, 27, 75], [124, 58, 237], [244, 114, 182], [253, 186, 116]];
    const hill1 = (u) => 0.64 + 0.06 * Math.sin(u * 6 + 1), hill2 = (u) => 0.78 + 0.05 * Math.sin(u * 9 + 3);
    const [su, sv, sr, glow] = [0.47, 0.33, 0.11, 0.21];
    const col = (u, v) => {
      const sun = Math.hypot((u - su) * 1.78, v - sv);
      if (v > hill2(u)) return [30, 27, 75];
      if (v > hill1(u)) return [76, 29, 149];
      if (sun < sr) return [254, 243, 199];
      const t = Math.min(2.999, v / 0.64 * 3), i = Math.floor(t);
      const c = mix(sky[i], sky[i + 1], t - i);
      return sun < glow ? mix([253, 230, 138], c, (sun - sr) / (glow - sr)) : c;
    };
    // the coarse half: big cells of the picture's colour
    const fx = 280, fy = 157, fw = 1040, fh = 585, cells = (size, x1) => {
      let s = '';
      for (let y = 0; y < fh; y += size) for (let x = 0; x < x1; x += size) {
        const [r, g, b] = col((x + size / 2) / fw, (y + size / 2) / fh).map((c) => Math.round(c));
        s += `<rect x="${fx + x}" y="${fy + y}" width="${Math.min(size, x1 - x) + 0.6}" height="${size + 0.6}" fill="rgb(${r},${g},${b})"/>`;
      }
      return s;
    };
    // the sharp half: the same picture drawn
    const hill = (f, c) => {
      let d = `M${fx} ${n(fy + fh * f(0))}`;
      for (let u = 0.02; u <= 1.001; u += 0.02) d += ` L ${n(fx + fw * u)} ${n(fy + fh * f(u))}`;
      return `<path d="${d} V ${fy + fh} H ${fx} Z" fill="${c}"/>`;
    };
    const rgb = (c) => `rgb(${c.join(',')})`;
    const defs = '<clipPath id="qf"><rect x="280" y="157" width="1040" height="585" rx="18"/></clipPath><clipPath id="qr"><rect x="800" y="157" width="520" height="585"/></clipPath>' +
      `<linearGradient id="qsky" gradientUnits="userSpaceOnUse" x1="0" y1="${fy}" x2="0" y2="${n(fy + fh * 0.64)}">${sky.map((c, i) => `<stop offset="${n(i / 3 * 100)}%" stop-color="${rgb(c)}"/>`).join('')}</linearGradient>` +
      `<radialGradient id="qglow" gradientUnits="userSpaceOnUse" cx="${n(fx + fw * su)}" cy="${n(fy + fh * sv)}" r="${n(fh * glow)}"><stop offset="${n(sr / glow * 100)}%" stop-color="#fde68a"/><stop offset="100%" stop-color="#fde68a" stop-opacity="0"/></radialGradient>`;
    const sharp = `<rect x="${fx}" y="${fy}" width="${fw}" height="${fh}" fill="url(#qsky)"/><circle cx="${n(fx + fw * su)}" cy="${n(fy + fh * sv)}" r="${n(fh * glow)}" fill="url(#qglow)"/>` +
      `<circle cx="${n(fx + fw * su)}" cy="${n(fy + fh * sv)}" r="${n(fh * sr)}" fill="#fef3c7"/>${hill(hill1, rgb([76, 29, 149]))}${hill(hill2, rgb([30, 27, 75]))}`;
    return [defs, backdrop(p, [[300, 200, 300, '#3b2a8a', 0.55], [1300, 720, 320, '#7c2d5a', 0.5]]) +
      `<g filter="url(#sh)">${box(268, 145, 1064, 609, 26, p.frame)}</g>${box(268, 145, 1064, 609, 26, p.frame)}` +
      `<g clip-path="url(#qf)">${cells(52, 520)}<g clip-path="url(#qr)">${sharp}</g></g>` +
      `<path d="M800 145 V 754" stroke="#fff" stroke-width="5"/><circle cx="800" cy="450" r="40" fill="#fff"/>` +
      `<path d="M786 434 L 770 450 L 786 466 M814 434 L 830 450 L 814 466" fill="none" stroke="${p.bg}" stroke-width="6" stroke-linecap="round" stroke-linejoin="round"/>`];
  }),
  // works everywhere: a TV, a laptop, a tablet and a phone showing the same
  'feat-everywhere': section('features', false, (p) => {
    const pic = (k) => scene(0, 0, 1600, 900, 0, k) + play(800, 450, 220, '#fff');
    const arc = (d) => `<path d="${d}" fill="none" stroke="${p.accent}" stroke-opacity=".45" stroke-width="4" stroke-dasharray="2 14" stroke-linecap="round"/>`;
    return ['', backdrop(p, [[400, 250, 320, '#c7d2fe', 0.8], [1250, 700, 340, '#a5f3fc', 0.7]]) +
      arc('M560 520 C 460 560, 420 600, 410 640') + arc('M1050 520 C 1120 560, 1150 590, 1160 610') +
      devices.tv(p, 480, 160, 640, pic(0)) + devices.laptop(p, 1010, 560, 300, pic(0)) + devices.tablet(p, 600, 555, 380, 230, pic(0)) +
      `<g filter="url(#sh)">${box(330, 460, 150, 300, 26, p.frame)}</g>${box(330, 460, 150, 300, 26, p.frame)}${screenAt(338, 468, 134, 284, pic(0))}`];
  }),
  // support: a chat with the help desk
  'feat-support': section('features', false, (p) => {
    const me = (y, w) => box(1100 - w, y, w, 64, 24, p.accent) + bar(1124 - w, y + 18, w - 60, 12, '#fff', 0.9) + bar(1124 - w, y + 38, (w - 60) * 0.6, 10, '#fff', 0.7);
    const them = (y, w) => box(540, y, w, 64, 24, p.surface2) + bar(564, y + 18, w - 60, 12, p.text, 0.6) + bar(564, y + 38, (w - 60) * 0.7, 10, p.muted, 0.9);
    const head = `<circle cx="560" cy="270" r="34" fill="${p.accent2}"/><circle cx="560" cy="260" r="12" fill="#fff"/><path d="M538 290 a 22 18 0 0 1 44 0" fill="#fff"/><circle cx="586" cy="294" r="8" fill="#22c55e" stroke="#fff" stroke-width="3"/>`;
    return ['', backdrop(p, [[350, 300, 300, '#c7d2fe', 0.8], [1280, 660, 300, '#99f6e4', 0.7]]) +
      `<g filter="url(#sh)">${box(480, 200, 680, 520, 28, p.surface)}</g>${box(480, 200, 680, 520, 28, p.surface)}` +
      head + bar(612, 254, 160, 16, p.text, 0.85) + bar(612, 280, 100, 12, p.muted) + `<path d="M480 340 H 1160" stroke="${p.line}" stroke-width="2"/>` +
      them(370, 360) + me(456, 300) + them(542, 420) + box(540, 632, 110, 48, 24, p.surface2) + [570, 595, 620].map((x, i) => `<circle cx="${x}" cy="656" r="7" fill="${p.muted}" opacity="${1 - i * 0.25}"/>`).join('') +
      // a headset and a tick around it
      `<g filter="url(#sh)"><circle cx="420" cy="250" r="70" fill="${p.accent}"/></g><path d="M385 262 v -14 a 35 35 0 0 1 70 0 v 14" fill="none" stroke="#fff" stroke-width="9" stroke-linecap="round"/>${box(374, 252, 20, 34, 8, '#fff')}${box(446, 252, 20, 34, 8, '#fff')}<path d="M456 286 q 0 22 -30 22" fill="none" stroke="#fff" stroke-width="6" stroke-linecap="round"/>` +
      `<g filter="url(#sh)"><circle cx="1200" cy="650" r="58" fill="#22c55e"/></g>${check(1200, 650, 60, '#fff', 11)}`];
  }),
  // secure payment: a card (of no bank) and a shield
  'feat-payment': section('features', true, (p) => {
    const defs = '<linearGradient id="card" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="#6d28d9"/><stop offset="1" stop-color="#1d4ed8"/></linearGradient>' +
      '<linearGradient id="card2" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="#0f766e"/><stop offset="1" stop-color="#164e63"/></linearGradient>' +
      '<linearGradient id="shield" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="#2dd4bf"/><stop offset="1" stop-color="#0e7490"/></linearGradient>';
    const card = (fill, x, y, deg, face) => `<g transform="rotate(${deg} ${x + 280} ${y + 175})"><g filter="url(#sh)">${box(x, y, 560, 350, 30, fill)}</g>${face ? face(x, y) : ''}</g>`;
    const face = (x, y) => box(x + 50, y + 90, 86, 66, 12, '#fcd34d') + `<path d="M${x + 50} ${y + 112} h 86 M${x + 50} ${y + 134} h 86 M${x + 93} ${y + 90} v 66" stroke="#b45309" stroke-width="2.5" opacity=".7"/>` +
      [0, 1, 2].map((i) => `<path d="M${x + 170 + i * 16} ${y + 98 + i * -6} a ${26 + i * 16} ${26 + i * 16} 0 0 1 0 ${50 + i * 12}" fill="none" stroke="#fff" stroke-opacity=".7" stroke-width="5" stroke-linecap="round"/>`).join('') +
      [0, 1, 2, 3].map((g) => [0, 1, 2, 3].map((d) => `<circle cx="${x + 60 + g * 120 + d * 22}" cy="${y + 220}" r="7" fill="#fff" opacity=".9"/>`).join('')).join('') +
      bar(x + 50, y + 275, 190, 18, '#fff', 0.75) + bar(x + 400, y + 275, 100, 18, '#fff', 0.75) + `<circle cx="${x + 480}" cy="${y + 70}" r="46" fill="#fff" opacity=".12"/>`;
    return [defs, backdrop(p, [[500, 300, 320, '#4c1d95', 0.7], [1150, 650, 300, '#0e7490', 0.55]]) +
      card('url(#card2)', 470, 230, 10) + card('url(#card)', 400, 290, -8, face) +
      `<g filter="url(#sh)"><path d="M1130 380 L 1250 425 V 530 C 1250 610 1195 660 1130 690 C 1065 660 1010 610 1010 530 V 425 Z" fill="url(#shield)"/></g>${check(1130, 535, 120, '#fff', 18)}` +
      `<g transform="translate(390 200)"><path d="M28 50 v -18 a 26 26 0 0 1 52 0 v 18" fill="none" stroke="${p.warm}" stroke-width="10"/>${box(12, 48, 84, 66, 14, p.warm)}<circle cx="54" cy="78" r="9" fill="${p.bg}"/>${box(50, 80, 8, 18, 4, p.bg)}</g>`];
  }),
  // catch-up: a rewind round a play button, over a timeline of past programmes
  'feat-catchup': section('features', false, (p) => {
    // the ring runs clockwise from just right of the top round to just left
    // of it; the head at its start points back, anticlockwise
    const cx = 800, cy = 350, R = 165, rad = (a) => a * Math.PI / 180, pt = (a, r = R) => [n(cx + r * Math.cos(rad(a))), n(cy + r * Math.sin(rad(a)))];
    const a0 = -62, a1 = 232, [sx, sy] = pt(a0), [ex, ey] = pt(a1), [tx, ty] = [Math.sin(rad(a0)), -Math.cos(rad(a0))];
    const head = [[sx + tx * 40, sy + ty * 40], pt(a0, R + 28), pt(a0, R - 28)].map(([x, y]) => `${n(x)},${n(y)}`).join(' ');
    let marks = '';
    for (let i = 0; i <= 24; i++) marks += `<path d="M${320 + i * 40} 700 v ${i % 4 ? 10 : 22}" stroke="${p.muted}" stroke-width="3"/>`;
    return ['', backdrop(p, [[380, 300, 300, '#c7d2fe', 0.85], [1240, 620, 320, '#fde68a', 0.6]]) +
      `<g filter="url(#sh)"><circle cx="${cx}" cy="${cy}" r="112" fill="${p.accent}"/></g>${play(cx + 8, cy, 120, '#fff')}` +
      `<path d="M${sx} ${sy} A ${R} ${R} 0 1 1 ${ex} ${ey}" fill="none" stroke="${p.accent}" stroke-width="16" stroke-linecap="round"/><polygon points="${head}" fill="${p.accent}" stroke="${p.accent}" stroke-width="6" stroke-linejoin="round"/>` +
      [0, 1, 2, 3, 4].map((i) => { const x = 322 + i * 196; return `<g filter="url(#sh)">${box(x, 562, 176, 99, 14, p.surface)}</g>${scene(x, 562, 176, 99, 14, i + 2)}${i > 3 ? box(x, 562, 176, 99, 14, p.bg, 'opacity=".55"') : ''}`; }).join('') +
      bar(320, 686, 960, 10, p.line) + bar(320, 686, 640, 10, p.warm) + marks + `<circle cx="960" cy="691" r="18" fill="#fff" stroke="${p.warm}" stroke-width="6"/>`];
  }),

  // ---- devices
  // a TV on its stand, showing the app's home screen
  'device-tv': section('devices', true, (p) => ['', backdrop(p, [[800, 420, 420, '#3b3a9a', 0.6], [1350, 760, 260, '#0e4f6b', 0.5]]) +
    `<ellipse cx="800" cy="760" rx="520" ry="34" fill="#000" opacity=".45" filter="url(#b)"/>` + devices.tv(p, 330, 150, 940, app.home(pals.dark))]),
  // a tablet and a phone with the app
  'device-mobile': section('devices', false, (p) => ['', backdrop(p, [[420, 260, 320, '#c7d2fe', 0.85], [1250, 700, 320, '#a5f3fc', 0.75]]) +
    devices.tablet(p, 300, 175, 760, 530, app.home(pals.light)) + devices.phone(p, 1010, 250, 270, 540)]),
  // a set-top box and its remote under a TV
  'device-box': section('devices', true, (p) => {
    const defs = '<linearGradient id="top" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="#2a3358"/><stop offset="1" stop-color="#151b33"/></linearGradient>';
    let remote = box(0, 0, 104, 360, 50, '#1b2240', `stroke="${p.line}" stroke-width="2"`) + `<circle cx="52" cy="70" r="30" fill="${p.surface2}"/><circle cx="52" cy="70" r="12" fill="${p.accent}"/>`;
    for (let i = 0; i < 6; i++) remote += `<circle cx="${30 + (i % 2) * 44}" cy="${140 + Math.floor(i / 2) * 44}" r="13" fill="${p.surface2}"/>`;
    remote += box(30, 290, 44, 14, 7, p.live);
    return [defs, backdrop(p, [[760, 300, 380, '#3b3a9a', 0.55], [1250, 700, 280, '#0e4f6b', 0.6]]) +
      devices.tv(p, 440, 120, 720, app.player(pals.dark)) +
      `<ellipse cx="800" cy="730" rx="360" ry="26" fill="#000" opacity=".5" filter="url(#b)"/>` +
      `<g filter="url(#sh)"><path d="M520 640 L 560 600 H 1040 L 1080 640 Z" fill="url(#top)"/>${box(520, 638, 560, 80, 14, '#0d1226')}</g><path d="M520 640 L 560 600 H 1040 L 1080 640 Z" fill="url(#top)"/>${box(520, 638, 560, 80, 14, '#0d1226')}` +
      `<circle cx="580" cy="678" r="7" fill="${p.accent2}"/><circle cx="580" cy="678" r="18" fill="${p.accent2}" opacity=".25"/>` + [0, 1, 2, 3, 4, 5].map((i) => box(900 + i * 24, 664, 10, 28, 5, '#232b4d')).join('') +
      [0, 1].map((i) => `<path d="M${770 - i * 22} ${590 - i * 22} a ${40 + i * 30} ${40 + i * 30} 0 0 1 ${60 + i * 44} 0" fill="none" stroke="${p.accent2}" stroke-opacity="${0.7 - i * 0.2}" stroke-width="5" stroke-linecap="round"/>`).join('') +
      `<g transform="translate(1170 400) rotate(14)" filter="url(#sh)">${remote}</g>`];
  }),
  // a laptop playing a programme
  'device-laptop': section('devices', false, (p) => ['', backdrop(p, [[420, 300, 320, '#c7d2fe', 0.8], [1220, 680, 320, '#bae6fd', 0.8]]) +
    `<ellipse cx="800" cy="770" rx="560" ry="22" fill="#1b2440" opacity=".18" filter="url(#b)"/>` + devices.laptop(p, 360, 150, 880, app.player(pals.dark))]),

  // ---- app screens
  'app-player': section('app', true, (p) => ['', backdrop(p, [[400, 250, 320, '#1e3a8a', 0.6], [1250, 700, 320, '#0e7490', 0.5]]) + appWindow(p, app.player(p))]),
  'app-channels': section('app', false, (p) => ['', backdrop(p, [[380, 250, 320, '#c7d2fe', 0.85], [1250, 700, 320, '#fde68a', 0.6]]) + appWindow(p, app.channels(p))]),
  'app-guide': section('app', true, (p) => ['', backdrop(p, [[380, 250, 320, '#4c1d95', 0.6], [1260, 700, 320, '#0e4f6b', 0.55]]) + appWindow(p, app.guide(p))]),
  'app-home': section('app', false, (p) => ['', backdrop(p, [[380, 250, 320, '#a5b4fc', 0.8], [1250, 700, 320, '#a5f3fc', 0.75]]) + appWindow(p, app.home(p))]),
});

// ---- Chrome ----------------------------------------------------------------------------

async function withChrome(fn) {
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'sfart-'));
  const proc = spawn(chrome, ['--headless=new', '--no-sandbox', '--hide-scrollbars', '--force-color-profile=srgb', '--remote-debugging-port=0', `--user-data-dir=${tmp}`, 'about:blank'], { stdio: ['ignore', 'ignore', 'pipe'] });
  const wsUrl = await new Promise((resolve, reject) => {
    let err = '';
    proc.stderr.on('data', (d) => { err += d; const m = err.match(/DevTools listening on (ws:\/\/\S+)/); if (m) resolve(m[1]); });
    proc.on('exit', () => reject(new Error('storefront-art: Chrome did not start\n' + err)));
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
  try {
    const { targetId } = await send('Target.createTarget', { url: 'about:blank' });
    const { sessionId } = await send('Target.attachToTarget', { targetId, flatten: true });
    const s = (method, params) => send(method, params, sessionId);
    // open a page and wait until it and its fonts are there
    const open = async (url, width, height) => {
      await s('Emulation.setDeviceMetricsOverride', { width, height, deviceScaleFactor: 1, mobile: false });
      await s('Page.navigate', { url });
      await s('Runtime.evaluate', { expression: 'new Promise((r) => (document.readyState === "complete" ? r() : addEventListener("load", r))).then(() => document.fonts.ready).then(() => new Promise((r) => setTimeout(r, 300)))', awaitPromise: true });
    };
    const shot = async (format, quality, width, height, scale = 1) =>
      Buffer.from((await s('Page.captureScreenshot', { format, quality, clip: { x: 0, y: 0, width, height, scale } })).data, 'base64');
    await fn({ open, shot, tmp });
  } finally {
    ws.close();
    proc.kill();
    fs.rmSync(tmp, { recursive: true, force: true });
  }
}

const kb = (b) => `${Math.round(b.length / 1024)} KB`;

if (job === 'heroes') {
  const out = path.join(core, 'internal/storefront/heroes');
  const only = process.argv.slice(3);
  for (const name of only) if (!designs[name]) throw new Error(`storefront-art: no picture ${name}`);
  await withChrome(async ({ open, shot, tmp }) => {
    for (const [name, d] of Object.entries(designs).filter(([name]) => !only.length || only.includes(name))) {
      const page = path.join(tmp, `${name}.html`);
      fs.writeFileSync(page, `<!doctype html><html><head><style>*{margin:0}html,body{width:${W}px;height:${H}px;overflow:hidden}svg{display:block}</style></head><body>${d.draw()}</body></html>`);
      await open(pathToFileURL(page).href, W, H);
      const webp = await shot('webp', 80, W, H);
      const jpg = await shot('jpeg', 82, W, H);
      for (const [ext, data] of [['webp', webp], ['jpg', jpg]]) {
        if (data.length > 300 * 1024) throw new Error(`storefront-art: ${name}.${ext} is ${kb(data)}, over 300 KB`);
        fs.writeFileSync(path.join(out, `${name}.${ext}`), data);
      }
      console.log(`storefront-art: ${name}.webp ${kb(webp)}, ${name}.jpg ${kb(jpg)}`);
    }
  });
}

if (job === 'thumbs') {
  // the pages, written by the site package's test (with the theme files and
  // the demo pictures they use), served from here as the panel would
  const dump = fs.mkdtempSync(path.join(os.tmpdir(), 'sfthumbs-'));
  execFileSync('go', ['test', '-run', '^TestThemeThumbPages$', '-count=1', './internal/storefront/site/'], { cwd: core, stdio: 'inherit', env: { ...process.env, SF_THUMBS: dump } });
  const types = { '.html': 'text/html; charset=utf-8', '.css': 'text/css', '.js': 'text/javascript', '.woff2': 'font/woff2', '.svg': 'image/svg+xml', '.webp': 'image/webp', '.jpg': 'image/jpeg', '.png': 'image/png' };
  const server = http.createServer((req, res) => {
    const p = path.join(dump, decodeURIComponent(new URL(req.url, 'http://x').pathname));
    if (!p.startsWith(dump) || !fs.existsSync(p) || fs.statSync(p).isDirectory()) { res.writeHead(404).end(); return; }
    res.writeHead(200, { 'Content-Type': types[path.extname(p)] ?? 'application/octet-stream' }).end(fs.readFileSync(p));
  });
  await new Promise((r) => server.listen(0, '127.0.0.1', r));
  const base = `http://127.0.0.1:${server.address().port}`;
  const out = path.join(core, 'internal/storefront/site/assets/thumbs');
  fs.mkdirSync(out, { recursive: true });
  try {
    await withChrome(async ({ open, shot }) => {
      for (const file of fs.readdirSync(dump).filter((f) => f.endsWith('.html')).sort()) {
        const theme = file.replace(/\.html$/, '');
        await open(`${base}/${file}`, 1280, 800);
        const data = await shot('webp', 78, 1280, 800, 0.5);
        fs.writeFileSync(path.join(out, `${theme}.webp`), data);
        console.log(`storefront-art: thumbs/${theme}.webp ${kb(data)}`);
      }
    });
  } finally {
    server.close();
    fs.rmSync(dump, { recursive: true, force: true });
  }
}
