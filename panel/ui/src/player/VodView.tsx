import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { fixed } from '../lib/format';
import { useQuery } from '@tanstack/react-query';
import { ArrowLeft, Check, Clapperboard, Flag, Heart, Lock, Play, RotateCcw, Star } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { Badge, Button, SearchInput, buttonClass, cn } from '../components/ui';
import { prefs, type Episode, type Series, type SeriesInfo, type VodInfo, type VodStream, type XC, syncResume } from './api';
import { IconToggle } from './LiveView';
import { Video, readPrefs, savePrefs, type Source, type VideoHandle } from './Video';
import { useShortcuts } from './shortcuts';
import { PinDialog, RelockButton } from './Dialogs';
import { adultCategories, behindPin, type AdultLock } from './adult';
import { LoadError } from './LoadError';
import { PlayerFooter } from './Footer';
import { NextCard } from './NextCard';
import { begunTitles, episodeAfter, similarTitles, titleKeys, trailerURL } from './titles';
import { episodeIn, episodeVersion, episodeVersions, newest, pickVersion, rememberChoice, shortLang, versionId, versionLabels, type Version } from './versions';

type Kind = 'movie' | 'series';
interface Card { id: number; /** the title's ids: its own and those of the versions the list leaves out */ ids: number[]; /** what its other versions are called */ alt?: string[]; title: string; year: string; poster: string; rating: number; categories: string[]; genres: string[]; added: number; is_adult?: string; age?: string; age_lock?: string }

/** Every category of a title: category_ids (library titles are in several), else its one category_id. */
const catsOf = (x: VodStream | Series) => (x.category_ids?.length ? x.category_ids.map(String) : [x.category_id]);
interface Resume { pos: number; dur: number; at: number }
export type ReportTarget = { kind: 'channel' | 'movie' | 'series' | 'episode'; id: number; name: string };

const PAGE = 60;

const toCard = (k: Kind, x: VodStream | Series): Card => k === 'movie'
  ? { id: (x as VodStream).stream_id, ids: [(x as VodStream).stream_id, ...(x.other_versions ?? [])], alt: x.other_titles, title: (x as VodStream).title || x.name.replace(/\s*\(\d{4}\)$/, ''), year: (x as VodStream).year || (x.name.match(/\((\d{4})\)$/)?.[1] ?? ''), poster: (x as VodStream).stream_icon, rating: Number(x.rating) || 0, categories: catsOf(x), genres: [], added: Number((x as VodStream).added) || 0, is_adult: x.is_adult, age: x.age, age_lock: x.age_lock }
  : { id: (x as Series).series_id, ids: [(x as Series).series_id, ...(x.other_versions ?? [])], alt: x.other_titles, title: x.name.replace(/\s*\(\d{4}\)$/, ''), year: x.name.match(/\((\d{4})\)$/)?.[1] ?? ((x as Series).releaseDate ?? '').slice(0, 4), poster: (x as Series).cover, rating: Number(x.rating) || 0, categories: catsOf(x), genres: ((x as Series).genre ?? '').split(/[,/]/).map((g) => g.trim()).filter(Boolean), added: Number((x as Series).last_modified) || 0, is_adult: x.is_adult, age: x.age, age_lock: x.age_lock };

/** A title in a grid or a row: poster with rating, favourite and how far it was watched. */
function TitleCard({ c, resume, fav, onOpen, className }: { c: Card; resume?: Resume; fav: boolean; onOpen: () => void; className?: string }) {
  return (
    <button type="button" onClick={onOpen} className={cn('group text-left', className)}>
      <div className="relative">
        <Poster src={c.poster} title={c.title} className="transition-transform group-hover:scale-[1.03] group-focus-visible:ring-2 group-focus-visible:ring-primary" />
        {c.rating > 0 && <span className="absolute top-1.5 left-1.5 flex items-center gap-0.5 rounded bg-black/70 px-1 py-0.5 text-[11px] font-semibold text-white"><Star className="size-3 fill-warning text-warning" />{fixed(c.rating, 1)}</span>}
        {fav && <Heart className="absolute top-1.5 right-1.5 size-4 fill-danger text-danger drop-shadow" />}
        {resume && resume.dur > 0 && <div className="absolute inset-x-1.5 bottom-1.5 h-1 overflow-hidden rounded-full bg-black/60"><div className="h-full bg-primary" style={{ width: `${(100 * resume.pos) / resume.dur}%` }} /></div>}
      </div>
      <div className="mt-1.5 truncate text-[13px] font-medium text-text">{c.title}</div>
      <div className="text-xs text-muted">{c.year}</div>
    </button>
  );
}

