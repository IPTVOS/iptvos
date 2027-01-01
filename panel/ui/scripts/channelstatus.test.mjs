// node --test scripts/*.test.mjs (Node 23.6+ runs the .ts module as is)
// The one status rule of the channel list and the editor (src/lib/channelStatus.ts).
import test from 'node:test';
import assert from 'node:assert/strict';
import { ISSUES, canRestartDown, channelStatus, hasQualityProblem, matchesIssue, qualityOf, viewersOf } from '../src/lib/channelStatus.ts';

const ch = (x = {}) => ({ id: 7, enabled: true, stopped_at: null, stream_type: 'live', archive_days: 0, ...x });
const on = (state, x = {}) => ({ known: true, engine: { id: 7, name: 'x', state, viewers: 0, ...x } });
const health = (status, recent = 0) => ({ records: new Map(status ? [[7, { status }]] : []), recent: new Map([[7, recent]]), quality: new Map(), starts: new Map(), hours: 6, threshold: 10 });

test('what the stream servers say comes first', () => {
  assert.equal(channelStatus(ch(), on('running')), 'online');
  assert.equal(channelStatus(ch(), on('starting')), 'starting');
  assert.equal(channelStatus(ch(), on('down', { reason: 'source_failed' })), 'down');
  assert.equal(channelStatus(ch(), { ...on('running'), health: health('dead') }), 'online');
  assert.equal(channelStatus(ch({ enabled: false }), on('running')), 'disabled');
  assert.equal(channelStatus(ch({ stopped_at: '2026-01-01' }), on('down')), 'stopped');
});

test('an idle channel: waiting, or a source that failed', () => {
  assert.equal(channelStatus(ch(), { known: true }), 'ready');
  assert.equal(channelStatus(ch(), { known: true, health: health('ok') }), 'ready');
  for (const h of [health('failing'), health('dead'), health('ok', 10)]) assert.equal(channelStatus(ch(), { known: true, health: h }), 'problem');
  // the servers' states say it when a channel with catch-up does not run
  assert.equal(channelStatus(ch({ archive_days: 3 }), on('down', { reason: 'not_running' })), 'down');
  assert.equal(channelStatus(ch({ archive_days: 3 }), { known: true }), 'ready');
  assert.equal(channelStatus(ch({ archive_days: 3 }), { known: true, starting: true }), 'starting');
  assert.equal(channelStatus(ch(), { ...on('down'), starting: true }), 'starting');
  // not loaded yet, or no server could tell: nothing is called down
  assert.equal(channelStatus(ch({ archive_days: 3 }), on('unknown')), 'ready');
  assert.equal(channelStatus(ch({ archive_days: 3 }), { ...on('unknown'), live: { online: true } }), 'online');
  assert.equal(channelStatus(ch(), { ...on('unknown'), health: health('dead') }), 'ready');
  assert.equal(channelStatus(ch({ archive_days: 3 }), { known: false }), 'ready');
  assert.equal(channelStatus(ch(), { known: false, live: { online: true } }), 'online');
});

test('a VOD stream plays or is ready', () => {
  assert.equal(channelStatus(ch({ stream_type: 'vod' }), { known: true, health: health('dead') }), 'ready');
  assert.equal(channelStatus(ch({ stream_type: 'vod' }), { known: true, live: { online: true } }), 'online');
});

test('viewers and restart', () => {
  assert.equal(viewersOf({ engine: { viewers: 3 }, live: { viewers: 5 } }), 3);
  assert.equal(viewersOf({ live: { viewers: 5 } }), 5);
  assert.equal(viewersOf({}), 0);
  assert.equal(canRestartDown({ reason: 'source_failed' }), true);
  assert.equal(canRestartDown(undefined), true);
  assert.equal(canRestartDown({ reason: 'no_server' }), false);
  assert.equal(canRestartDown({ reason: 'provider_disabled' }), false);
});

test('the issue filters', () => {
  const none = { frozen: false, noAudio: false, loops: 0, lowBitrate: false, slow: false };
  const x = { status: 'online', quality: none, noServer: false, noEPG: false };
  const hits = (y) => ISSUES.filter((f) => f && matchesIssue(f, { ...x, ...y }));
  assert.deepEqual(hits({}), []);
  assert.deepEqual(hits({ quality: { ...none, frozen: true } }), ['any', 'frozen']);
  assert.deepEqual(hits({ quality: { ...none, noAudio: true, loops: 2 } }), ['any', 'no_audio', 'looping']);
  assert.deepEqual(hits({ quality: { ...none, lowBitrate: true } }), ['low_bitrate']);
  assert.deepEqual(hits({ status: 'problem' }), ['any', 'failing']);
  assert.deepEqual(hits({ status: 'down', noServer: true }), ['any', 'failing', 'no_server']);
  assert.deepEqual(hits({ noEPG: true }), ['no_epg']);
  assert.equal(hasQualityProblem({ ...none, lowBitrate: true }), false);
  assert.equal(hasQualityProblem({ ...none, slow: true }), true);
  assert.deepEqual(qualityOf({ online: false, frozen: true }), none);
  assert.equal(qualityOf({ online: true, loops: 2 }).loops, 2);
});
