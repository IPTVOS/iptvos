// Settings › Order: an order that is not saved yet survives a reload of the list (src/lib/orderDraft.ts).
import test from 'node:test';
import assert from 'node:assert/strict';
import { mergeOrder } from '../src/lib/orderDraft.ts';

test('nothing arranged here: the saved order is shown', () => {
  assert.deepEqual(mergeOrder([1, 2, 3], [1, 2, 3], [3, 1, 2]), [3, 1, 2]);
  assert.deepEqual(mergeOrder([], [], [1, 2]), [1, 2]);
});

test('an unsaved order stays when the list is read again', () => {
  assert.deepEqual(mergeOrder([2, 3, 1], [1, 2, 3], [1, 2, 3]), [2, 3, 1]);
});

test('deleted entries leave the unsaved order, new ones come after their neighbour', () => {
  assert.deepEqual(mergeOrder([3, 2, 1], [1, 2, 3], [1, 3]), [3, 1]);
  assert.deepEqual(mergeOrder([3, 2, 1], [1, 2, 3], [1, 2, 4, 5, 3]), [3, 2, 4, 5, 1]);
  assert.deepEqual(mergeOrder([3, 2, 1], [1, 2, 3], [9, 1, 2, 3]), [9, 3, 2, 1]);
});

test('after saving, the saved order is the one shown', () => {
  assert.deepEqual(mergeOrder([3, 2, 1], [1, 2, 3], [3, 2, 1]), [3, 2, 1]);
});
