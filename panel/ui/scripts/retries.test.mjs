// node --test scripts/*.test.mjs (Node 23.6+ runs the .ts module as is)
// The web player's live channel: interruptions far apart are picked up again,
// a channel that breaks at once ends as an error.
import test from 'node:test';
import assert from 'node:assert/strict';
import { MAX_RECONNECTS, MAX_RECOVERIES, Retries } from '../src/player/retries.ts';

const play = (r, seconds, from = 100) => { for (let t = 0; t <= seconds; t += 0.25) r.at(from + t); };

test('a channel that plays a moment and breaks stops after the limit', () => {
  const net = new Retries(), waits = [];
  for (let i = 0; i <= MAX_RECONNECTS; i++) { play(net, 5); waits.push(net.reconnect()); }
  assert.deepEqual(waits, [1.5, 3, 4.5, 6, null]);
  const media = new Retries(), tries = [];
  for (let i = 0; i <= MAX_RECOVERIES; i++) { play(media, 5); tries.push(media.recover()); }
  assert.deepEqual(tries, [true, true, false]);
});

test('steady playback forgets earlier interruptions', () => {
  const r = new Retries();
  for (let i = 0; i < 10; i++) { assert.equal(r.reconnect(), 1.5); assert.equal(r.recover(), true); play(r, 31); }
});

test('jumps are no playback', () => {
  const r = new Retries();
  r.reconnect(); r.at(10); r.at(500); r.at(20); r.at(900);
  assert.equal(r.reconnect(), 3);
});
