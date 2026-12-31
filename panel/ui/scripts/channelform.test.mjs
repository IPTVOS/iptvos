// The channel editor's helpers (src/lib/channelForm.ts).
import test from 'node:test';
import assert from 'node:assert/strict';
import { foldIn, headersFor, playsOn } from '../src/lib/channelForm.ts';

const row = (url, providerId = 0, hlsMax = 0) => ({ url, providerId, hlsMax });
const none = { ua: '', referer: '', extra: '' };

test('a refetch never overwrites an edited field', () => {
  const initial = { backups: [row('http://a/1')], bouquetIds: [1], delay: null };
  // nothing edited: the data comes in
  assert.deepEqual(foldIn(initial, initial, { backups: [row('http://b/1')] }).backups, [row('http://b/1')]);
  // a backup typed but not saved: the refetch after "Check source" keeps it
  const edited = { ...initial, backups: [row('http://a/1'), row('http://typed/1')] };
  assert.deepEqual(foldIn(edited, initial, { backups: [row('http://a/1')] }).backups, edited.backups);
  // the other fields still follow
  assert.deepEqual(foldIn(edited, initial, { bouquetIds: [2] }), { ...edited, bouquetIds: [2] });
});

test('request headers belong to their source', () => {
  const old = { url: 'http://a.example/1.ts', headers: { ua: 'old/1', referer: 'http://ref/', extra: 'Cookie: a=1' } };
  assert.deepEqual(headersFor('http://b.example/1.ts', old), none);
  assert.deepEqual(headersFor('http://A.example/2.ts', old), { ...none, extra: 'Cookie: a=1' });
  assert.deepEqual(headersFor('http://b.example/1.ts', old, { ua: 'list/1', referer: '' }), { ua: 'list/1', referer: '', extra: '' });
  assert.deepEqual(headersFor(old.url, { url: 'http://b.example/1.ts', headers: none }, old.headers), old.headers);
});

test('saving cuts a running channel only when the source it plays changed', () => {
  const a = row('http://a.example/1.ts', 1), b = row('http://b.example/1.ts', 2), c = row('http://c.example/1.ts');
  const ua = (id) => (id === 2 ? 'prov/2' : '');
  const saved = { rows: [a, b], headers: none };
  const on = (rows, headers = none, playing = 0, direct = false) => playsOn(saved, { rows, headers }, playing, direct, ua);
  assert.equal(on([a, c, b]), true); // a backup more
  assert.equal(on([a]), true); // the other one gone
  assert.equal(on([b, a]), true); // moved down
  assert.equal(on([b, a], none, 0, true), false); // a direct channel plays the main source only
  assert.equal(on([c, b]), false); // replaced
  assert.equal(on([{ ...a, hlsMax: 2000 }, b]), false);
  assert.equal(on([a, b], { ...none, ua: 'own/1' }), false); // another user agent
  assert.equal(on([c, b], none, 1), true); // plays the backup: a new main source does not cut it
  assert.equal(on([a, { ...b, providerId: 0 }], none, 1), false); // read with another provider's user agent
  assert.equal(on([a], none, 1), false);
  assert.equal(on([a, b], none, -1), true); // plays nothing known
});
