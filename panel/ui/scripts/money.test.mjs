// node --test scripts/*.test.mjs (Node 23.6+ runs the .ts module as is)
// Money of several currencies stays apart (src/lib/money.ts).
import test from 'node:test';
import assert from 'node:assert/strict';
import { addMoneySums, fmtMoneySums, priceOf } from '../src/lib/money.ts';

test('sums per currency', () => {
  const sum = addMoneySums([[{ currency: 'EUR', cents: 3000 }, { currency: 'USD', cents: 1200 }], [], [{ currency: 'USD', cents: 2800 }]]);
  assert.deepEqual(sum, [{ currency: 'USD', cents: 4000 }, { currency: 'EUR', cents: 3000 }]);
  assert.equal(fmtMoneySums(sum, 'en'), '$40.00 · €30.00');
  assert.equal(fmtMoneySums([], 'en'), '');
});

test('a price that cannot be read is no price, an empty field is 0', () => {
  assert.deepEqual(['', ' ', '9.99', '9,99', '10'].map(priceOf), [0, 0, 999, 999, 1000]);
  assert.deepEqual(['1.200,00', '9,999', 'abc', '-5'].map(priceOf), [NaN, NaN, NaN, NaN]);
});
