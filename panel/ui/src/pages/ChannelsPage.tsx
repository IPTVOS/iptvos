import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Navigate, useNavigate, useSearchParams } from 'react-router';
import {
  Antenna, Check, CirclePlay, Copy, Download, ExternalLink, Eye, Film, Gauge, Images, Link2, LoaderCircle, Pencil, Plus, Radar, RefreshCcw, Repeat, Rows3, Rows4,
  SlidersHorizontal, Snowflake, Trash2, Tv, Fingerprint, RotateCw, Square, VolumeX, Zap,
} from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { fmtDate, fmtKbps, fmtRelative } from '../lib/format';
import { healthOf } from './StreamHealth';
import { failedStarts, startText, useStartOutcome, type ControlResult } from './StartReasons';
import { useStreamHealth } from '../lib/queries';
import type { HealthData } from '../lib/types';
import { BulkActions, type StreamSelection } from './BulkActions';
import { useAuth } from '../lib/auth';
import { useSelection } from '../lib/listState';
import { FingerprintModal } from './Fingerprint';
import { StreamViewers } from './StreamViewers';
import { api } from '../lib/api';
import { useMutation } from '@tanstack/react-query';
import { PreviewDrawer, codecName, resLabel } from './StreamPreview';
import { useEngineSources } from './ChannelEngineServers';
import { useEngineStates } from './EngineDashboard';
import { ChannelStateBadge } from './EngineServerPage';
import { listStatus } from '../lib/engineStatus';
import { restartLabel } from './StreamRestart';
import { useCategories, useCheckStream, useDeleteStream, useProviders, useStats, useStreams } from '../lib/queries';
import type { ChannelState, Stream } from '../lib/types';
import {
  Alert, Badge, Button, Card, Checkbox, DataTable, EmptyState, Kbd, Menu, PageHeader, RefreshButton, SearchInput, Segmented, Select, Toolbar,
  cn, useConfirm, useDeleteAction, useToast, type Column, type SortState } from '../components/ui';
import { AutoAssignLogosDrawer } from './LogoLibraryCard';
import { ProviderStreamPicker } from './ProviderStreamPicker';

// ---- filters (all of them live in the URL: ?state=down&cat=3&prov=2&issue=frozen&q=trt&sort=viewers:desc) ----

/** Status chips; "starting" only via the summary strip (not in the segmented control). */
type StateFilter = 'all' | 'online' | 'starting' | 'ready' | 'down' | 'problems' | 'stopped' | 'disabled';
type IssueFilter = '' | 'any' | 'failing' | 'no_epg' | 'no_server';
const STATES: StateFilter[] = ['all', 'online', 'starting', 'ready', 'down', 'problems', 'stopped', 'disabled'];
const ISSUES: IssueFilter[] = ['', 'any', 'failing', 'no_epg', 'no_server'];
/** VOD streams: films, or series episodes (by their name: the server's `episode`). */
type VODFilter = 'all' | 'movies' | 'series';
const VOD_KINDS: VODFilter[] = ['all', 'movies', 'series'];
const oneOf = <T extends string>(list: readonly T[], v: string | null, def: T): T => (list.includes(v as T) ? (v as T) : def);

// One status per channel instead of "state" plus "health": a running channel works
// (nothing else to show); one not running is ready, or has a problem with its source;
// stopped: stopped from the panel, it does not start until Start / Restart.
type Status = 'online' | 'starting' | 'down' | 'problem' | 'ready' | 'stopped' | 'disabled';

/** Quality problems of a running channel as the server's delivery hubs see them (no client-side guessing):
 * the live state (polled every few seconds) first, the health records (once a minute) as a fallback. */
export interface QualityFlags { frozen: boolean; noAudio: boolean; loops: number; lowBitrate: boolean }
export function qualityOf(live?: ChannelState, health?: HealthData, id?: number): QualityFlags {
  const q = id !== undefined ? health?.quality.get(id) : undefined;
  if (!live?.online) return { frozen: false, noAudio: false, loops: 0, lowBitrate: false };
  return {
    frozen: !!(live.frozen ?? q?.frozen),
    noAudio: !!(live.no_audio ?? q?.no_audio),
    loops: live.loops ?? q?.loops ?? 0,
    lowBitrate: !!(live.low_bitrate ?? q?.low_bitrate),
  };
}
/** Frozen, looping or silent: listed under "Problems" (low bitrate is only a hint). */
export const hasQualityProblem = (f: QualityFlags) => f.frozen || f.noAudio || f.loops > 0;
/** How long a channel shows "Starting…" (instead of "Down") after it was told to start. */
const STARTING_MS = 60_000;

/** A 24/7 channel (created from the VOD library) – listed under "Created channels". */
export const isCreated = (s: Stream) => s.source_url.startsWith('playout:');

export function Logo({ url, size = 28 }: { url: string; size?: number }) {
  const [broken, setBroken] = useState(false);
  if (!url || broken) {
    return <div className="flex shrink-0 items-center justify-center rounded-md bg-surface-3 text-muted" style={{ width: size, height: size }}><Tv className="size-3.5" /></div>;
  }
  return <img src={url} alt="" loading="lazy" onError={() => setBroken(true)} className="shrink-0 rounded-md bg-surface-3 object-contain p-0.5" style={{ width: size, height: size }} />;
}

/** Primary category badge plus "+N" for additional categories. */
function CategoryBadges({ ids, names, fallback }: { ids: number[]; names: Map<number, string>; fallback: string }) {
  if (ids.length === 0) return <span className="text-muted">–</span>;
  const rest = ids.length - 1;
  return (
    <span className="inline-flex max-w-full items-center gap-1" title={ids.map((id) => names.get(id) ?? '').join(', ')}>
      <span className="max-w-36 truncate text-text-2 xl:max-w-44">{names.get(ids[0]) ?? fallback}</span>
      {rest > 0 && <Badge>+{rest}</Badge>}
    </span>
  );
}

// ---- user preferences (this browser) ---------------------------------------------------------

const LS_COLUMNS = 'streams.columns', LS_PAGE = 'streams.pageSize', LS_DENSITY = 'streams.density';
const DEFAULT_HIDDEN = ['epg', 'catchup', 'restart', 'created'];
const PAGE_SIZES = [25, 50, 100, 250, 500];
const readLS = (k: string) => { try { return localStorage.getItem(k); } catch { return null; } };
const writeLS = (k: string, v: string) => { try { localStorage.setItem(k, v); } catch { /* private mode */ } };
const removeLS = (k: string) => { try { localStorage.removeItem(k); } catch { /* private mode */ } };
/** The columns this browser hid (null: nothing chosen yet – the default applies). */
function readHidden(): Set<string> | null {
  const raw = readLS(LS_COLUMNS);
  if (raw) { try { const a = JSON.parse(raw); if (Array.isArray(a)) return new Set(a.filter((x) => typeof x === 'string')); } catch { /* fall through */ } }
  return null;
}
const defaultHidden = () => new Set(DEFAULT_HIDDEN);

/** Phone width (the table shows cards). */
function useNarrowScreen() {
  const q = '(max-width: 639px)';
  const [narrow, setNarrow] = useState(() => typeof window !== 'undefined' && window.matchMedia(q).matches);
  useEffect(() => {
    const m = window.matchMedia(q);
    const on = () => setNarrow(m.matches);
    m.addEventListener('change', on);
    return () => m.removeEventListener('change', on);
  }, []);
  return narrow;
}

