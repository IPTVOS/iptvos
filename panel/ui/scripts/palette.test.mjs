// node --test scripts/*.test.mjs – the search's recent pages and "restart <channel>" (src/lib/palette.ts)
import test from 'node:test';
import assert from 'node:assert/strict';
import { addRecent, MAX_RECENT, parseRecent, restartQuery } from '../src/lib/palette.ts';

test('recent pages: newest first, each once, the oldest go', () => {
  let r = [];
  for (let i = 0; i < 10; i++) r = addRecent(r, { to: `/p${i}`, label: `P${i}` });
  assert.equal(r.length, MAX_RECENT + 1);
  assert.equal(r[0].to, '/p9');
  r = addRecent(r, { to: '/p7', label: 'Renamed' });
  assert.deepEqual(r.slice(0, 3).map((x) => x.label), ['Renamed', 'P9', 'P8']);
  assert.equal(r.filter((x) => x.to === '/p7').length, 1);
  assert.deepEqual(parseRecent(JSON.stringify(r)), r);
});

test('recent pages: anything else in the browser counts as none', () => {
  for (const bad of [null, '', 'x', '{}', '[null,{"to":"https://example.com","label":"x"},{"to":"/a"}]']) assert.deepEqual(parseRecent(bad), []);
});

test('restart <channel>, in the panel\'s language or English', () => {
  assert.equal(restartQuery('Neu starten demo one', 'Neu starten'), 'demo one');
  assert.equal(restartQuery('restart  Demo', 'Neu starten'), 'demo');
  assert.equal(restartQuery('restart', 'Restart'), null);
  assert.equal(restartQuery('restarted', 'Restart'), null);
});
