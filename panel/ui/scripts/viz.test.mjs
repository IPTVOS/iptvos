// node --test scripts/*.test.mjs (Node 23.6+ runs the .ts module as is)
// The data-viz primitives' helpers (src/lib/viz.ts, docs/design.md, #156).
import test from 'node:test';
import assert from 'node:assert/strict';
import { PING, USAGE, compactBps, fmtPing, lastMinutes, level, linkSpeed, pct, ringDash, sparkPath } from '../src/lib/viz.ts';

test('levels: the same thresholds everywhere, the first value of a level counts', () => {
  assert.deepEqual(USAGE, { warn: 80, crit: 95 });
  assert.equal(level(null), 'none');
  assert.equal(level(undefined), 'none');
  assert.equal(level(NaN), 'none');
  assert.equal(level(0), 'ok');
  assert.equal(level(79.9), 'ok');
  assert.equal(level(80), 'warn');
  assert.equal(level(94.9), 'warn');
  assert.equal(level(95), 'crit');
  assert.equal(level(149, PING), 'ok');
  assert.equal(level(150, PING), 'warn');
  assert.equal(level(400, PING), 'crit');
});

test('a share of a maximum', () => {
  assert.equal(pct(50, 200), 25);
  assert.equal(pct(300, 200), 100);
  assert.equal(pct(-1, 200), 0);
  assert.equal(pct(5, 0), null); // no limit
  assert.equal(pct(null, 100), null);
});

test('the ring draws its share of the circumference', () => {
  const r = ringDash(25, 10);
  assert.ok(Math.abs(r.c - 2 * Math.PI * 10) < 1e-9);
  assert.ok(Math.abs(r.drawn - r.c / 4) < 1e-9);
  assert.ok(Math.abs(ringDash(150, 10).drawn - ringDash(100, 10).c) < 1e-9);
  assert.equal(ringDash(null, 10).drawn, 0);
});

test('sparkline: scale from zero, gaps break the line, the newest point gets the dot', () => {
  const s = sparkPath([0, 10, 5], 100, 20, { pad: 0 });
  assert.equal(s.line, 'M0 20L50 0L100 10');
  assert.equal(s.area, 'M0 20L0 20L50 0L100 10L100 20Z');
  assert.deepEqual(s.last, { x: 100, y: 10 });
  assert.equal(s.min, 0);
  assert.equal(s.max, 10);
  const g = sparkPath([1, null, 2, 4], 30, 10, { pad: 0 });
  assert.equal(g.line, 'M0 7.5M20 5L30 0'); // two stretches
  assert.equal(g.area, 'M20 10L20 5L30 0L30 10Z'); // a single point has no wash
  assert.deepEqual(sparkPath([null, null], 10, 10), { line: '', area: '', last: null, min: null, max: null });
  // a share against 100: 50 lies in the middle; a flat series on the baseline
  assert.equal(sparkPath([50, 50], 10, 10, { pad: 0, ceil: 100 }).line, 'M0 5L10 5');
  assert.equal(sparkPath([3, 3], 10, 10, { pad: 0, floor: 3 }).line, 'M0 10L10 10');
});

test('the last minutes on a fixed grid', () => {
  const now = Date.parse('2026-12-14T10:00:30Z');
  const pts = [{ t: '2026-12-14T09:58:00Z', v: 1 }, { t: '2026-12-14T10:00:00Z', v: 3 }, { t: '2026-12-14T08:00:00Z', v: 9 }];
  assert.deepEqual(lastMinutes(pts, now, 4, (p) => p.v), [null, 1, null, 3]);
  assert.deepEqual(lastMinutes(null, now, 2, () => 1), [null, null]);
});

test('compact figures', () => {
  assert.equal(compactBps(0), '0');
  assert.equal(compactBps(840_000), '840 k');
  assert.equal(compactBps(12_430_000), '12 M');
  assert.equal(compactBps(4_200_000), '4.2 M');
  assert.equal(compactBps(1_240_000_000), '1.2 G');
  assert.equal(linkSpeed(100), '100 Mbit/s');
  assert.equal(linkSpeed(1000), '1 Gbit/s');
  assert.equal(linkSpeed(2500), '2.5 Gbit/s');
  assert.equal(linkSpeed(10000), '10 Gbit/s');
  assert.equal(linkSpeed(0), '');
  assert.equal(fmtPing(0.43), '0.4 ms');
  assert.equal(fmtPing(23.6), '24 ms');
  assert.equal(fmtPing(null), '–');
});
