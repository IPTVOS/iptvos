// node --test scripts/*.test.mjs (Node 23.6+ runs the .ts module as is)
// The side menu's rules (src/lib/sidebar.ts, behind components/ui/Sidebar.tsx and the two shells):
// the width stays inside its limits, what the browser stores reads back the same, a page finds its
// entry, a sub-menu is open when it should be, the keys move the focus where they say.
import test from 'node:test';
import assert from 'node:assert/strict';
import {
  SIDEBAR_MAX, SIDEBAR_MIN, SIDEBAR_RAIL, SIDEBAR_STEP, bestEntry, clampWidth, dragWidth, groupOpen, navStep, pathLen, resizeKey, storedFlag, storedList, storedWidth, toggleIn, trapStep,
} from '../src/lib/sidebar.ts';

test('the limits are the ones the menu is built for', () => {
  assert.equal(SIDEBAR_MIN, 240);
  assert.equal(SIDEBAR_MAX, 320);
  assert.ok(SIDEBAR_RAIL >= 48 && SIDEBAR_RAIL <= 64);
});

test('a width is clamped to the limits; what is not a number is the default', () => {
  assert.equal(clampWidth(100, 256), 240);
  assert.equal(clampWidth(999, 256), 320);
  assert.equal(clampWidth(287.6, 256), 288);
  assert.equal(clampWidth('300', 256), 300);
  for (const bad of [null, undefined, '', '  ', 'wide', NaN, Infinity, {}, []]) assert.equal(clampWidth(bad, 256), 256, String(bad));
});

test('dragging the edge follows the pointer and stops at the limits', () => {
  assert.equal(dragWidth(256, 256, 286), 286);
  assert.equal(dragWidth(256, 256, 200), 240);
  assert.equal(dragWidth(256, 256, 900), 320);
  assert.equal(dragWidth(300, 310, 310), 300); // a click without a move changes nothing
});

test('the handle\'s keys: arrows a step, Home / End the limits, Enter the default', () => {
  assert.equal(resizeKey('ArrowRight', 256, 256), 256 + SIDEBAR_STEP);
  assert.equal(resizeKey('ArrowLeft', 256, 256), 240);
  assert.equal(resizeKey('ArrowLeft', 240, 256), 240);
  assert.equal(resizeKey('ArrowRight', 320, 256), 320);
  assert.equal(resizeKey('Home', 300, 256), 240);
  assert.equal(resizeKey('End', 300, 256), 320);
  assert.equal(resizeKey('Enter', 300, 256), 256);
  assert.equal(resizeKey('a', 300, 256), null);
  assert.equal(resizeKey('Tab', 300, 256), null);
});

test('the stored width: the default is not written, a stored value reads back, rubbish is the default', () => {
  const w = storedWidth(240);
  assert.equal(w.show(240), null);
  assert.equal(w.show(288), '288');
  assert.equal(w.read(w.show(288)), 288);
  assert.equal(w.read(null), 240);
  assert.equal(w.read('12'), 240); // below the limit: clamped to it, which is the default here
  assert.equal(w.read('5000'), 320);
  assert.equal(w.read('abc'), 240);
  assert.equal(w.show(5000), '320'); // never more than the limit goes into the storage
  // another default (the vendor's 256): its own value is the one left out
  assert.equal(storedWidth(256).show(256), null);
  assert.equal(storedWidth(256).show(240), '240');
});

test('the stored flag and list read back what was written and survive a broken value', () => {
  assert.equal(storedFlag.show(true), '1');
  assert.equal(storedFlag.show(false), null);
  assert.equal(storedFlag.read('1'), true);
  assert.equal(storedFlag.read(null), false);
  assert.equal(storedFlag.read('yes'), false);
  assert.equal(storedList.show([]), null);
  assert.deepEqual(storedList.read(storedList.show(['Panels', 'section:Billing'])), ['Panels', 'section:Billing']);
  assert.deepEqual(storedList.read(null), []);
  assert.deepEqual(storedList.read('{not json'), []);
  assert.deepEqual(storedList.read('{"a":1}'), []);
  assert.deepEqual(storedList.read('["a",1,null,"b"]'), ['a', 'b']);
});

test('toggleIn adds a name and takes it out again without touching the list', () => {
  const l = ['a'];
  assert.deepEqual(toggleIn(l, 'b'), ['a', 'b']);
  assert.deepEqual(toggleIn(l, 'a'), []);
  assert.deepEqual(l, ['a']);
});

test('a page is under a path: itself, with a trailing slash, or below it – never a longer name', () => {
  assert.equal(pathLen('/admin/panels', '/admin/panels'), 13);
  assert.equal(pathLen('/admin/panels/', '/admin/panels'), 13);
  assert.equal(pathLen('/admin/panels/7', '/admin/panels'), 13);
  assert.equal(pathLen('/admin/panels-old', '/admin/panels'), 0);
  assert.equal(pathLen('/admin', '/admin/panels'), 0);
  // an exact path takes only itself
  assert.equal(pathLen('/admin/virt', '/admin/virt', true), 11);
  assert.equal(pathLen('/admin/virt/', '/admin/virt', true), 11);
  assert.equal(pathLen('/admin/virt/nodes', '/admin/virt', true), 0);
  // the panel's dashboard
  assert.equal(pathLen('/', '/', true), 1);
  assert.equal(pathLen('/lines', '/', true), 0);
});

