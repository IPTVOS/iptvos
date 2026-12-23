#!/usr/bin/env node
// The text contrast of the panels' themes (WCAG 2.x AA): the design tokens of
// ui/src/styles.css, light and dark, in the pairs the UI draws text in –
//   * the text tokens (text, text-2, muted) and the tone colours on the page's backgrounds,
//   * every status badge (Badge.tsx's tones, which STATUS in vendor/status.ts picks from),
//     on the card and on a hovered row,
//   * the status words in running text (status.ts toneText),
//   * the filled buttons (Button.tsx),
//   * the sales site's dark bands and its filled accent card,
//   * the vendor staff panel's shell: its sidebar (the theme's own tokens) and its ink top bar (--shell-bar…),
//   * the data-viz marks (--viz-…: rings, capacity bars, arrows, sparklines; docs/design.md) – not text: 3:1,
//   * the side menus' focus ring (styles.css .sb-focus: the accent colour) and the top bar's (.bar-focus) on what they are drawn on –
//     not text: 3:1 (WCAG 1.4.11),
// a translucent tint laid over the background it sits on. Normal text needs 4.5:1.
//
//   node scripts/check-contrast.mjs            the failures; exit code 1 if any
//   node scripts/check-contrast.mjs --table    every pair as a Markdown table
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const ui = join(dirname(fileURLToPath(import.meta.url)), '..', 'ui', 'src');
const read = (p) => readFileSync(join(ui, p), 'utf8');
const AA = 4.5;
const UI = 3; // a focus ring, not text

// ---- the tokens ----------------------------------------------------------------
const css = read('styles.css');
function block(selector) {
  const at = css.indexOf(`${selector} {`);
  if (at < 0) throw new Error(`styles.css: no ${selector} block`);
  const body = css.slice(at, css.indexOf('}', at));
  const vars = {};
  for (const m of body.matchAll(/--([\w-]+):\s*([^;]+);/g)) vars[m[1]] = m[2].trim();
  return vars;
}
const light = block(':root');
const themes = { light, dark: { ...light, ...block("[data-theme='dark']") } };

