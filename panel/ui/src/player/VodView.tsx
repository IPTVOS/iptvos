import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { fixed } from '../lib/format';
import { useQuery } from '@tanstack/react-query';
import { ArrowLeft, Check, Clapperboard, Flag, Heart, Lock, Play, RotateCcw, Star } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { Button, SearchInput, buttonClass, cn } from '../components/ui';
import { prefs, type Episode, type Series, type VodStream, type XC, syncResume } from './api';
import { IconToggle } from './LiveView';
import { Video, type Source, type VideoHandle } from './Video';
import { useShortcuts } from './shortcuts';
import { PinDialog, RelockButton } from './Dialogs';
import { adultCategories, isAdult, isAgeLocked, type AdultLock } from './adult';
import { LoadError } from './LoadError';
import { PlayerFooter } from './Footer';
import { NextCard } from './NextCard';
import { begunTitles, episodeAfter, similarTitles, trailerURL } from './titles';

type Kind = 'movie' | 'series';
interface Card { id: number; title: string; year: string; poster: string; rating: number; categories: string[]; genres: string[]; added: number; is_adult?: string; age?: string; age_lock?: string }

/** Every category of a title: category_ids (library titles are in several), else its one category_id. */
const catsOf = (x: VodStream | Series) => (x.category_ids?.length ? x.category_ids.map(String) : [x.category_id]);
interface Resume { pos: number; dur: number; at: number }
export type ReportTarget = { kind: 'channel' | 'movie' | 'series' | 'episode'; id: number; name: string };

const PAGE = 60;

const toCard = (k: Kind, x: VodStream | Series): Card => k === 'movie'
  ? { id: (x as VodStream).stream_id, title: (x as VodStream).title || x.name.replace(/\s*\(\d{4}\)$/, ''), year: (x as VodStream).year || (x.name.match(/\((\d{4})\)$/)?.[1] ?? ''), poster: (x as VodStream).stream_icon, rating: Number(x.rating) || 0, categories: catsOf(x), genres: [], added: Number((x as VodStream).added) || 0, is_adult: x.is_adult, age: x.age, age_lock: x.age_lock }
  : { id: (x as Series).series_id, title: x.name.replace(/\s*\(\d{4}\)$/, ''), year: x.name.match(/\((\d{4})\)$/)?.[1] ?? ((x as Series).releaseDate ?? '').slice(0, 4), poster: (x as Series).cover, rating: Number(x.rating) || 0, categories: catsOf(x), genres: ((x as Series).genre ?? '').split(/[,/]/).map((g) => g.trim()).filter(Boolean), added: Number((x as Series).last_modified) || 0, is_adult: x.is_adult, age: x.age, age_lock: x.age_lock };

