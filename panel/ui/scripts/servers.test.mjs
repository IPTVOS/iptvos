// node --test scripts/*.test.mjs (Node 23.6+ runs the .ts module as is)
// The Servers list's addresses and resource bars and the server page's helpers (src/lib/serverPage.ts, #145).
import test from 'node:test';
import assert from 'node:assert/strict';
import { NIC_IGNORE, cardBusyBps, chartRows, countriesOf, issueFixKey, loadAdvice, mainIP, nicBusy, nicPct, nicSpeed, parseASNs, parseMbps, preferList, rateTick, resourceBars, sendingBps, seriesNow, sortDisks, vodUse } from '../src/lib/serverPage.ts';

const host = (extra = {}) => ({ cpu_pct: 37.4, cores: 8, mem_used: 3e9, mem_total: 12e9, uptime_s: 3600, net_in_bps: 50e6, net_out_bps: 800e6, ...extra });

test('the address a row shows: public first, the rest counted', () => {
  const ips = [{ ip: '10.0.0.5', private: true }, { ip: '198.51.100.10', country: 'DE' }, { ip: '203.0.113.10', country: 'NL' }];
  assert.deepEqual(mainIP(ips), { ip: ips[1], more: 2 });
  assert.deepEqual(mainIP([ips[0]]), { ip: ips[0], more: 0 });
  assert.deepEqual(mainIP(null), { ip: null, more: 0 });
  assert.deepEqual(countriesOf([...ips, { ip: '198.51.100.11', country: 'DE' }, { ip: '192.0.2.1' }]), ['DE', 'NL']);
});

test('resource bars of a connected server; "–" without a report', () => {
  const s = { connected: true, host: host(), disk_pct: 61.5, nic_mbps: 1000, out_bps: 700e6 };
  assert.deepEqual(resourceBars(s), { cpu: 37.4, ram: 25, disk: 61.5, net: 80 });
  assert.equal(resourceBars({ ...s, connected: false }), null);
  assert.equal(resourceBars({ ...s, host: null }), null);
  // an agent before protocol 18: no disk; no card speed: no network bar
  assert.deepEqual(resourceBars({ ...s, disk_pct: null, nic_mbps: 0 }), { cpu: 37.4, ram: 25, disk: null, net: null });
  assert.equal(resourceBars({ ...s, host: host({ mem_total: 0 }) }).ram, null);
});

test('network card share and the 90 % hint', () => {
  const s = { host: host(), nic_mbps: 1000, out_bps: 0 };
  assert.equal(sendingBps(s), 800e6);
  assert.equal(sendingBps({ host: null, out_bps: 5e6 }), 5e6); // an older agent: its viewers' data
  assert.equal(nicPct(s), 80);
  assert.equal(nicBusy(s), false);
  assert.equal(nicBusy({ ...s, host: host({ net_out_bps: 950e6 }) }), true);
  assert.equal(nicBusy({ ...s, host: host({ net_out_bps: 0, net_in_bps: 920e6 }) }), true); // a source node reads as much
  assert.equal(nicPct({ ...s, nic_mbps: 0 }), null);
  assert.equal(nicPct({ ...s, host: host({ net_out_bps: 5e9 }) }), 100);
});

test('card speed: typed wins, else detected (#189)', () => {
  assert.deepEqual(nicSpeed({ host: host({ nic_mbps: 10000 }), nic_mbps: 0 }), { mbps: 10000, source: 'detected' });
  assert.deepEqual(nicSpeed({ host: host({ nic_mbps: 10000 }), nic_mbps: 1000 }), { mbps: 1000, source: 'manual' });
  assert.deepEqual(nicSpeed({ host: host(), nic_mbps: 0 }), { mbps: 0, source: null }); // a virtual card, or an agent before 22
  assert.deepEqual(nicSpeed({ host: null, nic_mbps: 0 }), { mbps: 0, source: null });
  // the bar and the hint use the detected speed when nothing is typed
  assert.equal(nicPct({ host: host({ nic_mbps: 1000 }), nic_mbps: 0, out_bps: 0 }), 80);
  assert.equal(nicPct({ host: host({ nic_mbps: 0 }), nic_mbps: 0, out_bps: 0 }), null);
  // a virtual card's speed is unknown unless typed; -1: the operator ignores the detected one
  assert.deepEqual(nicSpeed({ host: host({ nic_mbps: 10000, nic_virtual: true }), nic_mbps: 0 }), { mbps: 0, source: 'virtual' });
  assert.deepEqual(nicSpeed({ host: host({ nic_mbps: 10000, nic_virtual: true }), nic_mbps: 1000 }), { mbps: 1000, source: 'manual' });
  assert.deepEqual(nicSpeed({ host: host({ nic_mbps: 10000 }), nic_mbps: NIC_IGNORE }), { mbps: 0, source: 'ignored' });
  assert.equal(nicPct({ host: host({ nic_mbps: 10000 }), nic_mbps: NIC_IGNORE, out_bps: 0 }), null);
});

