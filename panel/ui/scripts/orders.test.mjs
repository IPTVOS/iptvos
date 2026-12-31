// How orders read (src/lib/orders.ts).
import test from 'node:test';
import assert from 'node:assert/strict';
import { closedManual, deliveryNotes, lineGone, sellerActions } from '../src/lib/orders.ts';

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

test('what a seller can do with an order it settles itself', () => {
  const o = (status, more = {}) => ({ kind: 'renew', method: 'manual', user_id: 5, invoice_id: '', status, ...more });
  assert.deepEqual(sellerActions(o('pending')), ['confirm', 'cancel']);
  assert.deepEqual(sellerActions(o('invalid')), ['confirm']); // the money came later
  assert.deepEqual(sellerActions(o('failed')), ['deliver']);
  assert.deepEqual(sellerActions(o('paid')), []);
  // the line of a renewal was deleted: it can only be closed
  assert.equal(lineGone(o('failed', { user_id: null })), true);
  assert.equal(lineGone(o('failed', { user_id: null, kind: 'line' })), false);
  assert.deepEqual(sellerActions(o('failed', { user_id: null })), ['cancel']);
  assert.deepEqual(sellerActions(o('pending', { user_id: null })), ['cancel']);
  assert.deepEqual(sellerActions(o('invalid', { user_id: null })), []);
  assert.deepEqual(sellerActions(o('failed', { user_id: null, kind: 'line' })), ['deliver']);
  // 11Pay and the removed BTCPay
  assert.deepEqual(sellerActions(o('failed', { method: '11pay', invoice_id: 'x' })), ['deliver']);
  assert.deepEqual(sellerActions(o('failed', { method: '11pay' })), []);
  assert.deepEqual(sellerActions(o('failed', { method: 'btcpay' })), ['confirm', 'cancel']);
});
