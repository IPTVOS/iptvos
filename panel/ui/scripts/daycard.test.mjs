// node --test scripts/*.test.mjs – the dashboard's day and waiting work (src/lib/dayCard.ts)
import test from 'node:test';
import assert from 'node:assert/strict';
import { changePct, daySeries, waitingWork } from '../src/lib/dayCard.ts';

const since = '2027-01-01T00:00:00Z';
const at = (min) => new Date(Date.parse(since) + min * 60_000).toISOString();

test('the day in parts: the most viewers of main, the rate of all servers; a gap stays a gap', () => {
  const s = daySeries([
    { id: 'main', points: [{ t: at(0), viewers: 3, tx_kbps: 100 }, { t: at(5), viewers: 5, tx_kbps: 300 }, { t: at(1440), viewers: 1, tx_kbps: 0 }] },
    { id: 'engine-2', points: [{ t: at(0), viewers: 9, tx_kbps: 50 }, { t: at(5), viewers: 9, tx_kbps: 50 }] },
  ], since, 24);
  assert.equal(s.viewers.length, 24);
  assert.equal(s.viewers[0], 5);
  assert.equal(s.tx[0], 250);
  assert.equal(s.viewers[1], null);
  assert.equal(s.tx[1], null);
  assert.equal(s.viewers[23], 1); // the sample at the very end
});

test('the change in percent, none without a day to compare', () => {
  assert.equal(changePct(120, 100), 20);
  assert.equal(changePct(50, 200), -75);
  assert.equal(changePct(5, 5), 0);
  for (const b of [0, null, undefined]) assert.equal(changePct(5, b), null);
});

const now = Date.parse('2027-01-10T00:00:00Z');
const prov = (id, x) => ({ id, name: `Demo ${id}`, enabled: true, max_connections: 2, in_use: [], account: { exp_date: null }, ...x });

test('nothing waits: an empty list', () => {
  assert.deepEqual(waitingWork({}, () => true, now), []);
  assert.deepEqual(waitingWork({ providers: [prov(1, {})], tickets: 0, inbox: { requests: 0, due: 0 } }, () => true, now), []);
});

test('providers: expired, expiring and full; one by its page, several by the list; a switched off one is left out', () => {
  const w = waitingWork({ providers: [
    prov(1, { account: { exp_date: '2027-01-09T00:00:00Z' } }),
    prov(2, { account: { exp_date: '2027-01-12T12:00:00Z' }, in_use: ['a', 'b'] }),
    prov(3, { in_use: ['a', 'b', 'c'] }),
    prov(4, { enabled: false, account: { exp_date: '2027-01-01T00:00:00Z' } }),
    prov(5, { max_connections: 0, in_use: ['a'] }),
    prov(6, { account: { exp_date: '2027-01-01T00:00:00Z', unlimited: true } }),
  ] }, () => true, now);
  assert.deepEqual(w.map((x) => [x.key, x.to]), [['prov_expired', '/providers/1'], ['prov_expiring', '/providers/2'], ['prov_full', '/providers']]);
  assert.equal(w[1].args.days, 3);
  assert.equal(w[2].args.n, 2);
});

test('only what the account may open, each with its filtered page', () => {
  const d = { providers: [prov(1, { in_use: ['a', 'b'] })], tickets: 1, inbox: { requests: 2, reports: 1, orders: 3, due: 4 } };
  assert.deepEqual(waitingWork(d, () => true, now).map((x) => x.to), ['/providers/1', '/orders', '/tickets', '/reports', '/lines?f=due', '/requests']);
  assert.deepEqual(waitingWork(d, (p) => p === '/lines', now).map((x) => [x.text, x.to]), [['admin.wait_due', '/lines?f=due']]);
  assert.equal(waitingWork(d, (p) => p === '/tickets', now)[0].text, 'admin.wait_tickets_one');
});
