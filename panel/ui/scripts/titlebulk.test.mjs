// node --test scripts/*.test.mjs (Node 23.6+ runs the .ts module as is)
// Bulk actions on movies and series (src/lib/titleBulk.ts): the parts add up, and what was not done stays named.
import test from 'node:test';
import assert from 'node:assert/strict';
import { runTitleBulk } from '../src/lib/titleBulk.ts';

const keys = ['item:1', 'item:2', 'item:3', 'item:4', 'item:5'];
const ok = (n) => ({ done: n, failed: 0, skipped: 0, errors: [] });

test('the parts add up, the failed titles are named, a reason is listed once', async () => {
  const r = await runTitleBulk(async (k) => ({ done: k.length - 1, failed: 1, skipped: 0, errors: ['No room.'], failed_keys: [k[0]], files: 2, titles_removed: 1 }), keys, 2);
  assert.deepEqual(r, { done: 2, failed: 3, skipped: 0, errors: ['No room.'], files: 6, titles_removed: 3, left: ['item:1', 'item:3', 'item:5'] });
});

test('a later part that fails does not hide what was done', async () => {
  let n = 0;
  const r = await runTitleBulk(async (k) => { if (++n === 2) throw new Error('Gone'); return ok(k.length); }, keys, 2);
  assert.equal(n, 2);
  assert.deepEqual([r.done, r.failed, r.errors, r.left], [2, 3, ['Gone'], ['item:3', 'item:4', 'item:5']]);
});

test('the first part failing is the error itself', async () => {
  await assert.rejects(runTitleBulk(async () => { throw new Error('No'); }, keys, 2), /No/);
});
