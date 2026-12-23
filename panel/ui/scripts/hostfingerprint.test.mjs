// node --test scripts/*.test.mjs (Node 23.6+ runs the .ts module as is)
// The SSH fingerprint field of "Add load balancer" and "Update agent" (src/lib/hostFingerprint.ts):
// what the page reads from the field and what it sends. The fingerprints here are made in the
// test from random bytes; they belong to no server.
import test from 'node:test';
import assert from 'node:assert/strict';
import { randomBytes } from 'node:crypto';
import fs from 'node:fs';
import { HOST_KEY_FILES, installRequest, readFingerprint, takesFingerprint } from '../src/lib/hostFingerprint.ts';

const make = () => `SHA256:${randomBytes(32).toString('base64').replace(/=+$/, '')}`;
const fp = make(), other = make();
const form = (extra = {}) => ({ name: ' lb-test ', host: ' 203.0.113.10 ', port: '22', password: 'synthetic-test-password', fingerprint: fp, ...extra });

test('a complete fingerprint, typed or pasted with its ssh-keygen line', () => {
  for (let i = 0; i < 200; i++) { const x = make(); assert.deepEqual(readFingerprint(x), { value: x, problem: null }); }
  assert.deepEqual(readFingerprint(`  ${fp}\n`), { value: fp, problem: null });
  assert.deepEqual(readFingerprint(`256 ${fp} root@lb-test (ED25519)`), { value: fp, problem: null });
  assert.deepEqual(readFingerprint(`256 ${fp} root@lb-test (ED25519)\n256 ${fp} root@lb-test (ED25519)`), { value: fp, problem: null });
});

test('everything else is named and gives nothing to send', () => {
  const digest = fp.slice(7);
  const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/';
  const loose = digest.slice(0, 42) + alphabet[alphabet.indexOf(digest[42]) | 1]; // trailing bits that belong to no digest
  const cases = {
    '': 'empty', '   ': 'empty', '\n\t': 'empty',
    'SHA256:': 'incomplete', [fp.slice(0, 30)]: 'incomplete', [fp.slice(0, -1)]: 'incomplete',
    [`${fp}A`]: 'format', [`${fp}=`]: 'format', [digest]: 'format', [`sha256:${digest}`]: 'format',
    [`SHA256:${loose}`]: 'format', [`SHA256:${digest.slice(0, 41)}-_`]: 'format', [`SHA256:${digest.slice(0, 20)}*${digest.slice(21)}`]: 'format',
    'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIexampleexampleexampleexampleexampleexample': 'format',
    'yes': 'format', 'SHA256:*': 'format',
    'MD5:1b:5c:7e:6e:1c:9a:58:0a:3f:7e:92:11:2f:0e:5d:aa': 'md5', '1b:5c:7e:6e:1c:9a:58:0a:3f:7e:92:11:2f:0e:5d:aa': 'md5',
    '256 MD5:1b:5c:7e:6e:1c:9a:58:0a:3f:7e:92:11:2f:0e:5d:aa root@lb-test (ED25519)': 'md5',
    [`256 ${fp} root@lb-test (ED25519)\n256 ${other} root@lb-test (ECDSA)`]: 'several', [`${fp} ${other}`]: 'several',
  };
  for (const [input, problem] of Object.entries(cases)) assert.deepEqual(readFingerprint(input), { value: '', problem }, JSON.stringify(input));
});

test('a new server: IP and password are enough; a fingerprint, when given, must be complete', () => {
  assert.equal(takesFingerprint(undefined), true);
  assert.deepEqual(installRequest(undefined, form()), { path: '/api/admin/engine/install',
    body: { name: 'lb-test', host: '203.0.113.10', port: 22, password: 'synthetic-test-password', host_fingerprint: fp } });
  assert.equal(installRequest(undefined, form({ fingerprint: `256 ${fp} root@lb-test (ED25519)` })).body.host_fingerprint, fp);
  // an empty field: no fingerprint in the request at all (the panel accepts the key on first use)
  for (const fingerprint of ['', ' ', '\n\t']) {
    assert.deepEqual(installRequest(undefined, form({ fingerprint })), { path: '/api/admin/engine/install',
      body: { name: 'lb-test', host: '203.0.113.10', port: 22, password: 'synthetic-test-password' } }, JSON.stringify(fingerprint));
  }
  for (const fingerprint of [fp.slice(0, 30), `${fp}=`, `${fp} ${other}`, 'MD5:1b:5c:7e:6e:1c:9a:58:0a:3f:7e:92:11:2f:0e:5d:aa']) {
    assert.equal(installRequest(undefined, form({ fingerprint })), null, JSON.stringify(fingerprint));
  }
  for (const extra of [{ password: '' }, { host: ' ' }, { port: '0' }, { port: '70000' }, { port: '2.5' }, { port: 'x' }]) assert.equal(installRequest(undefined, form(extra)), null, JSON.stringify(extra));
});