/** "523 kbit/s" / "12.3 Mbit/s" for a sum of ingest bitrates. */

/** Live streams (/channels) or VOD streams (/vod-streams) of providers and own sources. */
export function ChannelsPage({ kind = 'live' }: { kind?: 'live' | 'vod' }) {
  const { t, lang } = useI18n();
  const streams = useStreams();
  const cats = useCategories();
  const stats = useStats();
  const engineSources = useEngineSources(); // the 2.0 engine: the server holding each channel's source
  const [preview, setPreview] = useState<Stream | null>(null);
  const { canWrite, isStaff } = useAuth();
  const [fpOf, setFpOf] = useState<Stream | null>(null);
  const [replaceOf, setReplaceOf] = useState<Stream | null>(null);
  const [viewersOf, setViewersOf] = useState<Stream | null>(null);
  const confirm = useConfirm();
  const deleteWith = useDeleteAction();
  const toast = useToast();
  const qc = useQueryClient();
  const nav = useNavigate();
  // Channels that are coming up, by id -> when: after Start / Restart / switching to
  // always on from the panel, and when the server is (re)starting an always-on
  // channel by itself (see below). "Starting…" instead of "Down" for STARTING_MS.
  const [starting, setStarting] = useState<Record<number, number>>({});
  const markStarting = (id: number) => setStarting((x) => ({ ...x, [id]: Date.now() }));
  // Start / restart wait for the start to finish (at most 30 s) and say how it went;
  // several rows may wait at once (one mutation: its variables are only the last).
  const [ctlBusy, setCtlBusy] = useState<Record<number, 'start' | 'stop' | 'restart'>>({});
  const control = useMutation({
    mutationFn: (a: { s: Stream; action: 'start' | 'stop' | 'restart' }) => api<ControlResult>('POST', `/api/admin/streams/${a.s.id}/control`, { action: a.action, wait: a.action !== 'stop' }),
    onMutate: (a) => {
      setCtlBusy((x) => ({ ...x, [a.s.id]: a.action }));
      if (a.action === 'stop') return;
      markStarting(a.s.id);
      toast(t(`admin.ctl_done_${a.action}`, { name: a.s.name }));
      for (const ms of [1500, 5000, 12000]) setTimeout(() => qc.invalidateQueries({ queryKey: ['stats'] }), ms);
    },
    onSuccess: (r, a) => {
      qc.invalidateQueries({ queryKey: ['streams'] }); // stopped_at
      if (a.action === 'stop') {
        toast(t('admin.ctl_done_stop', { name: a.s.name, n: r?.disconnected ?? 0 }));
        for (const ms of [1500, 5000, 12000]) setTimeout(() => qc.invalidateQueries({ queryKey: ['stats'] }), ms);
        return;
      }
      startOutcome(a.s.name, r);
      // a failed start shows "Down" with its reason at once, not "Starting…" for another minute
      if (r.start && !r.start.ok) setStarting((x) => { const { [a.s.id]: _, ...rest } = x; return rest; });
      qc.invalidateQueries({ queryKey: ['stream-health'] });
      qc.invalidateQueries({ queryKey: ['stats'] });
    },
    onError: (e) => toast((e as Error).message, 'error'),
    onSettled: (_r, _e, a) => setCtlBusy((x) => { const { [a.s.id]: _, ...rest } = x; return rest; }),
  });
  // VOD streams: direct <-> through the server (PATCH delivery.direct)
  const setDirect = useMutation({
    mutationFn: (a: { s: Stream; direct: boolean }) => api<Stream>('PATCH', `/api/admin/streams/${a.s.id}`, { delivery: { ...a.s.delivery, direct: a.direct } }),
    onSuccess: () => { toast(t('admin.saved')); qc.invalidateQueries({ queryKey: ['streams'] }); },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  const del = useDeleteStream();
  const checkStream = useCheckStream();
  const providers = useProviders();
  const providerName = useMemo(() => new Map((providers.data ?? []).map((p) => [p.id, p.name])), [providers.data]);
  const serverName = useMemo(() => new Map<number, string>(), []); // the stream servers' starts carry their names
  const startOutcome = useStartOutcome(serverName);

  // ---- filters in the URL (replace, no history entry per keystroke) ----
  const [params, setParams] = useSearchParams();
  const health_ = params.get('health'); // old dashboard links: ?health=dead etc. open the problems
  const state = oneOf(STATES, params.get('state'), health_ && health_ !== 'ok' ? 'problems' : 'all');
  const issue = oneOf(ISSUES, params.get('issue'), '');
  // live channels without a stream server: they do not run (#188); assign them with the bulk "Servers"
  const noServerQ = useQuery({ queryKey: ['engine-no-server'], enabled: kind === 'live', refetchInterval: 30_000, retry: false,
    queryFn: () => api<{ ids: number[] }>('GET', '/api/admin/engine/channels/no-server') });
  const noServer = useMemo(() => new Set(noServerQ.data?.ids ?? []), [noServerQ.data]);
  const vodKind = kind === 'vod' ? oneOf(VOD_KINDS, params.get('vod'), 'all') : 'all';
  const catFilter = Number(params.get('cat')) || 0;
  const provFilter = Number(params.get('prov')) || 0;
  const urlQ = params.get('q') ?? '';
  const sortParam = params.get('sort') ?? '';
  const sort = useMemo<SortState>(() => {
    const [key, dir] = sortParam.split(':');
    return key ? { key, dir: dir === 'desc' ? 'desc' : 'asc' } : undefined;
  }, [sortParam]);
  const setParam = useCallback((patch: Record<string, string | number | null | undefined>) => {
    setParams((prev) => {
      const next = new URLSearchParams(prev);
      next.delete('health');
      for (const [k, v] of Object.entries(patch)) {
        if (v === null || v === undefined || v === '' || v === 0 || v === 'all') next.delete(k); else next.set(k, String(v));
      }
      return next;
    }, { replace: true });
  }, [setParams]);
  const setSort = useCallback((s: SortState) => setParam({ sort: s ? `${s.key}:${s.dir}` : null }), [setParam]);
  // The search box keeps its own text (instant) and writes it to the URL.
  const [q, setQInput] = useState(urlQ);
  useEffect(() => { setQInput(urlQ); }, [urlQ]); // back button / deep link
  const setQ = (v: string) => { setQInput(v); setParam({ q: v }); };
  const searchBox = useRef<HTMLDivElement>(null);
  useEffect(() => { // "/" focuses the search (unless typing somewhere else)
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== '/' || e.metaKey || e.ctrlKey || e.altKey) return;
      const el = e.target as HTMLElement | null;
      if (el && (el.tagName === 'INPUT' || el.tagName === 'TEXTAREA' || el.tagName === 'SELECT' || el.isContentEditable)) return;
      e.preventDefault();
      searchBox.current?.querySelector('input')?.focus();
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, []);

  // ---- view preferences (this browser) ----
  const [savedHidden, setSavedHidden] = useState<Set<string> | null>(readHidden);
  const hidden = useMemo(() => savedHidden ?? defaultHidden(), [savedHidden]);
  const toggleColumn = (key: string) => { const n = new Set(hidden); if (n.has(key)) n.delete(key); else n.add(key); writeLS(LS_COLUMNS, JSON.stringify([...n])); setSavedHidden(n); };
  const resetColumns = () => { removeLS(LS_COLUMNS); setSavedHidden(null); };
  const [density, setDensityState] = useState<'compact' | 'comfortable'>(() => (readLS(LS_DENSITY) === 'comfortable' ? 'comfortable' : 'compact'));
  const setDensity = (d: 'compact' | 'comfortable') => { setDensityState(d); writeLS(LS_DENSITY, d); };
  const dense = density === 'compact';
  const narrow = useNarrowScreen(); // phone cards have room: labels instead of icons
  const [pageSize, setPageSizeState] = useState(() => { const n = Number(readLS(LS_PAGE)); return PAGE_SIZES.includes(n) ? n : 50; });
  const setPageSize = (n: number) => { setPageSizeState(n); writeLS(LS_PAGE, String(n)); };

  // While a channel is starting, the health records are polled every 5 s (stats already are).
  const [polling, setPolling] = useState(false);
  const health = useStreamHealth(0, polling ? 5000 : 60_000);
  // a live channel's state comes from the stream servers' reports (#73)
  const v2 = useEngineStates(kind === 'live').data?.channels;
  const [assigningLogos, setAssigningLogos] = useState(false);

  const catNames = useMemo(() => new Map((cats.data ?? []).map((c) => [c.id, c.name])), [cats.data]);
  const live = useMemo(() => Object.fromEntries((stats.data?.channels ?? []).map((c) => [c.id, c])) as Record<number, ChannelState>, [stats.data]);
  // Old drawer links (?edit=4, ?new=1) open the editor page.
  const legacy = params.get('edit') ?? (params.get('new') === '1' ? 'new' : null);

  const all = useMemo(() => (streams.data ?? []).filter((s) => s.stream_type === kind && !isCreated(s)), [streams.data, kind]);
  // Re-evaluate every 5 s while something is starting (the window runs out), and poll faster.
  const [tick, setTick] = useState(0);
  const statusOf = useCallback((s: Stream): Status => {
    if (!s.enabled) return 'disabled';
    if (s.stopped_at) return 'stopped';
    if (v2 && s.stream_type === 'live') return listStatus(v2[s.id]) ?? 'ready'; // idle (or unknown) is ready
    if (live[s.id]?.online) return 'online';
    // a VOD stream is a file: direct ones never touch the server, the others start per viewer –
    // nothing to be "starting" or "down" about; it plays, or it is ready
    if (s.stream_type === 'vod') return 'ready';
    if (starting[s.id] && Date.now() - starting[s.id] < STARTING_MS) return 'starting';
    if (s.archive_days > 0) return 'down'; // recorded (catch-up): runs all the time, but not running
    const h = healthOf(health.data, s.id);
    return h === 'failing' || h === 'dead' || h === 'unstable' ? 'problem' : 'ready';
  }, [live, starting, health.data, tick, v2]); // eslint-disable-line react-hooks/exhaustive-deps
  /** Source failing: the health checks fail (or a channel with catch-up is down). */
  const sourceFailing = (s: Stream) => { const st = statusOf(s); return st === 'down' || st === 'problem'; };
  const matchesState = (s: Stream, f: StateFilter) => {
    if (f === 'all') return true;
    const st = statusOf(s);
    switch (f) {
      case 'online': return st === 'online' || st === 'starting';
      case 'starting': return st === 'starting';
      case 'ready': return st === 'ready';
      case 'down': return st === 'down';
      case 'problems': return st === 'down' || st === 'problem' || hasQualityProblem(qualityOf(live[s.id], health.data, s.id));
      case 'stopped': return st === 'stopped';
      case 'disabled': return st === 'disabled';
    }
  };
  const matchesIssue = (s: Stream, f: IssueFilter) => {
    if (!f) return true;
    switch (f) {
      case 'failing': return sourceFailing(s);
      case 'no_epg': return !s.epg_channel_id;
      case 'no_server': return noServer.has(s.id);
      case 'any': return sourceFailing(s) || noServer.has(s.id);
    }
  };
  // A channel with catch-up the server is bringing up by itself (page load, a restart
  // after a dropout): its health record has no failure, but a fresh check / ok time.
  const seen = useRef<Map<number, string>>(new Map());
  useEffect(() => {
    if (!health.data) return;
    const now = Date.now();
    for (const s of all) {
      const h = health.data.records.get(s.id);
      if (!h || h.fail_at) continue;
      const stamp = `${h.checked_at ?? ''}|${h.ok_at ?? ''}`;
      const prev = seen.current.get(s.id);
      seen.current.set(s.id, stamp);
      if (s.archive_days <= 0 || !s.enabled || live[s.id]?.online) continue;
      const at = new Date(h.ok_at ?? h.checked_at ?? 0).getTime();
      if ((prev !== undefined && prev !== stamp) || (prev === undefined && now - at < STARTING_MS)) markStarting(s.id);
    }
  }, [health.data]); // eslint-disable-line react-hooks/exhaustive-deps
  const anyStarting = all.some((s) => statusOf(s) === 'starting');
  useEffect(() => {
    setPolling(anyStarting);
    if (!anyStarting) return;
    const id = setInterval(() => setTick((n) => n + 1), 5000);
    return () => clearInterval(id);
  }, [anyStarting]);
  const { selected, selection: rowSelection, ids: selectedIds, clear: clearSelection } = useSelection();
  // state of the selected channels: the bulk bar offers only what changes something
  const selection = useMemo<StreamSelection>(() => {
    const c = { enabled: 0, disabled: 0, running: 0, stopped: 0, direct: 0, proxy: 0 };
    for (const s of all) {
      if (!selected.has(s.id) && !selected.has(String(s.id))) continue;
      if (s.enabled) c.enabled++; else c.disabled++;
      if (live[s.id]?.online) c.running++; else if (s.enabled) c.stopped++;
      if (s.delivery.direct) c.direct++; else c.proxy++;
    }
    return c;
  }, [all, selected, live]);
  // Search: name, slug, source URL, EPG id, "#123" = id.
  const haystack = useMemo(() => new Map(all.map((s) => [s.id, `${s.name} ${s.stream_slug} ${s.source_url} ${s.epg_channel_id}`.toLowerCase()])), [all]);
  const rows = useMemo(() => {
    const needle = q.trim().toLowerCase();
    const idOnly = /^#\d+$/.test(needle) ? Number(needle.slice(1)) : 0;
    return all.filter((s) =>
      matchesState(s, state) &&
      (vodKind === 'all' || (vodKind === 'series') === !!s.episode) &&
      (!provFilter || (provFilter === -1 ? !s.provider_id : s.provider_id === provFilter)) &&
      (!catFilter || s.category_ids.includes(catFilter)) &&
      matchesIssue(s, issue) &&
      (!needle || (idOnly ? s.id === idOnly : haystack.get(s.id)!.includes(needle))));
  }, [all, q, state, vodKind, provFilter, catFilter, issue, live, health.data, starting, tick, haystack, v2, noServer]); // eslint-disable-line react-hooks/exhaustive-deps
  const episodes = useMemo(() => all.filter((s) => s.episode).length, [all]);

  // Summary strip: one pass over all channels of this kind.
  const summary = useMemo(() => {
    const c = { total: all.length, online: 0, watched: 0, starting: 0, down: 0, problems: 0, stopped: 0, disabled: 0, viewers: 0, kbps: 0 };
    for (const s of all) {
      const st = statusOf(s);
      const l = live[s.id];
      const viewers = v2 && s.stream_type === 'live' ? v2[s.id]?.viewers ?? 0 : l?.viewers ?? 0; // 2.0: the servers' count
      if (st === 'online') { c.online++; if (viewers > 0) c.watched++; c.kbps += l?.in_kbps ?? 0; }
      if (st === 'starting') c.starting++;
      if (st === 'down') c.down++;
      if (st === 'stopped') c.stopped++;
      if (st === 'disabled') c.disabled++;
      if (st === 'down' || st === 'problem' || hasQualityProblem(qualityOf(l, health.data, s.id))) c.problems++;
      c.viewers += viewers;
    }
    return c;
  }, [all, live, health.data, statusOf, v2]);

  const remove = async (s: Stream) => {
    await deleteWith({ title: t('admin.delete_stream_title', { name: s.name }), description: t('admin.confirm_delete_stream', { name: s.name }), action: () => del.mutateAsync(s.id) });
  };
  const stopStream = async (st: Stream) => {
    const n = live[st.id]?.viewers ?? 0;
    if (n > 0 && !(await confirm({ title: t('admin.ctl_stop_title', { name: st.name }), description: t(st.archive_days > 0 ? 'admin.ctl_stop_desc_always' : 'admin.ctl_stop_desc', { n }),
      confirmLabel: t('admin.ctl_stop'), cancelLabel: t('admin.cancel'), danger: true }))) return;
    control.mutate({ s: st, action: 'stop' });
  };
  const restartStream = async (st: Stream) => {
    const n = live[st.id]?.viewers ?? 0;
    if (n > 0 && !(await confirm({ title: t('admin.ctl_restart_title', { name: st.name }), description: t('admin.ctl_restart_desc', { n }),
      confirmLabel: t('admin.ctl_restart'), cancelLabel: t('admin.cancel'), danger: true }))) return;
    control.mutate({ s: st, action: 'restart' });
  };
  // One channel at a time, on request: a check opens a provider connection for a
  // few seconds (a running channel is not opened again – it works).
  const checkSource = async (s: Stream) => {
    toast(t('admin.checking_name', { name: s.name }));
    try {
      const r = await checkStream.mutateAsync(s.id) as Awaited<ReturnType<typeof checkStream.mutateAsync>> & { running?: boolean };
      const parts = [r.video && (r.width ? `${r.video} ${r.width}×${r.height}` : r.video), r.audio?.join('+'), r.bitrate_kbps && `${(r.bitrate_kbps / 1000).toFixed(1)} Mbit/s`].filter(Boolean);
      if (r.running) toast(`${s.name}: ${t('admin.health_ok')} · ${t('admin.check_running')}`, 'success');
      else toast((r.ok ? `${s.name}: ${t('admin.health_ok')}${parts.length ? ' · ' + parts.join(' · ') : ''}` : `${s.name}: ${t('admin.health_dead')} · ${r.error}`), r.ok ? 'success' : 'error');
    } catch (e) { toast((e as Error).message, 'error'); }
    qc.invalidateQueries({ queryKey: ['stream-health'] });
  };
  const copyText = async (text: string) => {
    try { await navigator.clipboard.writeText(text); toast(t('admin.copied')); } catch { toast(t('admin.copy_failed'), 'error'); }
  };
  // The memoised columns call the latest handlers through a ref (they close over live data).
  // Replace the main source from the provider catalogues (list shortcut; saved right away).
  const replaceSource = useMutation({
    // the provider's entry brings the request headers it needs
    mutationFn: (a: { s: Stream; url: string; providerId: number }) => api('POST', `/api/admin/providers/${a.providerId}/apply`, { url: a.url, stream_id: a.s.id }),
    onSuccess: (_r, a) => {
      toast(t('admin.replace_source_done', { name: a.s.name }));
      qc.invalidateQueries({ queryKey: ['streams'] });
      for (const ms of [1500, 5000, 12000]) setTimeout(() => qc.invalidateQueries({ queryKey: ['stats'] }), ms);
    },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  const act = useRef({ remove, stopStream, restartStream, checkSource, copyText, setPreview, setFpOf, setViewersOf, setReplaceOf, start: (s: Stream) => control.mutate({ s, action: 'start' }), direct: (s: Stream, direct: boolean) => setDirect.mutate({ s, direct }) });
  act.current = { remove, stopStream, restartStream, checkSource, copyText, setPreview, setFpOf, setViewersOf, setReplaceOf, start: (s: Stream) => control.mutate({ s, action: 'start' }), direct: (s: Stream, direct: boolean) => setDirect.mutate({ s, direct }) };
  const openEditor = useCallback((s: Stream) => nav(`/channels/${s.id}`), [nav]);

  const columns = useMemo<Column<Stream>[]>(() => {
    const vod = kind === 'vod';
    const muted = <span className="text-muted">–</span>;
    const cols: (Column<Stream> | false)[] = [
      {
        key: 'id', header: t('admin.col_id'), title: t('admin.col_id'), hideBelow: 'lg', width: 'w-10', sortValue: (s) => s.id,
        cell: (s) => <span className="text-xs text-muted tabular">{s.id}</span>,
      },
      {
        key: 'name', header: t('admin.col_channel'), title: t('admin.col_channel'), mobile: 'title', sortValue: (s) => s.name,
        cell: (s) => (
          <div className="flex min-w-0 items-center gap-2.5" title={`${s.name}\n${s.stream_slug}`}>
            <Logo url={s.logo_url} size={dense ? 24 : 28} />
            <div className="min-w-0">
              <div className="flex items-center gap-1.5">
                <span className="max-w-44 truncate font-medium text-text lg:max-w-52 2xl:max-w-80">{s.name}</span>
                {s.is_adult && <Badge tone="danger" className="px-1.5 py-0 text-[10px]">18+</Badge>}
                {s.name_sync && !!s.provider_id && <span title={t('admin.title_sync_on_hint')} className="text-violet"><RefreshCcw className="size-3" /></span>}
              </div>
              {!dense && <code className="block truncate text-xs text-muted">{s.stream_slug}</code>}
            </div>
          </div>
        ),
      },
      {
        key: 'category', header: t('admin.col_category'), title: t('admin.col_category'), hideBelow: 'md', sortValue: (s) => catNames.get(s.category_ids[0]) ?? '',
        cell: (s) => <CategoryBadges ids={s.category_ids} names={catNames} fallback={s.category_name} />,
      },
      {
        key: 'provider', header: t('admin.col_provider'), title: t('admin.col_provider'), hideBelow: 'lg', sortValue: (s) => (s.provider_id && providerName.get(s.provider_id)) || '',
        cell: (s) => (s.provider_id && providerName.get(s.provider_id)
          ? <span className="block max-w-28 truncate text-text-2" title={providerName.get(s.provider_id)}>{providerName.get(s.provider_id)}</span>
          : <span className="text-muted">{t('admin.own_short')}</span>),
      },
      !vod && !!engineSources && {
        key: 'source', header: t('admin.col_source_server'), title: t('admin.col_source_server'), hideBelow: 'lg',
        sortValue: (s) => engineSources.get(s.id) ?? '',
        cell: (s) => (engineSources.get(s.id) ? <span className="block max-w-28 truncate text-text-2">{engineSources.get(s.id)}</span> : muted),
      },
      vod && {
        // VOD streams: direct (the player fetches the source itself) or through the server
        key: 'vodmode', header: t('admin.vod_mode'), title: t('admin.vod_mode'), sortValue: (s) => (s.delivery.direct ? 0 : 1),
        cell: (s) => (s.delivery.direct
          ? <span title={t('admin.vod_direct_help')}><Badge tone="info"><ExternalLink className="size-3" />{t('admin.vod_direct')}</Badge></span>
          : <span title={t('admin.vod_proxy_help')}><Badge><Zap className="size-3" />{t('admin.vod_proxy')}</Badge></span>),
      },
      {
        key: 'state', header: t('admin.col_status'), title: t('admin.col_status'),
        sortValue: (s) => ['down', 'problem', 'starting', 'online', 'ready', 'stopped', 'disabled'].indexOf(statusOf(s)),
        cell: (s) => v2?.[s.id] && s.stream_type === 'live' && statusOf(s) !== 'stopped' && statusOf(s) !== 'disabled'
          ? <ChannelStateBadge state={v2[s.id].state as 'running' | 'starting' | 'down'} reason={v2[s.id].reason} />
          : <StatusCell s={s} status={statusOf(s)} live={live[s.id]} health={health.data} names={serverName} compact={dense && !narrow}
          onRestart={isStaff ? () => act.current.restartStream(s) : undefined} restarting={ctlBusy[s.id] === 'restart'} />,
      },
      !vod && {
        key: 'quality', header: t('admin.col_quality'), title: t('admin.col_quality'), hideBelow: 'sm', width: 'w-14',
        sortValue: (s) => { const f = qualityOf(live[s.id], health.data, s.id); return (f.frozen ? 8 : 0) + (f.noAudio ? 4 : 0) + (f.loops > 0 ? 2 : 0) + (f.lowBitrate ? 1 : 0); },
        cell: (s) => <QualityIcons f={qualityOf(live[s.id], health.data, s.id)} />,
      },
      !vod && {
        key: 'video', header: t('admin.col_video'), title: t('admin.col_video'), hideBelow: '2xl',
        sortValue: (s) => (live[s.id]?.online ? live[s.id].height ?? 0 : -1),
        cell: (s) => { const l = live[s.id]; if (!l?.online || (!l.video && !l.height)) return muted; return <span className="text-text-2 tabular">{[codecName(l.video), resLabel(l.height, l.width)].filter(Boolean).join(' ')}</span>; },
      },
      !vod && {
        key: 'bitrate', header: t('admin.col_bitrate'), title: t('admin.col_bitrate'), hideBelow: '2xl', align: 'right',
        sortValue: (s) => (live[s.id]?.online ? live[s.id].in_kbps : -1),
        cell: (s) => { const l = live[s.id]; return l?.online && l.in_kbps ? <span className="text-text-2 tabular">{fmtKbps(l.in_kbps)}</span> : muted; },
      },
      {
        key: 'viewers', header: t('admin.col_viewers'), title: t('admin.col_viewers'), align: 'right', sortValue: (s) => v2?.[s.id]?.viewers ?? live[s.id]?.viewers ?? 0,
        cell: (s) => v2?.[s.id] ? <span className="px-1.5 tabular">{v2[s.id].viewers}</span> // 2.0: the servers' count (#73)
          : (live[s.id]?.viewers ?? 0) > 0
          ? <button type="button" className="rounded px-1.5 py-0.5 font-medium text-primary tabular underline-offset-2 hover:bg-primary-soft hover:underline" title={t('admin.viewers_show')}
              onClick={(e) => { e.stopPropagation(); act.current.setViewersOf(s); }}>{live[s.id]!.viewers}</button>
          : <span className="px-1.5 text-muted tabular">0</span>,
      },
      !vod && {
        key: 'epg', header: t('admin.col_epg'), title: t('admin.col_epg'), hideBelow: 'xl', width: 'w-12', sortValue: (s) => (s.epg_channel_id ? 1 : 0),
        cell: (s) => (s.epg_channel_id ? <span className="inline-flex text-success" title={s.epg_channel_id}><Check className="size-4" /></span> : <span className="text-muted" title={t('admin.epg_not_set')}>–</span>),
      },
      !vod && {
        key: 'catchup', header: t('admin.col_catchup'), title: t('admin.col_catchup'), hideBelow: 'xl', align: 'right', sortValue: (s) => s.archive_days,
        cell: (s) => (s.archive_days > 0 ? <span className="text-text-2 tabular">{t('admin.archive_n_days', { n: s.archive_days })}</span> : muted),
      },
      !vod && {
        key: 'restart', header: t('admin.col_auto_restart'), title: t('admin.col_auto_restart'), hideBelow: 'xl', sortValue: (s) => restartLabel(s.restart_schedule, lang, t),
        cell: (s) => { const l = restartLabel(s.restart_schedule, lang, t); return l ? <span className="text-text-2 tabular" title={s.restart_last_at ? `${t('admin.ar_last')}: ${fmtRelative(s.restart_last_at, lang)}` : undefined}>{l}</span> : muted; },
      },
      {
        key: 'created', header: t('admin.col_created'), title: t('admin.col_created'), hideBelow: 'xl', sortValue: (s) => s.created_at,
        cell: (s) => <span className="text-text-2 tabular" title={new Date(s.created_at).toLocaleString()}>{fmtDate(s.created_at, lang)}</span>,
      },
      {
        key: 'actions', header: <span className="sr-only">{t('admin.actions')}</span>, title: t('admin.actions'), align: 'right', sticky: 'right', className: cn('w-px', !dense && 'px-3!'),
        cell: (s) => {
          const l = live[s.id];
          const running = !!l?.online;
          // Stop while it runs or should (catch-up: recorded all the time); a stopped channel offers Start
          const canStop = !s.stopped_at && (running || (s.archive_days > 0 && !vod));
          return (
            <div className={cn('flex items-center justify-end gap-0.5', dense && '[&_button]:h-7 [&_button]:w-7')}>
              {/* one click each: start / stop, restart (running or recorded), preview, edit */}
              {isStaff && s.enabled && (canStop
                ? <Button size="icon-sm" variant="ghost" icon={<Square />} aria-label={t('admin.ctl_stop')} title={t('admin.ctl_stop')} onClick={(e) => { e.stopPropagation(); act.current.stopStream(s); }} />
                // a channel without catch-up is not started for good: Test plays it briefly (#523)
                : <Button size="icon-sm" variant="ghost" className="text-success" icon={<CirclePlay />} aria-label={t(s.archive_days <= 0 && !vod ? 'admin.ctl_test' : 'admin.ctl_start')} title={t(s.archive_days <= 0 && !vod ? 'admin.ctl_test_hint' : 'admin.ctl_start')}
                    loading={ctlBusy[s.id] === 'start'}
                    onClick={(e) => { e.stopPropagation(); act.current.start(s); }} />)}
              {isStaff && s.enabled && !vod && // a VOD file is not "restarted" – it plays per viewer
                <Button size="icon-sm" variant="ghost" icon={<RotateCw />} aria-label={t('admin.ctl_restart')} title={t('admin.ctl_restart')}
                  loading={ctlBusy[s.id] === 'restart'}
                  onClick={(e) => { e.stopPropagation(); act.current.restartStream(s); }} />}
              {s.enabled && <Button size="icon-sm" variant="ghost" icon={<Eye />} aria-label={t('admin.preview')} title={t('admin.preview')} onClick={(e) => { e.stopPropagation(); act.current.setPreview(s); }} />}
              {canWrite && <Button size="icon-sm" variant="ghost" icon={<Pencil />} aria-label={t('admin.edit')} title={t('admin.edit')} onClick={(e) => { e.stopPropagation(); openEditor(s); }} />}
              {canWrite && <Menu label={t('admin.actions')} items={[
                { label: t('admin.check_source'), icon: <Radar />, onSelect: () => act.current.checkSource(s) },
                ...(!vod ? [{ label: t('admin.replace_source_menu'), icon: <Antenna />, onSelect: () => act.current.setReplaceOf(s) }] : []),
                ...(isStaff && s.enabled ? [{ label: t('admin.fp_short'), icon: <Fingerprint />, onSelect: () => act.current.setFpOf(s) }] : []),
                ...(vod
                  ? [s.delivery.direct
                    ? { label: t('admin.vod_set_proxy'), icon: <Zap />, onSelect: () => act.current.direct(s, false) }
                    : { label: t('admin.vod_set_direct'), icon: <ExternalLink />, onSelect: () => act.current.direct(s, true) }]
                  : []),
                'separator' as const,
                { label: t('admin.copy_slug'), icon: <Copy />, onSelect: () => act.current.copyText(s.stream_slug) },
                ...(isStaff ? [{ label: t('admin.copy_source_url'), icon: <Link2 />, onSelect: () => act.current.copyText(s.source_url) }] : []),
                'separator' as const,
                { label: t('admin.delete'), icon: <Trash2 />, danger: true, onSelect: () => act.current.remove(s) },
              ]} />}
            </div>
          );
        },
      },
    ];
    return cols.filter((c): c is Column<Stream> => !!c).map((c) => (dense || c.key === 'actions' ? c : { ...c, className: cn(c.className, 'px-3!') }));
  }, [t, lang, kind, dense, narrow, live, health.data, statusOf, catNames, providerName, serverName, canWrite, isStaff, ctlBusy, openEditor, engineSources, v2]);

  const visibleCats = (cats.data ?? []).filter((c) => c.category_type === kind);
  const count = (f: StateFilter) => (f === 'all' ? summary.total : f === 'online' ? summary.online + summary.starting : f === 'ready' ? all.filter((s) => statusOf(s) === 'ready').length : f === 'down' ? summary.down : f === 'problems' ? summary.problems : f === 'stopped' ? summary.stopped : summary.disabled);
  const filtered = !!(q || state !== 'all' || vodKind !== 'all' || catFilter || provFilter || issue);
  const chip = (f: StateFilter) => () => setParam({ state: state === f ? null : f });
  if (legacy) return <Navigate to={`/channels/${legacy}`} replace />;
  return (
    <>
      <PageHeader
        title={t(kind === 'vod' ? 'admin.nav_vod_streams' : 'admin.nav_streams')}
        description={t(kind === 'vod' ? 'admin.vod_streams_sub' : 'admin.streams_sub')}
        actions={<>
          <RefreshButton keys={['streams', 'stats', 'stream-health', 'categories']} />
          {canWrite && <>
          {kind === 'live' && <Button icon={<Images />} onClick={() => setAssigningLogos(true)}>{t('admin.logos_auto_assign')}</Button>}
          <Button icon={<Download />} onClick={() => nav('/import')}>{t('admin.import_m3u')}</Button>
          <Button variant="primary" icon={<Plus />} onClick={() => nav(`/channels/new${kind === 'vod' ? '?type=vod' : ''}`)}>{t(kind === 'vod' ? 'admin.new_vod_stream' : 'admin.new_stream')}</Button>
          </>}
        </>}
      />
      {kind === 'live' && noServer.size > 0 && issue !== 'no_server' && (
        <Alert tone="danger" className="mb-5" title={t('admin.ns_title', { n: noServer.size })}
          action={<Button size="sm" onClick={() => setParam({ issue: 'no_server' })}>{t('admin.ns_show')}</Button>}>{t('admin.ns_desc')}</Alert>
      )}
      {kind === 'live' && issue === 'no_server' && noServer.size > 0 && <Alert tone="info" className="mb-5">{t('admin.ns_bulk_hint')}</Alert>}
      <Card>
        {/* Summary strip: clickable counters (toggle the status filter). */}
        <div className="flex flex-wrap items-stretch gap-1.5 border-b border-border px-3 py-2">
          <Chip label={t('admin.streams_kpi_total')} value={summary.total} active={state === 'all'} onClick={chip('all')} />
          <Chip label={t('admin.online')} value={summary.online} sub={summary.online > 0 ? t('admin.streams_kpi_watched', { n: summary.watched }) : undefined} tone="success" active={state === 'online'} onClick={chip('online')} />
          {summary.starting > 0 && <Chip label={t('admin.ctl_starting')} value={summary.starting} active={state === 'starting'} onClick={chip('starting')} />}
          <Chip label={t('admin.st_down')} value={summary.down} tone={summary.down > 0 ? 'danger' : undefined} active={state === 'down'} onClick={chip('down')} />
          <Chip label={t('admin.st_problems')} value={summary.problems} tone={summary.problems > 0 ? 'warning' : undefined} active={state === 'problems'} onClick={chip('problems')} />
          {summary.stopped > 0 && <Chip label={t('admin.st_stopped')} value={summary.stopped} active={state === 'stopped'} onClick={chip('stopped')} />}
          <Chip label={t('admin.disabled_flag')} value={summary.disabled} active={state === 'disabled'} onClick={chip('disabled')} />
          <span className="hidden w-px bg-border sm:block" />
          <Chip label={t('admin.col_viewers')} value={summary.viewers} active={sortParam === 'viewers:desc'} title={t('admin.streams_kpi_viewers_hint')}
            onClick={() => setParam({ sort: sortParam === 'viewers:desc' ? null : 'viewers:desc' })} />
          {kind === 'live' && <Chip label={t('admin.streams_kpi_ingest')} value={fmtKbps(summary.kbps)} active={sortParam === 'bitrate:desc'} title={t('admin.streams_kpi_ingest_hint')}
            onClick={() => setParam({ sort: sortParam === 'bitrate:desc' ? null : 'bitrate:desc' })} />}
        </div>
        <Toolbar>
          {kind === 'vod' && (
            <Segmented<VODFilter> value={vodKind} onChange={(v) => setParam({ vod: v })} size="sm" options={[
              { value: 'all', label: t('admin.filter_all'), count: all.length },
              { value: 'movies', label: t('admin.nav_movies'), count: all.length - episodes },
              { value: 'series', label: t('admin.nav_series'), count: episodes },
            ]} />
          )}
          <Segmented<StateFilter> value={state === 'starting' ? 'online' : state} onChange={(v) => setParam({ state: v })} size="sm" options={[
            { value: 'all', label: t('admin.filter_all'), count: count('all') },
            { value: 'online', label: t('admin.online'), count: count('online') },
            { value: 'ready', label: t('admin.st_ready'), count: count('ready') },
            { value: 'down', label: t('admin.st_down'), count: count('down') },
            { value: 'problems', label: t('admin.st_problems'), count: count('problems') },
            ...(kind === 'live' ? [{ value: 'stopped' as const, label: t('admin.st_stopped'), count: count('stopped') }] : []),
            { value: 'disabled', label: t('admin.disabled_flag'), count: count('disabled') },
          ]} />
          <Select value={catFilter} onChange={(e) => setParam({ cat: Number(e.target.value) })} aria-label={t('admin.col_category')} className="w-full sm:w-44">
            <option value={0}>{t('admin.all_categories')}</option>
            {visibleCats.map((c) => <option key={c.id} value={c.id}>{c.name} ({c.stream_count})</option>)}
          </Select>
          {(providers.data ?? []).length > 0 && (
            <Select value={provFilter} onChange={(e) => setParam({ prov: Number(e.target.value) })} aria-label={t('admin.col_provider')} className="w-full sm:w-40">
              <option value={0}>{t('admin.all_providers')}</option>
              <option value={-1}>{t('admin.own_sources')}</option>
              {(providers.data ?? []).map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
            </Select>
          )}
          {kind === 'live' && (
            <Select value={issue} onChange={(e) => setParam({ issue: e.target.value })} aria-label={t('admin.issue_filter')} className="w-full sm:w-40">
              <option value="">{t('admin.issue_filter')}</option>
              <option value="any">{t('admin.issue_any')}</option>
              <option value="failing">{t('admin.issue_failing')}</option>
              <option value="no_epg">{t('admin.issue_no_epg')}</option>
              <option value="no_server">{t('admin.issue_no_server_f', { n: noServer.size })}</option>
            </Select>
          )}
          <div className="flex-1" />
          <div ref={searchBox} className="relative w-full sm:w-60" onKeyDown={(e) => { if (e.key === 'Escape' && q) { e.preventDefault(); setQ(''); } }}>
            <SearchInput value={q} onChange={setQ} placeholder={t('admin.search_streams')} className="sm:w-full" />
            {!q && <span className="pointer-events-none absolute top-1/2 right-2.5 hidden -translate-y-1/2 sm:block"><Kbd>/</Kbd></span>}
          </div>
          <ColumnsMenu columns={columns.filter((c) => c.key !== 'actions')} hidden={hidden} onToggle={toggleColumn} onReset={resetColumns} />
          <Segmented<'compact' | 'comfortable'> value={density} onChange={setDensity} size="sm" options={[
            { value: 'compact', label: <span title={t('admin.density_compact')} className="inline-flex"><Rows4 className="size-4" /><span className="sr-only">{t('admin.density_compact')}</span></span> },
            { value: 'comfortable', label: <span title={t('admin.density_comfortable')} className="inline-flex"><Rows3 className="size-4" /><span className="sr-only">{t('admin.density_comfortable')}</span></span> },
          ]} />
          <Select value={pageSize} onChange={(e) => setPageSize(Number(e.target.value))} aria-label={t('admin.rows_per_page')} className="w-28">
            {PAGE_SIZES.map((n) => <option key={n} value={n}>{n} / {t('admin.page_short')}</option>)}
          </Select>
        </Toolbar>
        <DataTable
          selection={canWrite ? rowSelection : undefined}
          rows={streams.data ? rows : undefined}
          columns={columns}
          hiddenKeys={hidden}
          dense={dense}
          pageSize={pageSize}
          stickyHeader
          sort={sort}
          onSortChange={setSort}
          rowKey={(s) => s.id}
          loading={streams.isLoading}
          onRowClick={canWrite ? openEditor : undefined}
          empty={
            filtered
              ? <EmptyState title={t('admin.no_results')} action={<Button size="sm" onClick={() => { setQInput(''); setParams(new URLSearchParams(), { replace: true }); }}>{t('admin.filter_reset')}</Button>} />
              : kind === 'vod'
                ? <EmptyState icon={<Film />} title={t('admin.empty_vod_streams')} description={t('admin.empty_vod_streams_desc')}
                    action={canWrite && <Button variant="primary" icon={<Download />} onClick={() => nav('/import')}>{t('admin.import_m3u')}</Button>} />
                : <EmptyState icon={<Tv />} title={t('admin.empty_streams')} description={t('admin.streams_sub')}
                    action={canWrite && <Button variant="primary" icon={<Download />} onClick={() => nav('/import')}>{t('admin.import_m3u')}</Button>} />
          }
        />
      </Card>
      {assigningLogos && <AutoAssignLogosDrawer onClose={() => setAssigningLogos(false)} />}
      {preview && <PreviewDrawer stream={preview} onClose={() => setPreview(null)} />}
      {canWrite && <BulkActions kind="streams" vod={kind === 'vod'} ids={selectedIds} onClear={clearSelection} selection={selection} />}
      {viewersOf && <StreamViewers stream={viewersOf} onClose={() => setViewersOf(null)} />}
      {fpOf && <FingerprintModal stream={{ id: fpOf.id, name: fpOf.name }} onClose={() => setFpOf(null)} />}
      {replaceOf && <ProviderStreamPicker channelName={replaceOf.name} providerId={replaceOf.provider_id ?? 0} slot="main" inUse={[replaceOf.source_url]} backupsFull
        onUseSource={(url, providerId) => replaceSource.mutate({ s: replaceOf, url, providerId })} onAddBackup={() => {}} onClose={() => setReplaceOf(null)} />}
    </>
  );
}

/** One counter of the summary strip; clicking it filters the list (again: back to all). */
function Chip({ label, value, sub, tone, active, title, onClick }: {
  label: string; value: ReactNode; sub?: string; tone?: 'success' | 'warning' | 'danger'; active: boolean; title?: string; onClick: () => void;
}) {
  return (
    <button type="button" onClick={onClick} aria-pressed={active} title={title}
      className={cn('flex min-w-16 flex-col items-start rounded-md border px-2.5 py-1 text-left transition-colors',
        active ? 'border-primary/50 bg-primary-soft/60' : 'border-transparent hover:border-border hover:bg-surface-2')}>
      <span className="text-[10px] font-semibold tracking-wide text-muted uppercase">{label}</span>
      <span className="flex items-baseline gap-1.5">
        <span className={cn('text-[15px] leading-5 font-semibold tabular', tone === 'danger' ? 'text-danger' : tone === 'warning' ? 'text-warning' : tone === 'success' ? 'text-success' : 'text-text')}>{value}</span>
        {sub && <span className="text-[11px] text-muted">{sub}</span>}
      </span>
    </button>
  );
}

/** "Columns" popover: a checkbox per column (the choice is kept in this browser). */
function ColumnsMenu({ columns, hidden, onToggle, onReset }: { columns: Column<Stream>[]; hidden: Set<string>; onToggle: (k: string) => void; onReset: () => void }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => { if (!box.current?.contains(e.target as Node)) setOpen(false); };
    const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') setOpen(false); };
    document.addEventListener('mousedown', onDown);
    document.addEventListener('keydown', onKey);
    return () => { document.removeEventListener('mousedown', onDown); document.removeEventListener('keydown', onKey); };
  }, [open]);
  const n = columns.filter((c) => hidden.has(c.key)).length;
  return (
    <div ref={box} className="relative">
      <Button size="sm" variant="ghost" icon={<SlidersHorizontal />} aria-expanded={open} aria-haspopup="true" onClick={() => setOpen((o) => !o)} title={t('admin.columns')}>
        <span className="hidden md:inline">{t('admin.columns')}</span>{n > 0 && <span className="tabular text-xs text-muted">−{n}</span>}
      </Button>
      {open && (
        <div role="group" aria-label={t('admin.columns')} className="animate-pop absolute right-0 z-30 mt-1 w-52 rounded-lg border border-border bg-surface p-2 shadow-pop">
          <div className="space-y-1.5 px-1 py-1">
            {columns.map((c) => <Checkbox key={c.key} checked={!hidden.has(c.key)} onChange={() => onToggle(c.key)} label={<span className="text-[13px]">{c.title ?? c.key}</span>} />)}
          </div>
          <div className="mt-1 border-t border-border pt-1">
            <button type="button" onClick={onReset} className="w-full rounded-md px-2 py-1 text-left text-[13px] text-text-2 hover:bg-surface-3">{t('admin.columns_reset')}</button>
          </div>
        </div>
      )}
    </div>
  );
}

/** Quality problems as icons (nothing when the picture is fine); the tooltip explains. */
function QualityIcons({ f }: { f: QualityFlags }) {
  const { t } = useI18n();
  if (!f.frozen && !f.noAudio && !f.loops && !f.lowBitrate) return null;
  return (
    <span className="inline-flex items-center gap-1">
      {f.frozen && <span className="text-danger" title={`${t('admin.st_frozen')} – ${t('admin.st_frozen_hint')}`}><Snowflake className="size-4" /></span>}
      {f.noAudio && <span className="text-warning" title={`${t('admin.st_no_audio')} – ${t('admin.st_no_audio_hint')}`}><VolumeX className="size-4" /></span>}
      {f.loops > 0 && <span className="text-warning" title={`${t('admin.st_looping', { n: f.loops })} – ${t('admin.st_looping_hint')}`}><Repeat className="size-4" /></span>}
      {f.lowBitrate && <span className="text-muted" title={`${t('admin.st_low_bitrate')} – ${t('admin.st_low_bitrate_hint')}`}><Gauge className="size-4" /></span>}
    </span>
  );
}

/**
 * One status per channel. Running: online with its uptime (dropouts only when there
 * were some). Stopped: ready (with when it last worked) or a problem with its source;
 * a channel with catch-up that does not run is down. `compact`: one line, the reason as
 * short muted text and the tooltip; otherwise the reason on a second line.
 */
function StatusCell({ s, status, live, health, names, compact, onRestart, restarting }: {
  s: Stream; status: Status; live?: ChannelState; health?: HealthData; names?: Map<number, string>; compact?: boolean;
  /** Team only: "Down" offers a restart inline. */
  onRestart?: () => void; restarting?: boolean;
}) {
  const { t, lang } = useI18n();
  const h = health?.records.get(s.id);
  // why it did not start (since it last worked), per server – newest first
  const startFails = status === 'online' || status === 'starting' || status === 'stopped' || status === 'disabled' ? [] : failedStarts(health, s.id);
  const why = startFails.length ? `${startText(startFails[0], t, names, true)} · ${fmtRelative(startFails[0].at, lang)}` : '';
  const whyAll = startFails.map((a) => startText(a, t, names)).join('\n');
  const lastError = status !== 'online' && h?.last_error && !whyAll.includes(h.last_error) ? h.last_error : '';
  const fails = health?.recent.get(s.id) ?? 0;
  const dropouts = fails > 0 && health ? <Badge tone={fails >= health.threshold ? 'warning' : 'neutral'}>{t('admin.st_dropouts', { n: fails, h: health.hours })}</Badge> : null;
  // compact: the reason only on wide screens (it is in the tooltip anyway)
  const sub = (text: ReactNode) => <span className={cn('text-[11px] text-muted', compact && 'hidden max-w-40 truncate 2xl:inline')}>{text}</span>;
  const wrap = (badge: ReactNode, line?: ReactNode, tip?: string) => (
    <span className={cn('flex min-w-0', compact ? 'flex-row items-center gap-1.5' : 'flex-col items-start gap-0.5')} title={[tip, whyAll, lastError].filter(Boolean).join('\n') || undefined}>
      <span className="flex items-center gap-1.5 whitespace-nowrap">{badge}</span>
      {line}
    </span>
  );
  switch (status) {
    case 'online':
      return wrap(<><Badge tone="success" dot pulse>{t('admin.online')}</Badge>
        {live?.since && <span className="text-[11px] text-muted tabular" title={new Date(live.since).toLocaleString()}>{uptimeSince(live.since, t)}</span>}
        {live && live.source > 0 && <Badge tone="warning">{t('admin.st_backup')}</Badge>}
        {dropouts}</>);
    case 'starting':
      return wrap(<Badge tone="neutral"><LoaderCircle className="size-3 animate-spin" />{t('admin.ctl_starting')}</Badge>,
        s.archive_days > 0 && !compact ? sub(t('admin.st_starting_hint')) : undefined, t('admin.st_starting_hint'));
    case 'down':
      return wrap(<>
          <span title={why || t('admin.ctl_idle_always')}><Badge tone="danger" dot>{t('admin.st_down')}</Badge></span>
          {onRestart && (
            <button type="button" disabled={restarting} onClick={(e) => { e.stopPropagation(); onRestart(); }}
              className="inline-flex items-center gap-1 rounded px-1 text-xs font-medium text-primary underline-offset-2 hover:bg-primary-soft hover:underline disabled:opacity-50">
              <RotateCw className={cn('size-3', restarting && 'animate-spin')} />{!compact && t('admin.ctl_restart')}
            </button>
          )}
        </>,
        sub(why ? <span className="text-danger">{why}</span> : h?.fail_at ? t('admin.st_failed_ago', { when: fmtRelative(h.fail_at, lang) }) : t('admin.st_down_hint')), why ? undefined : t('admin.st_down_hint'));
    case 'problem':
      return wrap(<><Badge tone={h?.status === 'dead' ? 'danger' : 'warning'} dot>{t(h?.status === 'dead' ? 'admin.st_source_down' : 'admin.st_source_problem')}</Badge>{dropouts}</>,
        why ? sub(<span className="text-danger">{why}</span>) : h?.fail_at && sub(t('admin.st_failed_ago', { when: fmtRelative(h.fail_at, lang) })));
    case 'stopped':
      return wrap(<Badge tone="warning">{t('admin.st_stopped')}</Badge>,
        s.stopped_at && sub(t('admin.st_stopped_ago', { when: fmtRelative(s.stopped_at, lang) })), t('admin.st_stopped_hint'));
    case 'disabled':
      return wrap(<Badge tone="neutral">{t('admin.disabled_flag')}</Badge>, h?.auto_disabled && sub(t('admin.st_auto_off')));
    default: // ready: starts with the first viewer
      return wrap(<span title={t('admin.ctl_idle_on_demand')}><Badge tone="neutral" dot>{t('admin.st_ready')}</Badge></span>,
        sub(why ? <span className="text-danger">{why}</span> : h?.ok_at ? t('admin.st_worked_ago', { when: fmtRelative(h.ok_at, lang) }) : t('admin.st_not_watched')), t('admin.ctl_idle_on_demand'));
  }
}

/** Uptime of a running channel: "12 min", "3 h", "2 d". */
function uptimeSince(since: string, t: (k: string, v?: Record<string, string | number>) => string) {
  const m = Math.max(0, Math.round((Date.now() - new Date(since).getTime()) / 60000));
  if (m < 60) return t('admin.uptime_m', { n: Math.max(1, m) });
  if (m < 48 * 60) return t('admin.uptime_h', { n: Math.floor(m / 60) });
  return t('admin.uptime_d', { n: Math.floor(m / 1440) });
}
