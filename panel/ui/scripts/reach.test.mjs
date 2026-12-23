import { test } from 'node:test';
import assert from 'node:assert/strict';
import { reachFieldOk, reachParse } from '../src/lib/reach.ts';

test('reach watch settings: ranges as the panel checks them (#193)', () => {
  const ok = { min_viewers: '20', drop_pct: '90', min_starts: '25', fail_pct: '50', min_ips: '5' };
  assert.deepEqual(reachParse(ok, true), { on: true, min_viewers: 20, drop_pct: 90, min_starts: 25, fail_pct: 50, min_ips: 5 });
  assert.equal(reachParse({ ...ok, min_ips: '0' }, true), null);
  assert.equal(reachParse({ ...ok, min_ips: '51' }, true), null);
  assert.equal(reachParse({ ...ok, drop_pct: '49' }, true), null);
  assert.equal(reachParse({ ...ok, min_viewers: '4' }, true), null);
  assert.equal(reachParse({ ...ok, fail_pct: '101' }, false), null);
  assert.equal(reachParse({ ...ok, min_starts: '1.5' }, true), null);
  assert.equal(reachParse({ ...ok, min_starts: '' }, true), null);
  assert.equal(reachFieldOk('drop_pct', ' 100 '), true);
  assert.equal(reachFieldOk('min_viewers', '10001'), false);
});
