// node --test scripts/*.test.mjs (Node 23.6+ runs the .ts module as is)
// The IPTV OS store page's rules (src/lib/store.ts, K-229 / plan 22 WP4).
import test from 'node:test';
import assert from 'node:assert/strict';
import { actionState, buyURL, daysLeft, modulePage, liveSub, moduleState, moduleText, quotaPairs, reachNotice, runningHere, unlistedPauses, stateBadge, storeSummary } from '../src/lib/store.ts';

const NOW = Date.parse('2026-12-14T12:00:00Z');
const later = '2027-01-14T00:00:00Z', earlier = '2026-12-01T00:00:00Z';
const epg = { id: 3, key: 'epg', texts: { en: { name: 'IPTV OS EPG', tagline: 'Guide data', features: ['One'] }, de: { name: 'IPTV OS EPG (de)', features: [] } },
  prices: { 1: 500, 12: 5000 }, currency: 'EUR', quota: {}, trial_days: 14, trial_open: true };
const ent = (modules = [], extra = {}) => ({ warning: false, expired: false, modules, ...extra });
const page = ({ modules = [], subs = [], e = {}, linked = true, error } = {}) => ({
  link: { configured: true, hq: 'https://iptv-os.com', panel_id: 'p1', linked, entitlement: ent(modules, e) },
  catalogue: linked ? { modules: [epg], subscriptions: subs, store_url: 'https://iptv-os.com/marketplace', fetched_at: '' } : null,
  stale: false, error,
});
const sub = (o) => ({ id: 10, service_id: 3, name: 'IPTV OS EPG', module: 'epg', quota: {}, here: true, state: 'active', paid_until: later, trial: false, auto_renew: false, open_order: false, ...o });

test('a module nobody has: available, with its trial while the trial is open', () => {
  assert.deepEqual(moduleState(epg, page(), NOW), { kind: 'available', ended: false, trial: true });
  assert.deepEqual(moduleState({ ...epg, trial_open: false }, page(), NOW), { kind: 'available', ended: false, trial: false });
  assert.deepEqual(moduleState({ ...epg, trial_days: 0 }, page(), NOW), { kind: 'available', ended: false, trial: false });
});

test('what runs is what the entitlement says: trial, or active with the subscription\'s own end', () => {
  assert.deepEqual(moduleState(epg, page({ modules: [{ key: 'epg', until: '2026-12-28T00:00:00Z', trial: true, quota: {} }], subs: [sub({ trial: true, paid_until: '2026-12-28T00:00:00Z' })] }), NOW),
    { kind: 'trial', until: '2026-12-28T00:00:00Z', ordered: false });
  // a trial longer than the document that switches it on: its own end
  assert.equal(moduleState(epg, page({ modules: [{ key: 'epg', until: '2026-12-28T00:00:00Z', ends: later, trial: true, quota: {} }] }), NOW).until, later);
  // bought during the trial, not paid yet: no second checkout
  assert.deepEqual(moduleState(epg, page({ modules: [{ key: 'epg', until: '2026-12-28T00:00:00Z', trial: true, quota: {} }], subs: [sub({ trial: true, open_order: true, paid_until: '2026-12-28T00:00:00Z' })] }), NOW),
    { kind: 'trial', until: '2026-12-28T00:00:00Z', ordered: true });
  // the document ends on the 28th (grace), the subscription on 14 Jan: the line shows the subscription's end
  assert.deepEqual(moduleState(epg, page({ modules: [{ key: 'epg', until: '2026-12-28T00:00:00Z', trial: false, quota: {} }], subs: [sub({ auto_renew: true })] }), NOW),
    { kind: 'active', until: later, renews: true });
  // linked off (no catalogue): the entitlement's end
  assert.deepEqual(moduleState(epg, page({ linked: false, modules: [{ key: 'epg', until: '2026-12-28T00:00:00Z', trial: false, quota: {} }] }), NOW),
    { kind: 'active', until: '2026-12-28T00:00:00Z', renews: false });
});

