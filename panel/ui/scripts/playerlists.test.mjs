// node --test scripts/*.test.mjs (Node 23.6+ runs the .ts module as is)
// The web player's lists (src/player/api.ts): each channel once, and "Continue watching" across devices.
import test from 'node:test';
import assert from 'node:assert/strict';

const storage = () => { const m = new Map(); return { getItem: (k) => m.get(k) ?? null, setItem: (k, v) => m.set(k, v), removeItem: (k) => m.delete(k) }; };
globalThis.localStorage = storage();
globalThis.sessionStorage = storage();
const { oncePerChannel, prefs, pullResume, syncResume } = await import('../src/player/api.ts');

test('a channel of several categories is listed once', () => {
  assert.deepEqual(oncePerChannel([{ stream_id: 1 }, { stream_id: 2 }, { stream_id: 1 }, { stream_id: 3 }]).map((s) => s.stream_id), [1, 2, 3]);
});

const device = (name, panel) => {
  const xc = {
    acc: { server: 'https://panel.example.com', username: name, password: 'x' },
    progress: async () => structuredClone(panel),
    saveProgress: async (key, pos, dur) => { if (pos < 0) delete panel[key]; else panel[key] = { pos, dur, at: Date.now() + 5_000 }; }, // the panel's clock is ahead
  };
  const store = prefs(xc.acc);
  return {
    pull: () => pullResume(xc),
    list: () => Object.keys(store.get('resume', {})).sort(),
    watch: async (key, at, send = true) => { const e = { pos: 60, dur: 600, at }; store.set('resume', { ...store.get('resume', {}), [key]: e }); if (send) { syncResume(xc, key, e); await new Promise((r) => setTimeout(r)); } },
    finish: async (key) => { const all = store.get('resume', {}); delete all[key]; store.set('resume', all); syncResume(xc, key, null); await new Promise((r) => setTimeout(r)); },
  };
};

test('a film finished on another device leaves "Continue watching"', async () => {
  const panel = {};
  const tv = device('tv', panel), phone = device('phone', panel);
  await tv.watch('movie:1', Date.now());
  await tv.watch('movie:2', Date.now() - 60_000, false); // the panel never had it
  await phone.pull();
  assert.deepEqual(phone.list(), ['movie:1']);
  await phone.finish('movie:1');
  await tv.pull();
  assert.deepEqual(tv.list(), ['movie:2']);
});

test('a film watched here again since stays', async () => {
  const panel = {};
  const tv = device('tv2', panel);
  await tv.watch('movie:3', Date.now());
  await tv.pull();
  delete panel['movie:3'];
  await tv.watch('movie:3', Date.now() + 120_000, false);
  await tv.pull();
  assert.deepEqual(tv.list(), ['movie:3']);
});
