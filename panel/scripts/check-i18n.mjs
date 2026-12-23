#!/usr/bin/env node
// Checks the translations (CI): no key twice in a file, every language has the
// same keys as English, and every key the UI uses with t('…') exists. Exits 1
// on a problem.
import fs from 'node:fs';
import path from 'node:path';

const root = path.resolve(path.dirname(new URL(import.meta.url).pathname), '..');
const dir = path.join(root, 'internal/i18n/locales');
const load = (l) => JSON.parse(fs.readFileSync(path.join(dir, `${l}.json`), 'utf8'));
const en = load('en');
let bad = 0;
// a key written twice in one file: JSON.parse keeps the last one silently, so a new text
// under an old name replaces the old text wherever it is used (the files have one key per line)
for (const f of fs.readdirSync(dir).filter((f) => f.endsWith('.json'))) {
  const seen = new Set(), twice = new Set();
  for (const m of fs.readFileSync(path.join(dir, f), 'utf8').matchAll(/^\s*"([^"]+)"\s*:/gm)) (seen.has(m[1]) ? twice : seen).add(m[1]);
  if (twice.size) { bad++; console.log(`${f.replace('.json', '')}: ${twice.size} keys twice: ${[...twice].slice(0, 20).join(', ')}`); }
}
for (const f of fs.readdirSync(dir).filter((f) => f.endsWith('.json') && f !== 'en.json')) {
  const lang = f.replace('.json', ''), x = load(lang);
  const missing = Object.keys(en).filter((k) => !(k in x)), extra = Object.keys(x).filter((k) => !(k in en));
  if (missing.length) { bad++; console.log(`${lang}: missing ${missing.length}: ${missing.slice(0, 20).join(', ')}`); }
  if (extra.length) { bad++; console.log(`${lang}: not in en ${extra.length}: ${extra.slice(0, 20).join(', ')}`); }
}
// the paid modules' own texts (docs/modules.md): laid over this tree at modules/<pkg>/locales/<lang>.json
// in the modules build only; the same checks, every key below m.<key>.
const modKeys = new Set();
const modRoot = path.join(root, 'modules');
for (const pkg of fs.existsSync(modRoot) ? fs.readdirSync(modRoot) : []) {
  const ld = path.join(modRoot, pkg, 'locales');
  if (!fs.existsSync(ld)) continue;
  const read = (l) => { try { return JSON.parse(fs.readFileSync(path.join(ld, `${l}.json`), 'utf8')); } catch { return null; } };
  const men = read('en');
  if (!men) { bad++; console.log(`module ${pkg}: no en.json`); continue; }
  for (const f of fs.readdirSync(dir).filter((f) => f.endsWith('.json'))) {
    const lang = f.replace('.json', ''), x = read(lang);
    if (!x) { bad++; console.log(`module ${pkg}: no ${lang}.json`); continue; }
    const seen = new Set(), twice = new Set();
    for (const m of fs.readFileSync(path.join(ld, f), 'utf8').matchAll(/^\s*"([^"]+)"\s*:/gm)) (seen.has(m[1]) ? twice : seen).add(m[1]);
    if (twice.size) { bad++; console.log(`module ${pkg} ${lang}: keys twice: ${[...twice].join(', ')}`); }
    const missing = Object.keys(men).filter((k) => !(k in x)), extra = Object.keys(x).filter((k) => !(k in men));
    if (missing.length) { bad++; console.log(`module ${pkg} ${lang}: missing ${missing.length}: ${missing.slice(0, 20).join(', ')}`); }
    if (extra.length) { bad++; console.log(`module ${pkg} ${lang}: not in en ${extra.length}: ${extra.slice(0, 20).join(', ')}`); }
    const outside = Object.keys(x).filter((k) => !/^m\.[a-z][a-z0-9-]*\./.test(k));
    if (outside.length) { bad++; console.log(`module ${pkg} ${lang}: keys not below m.<key>.: ${outside.join(', ')}`); }
  }
  for (const k of Object.keys(men)) modKeys.add(k);
}
// t('admin.x') / t("ui.y") in the UI (namespaced keys only: other t(…) are not translations)
const used = new Set();
const walk = (d) => {
  for (const e of fs.readdirSync(d, { withFileTypes: true })) {
    const p = path.join(d, e.name);
    if (e.isDirectory()) { if (e.name !== 'node_modules') walk(p); continue; }
    if (!/\.tsx?$/.test(e.name)) continue;
    for (const m of fs.readFileSync(p, 'utf8').matchAll(/\bt\(\s*['"]((?:admin|ui|account|error|mail|shop|player|status|vendor)\.[a-z0-9_]+|m\.[a-z][a-z0-9-]*\.[a-z0-9_]+)['"]/g)) used.add(m[1]);
  }
};
walk(path.join(root, 'ui/src'));
const unknown = [...used].filter((k) => !(k in en) && !modKeys.has(k));
if (unknown.length) { bad++; console.log(`UI uses keys missing in en.json (${unknown.length}): ${unknown.join(', ')}`); }
console.log(bad ? 'i18n: problems found' : `i18n: ok (${Object.keys(en).length} keys, ${used.size} used by the UI)`);
process.exit(bad ? 1 : 0);
