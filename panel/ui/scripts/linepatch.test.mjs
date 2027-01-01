// node --test scripts/*.test.mjs (Node 23.6+ runs the .ts module as is)
// Saving a line's form (src/lib/linePatch.ts) sends the changed fields only.
import test from 'node:test';
import assert from 'node:assert/strict';
import { dateField, endOfDay, endOfPickedDay, lineFields, linePatch } from '../src/lib/linePatch.ts';

const line = {
  id: 7, username: 'demo7', status: 'active', exp_date: '2027-01-14T09:27:41.123Z', max_connections: 2, active_connections: 0,
  lang_preference: 'en', is_trial: false, bouquet_ids: [3, 1], owner_id: 4, customer_id: null, package_id: 2, notes: 'a', admin_notes: 'b',
  adult_mode: 'hide', allowed_ips: ['192.0.2.1'], allowed_countries: [], allowed_uas: [], isp_lock: false, allow_vpn: false,
};

test('nothing changed: nothing is sent', () => {
  assert.deepEqual(linePatch(line, lineFields(line)), {});
});

test('an untouched expiry, bouquet list, trial flag or connection count is never written back', () => {
  assert.deepEqual(linePatch(line, { ...lineFields(line), notes: 'new note' }), { notes: 'new note' });
});

test('the parental PIN of the box: sent when changed, empty is the default', () => {
  assert.deepEqual(linePatch(line, { ...lineFields(line), parent_pin: '2468' }), { parent_pin: '2468' });
  assert.deepEqual(linePatch({ ...line, parent_pin: '2468' }, { ...lineFields(line), parent_pin: '' }), { parent_pin: '' });
});

test('a changed date is the end of that day; no date means never', () => {
  assert.deepEqual(linePatch(line, { ...lineFields(line), exp: '2027-02-01' }), { exp_date: endOfDay('2027-02-01') });
  assert.equal(dateField(endOfDay('2027-02-01')), '2027-02-01');
  assert.deepEqual(linePatch(line, { ...lineFields(line), exp: '' }), { exp_date: null });
  const never = { ...line, exp_date: null };
  assert.deepEqual(linePatch(never, lineFields(never)), {});
});

test('bouquets: another order is no change, another set is', () => {
  assert.deepEqual(linePatch(line, { ...lineFields(line), bouquet_ids: [1, 3] }), {});
  assert.deepEqual(linePatch(line, { ...lineFields(line), bouquet_ids: [] }), { bouquet_ids: [] });
});

test('another owner: both fields, so the old one goes', () => {
  assert.deepEqual(linePatch(line, { ...lineFields(line), owner: 'c:9' }), { owner_id: 0, customer_id: 9 });
  assert.deepEqual(linePatch(line, { ...lineFields(line), owner: '' }), { owner_id: 0, customer_id: 0 });
});

test('an emptied date field is no date, not an error', () => {
  assert.equal(endOfPickedDay(''), null);
  assert.equal(endOfPickedDay('2027-13-45'), null);
  assert.equal(endOfPickedDay('2027-03-05'), endOfDay('2027-03-05'));
});