test('update: the fingerprint only while the server has no saved key', () => {
  // a saved key decides: the page sends no fingerprint, whatever is left in the field
  for (const fingerprint of ['', fp, other, 'x']) {
    assert.equal(takesFingerprint({ id: 7, ssh_pinned: true }), false);
    assert.deepEqual(installRequest({ id: 7, ssh_pinned: true }, form({ fingerprint })),
      { path: '/api/admin/engine/servers/7/install', body: { password: 'synthetic-test-password' } });
  }
  // no saved key (also a list from before this field: no ssh_pinned at all): as for a new server
  for (const server of [{ id: 7, ssh_pinned: false }, { id: 7 }]) {
    assert.equal(takesFingerprint(server), true);
    assert.deepEqual(installRequest(server, form()),
      { path: '/api/admin/engine/servers/7/install', body: { password: 'synthetic-test-password', host_fingerprint: fp } });
    assert.deepEqual(installRequest(server, form({ fingerprint: '' })),
      { path: '/api/admin/engine/servers/7/install', body: { password: 'synthetic-test-password' } });
    for (const fingerprint of [fp.slice(0, 30), `${fp} ${other}`]) assert.equal(installRequest(server, form({ fingerprint })), null);
    assert.equal(installRequest(server, form({ password: '' })), null);
  }
});

test('the window: one way to send, the field and its words in every language', () => {
  const src = fs.readFileSync(new URL('../src/pages/LbInstallModal.tsx', import.meta.url), 'utf8');
  // the only install request of the window is the one installRequest made
  assert.equal(src.match(/api<\{ job: InstallJob \}>\('POST', req\.path, req\.body\)/g)?.length, 1);
  assert.equal([...src.matchAll(/'POST',\s*[`'"][^`'"]*install/g)].length, 0, 'an install request written by hand');
  // what the server showed is never offered as the value to enter
  // (the field is set from the operator's typing only; the job's host_key is shown after a match, never put into the field)
  assert.equal(src.match(/setFingerprint\(/g)?.length, 1);
  assert.doesNotMatch(src, /setFingerprint\([^)]*host_key/);
  assert.match(src, /job\.host_key && job\.steps\[0\]\?\.status === 'done'/);
  // the field is optional and folded away: the Install button does not wait for it
  assert.match(src, /<summary className="[^"]*">\{t\('admin\.srv_advanced'\)\}<\/summary>/);
  assert.match(src, /job\.host_key_first_use/);
  const keys = ['admin.srv_fingerprint', 'admin.srv_fingerprint_hint', 'admin.srv_advanced', 'admin.srv_fingerprint_optional',
    'admin.srv_fingerprint_optional_update', 'admin.srv_host_key_first_use', 'admin.srv_ssh_key_first_use', 'admin.srv_ssh_forget',
    'admin.srv_ssh_forget_title', 'admin.srv_ssh_forget_desc', 'admin.srv_ssh_forget_go', 'admin.srv_ssh_forget_done',
    'admin.srv_fingerprint_how',
    'admin.srv_fingerprint_how_1', 'admin.srv_fingerprint_how_2', 'admin.srv_fingerprint_how_3', 'admin.srv_fingerprint_how_why',
    ...['md5', 'several', 'incomplete', 'format'].map((p) => `admin.srv_fingerprint_err_${p}`),
    'admin.srv_host_key_kind', 'admin.srv_err_host_key_mismatch', 'admin.srv_err_host_key_changed', 'admin.srv_err_record_changed',
    'error.engine_host_fingerprint_invalid', 'error.engine_host_key_saved'];
  const en = JSON.parse(fs.readFileSync(new URL('../../internal/i18n/locales/en.json', import.meta.url), 'utf8'));
  for (const lang of ['en', 'tr', 'de', 'fr', 'es']) {
    const x = JSON.parse(fs.readFileSync(new URL(`../../internal/i18n/locales/${lang}.json`, import.meta.url), 'utf8'));
    for (const k of keys) {
      assert.ok(typeof x[k] === 'string' && x[k].trim(), `${lang}: ${k}`);
      if (lang !== 'en') assert.notEqual(x[k], en[k], `${lang}: ${k} is still the English text`);
      assert.deepEqual((x[k].match(/\{[a-z]+\}/g) ?? []).sort(), (en[k].match(/\{[a-z]+\}/g) ?? []).sort(), `${lang}: ${k} placeholders`);
    }
    assert.match(x['admin.srv_fingerprint'], /SHA256/);
    assert.match(x['admin.srv_fingerprint_err_several'], /\(ED25519\)/);
    assert.equal(x['error.engine_host_fingerprint_required'], undefined, `${lang}: the fingerprint is optional`);
  }
  // the kinds install_ssh.go names (keyTypeName), each with the file to read in the console
  assert.deepEqual(HOST_KEY_FILES, { ED25519: 'ssh_host_ed25519_key.pub', ECDSA: 'ssh_host_ecdsa_key.pub', RSA: 'ssh_host_rsa_key.pub' });
  const go = fs.readFileSync(new URL('../../internal/streamlink/install_ssh.go', import.meta.url), 'utf8');
  for (const kind of Object.keys(HOST_KEY_FILES)) assert.ok(go.includes(`return "${kind}"`), `install_ssh.go names ${kind}`);
  assert.equal(HOST_KEY_FILES.other, undefined);
});