test('bought or ordered for this panel but not in the document yet; bought for no panel', () => {
  assert.equal(moduleState(epg, page({ subs: [sub()] }), NOW).kind, 'switching_on');
  assert.equal(moduleState(epg, page({ subs: [sub({ state: 'pending', open_order: true, paid_until: null })] }), NOW).kind, 'waiting_payment');
  // pending without an open order is nothing
  assert.equal(moduleState(epg, page({ subs: [sub({ state: 'pending', open_order: false, paid_until: null })] }), NOW).kind, 'available');
  const away = sub({ id: 11, here: false });
  assert.deepEqual(moduleState(epg, page({ subs: [away] }), NOW), { kind: 'unplaced', sub: away });
  // a trial elsewhere is not offered to be moved
  assert.equal(moduleState(epg, page({ subs: [sub({ here: false, trial: true })] }), NOW).kind, 'available');
});

test('it ran here and ended: available again, marked ended', () => {
  assert.deepEqual(moduleState(epg, page({ subs: [sub({ state: 'expired', paid_until: earlier })] }), NOW), { kind: 'available', ended: true, trial: true });
  // active on HQ but past its end (the lifecycle marks it a little later)
  assert.deepEqual(moduleState(epg, page({ subs: [sub({ paid_until: earlier })] }), NOW), { kind: 'available', ended: true, trial: true });
  assert.equal(liveSub(sub({ paid_until: earlier }), NOW), false);
  assert.equal(liveSub(sub({ paid_until: null }), NOW), true);
});

test('badges: one word and tone per state', () => {
  assert.deepEqual(stateBadge({ kind: 'active', until: later, renews: false }), { key: 'admin.store_state_active', tone: 'ok' });
  assert.deepEqual(stateBadge({ kind: 'trial', until: later }), { key: 'admin.store_state_trial', tone: 'info' });
  assert.equal(stateBadge({ kind: 'unplaced', sub: sub() }).tone, 'warn');
  assert.equal(stateBadge({ kind: 'available', ended: false, trial: true }).tone, 'off');
  assert.equal(stateBadge({ kind: 'available', ended: true, trial: false }).key, 'admin.store_state_ended');
  assert.equal(stateBadge({ kind: 'available', ended: false, trial: true }).key, 'admin.store_state_available');
});

test('the reach notice: grace while IPTV OS is not reached, the day-7 warning, off after the document', () => {
  const mods = [{ key: 'epg', until: '2026-12-28T00:00:00Z', trial: false, quota: {} }];
  const doc = { expires_at: '2026-12-28T00:00:00Z', fetched_at: '2026-12-14T00:00:00Z' };
  assert.equal(reachNotice(page({ modules: mods, e: doc })), null);
  assert.deepEqual(reachNotice(page({ modules: mods, e: doc, error: 'hq_unreachable' })), { kind: 'unreachable', until: '2026-12-28T00:00:00Z' });
  assert.deepEqual(reachNotice(page({ modules: mods, e: { ...doc, last_error: 'hq_unreachable' } })), { kind: 'unreachable', until: '2026-12-28T00:00:00Z' });
  // nothing runs: nothing to keep, no grace text
  assert.equal(reachNotice(page({ e: doc, error: 'hq_unreachable' })), null);
  assert.deepEqual(reachNotice(page({ modules: mods, e: { ...doc, warning: true }, error: 'hq_unreachable' })), { kind: 'warning', until: '2026-12-28T00:00:00Z', since: '2026-12-14T00:00:00Z' });
  assert.deepEqual(reachNotice(page({ e: { ...doc, warning: true, expired: true } })), { kind: 'off' });
  assert.equal(reachNotice(page({ error: 'hq_unreachable' })), null); // never had a document
});

test('texts in the page language, field by field from English, never made up', () => {
  assert.deepEqual(moduleText(epg, 'de'), { name: 'IPTV OS EPG (de)', tagline: 'Guide data', description: undefined, features: ['One'] });
  assert.equal(moduleText(epg, 'tr').name, 'IPTV OS EPG');
  assert.equal(moduleText({ ...epg, texts: {} }, 'en').name, 'epg');
});

test('buy opens the account\'s checkout for this panel and module', () => {
  assert.equal(buyURL('https://iptv-os.com/marketplace', 'ab12', 3), 'https://iptv-os.com/marketplace?panel=ab12&buy=3');
});

