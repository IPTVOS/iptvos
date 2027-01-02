import test from 'node:test';
import assert from 'node:assert/strict';
import { choose, heightsOf, levelFor } from '../src/lib/hlsLevels.ts';

// The quality menu of a live channel (lib/hlsLevels).

const levels = [{ height: 240 }, { height: 480 }, { height: 1080 }]; // hls.js sorts them by bit rate

test('a channel with one quality has no menu', () => {
  assert.deepEqual(heightsOf([{ height: 1080 }]), []);
  assert.deepEqual(heightsOf([{ height: 0 }, { height: 0 }]), []);
  assert.deepEqual(heightsOf(levels), [1080, 480, 240]);
});

test('a chosen height is kept on a channel that has others', () => {
  assert.equal(levelFor(levels, 0), -1);
  assert.equal(levelFor(levels, 480), 1);
  assert.equal(levelFor(levels, 720), 1); // the highest that is not above it
  assert.equal(levelFor(levels, 144), 0); // none below it: the lowest
  assert.equal(levelFor([], 480), -1);
});

test('only a change is given to the player', () => {
  const set = [];
  const hls = { levels, autoLevelEnabled: true, get nextLevel() { return 1; }, set nextLevel(n) { set.push(n); } };
  choose(hls, 0); // automatic already
  choose(hls, 1080);
  hls.autoLevelEnabled = false;
  choose(hls, 480); // it is on its way already
  choose(hls, 0);
  assert.deepEqual(set, [2, -1]);
});
