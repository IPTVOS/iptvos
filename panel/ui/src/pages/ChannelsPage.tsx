import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Navigate, useLocation, useNavigate, useSearchParams } from 'react-router';
import { rememberList } from '../lib/backToList';
import {
  Antenna, Check, CirclePlay, Copy, Download, Eye, Film, Gauge, Images, Link2, Pencil, Plus, Radar, RefreshCcw, Repeat, Rows3, Rows4,
  Snowflake, Trash2, Tv, Fingerprint, RotateCw, Square, VolumeX, Cpu, PackageX,
} from 'lucide-react';
import { readPref, writePref } from '../lib/browserPref';
import { useI18n } from '../lib/i18n';
import { SavedViews } from '../components/SavedViews';
import { fmtDate, fmtKbps, fmtRelative, dateTime, fixed } from '../lib/format';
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
import { ChannelStatusBadge } from './ChannelStatusBadge';
import { RUN_MODES, liveTimes, type RunMode } from '../lib/runMode';
import { useRunStates } from './ChannelMode';
import { ISSUES, canRestartDown, channelStatus, hasQualityProblem, liveWaits, matchesIssue, qualityOf, sourceFailing, viewersOf, type ChannelFacts, type ChannelStatus, type QualityFlags } from '../lib/channelStatus';
import { reasonKey, type EngineReason } from '../lib/engineStatus';
import { restartLabel } from './StreamRestart';
import { useCategories, useCheckStream, useDeleteStream, useProviders, useStats, useStreams } from '../lib/queries';
import type { ChannelState, Stream } from '../lib/types';
import {
  Alert, Badge, Button, Card, ColumnsMenu, useHiddenColumns, DataTable, EmptyState, Kbd, Menu, PageHeader, RefreshButton, SearchInput, Segmented, Select, Toolbar,
  cn, useConfirm, useDeleteAction, useToast, type Column, type SortState } from '../components/ui';
import { useCopy } from '../components/useCopy';
import { AutoAssignLogosDrawer } from './LogoLibraryCard';
import { LivePictureCell, LivePictureLogo, useLivePictures, useRoomForPictures } from '../components/LivePicture';
import { ProviderStreamPicker } from './ProviderStreamPicker';

// ---- filters (all of them live in the URL: ?mode=live&state=down&cat=3&prov=2&issue=frozen&q=trt&sort=viewers:desc) ----

