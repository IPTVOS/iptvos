// node --test scripts/*.test.mjs (Node 23.6+ runs the .ts module as is)
// The Resellers list as a tree (src/lib/accountTree.ts, #152): children under their parent, a search
// keeps the parents of a match, the sort orders siblings, pages are cut between top-level groups.
import test from 'node:test';
import assert from 'node:assert/strict';
import { treeGroups, treePage } from '../src/lib/accountTree.ts';

// made-up accounts: two top-level resellers, the accounts below them and below those; the third
// argument is the reseller group (every account has the role "reseller")
const a = (id, username, group, parent_id = null, credits = 0) => ({ id, username, role: 'reseller', group_name: group, parent_id, credits });
const ACCOUNTS = [
  a(7, 'gamma-sub', 'Subreseller', 2, 5),
  a(1, 'alpha-media', 'Master Reseller', null, 900),
  a(3, 'delta-tv', 'Reseller', 1, 30),
  a(2, 'beta-stream', 'Reseller', 1, 40),
  a(5, 'omega-unlimited', 'Master Reseller', null, 100),
  a(6, 'kappa-tv', 'Reseller', 5, 10),
  a(8, 'zeta-sub', 'Subreseller', 2, 1),
];
const byName = (x, y) => x.username.localeCompare(y.username);
const shape = (groups) => groups.flat().map((r) => `${'-'.repeat(r.depth)}${r.item.username}`).join(' ');

test('every account right under its parent, siblings by name', () => {
  const g = treeGroups(ACCOUNTS, { compare: byName });
  assert.equal(g.length, 2);
  assert.equal(shape(g), 'alpha-media -beta-stream --gamma-sub --zeta-sub -delta-tv omega-unlimited -kappa-tv');
  assert.ok(g.flat().every((r) => r.match));
});

test('the tree lines: last child and the rails of the levels above', () => {
  const rows = treeGroups(ACCOUNTS, { compare: byName }).flat();
  const at = (n) => rows.find((r) => r.item.username === n);
  assert.deepEqual([at('beta-stream').last, at('beta-stream').rails], [false, []]);
  assert.deepEqual([at('gamma-sub').last, at('gamma-sub').rails], [false, [true]]); // beta has delta after it: │ runs on
  assert.deepEqual([at('zeta-sub').last, at('zeta-sub').rails], [true, [true]]);
  assert.deepEqual([at('delta-tv').last, at('kappa-tv').last], [true, true]);
  // under the last reseller no line runs on
  const deep = treeGroups([a(1, 'top', 'Master Reseller'), a(2, 'only', 'Reseller', 1), a(3, 'sub', 'Subreseller', 2)]).flat();
  assert.deepEqual(deep[2].rails, [false]);
});

test('a search keeps the tree: a matching sub-reseller shows with its parents, the parents as context', () => {
  const g = treeGroups(ACCOUNTS, { compare: byName, match: (x) => x.username.includes('zeta') });
  assert.equal(shape(g), 'alpha-media -beta-stream --zeta-sub');
  assert.deepEqual(g.flat().map((r) => r.match), [false, false, true]);
  // a matching parent alone: its children that do not match stay out
  assert.equal(shape(treeGroups(ACCOUNTS, { compare: byName, match: (x) => x.username === 'omega-unlimited' })), 'omega-unlimited');
  // nothing matches: no groups
  assert.deepEqual(treeGroups(ACCOUNTS, { match: () => false }), []);
  // a group filter works the same way
  assert.equal(shape(treeGroups(ACCOUNTS, { compare: byName, match: (x) => x.group_name === 'Reseller' })), 'alpha-media -beta-stream -delta-tv omega-unlimited -kappa-tv');
});

test('a sort orders siblings, the tree stays', () => {
  const byCreditsDesc = (x, y) => y.credits - x.credits;
  assert.equal(shape(treeGroups(ACCOUNTS, { compare: byCreditsDesc })),
    'alpha-media -beta-stream --gamma-sub --zeta-sub -delta-tv omega-unlimited -kappa-tv');
  const byCreditsAsc = (x, y) => x.credits - y.credits;
  assert.equal(shape(treeGroups(ACCOUNTS, { compare: byCreditsAsc })),
    'omega-unlimited -kappa-tv alpha-media -delta-tv -beta-stream --zeta-sub --gamma-sub');
});

test('a new account appears under its parent', () => {
  const more = [...ACCOUNTS, a(9, 'aaa-new', 'Subreseller', 3)];
  assert.equal(shape(treeGroups(more, { compare: byName })),
    'alpha-media -beta-stream --gamma-sub --zeta-sub -delta-tv --aaa-new omega-unlimited -kappa-tv');
});

test('a reseller account: its own row first, the accounts below it at the top; a parent outside the list makes a root', () => {
  const mine = [a(2, 'beta-stream', 'Reseller', 1), a(8, 'zeta-sub', 'Subreseller', 2), a(7, 'gamma-sub', 'Subreseller', 2)];
  const g = treeGroups(mine, { compare: byName, root: (x) => x.parent_id === 2, pinFirst: (x) => x.id === 2 });
  assert.equal(shape(g), 'beta-stream gamma-sub zeta-sub');
  assert.equal(g.length, 3);
  // a loop in the data does not hang and shows nobody twice
  const loop = treeGroups([a(1, 'x', 'Reseller', 2), a(2, 'y', 'Reseller', 1), a(3, 'z', 'Master Reseller')]);
  assert.equal(new Set(loop.flat().map((r) => r.item.id)).size, loop.flat().length);
});

test('pages are cut between top-level groups, never inside one', () => {
  const groups = treeGroups(ACCOUNTS, { compare: byName }); // 5 rows + 2 rows
  let p = treePage(groups, 1, 6);
  assert.deepEqual([p.rows.length, p.page, p.pages, p.from, p.to, p.total], [5, 1, 2, 1, 5, 7]);
  p = treePage(groups, 2, 6);
  assert.deepEqual([p.rows.map((r) => r.item.username), p.from, p.to], [['omega-unlimited', 'kappa-tv'], 6, 7]);
  // one page holds everything
  p = treePage(groups, 1, 50);
  assert.deepEqual([p.rows.length, p.pages, p.from, p.to], [7, 1, 1, 7]);
  // a group larger than a page has a page of its own
  p = treePage(groups, 1, 2);
  assert.deepEqual([p.rows.length, p.pages], [5, 2]);
  // a page past the end shows the last one; none: an empty page 1
  assert.equal(treePage(groups, 9, 6).page, 2);
  assert.deepEqual(treePage([], 3, 25), { rows: [], page: 1, pages: 1, from: 0, to: 0, total: 0 });
});