// the shape of the vendor's menu: an overview with sub-pages that are entries of their own, a detail page under an older path
const VENDOR = [
  { id: 'overview', paths: ['/admin'] },
  { id: 'panels', group: 'Panels', paths: ['/admin/panels'] },
  { id: 'closing', group: 'Panels', paths: ['/admin/closing'] },
  { id: 'servers', paths: ['/admin/servers', '/admin/virt/vps'] },
  { id: 'virt', group: 'Virtualization', paths: ['/admin/virt'] },
  { id: 'nodes', group: 'Virtualization', paths: ['/admin/virt/nodes'] },
  { id: 'orders', paths: ['/admin/billing/orders', '/admin/orders', '/admin/receipts'] },
];
const EXACT = new Set(['/admin', '/admin/virt']);
const vendorEntry = (path) => bestEntry(VENDOR, path, (e) => e.paths, (p) => EXACT.has(p));

test('the page\'s entry is the one with the longest matching path', () => {
  assert.equal(vendorEntry('/admin')?.id, 'overview');
  assert.equal(vendorEntry('/admin/panels/12')?.id, 'panels');
  assert.equal(vendorEntry('/admin/virt')?.id, 'virt');
  assert.equal(vendorEntry('/admin/virt/nodes/3')?.id, 'nodes');
  assert.equal(vendorEntry('/admin/virt/vps/9')?.id, 'servers'); // a VPS's page belongs to Servers, not to the virtualisation's overview
  assert.equal(vendorEntry('/admin/receipts/5')?.id, 'orders');
  assert.equal(vendorEntry('/admin/profile'), null); // no entry: nothing is marked, nothing opens
  assert.equal(vendorEntry('/elsewhere'), null);
});

test('one entry only is the page\'s, where the old prefix match marked two', () => {
  // the panel: /vod and /vod/preview are both entries; the preview page is the preview's alone
  const cms = [{ id: 'dashboard', paths: ['/'] }, { id: 'vod', paths: ['/vod'] }, { id: 'preview', paths: ['/vod/preview'] }, { id: 'adult', paths: ['/adult'] }, { id: 'scenes', paths: ['/adult/scenes'] }];
  const at = (path) => bestEntry(cms, path, (e) => e.paths, (p) => p === '/')?.id;
  assert.equal(at('/vod/preview'), 'preview');
  assert.equal(at('/vod/titles/4'), 'vod');
  assert.equal(at('/adult/scenes'), 'scenes');
  assert.equal(at('/adult'), 'adult');
  assert.equal(at('/'), 'dashboard');
  assert.equal(at('/lines'), undefined);
  // the first of two entries with the same path wins (the reseller's menu has such a pair, one of them hidden)
  assert.equal(bestEntry([{ id: 1, paths: ['/billing/sell'] }, { id: 2, paths: ['/billing/sell'] }], '/billing/sell', (e) => e.paths)?.id, 1);
});

test('which sub-menu is open for a path: the one that holds the page\'s entry', () => {
  const openFor = (path, toggled = [], foldedHere = []) => Object.fromEntries(['Panels', 'Virtualization'].map((g) => {
    const here = vendorEntry(path)?.group === g;
    return [g, groupOpen({ here, foldedHere: foldedHere.includes(g), openByDefault: g === 'Panels', toggled: toggled.includes(g) })];
  }));
  // nothing stored: Panels is open by itself, Virtualization only on its pages
  assert.deepEqual(openFor('/admin'), { Panels: true, Virtualization: false });
  assert.deepEqual(openFor('/admin/virt/nodes'), { Panels: true, Virtualization: true });
  // folded / opened by hand: remembered on other pages …
  assert.deepEqual(openFor('/admin', ['Panels']), { Panels: false, Virtualization: false });
  assert.deepEqual(openFor('/admin', ['Virtualization']), { Panels: true, Virtualization: true });
  // … but the page's own sub-menu is open whatever is stored
  assert.deepEqual(openFor('/admin/closing', ['Panels']), { Panels: true, Virtualization: false });
  // folded by hand on its own page: closed until the next page
  assert.deepEqual(openFor('/admin/closing', ['Panels'], ['Panels']), { Panels: false, Virtualization: false });
  assert.deepEqual(openFor('/admin/virt/nodes', [], ['Virtualization']), { Panels: true, Virtualization: false });
});

test('arrow keys, Home and End move between the entries and stop at the ends', () => {
  assert.equal(navStep('ArrowDown', 0, 5), 1);
  assert.equal(navStep('ArrowDown', 4, 5), 4);
  assert.equal(navStep('ArrowUp', 0, 5), 0);
  assert.equal(navStep('ArrowUp', 3, 5), 2);
  assert.equal(navStep('Home', 3, 5), 0);
  assert.equal(navStep('End', 1, 5), 4);
  assert.equal(navStep('ArrowDown', -1, 5), 0); // the focus was on something else in the menu
  assert.equal(navStep('ArrowUp', -1, 5), 0);
  assert.equal(navStep('Enter', 2, 5), null); // Enter and Space stay the link's and the button's own
  assert.equal(navStep(' ', 2, 5), null);
  assert.equal(navStep('ArrowDown', 0, 0), null);
});

test('Tab stays in the drawer: past the last comes the first, before the first the last', () => {
  assert.equal(trapStep(4, 5, false), 0);
  assert.equal(trapStep(0, 5, true), 4);
  assert.equal(trapStep(2, 5, false), null); // in between: the browser's own step
  assert.equal(trapStep(2, 5, true), null);
  assert.equal(trapStep(-1, 5, false), 0); // the focus was outside: it comes in
  assert.equal(trapStep(-1, 5, true), 4);
  assert.equal(trapStep(0, 0, false), null);
  assert.equal(trapStep(0, 1, false), 0); // a single entry keeps the focus
});
