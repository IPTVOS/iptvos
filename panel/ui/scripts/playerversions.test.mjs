// node --test scripts/*.test.mjs (Node 23.6+ runs the .ts module as is)
// A title in several languages in the web player (src/player/versions.ts): what its versions are called,
// which one opens, the one list of languages while it plays, and the episodes of a series.
import test from 'node:test';
import assert from 'node:assert/strict';

const { carryPosition, END_MARGIN, choiceLabel, episodeVersion, episodeVersions, langCode, languageChoices, newest, pickVersion, qualityName, rememberChoice, shortLang, versionLabels } = await import('../src/player/versions.ts');
const { begunTitles } = await import('../src/player/titles.ts');

const names = { de: 'Deutsch', en: 'English', fr: 'Français' };
const name = (c) => names[c] ?? c;
const film = (id, languages, resolution = 1080, more = {}) => ({ stream_id: id, name: `Harbour Lights ${id}`, languages, quality: { resolution, hdr: false }, container_extension: 'mkv', ...more });

test('a version is called by its languages, with the picture where two read the same', () => {
  const l = versionLabels([film(1, ['de']), film(2, ['en']), film(3, ['en'], 2160), film(4, ['de', 'en'])], name);
  assert.deepEqual([...l.values()], ['Deutsch', 'English (1080p)', 'English (4K)', 'Deutsch + English']);
});

test('two versions of one language and one picture are told apart by their titles; one without a language has its title', () => {
  const l = versionLabels([film(1, ['en']), film(2, ['en']), film(3, [])], name);
  assert.deepEqual([...l.values()], ['English (1080p) · Harbour Lights 1', 'English (1080p) · Harbour Lights 2', 'Harbour Lights 3']);
});

test('picture names', () => {
  assert.equal(qualityName({ resolution: 2160, hdr: true }), '4K HDR');
  assert.equal(qualityName({ resolution: 720, hdr: false }), '720p');
  assert.equal(qualityName({ resolution: 0, hdr: false }), '');
  assert.equal(qualityName(undefined), '');
});

test('the page opens with the viewer\'s choice for the title, else the panel\'s default, else the one opened', () => {
  const vs = [film(1, ['de'], 1080, { current: true }), film(2, ['en'], 1080, { default: true }), film(3, ['fr'])];
  assert.equal(pickVersion(vs, 3).stream_id, 3);
  assert.equal(pickVersion(vs, 99).stream_id, 2); // a choice for a version the line sees no longer
  assert.equal(pickVersion(vs).stream_id, 2);
  assert.equal(pickVersion([vs[0], vs[2]]).stream_id, 1);
  assert.equal(pickVersion([]), undefined);
});

test('track codes of a file and languages of a version are one language', () => {
  assert.equal(shortLang('ger'), 'de');
  assert.equal(shortLang('deu'), 'de');
  assert.equal(shortLang('de-DE'), 'de');
  assert.equal(shortLang('und'), '');
  assert.equal(shortLang(undefined), '');
  assert.equal(langCode('fre'), 'fr');
  assert.equal(langCode('xyz'), 'xyz');
});

const labels = (list) => list.map((c) => `${c.on ? '*' : ''}${choiceLabel(c, name, '?')}`);

test('while it plays: the other versions stand beside the current one, a sharper one says so', () => {
  const vs = [film(1, ['de'], 1080, { current: true }), film(2, ['en']), film(3, ['en'], 2160)];
  const list = languageChoices([], -1, vs); // the browser plays the file itself: no track list
  assert.deepEqual(labels(list), ['*Deutsch', 'English', 'English (4K)']);
  assert.deepEqual(list.map((c) => c.version), [undefined, 2, 3]);
});

test('while it plays: a language the file has as a track is not offered a second time as a version', () => {
  const vs = [film(1, ['de', 'en'], 1080, { current: true }), film(2, ['en']), film(3, ['fr']), film(4, ['en'], 2160)];
  const list = languageChoices([{ index: 0, lang: 'ger' }, { index: 1, lang: 'eng' }], 1, vs);
  assert.deepEqual(labels(list), ['Deutsch', '*English', 'Français', 'English (4K)']);
  assert.deepEqual(list.map((c) => c.track ?? `v${c.version}`), [0, 1, 'v3', 'v4']);
});

test('while it plays: a file with one track that names no language is in its version\'s language', () => {
  const vs = [film(1, ['de'], 1080, { current: true }), film(2, ['de']), film(3, ['en'])];
  assert.deepEqual(labels(languageChoices([{ index: 0, lang: 'und' }], -1, vs)), ['*Deutsch', 'English']);
});

