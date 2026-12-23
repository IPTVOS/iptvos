// node --test scripts/*.test.mjs (Node 23.6+ runs the .ts module as is)
// The move of Main (src/lib/move.ts, #147): the new server's commands, where the move stands, the
// address check and the moved panel's way to the new one.
import test from 'node:test';
import assert from 'node:assert/strict';
import { copyCommand, installCommand, moveStep, moveView, movedTarget, reachedCount, validAddress } from '../src/lib/move.ts';

test('the install command is the host command\'s (internal/ctl/move.go)', () => {
  assert.equal(installCommand('203.0.113.5', 'iptvos-20261219-100000-manual.iptvos-backup', false),
    'curl -fsSL https://raw.githubusercontent.com/IPTVOS/iptvos/main/panel/deploy/install-panel.sh | sudo bash -s -- --ip 203.0.113.5 --restore /root/iptvos-20261219-100000-manual.iptvos-backup');
  assert.match(installCommand('new.example.com', 'b.iptvos-backup', true), / --release-token-file \/root\/release-token$/);
});

test('the copy command names the token file only when one is used, and brackets IPv6', () => {
  assert.equal(copyCommand('/var/lib/iptvos/core/backups/', 'b.iptvos-backup', '203.0.113.5', false), 'scp /var/lib/iptvos/core/backups/b.iptvos-backup root@203.0.113.5:/root/');
  assert.equal(copyCommand('/d', 'b', '2001:db8::5', true), 'scp /d/b /etc/iptvos/release-token root@[2001:db8::5]:/root/');
});

test('the view and the step follow the record and this panel\'s part', () => {
  const m = (state) => ({ id: 'x', state, created_at: '', expires_at: '', new_address: '203.0.113.5', source_url: '', failures: 0, voided: false, told: 0, by_hand: false });
  assert.equal(moveView({ move: null, source: false }), 'start');
  assert.equal(moveView({ move: m('prepared'), source: true }), 'prepared');
  assert.equal(moveView({ move: m('prepared'), source: false }), 'claim');
  assert.equal(moveView({ move: m('moved'), source: true }), 'moved');
  assert.equal(moveView({ move: m('arrived'), source: false }), 'arrived');
  assert.equal(moveStep({ move: m('prepared'), source: true, backup_file: null }), 2);
  assert.equal(moveStep({ move: m('prepared'), source: true, backup_file: { name: 'b', size: 1, created_at: '' } }), 3);
  assert.equal(moveStep({ move: null, source: false }), 1);
  assert.equal(moveStep({ move: m('moved'), source: true }), 6);
});

test('the new server\'s address', () => {
  for (const ok of ['203.0.113.5', ' new.example.com ', '2001:db8::5', '[2001:db8::5]', 'Panel-2.Example.org']) assert.ok(validAddress(ok), ok);
  for (const bad of ['', '127.0.0.1', '0.0.0.0', '::1', 'http://x.example.com', 'x.example.com:8444', 'localhost', '300.1.1.1', 'a b.example.com']) assert.ok(!validAddress(bad), bad);
});

test('the load balancers that reached the new Main', () => {
  assert.deepEqual(reachedCount(undefined), { reached: 0, total: 0 });
  assert.deepEqual(reachedCount([{ reached: true }, { reached: false }, { reached: true }]), { reached: 2, total: 3 });
});

test('a moved panel leads to the new one with the same page, never to itself', () => {
  const here = { origin: 'https://old.example.com', pathname: '/k7x2/lines', search: '?page=2' };
  assert.equal(movedTarget('https://new.example.com', here), 'https://new.example.com/k7x2/lines?page=2');
  assert.equal(movedTarget('https://old.example.com', here), null);
  assert.equal(movedTarget('javascript:alert(1)', here), null);
  assert.equal(movedTarget('not a url', here), null);
});