test('card share on the card itself, not every interface summed (#189)', () => {
  // a bond of two 1 Gbit/s cards sends 1.2 Gbit/s; the sum of bond and members says 2.4
  const bond = host({ nic_mbps: 2000, nic_if: 'bond0', nic_out_bps: 1.2e9, nic_in_bps: 0.1e9, net_out_bps: 2.4e9, net_in_bps: 0.2e9 });
  assert.equal(cardBusyBps({ host: bond, out_bps: 0 }), 1.2e9);
  assert.equal(nicPct({ host: bond, nic_mbps: 0, out_bps: 0 }), 60);
  // an agent that names no card interface: the sum, as before
  assert.equal(cardBusyBps({ host: host(), out_bps: 0 }), 800e6);
});

test('disks and storage', () => {
  assert.deepEqual(sortDisks([{ mount: '/srv', total: 100, used: 20 }, { mount: '/', total: 10, used: 9 }, { mount: '/a', total: 100, used: 20 }]).map((d) => d.mount), ['/', '/a', '/srv']);
  assert.deepEqual(sortDisks(undefined), []);
  assert.deepEqual(vodUse({ vod_library: true, vod_cache: false, vod_total: 1000, vod_free: 250 }), { kind: 'library', used: 750, total: 1000 });
  assert.deepEqual(vodUse({ vod_library: false, vod_cache: true, vod_total: 1000, vod_free: 1000 }), { kind: 'cache', used: 0, total: 1000 });
  assert.equal(vodUse({ vod_library: false, vod_cache: false, vod_total: 1000, vod_free: 1 }), null);
  assert.equal(vodUse(null), null);
});

test('chart rows: Mbit/s, a gap breaks the line', () => {
  const p = (min, extra = {}) => ({ t: new Date(Date.UTC(2026, 11, 13, 10, min)).toISOString(), cpu: 10, mem: 20, disk: 30, net_in: 1e6, net_out: 4e6, viewers: 2, ...extra });
  const rows = chartRows([p(0), p(1, { net_out: null, net_in: null, cpu: null }), p(10, { cpu: 40 })]);
  assert.equal(rows.length, 4);
  assert.equal(rows[0].out, 4);
  assert.equal(rows[1].out, null);
  assert.equal(rows[2].cpu, null); // the gap after minute 1
  assert.equal(rows[2].t, Date.UTC(2026, 11, 13, 10, 2));
  assert.deepEqual(seriesNow(rows, 'cpu'), { now: 40, peak: 40 });
  assert.deepEqual(seriesNow(rows, 'out'), { now: 4, peak: 4 });
  assert.deepEqual(seriesNow([], 'mem'), { now: null, peak: null });
});

test('settings fields and axis labels', () => {
  assert.equal(parseMbps(''), 0);
  assert.equal(parseMbps(' 1000 '), 1000);
  assert.equal(parseMbps('1,5'), null);
  assert.equal(parseMbps('-1'), null);
  assert.equal(parseMbps('99999999'), null);
  assert.equal(rateTick(0), '0');
  assert.equal(rateTick(0.25), '250k');
  assert.equal(rateTick(12.34), '12.3M');
  assert.equal(rateTick(1200), '1.2G');
  assert.equal(rateTick(2000), '2G');
});

// ---- #156: the Servers list of the 2.0 design language --------------------------------------------------
import { attentionOf, moveId, serverFilter, serverHost, serverMatches, serverState, serverTotals } from '../src/lib/serverPage.ts';

const srv = (extra = {}) => ({
  id: 1, name: 'LB Frankfurt', status: 'active', enrolled: true, connected: true, agent_version: '2.0.0', protocol: 19, draining: false, drain: false,
  viewers: 10, capacity: 200, ping_ms: 12, behind: false, role: 'lb', ssh_host: '', play_url: 'http://lb1.example.com', play_at: 'http://lb1.example.com',
  host: host(), disk_pct: 40, nic_mbps: 10_000, out_bps: 0, ips: [{ ip: '198.51.100.10', country: 'DE' }, { ip: '10.0.0.5', private: true }], ...extra,
});

