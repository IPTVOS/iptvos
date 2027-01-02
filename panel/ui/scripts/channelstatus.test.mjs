// node --test scripts/*.test.mjs (Node 23.6+ runs the .ts module as is)
// The one status rule of the channel list and the editor (src/lib/channelStatus.ts).
import test from 'node:test';
import assert from 'node:assert/strict';
import { modeOf, withMode } from '../src/lib/runMode.ts';
import { ISSUES, canRestartDown, channelStatus, downReason, hasQualityProblem, matchesIssue, qualityOf, viewersOf } from '../src/lib/channelStatus.ts';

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

test('a Live channel runs, or the state says why not', () => {
  const live = ch({ run_mode: 'live', engine_options: { keep_from: '', keep_to: '' } });
  const run = (state) => ({ known: true, run: { state } });
  assert.equal(channelStatus(live, on('running')), 'online');
  assert.equal(channelStatus(live, run('down')), 'down');
  assert.equal(channelStatus(live, { ...run('down'), engine: { state: 'running' } }), 'online');
  // what the panel makes of it says more than "does not run"
  assert.equal(downReason({ run: { state: 'down', reason: 'update_agent' }, engine: { state: 'down', reason: 'not_running' } }), 'update_agent');
  assert.equal(downReason(on('down', { reason: 'source_failed' })), 'source_failed');
  assert.equal(downReason({}), '');
  // no server runs it and nobody says why: not "waiting"
  assert.equal(channelStatus(live, { known: true }), 'down');
  assert.equal(channelStatus(live, { known: true, starting: true }), 'starting');
  assert.equal(channelStatus(live, { known: false }), 'ready');
  // outside its times it is on demand; what records ignores them
  const timed = { ...live, engine_options: { keep_from: '18:00', keep_to: '01:00' } };
  assert.equal(channelStatus(timed, { known: true }), 'ready');
  assert.equal(channelStatus({ ...timed, run_held: 'catchup' }, { known: true }), 'down');
  assert.equal(channelStatus(ch({ run_mode: 'on_demand' }), { known: true }), 'ready');
});

test('the mode in the editor', () => {
  const f = (x = {}, o = {}) => ({ stopped: false, held: false, opts: { keep_running: false, keep_from: '', keep_to: '', direct_stream: false, ...o }, ...x });
  assert.equal(modeOf(f()), 'on_demand');
  assert.equal(modeOf(f({}, { keep_running: true })), 'live');
  assert.equal(modeOf(f({}, { keep_running: true, direct_stream: true })), 'on_demand');
  assert.equal(modeOf(f({ held: true })), 'live');
  assert.equal(modeOf(f({ held: true, stopped: true })), 'stopped');
  // a stop keeps the mode before, and its times
  const timed = f({}, { keep_running: true, keep_from: '18:00', keep_to: '01:00' });
  const stopped = { ...timed, ...withMode(timed, 'stopped') };
  assert.equal(modeOf(stopped), 'stopped');
  assert.deepEqual(withMode(stopped, 'live'), { stopped: false, opts: timed.opts });
  assert.equal(withMode(timed, 'on_demand').opts.keep_from, '');
  assert.equal(withMode(f({ held: true }), 'live').opts.keep_running, false);
});

test('a VOD stream plays or is ready', () => {
  assert.equal(channelStatus(ch({ stream_type: 'vod' }), { known: true, health: health('dead') }), 'ready');
  assert.equal(channelStatus(ch({ stream_type: 'vod' }), { known: true, live: { online: true } }), 'online');
});

test('viewers and restart', () => {
  assert.equal(viewersOf({ engine: { viewers: 3 }, live: { viewers: 5 } }), 3);
  assert.equal(viewersOf({ live: { viewers: 5 } }), 5);
  assert.equal(viewersOf({}), 0);
  assert.equal(canRestartDown('source_failed'), true);
  assert.equal(canRestartDown(''), true);
  assert.equal(canRestartDown('no_server'), false);
  assert.equal(canRestartDown('server_full'), false);
  assert.equal(canRestartDown('provider_disabled'), false);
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
