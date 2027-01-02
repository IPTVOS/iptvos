import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import { networkName, reachFieldOk, reachParse, reachShare, verdictKey } from '../src/lib/reach.ts';

test('reach watch settings: ranges as the panel checks them (#193)', () => {
  const ok = { min_viewers: '20', drop_pct: '90', min_sent: '25', fail_pct: '50', min_lines: '5' };
  assert.deepEqual(reachParse(ok, true), { on: true, min_viewers: 20, drop_pct: 90, min_sent: 25, fail_pct: 50, min_lines: 5 });
  assert.equal(reachParse({ ...ok, min_lines: '0' }, true), null);
  assert.equal(reachParse({ ...ok, min_lines: '51' }, true), null);
  assert.equal(reachParse({ ...ok, drop_pct: '49' }, true), null);
  assert.equal(reachParse({ ...ok, min_viewers: '4' }, true), null);
  assert.equal(reachParse({ ...ok, fail_pct: '101' }, false), null);
  assert.equal(reachParse({ ...ok, min_sent: '1.5' }, true), null);
  assert.equal(reachParse({ ...ok, min_sent: '' }, true), null);
  assert.equal(reachFieldOk('drop_pct', ' 100 '), true);
  assert.equal(reachFieldOk('min_viewers', '10001'), false);
});

test('Monitor › Reach: shares, names and the sentence of a verdict', () => {
  assert.equal(reachShare(0, 0), null);
  assert.equal(reachShare(999, 1000), 99);
  assert.equal(reachShare(10, 10), 100);
  assert.equal(reachShare(0, 41), 0);
  assert.equal(networkName({ network: '', asn: 64500 }), 'AS64500');
  assert.equal(networkName({ network: 'Example Net', asn: 64500 }), 'Example Net');
  assert.equal(verdictKey('fine', 'gone'), 'admin.re_where_fine');
  assert.equal(verdictKey('fine', 'worse'), 'admin.re_where_fine_worse');
  assert.equal(verdictKey('fine'), 'admin.re_chk_fine');
  assert.equal(verdictKey('cert_expired', 'gone'), 'admin.re_where_cert_expired');
});

const texts = (l) => JSON.parse(fs.readFileSync(new URL(`../../internal/i18n/locales/${l}.json`, import.meta.url), 'utf8'));

test('Monitor › Reach: two networks of a server may have a finding, so none is called the only one', () => {
  for (const [lang, only] of Object.entries({ en: /\bonly\b/, de: /\bnur\b/, tr: /yalnızca|sadece/, fr: /\bseul/, es: /\bsolo\b/ })) {
    const t = texts(lang);
    for (const k of ['fine', 'fine_one', 'fine_worse', 'fine_worse_one']) assert.doesNotMatch(t[`admin.re_where_${k}`], only, `${lang} ${k}`);
  }
});

test('the words of every verdict, and of incidents that earlier versions stored', () => {
  for (const lang of ['en', 'de', 'tr', 'fr', 'es']) {
    const t = texts(lang);
    for (const v of ['fine', 'part', 'no_name', 'elsewhere', 'down', 'address_down', 'cert_expired', 'cert_name', 'cert_untrusted', 'no_answer', 'unknown']) {
      assert.ok(t[`admin.re_where_${v}`], `${lang} ${v}`);
    }
    for (const arg of ['who', 'server', 'fails', 'starts', 'before']) assert.ok(t['notify.reach_fail']?.includes(`{${arg}}`), `${lang} reach_fail ${arg}`);
  }
});