test('what runs here, with the catalogue\'s or the subscription\'s name', () => {
  const d = page({ modules: [{ key: 'epg', until: later, trial: false, quota: {} }, { key: 'apps', until: later, trial: false, quota: { apps: 5 } }],
    subs: [sub({ id: 12, service_id: 99, module: 'apps', name: 'Apps 5' })] });
  assert.deepEqual(runningHere(d).map((r) => [r.key, r.name]), [['epg', 'IPTV OS EPG'], ['apps', 'Apps 5']]);
  assert.equal(runningHere(d, 'de')[0].name, 'IPTV OS EPG (de)');
  assert.deepEqual(quotaPairs({ b: 2, a: 1 }), [['a', 1], ['b', 2]]);
  assert.deepEqual(quotaPairs(undefined), []);
});

test('the summary tiles: running, trials, on no panel, the last document', () => {
  const d = page({ modules: [{ key: 'epg', until: later, trial: true, quota: {} }], subs: [sub({ id: 11, here: false, module: 'apps' }), sub({ id: 12, here: false, trial: true })],
    e: { fetched_at: '2026-12-14T00:00:00Z', expires_at: '2026-12-28T00:00:00Z' } });
  assert.deepEqual(storeSummary(d, NOW), { running: 1, trials: 1, unplaced: 1, checked: '2026-12-14T00:00:00Z', validUntil: '2026-12-28T00:00:00Z' });
  assert.equal(storeSummary(page({ e: { expires_at: '2026-12-28T00:00:00Z', expired: true } }), NOW).validUntil, null);
  assert.deepEqual(storeSummary(page({ linked: false }), NOW), { running: 0, trials: 0, unplaced: 0, checked: null, validUntil: null });
});

test('products sharing a module key (Apps 1 / 5 / 30): the one bought is active, the others say another plan runs', () => {
  const a1 = { ...epg, id: 15, key: 'apps', texts: { en: { name: 'Apps 1' } }, trial_days: 0, trial_open: false };
  const a5 = { ...a1, id: 16, texts: { en: { name: 'Apps 5' } } };
  const d = page({ modules: [{ key: 'apps', until: later, trial: false, quota: { apps: 5 } }], subs: [sub({ id: 20, service_id: 16, module: 'apps', name: 'Apps 5' })] });
  d.catalogue.modules = [a1, a5];
  assert.equal(moduleState(a5, d, NOW).kind, 'active');
  assert.deepEqual(moduleState(a1, d, NOW), { kind: 'other_plan', name: 'Apps 5' });
  assert.equal(runningHere(d)[0].name, 'Apps 5');
  // on no panel: only its own product offers the move
  const away = page({ subs: [sub({ id: 21, service_id: 16, module: 'apps', here: false })] });
  away.catalogue.modules = [a1, a5];
  assert.equal(moduleState(a5, away, NOW).kind, 'unplaced');
  assert.equal(moduleState(a1, away, NOW).kind, 'available');
});

test('no entitlement key: a bought module does not ask for a Refresh that cannot help', () => {
  assert.equal(moduleState(epg, page({ subs: [sub()], e: { key_missing: true } }), NOW).kind, 'no_key');
  assert.equal(stateBadge({ kind: 'no_key' }).tone, 'warn');
});

test('a module with a page of its own: IPTV OS EPG leads to Streams › EPG', () => {
  assert.equal(modulePage('epg'), '/epg');
  assert.equal(modulePage('apps'), null);
});

test('fresh paid pause changes the display only, then clears on the same document', () => {
  const doc = Object.freeze({ key: 'epg', sub: 10, until: later, trial: false, quota: {} });
  const d = page({ modules: [doc], subs: [sub()] });
  assert.equal(moduleState(epg, d, NOW).kind, 'active');
  d.catalogue.subscriptions = [sub({ state: 'suspended' })];
  assert.deepEqual(stateBadge(moduleState(epg, d, NOW)), { key: 'admin.store_state_paused', tone: 'off' });
  assert.equal(storeSummary(d, NOW).running, 0);
  assert.equal(actionState(epg, d, NOW).kind, 'active');
  const empty = page({ subs: d.catalogue.subscriptions });
  assert.equal(moduleState(epg, empty, NOW).kind, 'paused');
  assert.equal(actionState(epg, empty, NOW).kind, 'available');
  d.catalogue.subscriptions = [sub()];
  assert.equal(moduleState(epg, d, NOW).kind, 'active');
  assert.equal(storeSummary(d, NOW).running, 1);
  assert.equal(d.link.entitlement.modules[0], doc);
});