/** The counters of the summary strip; the VOD streams have most of them as a segmented control too. */
type StateFilter = 'all' | 'online' | 'starting' | 'ready' | 'down' | 'no_connection' | 'agent_old' | 'problems' | 'stopped' | 'disabled';
const STATES: StateFilter[] = ['all', 'online', 'starting', 'ready', 'down', 'no_connection', 'agent_old', 'problems', 'stopped', 'disabled'];
/** Live channels by their mode: the segmented control; a disabled one counts nowhere. */
type ModeFilter = 'all' | RunMode;
const MODES: ModeFilter[] = ['all', ...RUN_MODES];
/** VOD streams: films, or series episodes (by their name: the server's `episode`). */
type VODFilter = 'all' | 'movies' | 'series';
const VOD_KINDS: VODFilter[] = ['all', 'movies', 'series'];
const oneOf = <T extends string>(list: readonly T[], v: string | null, def: T): T => (list.includes(v as T) ? (v as T) : def);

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
  const pics = useLivePictures(kind === 'live'); // a still picture of each running channel (Settings › Streaming)
  const engineSources = useEngineSources(); // the 2.0 engine: the server holding each channel's source
  const [preview, setPreview] = useState<Stream | null>(null);
  const { canWrite, isStaff } = useAuth();
  const [fpOf, setFpOf] = useState<Stream | null>(null);
  const [replaceOf, setReplaceOf] = useState<Stream | null>(null);
  const [watching, setWatching] = useState<Stream | null>(null);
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
  const del = useDeleteStream();
  const checkStream = useCheckStream();
  const providers = useProviders();
  const providerName = useMemo(() => new Map((providers.data ?? []).map((p) => [p.id, p.name])), [providers.data]);
  const serverName = useMemo(() => new Map<number, string>(), []); // the stream servers' starts carry their names
  const startOutcome = useStartOutcome(serverName);

  // ---- filters in the URL (replace, no history entry per keystroke) ----
  const [params, setParams] = useSearchParams();
  const { pathname } = useLocation();
  useEffect(() => rememberList(pathname, params.toString()), [pathname, params]); // Back from a channel's page finds the list as it was
  const health_ = params.get('health'); // old dashboard links: ?health=dead etc. open the problems
  const state = oneOf(STATES, params.get('state'), health_ && health_ !== 'ok' ? 'problems' : 'all');
  const mode = kind === 'live' ? oneOf(MODES, params.get('mode'), 'all') : 'all';
  const issue = oneOf(ISSUES, params.get('issue'), '');
  // live channels without a stream server: they do not run (#188); assign them with the bulk "Servers"
  const noServerQ = useQuery({ queryKey: ['engine-no-server'], enabled: kind === 'live', refetchInterval: 30_000, retry: false,
    queryFn: () => api<{ ids: number[] }>('GET', '/api/admin/engine/channels/no-server') });
  const noServer = useMemo(() => new Set(noServerQ.data?.ids ?? []), [noServerQ.data]);
  const vodKind = kind === 'vod' ? oneOf(VOD_KINDS, params.get('vod'), 'all') : 'all';
  const catFilter = Number(params.get('cat')) || 0;
  const radioFilter = kind === 'live' ? oneOf(['', 'radio', 'tv'] as const, params.get('kind'), '') : '';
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
  const cols = useHiddenColumns(LS_COLUMNS, DEFAULT_HIDDEN);
  const [density, setDensityState] = useState<'compact' | 'comfortable'>(() => (readPref(LS_DENSITY) === 'comfortable' ? 'comfortable' : 'compact'));
  const setDensity = (d: 'compact' | 'comfortable') => { setDensityState(d); writePref(LS_DENSITY, d); };
  const dense = density === 'compact';
  const narrow = useNarrowScreen(); // phone cards have room: labels instead of icons
  const [pageSize, setPageSizeState] = useState(() => { const n = Number(readPref(LS_PAGE)); return PAGE_SIZES.includes(n) ? n : 50; });
  const setPageSize = (n: number) => { setPageSizeState(n); writePref(LS_PAGE, String(n)); };

  // While a channel is starting, the health records are polled every 5 s (stats already are).
  const [polling, setPolling] = useState(false);
  const health = useStreamHealth(0, polling ? 5000 : 60_000);
  // a live channel's state comes from the stream servers' reports (#73)
  const v2 = useEngineStates(kind === 'live').data?.channels;
  const runs = useRunStates(kind === 'live').data?.states;
  const [assigningLogos, setAssigningLogos] = useState(false);

  const catNames = useMemo(() => new Map((cats.data ?? []).map((c) => [c.id, c.name])), [cats.data]);
  const live = useMemo(() => Object.fromEntries((stats.data?.channels ?? []).map((c) => [c.id, c])) as Record<number, ChannelState>, [stats.data]);
  // Old drawer links (?edit=4, ?new=1) open the editor page.
  const legacy = params.get('edit') ?? (params.get('new') === '1' ? 'new' : null);

  const all = useMemo(() => (streams.data ?? []).filter((s) => s.stream_type === kind && !isCreated(s)), [streams.data, kind]);
  // Re-evaluate every 5 s while something is starting (the window runs out), and poll faster.
  const [tick, setTick] = useState(0);
  const facts = useCallback((s: Stream): ChannelFacts => ({
    engine: v2?.[s.id], known: !!v2 && (kind === 'vod' || !!runs), run: runs?.[s.id], live: live[s.id], health: health.data, starting: !!starting[s.id] && Date.now() - starting[s.id] < STARTING_MS,
  }), [v2, runs, kind, live, health.data, starting, tick]); // eslint-disable-line react-hooks/exhaustive-deps
  const statusOf = useCallback((s: Stream) => channelStatus(s, facts(s)), [facts]);
  const matchesState = (s: Stream, f: StateFilter) => {
    if (f === 'all') return true;
    const st = statusOf(s);
    switch (f) {
      case 'online': return st === 'online' || st === 'starting';
      case 'starting': return st === 'starting';
      case 'ready': return st === 'ready';
      case 'down': case 'no_connection': case 'agent_old': return st === f;
      case 'problems': return sourceFailing(st) || liveWaits(st) || hasQualityProblem(qualityOf(live[s.id], health.data, s.id));
      case 'stopped': return st === 'stopped';
      case 'disabled': return st === 'disabled';
    }
  };
  const matchesMode = (s: Stream, m: ModeFilter) => m === 'all' || (s.run_mode === m && (s.enabled || state === 'disabled'));
  // A Live channel the server is bringing up by itself (page load, a restart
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
      if (s.run_mode !== 'live' || !s.enabled || live[s.id]?.online) continue;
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
  const { selected, selection: rowSelection, ids: selectedIds, clear: clearSelection, select } = useSelection();
  // state of the selected channels: the bulk bar offers only what changes something
  const selection = useMemo<StreamSelection>(() => {
    const c = { enabled: 0, disabled: 0, running: 0, stopped: 0, encoders: 0 };
    for (const s of all) {
      if (!selected.has(s.id) && !selected.has(String(s.id))) continue;
      if (s.source_url.startsWith('ingest:')) c.encoders++;
      if (s.enabled) c.enabled++; else c.disabled++;
      if (statusOf(s) === 'online') c.running++; else if (s.enabled) c.stopped++;
    }
    return c;
  }, [all, selected, statusOf]);
  // Search: name, slug, source URL, EPG id, "#123" = id.
  const haystack = useMemo(() => new Map(all.map((s) => [s.id, `${s.name} ${s.stream_slug} ${s.source_url} ${s.epg_channel_id}`.toLowerCase()])), [all]);
  const rows = useMemo(() => {
    const needle = q.trim().toLowerCase();
    const idOnly = /^#\d+$/.test(needle) ? Number(needle.slice(1)) : 0;
    return all.filter((s) =>
      matchesState(s, state) && matchesMode(s, mode) &&
      (vodKind === 'all' || (vodKind === 'series') === !!s.episode) &&
      (!provFilter || (provFilter === -1 ? !s.provider_id : s.provider_id === provFilter)) &&
      (!catFilter || s.category_ids.includes(catFilter)) &&
      (!radioFilter || (radioFilter === 'radio') === !!s.radio) &&
      matchesIssue(issue, { status: statusOf(s), quality: qualityOf(live[s.id], health.data, s.id), noServer: noServer.has(s.id), noEPG: !s.epg_channel_id }) &&
      (!needle || (idOnly ? s.id === idOnly : haystack.get(s.id)!.includes(needle))));
  }, [all, q, state, mode, vodKind, provFilter, catFilter, radioFilter, issue, live, health.data, starting, tick, haystack, v2, runs, noServer]); // eslint-disable-line react-hooks/exhaustive-deps
  const episodes = useMemo(() => all.filter((s) => s.episode).length, [all]);

  // Summary strip: one pass over all channels of this kind.
  const summary = useMemo(() => {
    const c = { total: all.length, online: 0, watched: 0, starting: 0, ready: 0, down: 0, no_connection: 0, agent_old: 0, modes: { live: 0, on_demand: 0, stopped: 0 }, problems: 0, stopped: 0, disabled: 0, viewers: 0, kbps: 0 };
    for (const s of all) {
      const st = statusOf(s);
      const l = live[s.id];
      const viewers = viewersOf(facts(s));
      if (st === 'online') { c.online++; if (viewers > 0) c.watched++; c.kbps += l?.in_kbps ?? 0; }
      if (st === 'starting') c.starting++;
      if (st === 'ready' || st === 'down' || liveWaits(st)) c[st as 'ready' | 'down' | 'no_connection' | 'agent_old']++;
      if (s.enabled && s.run_mode) c.modes[s.run_mode]++;
      if (st === 'stopped') c.stopped++;
      if (st === 'disabled') c.disabled++;
      if (sourceFailing(st) || liveWaits(st) || hasQualityProblem(qualityOf(l, health.data, s.id))) c.problems++;
      c.viewers += viewers;
    }
    return c;
  }, [all, live, health.data, statusOf, facts]);

  const remove = async (s: Stream) => {
    await deleteWith({ title: t('admin.delete_stream_title', { name: s.name }), description: t('admin.confirm_delete_stream', { name: s.name }), action: () => del.mutateAsync(s.id) });
  };
  const stopStream = async (st: Stream) => {
    const n = viewersOf(facts(st));
    if (n > 0 && !(await confirm({ title: t('admin.ctl_stop_title', { name: st.name }), description: t(st.run_mode === 'live' ? 'admin.ctl_stop_desc_always' : 'admin.ctl_stop_desc', { n }),
      confirmLabel: t('admin.ctl_stop'), cancelLabel: t('admin.cancel'), danger: true }))) return;
    control.mutate({ s: st, action: 'stop' });
  };
  const restartStream = async (st: Stream) => {
    const n = viewersOf(facts(st));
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
      const parts = [r.video && (r.width ? `${r.video} ${r.width}×${r.height}` : r.video), r.audio?.join('+'), r.bitrate_kbps && `${fixed(r.bitrate_kbps / 1000, 1)} Mbit/s`].filter(Boolean);
      if (r.running) toast(`${s.name}: ${t('admin.health_ok')} · ${t('admin.check_running')}`, 'success');
      else toast((r.ok ? `${s.name}: ${t('admin.health_ok')}${parts.length ? ' · ' + parts.join(' · ') : ''}` : `${s.name}: ${t('admin.health_dead')} · ${r.error}`), r.ok ? 'success' : 'error');
    } catch (e) { toast((e as Error).message, 'error'); }
    qc.invalidateQueries({ queryKey: ['stream-health'] });
  };
  const copyText = useCopy();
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
  const act = useRef({ remove, stopStream, restartStream, checkSource, copyText, setPreview, setFpOf, setWatching, setReplaceOf, start: (s: Stream) => control.mutate({ s, action: 'start' }) });
  act.current = { remove, stopStream, restartStream, checkSource, copyText, setPreview, setFpOf, setWatching, setReplaceOf, start: (s: Stream) => control.mutate({ s, action: 'start' }) };
  const openEditor = useCallback((s: Stream) => nav(`/channels/${s.id}`), [nav]);

  // without room for the picture column the picture stands in the logo's place
  const { box: tableBox, room } = useRoomForPictures(`${density}|${[...cols.hidden].sort().join()}`);
  const inName = kind === 'live' && pics.on !== false && !room && !cols.hidden.has('picture');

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
            {inName ? <LivePictureLogo id={s.id} shot={pics.pictures?.[s.id]} adult={s.is_adult} logo={<Logo url={s.logo_url} size={dense ? 24 : 28} />} /> : <Logo url={s.logo_url} size={dense ? 24 : 28} />}
            <div className="min-w-0">
              <div className="flex items-center gap-1.5">
                <span className="max-w-44 truncate font-medium text-text lg:max-w-52 2xl:max-w-80">{s.name}</span>
                {s.is_adult && <Badge tone="danger" className="px-1.5 py-0 text-[10px]">18+</Badge>}
                {s.radio && <Badge className="px-1.5 py-0 text-[10px]">{t('admin.radio_badge')}</Badge>}
                {s.name_sync && !!s.provider_id && <span title={t('admin.title_sync_on_hint')} className="text-violet"><RefreshCcw className="size-3" /></span>}
              </div>
              {!dense && <code className="block truncate text-xs text-muted">{s.stream_slug}</code>}
            </div>
          </div>
        ),
      },
      !vod && pics.on !== false && {
        key: 'picture', header: t('admin.col_picture'), title: t('admin.col_picture'), width: 'w-28',
        cell: (s) => <LivePictureCell id={s.id} shot={pics.pictures?.[s.id]} adult={s.is_adult} phone={narrow} />,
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
        key: 'source', header: t('admin.col_source_server'), title: t('admin.col_source_server'), hideBelow: '2xl',
        sortValue: (s) => engineSources.get(s.id) ?? '',
        cell: (s) => (engineSources.get(s.id) ? <span className="block max-w-28 truncate text-text-2">{engineSources.get(s.id)}</span> : muted),
      },
      {
        key: 'state', header: t('admin.col_status'), title: t('admin.col_status'),
        sortValue: (s) => ['down', 'agent_old', 'no_connection', 'problem', 'starting', 'online', 'ready', 'stopped', 'disabled'].indexOf(statusOf(s)),
        cell: (s) => <StatusCell s={s} status={statusOf(s)} reason={reasonKey(v2?.[s.id]?.reason ?? (runs?.[s.id]?.reason as EngineReason | undefined))} live={live[s.id]} health={health.data} names={serverName} compact={dense && !narrow}
          onRestart={isStaff && canRestartDown(v2?.[s.id]) ? () => act.current.restartStream(s) : undefined} restarting={ctlBusy[s.id] === 'restart'} />,
      },
      !vod && {
        key: 'quality', header: t('admin.col_quality'), title: t('admin.col_quality'), hideBelow: 'sm', width: 'w-14',
        sortValue: (s) => { const f = qualityOf(live[s.id], health.data, s.id); return (f.frozen ? 16 : 0) + (f.noAudio ? 8 : 0) + (f.loops > 0 ? 4 : 0) + (f.input ? 2 : 0) + (f.lowBitrate ? 1 : 0); },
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
        key: 'viewers', header: t('admin.col_viewers'), title: t('admin.col_viewers'), align: 'right', sortValue: (s) => viewersOf(facts(s)),
        cell: (s) => viewersOf(facts(s)) > 0
          ? <button type="button" className="rounded px-1.5 py-0.5 font-medium text-primary tabular underline-offset-2 hover:bg-primary-soft hover:underline" title={t('admin.viewers_show')}
              onClick={(e) => { e.stopPropagation(); act.current.setWatching(s); }}>{viewersOf(facts(s))}</button>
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
        cell: (s) => <span className="text-text-2 tabular" title={dateTime(s.created_at)}>{fmtDate(s.created_at, lang)}</span>,
      },
      {
        key: 'actions', header: <span className="sr-only">{t('admin.actions')}</span>, title: t('admin.actions'), align: 'right', sticky: 'right', className: cn('w-px', !dense && 'px-3!'),
        cell: (s) => {
          const running = statusOf(s) === 'online';
          // Stop while it runs or should (Live); a stopped channel offers Start
          const canStop = !s.stopped_at && (running || s.run_mode === 'live');
          // one that is on demand is not started for good: Test plays it briefly (#523)
          const test = s.run_mode === 'on_demand';
          return (
            <div className={cn('flex items-center justify-end gap-0.5', dense && '[&_button]:h-7 [&_button]:w-7')}>
              {/* one click each: start / stop, restart (running or recorded), preview, edit */}
              {isStaff && s.enabled && (canStop
                ? <Button size="icon-sm" variant="ghost" icon={<Square />} aria-label={t('admin.ctl_stop')} title={t('admin.ctl_stop')} onClick={(e) => { e.stopPropagation(); act.current.stopStream(s); }} />
                : <Button size="icon-sm" variant="ghost" className="text-success" icon={<CirclePlay />} aria-label={t(test ? 'admin.ctl_test' : 'admin.ctl_start')} title={t(test ? 'admin.ctl_test_hint' : 'admin.ctl_start')}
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
  }, [t, lang, kind, dense, narrow, live, health.data, statusOf, facts, catNames, providerName, serverName, canWrite, isStaff, ctlBusy, openEditor, engineSources, v2, runs, pics.on, pics.pictures, inName]);

  const hiddenKeys = useMemo(() => (room ? cols.hidden : new Set([...cols.hidden, 'picture'])), [room, cols.hidden]);

  const visibleCats = (cats.data ?? []).filter((c) => c.category_type === kind);
  const count = (f: StateFilter) => (f === 'all' ? summary.total : f === 'online' ? summary.online + summary.starting : f === 'ready' ? summary.ready : f === 'down' ? summary.down : f === 'problems' ? summary.problems : f === 'stopped' ? summary.stopped : summary.disabled);
  const filtered = !!(q || state !== 'all' || mode !== 'all' || vodKind !== 'all' || catFilter || provFilter || radioFilter || issue);
  const anyRadio = useMemo(() => kind === 'live' && all.some((s) => s.radio), [all, kind]);
  const chip = (f: StateFilter) => () => setParam({ state: state === f ? null : f });
  if (legacy) return <Navigate to={`/channels/${legacy}`} replace />;
  return (
    <>
      <PageHeader
        title={t(kind === 'vod' ? 'admin.nav_vod_streams' : 'admin.nav_streams')}
        description={t(kind === 'vod' ? 'admin.vod_streams_sub' : 'admin.streams_sub')}
        actions={<>
          <RefreshButton keys={['streams', 'stats', 'stream-health', 'categories', 'run-states']} />
          {canWrite && <>
          {kind === 'live' && <Button icon={<Images />} onClick={() => setAssigningLogos(true)}>{t('admin.logos_auto_assign')}</Button>}
          <Button icon={<Download />} onClick={() => nav('/import')}>{t('admin.import_m3u')}</Button>
          <Button variant="primary" icon={<Plus />} onClick={() => nav(`/channels/new${kind === 'vod' ? '?type=vod' : ''}`)}>{t(kind === 'vod' ? 'admin.new_vod_stream' : 'admin.new_stream')}</Button>
          </>}
        </>}
      />
      {kind === 'live' && stats.data?.stream_server_up === false && all.length > 0 && (
        <Alert tone="danger" className="mb-5" title={t('admin.no_stream_server')}
          action={isStaff && <Button size="sm" onClick={() => nav('/servers')}>{t('admin.nav_servers')}</Button>}>{t('admin.no_stream_server_desc')}</Alert>
      )}
      {kind === 'live' && noServer.size > 0 && issue !== 'no_server' && (
        <Alert tone="danger" className="mb-5" title={t('admin.ns_title', { n: noServer.size })}
          action={<Button size="sm" onClick={() => setParam({ issue: 'no_server' })}>{t('admin.ns_show')}</Button>}>{t('admin.ns_desc')}</Alert>
      )}
      {kind === 'live' && issue === 'no_server' && noServer.size > 0 && <Alert tone="info" className="mb-5">{t('admin.ns_bulk_hint')}</Alert>}
      <Card>
        {/* Summary strip: clickable counters (toggle the status filter). */}
        <div className="flex flex-wrap items-stretch gap-1.5 border-b border-border px-3 py-2">
          <Chip label={t('admin.streams_kpi_total')} value={summary.total} active={state === 'all'} onClick={chip('all')} />
          <Chip label={t(kind === 'vod' ? 'admin.online' : 'admin.ch2_running')} value={summary.online} sub={summary.online > 0 ? t('admin.streams_kpi_watched', { n: summary.watched }) : undefined} tone="success" active={state === 'online'} onClick={chip('online')} />
          {summary.starting > 0 && <Chip label={t('admin.ctl_starting')} value={summary.starting} active={state === 'starting'} onClick={chip('starting')} />}
          {kind === 'live' && <Chip label={t('admin.rm_idle')} value={summary.ready} title={t('admin.ctl_idle_on_demand')} active={state === 'ready'} onClick={chip('ready')} />}
          <Chip label={t('admin.st_down')} value={summary.down} tone={summary.down > 0 ? 'danger' : undefined} active={state === 'down'} onClick={chip('down')} />
          {summary.no_connection > 0 && <Chip label={t('admin.rm_no_connection')} value={summary.no_connection} tone="warning" title={t('admin.rm_no_connection_hint')} active={state === 'no_connection'} onClick={chip('no_connection')} />}
          {summary.agent_old > 0 && <Chip label={t('admin.rm_agent_old')} value={summary.agent_old} tone="warning" title={t('admin.rm_agent_old_hint')} active={state === 'agent_old'} onClick={chip('agent_old')} />}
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
          {kind === 'live' ? <Segmented<ModeFilter> value={mode} onChange={(v) => setParam({ mode: v })} size="sm" options={[
            { value: 'all', label: t('admin.filter_all'), count: all.length },
            ...RUN_MODES.map((m) => ({ value: m, label: t(`admin.rm_${m}`), count: summary.modes[m] })),
          ]} /> : <Segmented<StateFilter> value={state === 'starting' ? 'online' : state} onChange={(v) => setParam({ state: v })} size="sm" options={[
            { value: 'all', label: t('admin.filter_all'), count: count('all') },
            { value: 'online', label: t('admin.online'), count: count('online') },
            { value: 'ready', label: t('admin.st_ready'), count: count('ready') },
            { value: 'down', label: t('admin.st_down'), count: count('down') },
            { value: 'problems', label: t('admin.st_problems'), count: count('problems') },
            { value: 'disabled', label: t('admin.disabled_flag'), count: count('disabled') },
          ]} />}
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
          {(anyRadio || radioFilter) && (
            <Select value={radioFilter} onChange={(e) => setParam({ kind: e.target.value })} aria-label={t('admin.radio_filter')} className="w-full sm:w-36">
              <option value="">{t('admin.radio_filter')}</option>
              <option value="tv">{t('admin.radio_filter_tv')}</option>
              <option value="radio">{t('admin.radio_filter_radio')}</option>
            </Select>
          )}
          {kind === 'live' && (
            <Select value={issue} onChange={(e) => setParam({ issue: e.target.value })} aria-label={t('admin.issue_filter')} className="w-full sm:w-40">
              <option value="">{t('admin.issue_filter')}</option>
              <option value="any">{t('admin.issue_any')}</option>
              <option value="frozen">{t('admin.st_frozen')}</option>
              <option value="no_audio">{t('admin.st_no_audio')}</option>
              <option value="looping">{t('admin.issue_looping')}</option>
              <option value="damaged_input">{t('admin.st_input_damaged')}</option>
              <option value="low_bitrate">{t('admin.st_low_bitrate')}</option>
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
          <SavedViews area={kind === 'vod' ? 'vod' : 'channels'} />
          <ColumnsMenu columns={columns} state={cols} />
          <Segmented<'compact' | 'comfortable'> value={density} onChange={setDensity} size="sm" options={[
            { value: 'compact', label: <span title={t('admin.density_compact')} className="inline-flex"><Rows4 className="size-4" /><span className="sr-only">{t('admin.density_compact')}</span></span> },
            { value: 'comfortable', label: <span title={t('admin.density_comfortable')} className="inline-flex"><Rows3 className="size-4" /><span className="sr-only">{t('admin.density_comfortable')}</span></span> },
          ]} />
          <Select value={pageSize} onChange={(e) => setPageSize(Number(e.target.value))} aria-label={t('admin.rows_per_page')} className="w-28">
            {PAGE_SIZES.map((n) => <option key={n} value={n}>{n} / {t('admin.page_short')}</option>)}
          </Select>
        </Toolbar>
        <div ref={tableBox}><DataTable
          selection={canWrite ? rowSelection : undefined}
          rows={streams.data ? rows : undefined}
          columns={columns}
          hiddenKeys={hiddenKeys}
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
        /></div>
      </Card>
      {assigningLogos && <AutoAssignLogosDrawer onClose={() => setAssigningLogos(false)} />}
      {preview && <PreviewDrawer stream={preview} onClose={() => setPreview(null)} />}
      {canWrite && <BulkActions kind="streams" vod={kind === 'vod'} ids={selectedIds} onClear={clearSelection} onSelect={select} selection={selection} />}
      {watching && <StreamViewers stream={watching} onClose={() => setWatching(null)} />}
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

/** Quality problems as icons (nothing when the picture is fine); the tooltip explains. */
function QualityIcons({ f }: { f: QualityFlags }) {
  const { t } = useI18n();
  if (!f.frozen && !f.noAudio && !f.loops && !f.lowBitrate && !f.slow && !f.input) return null;
  return (
    <span className="inline-flex items-center gap-1">
      {f.frozen && <span className="text-danger" title={`${t('admin.st_frozen')} – ${t('admin.st_frozen_hint')}`}><Snowflake className="size-4" /></span>}
      {f.noAudio && <span className="text-warning" title={`${t('admin.st_no_audio')} – ${t('admin.st_no_audio_hint')}`}><VolumeX className="size-4" /></span>}
      {f.loops > 0 && <span className="text-warning" title={`${t('admin.st_looping', { n: f.loops })} – ${t('admin.st_looping_hint')}`}><Repeat className="size-4" /></span>}
      {f.slow && <span className="text-danger" title={`${t('admin.st_transcode_slow')} – ${t('admin.st_transcode_slow_hint')}`}><Cpu className="size-4" /></span>}
      {f.input && <span className="text-warning" title={`${t('admin.st_input_damaged')} – ${t('admin.st_input_damaged_hint', { s: f.input.seconds })} ${t('admin.ed_input_counts', { ...f.input })}`}><PackageX className="size-4" /></span>}
      {f.lowBitrate && <span className="text-muted" title={`${t('admin.st_low_bitrate')} – ${t('admin.st_low_bitrate_hint')}`}><Gauge className="size-4" /></span>}
    </span>
  );
}

/**
 * One status per channel. Running: online with its uptime (dropouts only when there
 * were some). Stopped: ready (with when it last worked) or a problem with its source;
 * a Live channel that does not run is down, or says what it waits for. `compact`: one line, the reason as
 * short muted text and the tooltip; otherwise the reason on a second line.
 */
function StatusCell({ s, status, reason, live, health, names, compact, onRestart, restarting }: {
  s: Stream; status: ChannelStatus; reason: string; live?: ChannelState; health?: HealthData; names?: Map<number, string>; compact?: boolean;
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
  const drops = fails > 0 && health ? t('admin.st_dropouts', { n: fails, h: health.hours }) : '';
  const dropouts = drops && health && (
    <span title={drops}><Badge tone={fails >= health.threshold ? 'warning' : 'neutral'}>
      {compact ? <><span className="2xl:hidden">{fails}×</span><span className="hidden 2xl:inline">{drops}</span></> : drops}
    </Badge></span>
  );
  // compact: the reason only on wide screens (it is in the tooltip anyway)
  const sub = (text: ReactNode) => <span className={cn('text-[11px] text-muted', compact && 'hidden max-w-40 truncate 2xl:inline')}>{text}</span>;
  const wrap = (badge: ReactNode, line?: ReactNode, tip?: string) => (
    <span className={cn('flex min-w-0', compact ? 'flex-row items-center gap-1.5' : 'flex-col items-start gap-0.5')} title={[tip, whyAll, lastError].filter(Boolean).join('\n') || undefined}>
      <span className="flex items-center gap-1.5 whitespace-nowrap">{badge}</span>
      {line}
    </span>
  );
  const badge = <ChannelStatusBadge s={s} status={status} dead={h?.status === 'dead'} />;
  switch (status) {
    case 'online':
      return wrap(<>{badge}
        {live?.since && <span className="text-[11px] text-muted tabular" title={dateTime(live.since)}>{uptimeSince(live.since, t)}</span>}
        {live && live.source > 0 && <Badge tone="warning">{t('admin.st_backup')}</Badge>}
        {dropouts}</>);
    case 'starting':
      return wrap(badge,
        s.run_mode === 'live' && !compact ? sub(t('admin.st_starting_hint')) : undefined, t('admin.st_starting_hint'));
    case 'down':
      return wrap(<>
          {badge}
          {onRestart && (
            <button type="button" disabled={restarting} onClick={(e) => { e.stopPropagation(); onRestart(); }}
              className="inline-flex items-center gap-1 rounded px-1 text-xs font-medium text-primary underline-offset-2 hover:bg-primary-soft hover:underline disabled:opacity-50">
              <RotateCw className={cn('size-3', restarting && 'animate-spin')} />{!compact && t('admin.ctl_restart')}
            </button>
          )}
        </>,
        // the servers' reason now, else the last start's; a Live channel no server runs has neither
        sub(reason ? <span className="text-danger">{t(reason)}</span> : why ? <span className="text-danger">{why}</span> : h?.fail_at ? t('admin.st_failed_ago', { when: fmtRelative(h.fail_at, lang) }) : t('admin.st_down_hint')),
        reason ? t(reason) : why ? undefined : t('admin.ctl_idle_always'));
    case 'no_connection': case 'agent_old':
      return wrap(badge);
    case 'problem':
      return wrap(<>{badge}{dropouts}</>,
        why ? sub(<span className="text-danger">{why}</span>) : h?.fail_at && sub(t('admin.st_failed_ago', { when: fmtRelative(h.fail_at, lang) })));
    case 'stopped':
      return wrap(badge,
        s.stopped_at && sub(t('admin.st_stopped_ago', { when: fmtRelative(s.stopped_at, lang) })), t('admin.st_stopped_hint'));
    case 'disabled':
      return wrap(badge, h?.auto_disabled && sub(t('admin.st_auto_off')));
    default: // ready: starts with the first viewer
      return wrap(badge,
        sub(why ? <span className="text-danger">{why}</span> : h?.ok_at ? t('admin.st_worked_ago', { when: fmtRelative(h.ok_at, lang) }) : t('admin.st_not_watched')),
        s.stream_type === 'vod' ? undefined : s.run_mode === 'live' && liveTimes(s.engine_options) ? t('admin.rm_outside_times', { times: liveTimes(s.engine_options) }) : s.run_mode === 'live' ? undefined : t('admin.ctl_idle_on_demand'));
  }
}

/** Uptime of a running channel: "12 min", "3 h", "2 d". */
function uptimeSince(since: string, t: (k: string, v?: Record<string, string | number>) => string) {
  const m = Math.max(0, Math.round((Date.now() - new Date(since).getTime()) / 60000));
  if (m < 60) return t('admin.uptime_m', { n: Math.max(1, m) });
  if (m < 48 * 60) return t('admin.uptime_h', { n: Math.floor(m / 60) });
  return t('admin.uptime_d', { n: Math.floor(m / 1440) });
}
