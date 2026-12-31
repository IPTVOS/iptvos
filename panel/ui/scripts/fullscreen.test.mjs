// The players' full screen button (src/lib/fullscreen.ts).
import test from 'node:test';
import assert from 'node:assert/strict';
import { toggleFullscreen } from '../src/lib/fullscreen.ts';

const run = ({ inFull = false, api = true, apple = false }) => {
  const did = [];
  const box = api ? { requestFullscreen: async () => { did.push('box'); } } : {};
  const video = apple ? { webkitEnterFullscreen: () => did.push('video') } : {};
  toggleFullscreen(box, video, { fullscreenElement: inFull ? box : null, exitFullscreen: async () => { did.push('out'); } });
  return did.join();
};

test('the player goes full screen, and back', () => {
  assert.equal(run({}), 'box');
  assert.equal(run({ inFull: true }), 'out');
});

test('without full screen for elements (iPhone) the video itself goes full screen', () => {
  assert.equal(run({ api: false, apple: true }), 'video');
  assert.equal(run({ api: true, apple: true }), 'box');
});

test('a browser with neither, a refusal or an empty player: no error', () => {
  assert.equal(run({ api: false }), '');
  const doc = { fullscreenElement: null, exitFullscreen: async () => {} };
  toggleFullscreen(null, null, doc);
  toggleFullscreen({}, { webkitEnterFullscreen: () => { throw new Error('InvalidStateError'); } }, doc);
  toggleFullscreen({ requestFullscreen: () => Promise.reject(new Error('refused')) }, null, doc);
});
