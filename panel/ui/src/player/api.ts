// Xtream Codes client for the web player. The player talks to the same
// player_api.php a native app uses; credentials stay in the browser.

import type { Version } from './versions';

export interface Account { server: string; username: string; password: string; label?: string; savedAt?: number }

export interface UserInfo {
  auth: number; status: string; exp_date: string | null; max_connections: string; active_cons: string | number; message?: string; is_trial?: string;
  adult_mode?: 'allow' | 'pin' | 'hide'; adult_pin_set?: boolean;
  /** The age lock: the PIN is asked before titles rated this age or above (0 = off); their entries carry age_lock "1". */
  age_pin?: number;
  broadcast?: string; expiry_warning?: boolean;
  /** false: the line may not be played in the web player (its output formats); absent on older panels. */
  web_player?: boolean;
  /** From server_info: the playlist link form of the panel (xui /playlist/… or legacy get.php). */
  playlist_url_style?: 'xui' | 'legacy';
  /** How the line's lists name a title that is there in several languages: once ("work") or every language ("each"). */
  vod_listing?: 'work' | 'each';
}
export interface Category { category_id: string; category_name: string }
export interface LiveStream { stream_id: number; num: number; name: string; stream_icon: string; /** 1: a radio station */ radio?: number; category_id: string; epg_channel_id: string | null; is_adult?: string; tv_archive?: number; tv_archive_duration?: number }
export interface VodStream {
  stream_id: number; name: string; title?: string; year?: string; stream_icon: string; category_id: string; category_ids?: number[]; container_extension: string; rating: string; added: string; is_adult?: string; age?: string; age_lock?: string;
  /** The versions of the film the list leaves out (a line that lists every title once), and what they are called where not as this one. */
  other_versions?: number[]; other_titles?: string[];
}
export interface Series { series_id: number; name: string; cover: string; plot: string; genre: string; rating: string; releaseDate?: string; category_id: string; category_ids?: number[]; backdrop_path?: string[]; last_modified?: string; is_adult?: string; age?: string; age_lock?: string; other_versions?: number[]; other_titles?: string[] }
export interface VodInfo {
  info: { name?: string; description?: string; plot?: string; genre?: string; releasedate?: string; duration?: string; rating?: string; cast?: string; director?: string; backdrop_path?: string[]; cover_big?: string; youtube_trailer?: string; age?: string };
  movie_data: { stream_id: number; name: string; container_extension: string };
  /** "" = the film is alone; else the key its versions share. */
  work_key?: string;
  versions?: Version[];
}
export interface Episode { id: string; episode_num: number; title: string; container_extension: string; season: number; /** filled in from this version: the one asked for lacks the episode */ version?: number; info?: { plot?: string; duration?: string; movie_image?: string; rating?: string } }
export interface SeriesInfo {
  info: { name: string; plot?: string; cover?: string; genre?: string; releaseDate?: string; rating?: string; cast?: string; backdrop_path?: string[]; youtube_trailer?: string; age?: string };
  seasons: { season_number: number; name: string; episode_count?: number }[];
  episodes: Record<string, Episode[]>;
  work_key?: string;
  versions?: Version[];
}
/** Audio / subtitle track of the file a library title plays (index = among its kind). */
export interface PlayTrack { index: number; lang: string; codec: string; channels?: number; default?: boolean; forced?: boolean; text?: boolean }
export interface PlayTracks { duration: number; audio: PlayTrack[]; subs: PlayTrack[]; container?: string; video?: string; /** its stream server has it as HLS too, with the subtitles */ hls?: boolean; /** subtitles added to the title, loaded beside a film that plays without that HLS */ ext?: ExtSub[] }
export interface ExtSub { id: number; lang: string; forced?: boolean; url?: string }
export interface GuideProg { start: number; stop: number; title: string; desc?: string; archive?: boolean }
export interface EPGEntry { title: string; description: string; start_timestamp: string; stop_timestamp: string; has_archive?: number }

const enc = encodeURIComponent;