/** #rgb, #rrggbb, rgb(r g b / a) → [r, g, b, a] */
function parse(v) {
  let m = v.match(/^#([0-9a-f]{3}|[0-9a-f]{6})$/i);
  if (m) {
    const h = m[1].length === 3 ? [...m[1]].map((c) => c + c).join('') : m[1];
    return [0, 2, 4].map((i) => parseInt(h.slice(i, i + 2), 16)).concat(1);
  }
  m = v.match(/^rgba?\(\s*([\d.]+)[\s,]+([\d.]+)[\s,]+([\d.]+)\s*(?:[/,]\s*([\d.]+%?))?\s*\)$/);
  if (m) {
    const a = m[4] === undefined ? 1 : m[4].endsWith('%') ? parseFloat(m[4]) / 100 : parseFloat(m[4]);
    return [+m[1], +m[2], +m[3], a];
  }
  throw new Error(`not a colour: ${v}`);
}
const over = (fg, bg) => [0, 1, 2].map((i) => fg[i] * fg[3] + bg[i] * (1 - fg[3])).concat(1);
const lum = (c) => {
  const [r, g, b] = c.slice(0, 3).map((x) => { x /= 255; return x <= 0.03928 ? x / 12.92 : ((x + 0.055) / 1.055) ** 2.4; });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
};
const ratio = (a, b) => { const [x, y] = [lum(a), lum(b)].sort((p, q) => q - p); return (x + 0.05) / (y + 0.05); };

/** The colour of a token in a theme, a tint laid over `under` (a token too). */
function colour(theme, token, under) {
  const v = themes[theme][token];
  if (!v) throw new Error(`no --${token} in the ${theme} theme`);
  const c = parse(v);
  return c[3] < 1 ? over(c, colour(theme, under, 'bg')) : c;
}

// ---- the pairs -----------------------------------------------------------------
const pairs = []; // [what, text token, background token, the background's own background, the one theme it is drawn in (all when left out), the ratio it needs (AA when left out)]
const BACKS = ['bg', 'surface', 'surface-2', 'surface-3'];
for (const t of ['text', 'text-2', 'muted']) for (const b of BACKS) pairs.push([`text-${t}`, t, b, 'surface']);
for (const t of ['primary', 'primary-hover', 'success', 'warning', 'danger']) for (const b of ['bg', 'surface', 'surface-2']) pairs.push([`text-${t}`, t, b, 'surface']);

/** "bg-X text-Y" pairs of a source file's string literals (the badge, button and tone maps). */
function classPairs(file, where) {
  const src = read(file);
  const out = [];
  for (const m of src.matchAll(/(\w[\w-]*)'?:\s*'([^']*)'/g)) {
    const bg = m[2].match(/(?:^|\s)bg-([\w-]+)(?=\s|$)/)?.[1];
    const fg = m[2].match(/(?:^|\s)text-([a-z][\w-]*)(?=\s|$)/)?.[1];
    if (bg && fg && themes.light[fg] && themes.light[bg]) out.push([`${where} ${m[1]}`, fg, bg]);
  }
  if (!out.length) throw new Error(`${file}: no bg/text pairs found`);
  return out;
}
// the sales site's dark bands and its filled accent card (styles.css: --ink…, --accent-card…)
for (const t of ['ink-text', 'ink-text-2', 'ink-accent']) for (const b of ['ink', 'ink-2']) pairs.push([`site ${t}`, t, b, 'ink']);
pairs.push(['site button on ink', 'primary-fg', 'primary', 'ink']);
for (const t of ['accent-card-fg', 'accent-card-2']) pairs.push([`site accent card ${t}`, t, 'accent-card', 'surface']);
pairs.push(['site accent card button', 'accent-card', 'accent-card-fg', 'accent-card']);
for (const [what, fg, bg] of classPairs('components/ui/Badge.tsx', 'badge')) {
  pairs.push([what, fg, bg, 'surface']);
  pairs.push([`${what} (hovered row)`, fg, bg, 'surface-2']);
}
for (const [what, fg, bg] of classPairs('components/ui/Button.tsx', 'button')) pairs.push([what, fg, bg, 'surface']);
// the vendor staff panel's shell (vendor/AdminShell.tsx). The sidebar follows the theme: the page's entry on its tint,
// the waiting figures, the group labels, a hovered entry.
for (const [what, fg, bg] of [['staff menu: the page', 'text', 'primary-soft'], ['staff menu: figure', 'primary-hover', 'primary-soft'], ['staff menu: figure of the page', 'primary', 'surface'],
  ['staff menu: urgent figure', 'danger-fg', 'danger'], ['staff menu: entry', 'text-2', 'surface'], ['staff menu: hovered entry', 'text', 'surface-3'], ['staff menu: group label', 'muted', 'surface'],
  ['staff bottom bar: area', 'text-2', 'surface'], ['staff bottom bar: current area', 'primary', 'surface']]) pairs.push([what, fg, bg, 'surface']);
// its top bar is ink in both themes (styles.css --shell-bar…): the areas, the current one on its pill, the tools, the search field
for (const [what, fg, bg] of [['staff bar: area', 'shell-bar-text-2', 'shell-bar'], ['staff bar: hovered area', 'shell-bar-text', 'shell-bar-hover'], ['staff bar: current area', 'shell-bar-text', 'shell-bar-on'],
  ['staff bar: brand', 'shell-bar-text', 'shell-bar'], ['staff bar: search field', 'shell-bar-text-2', 'shell-bar-hover'], ['staff bar: hovered search field', 'shell-bar-text', 'shell-bar-on']]) pairs.push([what, fg, bg, 'shell-bar']);
// not text (3:1): the line under the page's area and the "waits" dot, the urgent figure's pill and the "New" button against the bar, the bar's focus ring
for (const [what, fg, bg] of [['staff bar: line under current area', 'shell-bar-accent', 'shell-bar'], ['staff bar: dot', 'shell-bar-accent', 'shell-bar-hover'], ['staff bar: urgent pill', 'danger', 'shell-bar'],
  ['staff bar: New button', 'primary', 'shell-bar'], ['staff bar: focus ring', 'shell-bar-accent', 'shell-bar'], ['staff bar: focus ring on hover', 'shell-bar-accent', 'shell-bar-hover'],
  ['staff bar: focus ring on current area', 'shell-bar-accent', 'shell-bar-on']]) pairs.push([what, fg, bg, 'shell-bar', undefined, UI]);
if (!/\.bar-focus:focus-visible \{ outline: 2px solid var\(--shell-bar-accent\)/.test(css)) throw new Error('styles.css: .bar-focus is not the accent of the bar any more – check its pairs here');
// the side menus' focus ring (.sb-focus): on a row, a hovered row, the page's row – the panel's menu and the vendor's, in both themes
if (!/\.sb-focus:focus-visible \{ outline: 2px solid var\(--primary\)/.test(css)) throw new Error('styles.css: .sb-focus is not the accent colour any more – check its pairs here');
for (const b of ['surface', 'surface-2', 'surface-3']) pairs.push([`menu focus ring on ${b}`, 'primary', b, 'surface', undefined, UI]);
pairs.push(['staff menu: focus ring on the page', 'primary', 'primary-soft', 'surface', undefined, UI]);
// the data-viz marks of the 2.0 design language (docs/design.md, #156): rings, capacity bars, the up/down arrows, the
// sparklines' lines – not text, 3:1 against the card and a hovered row (WCAG 1.4.11); their figures are text beside them
for (const t of ['viz-fill', 'viz-warn', 'viz-crit', 'viz-up', 'viz-down']) for (const b of ['surface', 'surface-2', 'surface-3']) pairs.push([`data-viz ${t} on ${b}`, t, b, 'surface', undefined, UI]);

// ---- the result ----------------------------------------------------------------
const rows = [];
const seen = new Set(); // an opaque badge is the same pair on a hovered row
for (const [what, fg, bg, under, only, min = AA] of pairs) {
  for (const theme of only ? [only] : Object.keys(themes)) {
    const b = colour(theme, bg, under);
    const r = ratio(colour(theme, fg, bg), b);
    const where = parse(themes[theme][bg])[3] === 1 ? bg : `${bg} on ${under}`;
    const key = `${what.replace(' (hovered row)', '')}|${fg}|${where}|${theme}`;
    if (seen.has(key)) continue;
    seen.add(key);
    rows.push({ what, fg, bg: where, theme, r, min });
  }
}
const fails = rows.filter((x) => x.r < x.min);
if (process.argv.includes('--table')) {
  console.log('| Pair | Text | Background | Theme | Ratio | AA |');
  console.log('|---|---|---|---|---:|:-:|');
  for (const x of rows) console.log(`| ${x.what} | ${x.fg} | ${x.bg} | ${x.theme} | ${x.r.toFixed(2)} | ${x.r >= x.min ? 'pass' : '**fail**'}${x.min === AA ? '' : ` (${x.min}:1)`} |`);
}
for (const x of fails) console.error(`FAIL ${x.theme.padEnd(5)} ${x.what}: --${x.fg} on --${x.bg} ${x.r.toFixed(2)}:1 (needs ${x.min}:1)`);
console.error(`${rows.length} pairs, ${fails.length} below AA`);
process.exit(fails.length ? 1 : 0);