test('only a current matching paid subscription overrides the document', () => {
  const doc = { key: 'epg', sub: 10, until: later, trial: false, quota: {} };
  const paused = sub({ state: 'suspended' });
  const d = page({ modules: [doc], subs: [paused] });
  for (const change of [{ stale: true }, { error: 'hq_unreachable' }, { catalogue: null }]) {
    assert.equal(moduleState(epg, { ...d, ...change }, NOW).kind, 'active');
  }
  for (const change of [{ id: 11 }, { here: false }, { module: 'apps' }, { trial: true }]) {
    assert.equal(moduleState(epg, page({ modules: [doc], subs: [{ ...paused, ...change }] }), NOW).kind, 'active');
  }
  assert.equal(moduleState(epg, page({ modules: [{ ...doc, trial: true }], subs: [paused] }), NOW).kind, 'trial');
  assert.equal(moduleState(epg, page({ subs: [paused, sub({ id: 11, trial: true })] }), NOW).kind, 'switching_on');
  assert.equal(moduleState(epg, { ...page({ subs: [paused] }), stale: true }, NOW).kind, 'available');
});

test('a paused tier neither claims the other offer nor displaces a running tier', () => {
  const tier = { ...epg, id: 4 };
  const paused = sub({ state: 'suspended' });
  const other = sub({ id: 11, service_id: 4, state: 'expired' });
  const doc = { key: 'epg', sub: 10, until: later, trial: false, quota: {} };
  const d = page({ modules: [doc], subs: [other, paused] });
  d.catalogue.modules = [tier, epg];
  assert.equal(runningHere(d, 'en', NOW)[0].module.id, epg.id);
  assert.equal(moduleState(epg, d, NOW).kind, 'paused');
  assert.equal(moduleState(tier, d, NOW).kind, 'available');
  other.state = 'active';
  d.link.entitlement.modules = [{ ...doc, sub: other.id }];
  assert.equal(moduleState(epg, d, NOW).kind, 'other_plan');
  assert.equal(moduleState(tier, d, NOW).kind, 'active');
});

test('a withdrawn offer keeps its own paused subscription and never borrows a sibling tier', () => {
  const doc = { key: 'apps', sub: 10, until: later, trial: false, quota: { apps: 1 } };
  const own = sub({ module: 'apps', name: 'Apps 1', state: 'suspended' });
  const sibling = { ...epg, id: 4, key: 'apps', texts: { en: { name: 'Apps 5' } } };
  const d = page({ modules: [doc], subs: [own] });
  d.catalogue.modules = [sibling];
  const [row] = runningHere(d, 'en', NOW);
  assert.equal(row.module, undefined);
  assert.equal(row.name, own.name);
  assert.equal(row.paused, true);
  assert.equal(moduleState(sibling, d, NOW).kind, 'available');
  assert.deepEqual(unlistedPauses(d, NOW), []);
  d.link.entitlement.modules = [];
  assert.deepEqual(unlistedPauses(d, NOW), [own]);
  assert.deepEqual(unlistedPauses({ ...d, stale: true }, NOW), []);
  assert.deepEqual(unlistedPauses({ ...d, error: 'hq_unreachable' }, NOW), []);
  own.state = 'active';
  assert.deepEqual(unlistedPauses(d, NOW), []);
});

test('a new live tier takes precedence over the previous document subscription', () => {
  const doc = { key: 'apps', sub: 10, until: later, trial: false, quota: { apps: 1 } };
  const old = sub({ module: 'apps', name: 'Apps 1', state: 'expired' });
  const current = sub({ id: 11, service_id: 4, module: 'apps', name: 'Apps 5' });
  const d = page({ modules: [doc], subs: [old, current] });
  d.catalogue.modules = [{ ...epg, key: 'apps', id: 4, texts: { en: { name: 'Apps 5' } } }];
  for (const state of ['expired', 'suspended']) {
    old.state = state;
    const [row] = runningHere(d, 'en', NOW);
    assert.equal(row.module.id, current.service_id);
    assert.equal(row.paused, false);
    assert.equal(row.m, doc);
  }
});

test('the days a trial still runs', () => {
  assert.equal(daysLeft('2026-12-28T12:00:00Z', NOW), 14);
  assert.equal(daysLeft('2026-12-14T12:00:01Z', NOW), 1);
  assert.equal(daysLeft(earlier, NOW), 0);
});