test('a server state, one word each', () => {
  assert.equal(serverState(srv()), 'up');
  assert.equal(serverState(srv({ drain: true })), 'draining');
  assert.equal(serverState(srv({ connected: false })), 'away');
  assert.equal(serverState(srv({ enrolled: false })), 'waiting');
  assert.equal(serverState(srv({ status: 'cancelled' })), 'cancelled');
  assert.equal(serverState(srv({ protocol: 2 })), 'old');
});

test('attention: thresholds, slow ping, an old agent, a drain; nothing for an offline server', () => {
  assert.deepEqual(attentionOf(srv()), []);
  assert.deepEqual(attentionOf(srv({ host: host({ cpu_pct: 81 }) })), ['cpu']);
  assert.deepEqual(attentionOf(srv({ viewers: 160 })), ['viewers']);
  assert.deepEqual(attentionOf(srv({ ping_ms: 150, behind: true, drain: true })), ['ping', 'behind', 'draining']);
  assert.deepEqual(attentionOf(srv({ host: host({ net_out_bps: 8.5e9 }) })), ['net']);
  assert.deepEqual(attentionOf(srv({ connected: false, behind: true })), []);
});

test('filters, host, search', () => {
  const list = [srv(), srv({ id: 2, connected: false }), srv({ id: 3, enrolled: false }), srv({ id: 4, behind: true })];
  assert.deepEqual(list.filter((s) => serverFilter(s, 'online')).map((s) => s.id), [1, 4]);
  assert.deepEqual(list.filter((s) => serverFilter(s, 'attention')).map((s) => s.id), [2, 4]);
  assert.deepEqual(list.filter((s) => serverFilter(s, 'offline')).map((s) => s.id), [2, 3]);
  assert.equal(list.filter((s) => serverFilter(s, 'all')).length, 4);
  assert.equal(serverHost(srv()), 'lb1.example.com');
  assert.equal(serverHost(srv({ ssh_host: 'lb-ssh.example.com' })), 'lb-ssh.example.com');
  assert.equal(serverHost(srv({ play_url: '', play_at: '' })), '');
  assert.ok(serverMatches(srv(), 'frank'));
  assert.ok(serverMatches(srv(), 'de 198.51'));
  assert.ok(serverMatches(srv(), 'LB1.EXAMPLE'));
  assert.ok(!serverMatches(srv(), 'nl'));
  assert.ok(serverMatches(srv(), '  '));
});

test('moving a row with its menu', () => {
  assert.deepEqual(moveId([1, 2, 3, 4], 3, 'top'), [3, 1, 2, 4]);
  assert.deepEqual(moveId([1, 2, 3, 4], 3, 'up'), [1, 3, 2, 4]);
  assert.deepEqual(moveId([1, 2, 3, 4], 3, 'down'), [1, 2, 4, 3]);
  assert.deepEqual(moveId([1, 2, 3, 4], 1, 'bottom'), [2, 3, 4, 1]);
  assert.deepEqual(moveId([1, 2, 3, 4], 1, 'up'), [1, 2, 3, 4]);
  assert.deepEqual(moveId([1, 2, 3, 4], 4, 'down'), [1, 2, 3, 4]);
  assert.deepEqual(moveId([1, 2], 9, 'top'), [1, 2]);
});

test('the summary totals', () => {
  const t = serverTotals([srv(), srv({ id: 2, viewers: 5, nic_mbps: 0, host: host({ cpu_pct: 96 }) }), srv({ id: 3, connected: false }), srv({ id: 4, enrolled: false })]);
  assert.deepEqual(t, { total: 4, online: 2, viewers: 15, sending: 1600e6, capacity: 10_000e6, attention: 2 });
});

// ---- #183: a server's errors; #182: its certificate --------------------------------------------------------
import { certDaysLeft, markIssues, needsLook, serverIssues } from '../src/lib/serverPage.ts';

test('a server\'s errors: critical first, "away" only in the state, unknown kinds left out', () => {
  const s = srv({ connected: false, issues: [
    { kind: 'update_needed', level: 'warning', reason: 'no_updater' },
    { kind: 'away', level: 'critical' },
    { kind: 'port_unreachable', level: 'critical' },
    { kind: 'something_new', level: 'critical' },
  ] });
  assert.deepEqual(serverIssues(s).map((i) => i.kind), ['away', 'port_unreachable', 'update_needed']);
  assert.deepEqual(markIssues(s).map((i) => i.kind), ['port_unreachable', 'update_needed']);
  assert.deepEqual(serverIssues(srv()), []);
  assert.deepEqual(serverIssues(srv({ issues: null })), []);
});

