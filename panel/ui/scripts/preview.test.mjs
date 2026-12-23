// node --test scripts/*.test.mjs (Node 23.6+ runs the .ts module as is)
// The channel preview's play modes: both stay in hls.js low-latency mode (a just-started on-demand channel
// begins with gap segments), stable plays a few seconds behind live; the start buffer is measured from
// where playback starts.
import test from 'node:test';
import assert from 'node:assert/strict';
import { bufferedAhead, hlsOptions } from '../src/lib/hlsPreview.ts';

const media = (ranges, currentTime) => ({ currentTime, buffered: { length: ranges.length, start: (i) => ranges[i][0], end: (i) => ranges[i][1] } });

test('both modes keep low-latency loading; stable sits behind the live edge', () => {
  assert.equal(hlsOptions('low').lowLatencyMode, true);
  const s = hlsOptions('stable');
  assert.equal(s.lowLatencyMode, true);
  assert.ok(s.liveSyncDuration >= 3);
  assert.ok(s.liveMaxLatencyDuration > s.liveSyncDuration);
});

test('buffered ahead counts from the start of a live range, not from 0', () => {
  assert.equal(bufferedAhead(media([], 0)), 0);
  assert.equal(bufferedAhead(media([[40, 41]], 0)), 1); // not 41: playback starts at 40
  assert.equal(bufferedAhead(media([[40, 46]], 42)), 4);
  assert.equal(bufferedAhead(media([[10, 12], [40, 45]], 41)), 4);
  assert.equal(bufferedAhead(media([[40, 42]], 43)), 0);
  assert.equal(bufferedAhead(media([[40, 41], [43, 46]], 40.2)).toFixed(1), '0.8'); // a hole ends it
});
