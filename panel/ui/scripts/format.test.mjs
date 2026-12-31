// Dates, numbers and prices follow the page's language (src/lib/format.ts), not English and not the browser's.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import { dateTime, fmtRelative, formatLocale, money, setFormatLocale } from '../src/lib/format.ts';

test('without a language given: the language of the page', () => {
  setFormatLocale('de');
  assert.equal(formatLocale(), 'de');
  assert.match(dateTime('2027-03-05T12:00:00Z'), /^5\. März 2027/);
  assert.match(money(123450), /^1\.234,50/);
  assert.match(fmtRelative(new Date(Date.now() - 3 * 60_000).toISOString()), /^vor 3 /);
  assert.equal((12345).toLocaleString(formatLocale()), '12.345');
  setFormatLocale('en');
  assert.match(dateTime('2027-03-05T12:00:00Z'), /^Mar 5, 2027/);
});

const src = new URL('../src/', import.meta.url);

test('the page sets its language, and nothing is formatted in the browser\'s', () => {
  assert.match(readFileSync(new URL('lib/i18n.tsx', src), 'utf8'), /setFormatLocale\(data\.lang/);
  const bad = [];
  for (const f of readdirSync(src, { recursive: true })) {
    if (!/\.tsx?$/.test(f)) continue;
    readFileSync(new URL(f, src), 'utf8').split('\n').forEach((l, i) => {
      if (/\.toLocale(Date|Time)?String\((\)|undefined|\[\])/.test(l)) bad.push(`${f}:${i + 1}`);
    });
  }
  assert.deepEqual(bad, []);
});
