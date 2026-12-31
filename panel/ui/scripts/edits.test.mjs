// node --test scripts/*.test.mjs (Node 23.6+ runs the .ts module as is)
// Settings forms (src/lib/edits.ts): only what the operator changed is sent, everything else follows what is saved.
import test from 'node:test';
import assert from 'node:assert/strict';
import { afterSave, changes, saveChanges, withEdits } from '../src/lib/edits.ts';

test('a value saved elsewhere meanwhile is shown and not written back', () => {
  const edits = { server_name: 'Mine' };
  const later = { server_name: 'Old', idle_timeout_min: 60, list: ['a'] }; // was 30 when the page was opened
  assert.equal(withEdits(later, edits).idle_timeout_min, 60);
  assert.deepEqual(changes(later, edits), { server_name: 'Mine' });
});

test('a change taken back is no change', () => {
  assert.deepEqual(changes({ a: 1, list: ['a'] }, { a: 1, list: ['a'] }), {});
  assert.deepEqual(changes({ a: 1, on: true }, { a: 0, on: false }), { a: 0, on: false });
});

test('what is typed while a save runs stays', () => {
  assert.deepEqual(afterSave({ a: 2, b: 3, c: 9 }, { a: 2, b: 1 }), { b: 3, c: 9 });
});

test('Save without a change sends nothing', async () => {
  const sent = [];
  const send = async (p) => { sent.push(p); };
  await saveChanges({ on: true, n: 10 }, {}, send);
  await saveChanges({ on: true, n: 10 }, { on: true, n: 10 }, send);
  assert.deepEqual(sent, []);
  await saveChanges({ on: true, n: 10 }, { on: true, n: 5 }, send);
  assert.deepEqual(sent, [{ n: 5 }]);
  await assert.rejects(saveChanges({ n: 10 }, { n: 5 }, async () => { throw new Error('refused'); }), /refused/);
});
