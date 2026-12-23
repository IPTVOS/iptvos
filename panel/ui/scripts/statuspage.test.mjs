// node --test scripts/*.test.mjs
// The status page's helpers (src/lib/statuspage.ts, #187).
import test from 'node:test';
import assert from 'node:assert/strict';
import { countdown, fromLocalInput, stateRank, toLocalInput, uptimeText } from '../src/lib/statuspage.ts';

test('countdown: days, hours, minutes; nothing below zero', () => {
  const now = Date.UTC(2026, 11, 19, 12, 0, 0);
  assert.deepEqual(countdown(now + ((2 * 24 + 3) * 3600 + 4 * 60 + 5) * 1000, now), { d: 2, h: 3, m: 4, s: 5, over: false });
  assert.deepEqual(countdown(now - 1000, now), { d: 0, h: 0, m: 0, s: 0, over: true });
});

test('uptime: never rounded up to 100 %', () => {
  assert.equal(uptimeText(100), '100 %');
  assert.equal(uptimeText(99.999), '99.99 %');
  assert.equal(uptimeText(97.5), '97.50 %');
});

test('a maintenance is planned: below an outage, above degraded', () => {
  assert.ok(stateRank.outage > stateRank.maintenance && stateRank.maintenance > stateRank.degraded && stateRank.degraded > stateRank.ok);
});

test('datetime-local round trip in the browser zone', () => {
  const iso = '2026-12-24T18:30:00.000Z';
  assert.equal(fromLocalInput(toLocalInput(iso)), iso);
  assert.equal(fromLocalInput(''), null);
  assert.equal(toLocalInput(null), '');
});
