// node --test scripts/*.test.mjs (Node 23.6+ runs the .ts module as is)
// "Back" from a title opens its list as it was left (src/lib/backToList.ts).
import test from 'node:test';
import assert from 'node:assert/strict';
import { listAddress, rememberList } from '../src/lib/backToList.ts';

test('a list not shown yet opens at the fallback', () => {
  assert.equal(listAddress('/movies', '/movies?library=3'), '/movies?library=3');
  assert.equal(listAddress('/series'), '/series');
});

test('a list opens with its search, filters and page, or plain when it had none', () => {
  rememberList('/movies', 'q=pier&state=faulty&page=3');
  assert.equal(listAddress('/movies', '/movies?library=3'), '/movies?q=pier&state=faulty&page=3');
  rememberList('/movies', '');
  assert.equal(listAddress('/movies', '/movies?library=3'), '/movies');
});
