// A film or series that is there in several languages: its versions as the panel names them
// ("versions" of get_vod_info and get_series_info), and what the player makes of them. No React, no network.

export interface Quality { resolution: number; hdr: boolean }
/** One version of a title the line may see. A film has stream_id, a series series_id and what it holds. */
export interface Version {
  stream_id?: number; series_id?: number; name: string; languages: string[]; subtitles?: string[]; quality?: Quality;
  container_extension?: string; default?: boolean; current?: boolean; /** "1": an adult title, one the age lock holds (adult.ts) */ is_adult?: string; age_lock?: string;
  episodes?: Record<string, { episode_num: number; id: string; container_extension: string }[]>;
}

// ISO 639-2/B codes Intl does not know.
const BIBLIO: Record<string, string> = { ger: 'de', fre: 'fr', dut: 'nl', chi: 'zh', cze: 'cs', gre: 'el', per: 'fa', rum: 'ro', slo: 'sk', alb: 'sq', arm: 'hy', baq: 'eu', bur: 'my', geo: 'ka', ice: 'is', mac: 'mk', mao: 'mi', may: 'ms', tib: 'bo', wel: 'cy' };
// The three-letter codes of the languages the panel has content in, for comparing a file's track with a version's language.
const THREE: Record<string, string> = { deu: 'de', eng: 'en', tur: 'tr', fra: 'fr', spa: 'es', ita: 'it', nld: 'nl', pol: 'pl', por: 'pt', ara: 'ar', rus: 'ru' };

/** A language as Intl names it: the code of a file's track ("ger", "en-US") without its region; "" = none. */
export function langCode(code: string | undefined): string {
  const c = (code ?? '').trim().toLowerCase().split(/[-_]/)[0];
  return c === 'und' ? '' : BIBLIO[c] ?? c;
}
/** Two letters where the language has them, so that "ger", "deu" and "de-DE" are one language. */
export function shortLang(code: string | undefined): string {
  const c = langCode(code);
  return THREE[c] ?? c;
}

export const versionId = (v: Version): number => v.stream_id ?? v.series_id ?? 0;

/** "4K", "1080p", "1080p HDR"; "" = not known. */
export function qualityName(q: Quality | undefined): string {
  if (!q?.resolution) return q?.hdr ? 'HDR' : '';
  return `${q.resolution >= 2160 ? '4K' : `${q.resolution}p`}${q.hdr ? ' HDR' : ''}`;
}

/**
 * What each version is called on the title's page: its languages ("Deutsch", "Deutsch + English"); with the
 * picture where two read the same ("English (4K)"); with the version's own title where that is the same too.
 */
export function versionLabels(versions: Version[], languageName: (code: string) => string): Map<number, string> {
  const base = versions.map((v) => v.languages.map(languageName).join(' + '));
  const twice = (list: string[], i: number) => list.some((x, j) => j !== i && x === list[i]);
  const withQuality = versions.map((v, i) => {
    const q = qualityName(v.quality);
    return !base[i] ? v.name : twice(base, i) && q ? `${base[i]} (${q})` : base[i];
  });
  return new Map(versions.map((v, i) => [versionId(v), twice(withQuality, i) && base[i] && v.name ? `${withQuality[i]} · ${v.name}` : withQuality[i]]));
}

/** The version the page starts with: the viewer's own choice for this title, else the panel's default, else the one opened. */
export function pickVersion(versions: Version[], chosen?: number): Version | undefined {
  return versions.find((v) => versionId(v) === chosen) ?? versions.find((v) => v.default) ?? versions.find((v) => v.current) ?? versions[0];
}

/** One row of the player's language list: a track of the file that plays, or another version of the title. */
export interface LangChoice {
  key: string;
  /** the languages the row stands for (several: a file the browser plays with its own track); none: see name */
  langs: string[];
  /** the picture, where it is another one than now */
  quality: string;
  name?: string;
  on: boolean;
  track?: number;
  version?: number;
}

/**
 * The languages to choose from while a title plays, in one list: the audio tracks of the file (tracks, as the
 * player reads them from its HLS; none when the browser plays the file itself), then the other versions, each
 * language once. A version with another picture says so, as switching to it changes the picture too.
 */
