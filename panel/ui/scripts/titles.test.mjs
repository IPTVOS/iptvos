// node --test scripts/*.test.mjs (Node 23.6+ runs the .ts module as is)
// The web player's own decisions: speeds, the next episode, similar titles, what was begun, trailers, channel numbers.
import test from 'node:test';
import assert from 'node:assert/strict';
import { begunTitles, channelByNumber, episodeAfter, keepPlaces, lastChannel, similarTitles, stepSpeed, trailerURL } from '../src/player/titles.ts';

test('the speed moves a step and stays within its ends', () => {
  assert.equal(stepSpeed(1, 1), 1.25);
  assert.equal(stepSpeed(1, -1), 0.75);
  assert.equal(stepSpeed(2, 1), 2);
  assert.equal(stepSpeed(0.5, -1), 0.5);
  assert.equal(stepSpeed(3, 1), 1);
});

test('the next episode crosses into the next season, in the order of numbers', () => {
  const eps = { 10: [{ id: '30' }], 2: [{ id: '20' }, { id: '21' }], 3: [], 1: [{ id: '10' }] };
  assert.equal(episodeAfter(eps, 10).id, '20');
  assert.equal(episodeAfter(eps, '21').id, '30');
  assert.equal(episodeAfter(eps, '30'), undefined);
  assert.equal(episodeAfter(eps, 'x'), undefined);
  assert.equal(episodeAfter(undefined, '1'), undefined);
});

const title = (id, categories, more = {}) => ({ id, title: `Title ${id}`, rating: 5, year: '2020', categories, genres: [], ...more });

test('similar titles share a category or genre, a rare one counts more', () => {
  const of = title(1, ['all', 'rare']);
  const list = [of, ...Array.from({ length: 30 }, (_, i) => title(100 + i, ['all'], { rating: 9 })), title(2, ['all', 'rare']), title(3, ['rare']), title(4, ['other'])];
  const got = similarTitles(of, list, 5).map((x) => x.id);
  assert.deepEqual(got.slice(0, 2), [2, 3]);
  assert.equal(got.length, 5);
  assert.ok(!got.includes(1) && !got.includes(4));
  assert.deepEqual(similarTitles(title(1, ['a'], { genres: ['Drama'] }), [title(2, ['b'], { genres: ['drama'] })]).map((x) => x.id), [2]);
});

test('similar titles: each once, and adult ones only next to adult ones', () => {
  const list = [title(2, ['a']), title(2, ['a']), title(3, ['a'], { is_adult: '1' })];
  assert.deepEqual(similarTitles(title(1, ['a']), list).map((x) => x.id), [2]);
  assert.deepEqual(similarTitles(title(1, ['a'], { is_adult: 1 }), list).map((x) => x.id), [3]);
});

test('begun titles: the last watched first, each once, only those of the list', () => {
  const resume = { 'movie:1': { at: 5 }, 'movie:2': { at: 9 }, 'series:3': { at: 20 }, 'movie:4': { at: 30 } };
  assert.deepEqual(begunTitles('movie', [title(1, []), title(1, []), title(2, []), title(3, [])], resume).map((x) => x.id), [2, 1]);
});

test('a trailer is YouTube\'s or none', () => {
  const ok = 'https://www.youtube.com/watch?v=abc-DEF_123';
  for (const v of ['abc-DEF_123', ok, 'http://youtube.com/watch?t=3&v=abc-DEF_123', 'https://youtu.be/abc-DEF_123?si=x', 'https://www.youtube.com/embed/abc-DEF_123']) assert.equal(trailerURL(v), ok, v);
  for (const v of [undefined, '', 'javascript:alert(1)', 'https://example.com/watch?v=abc-DEF_123', 'https://youtube.com.example.com/watch?v=abc-DEF_123', 'short']) assert.equal(trailerURL(v), null, String(v));
});

test('channels by number and the one before', () => {
  const a = { stream_id: 7, num: 12 }, b = { stream_id: 8, num: 120 };
  const byId = new Map([[7, a], [8, b]]);
  assert.equal(channelByNumber([a, b], '12'), a);
  assert.equal(channelByNumber([a, b], '1'), undefined);
  assert.equal(lastChannel([8, 9, 7], 8, byId), a); // 9 is gone or locked
  assert.equal(lastChannel([8], undefined, byId), b);
  assert.equal(lastChannel([8], 8, byId), undefined);
});

test('the recently watched keep their places while their list is open', () => {
  assert.deepEqual(keepPlaces([4, 3, 2, 1], [3, 4, 2, 1]), [4, 3, 2, 1]); // 3 was played from the list
  assert.deepEqual(keepPlaces([4, 3], [9, 4, 3]), [9, 4, 3]); // 9 came from elsewhere
});