/** An answer of the panel that is no success; text is its own words. */
export class PanelError extends Error {
  readonly status: number;
  readonly text: string;
  constructor(status: number, text = '') { super(`HTTP ${status}`); this.status = status; this.text = text; }
}

export class XC {
  readonly acc: Account;
  constructor(acc: Account) { this.acc = acc; }

  private q() {
    return `username=${enc(this.acc.username)}&password=${enc(this.acc.password)}`;
  }

  async call<T>(action = '', extra = ''): Promise<T> {
    // locks=1: this player asks for the PIN of the line's age lock itself, so it is given the locked titles
    const r = await fetch(`${this.acc.server}/player_api.php?${this.q()}&locks=1${action ? `&action=${action}` : ''}${extra}`);
    if (!r.ok) throw new PanelError(r.status, r.headers.get('Content-Type')?.startsWith('text/plain') ? (await r.text()).trim() : '');
    return r.json();
  }

  login = (lang = '') => this.call<{ user_info: UserInfo; server_info?: { playlist_url_style?: UserInfo['playlist_url_style'] } }>('', lang ? `&lang=${lang}` : '');
  liveCategories = () => this.call<Category[]>('get_live_categories');
  live = () => this.call<LiveStream[]>('get_live_streams');
  vodCategories = () => this.call<Category[]>('get_vod_categories');
  vod = () => this.call<VodStream[]>('get_vod_streams');
  /** language: the one the viewer chose last (two letters); without it the panel goes by the browser's. */
  vodInfo = (id: number, language = '') => this.call<VodInfo>('get_vod_info', `&vod_id=${id}${language ? `&vod_language=${enc(language)}` : ''}`);
  /** Languages of a library movie or episode (empty lists for channels and old VOD). */
  tracks = (id: number | string) => this.call<PlayTracks>('get_play_tracks', `&stream_id=${id}`);
  /** Where a subtitle added to the title is read from (tracks.ext). */
  subtitleURL = (id: number | string, sub: number) => `${this.acc.server}/player_api.php?${this.q()}&action=get_subtitle&stream_id=${id}&sub=${sub}`;
  seriesCategories = () => this.call<Category[]>('get_series_categories');
  series = () => this.call<Series[]>('get_series');
  seriesInfo = (id: number, language = '') => this.call<SeriesInfo>('get_series_info', `&series_id=${id}${language ? `&vod_language=${enc(language)}` : ''}`);
  /** Whole guide window of a channel (incl. past programmes with has_archive). */
  async fullEPG(id: number): Promise<EPGEntry[]> {
    const r = await this.call<{ epg_listings: EPGEntry[] }>('get_simple_data_table', `&stream_id=${id}`);
    return (r.epg_listings ?? []).map((e) => ({ ...e, title: b64(e.title), description: b64(e.description) }));
  }
  /** Catch-up of a past programme (start/stop in unix seconds) as HLS: browsers do not play MPEG-TS files. */
  timeshiftURL = (id: number, start: number, stop: number) =>
    `${this.acc.server}/timeshift/${enc(this.acc.username)}/${enc(this.acc.password)}/${Math.max(1, Math.ceil((stop - start) / 60))}/${start}/${id}.m3u8?player=web`;
  async shortEPG(id: number, limit = 4): Promise<EPGEntry[]> {
    const r = await this.call<{ epg_listings: EPGEntry[] }>('get_short_epg', `&stream_id=${id}&limit=${limit}`);
    return (r.epg_listings ?? []).map((e) => ({ ...e, title: b64(e.title), description: b64(e.description) }));
  }

