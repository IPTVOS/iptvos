// node --test scripts/*.test.mjs (Node 23.6+ runs the .ts module as is)
// Live pictures of the channels (src/lib/livePictures.ts): the address and the short age.
import test from 'node:test';
import assert from 'node:assert/strict';
import { pictureURL, shortAge } from '../src/lib/livePictures.ts';

test('the address changes with the picture', () => {
  assert.equal(pictureURL(5, 1700), '/api/admin/streams/5/picture?v=1700');
  assert.notEqual(pictureURL(5, 1), pictureURL(5, 2));
});

test('a short age', () => {
  const s = (n) => ({ key: 'admin.n_seconds', n });
  const m = (n) => ({ key: 'admin.runtime_min', n });
  for (const [sec, want] of [[-3, s(0)], [0, s(0)], [59.9, s(59)], [60, m(1)], [119, m(1)], [1199, m(19)]]) assert.deepEqual(shortAge(sec), want);
});
