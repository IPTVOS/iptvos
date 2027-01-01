// Templates of categories and bouquets (src/lib/catalogTemplates.ts): what is sent of a template.
import test from 'node:test';
import assert from 'node:assert/strict';
import { categoryKey, pickContent, withPrefix } from '../src/lib/catalogTemplates.ts';

const content = {
  categories: [{ name: 'News', type: 'live' }, { name: 'Sports', type: 'live' }, { name: 'Kids', type: 'live' }],
  bouquets: [{ name: 'Basic', categories: [0, 2] }, { name: 'All', categories: [0, 1, 2] }],
};

test('the prefix goes in front of every name', () => {
  const p = withPrefix(content, 'DE | ');
  assert.equal(p.categories[0].name, 'DE | News');
  assert.equal(p.bouquets[1].name, 'DE | All');
  assert.equal(withPrefix(content, ' '), content);
});

test('what is not ticked stays out and the positions move', () => {
  const r = pickContent(content, new Set(['c0', 'b0']), new Set(), new Set());
  assert.deepEqual(r.categories.map((c) => c.name), ['Sports', 'Kids']);
  assert.deepEqual(r.bouquets, [{ name: 'All', categories: [0, 1] }]);
});

test('a new bouquet takes categories that are there; a present bouquet is left out', () => {
  const r = pickContent(content, new Set(['c0']), new Set([categoryKey('live', 'news')]), new Set(['all']));
  assert.equal(r.categories.length, 3);
  assert.deepEqual(r.bouquets, [{ name: 'Basic', categories: [0, 2] }]);
});