test('while it plays: a version with two languages is offered in each; from the sharper one the others name their picture', () => {
  const vs = [film(1, ['en'], 2160, { current: true }), film(2, ['de', 'en'])];
  const list = languageChoices([], -1, vs);
  assert.deepEqual(labels(list), ['*English', 'Deutsch (1080p)', 'English (1080p)']);
  assert.deepEqual(list.slice(1).map((c) => c.langs), [['de'], ['en']]);
});

test('a row without a known language has the name of its track or version', () => {
  assert.equal(choiceLabel({ key: 'a', langs: [], quality: '', name: 'Commentary', on: false }, name, '?'), 'Commentary');
  assert.equal(choiceLabel({ key: 'a', langs: [], quality: '4K', on: false }, name, '?'), '? (4K)');
});

const show = (id, languages, episodes, more = {}) => ({ series_id: id, name: `Night Ferry ${id}`, languages, episodes, ...more });
const eps = (base, ...nums) => nums.map((n) => ({ episode_num: n, id: String(base + n), container_extension: 'mkv' }));

test('an episode plays in the language of the series; one it lacks there plays in the best other version', () => {
  const de = show(10, ['de'], { 1: eps(100, 1, 2) }), en = show(20, ['en'], { 1: eps(200, 1, 2, 3), 2: eps(220, 1) }), fr = show(30, ['fr'], { 1: eps(300, 3) });
  const vs = [en, de, fr]; // the panel's order: its default first
  assert.equal(episodeVersion(vs, 10, 1, 2).id, '102');
  const other = episodeVersion(vs, 10, 1, 3);
  assert.deepEqual([other.id, other.version.series_id], ['203', 20]);
  assert.equal(episodeVersion(vs, 30, '2', 1).id, '221');
  assert.equal(episodeVersion(vs, 10, 9, 9), undefined);
  // the player's list for an episode: the versions that hold it, the playing one marked
  assert.deepEqual(episodeVersions(vs, 1, 3, '203').map((v) => [v.series_id, v.current]), [[20, true], [30, false]]);
});

test('the newest position among the versions of a title counts', () => {
  const resume = { 'movie:1': { at: 5, pos: 100 }, 'movie:2': { at: 9, pos: 700 } };
  assert.equal(newest(resume, ['movie:1', 'movie:2', 'movie:3']).pos, 700);
  assert.equal(newest(resume, ['movie:3']), undefined);
});

test('continue watching lists a title once, also when another of its versions was watched', () => {
  const list = [{ id: 1, ids: [1, 2] }, { id: 5 }, { id: 7, ids: [7, 8] }];
  const resume = { 'movie:2': { at: 50 }, 'movie:5': { at: 90 }, 'movie:1': { at: 10 } };
  assert.deepEqual(begunTitles('movie', list, resume).map((x) => x.id), [5, 1]);
});

test('the choices for titles are kept for the last 300', () => {
  let all = {};
  for (let i = 0; i < 305; i++) all = rememberChoice(all, `work:${i}`, i);
  all = rememberChoice(all, 'work:10', 1);
  assert.equal(Object.keys(all).length, 300);
  assert.equal(all['work:10'], 1);
  assert.equal(all['work:4'], undefined);
  assert.equal(all['work:304'], 304);
});

test('a position carried to another version stays inside it', () => {
  assert.equal(carryPosition(600, 5400, 5400), 600, 'the same length: where it was');
  assert.equal(carryPosition(5350, 5400, 5395), 5350, 'a second more or less is the same film');
  assert.equal(carryPosition(0, 5400, 3000), 0);
  assert.equal(carryPosition(600, 5400, 0), 600, 'the new length is not known: as it was');
  assert.equal(carryPosition(600, 0, 5400), 600, 'the old length is not known: as it was, inside the new one');
  assert.equal(carryPosition(5000, 0, 3000), 3000 - END_MARGIN);
  // a shorter cut: not into its last minutes, which would count as watched to the end
  assert.equal(carryPosition(5000, 5400, 3000), 3000 - END_MARGIN);
  assert.equal(carryPosition(1000, 5400, 3000), 1000);
  assert.equal(carryPosition(50, 300, 100), 0, 'shorter than the margin: from its start');
  // 25 against 24 pictures a second: the same scene is earlier or later by about 4 %
  assert.ok(Math.abs(carryPosition(3000, 6000, 5754) - 2877) < 0.5);
  assert.ok(Math.abs(carryPosition(3000, 5754, 6000) - 3128.3) < 0.5);
  assert.ok(Math.abs(carryPosition(5990, 6000, 5754) - 5744.4) < 0.5, 'the same scene near the end stays near the end');
  assert.equal(carryPosition(5753.9, 5754, 6000) < 6000, true);
  // another cut by more than that: no guess, only the limit
  assert.equal(carryPosition(3000, 6000, 5000), 3000);
});