test('needs a look: its load, its version or an error, also while it is away', () => {
  assert.ok(!needsLook(srv()));
  assert.ok(needsLook(srv({ behind: true })));
  assert.ok(needsLook(srv({ issues: [{ kind: 'disk_full', level: 'critical' }] })));
  const away = srv({ id: 2, connected: false, issues: [{ kind: 'away', level: 'critical' }] });
  const awayAndOld = srv({ id: 3, connected: false, issues: [{ kind: 'away', level: 'critical' }, { kind: 'update_failed', level: 'warning' }] });
  assert.ok(needsLook(away)); // the dashboard names it as a problem
  assert.ok(needsLook(srv({ role: 'main', enrolled: false }))); // so is Main without its agent
  assert.ok(!needsLook(srv({ enrolled: false }))); // a server just added waits for its installation
  assert.ok(!needsLook(srv({ status: 'cancelled', connected: false })));
  assert.ok(needsLook(awayAndOld));
  const list = [srv(), away, awayAndOld];
  assert.deepEqual(list.filter((s) => serverFilter(s, 'attention')).map((s) => s.id), [2, 3]);
  assert.equal(serverTotals(list).attention, 2);
});

test('the days a certificate has left', () => {
  const now = Date.parse('2026-12-19T12:00:00Z');
  assert.equal(certDaysLeft(null, now), null);
  assert.equal(certDaysLeft({}, now), null);
  assert.equal(certDaysLeft({ not_after: '2026-12-25T13:00:00Z' }, now), 6);
  assert.equal(certDaysLeft({ not_after: '2026-12-18T12:00:00Z' }, now), 0);
});

test("a certificate error's next step: Caddy's on Main, the panel's elsewhere", () => {
  assert.equal(issueFixKey({ kind: 'cert_failed' }, 'main'), 'admin.srv_iss_cert_failed_main_fix');
  assert.equal(issueFixKey({ kind: 'cert_failed' }, 'lb'), 'admin.srv_iss_cert_failed_fix');
  assert.equal(issueFixKey({ kind: 'cert_expiring' }, 'main'), 'admin.srv_iss_cert_expiring_fix');
});

test('which viewers a server prefers', () => {
  assert.equal(preferList({}), null);
  assert.equal(preferList({ prefer_mode: '', prefer_countries: null, prefer_asns: null }), null);
  assert.deepEqual(preferList({ prefer_mode: 'only', prefer_countries: ['DE', 'AT'], prefer_asns: [64500, 64501] }),
    { short: 'DE, AT, AS64500 +1', all: 'DE, AT, AS64500, AS64501' });
  assert.deepEqual(parseASNs(' as64500, 64501;AS64500 '), [64500, 64501]);
  assert.deepEqual(parseASNs(''), []);
  for (const bad of ['DE', 'AS', '0', 'AS4294967296', '-5', '1.5']) assert.equal(parseASNs(bad), null, bad);
});

test('the advice from the last day: the tightest part in the busiest minutes, nothing without enough minutes', () => {
  const day = (f) => Array.from({ length: 200 }, (_, i) => ({ t: new Date(Date.UTC(2027, 0, 1, 0, i)).toISOString(), cpu: 30, mem: 40, disk: 5, net_in: 1e6, net_out: 100e6, viewers: i === 70 ? 90 : 10, ...f(i) }));
  assert.equal(loadAdvice(day(() => ({})).slice(0, 59), 1000), null);
  assert.deepEqual(loadAdvice(day(() => ({})), 1000), { tight: false, what: 'mem', pct: 40, at: '2027-01-01T01:10:00.000Z', viewers: 90 });
  // a few busy minutes are no reason; a tenth of the day is
  assert.equal(loadAdvice(day((i) => (i < 5 ? { cpu: 99 } : {})), 1000).tight, false);
  const busy = loadAdvice(day((i) => (i < 20 ? { cpu: 97 } : {})), 1000);
  assert.deepEqual([busy.tight, busy.what, busy.pct], [true, 'cpu', 97]);
  // the network counts only when the card's speed is known
  assert.equal(loadAdvice(day(() => ({ net_out: 900e6 })), 1000).what, 'net');
  assert.equal(loadAdvice(day(() => ({ net_out: 900e6 })), 0).what, 'mem');
});
