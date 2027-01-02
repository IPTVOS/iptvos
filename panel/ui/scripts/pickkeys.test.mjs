// Two dialogs pick from the providers' playlists: a channel's source (ProviderStreamPicker) and titles for the
// library (PickFromProvider). Each has its own words: a text shared by both is wrong in one of them.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const keys = (file) => new Set(readFileSync(new URL(`../src/pages/${file}`, import.meta.url), 'utf8').match(/admin\.pick_\w+/g));

test('the two pick dialogs share no text', () => {
  const channel = keys('ProviderStreamPicker.tsx'), titles = keys('titles/PickFromProvider.tsx');
  assert.ok(channel.size > 3 && titles.size > 3);
  assert.deepEqual([...titles].filter((k) => channel.has(k)), []);
});
