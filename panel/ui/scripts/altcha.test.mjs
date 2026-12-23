// node --test scripts/*.test.mjs (Node 23.6+ runs the .ts module as is)
// ALTCHA without Web Crypto (src/lib/altchaSolve.ts): the plain SHA-256 and the solver.
import test from 'node:test';
import assert from 'node:assert/strict';
import { createHash, createHmac } from 'node:crypto';
import { sha256Hex, solveChallenge } from '../src/lib/altchaSolve.ts';

const ref = (s) => createHash('sha256').update(s, 'utf8').digest('hex');

test('sha256Hex equals node:crypto for lengths around the block edges and UTF-8', () => {
  for (const s of ['', 'abc', 'a'.repeat(55), 'a'.repeat(56), 'a'.repeat(63), 'a'.repeat(64), 'a'.repeat(119), 'x'.repeat(1000), 'salt?expires=1797150000&12345', 'Grüße – ok ✓']) {
    assert.equal(sha256Hex(s), ref(s), JSON.stringify(s.slice(0, 20)));
  }
});

test('solveChallenge finds the number and builds the widget payload', async () => {
  const salt = 'a1b2c3d4e5f6?expires=1797150000&';
  const number = 12345;
  const challenge = ref(salt + number);
  const signature = createHmac('sha256', 'k').update(challenge).digest('hex');
  const payload = await solveChallenge({ algorithm: 'SHA-256', challenge, maxnumber: 100000, salt, signature });
  assert.deepEqual(JSON.parse(Buffer.from(payload, 'base64').toString()), { algorithm: 'SHA-256', challenge, number, salt, signature });
});

test('no solution within maxnumber, another algorithm or a cancelled run give null', async () => {
  const c = { algorithm: 'SHA-256', challenge: ref('s' + 50), maxnumber: 10, salt: 's', signature: 'x' };
  assert.equal(await solveChallenge(c), null);
  assert.equal(await solveChallenge({ ...c, algorithm: 'SHA-1', maxnumber: 100 }), null);
  const ac = new AbortController();
  ac.abort();
  assert.equal(await solveChallenge({ ...c, maxnumber: 100 }, ac.signal), null);
});
