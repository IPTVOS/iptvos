// node --test scripts/*.test.mjs (Node 23.6+ runs the .ts module as is)
// The traffic dashboard's own logic (src/components/analytics/model.ts): its state in the
// address, the report request, durations, changes against the period before.
import test from 'node:test';
import assert from 'node:assert/strict';
import {
  DEFAULT_STATE, NO_VALUE, apiQuery, change, convRate, filterValue, fmtDuration, fmtMetric, fmtRate, fmtSlot, fmtSpan, readState, share, writeState,
} from '../src/components/analytics/model.ts';

const sp = (s) => new URLSearchParams(s);

test('an empty address is the default: 30 days, sessions against session duration', () => {
  assert.deepEqual(readState(sp('')), DEFAULT_STATE);
  assert.equal(writeState(sp(''), DEFAULT_STATE).toString(), '');
});

test('the state reads back as it was written, and the page\'s other keys stay', () => {
  const s = { range: '90d', from: '', to: '', site: 'sf:north', dc: true, filters: { country: 'DE', page: '/plans', referrer: NO_VALUE }, m1: 'visitors', m2: 'bounce_rate' };
  const url = writeState(sp('tab=stats&range=7d&f_os=iOS'), s);
  assert.equal(url.get('tab'), 'stats');
  assert.equal(url.get('f_os'), null); // a filter that is no longer set leaves the address
  assert.deepEqual(readState(url), s);
});

test('dates win over a range and only whole, ordered days count', () => {
  assert.deepEqual(readState(sp('range=7d&from=2026-11-01&to=2026-11-30')), { ...DEFAULT_STATE, range: 'custom', from: '2026-11-01', to: '2026-11-30' });
  assert.equal(readState(sp('from=2026-11-30&to=2026-11-01')).range, '30d');
  assert.equal(readState(sp('from=yesterday&to=2026-11-01')).range, '30d');
  assert.equal(readState(sp('range=fortnight')).range, '30d');
  const custom = { ...DEFAULT_STATE, range: 'custom', from: '2026-11-01', to: '2026-11-30' };
  assert.equal(writeState(sp(''), custom).toString(), 'from=2026-11-01&to=2026-11-30');
});

test('the chart never shows one figure twice; unknown figures fall back', () => {
  assert.equal(readState(sp('m1=views&m2=views')).m2, 'none');
  assert.equal(readState(sp('m1=likes')).m1, 'sessions');
  assert.equal(readState(sp('m2=none')).m2, 'none');
});

test('the report request uses the API\'s names: range or dates, site, dc, filters', () => {
  assert.equal(apiQuery(DEFAULT_STATE), 'range=30d');
  const s = { ...DEFAULT_STATE, range: 'custom', from: '2026-11-01', to: '2026-11-30', site: 'shop', dc: true, filters: { country: 'DE', entry: '/' } };
  assert.equal(apiQuery(s), 'from=2026-11-01&to=2026-11-30&site=shop&dc=1&entry=%2F&country=DE');
  assert.equal(apiQuery(DEFAULT_STATE, { dim: 'page', offset: 50 }), 'range=30d&dim=page&offset=50');
  // the chart's series are the page's business, not the API's
  assert.equal(apiQuery({ ...DEFAULT_STATE, m1: 'views', m2: 'none' }), 'range=30d');
});

test('the empty value of a row has a name as a filter', () => {
  assert.equal(filterValue(''), NO_VALUE);
  assert.equal(filterValue('DE'), 'DE');
});

test('durations read as 1h 3m, 40m 27s, 52s', () => {
  assert.equal(fmtDuration(3780), '1h 3m');
  assert.equal(fmtDuration(2427), '40m 27s');
  assert.equal(fmtDuration(52), '52s');
  assert.equal(fmtDuration(0), '0s');
  assert.equal(fmtDuration(59.6), '1m 0s');
  assert.equal(fmtDuration(null), '–');
  assert.equal(fmtDuration(undefined), '–');
});

test('a rate without sessions is a dash, not zero', () => {
  assert.equal(fmtRate(null, 'en'), '–');
  assert.equal(fmtRate(0.5, 'en'), '50 %');
  assert.equal(fmtRate(0.0421, 'en'), '4.2 %');
  assert.equal(fmtRate(0, 'en'), '0 %');
  assert.equal(fmtMetric('bounce_rate', 0.25, 'en'), '25 %');
  assert.equal(fmtMetric('duration_avg_s', 65, 'en'), '1m 5s');
  assert.equal(fmtMetric('visitors', 12345, 'en'), '12,345');
  assert.equal(fmtMetric('views', null, 'en'), '0');
});

test('a change is good or bad by the figure: fewer bounces is good', () => {
  assert.deepEqual(change(120, 100), { pct: 20, good: true });
  assert.deepEqual(change(80, 100), { pct: -20, good: false });
  assert.deepEqual(change(0.4, 0.5, true), { pct: -20, good: true });
  assert.deepEqual(change(0.6, 0.5, true), { pct: 20, good: false });
  assert.deepEqual(change(100, 100), { pct: 0, good: null });
  // nothing to compare with: no invented +100 %
  assert.deepEqual(change(5, 0), { pct: null, good: null });
  assert.deepEqual(change(5, null), { pct: null, good: null });
  assert.deepEqual(change(null, 5), { pct: null, good: null });
});

test('a slot is shown by the report\'s clock, not the browser\'s time zone', () => {
  assert.equal(fmtSlot('2026-12-03T14:00', 'hour', 'en-GB'), '14:00');
  assert.equal(fmtSlot('2026-12-03', 'day', 'en-GB'), '3 Dec');
  assert.equal(fmtSlot('2026-12-01', 'month', 'en-GB'), 'Dec 2026');
  assert.match(fmtSlot('2026-12-03', 'day', 'en-GB', true), /Thu.*3 Dec 2026/);
  assert.match(fmtSlot('2026-11-30', 'week', 'en-GB'), /30 Nov/);
});

test('bars and rates', () => {
  assert.equal(share(5, 10), 50);
  assert.equal(share(5, 0), 0);
  assert.equal(share(20, 10), 100);
  assert.equal(convRate(5, 100), 0.05);
  assert.equal(convRate(5, 0), null);
});

test('the comparison is named by its days', () => {
  assert.equal(fmtSpan({ from: '2026-11-01', to: '2026-11-03' }, 'en-GB'), '1 Nov – 3 Nov');
  assert.equal(fmtSpan({ from: '2026-12-02', to: '2026-12-02' }, 'en-GB'), '2 Dec');
});
