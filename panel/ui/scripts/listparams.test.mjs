// node --test scripts/*.test.mjs (Node 23.6+ runs the .ts module as is)
// A server-paged list's state in the URL (src/lib/listParams.ts, behind useListParams):
// what is written reads back the same, defaults stay out of the URL, the API gets it all.
import test from 'node:test';
import assert from 'node:assert/strict';
import { listApiQuery, readListParams, parseViews, renameView, saveView, viewQuery, withListParam, withListSort, MAX_VIEWS } from '../src/lib/listParams.ts';

const SEG = ['active', 'quiet'];
const KEYS = ['panels'];
const D = { sort: 'since', dir: 'desc', perPage: 50 };
const read = (sp) => readListParams(sp, SEG, KEYS, D);

test('an empty URL is the defaults: page 1, the default sort, all', () => {
  const p = read(new URLSearchParams());
  assert.deepEqual(p, { f: 'all', q: '', page: 1, perPage: 50, sort: 'since', dir: 'desc', from: '', to: '', filters: {} });
  assert.equal(listApiQuery(p).toString(), 'page=1&per_page=50&sort=since&dir=desc');
});

test('round trip: what the setters write reads back the same', () => {
  let sp = new URLSearchParams();
  sp = withListParam(sp, 'f', 'quiet', D);
  sp = withListParam(sp, 'q', 'smith', D);
  sp = withListParam(sp, 'from', '2026-11-01', D);
  sp = withListParam(sp, 'to', '2026-11-30', D);
  sp = withListParam(sp, 'panels', 'none', D);
  sp = withListParam(sp, 'per_page', '100', D);
  sp = withListSort(sp, { key: 'email', dir: 'asc' }, D);
  sp = withListParam(sp, 'page', '3', D);
  const p = read(new URLSearchParams(sp.toString())); // through a reload
  assert.deepEqual(p, { f: 'quiet', q: 'smith', page: 3, perPage: 100, sort: 'email', dir: 'asc', from: '2026-11-01', to: '2026-11-30', filters: { panels: 'none' } });
  assert.equal(listApiQuery(p, { activity: p.f }).toString(),
    'page=3&per_page=100&sort=email&dir=asc&q=smith&from=2026-11-01&to=2026-11-30&panels=none&activity=quiet');
});

test('a new filter, search, sort or page size starts from page 1; the page alone does not', () => {
  const sp = new URLSearchParams('page=4&q=a');
  assert.equal(withListParam(sp, 'q', 'b', D).get('page'), null);
  assert.equal(withListParam(sp, 'per_page', '25', D).get('page'), null);
  assert.equal(withListSort(sp, { key: 'email', dir: 'asc' }, D).get('page'), null);
  assert.equal(withListParam(sp, 'page', '5', D).get('page'), '5');
  assert.equal(withListParam(sp, 'page', '1', D).get('page'), null); // page 1 is not written
});

test('defaults and "all" are left out of the URL', () => {
  let sp = withListParam(new URLSearchParams('f=quiet&per_page=100'), 'f', 'all', D);
  sp = withListParam(sp, 'per_page', '50', D);
  assert.equal(sp.toString(), '');
  assert.equal(withListSort(new URLSearchParams('sort=email&dir=asc'), { key: 'since', dir: 'desc' }, D).toString(), '');
  assert.equal(withListSort(new URLSearchParams('sort=email'), undefined, D).toString(), '');
});

test('bad values in the URL count as unset', () => {
  const p = read(new URLSearchParams('f=deleted&page=-2&per_page=7&dir=up&from=yesterday&to=2026-1-1&panels=all'));
  assert.equal(p.f, 'all');
  assert.equal(p.page, 1);
  assert.equal(p.perPage, 50);
  assert.equal(p.from, '');
  assert.equal(p.to, '');
  assert.deepEqual(p.filters, {});
  // a sort without a direction is ascending
  assert.equal(read(new URLSearchParams('sort=email')).dir, 'asc');
});

test('saved views: the URL without the page, in a fixed order; at most MAX_VIEWS, a name replaces', () => {
  assert.equal(viewQuery(new URLSearchParams('q=x&page=3&f=quiet')), 'f=quiet&q=x');
  assert.equal(viewQuery(new URLSearchParams('f=quiet&q=x')), viewQuery(new URLSearchParams('q=x&f=quiet')));
  let v = [];
  for (let i = 1; i <= MAX_VIEWS + 1; i++) v = saveView(v, { name: `v${i}`, query: `q=${i}` });
  assert.equal(v.length, MAX_VIEWS);
  assert.equal(v[0].name, 'v2');
  const names = v.map((x) => x.name);
  v = saveView(v, { name: 'v3', query: 'q=new' });
  assert.deepEqual(v.map((x) => x.name), names);
  assert.equal(v[1].query, 'q=new');
  assert.equal(renameView(v, 'v3', ' '), null);
  assert.equal(renameView(v, 'v3', 'v4'), null);
  assert.equal(renameView(v, 'v3', ' Due ')[1].name, 'Due');
  assert.deepEqual(parseViews(JSON.stringify(v)), v);
  for (const bad of [null, '', '{', '{"a":1}', '[null,{"name":1,"query":"q"},{"name":"","query":""}]']) assert.deepEqual(parseViews(bad), []);
});