/** A title in a grid or a row: poster with rating, favourite and how far it was watched. */
function TitleCard({ c, resume, fav, locked, onOpen, className }: { c: Card; resume?: Resume; fav: boolean; /** held by the age lock: opening it asks for the PIN */ locked?: boolean; onOpen: () => void; className?: string }) {
  return (
    <button type="button" onClick={onOpen} className={cn('group text-left', className)}>
      <div className="relative">
        <Poster src={c.poster} title={c.title} className="transition-transform group-hover:scale-[1.03] group-focus-visible:ring-2 group-focus-visible:ring-primary" />
        {c.rating > 0 && <span className="absolute top-1.5 left-1.5 flex items-center gap-0.5 rounded bg-black/70 px-1 py-0.5 text-[11px] font-semibold text-white"><Star className="size-3 fill-warning text-warning" />{fixed(c.rating, 1)}</span>}
        {fav && <Heart className="absolute top-1.5 right-1.5 size-4 fill-danger text-danger drop-shadow" />}
        {locked && <span className="absolute bottom-1.5 left-1.5 flex items-center gap-1 rounded bg-black/70 px-1 py-0.5 text-[11px] font-semibold text-white"><Lock className="size-3" />{c.age ? `${c.age}+` : ''}</span>}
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

export function VodView({ xc, kind, adult, onReport, onRequest }: { xc: XC; kind: Kind; adult: AdultLock; onReport: (t: ReportTarget) => void; onRequest: () => void }) {
  const { t } = useI18n();
  const store = useMemo(() => prefs(xc.acc), [xc]);
  const cats = useQuery({ queryKey: [kind, 'cats', xc.acc.username], queryFn: kind === 'movie' ? xc.vodCategories : xc.seriesCategories, staleTime: 300_000 });
  const items = useQuery({
    queryKey: [kind, 'items', xc.acc.username], staleTime: 300_000,
    queryFn: async () => (kind === 'movie' ? await xc.vod() : await xc.series()).map((x) => toCard(kind, x)),
  });
  // Locked: adult titles are in no list, their categories show a lock (as in the channel list).
  const { locked } = adult;
  const shown = useMemo(() => (locked ? items.data?.filter((c) => !isAdult(c)) : items.data) ?? [], [items.data, locked]);
  const lockedCats = useMemo(() => (locked ? adultCategories(items.data ?? [], (c) => c.categories) : new Set<string>()), [items.data, locked]);
  const [askPin, setAskPin] = useState<string | null>(null); // category to open after the PIN
  const [askTitle, setAskTitle] = useState<{ c: Card; from: Card[] } | null>(null); // title held by the age lock, to open after the PIN
  const held = (c: Card) => adult.ageLocked && isAgeLocked(c);
  const [cat, setCat] = useState('all');
  const pickCat = (id: string) => { if (lockedCats.has(id)) setAskPin(id); else setCat(id); };
  const [sort, setSort] = useState<'added' | 'title' | 'rating' | 'year'>('added');
  const [q, setQ] = useState('');
  const [limit, setLimit] = useState(PAGE);
  const [open, setOpen] = useState<Card[]>([]); // the title shown, the ones it was opened from below it
  /** Opens a title (from: the ones it was opened from); one the age lock holds asks for the PIN first. */
  const openTitle = (c: Card, from: Card[] = []) => { if (held(c)) setAskTitle({ c, from }); else setOpen([...from, c]); };
  const [favs, setFavs] = useState<number[]>(() => store.get(`fav.${kind}`, []));
  const resume = store.get<Record<string, Resume>>('resume', {});

  useEffect(() => { setLimit(PAGE); }, [cat, q, sort]);
  const list = useMemo(() => {
    let l = shown;
    if (cat === 'fav') l = l.filter((c) => favs.includes(c.id));
    else if (cat === 'continue') l = l.filter((c) => resume[`${kind}:${c.id}`]);
    else if (cat !== 'all') l = l.filter((c) => c.categories.includes(cat));
    const needle = q.trim().toLowerCase();
    if (needle) l = l.filter((c) => c.title.toLowerCase().includes(needle));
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

  const toggleFav = (id: number) => {
    const f = favs.includes(id) ? favs.filter((x) => x !== id) : [...favs, id];
    setFavs(f);
    store.set(`fav.${kind}`, f);
  };

  const begun = useMemo(() => (cat === 'all' && !q.trim() ? begunTitles(kind, shown, resume) : []), [cat, q, kind, shown, open]); // eslint-disable-line react-hooks/exhaustive-deps

  const title = open.at(-1);
  const pinForTitle = askTitle && <PinDialog xc={xc} pinSet title onClose={() => setAskTitle(null)} onUnlock={() => { adult.unlock(); setOpen([...askTitle.from, askTitle.c]); }} />;
  if (title) {
    return <>
      <Detail key={title.id} xc={xc} kind={kind} card={title} titles={shown} favs={favs} held={held} onOpen={(c) => openTitle(c, open)} onBack={() => setOpen((o) => o.slice(0, -1))}
        onFav={() => toggleFav(title.id)} onReport={onReport} onRequest={onRequest} />
      {pinForTitle}
    </>;
  }

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="flex flex-wrap items-center gap-2 border-b border-border bg-surface px-3 py-2">
        <select value={cat} onChange={(e) => pickCat(e.target.value)} aria-label={t('ui.category')} className="h-9 max-w-64 rounded-md border border-border-strong bg-surface-2 px-2 text-sm text-text">
          <option value="all">{t('ui.all')} ({shown.length})</option>
          <option value="continue">{t('ui.continue_watching')}</option>
          <option value="fav">{t('ui.favorites')} ({shown.filter((c) => favs.includes(c.id)).length})</option>
          {(cats.data ?? []).map((c) => <option key={c.category_id} value={c.category_id}>{lockedCats.has(c.category_id) ? `🔒 ${c.category_name}` : c.category_name}</option>)}
        </select>
        <select value={sort} onChange={(e) => setSort(e.target.value as typeof sort)} aria-label={t('ui.sort')} className="h-9 rounded-md border border-border-strong bg-surface-2 px-2 text-sm text-text">
          <option value="added">{t('ui.sort_added')}</option><option value="title">{t('ui.sort_title')}</option>
          <option value="rating">{t('ui.sort_rating')}</option><option value="year">{t('ui.sort_year')}</option>
        </select>
        <RelockButton adult={adult} onLock={() => { adult.relock(); setCat('all'); }} />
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
              {begun.map((c) => <TitleCard key={c.id} c={c} resume={resume[`${kind}:${c.id}`]} fav={favs.includes(c.id)} locked={held(c)} onOpen={() => openTitle(c)} className={IN_ROW} />)}
            </TitleRow>
            <h2 className="mt-4 text-sm font-semibold text-text">{t(kind === 'movie' ? 'ui.movies' : 'ui.series')}</h2>
          </div>
        )}
        <div className="grid grid-cols-[repeat(auto-fill,minmax(130px,1fr))] gap-3 lg:grid-cols-[repeat(auto-fill,minmax(150px,1fr))] lg:gap-4">
          {list.slice(0, limit).map((c) => <TitleCard key={c.id} c={c} resume={resume[`${kind}:${c.id}`]} fav={favs.includes(c.id)} locked={held(c)} onOpen={() => openTitle(c)} />)}
        </div>
        {limit < list.length && <div ref={sentinel} className="h-10" />}
        {!items.isLoading && limit >= list.length && <div className="-mx-3 -mb-3 mt-auto pt-8 lg:-mx-4 lg:-mb-4"><PlayerFooter onRequest={onRequest} /></div>}
      </div>
      {pinForTitle}
      {askPin !== null && <PinDialog xc={xc} pinSet={adult.pinSet} onClose={() => setAskPin(null)} onUnlock={() => { adult.unlock(); setCat(askPin); }} />}
    </div>
  );
}

function Detail({ xc, kind, card, titles, favs, held, onOpen, onBack, onFav, onReport, onRequest }: { xc: XC; kind: Kind; card: Card; /** the titles this viewer may see now */ titles: Card[]; favs: number[]; /** the age lock holds the title */ held: (c: Card) => boolean; onOpen: (c: Card) => void; onBack: () => void; onFav: () => void; onReport: (t: ReportTarget) => void; onRequest: () => void }) {
  const { t } = useI18n();
  const store = useMemo(() => prefs(xc.acc), [xc]);
  const movie = useQuery({ queryKey: ['vod-info', card.id], queryFn: () => xc.vodInfo(card.id), enabled: kind === 'movie' });
  const series = useQuery({ queryKey: ['series-info', card.id], queryFn: () => xc.seriesInfo(card.id), enabled: kind === 'series' });
  const [src, setSrc] = useState<(Source & { key: string; ep?: Episode }) | null>(null);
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
    Escape: () => (ended ? setEnded(false) : src ? setSrc(null) : onBack()),
  });

  const info = kind === 'movie' ? movie.data?.info : series.data?.info;
  const trailer = trailerURL(info?.youtube_trailer);
  const backdrop = info?.backdrop_path?.[0];
  const seasons = Object.keys(series.data?.episodes ?? {}).sort((a, b) => Number(a) - Number(b));
  const curSeason = season || seasons[0] || '';
  const episodes = series.data?.episodes?.[curSeason] ?? [];
  const plot = kind === 'movie' ? (movie.data?.info.plot || movie.data?.info.description) : series.data?.info.plot;

  const saveResume = (key: string, pos: number, dur: number) => {
    const all = store.get<Record<string, Resume>>('resume', {});
    if (dur > 0 && pos > dur - 90) { // watched to the end
      if (all[key]) syncResume(xc, key, null);
      delete all[key];
    } else if (pos > 30) {
      all[key] = { pos, dur, at: Date.now() };
      syncResume(xc, key, all[key]);
    }
    const trimmed = Object.fromEntries(Object.entries(all).sort((a, b) => b[1].at - a[1].at).slice(0, 200));
    store.set('resume', trimmed);
    setResume(trimmed);
  };

  const plays = useRef(0); // a title asked for again is another number (Video)
  const playMovie = (fromStart = false) => {
    const md = movie.data?.movie_data;
    const key = `movie:${card.id}`;
    setSrc({ key, play: ++plays.current, url: xc.movieURL(card.id, md?.container_extension ?? 'mkv'), hls: xc.movieURL(card.id, 'm3u8'), live: false, title: card.title, subtitle: card.year, image: card.poster, startAt: fromStart ? 0 : resume[key]?.pos });
  };
  const playEpisode = (ep: Episode, fromStart = false) => {
    const key = `episode:${ep.id}`;
    setSrc({ key, ep, play: ++plays.current, url: xc.episodeURL(ep.id, ep.container_extension), hls: xc.episodeURL(ep.id, 'm3u8'), live: false, title: card.title, subtitle: `S${String(ep.season).padStart(2, '0')}E${String(ep.episode_num).padStart(2, '0')} · ${ep.title}`, image: card.poster, startAt: fromStart ? 0 : resume[key]?.pos });
    // Mark the series as "continue watching".
    saveResume(`series:${card.id}`, 31, 0);
  };
  const next = src?.ep && episodeAfter(series.data?.episodes, src.ep.id);
  const playNext = () => { if (next) { setSeason(String(next.season)); playEpisode(next, true); } };
  const onEnded = () => {
    if (next) setEnded(true);
    else if (src?.ep) { // the last episode: the series is no longer one to go on with
      const all = store.get<Record<string, Resume>>('resume', {});
      const key = `series:${card.id}`;
      if (!all[key]) return;
      delete all[key];
      store.set('resume', all);
      setResume(all);
      syncResume(xc, key, null);
    }
  };
  const movieResume = resume[`movie:${card.id}`];
  // What the file has: the player takes its HLS when there is one.
  const trackId = src ? (src.ep ? src.ep.id : card.id) : null;
  const tracks = useQuery({ queryKey: ['play-tracks', trackId], queryFn: () => xc.tracks(trackId!), enabled: trackId != null, staleTime: 300_000, retry: 1 });

  return (
    <div className="flex min-h-0 flex-1 flex-col overflow-y-auto">
      {src && (
        <div className="bg-black">
          <Video ref={player} src={src} tracks={tracks.isError ? null : tracks.data && { ...tracks.data, ext: tracks.data.ext?.map((x) => ({ ...x, url: xc.subtitleURL(trackId!, x.id) })) }} onTime={(p, d) => saveResume(src.key, p, d)} onEnded={onEnded} onPlaying={() => setEnded(false)} onNext={next && playNext}
            overlay={ended && next && <NextCard title={`${next.episode_num}. ${next.title}`} image={next.info?.movie_image} onPlay={playNext} onCancel={() => setEnded(false)} />} className="mx-auto max-h-[78vh]" />
          <div className="mx-auto flex max-w-5xl flex-wrap items-center gap-2 px-3 py-2">
            <Button size="sm" variant="ghost" icon={<ArrowLeft />} onClick={() => setSrc(null)} className="text-white hover:bg-white/10">{t('ui.back')}</Button>
            {next && <Button size="sm" variant="ghost" onClick={playNext} className="text-white hover:bg-white/10">{t('ui.next_episode')} →</Button>}
            <span className="ml-auto" />
            <Button size="sm" variant="ghost" icon={<Flag />} className="text-white hover:bg-white/10"
              onClick={() => onReport(src.ep ? { kind: 'episode', id: Number(src.ep.id), name: `${card.title} ${src.subtitle}` } : { kind: 'movie', id: card.id, name: card.title })}>{t('ui.report_problem')}</Button>
          </div>
        </div>
      )}
      <div className="relative">
          {backdrop && <div className="absolute inset-0 h-80 bg-cover bg-center opacity-25" style={{ backgroundImage: `url(${backdrop.replace('/w1280/', '/w780/')})`, maskImage: 'linear-gradient(to bottom, black, transparent)' }} />}
          <div className="relative mx-auto max-w-5xl p-4 lg:p-6">
            <Button size="sm" variant="ghost" icon={<ArrowLeft />} onClick={onBack}>{t('ui.back')}</Button>
            <div className="mt-3 flex flex-col gap-5 sm:flex-row">
              <Poster src={card.poster} title={card.title} className="w-40 shrink-0 shadow-pop sm:w-52" />
              <div className="min-w-0 flex-1 space-y-3">
                <h1 className="text-2xl font-semibold text-text">{card.title}</h1>
                <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[13px] text-muted">
                  {card.year && <span>{card.year}</span>}
                  {card.rating > 0 && <span className="flex items-center gap-1"><Star className="size-3.5 fill-warning text-warning" />{fixed(card.rating, 1)}</span>}
                  {(info?.age ?? card.age) && <span className="rounded border border-border-strong px-1 text-xs font-semibold" title={t('ui.age_rating')}>{info?.age ?? card.age}+</span>}
                  {info?.genre && <span>{info.genre}</span>}
                  {kind === 'movie' && movie.data?.info.duration && <span>{movie.data.info.duration}</span>}
                </div>
                <LoadError queries={[kind === 'movie' ? movie : series]} />
                {plot && <p className="max-w-2xl text-sm leading-relaxed text-text-2">{plot}</p>}
                {info?.cast && <p className="text-xs text-muted"><span className="font-medium text-text-2">{t('ui.cast')}:</span> {info.cast}</p>}
                {kind === 'movie' && movie.data?.info.director && <p className="text-xs text-muted"><span className="font-medium text-text-2">{t('ui.director')}:</span> {movie.data.info.director}</p>}
                <div className="flex flex-wrap gap-2 pt-1">
                  {kind === 'movie' && (movieResume
                    ? <><Button variant="primary" icon={<Play />} onClick={() => playMovie()}>{t('ui.resume_at', { time: fmtMin(movieResume.pos) })}</Button><Button icon={<RotateCcw />} onClick={() => playMovie(true)}>{t('ui.from_start')}</Button></>
                    : <Button variant="primary" icon={<Play />} loading={movie.isLoading} onClick={() => playMovie()}>{t('ui.play')}</Button>)}
                  {trailer && <a href={trailer} target="_blank" rel="noopener noreferrer" className={buttonClass()}><Clapperboard className="size-4" />{t('ui.trailer')}</a>}
                  <IconToggle on={favs.includes(card.id)} label={t('ui.favorite')} onClick={onFav}><Heart /></IconToggle>
                  <IconToggle label={t('ui.report_problem')} onClick={() => onReport({ kind: kind === 'movie' ? 'movie' : 'series', id: card.id, name: card.title })}><Flag /></IconToggle>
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
                    const r = resume[`episode:${ep.id}`];
                    return (
                      <li key={ep.id}>
                        <button type="button" onClick={() => playEpisode(ep)} aria-current={src?.ep?.id === ep.id || undefined}
                          className={cn('flex w-full items-center gap-3 py-2.5 text-left hover:bg-surface-2', src?.ep?.id === ep.id && 'bg-primary-soft')}>
                          <span className="relative flex aspect-video w-32 shrink-0 items-center justify-center overflow-hidden rounded-md bg-surface-3">
                            {ep.info?.movie_image ? <img src={ep.info.movie_image} alt="" loading="lazy" className="size-full object-cover" /> : <Play className="size-5 text-muted" />}
                            {r && r.dur > 0 && <span className="absolute inset-x-1 bottom-1 h-1 overflow-hidden rounded-full bg-black/60"><span className="block h-full bg-primary" style={{ width: `${(100 * r.pos) / r.dur}%` }} /></span>}
                          </span>
                          <span className="min-w-0 flex-1">
                            <span className={cn('block truncate text-sm font-medium', src?.ep?.id === ep.id ? 'text-primary' : 'text-text')}>{ep.episode_num}. {ep.title}</span>
                            {ep.info?.plot && <span className="line-clamp-2 text-xs text-muted">{ep.info.plot}</span>}
                          </span>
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
                  {similar.map((c) => <TitleCard key={c.id} c={c} resume={resume[`${kind}:${c.id}`]} fav={favs.includes(c.id)} locked={held(c)} onOpen={() => onOpen(c)} className={IN_ROW} />)}
                </TitleRow>
              </div>
            )}
          </div>
        </div>
      <PlayerFooter onRequest={onRequest} />
    </div>
  );
}

const fmtMin = (s: number) => {
  const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60);
  return h ? `${h}:${String(m).padStart(2, '0')} h` : `${m} min`;
};