/** One line of titles that scrolls sideways. */
function TitleRow({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section>
      <h2 className="mb-2 text-sm font-semibold text-text">{title}</h2>
      <div className="-m-1 flex gap-3 overflow-x-auto p-1 pb-2 lg:gap-4">{children}</div>
    </section>
  );
}
const IN_ROW = 'w-32 shrink-0 lg:w-36';

function Poster({ src, title, className }: { src: string; title: string; className?: string }) {
  const [broken, setBroken] = useState(false);
  return (
    <div className={cn('relative aspect-[2/3] overflow-hidden rounded-lg bg-surface-3', className)}>
      {src && !broken
        ? <img src={src.replace('/w500/', '/w342/')} alt="" loading="lazy" onError={() => setBroken(true)} className="size-full object-cover" />
        : <div className="flex size-full items-center justify-center p-3 text-center text-xs font-medium text-muted">{title}</div>}
    </div>
  );
}

export function VodView({ xc, kind, perWork, adult, onReport, onRequest }: { xc: XC; kind: Kind; /** the line's lists name a title in several languages once */ perWork: boolean; adult: AdultLock; onReport: (t: ReportTarget) => void; onRequest: () => void }) {
  const { t } = useI18n();
  const store = useMemo(() => prefs(xc.acc), [xc]);
  const cats = useQuery({ queryKey: [kind, 'cats', xc.acc.username], queryFn: kind === 'movie' ? xc.vodCategories : xc.seriesCategories, staleTime: 300_000 });
  const items = useQuery({
    queryKey: [kind, 'items', xc.acc.username], staleTime: 300_000,
    queryFn: async () => (kind === 'movie' ? await xc.vod() : await xc.series()).map((x) => toCard(kind, x)),
  });
  // Behind the PIN (adult titles, those the age lock holds): in no list; a category with nothing else shows a
  // lock (as in the channel list). Titles of the age lock stand among others, so a button asks for the PIN too.
  const { locked, ageLocked } = adult;
  const shown = useMemo(() => items.data?.filter((c) => !behindPin({ locked, ageLocked }, c)) ?? [], [items.data, locked, ageLocked]);
  const lockedCats = useMemo(() => (locked || ageLocked ? adultCategories(items.data ?? [], (c) => c.categories, (c) => behindPin({ locked, ageLocked }, c)) : new Set<string>()), [items.data, locked, ageLocked]);
  const held = useMemo(() => (ageLocked ? (items.data ?? []).filter((c) => behindPin({ locked: false, ageLocked }, c)).length : 0), [items.data, ageLocked]);
  const [askPin, setAskPin] = useState<string | null>(null); // category to open after the PIN ('': stay in this one)
  const [cat, setCat] = useState('all');
  const pickCat = (id: string) => { if (lockedCats.has(id)) setAskPin(id); else setCat(id); };
  const [sort, setSort] = useState<'added' | 'title' | 'rating' | 'year'>('added');
  const [q, setQ] = useState('');
  const [limit, setLimit] = useState(PAGE);
  const [open, setOpen] = useState<Card[]>([]); // the title shown, the ones it was opened from below it
  const [favs, setFavs] = useState<number[]>(() => store.get(`fav.${kind}`, []));
  const resume = store.get<Record<string, Resume>>('resume', {});
  // A title listed once stands for its versions: a position or a favourite kept under one of them is the title's.
  const resumeOf = (c: Card) => newest(resume, titleKeys(kind, c));
  const isFav = (c: Card) => c.ids.some((id) => favs.includes(id));

  useEffect(() => { setLimit(PAGE); }, [cat, q, sort]);
  const list = useMemo(() => {
    let l = shown;
    if (cat === 'fav') l = l.filter(isFav);
    else if (cat === 'continue') l = l.filter(resumeOf);
    else if (cat !== 'all') l = l.filter((c) => c.categories.includes(cat));
    const needle = q.trim().toLowerCase();
    if (needle) l = l.filter((c) => c.title.toLowerCase().includes(needle) || c.alt?.some((a) => a.toLowerCase().includes(needle)));
    const cmp: Record<typeof sort, (a: Card, b: Card) => number> = {
      added: (a, b) => b.added - a.added, title: (a, b) => a.title.localeCompare(b.title), rating: (a, b) => b.rating - a.rating, year: (a, b) => Number(b.year) - Number(a.year),
    };
    return [...l].sort(cmp[sort]);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [shown, cat, q, sort, favs]);

  const sentinel = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const el = sentinel.current;
    if (!el) return;
    const io = new IntersectionObserver((e) => e[0].isIntersecting && setLimit((l) => l + PAGE), { rootMargin: '600px' });
    io.observe(el);
    return () => io.disconnect();
  }, [list.length]);

  const toggleFav = (c: Card) => {
    const f = isFav(c) ? favs.filter((x) => !c.ids.includes(x)) : [...favs, c.id];
    setFavs(f);
    store.set(`fav.${kind}`, f);
  };

  const begun = useMemo(() => (cat === 'all' && !q.trim() ? begunTitles(kind, shown, resume) : []), [cat, q, kind, shown, open]); // eslint-disable-line react-hooks/exhaustive-deps

  const title = open.at(-1);
  if (title) {
    return <Detail key={title.id} xc={xc} kind={kind} perWork={perWork} adult={adult} card={title} titles={shown} isFav={isFav} onOpen={(c) => setOpen((o) => [...o, c])} onBack={() => setOpen((o) => o.slice(0, -1))}
      onFav={() => toggleFav(title)} onReport={onReport} onRequest={onRequest} />;
  }

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="flex flex-wrap items-center gap-2 border-b border-border bg-surface px-3 py-2">
        <select value={cat} onChange={(e) => pickCat(e.target.value)} aria-label={t('ui.category')} className="h-9 max-w-64 rounded-md border border-border-strong bg-surface-2 px-2 text-sm text-text">
          <option value="all">{t('ui.all')} ({shown.length})</option>
          <option value="continue">{t('ui.continue_watching')}</option>
          <option value="fav">{t('ui.favorites')} ({shown.filter(isFav).length})</option>
          {(cats.data ?? []).map((c) => <option key={c.category_id} value={c.category_id}>{lockedCats.has(c.category_id) ? `🔒 ${c.category_name}` : c.category_name}</option>)}
        </select>
        <select value={sort} onChange={(e) => setSort(e.target.value as typeof sort)} aria-label={t('ui.sort')} className="h-9 rounded-md border border-border-strong bg-surface-2 px-2 text-sm text-text">
          <option value="added">{t('ui.sort_added')}</option><option value="title">{t('ui.sort_title')}</option>
          <option value="rating">{t('ui.sort_rating')}</option><option value="year">{t('ui.sort_year')}</option>
        </select>
        {held > 0 && <Button variant="ghost" icon={<Lock />} onClick={() => setAskPin('')}>{t('ui.age_unlock')} ({held})</Button>}
        <RelockButton adult={adult} titles onLock={() => { adult.relock(); setCat('all'); }} />
        <SearchInput value={q} onChange={setQ} placeholder={kind === 'movie' ? t('ui.search_movies') : t('ui.search_series')} className="w-full sm:ml-auto sm:w-64" />
      </div>
      <div className="flex min-h-0 flex-1 flex-col overflow-y-auto p-3 lg:p-4">
        {items.isLoading && <p className="text-sm text-muted">{t('ui.loading')}</p>}
        <LoadError list className="mb-3" queries={[items, cats]} />
        {items.data && list.length === 0 && (
          <div className="mx-auto max-w-sm py-12 text-center">
            <p className="text-sm text-muted">{q ? t('ui.nothing_found', { q }) : t('ui.no_streams')}</p>
            <Button className="mt-3" onClick={onRequest}>{t('ui.request_title')}</Button>
          </div>
        )}
        {begun.length > 0 && (
          <div className="mb-2">
            <TitleRow title={t('ui.continue_watching')}>
              {begun.map((c) => <TitleCard key={c.id} c={c} resume={resumeOf(c)} fav={isFav(c)} onOpen={() => setOpen([c])} className={IN_ROW} />)}
            </TitleRow>
            <h2 className="mt-4 text-sm font-semibold text-text">{t(kind === 'movie' ? 'ui.movies' : 'ui.series')}</h2>
          </div>
        )}
        <div className="grid grid-cols-[repeat(auto-fill,minmax(130px,1fr))] gap-3 lg:grid-cols-[repeat(auto-fill,minmax(150px,1fr))] lg:gap-4">
          {list.slice(0, limit).map((c) => <TitleCard key={c.id} c={c} resume={resumeOf(c)} fav={isFav(c)} onOpen={() => setOpen([c])} />)}
        </div>
        {limit < list.length && <div ref={sentinel} className="h-10" />}
        {!items.isLoading && limit >= list.length && <div className="-mx-3 -mb-3 mt-auto pt-8 lg:-mx-4 lg:-mb-4"><PlayerFooter onRequest={onRequest} /></div>}
      </div>
      {askPin !== null && <PinDialog xc={xc} pinSet={adult.pinSet} age={!locked} onClose={() => setAskPin(null)} onUnlock={() => { adult.unlock(); if (askPin) setCat(askPin); }} />}
    </div>
  );
}