  /** player=web: the panel knows the web player asks (a line's output formats allow it or not). */
  liveURL = (id: number) => `${this.acc.server}/live/${enc(this.acc.username)}/${enc(this.acc.password)}/${id}.m3u8?player=web`;
  movieURL = (id: number, ext: string) => `${this.acc.server}/movie/${enc(this.acc.username)}/${enc(this.acc.password)}/${id}.${ext || 'mp4'}`;
  episodeURL = (id: string | number, ext: string) => `${this.acc.server}/series/${enc(this.acc.username)}/${enc(this.acc.password)}/${id}.${ext || 'mp4'}`;
  m3uURL = (style?: 'xui' | 'legacy') => style === 'legacy'
    ? `${this.acc.server}/get.php?${this.q()}&type=m3u_plus&output=ts`
    : `${this.acc.server}/playlist/${enc(this.acc.username)}/${enc(this.acc.password)}/m3u_plus?output=ts`;

  // Line API: requests and problem reports.
  private async line<T>(method: string, path: string, body?: Record<string, string | number>): Promise<T> {
    const form = new URLSearchParams({ username: this.acc.username, password: this.acc.password });
    for (const [k, v] of Object.entries(body ?? {})) form.set(k, String(v));
    const url = method === 'GET' ? `${this.acc.server}/api/line/${path}${path.includes('?') ? '&' : '?'}${form}` : `${this.acc.server}/api/line/${path}`;
    const r = await fetch(url, { method, body: method === 'GET' ? undefined : form });
    const text = await r.text();
    const data = text ? JSON.parse(text) : null;
    if (!r.ok) throw new Error(data?.error?.message ?? `HTTP ${r.status}`);
    return data as T;
  }
  lookup = (q: string, kind: string, language: string) =>
    this.line<LookupHit[]>('GET', `lookup?q=${enc(q)}&kind=${kind}&language=${language}`);
  suggest = (kind: string, language: string, source: 'trending' | 'new' | 'new_shows' | 'new_seasons' | 'popular') =>
    this.line<(LookupHit & { rating?: number })[]>('GET', `suggest?kind=${kind}&language=${language}&source=${source}`);
  requestLanguages = (kind: string) => this.line<string[]>('GET', `requests/languages?kind=${kind}`);
  myRequests = () => this.line<LineRequest[]>('GET', 'requests');
  request = (kind: string, tmdb_id: number, language: string, note: string) => this.line('POST', 'requests', { kind, tmdb_id, language, note });
  guide = (ids: number[], from: number, to: number) =>
    this.line<Record<string, GuideProg[]>>('GET', `guide?ids=${ids.join(',')}&from=${Math.floor(from)}&to=${Math.floor(to)}`);
  progress = () => this.line<Record<string, { pos: number; dur: number; at: number }>>('GET', 'progress');
  saveProgress = (key: string, pos: number, dur: number) => this.line('POST', 'progress', { key, pos: Math.round(pos), dur: Math.round(dur) });
  report = (target: string, id: number, reason: string, message: string) => this.line('POST', 'reports', { target, id, reason, message });
  adultUnlock = (pin: string) => this.line<{ ok: boolean }>('POST', 'adult/unlock', { pin });
  adultSetPin = (new_pin: string, pin = '') => this.line<{ ok: boolean }>('POST', 'adult/pin', { pin, new_pin });
  /** The card to draw over the live channel now, if the panel has one for this line (it counts as seen). */
  cards = (channel: number) => this.line<{ card: PlayerCard | null }>('GET', `cards?channel=${channel}`);
}

/** A card over the picture: an announcement or the renewal reminder. */
export interface PlayerCard { id: number; text: string; address?: string; seconds: number; position: string }

export interface LookupHit { id: number; title: string; year: number; poster: string; overview: string; in_library: boolean; requested: boolean }
export interface LineRequest { id: number; title: string; year: number | null; poster: string; kind: string; status: string; reply: string; created_at: string }

function b64(s: string) {
  try { return new TextDecoder().decode(Uint8Array.from(atob(s), (c) => c.charCodeAt(0))); } catch { return s; }
}

// ---- storage ----------------------------------------------------------------------------

const ACCOUNTS = 'iptvos.player.accounts';
const SESSION = 'iptvos.player.session';

