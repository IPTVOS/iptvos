// node --test scripts/*.test.mjs (Node 23.6+ runs the .ts module as is)
// The 2.0 dashboard and process view helpers (src/lib/engineStatus.ts, #73).
import test from 'node:test';
import assert from 'node:assert/strict';
import { channelProblems, countProcStates, dashTableServers, filterProcChannels, fmtBps, probeError, reasonKey, serversTile, sourceText } from '../src/lib/engineStatus.ts';

const ch = (id, name, state, extra = {}) => ({ id: `c${id}`, stream_id: id, name, state, viewers: 0, source: 0, sources: 1,
  uptime_s: 0, restarts_24h: 0, in_bps: 0, out_bps: 0, ...extra });
const rows = [ch(1, 'News One', 'running'), ch(2, 'Sport', 'down', { reason: 'source_failed' }), ch(3, 'Movies', 'starting'), ch(14, 'News Two', 'running')];

test('filter by state and search by name or id', () => {
  assert.deepEqual(filterProcChannels(rows, 'running', '').map((c) => c.stream_id), [1, 14]);
  assert.deepEqual(filterProcChannels(rows, 'all', 'news').map((c) => c.stream_id), [1, 14]);
  assert.deepEqual(filterProcChannels(rows, 'all', ' 14 ').map((c) => c.stream_id), [14]);
  assert.deepEqual(filterProcChannels(rows, 'down', 'news'), []);
  assert.deepEqual(countProcStates(rows), { all: 4, running: 2, starting: 1, down: 1 });
});

test('source, reason and rate texts', () => {
  assert.deepEqual(sourceText(0, 2), ['admin.proc_src_primary']);
  assert.deepEqual(sourceText(2, 3), ['admin.proc_src_backup', { n: 2 }]);
  assert.deepEqual(sourceText(-1, 2), ['admin.proc_src_none']);
  assert.equal(reasonKey('breaker_open'), 'admin.ch2_reason_breaker_open');
  assert.equal(reasonKey(''), '');
  assert.equal(reasonKey('update_agent'), 'admin.ch2_reason_update_agent');
  const t = (k, v) => `${k}(${v?.error})`;
  assert.equal(probeError({ error: 'HTTP 404 Not Found' }, t), 'HTTP 404 Not Found');
  assert.equal(probeError({ error: 'the DASH stream is encrypted', error_key: 'admin.chk_err_dash_encrypted' }, t), 'admin.chk_err_dash_encrypted(the DASH stream is encrypted)');
  assert.equal(probeError({}, t), '');
  assert.equal(fmtBps(null), '–');
  assert.equal(fmtBps(0), '0 kbit/s');
  assert.equal(fmtBps(850_000), '850 kbit/s');
  assert.equal(fmtBps(5_200_000), '5.2 Mbit/s');
  assert.equal(fmtBps(1_300_000_000), '1.3 Gbit/s');
});

test('one rule for what is wrong now: the dashboard, Servers and Incidents ask the same list', async () => {
  const { currentProblems } = await import('../src/lib/engineStatus.ts');
  const dash = { problems: [{ level: 'warning', key: 'admin.dash_p_main_waiting', args: { server: 'Main' }, link: '/servers/1' }] };
  const health = { servers: [{ issues: [{ level: 'warning', key: 'admin.issue_disk', args: {}, link: '/servers', server: 'Main' }] }],
    issues: [
      { level: 'warning', key: 'admin.issue_epg', args: {}, link: '/epg', server: '' },
      { level: 'info', key: 'admin.issue_provider_full', args: {}, link: '/providers/1', server: '' },
      { level: 'warning', key: 'admin.issue_new_check', args: {}, link: '/x', server: '' }, // a check added later is shown too
      { level: 'critical', key: 'admin.issue_srv_away', args: {}, link: '/servers/2', server: 'LB' }, // the dashboard names it itself
      { level: 'critical', key: 'admin.issue_no_server', args: {}, link: '/channels', server: '' },
    ] };
  assert.deepEqual(currentProblems(dash, health, [{ online: true, frozen: true }]).map((p) => p.key),
    ['admin.dash_p_main_waiting', 'admin.issue_disk', 'admin.issue_epg', 'admin.issue_new_check', 'admin.issue_channel_quality']);
  // without the stream servers' dashboard the health report's own server errors count
  assert.deepEqual(currentProblems(undefined, health).map((p) => p.key),
    ['admin.issue_disk', 'admin.issue_epg', 'admin.issue_new_check', 'admin.issue_srv_away', 'admin.issue_no_server']);
  assert.deepEqual(currentProblems({ problems: [] }, { servers: [], issues: [] }), []);
});

test('servers tile and table count the servers waiting for enrollment (#78)', () => {
  assert.deepEqual(serversTile({ servers_up: 2, servers_total: 2, servers_waiting: 3 }),
    { value: '2 / 5', away: 0, waiting: 3, sub: [['admin.dash_servers_waiting', { n: 3 }]] });
  assert.deepEqual(serversTile({ servers_up: 1, servers_total: 2, servers_waiting: 1 }).sub,
    [['admin.dash_servers_away', { n: 1 }], ['admin.dash_servers_waiting', { n: 1 }]]);
  const allUp = serversTile({ servers_up: 2, servers_total: 2, servers_waiting: 0 });
  assert.equal(allUp.value, '2 / 2');
  assert.deepEqual(allUp.sub, [['admin.dash_servers_ok', {}]]);
  const srv = (id, state) => ({ id, state });
  assert.deepEqual(dashTableServers([srv(1, 'up'), srv(2, 'pending'), srv(3, 'away'), srv(4, 'cancelled'), srv(5, 'draining')]).map((s) => s.id), [1, 3, 5]);
});

test('channel quality problems count running channels only (#131)', () => {
  const live = [
    { online: true, frozen: true }, { online: true, no_audio: true, loops: 2 }, { online: true, low_bitrate: true },
    { online: false, frozen: true }, { online: true },
  ];
  assert.deepEqual(channelProblems(live), { frozen: 1, looping: 1, silent: 1, total: 2 });
  assert.deepEqual(channelProblems(undefined), { frozen: 0, looping: 0, silent: 0, total: 0 });
});
