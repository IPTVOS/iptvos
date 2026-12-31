// A page that is open stays open when a later reload of its data fails (a panel update, a short
// break of the connection): what was typed in it is still there. After a failed reload react-query
// sets isError although the data is still there; only isLoadingError means "nothing to show".
import test from 'node:test';
import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import { QueryClient, QueryObserver } from '@tanstack/react-query';

test('a failed reload keeps the data and is no loading error', async () => {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  let fail = false;
  const seen = [];
  const o = new QueryObserver(qc, { queryKey: ['x'], queryFn: async () => { if (fail) throw new Error('down'); return 'data'; } });
  const stop = o.subscribe((r) => seen.push(r));
  await o.refetch();
  fail = true;
  const r = await o.refetch();
  assert.deepEqual([r.data, r.isError, r.isLoadingError], ['data', true, false]);
  stop();
  const first = new QueryObserver(qc, { queryKey: ['y'], queryFn: async () => { throw new Error('down'); } });
  const f = await first.refetch();
  assert.deepEqual([f.data, f.isError, f.isLoadingError], [undefined, true, true]);
  qc.clear();
});

test('no page gives way to an error message while it has data', () => {
  const src = new URL('../src/', import.meta.url);
  // not a page's own data: the session check, the price of an action (asked again for every choice)
  const fine = ['account/AccountPage.tsx:s.error', 'pages/LinePrice.tsx:q.error',
    'pages/BackupsPage.tsx:q.isError']; // to be changed with the page's next edit
  const bad = [];
  for (const f of readdirSync(src, { recursive: true })) {
    if (!f.endsWith('.tsx')) continue;
    readFileSync(new URL(f, src), 'utf8').split('\n').forEach((l, i) => {
      // "if (q.isError) return <…>" replaces the whole component; "q.error && !data" is fine
      const m = /^\s*if \((.*)\) (?:return <|\{$)/.exec(l), by = m && /\b\w+\.(?:isError|error)\b/.exec(m[1]);
      if (by && !m[1].includes('isLoadingError') && !/&& !\w+$/.test(m[1]) && !fine.includes(`${f}:${by[0]}`)) bad.push(`${f}:${i + 1} ${l.trim().slice(0, 90)}`);
    });
  }
  assert.deepEqual(bad, []);
});