/** What plays: key is where its position is kept, twins where the title's other versions keep theirs. */
type Playing = Source & { key: string; twins: string[]; /** the version that plays (a film's stream id, a series' id) */ version: number; ep?: Episode; /** the episode's id in that version */ epId?: string };

function Detail({ xc, kind, perWork, adult, card, titles, isFav, onOpen, onBack, onFav, onReport, onRequest }: { xc: XC; kind: Kind; perWork: boolean; adult: AdultLock; card: Card; /** the titles this viewer may see now */ titles: Card[]; isFav: (c: Card) => boolean; onOpen: (c: Card) => void; onBack: () => void; onFav: () => void; onReport: (t: ReportTarget) => void; onRequest: () => void }) {
  const { t, languageName } = useI18n();
  const store = useMemo(() => prefs(xc.acc), [xc]);
  // the language chosen last in this browser: the panel takes it where the line has none of its own
  const lastLang = useMemo(() => shortLang(readPrefs().audio), []);
  const movie = useQuery({ queryKey: ['vod-info', card.id, lastLang], queryFn: () => xc.vodInfo(card.id, lastLang), enabled: kind === 'movie' });
  const series = useQuery({ queryKey: ['series-info', card.id, lastLang], queryFn: () => xc.seriesInfo(card.id, lastLang), enabled: kind === 'series' });
  const [src, setSrc] = useState<Playing | null>(null);
  const [season, setSeason] = useState<string>('');
  const [resume, setResume] = useState<Record<string, Resume>>(() => store.get('resume', {}));
  const player = useRef<VideoHandle>(null);
  const [ended, setEnded] = useState(false); // an episode is over and another one follows
  useEffect(() => setEnded(false), [src]);
  const similar = useMemo(() => similarTitles(card, titles), [card, titles]);
  useShortcuts({
    f: () => player.current?.toggleFullscreen(), i: () => player.current?.toggleStats(), m: () => player.current?.toggleMute(),
    ...(src && ended && { n: () => playNext() }), // the card's buttons take Space and Enter themselves
    ...(src && !ended && {
      ' ': () => player.current?.togglePlay(), k: () => player.current?.togglePlay(), ArrowLeft: () => player.current?.seek(-10), ArrowRight: () => player.current?.seek(10),
      '<': () => player.current?.speed(-1), '>': () => player.current?.speed(1), n: () => playNext(),
    }),
    Escape: () => (ended ? setEnded(false) : src ? close() : onBack()),
  });

  const data = kind === 'movie' ? movie.data : series.data;

  // The title in its languages. A line that lists a title once starts with what the viewer chose for it here,
  // else with the panel's default (what was watched last, the line's language, the one chosen last or the
  // browser's); a line that lists every language starts with the entry that was opened.
  // A version behind the PIN is none to choose while the PIN is not given: no language on the page or in the
  // player, no episode for another version, no position to go on from.
  const { locked, ageLocked } = adult;
  const versions = useMemo<Version[]>(() => (data?.versions ?? []).filter((v) => !behindPin({ locked, ageLocked }, v)), [data, locked, ageLocked]);
  const several = versions.length > 1;
  const work = data?.work_key ?? '';
  const labels = useMemo(() => versionLabels(versions, languageName), [versions, languageName]);
  const [picked, setPicked] = useState<number | null>(null);
  const sel = versions.find((v) => versionId(v) === picked)
    ?? (perWork ? pickVersion(versions, work ? store.get<Record<string, number>>('versions', {})[work] : undefined) : versions.find((v) => v.current))
    ?? versions[0];
  const selId = sel ? versionId(sel) : card.id;
  // What the page says about the title: in the words of the chosen version, as soon as they are there.
  const told = useQuery({
    queryKey: [kind === 'movie' ? 'vod-info' : 'series-info', selId, lastLang], enabled: several && selId !== card.id, staleTime: 300_000,
    queryFn: (): Promise<VodInfo | SeriesInfo> => (kind === 'movie' ? xc.vodInfo(selId, lastLang) : xc.seriesInfo(selId, lastLang)),
  });
  const info = ((selId !== card.id && told.data?.info) || data?.info) as (Partial<VodInfo['info']> & Partial<SeriesInfo['info']>) | undefined;
  const heading = (several && info?.name?.replace(/\s*\(\d{4}\)$/, '')) || card.title;
  const trailer = trailerURL(info?.youtube_trailer);
  const backdrop = info?.backdrop_path?.[0];
  const plot = info?.plot || info?.description;
  // The episodes as the chosen version lists them (its titles, and what it has), until then as the series was opened.
  const listing = kind === 'series' ? ((selId !== card.id ? (told.data as SeriesInfo | undefined)?.episodes : undefined) ?? series.data?.episodes) : undefined;
  const seasons = Object.keys(listing ?? {}).sort((a, b) => Number(a) - Number(b));
  const curSeason = season && listing?.[season] ? season : seasons[0] || '';
  const episodes = listing?.[curSeason] ?? [];
  const sameEpisode = (a: Episode | undefined, b: Episode) => !!a && a.season === b.season && a.episode_num === b.episode_num;
  const choose = (id: number, lang = '') => {
    setPicked(id);
    if (work && perWork) store.set('versions', rememberChoice(store.get<Record<string, number>>('versions', {}), work, id));
    const l = lang || versions.find((v) => versionId(v) === id)?.languages[0];
    if (l) savePrefs({ audio: l });
  };
  // said over the picture: an episode that plays in another language, a language that did not play
  const [notice, setNotice] = useState('');
  useEffect(() => {
    if (!notice) return;
    const id = setTimeout(() => setNotice(''), 8000);
    return () => clearTimeout(id);
  }, [notice]);

  const saveResume = (key: string, pos: number, dur: number, twins: string[] = []) => {
    const all = store.get<Record<string, Resume>>('resume', {});
    if (dur > 0 && pos > dur - 90) { // watched to the end, in whichever version
      for (const k of [key, ...twins]) {
        if (all[k]) syncResume(xc, k, null);
        delete all[k];
      }
    } else if (pos > 30) {
      all[key] = { pos, dur, at: Date.now() };
      syncResume(xc, key, all[key]);
    }
    const trimmed = Object.fromEntries(Object.entries(all).sort((a, b) => b[1].at - a[1].at).slice(0, 200));
    store.set('resume', trimmed);
    setResume(trimmed);
  };

  // Where a film or an episode was left: on a line that lists a title once the position is the title's,
  // whichever version it was watched in; on the others every version has its own, as in their lists.
  const movieKeys = versions.length ? versions.map((v) => `movie:${versionId(v)}`) : [`movie:${card.id}`];
  const movieResume = perWork ? newest(resume, movieKeys) : resume[`movie:${selId}`];
  const episodeKeys = (ep: Episode) => versions.flatMap((v) => { const e = episodeIn(v, ep.season, ep.episode_num); return e ? [`episode:${e.id}`] : []; });
  /** The episode as it plays with the series in version (its language): there, else in the best other one. */
  const episodePlay = (ep: Episode, version = selId) => {
    const hit = several ? episodeVersion(versions, version, ep.season, ep.episode_num) : undefined;
    const id = hit?.id ?? ep.id;
    const key = `episode:${id}`;
    return { id, key, ext: hit?.ext ?? ep.container_extension, version: hit ? versionId(hit.version) : ep.version ?? card.id, keys: perWork && several ? episodeKeys(ep) : [key] };
  };
  const episodeResume = (ep: Episode) => newest(resume, episodePlay(ep).keys);

  const plays = useRef(0); // a title asked for again is another number (Video)
  // Another language while it plays waits here until it plays: back is the last version that really did.
  const swap = useRef<{ back: Playing; picked: number; pos: number; len: number; to: string; from: string } | null>(null);
  const close = () => { swap.current = null; setSrc(null); };
  /** at: go on at this position of a version that is of seconds long (another language while it plays). */
  const playMovie = (fromStart = false, v = sel, at?: { pos: number; of: number }) => {
    swap.current = null; // whatever starts now was asked for: nothing waits to be given back
    const id = v ? versionId(v) : card.id;
    const key = `movie:${id}`;
    const ext = v?.container_extension ?? movie.data?.movie_data?.container_extension ?? 'mkv';
    setSrc({ key, twins: perWork ? movieKeys.filter((k) => k !== key) : [], version: id, play: ++plays.current, url: xc.movieURL(id, ext), hls: xc.movieURL(id, 'm3u8'), live: false, title: heading, subtitle: card.year, image: card.poster, startAt: at?.pos ?? (fromStart ? 0 : movieResume?.pos), startOf: at?.of ?? (fromStart ? undefined : movieResume?.dur) });
  };
  const playEpisode = (ep: Episode, { fromStart = false, at, version = selId, mark = true }: { fromStart?: boolean; at?: { pos: number; of: number }; version?: number; mark?: boolean } = {}) => {
    swap.current = null;
    const p = episodePlay(ep, version);
    const left = fromStart || at ? undefined : newest(resume, p.keys);
    setSrc({ key: p.key, twins: p.keys.filter((k) => k !== p.key), ep, epId: p.id, version: p.version, play: ++plays.current, url: xc.episodeURL(p.id, p.ext), hls: xc.episodeURL(p.id, 'm3u8'), live: false, title: heading, subtitle: `S${String(ep.season).padStart(2, '0')}E${String(ep.episode_num).padStart(2, '0')} · ${ep.title}`, image: card.poster, startAt: at?.pos ?? (fromStart ? 0 : left?.pos), startOf: at?.of ?? left?.dur });
    // the series goes on in its language: an episode it lacks there plays in another one, and says so
    setNotice(several && p.version !== version ? t('ui.episode_other_language', { language: labels.get(version) ?? '', other: labels.get(p.version) ?? '' }) : '');
    // Mark the series as "continue watching", under the version whose language it is watched in.
    if (mark) saveResume(`series:${version}`, 31, 0);
  };
  // the episode that plays has another id in the list of another version: found by its season and number
  const listed = src?.ep && Object.values(listing ?? {}).flat().find((e) => sameEpisode(src.ep, e));
  const next = listed && episodeAfter(listing, listed.id);
  const playNext = () => { if (next) { setSeason(String(next.season)); playEpisode(next, { fromStart: true }); } };
  const onEnded = () => {
    if (next) setEnded(true);
    else if (src?.ep) { // the last episode: the series is no longer one to go on with
      const all = store.get<Record<string, Resume>>('resume', {});
      const keys = [...new Set([card.id, ...versions.map(versionId)])].map((id) => `series:${id}`).filter((k) => all[k]);
      if (!keys.length) return;
      for (const k of keys) { delete all[k]; syncResume(xc, k, null); }
      store.set('resume', all);
      setResume(all);
    }
  };

  // Another language while it plays: the same film or episode in that version, from where it is. One that
  // does not play gives the picture back to the version before it: the last one that really played, also
  // after several languages chosen one after the other, and at the position that one was left at.
  const switchTo = (id: number, lang = '') => {
    if (!src || id === src.version) { choose(id, lang); return; }
    if (src.ep && !episodeIn(versions.find((v) => versionId(v) === id) ?? { name: '', languages: [] }, src.ep.season, src.ep.episode_num)) { choose(id, lang); return; } // from the next episode on
    const way = swap.current ?? { back: src, picked: selId, pos: player.current?.position() ?? 0, len: player.current?.length() ?? 0, from: labels.get(src.version) ?? '' };
    const at = { pos: way.pos, of: way.len };
    choose(id, lang);
    if (src.ep) playEpisode(src.ep, { at, version: id, mark: false });
    else playMovie(false, versions.find((v) => versionId(v) === id), at);
    if (id !== way.back.version) swap.current = { ...way, to: labels.get(id) ?? '' }; // (back to the one that played: nothing to return to)
  };
  const onPlaying = () => {
    setEnded(false);
    if (swap.current && src?.ep) saveResume(`series:${selId}`, 31, 0);
    swap.current = null;
  };
  const onFailed = () => {
    const s = swap.current;
    if (!s) return;
    swap.current = null;
    choose(s.picked);
    setSrc({ ...s.back, play: ++plays.current, startAt: s.pos, startOf: undefined });
    setNotice(t('ui.version_failed', { language: s.to, other: s.from }));
  };
  // the languages the player's list offers for what plays
  const playing = useMemo(() => (!src || !several ? undefined : src.ep
    ? episodeVersions(versions, src.ep.season, src.ep.episode_num, src.epId ?? src.ep.id)
    : versions.map((v) => ({ ...v, current: versionId(v) === src.version }))), [src, several, versions]);
  // What the file has: the player takes its HLS when there is one.
  const trackId = src ? (src.ep ? src.epId ?? src.ep.id : src.version) : null;
  const tracks = useQuery({ queryKey: ['play-tracks', trackId], queryFn: () => xc.tracks(trackId!), enabled: trackId != null, staleTime: 300_000, retry: 1 });

  return (
    <div className="flex min-h-0 flex-1 flex-col overflow-y-auto">
      {src && (
        <div className="bg-black">
          <Video ref={player} src={src} tracks={tracks.isError ? null : tracks.data && { ...tracks.data, ext: tracks.data.ext?.map((x) => ({ ...x, url: xc.subtitleURL(trackId!, x.id) })) }} versions={playing} onVersion={switchTo} onFailed={onFailed}
            onTime={(p, d) => saveResume(src.key, p, d, src.twins)} onEnded={onEnded} onPlaying={onPlaying} onNext={next && playNext}
            overlay={<>
              {ended && next && <NextCard title={`${next.episode_num}. ${next.title}`} image={next.info?.movie_image} onPlay={playNext} onCancel={() => setEnded(false)} />}
              <div role="status" className="pointer-events-none absolute inset-x-0 bottom-16 z-10 flex justify-center px-4">
                {notice && <span className="max-w-md rounded-md bg-black/85 px-3 py-2 text-center text-sm text-white shadow-pop">{notice}</span>}
              </div>
            </>} className="mx-auto max-h-[78vh]" />
          <div className="mx-auto flex max-w-5xl flex-wrap items-center gap-2 px-3 py-2">
            <Button size="sm" variant="ghost" icon={<ArrowLeft />} onClick={close} className="text-white hover:bg-white/10">{t('ui.back')}</Button>
            {next && <Button size="sm" variant="ghost" onClick={playNext} className="text-white hover:bg-white/10">{t('ui.next_episode')} →</Button>}
            <span className="ml-auto" />
            <Button size="sm" variant="ghost" icon={<Flag />} className="text-white hover:bg-white/10"
              onClick={() => onReport(src.ep ? { kind: 'episode', id: Number(src.epId ?? src.ep.id), name: `${heading} ${src.subtitle}` } : { kind: 'movie', id: src.version, name: heading })}>{t('ui.report_problem')}</Button>
          </div>
        </div>
      )}
      <div className="relative">
          {backdrop && <div className="absolute inset-0 h-80 bg-cover bg-center opacity-25" style={{ backgroundImage: `url(${backdrop.replace('/w1280/', '/w780/')})`, maskImage: 'linear-gradient(to bottom, black, transparent)' }} />}
          <div className="relative mx-auto max-w-5xl p-4 lg:p-6">
            <Button size="sm" variant="ghost" icon={<ArrowLeft />} onClick={onBack}>{t('ui.back')}</Button>
            <div className="mt-3 flex flex-col gap-5 sm:flex-row">
              <Poster src={card.poster} title={heading} className="w-40 shrink-0 shadow-pop sm:w-52" />
              <div className="min-w-0 flex-1 space-y-3">
                <h1 className="text-2xl font-semibold text-text">{heading}</h1>
                <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[13px] text-muted">
                  {card.year && <span>{card.year}</span>}
                  {card.rating > 0 && <span className="flex items-center gap-1"><Star className="size-3.5 fill-warning text-warning" />{fixed(card.rating, 1)}</span>}
                  {(info?.age ?? card.age) && <span className="rounded border border-border-strong px-1 text-xs font-semibold" title={t('ui.age_rating')}>{info?.age ?? card.age}+</span>}
                  {info?.genre && <span>{info.genre}</span>}
                  {kind === 'movie' && info?.duration && <span>{info.duration}</span>}
                </div>
                <LoadError queries={[kind === 'movie' ? movie : series]} />
                {plot && <p className="max-w-2xl text-sm leading-relaxed text-text-2">{plot}</p>}
                {info?.cast && <p className="text-xs text-muted"><span className="font-medium text-text-2">{t('ui.cast')}:</span> {info.cast}</p>}
                {kind === 'movie' && info?.director && <p className="text-xs text-muted"><span className="font-medium text-text-2">{t('ui.director')}:</span> {info.director}</p>}
                {several && <VersionChips versions={versions} labels={labels} value={selId} onChange={(id) => switchTo(id)} />}
                <div className="flex flex-wrap gap-2 pt-1">
                  {kind === 'movie' && (movieResume
                    ? <><Button variant="primary" icon={<Play />} onClick={() => playMovie()}>{t('ui.resume_at', { time: fmtMin(movieResume.pos) })}</Button><Button icon={<RotateCcw />} onClick={() => playMovie(true)}>{t('ui.from_start')}</Button></>
                    : <Button variant="primary" icon={<Play />} loading={movie.isLoading} onClick={() => playMovie()}>{t('ui.play')}</Button>)}
                  {trailer && <a href={trailer} target="_blank" rel="noopener noreferrer" className={buttonClass()}><Clapperboard className="size-4" />{t('ui.trailer')}</a>}
                  <IconToggle on={isFav(card)} label={t('ui.favorite')} onClick={onFav}><Heart /></IconToggle>
                  <IconToggle label={t('ui.report_problem')} onClick={() => onReport({ kind: kind === 'movie' ? 'movie' : 'series', id: selId, name: heading })}><Flag /></IconToggle>
                </div>
              </div>
            </div>

            {kind === 'series' && (
              <div className="mt-6">
                <div className="flex gap-1 overflow-x-auto border-b border-border">
                  {seasons.map((s) => (
                    <button key={s} type="button" onClick={() => setSeason(s)}
                      className={cn('shrink-0 border-b-2 px-3 py-2 text-sm', s === curSeason ? 'border-primary font-medium text-primary' : 'border-transparent text-muted hover:text-text')}>{t('ui.season_n', { n: s })}</button>
                  ))}
                </div>
                {series.isLoading && <p className="py-4 text-sm text-muted">{t('ui.loading')}</p>}
                <ul className="divide-y divide-border">
                  {episodes.map((ep) => {
                    const r = episodeResume(ep);
                    const inVersion = episodePlay(ep).version;
                    return (
                      <li key={ep.id}>
                        <button type="button" onClick={() => playEpisode(ep)} aria-current={sameEpisode(src?.ep, ep) || undefined}
                          className={cn('flex w-full items-center gap-3 py-2.5 text-left hover:bg-surface-2', sameEpisode(src?.ep, ep) && 'bg-primary-soft')}>
                          <span className="relative flex aspect-video w-32 shrink-0 items-center justify-center overflow-hidden rounded-md bg-surface-3">
                            {ep.info?.movie_image ? <img src={ep.info.movie_image} alt="" loading="lazy" className="size-full object-cover" /> : <Play className="size-5 text-muted" />}
                            {r && r.dur > 0 && <span className="absolute inset-x-1 bottom-1 h-1 overflow-hidden rounded-full bg-black/60"><span className="block h-full bg-primary" style={{ width: `${(100 * r.pos) / r.dur}%` }} /></span>}
                          </span>
                          <span className="min-w-0 flex-1">
                            <span className={cn('block truncate text-sm font-medium', sameEpisode(src?.ep, ep) ? 'text-primary' : 'text-text')}>{ep.episode_num}. {ep.title}</span>
                            {ep.info?.plot && <span className="line-clamp-2 text-xs text-muted">{ep.info.plot}</span>}
                          </span>
                          {several && inVersion !== selId && <span className="shrink-0" title={t('ui.episode_only_in', { language: labels.get(inVersion) ?? '' })}><Badge>{labels.get(inVersion)}</Badge></span>}
                          {ep.info?.duration && <span className="shrink-0 text-xs text-muted">{ep.info.duration}</span>}
                          {r && r.dur === 0 && <Check className="size-4 text-success" />}
                        </button>
                      </li>
                    );
                  })}
                </ul>
              </div>
            )}
            {similar.length > 0 && (
              <div className="mt-6">
                <TitleRow title={t('ui.similar')}>
                  {similar.map((c) => <TitleCard key={c.id} c={c} resume={newest(resume, titleKeys(kind, c))} fav={isFav(c)} onOpen={() => onOpen(c)} className={IN_ROW} />)}
                </TitleRow>
              </div>
            )}
          </div>
        </div>
      <PlayerFooter onRequest={onRequest} />
    </div>
  );
}

