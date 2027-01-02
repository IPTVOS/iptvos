import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Clock, Flag, Heart, History, LayoutList, Lock, LockOpen, Play, Radio, RotateCcw, Star } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { Button, SearchInput, cn } from '../components/ui';
import { oncePerChannel, prefs, type EPGEntry, type LiveStream, type XC } from './api';
import { Video, type Source, type VideoHandle } from './Video';
import { nowAndNext } from './epg';
import { useShortcuts } from './shortcuts';
import { PinDialog, RelockButton } from './Dialogs';
import { adultCategories, isAdult, type AdultLock } from './adult';
import type { GuideIntent } from './GuideView';
import { LoadError } from './LoadError';
import { CardOverlay, useCard } from './CardOverlay';
import { channelByNumber, keepPlaces, lastChannel } from './titles';

const ROW = 52;

/** Renders only the visible rows of a long list (thousands of channels). */
export function VirtualList<T>({ items, row, active, keyOf }: { items: T[]; row: (it: T, i: number) => ReactNode; active?: number; keyOf: (it: T) => string | number }) {
  const box = useRef<HTMLDivElement>(null);
  const [top, setTop] = useState(0);
  const [h, setH] = useState(600);
  useEffect(() => {
    const el = box.current;
    if (!el) return;
    const ro = new ResizeObserver(() => setH(el.clientHeight));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  // Keep the active row in view while zapping.
  useEffect(() => {
    const el = box.current;
    if (!el || active == null || active < 0) return;
    const y = active * ROW;
    if (y < el.scrollTop) el.scrollTop = y;
    else if (y + ROW > el.scrollTop + el.clientHeight) el.scrollTop = y + ROW - el.clientHeight;
  }, [active]);
  const first = Math.max(0, Math.floor(top / ROW) - 8);
  const last = Math.min(items.length, Math.ceil((top + h) / ROW) + 8);
  return (
    <div ref={box} className="min-h-0 flex-1 overflow-y-auto" onScroll={(e) => setTop(e.currentTarget.scrollTop)}>
      <div style={{ height: items.length * ROW, position: 'relative' }}>
        {items.slice(first, last).map((it, i) => (
          <div key={keyOf(it)} style={{ position: 'absolute', top: (first + i) * ROW, height: ROW, left: 0, right: 0 }}>{row(it, first + i)}</div>
        ))}
      </div>
    </div>
  );
}

export function ChannelLogo({ url, name, className }: { url: string; name: string; className?: string }) {
  const [broken, setBroken] = useState(false);
  return (
    <span className={cn('flex shrink-0 items-center justify-center overflow-hidden rounded-md bg-surface-3 text-[10px] font-semibold text-muted', className)}>
      {url && !broken ? <img src={url} alt="" loading="lazy" onError={() => setBroken(true)} className="size-full object-contain p-0.5" /> : name.replace(/^[A-Z]{2}[:|]\s*/, '').slice(0, 3).toUpperCase()}
    </span>
  );
}

const clean = (name: string) => name.replace(/^[A-Z]{2,3}\s*[:|]\s*/, '');

/** Past programmes of an archived channel, newest first, playable. */
function ArchiveList({ xc, stream, playing, onPlay }: { xc: XC; stream: LiveStream; playing: string | null; onPlay: (e: EPGEntry) => void }) {
  const { t, lang } = useI18n();
  const q = useQuery({ queryKey: ['epg-full', stream.stream_id], queryFn: () => xc.fullEPG(stream.stream_id), staleTime: 120_000 });
  const now = Date.now() / 1000;
  const [shown, setShown] = useState(30);
  useEffect(() => setShown(30), [stream.stream_id]);
  const all = (q.data ?? []).filter((e) => e.has_archive === 1 && Number(e.start_timestamp) < now).reverse();
  const past = all.slice(0, shown);
  if (!past.length) return null;
  const when = (s: string) => new Date(Number(s) * 1000).toLocaleString(lang, { weekday: 'short', hour: '2-digit', minute: '2-digit' });
  return (
    <div className="mt-4 border-t border-border pt-3">
      <h4 className="mb-2 flex items-center gap-1.5 text-xs font-semibold tracking-wide text-muted uppercase"><History className="size-3.5" />{t('ui.catchup_title')}</h4>
      <ul className="max-h-72 space-y-0.5 overflow-y-auto">
        {past.map((e) => (
          <li key={e.start_timestamp}>
            <button type="button" onClick={() => onPlay(e)}
              className={cn('flex w-full items-center gap-3 rounded-md px-2 py-1.5 text-left text-[13px] hover:bg-surface-2', playing === e.start_timestamp && 'bg-primary-soft text-primary')}>
              <Play className="size-3.5 shrink-0 text-muted" />
              <span className="w-24 shrink-0 text-muted tabular">{when(e.start_timestamp)}</span>
              <span className="min-w-0 flex-1 truncate">{e.title}</span>
            </button>
          </li>
        ))}
        {all.length > past.length && (
          <li><button type="button" onClick={() => setShown((n) => n + 50)} className="w-full rounded-md px-2 py-1.5 text-left text-[13px] font-medium text-primary hover:bg-surface-2">{t('ui.show_more')}</button></li>
        )}
      </ul>
    </div>
  );
}

function EPGPanel({ xc, stream, playing, onPlay }: { xc: XC; stream: LiveStream; playing: string | null; onPlay: (e: EPGEntry) => void }) {
  const { t, lang } = useI18n();
  const epg = useQuery({ queryKey: ['epg', stream.stream_id], queryFn: () => xc.shortEPG(stream.stream_id, 5), staleTime: 60_000, refetchInterval: 60_000 });
  const [now, setNow] = useState(() => Date.now() / 1000);
  useEffect(() => { const id = setInterval(() => setNow(Date.now() / 1000), 15_000); return () => clearInterval(id); }, []);
  const { cur, next } = nowAndNext(epg.data ?? [], now);
  const time = (s: string) => new Date(Number(s) * 1000).toLocaleTimeString(lang, { hour: '2-digit', minute: '2-digit' });
  if (!cur && !next.length) return <p className="text-[13px] text-muted">{epg.isLoading ? t('ui.loading') : t('ui.no_epg')}</p>;
  const p = cur && Math.min(100, Math.max(0, ((now - Number(cur.start_timestamp)) / (Number(cur.stop_timestamp) - Number(cur.start_timestamp))) * 100));
  return (
    <div className="space-y-3">
      <div>
        <div className="flex items-baseline gap-2"><span className="text-xs font-semibold text-primary uppercase">{t('ui.now')}</span>{cur && <span className="text-xs text-muted tabular">{time(cur.start_timestamp)} – {time(cur.stop_timestamp)}</span>}</div>
        {cur ? <>
          <div className="font-semibold text-text">{cur.title}</div>
          <div className="mt-1.5 h-1 overflow-hidden rounded-full bg-surface-3"><div className="h-full bg-primary" style={{ width: `${p}%` }} /></div>
          {cur.has_archive === 1 && playing !== cur.start_timestamp && <Button size="sm" className="mt-3" icon={<RotateCcw />} onClick={() => onPlay(cur)}>{t('ui.from_start')}</Button>}
          {cur.description && <p className="mt-2 line-clamp-3 text-[13px] text-text-2">{cur.description}</p>}
        </> : <p className="text-[13px] text-muted">{t('ui.no_epg')}</p>}
      </div>
      {next.length > 0 && (
        <ul className="space-y-1 border-t border-border pt-2">
          {next.map((e) => (
            <li key={e.start_timestamp} className="flex gap-3 text-[13px]"><span className="w-16 shrink-0 text-muted tabular">{time(e.start_timestamp)}</span><span className="truncate text-text-2">{e.title}</span></li>
          ))}
        </ul>
      )}
    </div>
  );
}

type Special = 'all' | 'fav' | 'recent';

export function LiveView({ xc, onReport, adult, intent, onIntent }: { xc: XC; onReport: (target: { kind: 'channel'; id: number; name: string }) => void; adult: AdultLock; /** the guide's choice to play, once: onIntent takes it back */ intent: GuideIntent | null; onIntent: () => void }) {
  const { t } = useI18n();
  const store = useMemo(() => prefs(xc.acc), [xc]);
  const cats = useQuery({ queryKey: ['live-cats', xc.acc.username], queryFn: xc.liveCategories, staleTime: 300_000 });
  const all = useQuery({ queryKey: ['live', xc.acc.username], queryFn: xc.live, staleTime: 300_000 });
  const [askPin, setAskPin] = useState<string | null>(null); // category to open after the PIN
  const { locked } = adult;
  // Locked: adult channels disappear from every list; their categories show a lock.
  const lockedCats = useMemo(() => (adult.on ? adultCategories(all.data ?? [], (x) => [x.category_id]) : new Set<string>()), [all.data, adult.on]);
  const streams = useMemo(() => ({ isLoading: all.isLoading, data: locked ? all.data?.filter((s) => !isAdult(s)) : all.data }), [all.isLoading, all.data, locked]);
  const [cat, setCat] = useState<string>(() => store.get('live.cat', 'all'));
  const [q, setQ] = useState('');
  const [favs, setFavs] = useState<number[]>(() => store.get('fav.live', []));
  const [recent, setRecent] = useState<number[]>(() => store.get('recent.live', []));
  const [current, setCurrent] = useState<LiveStream | null>(null);
  const [catchup, setCatchup] = useState<(Source & { key: string; /** it was still on air when it was opened */ onAir: boolean }) | null>(null);
  const player = useRef<VideoHandle>(null);
  const searchRef = useRef<HTMLInputElement>(null);
  const card = useCard(xc, current && !catchup ? current.stream_id : null); // an announcement or the renewal reminder

  useEffect(() => store.set('live.cat', cat), [cat, store]);
  // A remembered adult category stays closed until the PIN is entered.
  useEffect(() => { if (locked && lockedCats.has(cat)) setCat('all'); }, [locked, lockedCats, cat]);
  const pickCat = (id: string) => { if (locked && lockedCats.has(id)) setAskPin(id); else setCat(id); };
  const relock = () => { adult.relock(); if (current && isAdult(current)) { setCurrent(null); setCatchup(null); } };
  const byId = useMemo(() => new Map((streams.data ?? []).map((s) => [s.stream_id, s])), [streams.data]);
  const every = useMemo(() => oncePerChannel(streams.data ?? []), [streams.data]);
  const counts = useMemo(() => {
    const m = new Map<string, number>();
    for (const s of streams.data ?? []) m.set(s.category_id, (m.get(s.category_id) ?? 0) + 1);
    return m;
  }, [streams.data]);

  // Zapping through the recently watched: the list keeps its order while it is open.
  const opened = useMemo(() => recent, [cat]); // eslint-disable-line react-hooks/exhaustive-deps
  const list = useMemo(() => {
    let l: LiveStream[];
    if (cat === 'fav') l = favs.map((id) => byId.get(id)).filter(Boolean) as LiveStream[];
    else if (cat === 'recent') l = keepPlaces(opened, recent).map((id) => byId.get(id)).filter(Boolean) as LiveStream[];
    else if (cat === 'all') l = every;
    else l = (streams.data ?? []).filter((s) => s.category_id === cat);
    const needle = q.trim().toLowerCase();
    return needle ? l.filter((s) => s.name.toLowerCase().includes(needle)) : l;
  }, [cat, favs, recent, opened, byId, every, streams.data, q]);

  const play = (s: LiveStream) => {
    setCatchup(null);
    setCurrent(s);
    const r = [s.stream_id, ...recent.filter((id) => id !== s.stream_id)].slice(0, 20);
    setRecent(r);
    store.set('recent.live', r);
    store.set('live.last', s.stream_id);
  };
  /** Plays a programme of the catch-up. One still on air goes on to its end: the recording grows while it is watched. */
  const playPast = (s: LiveStream, e: Pick<EPGEntry, 'title' | 'start_timestamp' | 'stop_timestamp'>) => setCatchup({
    key: e.start_timestamp, live: false, title: e.title, subtitle: clean(s.name), image: s.stream_icon, onAir: Number(e.stop_timestamp) > Date.now() / 1000,
    url: xc.timeshiftURL(s.stream_id, Number(e.start_timestamp), Number(e.stop_timestamp)),
  });
  // Opened from the TV guide: play the channel or the archived programme.
  useEffect(() => {
    if (!intent) return;
    onIntent();
    play(intent.stream);
    if (intent.catchup) {
      const c = intent.catchup;
      playPast(intent.stream, { title: c.title, start_timestamp: String(c.start), stop_timestamp: String(c.stop) });
    }
  }, [intent]); // eslint-disable-line react-hooks/exhaustive-deps

  const toggleFav = (id: number) => {
    const f = favs.includes(id) ? favs.filter((x) => x !== id) : [...favs, id];
    setFavs(f);
    store.set('fav.live', f);
  };
  const activeIndex = current ? list.findIndex((s) => s.stream_id === current.stream_id) : -1;
  const zap = (d: number) => {
    if (!list.length) return;
    const i = activeIndex < 0 ? 0 : (activeIndex + d + list.length) % list.length;
    play(list[i]);
  };
  // Digits choose a channel by its number, after a moment or with Enter.
  const [digits, setDigits] = useState('');
  const typed = digits ? channelByNumber(streams.data ?? [], digits) : undefined;
  const goTo = (s: LiveStream) => {
    if (!list.some((x) => x.stream_id === s.stream_id)) { setCat('all'); setQ(''); } // up and down go on from it
    if (s.stream_id !== current?.stream_id || catchup) play(s);
  };
  const goNumber = () => { setDigits(''); if (typed) goTo(typed); };
  const go = useRef(goNumber);
  go.current = goNumber;
  useEffect(() => {
    if (!digits) return;
    const id = setTimeout(() => go.current(), 1500);
    return () => clearTimeout(id);
  }, [digits]);
  const goLast = () => { const s = lastChannel(recent, current?.stream_id, byId); if (s) goTo(s); };
  useShortcuts({
    ...Object.fromEntries([...'0123456789'].map((d) => [d, () => setDigits((x) => (x + d).replace(/^0+/, '').slice(0, 5))])),
    ...(digits ? { Enter: goNumber, Escape: () => setDigits(''), Backspace: () => setDigits((x) => x.slice(0, -1)) } : { Backspace: goLast }),
    l: goLast,
    ...(current && { ' ': () => player.current?.togglePlay(), k: () => player.current?.togglePlay() }),
    ...(catchup && {
      ArrowLeft: () => player.current?.seek(-10), ArrowRight: () => player.current?.seek(10),
      '<': () => player.current?.speed(-1), '>': () => player.current?.speed(1),
    }),
    ArrowUp: () => zap(-1), ArrowDown: () => zap(1), PageUp: () => zap(-1), PageDown: () => zap(1),
    f: () => player.current?.toggleFullscreen(), m: () => player.current?.toggleMute(), i: () => player.current?.toggleStats(),
    '/': () => searchRef.current?.focus(),
  });

  const listed = (ids: number[]) => ids.filter((id) => byId.has(id)).length; // not the removed and the locked ones
  const specials: { id: Special; label: string; icon: ReactNode; count: number }[] = [
    { id: 'all', label: t('ui.all_channels'), icon: <LayoutList />, count: every.length },
    { id: 'fav', label: t('ui.favorites'), icon: <Star />, count: listed(favs) },
    { id: 'recent', label: t('ui.recent'), icon: <Clock />, count: listed(recent) },
  ];

  return (
    <div className="flex min-h-0 flex-1 flex-col lg:flex-row">
      {/* categories */}
      <nav className="hidden w-56 shrink-0 flex-col border-r border-border bg-surface lg:flex">
        <div className="space-y-0.5 p-2">
          {specials.map((s) => <CatButton key={s.id} active={cat === s.id} onClick={() => setCat(s.id)} icon={s.icon} label={s.label} count={s.count} />)}
        </div>
        <div className="min-h-0 flex-1 space-y-0.5 overflow-y-auto border-t border-border p-2">
          {(cats.data ?? []).map((c) => (
            <CatButton key={c.category_id} active={cat === c.category_id} onClick={() => pickCat(c.category_id)} label={c.category_name}
              icon={locked && lockedCats.has(c.category_id) ? <Lock /> : undefined} count={locked && lockedCats.has(c.category_id) ? undefined : counts.get(c.category_id) ?? 0} />
          ))}
        </div>
        {adult.on && !locked && (
          <button type="button" onClick={relock} className="flex items-center gap-2 border-t border-border px-4 py-2.5 text-[13px] text-muted hover:text-text">
            <LockOpen className="size-4" />{t('ui.adult_relock')}
          </button>
        )}
      </nav>

      {/* player + EPG (top on mobile) */}
      <section className="order-first flex min-w-0 flex-col gap-3 p-3 lg:order-last lg:flex-1 lg:overflow-y-auto lg:p-4">
        <Video ref={player} className="shrink-0 rounded-lg" tracks={null}
          onNext={catchup || !list.length ? undefined : () => zap(1)} onPrev={catchup || !list.length ? undefined : () => zap(-1)}
          onEnded={() => { if (catchup?.onAir) setCatchup(null); }}
          overlay={<>
            {digits && (
              <div role="status" className="absolute top-4 left-4 z-10 max-w-[80%] rounded-lg bg-black/85 px-4 py-2.5 text-white">
                <div className="text-2xl font-semibold tabular">{digits}</div>
                <div className="truncate text-sm text-white/80">{typed ? clean(typed.name) : t('ui.no_such_channel')}</div>
              </div>
            )}
            {card && <CardOverlay card={card} />}
          </>}
          src={catchup ?? (current ? { url: xc.liveURL(current.stream_id), live: true, title: clean(current.name), image: current.stream_icon, radio: current.radio === 1, subtitle: cats.data?.find((c) => c.category_id === current.category_id)?.category_name } : null)} />
        {current && (
          <div className="rounded-lg border border-border bg-surface p-4">
            <div className="mb-3 flex items-center gap-3">
              <ChannelLogo url={current.stream_icon} name={current.name} className="size-10" />
              <div className="min-w-0 flex-1"><div className="truncate font-semibold text-text">{clean(current.name)}</div><div className="text-xs text-muted">#{current.num}</div></div>
              <IconToggle on={favs.includes(current.stream_id)} label={t('ui.favorite')} onClick={() => toggleFav(current.stream_id)}><Heart /></IconToggle>
              <IconToggle label={t('ui.report_problem')} onClick={() => onReport({ kind: 'channel', id: current.stream_id, name: current.name })}><Flag /></IconToggle>
            </div>
            {catchup && (
              <button type="button" onClick={() => setCatchup(null)} className="mb-3 flex items-center gap-1.5 rounded-md bg-red-600 px-2.5 py-1 text-xs font-semibold text-white hover:bg-red-700">
                <Radio className="size-3.5" />{t('ui.back_to_live')}
              </button>
            )}
            <EPGPanel xc={xc} stream={current} playing={catchup?.key ?? null} onPlay={(e) => playPast(current, e)} />
            {current.tv_archive === 1 && (
              <ArchiveList xc={xc} stream={current} playing={catchup?.key ?? null} onPlay={(e) => playPast(current, e)} />
            )}
          </div>
        )}
      </section>

      {/* channel list */}
      <div className="flex min-h-[50vh] w-full flex-col border-border bg-surface lg:min-h-0 lg:w-80 lg:shrink-0 lg:border-r">
        <div className="space-y-2 border-b border-border p-2">
          <div className="flex flex-wrap items-center gap-2 lg:hidden">
            <select value={cat} onChange={(e) => pickCat(e.target.value)} className="h-9 min-w-40 flex-1 rounded-md border border-border-strong bg-surface-2 px-2 text-sm text-text" aria-label={t('ui.category')}>
              {specials.map((s) => <option key={s.id} value={s.id}>{s.label} ({s.count})</option>)}
              {(cats.data ?? []).map((c) => <option key={c.category_id} value={c.category_id}>{locked && lockedCats.has(c.category_id) ? `🔒 ${c.category_name}` : `${c.category_name} (${counts.get(c.category_id) ?? 0})`}</option>)}
            </select>
            <RelockButton adult={adult} onLock={relock} />
          </div>
          <SearchInput value={q} onChange={setQ} placeholder={t('ui.search_channels')} className="w-full" />
        </div>
        {streams.isLoading && <p className="p-4 text-sm text-muted">{t('ui.loading')}</p>}
        <LoadError list className="m-2" queries={[all, cats]} />
        {streams.data && list.length === 0 && <p className="p-4 text-sm text-muted">{cat === 'fav' ? t('ui.no_favorites') : t('ui.no_streams')}</p>}
        <VirtualList items={list} active={activeIndex} keyOf={(s) => s.stream_id} row={(s) => (
          <button type="button" onClick={() => play(s)}
            className={cn('flex h-full w-full items-center gap-3 px-3 text-left', current?.stream_id === s.stream_id ? 'bg-primary text-white' : 'hover:bg-surface-2')}>
            <span className={cn('w-8 shrink-0 text-right text-xs tabular', current?.stream_id === s.stream_id ? 'text-white/70' : 'text-muted')}>{s.num}</span>
            <ChannelLogo url={s.stream_icon} name={s.name} className="size-9" />
            <span className={cn('min-w-0 flex-1 truncate text-sm', current?.stream_id === s.stream_id ? 'font-semibold' : 'text-text')}>{clean(s.name)}</span>
            {favs.includes(s.stream_id) && <Star className={cn('size-3.5 shrink-0 fill-current', current?.stream_id === s.stream_id ? 'text-white' : 'text-warning')} />}
          </button>
        )} />
      </div>
      {askPin !== null && <PinDialog xc={xc} pinSet={adult.pinSet} onClose={() => setAskPin(null)} onUnlock={() => { adult.unlock(); setCat(askPin); }} />}
    </div>
  );
}

function CatButton({ active, onClick, label, count, icon }: { active: boolean; onClick: () => void; label: string; count?: number; icon?: ReactNode }) {
  return (
    <button type="button" onClick={onClick}
      className={cn('flex w-full items-center gap-2 rounded-md px-2.5 py-1.5 text-left text-[13px] [&_svg]:size-4', active ? 'bg-primary-soft font-medium text-primary' : 'text-text-2 hover:bg-surface-2')}>
      {icon}<span className="min-w-0 flex-1 truncate">{label}</span><span className="text-[11px] text-muted tabular">{count}</span>
    </button>
  );
}

export function IconToggle({ on, label, onClick, children }: { on?: boolean; label: string; onClick: () => void; children: ReactNode }) {
  return (
    <button type="button" aria-label={label} title={label} aria-pressed={on} onClick={onClick}
      className={cn('flex size-9 items-center justify-center rounded-md border border-border hover:bg-surface-2 [&_svg]:size-4', on ? 'text-danger [&_svg]:fill-current' : 'text-muted')}>{children}</button>
  );
}