export function languageChoices(tracks: { index: number; lang: string; name?: string }[], active: number, versions: Version[]): LangChoice[] {
  const cur = versions.find((v) => v.current);
  // a file with one track is in the language of its version, whatever the track says of itself
  const one = tracks.length === 1 && !shortLang(tracks[0].lang) && cur ? cur.languages : null;
  const out: LangChoice[] = tracks.map((tr) => ({
    key: `t${tr.index}`, langs: one ?? (shortLang(tr.lang) ? [shortLang(tr.lang)] : []), quality: '', name: tr.name,
    on: tr.index === active || (active < 0 && tracks.length === 1), track: tr.index,
  }));
  if (!out.length && cur) out.push({ key: 'cur', langs: cur.languages, quality: '', name: cur.name, on: true });
  const seen = new Set(out.flatMap((c) => c.langs.map((l) => `${l}|`)));
  for (const v of versions) {
    if (v === cur) continue;
    const q = cur && qualityName(v.quality) === qualityName(cur.quality) ? '' : qualityName(v.quality);
    for (const l of v.languages.length ? v.languages : ['']) {
      if (seen.has(`${l}|${q}`)) continue;
      seen.add(`${l}|${q}`);
      out.push({ key: `v${versionId(v)}${l}`, langs: l ? [l] : [], quality: q, name: v.name, on: false, version: versionId(v) });
    }
  }
  return out;
}

/** The text of a row: "Deutsch", "English (4K)"; the track's or version's own name when its language is not known. */
export function choiceLabel(c: LangChoice, languageName: (code: string) => string, unknown: string): string {
  const name = c.langs.map(languageName).join(' + ') || c.name || unknown;
  return c.quality ? `${name} (${c.quality})` : name;
}

export interface EpisodePlay { version: Version; id: string; ext: string }

/** An episode (season, number) as a version holds it. */
export function episodeIn(v: Version, season: number | string, num: number): EpisodePlay | undefined {
  const e = v.episodes?.[String(season)]?.find((x) => x.episode_num === num);
  return e && { version: v, id: e.id, ext: e.container_extension };
}

/**
 * The version an episode plays in: the series' language (chosen) when it has the episode, else the first of
 * the others that has it, in the panel's order (its default first). undefined: no version names the episode.
 */
export function episodeVersion(versions: Version[], chosen: number, season: number | string, num: number): EpisodePlay | undefined {
  const own = versions.find((v) => versionId(v) === chosen);
  const hit = own && episodeIn(own, season, num);
  if (hit) return hit;
  for (const v of versions) {
    const e = episodeIn(v, season, num);
    if (e) return e;
  }
  return undefined;
}

/** The versions that hold an episode, each with current = the one that plays (id: the episode's in it). */
export function episodeVersions(versions: Version[], season: number | string, num: number, playing: string): Version[] {
  return versions.filter((v) => episodeIn(v, season, num)).map((v) => ({ ...v, current: episodeIn(v, season, num)!.id === playing }));
}

/** What is left before the end when a position is carried to a shorter version (more than what counts as watched to the end). */
export const END_MARGIN = 120;

/**
 * Where a position goes on in another version of the film: pos was kept in one that is from seconds long, the
 * one that starts is to seconds long (0 = not known, for either). Versions of the same length go on where they
 * were. Two that differ by about 4 % are the same film at another speed (25 against 24 pictures a second): the
 * position is scaled. In another cut it never lands in the last two minutes of a shorter one, which would end it.
 */
export function carryPosition(pos: number, from: number, to: number): number {
  if (!(pos > 0) || !(to > 0)) return pos > 0 ? pos : 0;
  const r = from > 0 ? to / from : 0;
  if (r > 0.99 && r < 1.01) return pos;
  if ((r > 0.95 && r < 0.97) || (r > 1.03 && r < 1.055)) return Math.min(pos * r, to - 1); // the same scene, also near the end
  return Math.max(0, Math.min(pos, to - END_MARGIN));
}

/** The newest of the positions kept under keys. */
export function newest<R extends { at: number }>(resume: Record<string, R>, keys: string[]): R | undefined {
  let best: R | undefined;
  for (const k of keys) if (resume[k] && (!best || resume[k].at > best.at)) best = resume[k];
  return best;
}

/** What the viewer chose for a title (work key → version id): the last 300 titles. */
export function rememberChoice(all: Record<string, number>, work: string, id: number): Record<string, number> {
  const rest = Object.entries(all).filter(([k]) => k !== work);
  return Object.fromEntries([...rest.slice(-299), [work, id]]);
}