/** The languages of a title, one chip each; the arrow keys go from one to the next. */
function VersionChips({ versions, labels, value, onChange }: { versions: Version[]; labels: Map<number, string>; value: number; onChange: (id: number) => void }) {
  const { t } = useI18n();
  const step = (e: React.KeyboardEvent<HTMLDivElement>) => {
    if (e.key !== 'ArrowLeft' && e.key !== 'ArrowRight') return;
    const chips = [...e.currentTarget.querySelectorAll<HTMLButtonElement>('button')];
    const i = chips.indexOf(document.activeElement as HTMLButtonElement);
    if (i < 0) return;
    e.preventDefault();
    e.stopPropagation(); // not the player's ten seconds back and forth
    chips[(i + (e.key === 'ArrowRight' ? 1 : chips.length - 1)) % chips.length].focus();
  };
  return (
    <div role="group" aria-label={t('ui.title_languages')} onKeyDown={step} className="flex flex-wrap gap-2">
      {versions.map((v) => {
        const id = versionId(v), on = id === value;
        return (
          <button key={id} type="button" aria-pressed={on} onClick={() => onChange(id)}
            className={cn('h-8 max-w-full truncate rounded-full border px-3 text-[13px]', on ? 'border-primary bg-primary-soft font-medium text-primary' : 'border-border-strong text-text-2 hover:bg-surface-2')}>{labels.get(id)}</button>
        );
      })}
    </div>
  );
}

const fmtMin = (s: number) => {
  const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60);
  return h ? `${h}:${String(m).padStart(2, '0')} h` : `${m} min`;
};