const read = <T,>(s: Storage, k: string, def: T): T => { try { const v = s.getItem(k); return v ? JSON.parse(v) : def; } catch { return def; } };
const write = (s: Storage, k: string, v: unknown) => { try { s.setItem(k, JSON.stringify(v)); } catch { /* storage unavailable */ } };

export const accountKey = (a: Account) => `${a.server}|${a.username}`;

/** Accounts saved with "stay signed in" (this device only). */
export const savedAccounts = (): Account[] => read<Account[]>(localStorage, ACCOUNTS, []);
export function saveAccount(a: Account) {
  const list = savedAccounts().filter((x) => accountKey(x) !== accountKey(a));
  write(localStorage, ACCOUNTS, [{ ...a, savedAt: Date.now() }, ...list].slice(0, 8));
}
export function forgetAccount(a: Account) {
  write(localStorage, ACCOUNTS, savedAccounts().filter((x) => accountKey(x) !== accountKey(a)));
}
/** The account of the current tab session (or the last remembered one). */
export const currentSession = (): Account | null => read<Account | null>(sessionStorage, SESSION, null) ?? read<Account | null>(localStorage, SESSION, null);
export function setSession(a: Account | null, remember: boolean) {
  try { sessionStorage.removeItem(SESSION); localStorage.removeItem(SESSION); } catch { /* ignore */ }
  if (!a) return;
  write(remember ? localStorage : sessionStorage, SESSION, a);
}

type ResumeEntry = { pos: number; dur: number; at: number };
const sentAt = new Map<string, number>();

/**
 * Watch progress follows the line across devices: positions are kept locally
 * and sent to the panel at most every 15 s per title (and when a title is
 * finished, so it leaves "continue watching" everywhere).
 */
export function syncResume(xc: XC, key: string, entry: ResumeEntry | null) {
  const now = Date.now();
  if (entry && now - (sentAt.get(key) ?? 0) < 15_000) return;
  sentAt.set(key, now);
  xc.saveProgress(key, entry ? entry.pos : -1, entry ? entry.dur : 0).then(() => {
    const store = prefs(xc.acc);
    const known = store.get<Record<string, number>>('resume.known', {});
    if (entry) known[key] = entry.at; else delete known[key];
    store.set('resume.known', known);
  }).catch(() => { /* offline: local copy stays */ });
}

/**
 * Merges the panel's progress into the local copy: the newer entry wins. What
 * the panel once had and has no longer was finished on another device and goes
 * here too, unless it was watched here since (positions are sent every 15 s at
 * most, so the last one of a sitting may be a little newer than what was sent).
 */
export async function pullResume(xc: XC) {
  const store = prefs(xc.acc);
  const remote = await xc.progress().catch(() => null);
  if (!remote) return;
  const local = store.get<Record<string, ResumeEntry>>('resume', {});
  const known = store.get<Record<string, number>>('resume.known', {});
  const merged = Object.fromEntries(Object.entries(local).filter(([k, e]) => remote[k] || !(k in known) || e.at - known[k] > 30_000));
  for (const [k, r] of Object.entries(remote)) if (!merged[k] || r.at > merged[k].at) merged[k] = r;
  const kept = Object.entries(merged).sort((a, b) => b[1].at - a[1].at).slice(0, 200);
  store.set('resume', Object.fromEntries(kept));
  store.set('resume.known', Object.fromEntries(kept.filter(([k]) => remote[k]).map(([k, e]) => [k, e.at])));
}

/** Each channel once: the panel lists a channel of several categories in each. */
export function oncePerChannel<T extends { stream_id: number }>(list: T[]): T[] {
  const seen = new Set<number>();
  return list.filter((s) => !seen.has(s.stream_id) && seen.add(s.stream_id));
}

/** Per-account preferences: favorites, recents, resume positions. */
export function prefs(acc: Account) {
  const key = (k: string) => `iptvos.player.${k}.${accountKey(acc)}`;
  return {
    get: <T,>(k: string, def: T) => read<T>(localStorage, key(k), def),
    set: (k: string, v: unknown) => write(localStorage, key(k), v),
  };
}
