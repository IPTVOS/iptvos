// The player's programme panel (src/player/epg.ts): only a programme that has started is "now".
import test from 'node:test';
import assert from 'node:assert/strict';
import { nowAndNext } from '../src/player/epg.ts';

const e = (title, start, stop) => ({ title, description: '', start_timestamp: String(start), stop_timestamp: String(stop) });
const titles = ({ cur, next }) => [cur?.title, next.map((x) => x.title)];

test('the running programme and the ones after it', () => {
  assert.deepEqual(titles(nowAndNext([e('A', 0, 10), e('B', 10, 20), e('C', 20, 30)], 12)), ['B', ['C']]);
  assert.deepEqual(titles(nowAndNext([e('B', 10, 20)], 10)), ['B', []]);
});

test('a gap in the guide: nothing runs, the next one stays next', () => {
  assert.deepEqual(titles(nowAndNext([e('Later', 100, 200)], 50)), [undefined, ['Later']]);
  assert.deepEqual(titles(nowAndNext([e('A', 0, 10), e('Later', 100, 200)], 50)), [undefined, ['Later']]);
  assert.deepEqual(titles(nowAndNext([], 50)), [undefined, []]);
});
