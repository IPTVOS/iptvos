// node --test scripts/*.test.mjs (Node 23.6+ runs the .ts module as is)
// Credits with one decimal place (src/lib/credits.ts; the panel's unit is internal/credit).
import test from 'node:test';
import assert from 'node:assert/strict';
import { addCredits, creditField, fmtCredits, MAX_CREDITS, MIN_CREDITS, parseCredits, roundCredits, subCredits } from '../src/lib/credits.ts';

test('what people type', () => {
  for (const [s, n] of [['2.5', 2.5], ['2,5', 2.5], ['3', 3], ['3.0', 3], [' 4 ', 4], ['-1.5', -1.5], ['+2', 2], ['.5', 0.5], ['0.1', 0.1], ['0', 0],
    // as the panel's credit.Parse: a trailing 0 after the one decimal place is fine
    ['2.50', 2.5], ['2,50', 2.5], ['2.500', 2.5], ['.50', 0.5], ['-0', 0], ['007', 7], ['1000000000', MAX_CREDITS]]) {
    assert.equal(parseCredits(s), n, s);
  }
  for (const s of ['', ' ', '2.55', '2,55', '2.501', '0.05', '1.', '.', '-', '+-1', 'abc', '1e3', '1.2.3', '2,5,0', '--1', '1 0', '0x10', '1000000001', 'Infinity']) {
    assert.equal(parseCredits(s), null, s);
  }
  assert.equal(MIN_CREDITS, 0.1);
});

test('no float noise', () => {
  assert.equal(addCredits(0.1, 0.2), 0.3);
  assert.equal(subCredits(0.3, 0.1), 0.2);
  assert.equal(subCredits(7, 0.1), 6.9);
  assert.equal(roundCredits(2.449999), 2.4);
  assert.equal(roundCredits(-0.04), 0);
});

test('shown in the page language', () => {
  assert.equal(fmtCredits(2.5, 'en'), '2.5');
  assert.equal(fmtCredits(2.5, 'de'), '2,5');
  assert.equal(fmtCredits(3, 'en'), '3');
  assert.equal(fmtCredits(1234.5, 'en'), '1,234.5');
  assert.equal(fmtCredits(0.30000000000000004, 'en'), '0.3');
});

test('a credit field refuses, never rounds', () => {
  assert.equal(creditField('2.55'), null);
  assert.equal(creditField('2,5'), 2.5);
  assert.equal(creditField('2.50', { min: 0, max: 10 }), 2.5);
  assert.equal(creditField('12.5', { min: 0, max: 10 }), 10);
  assert.equal(creditField('-1', { min: 0 }), 0);
  assert.equal(creditField('', { fallback: 1 }), 1);
  assert.equal(creditField(' '), 0);
});
