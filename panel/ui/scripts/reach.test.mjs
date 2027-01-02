import { test } from 'node:test';
import assert from 'node:assert/strict';
import { networkName, reachFieldOk, reachParse, reachShare, verdictKey } from '../src/lib/reach.ts';

test('reach watch settings: ranges as the panel checks them (#193)', () => {
  const ok = { min_viewers: '20', drop_pct: '90', min_starts: '25', fail_pct: '50', min_lines: '5' };
  assert.deepEqual(reachParse(ok, true), { on: true, min_viewers: 20, drop_pct: 90, min_starts: 25, fail_pct: 50, min_lines: 5 });
  assert.equal(reachParse({ ...ok, min_lines: '0' }, true), null);
  assert.equal(reachParse({ ...ok, min_lines: '51' }, true), null);
  assert.equal(reachParse({ ...ok, drop_pct: '49' }, true), null);
  assert.equal(reachParse({ ...ok, min_viewers: '4' }, true), null);
  assert.equal(reachParse({ ...ok, fail_pct: '101' }, false), null);
  assert.equal(reachParse({ ...ok, min_starts: '1.5' }, true), null);
  assert.equal(reachParse({ ...ok, min_starts: '' }, true), null);
  assert.equal(reachFieldOk('drop_pct', ' 100 '), true);
  assert.equal(reachFieldOk('min_viewers', '10001'), false);
});

test('Monitor › Reach: shares, names and the sentence of a verdict', () => {
  assert.equal(reachShare(0, 0), null);
  assert.equal(reachShare(999, 1000), 99);
  assert.equal(reachShare(10, 10), 100);
  assert.equal(reachShare(0, 41), 0);
  assert.equal(networkName({ network: '', asn: 64500 }), 'AS64500');
  assert.equal(networkName({ network: 'Example Net', asn: 64500 }), 'Example Net');
  assert.equal(verdictKey('fine', 'gone'), 'admin.re_where_fine');
  assert.equal(verdictKey('fine', 'worse'), 'admin.re_where_fine_worse');
  assert.equal(verdictKey('fine'), 'admin.re_chk_fine');
  assert.equal(verdictKey('cert_expired', 'gone'), 'admin.re_where_cert_expired');
});
