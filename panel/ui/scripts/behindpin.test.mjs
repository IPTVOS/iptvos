// What waits for the PIN in the web player: adult titles on a line that locks them, titles its age lock holds.
import test from 'node:test';
import assert from 'node:assert/strict';
import { adultCategories, behindPin } from '../src/player/pin.ts';

const open = { locked: false, ageLocked: false };
const item = (id, cats, more = {}) => ({ id, cats, is_adult: '0', age_lock: '0', ...more });

test('each lock holds its own titles, and nothing once the PIN was entered', () => {
  const adult = item(1, [], { is_adult: '1' }), aged = item(2, [], { age_lock: '1' }), free = item(3, []);
  assert.deepEqual([adult, aged, free].map((x) => behindPin({ locked: true, ageLocked: false }, x)), [true, false, false]);
  assert.deepEqual([adult, aged, free].map((x) => behindPin({ locked: false, ageLocked: true }, x)), [false, true, false]);
  assert.deepEqual([adult, aged, free].map((x) => behindPin(open, x)), [false, false, false]);
  assert.equal(behindPin({ locked: true, ageLocked: true }, {}), false); // an older panel marks nothing
});

test('a category shows a lock when everything in it is behind the PIN', () => {
  const list = [item(1, ['a'], { age_lock: '1' }), item(2, ['a', 'b'], { is_adult: '1' }), item(3, ['b'])];
  const held = (x) => behindPin({ locked: true, ageLocked: true }, x);
  assert.deepEqual([...adultCategories(list, (x) => x.cats, held)], ['a']);
  assert.deepEqual([...adultCategories(list, (x) => x.cats)], []);
});
