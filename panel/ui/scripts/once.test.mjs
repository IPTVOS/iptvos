// Saving a channel (src/lib/once.ts): a second Ctrl+S while the first one is on its way creates no second channel.
import test from 'node:test';
import assert from 'node:assert/strict';
import { oneAtATime } from '../src/lib/once.ts';

test('a second call while the first runs does nothing, a later one runs', async () => {
  const run = oneAtATime();
  let n = 0, done;
  const slow = () => new Promise((r) => { n++; done = r; });
  const first = run(slow);
  await run(slow);
  assert.equal(n, 1);
  done(); await first;
  const again = run(slow); done(); await again;
  assert.equal(n, 2);
});

test('a failed call does not block the next one', async () => {
  const run = oneAtATime();
  await assert.rejects(run(async () => { throw new Error('no'); }));
  let ran = false;
  await run(async () => { ran = true; });
  assert.equal(ran, true);
});
