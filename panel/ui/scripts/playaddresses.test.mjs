// node --test scripts/*.test.mjs (Node 23.6+ runs the .ts module as is)
// A server's play addresses (#190) and proxies (#191) on the server page (src/lib/playAddresses.ts).
import test from 'node:test';
import assert from 'node:assert/strict';
import { addrTone, addressesBody, hostPart, move, newRow, normAddress, parseCountries, parseNames, scopeOf, toRow } from '../src/lib/playAddresses.ts';

test('a play address as typed', () => {
  assert.equal(normAddress(' TV.Example.com/ '), 'https://tv.example.com');
  assert.equal(normAddress('http://198.51.100.7:8080'), 'http://198.51.100.7:8080');
  assert.equal(normAddress('https://lb1.example.com.'), 'https://lb1.example.com');
  for (const bad of ['', 'ftp://x.example.com', 'https://x.example.com/live', 'https://u:p@x.example.com', 'https://x.example.com?a=1', 'https://-x.example.com']) {
    assert.equal(normAddress(bad), null, bad);
  }
});

test('country codes', () => {
  assert.deepEqual(parseCountries('de, TR;de nl'), ['DE', 'TR', 'NL']);
  assert.deepEqual(parseCountries(''), []);
  assert.equal(parseCountries('Germany'), null);
});

test('the editor rows to the request', () => {
  const rows = [
    { id: 4, url: 'https://lb1.example.com', enabled: true, scope: 'all', reseller_id: null, countries: '', tls: true, panel: true },
    { url: 'tv.example.org', enabled: false, scope: 'reseller', reseller_id: 7, countries: 'de', tls: true, panel: false },
    { url: 'de.example.com', enabled: true, scope: 'country', reseller_id: 3, countries: 'de at', tls: false, panel: false },
  ];
  assert.deepEqual(addressesBody(rows), { addresses: [
    { id: 4, url: 'https://lb1.example.com', enabled: true, reseller_id: null, countries: [], tls: true, panel: false }, // the panel mark is Main's
    { url: 'https://tv.example.org', enabled: false, reseller_id: 7, countries: [], tls: true, panel: false },
    { url: 'http://de.example.com', enabled: true, reseller_id: null, countries: ['DE', 'AT'], tls: false, panel: false }, // no certificate: HTTP
  ] });
  // Main: its rows are http://name; the panel mark on its addresses for everyone
  assert.deepEqual(addressesBody(rows, true), { addresses: [
    { id: 4, url: 'http://lb1.example.com', enabled: true, reseller_id: null, countries: [], tls: true, panel: true },
    { url: 'http://tv.example.org', enabled: false, reseller_id: 7, countries: [], tls: true, panel: false },
    { url: 'http://de.example.com', enabled: true, reseller_id: null, countries: ['DE', 'AT'], tls: false, panel: false },
  ] });
  assert.deepEqual(addressesBody([newRow('tv1.example.com'), newRow('http://TV1.example.com')], true), { bad: 1 }); // the same name on Main
  assert.deepEqual(addressesBody([rows[0], { ...rows[0], id: undefined }]), { bad: 1 }); // twice
  assert.deepEqual(addressesBody([{ ...rows[2], countries: '' }]), { bad: 0 }); // a country address without a country
  assert.deepEqual(addressesBody([{ ...rows[1], reseller_id: null }]), { bad: 0 }); // a reseller address without a reseller
});

test('scope, tone and order', () => {
  assert.equal(scopeOf({ reseller_id: 2, countries: [] }), 'reseller');
  assert.equal(scopeOf({ reseller_id: null, countries: ['DE'] }), 'country');
  assert.equal(scopeOf({ reseller_id: null, countries: [] }), 'all');
  assert.deepEqual(toRow({ id: 1, url: 'https://a.example.com', enabled: true, reseller_id: null, countries: ['DE', 'AT'], tls: true, panel: false }),
    { id: 1, url: 'https://a.example.com', enabled: true, scope: 'country', reseller_id: null, countries: 'DE, AT', tls: true, panel: false });
  assert.deepEqual(toRow({ id: 2, url: 'http://tv.example.com', enabled: true, reseller_id: null, countries: [], tls: false, panel: true }, true),
    { id: 2, url: 'tv.example.com', enabled: true, scope: 'all', reseller_id: null, countries: '', tls: false, panel: true });
  assert.equal(addrTone({ enabled: false, state: 'failed' }), 'neutral');
  assert.equal(addrTone({ enabled: true, state: 'failed' }), 'danger');
  assert.equal(addrTone({ enabled: true, state: 'pending' }), 'warning');
  assert.equal(addrTone({ enabled: true, state: 'ok' }), 'success');
  assert.deepEqual(move([1, 2, 3], 0, 1), [2, 1, 3]);
  assert.deepEqual(move([1, 2, 3], 0, -1), [1, 2, 3]);
});

test('several names at once (Add domains)', () => {
  const rows = [newRow('tv1.example.com')];
  assert.deepEqual(parseNames(' TV2.example.com,tv3.example.com\n tv1.example.com; tv2.example.com  bad_name.example http://198.51.100.7:8080 x/y ', rows, true),
    { names: ['tv2.example.com', 'tv3.example.com', '198.51.100.7:8080'], bad: ['bad_name.example', 'x/y'] });
  assert.deepEqual(parseNames('tv2.example.com', rows), { names: ['https://tv2.example.com'], bad: [] });
  assert.deepEqual(parseNames('https://tv1.example.com', rows), { names: [], bad: [] }); // already there
  const ten = Array.from({ length: 10 }, (_, i) => `tv${i + 1}.example.com`).join(', ');
  assert.equal(parseNames(ten, [], true).names.length, 10);
  assert.equal(hostPart('http://tv.example.com:8080'), 'tv.example.com:8080');
  assert.deepEqual(newRow('a.example.com'), { url: 'a.example.com', enabled: true, scope: 'all', reseller_id: null, countries: '', tls: true, panel: false });
});
