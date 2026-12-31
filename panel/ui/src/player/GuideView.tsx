import { useEffect, useMemo, useRef, useState } from 'react';
import { useQueries, useQuery } from '@tanstack/react-query';
import { ChevronLeft, ChevronRight, History, Play } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { cn } from '../components/ui';
import { oncePerChannel, type GuideProg, type LiveStream, type XC } from './api';
import { ChannelLogo } from './LiveView';
import { RelockButton } from './Dialogs';
import { isAdult, type AdultLock } from './adult';

const ROW = 56;          // px per channel row
const PPM = 4;           // px per minute
const SPAN = 6 * 60;     // minutes shown in the grid
const CHUNK = 40;        // channels per guide request
const CH_W = 200;        // channel column

export type GuideIntent = { stream: LiveStream; catchup?: { start: number; stop: number; title: string } };

const clean = (name: string) => name.replace(/^[A-Z]{2,3}\s*[:|]\s*/, '');
const halfHour = (t: number) => Math.floor(t / 1800) * 1800;

/** Programme grid: channels × time, loaded for the rows on screen only. */
export function GuideView({ xc, adult, onOpen }: { xc: XC; adult: AdultLock; onOpen: (i: GuideIntent) => void }) {
  const { t, lang } = useI18n();
  const cats = useQuery({ queryKey: ['live-cats', xc.acc.username], queryFn: xc.liveCategories, staleTime: 300_000 });
  const all = useQuery({ queryKey: ['live', xc.acc.username], queryFn: xc.live, staleTime: 300_000 });
  const [cat, setCat] = useState<string>('all');
  const [from, setFrom] = useState(() => halfHour(Date.now() / 1000) - 3600);
  const [now, setNow] = useState(() => Date.now() / 1000);
  const [jump, setJump] = useState(0); // counts the clicks on Now: the window may be the right one already
  const [detail, setDetail] = useState<{ s: LiveStream; p: GuideProg } | null>(null);
  useEffect(() => { const id = setInterval(() => setNow(Date.now() / 1000), 30_000); return () => clearInterval(id); }, []);

  // Locked adult channels are not part of the guide.
  const streams = useMemo(() => oncePerChannel((all.data ?? []).filter((s) => s.epg_channel_id && !(adult.locked && isAdult(s)) && (cat === 'all' || s.category_id === cat))), [all.data, cat, adult.locked]);
  const to = from + SPAN * 60;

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
  // Scroll the "now" line into view when the window moves, and on Now.
  useEffect(() => {
    const el = box.current;
    if (el && now >= from && now < to) el.scrollLeft = Math.max(0, ((now - from) / 60) * PPM - 120);
  }, [from, jump]); // eslint-disable-line react-hooks/exhaustive-deps

  const first = Math.max(0, Math.floor(top / ROW) - 4);
  const last = Math.min(streams.length, Math.ceil((top + h) / ROW) + 4);
  const chunks = useMemo(() => {
    const out: number[] = [];
    for (let c = Math.floor(first / CHUNK); c * CHUNK < last; c++) out.push(c);
    return out;
  }, [first, last]);
  const chunkIds = chunks.map((c) => streams.slice(c * CHUNK, (c + 1) * CHUNK).map((s) => s.stream_id));
  const results = useQueries({
    queries: chunkIds.map((ids) => ({
      queryKey: ['guide', xc.acc.username, from, ids.join(',')], queryFn: () => xc.guide(ids, from, to), staleTime: 120_000, enabled: ids.length > 0,
    })),
  });
  const failed = [all, ...results].filter((r) => r.isLoadingError);
  const progs = useMemo(() => {
    const m = new Map<number, GuideProg[]>();
    results.forEach((r, i) => {
      if (!r.data) return;
      for (const id of chunkIds[i]) m.set(id, r.data[String(id)] ?? []); // loaded, possibly empty
    });
    return m;
  }, [results]); // eslint-disable-line react-hooks/exhaustive-deps

  const time = (s: number) => new Date(s * 1000).toLocaleTimeString(lang, { hour: '2-digit', minute: '2-digit' });
  const day = new Date(from * 1000).toLocaleDateString(lang, { weekday: 'long', day: '2-digit', month: '2-digit' });
  const ticks = Array.from({ length: SPAN / 30 }, (_, i) => from + i * 1800);
  const width = SPAN * PPM;

  const open = (s: LiveStream, p: GuideProg) => {
    if (p.start <= now && p.stop > now) onOpen({ stream: s });
    else if (p.archive) onOpen({ stream: s, catchup: { start: p.start, stop: Math.min(p.stop, now), title: p.title } });
    else setDetail({ s, p });
  };

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="flex flex-wrap items-center gap-2 border-b border-border bg-surface px-3 py-2">
        <select value={cat} onChange={(e) => setCat(e.target.value)} className="h-9 rounded-md border border-border-strong bg-surface-2 px-2 text-sm text-text" aria-label={t('ui.category')}>
          <option value="all">{t('ui.all_channels')}</option>
          {(cats.data ?? []).map((c) => <option key={c.category_id} value={c.category_id}>{c.category_name}</option>)}
        </select>
        <RelockButton adult={adult} className="order-last sm:order-none" onLock={() => { adult.relock(); setCat('all'); setDetail(null); }} />
        <span className="flex-1" />
        <span className="hidden text-sm font-medium text-text sm:inline">{day}</span>
        <div className="flex items-center gap-2">
          <button type="button" onClick={() => setFrom((f) => f - 3 * 3600)} className="rounded-md p-1.5 text-text-2 hover:bg-surface-2" aria-label={t('ui.earlier')}><ChevronLeft className="size-4" /></button>
          <button type="button" onClick={() => { const s = Date.now() / 1000; setNow(s); setFrom(halfHour(s) - 3600); setJump((n) => n + 1); }} className="rounded-md px-2.5 py-1.5 text-sm font-medium text-primary hover:bg-primary-soft">{t('ui.now')}</button>
          <button type="button" onClick={() => setFrom((f) => f + 3 * 3600)} className="rounded-md p-1.5 text-text-2 hover:bg-surface-2" aria-label={t('ui.later')}><ChevronRight className="size-4" /></button>
        </div>
      </div>

      {failed.length > 0 && (
        <div role="alert" className="flex flex-wrap items-center gap-2 border-b border-border bg-surface px-3 py-2 text-sm text-danger">
          {t('ui.guide_error')}
          <button type="button" onClick={() => failed.forEach((r) => void r.refetch())} className="rounded-md px-2.5 py-1.5 text-sm font-medium text-primary hover:bg-primary-soft">{t('ui.retry')}</button>
        </div>
      )}

      <div ref={box} className="relative min-h-0 flex-1 overflow-auto" onScroll={(e) => setTop(e.currentTarget.scrollTop)}>
        <div style={{ width: CH_W + width, height: 32 + streams.length * ROW }} className="relative">
          {/* time axis */}
          <div className="sticky top-0 z-20 flex h-8 border-b border-border bg-surface" style={{ width: CH_W + width }}>
            <div className="sticky left-0 z-30 shrink-0 border-r border-border bg-surface" style={{ width: CH_W }} />
            {ticks.map((tk) => (
              <div key={tk} className="shrink-0 border-l border-border pl-1.5 text-[11px] leading-8 text-muted tabular" style={{ width: 30 * PPM }}>{time(tk)}</div>
            ))}
          </div>
          {/* now line */}
          {now >= from && now < to && (
            <div className="pointer-events-none absolute top-8 bottom-0 z-10 w-0.5 bg-red-500" style={{ left: CH_W + ((now - from) / 60) * PPM }} />
          )}
          {streams.slice(first, last).map((s, i) => {
            const list = progs.get(s.stream_id);
            return (
              <div key={s.stream_id} className="absolute flex border-b border-border" style={{ top: 32 + (first + i) * ROW, height: ROW, width: CH_W + width }}>
                <button type="button" onClick={() => onOpen({ stream: s })}
                  className="sticky left-0 z-10 flex shrink-0 items-center gap-2 border-r border-border bg-surface px-2 text-left hover:bg-surface-2" style={{ width: CH_W }}>
                  <ChannelLogo url={s.stream_icon} name={s.name} className="size-8" />
                  <span className="min-w-0 flex-1 truncate text-[13px] font-medium text-text">{clean(s.name)}</span>
                  {s.tv_archive === 1 && <History className="size-3.5 shrink-0 text-muted" aria-label={t('ui.archive_badge')} />}
                </button>
                <div className="relative" style={{ width }}>
                  {list === undefined && !results[Math.floor((first + i) / CHUNK) - chunks[0]]?.isLoadingError && <div className="absolute inset-1 animate-pulse rounded bg-surface-2" />}
                  {list?.length === 0 && <div className="absolute inset-y-1 left-1 flex items-center px-2 text-xs text-muted">{t('ui.no_epg')}</div>}
                  {list?.map((p) => {
                    const left = Math.max(0, ((p.start - from) / 60) * PPM);
                    const right = Math.min(width, ((p.stop - from) / 60) * PPM);
                    if (right <= left + 1) return null;
                    const live = p.start <= now && p.stop > now;
                    const past = p.stop <= now;
                    return (
                      <button key={p.start} type="button" onClick={() => open(s, p)} title={`${time(p.start)}–${time(p.stop)} ${p.title}`}
                        className={cn('absolute inset-y-1 overflow-hidden rounded border px-2 text-left',
                          live ? 'border-primary/40 bg-primary-soft text-text' : past ? 'border-border bg-surface-2 text-muted' : 'border-border bg-surface text-text-2',
                          (live || p.archive) && 'hover:border-primary')}
                        style={{ left: left + 1, width: right - left - 2 }}>
                        <span className="flex items-center gap-1 truncate text-[12px] font-medium">
                          {p.archive && <Play className="size-3 shrink-0" />}{p.title}
                        </span>
                        <span className="block truncate text-[11px] text-muted tabular">{time(p.start)}–{time(p.stop)}</span>
                      </button>
                    );
                  })}
                </div>
              </div>
            );
          })}
        </div>
        {all.isLoading && <p className="p-4 text-sm text-muted">{t('ui.loading')}</p>}
        {!all.isLoading && !all.isLoadingError && streams.length === 0 && <p className="p-4 text-sm text-muted">{t('ui.guide_empty')}</p>}
      </div>

      {detail && (
        <div className="fixed inset-0 z-40 flex items-end justify-center bg-black/40 p-4 sm:items-center" onClick={() => setDetail(null)}>
          <div className="w-full max-w-md rounded-lg border border-border bg-surface p-4 shadow-pop" onClick={(e) => e.stopPropagation()}>
            <div className="text-xs text-muted">{clean(detail.s.name)} · {new Date(detail.p.start * 1000).toLocaleString(lang, { weekday: 'short', hour: '2-digit', minute: '2-digit' })}–{time(detail.p.stop)}</div>
            <div className="mt-1 font-semibold text-text">{detail.p.title}</div>
            {detail.p.desc && <p className="mt-2 max-h-48 overflow-y-auto text-[13px] text-text-2">{detail.p.desc}</p>}
            <div className="mt-3 flex justify-end gap-2">
              <button type="button" onClick={() => { onOpen({ stream: detail.s }); setDetail(null); }} className="rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-white">{t('ui.watch_channel')}</button>
              <button type="button" onClick={() => setDetail(null)} className="rounded-md px-3 py-1.5 text-sm text-text-2 hover:bg-surface-2">{t('admin.close')}</button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
