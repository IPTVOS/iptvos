// How orders read (src/lib/orders.ts).
import test from 'node:test';
import assert from 'node:assert/strict';
import { closedManual, deliveryNotes } from '../src/lib/orders.ts';

test('a manual order that was cancelled or not paid in 7 days is closed, an 11Pay one is not', () => {
  for (const status of ['invalid', 'expired']) {
    assert.equal(closedManual({ method: 'manual', status }), true, status);
    assert.equal(closedManual({ method: '11pay', status }), false, status);
  }
  for (const status of ['pending', 'paid', 'failed']) assert.equal(closedManual({ method: 'manual', status }), false, status);
});

test('delivery notes', () => {
  assert.deepEqual(deliveryNotes(''), []);
  assert.deepEqual(deliveryNotes('too_much:1500,line_off'), [{ code: 'too_much', cents: 1500 }, { code: 'line_off', cents: 0 }]);
});
