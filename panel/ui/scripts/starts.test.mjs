// node --test scripts/*.test.mjs (Node 23.6+ runs the .ts module as is)
// Start history texts (src/lib/startReasons.ts): a 2.0 stream server's
// attempts and track reports name it themselves (#82).
import test from 'node:test';
import assert from 'node:assert/strict';
import { startServer, startText } from '../src/lib/startReasons.ts';

const t = (k) => `«${k}»`; // a translation that is not the key itself
const names = new Map([[3, 'lb-1x']]);

test('the server of a start', () => {
  assert.equal(startServer(0, t, names), '«admin.sr_main»');
  assert.equal(startServer(-1, t, names), '«admin.sr_unknown_server»');
  assert.equal(startServer(3, t, names), 'lb-1x');
  assert.equal(startServer(9, t, names), '#9');
  // a 2.0 server: its id is not a 1.x load balancer's, its name comes along
  assert.equal(startServer(3, t, names, 'stream-two'), 'stream-two');
  assert.equal(startServer(-1, t, names, ''), '«admin.sr_unknown_server»');
});

test('a start in words with its server', () => {
  const a = { stream_id: 1, server: 3, server_name: 'stream-two', at: '', since: '', ok: false, reason: 'source_gone', detail: 'dead: status 404' };
  assert.equal(startText(a, t, names), 'stream-two: «admin.sr_source_gone» (dead: status 404)');
  assert.equal(startText({ ...a, server_name: undefined }, t, names, true), 'lb-1x: «admin.sr_source_gone»');
});
