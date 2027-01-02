import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { Link, useNavigate, useParams } from 'react-router';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import {
  Activity, Antenna, CalendarClock, CalendarPlus, Pencil, ArrowDown, ArrowLeft, ArrowUp, ArrowUpToLine, ChevronDown, ChevronLeft, ChevronRight, CircleAlert,
  CircleCheck, Copy, Film, Fingerprint, Gauge, History, Image, ImageOff, Images, Info, Monitor, Play, Plus, Radar, Radio, RotateCw, Server, Square,
  Trash2, Video, Volume2, X,
} from 'lucide-react';
import { FingerprintModal } from './Fingerprint';
import { LivePictureCard } from '../components/LivePicture';
import { api } from '../lib/api';
import { oneAtATime } from '../lib/once';
import { createOnce, type CreatedChannel } from '../lib/createOnce';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { useBackToList } from '../lib/backToList';
import { copyText } from '../lib/clipboard';
import { fmtBytes, fmtDate, fmtKbps, fmtRelative, fixed } from '../lib/format';
import {
  useBouquets, useCategories, useCheckStream, useDeleteStream, useProviders, useSaveStream, useSetStreamBouquets, useSetStreamSources, useStats, useStreamBouquets, useStreamChecks, useStreamLive, useStreams, useStreamSources, usePlayout,
  type StreamInput,
} from '../lib/queries';
import type { ChannelOptions, ProbeResult, RestartSchedule, Stream, StreamDelivery, StreamLive } from '../lib/types';
import { DEFAULT_CHANNEL_OPTIONS } from '../lib/types';
import { ARCHIVE_DAYS, ChannelAdvanced, KeepTimes, recordable } from './ChannelAdvanced';
import { ChannelPushes } from './ChannelPushes';
import { ChannelIngest, ingestProtocol } from './ChannelIngest';
import {
  Alert, Badge, Button, buttonClass, InfoTip, Card, CardBody, CardHeader, EmptyState, Field, Input, NumberInput, MultiSelect, Segmented, Select, Skeleton, Switch, Textarea, cn,
  useConfirm, useDeleteAction, useToast, type MultiOption, FormBar, useLeaveGuard, PageTopBar,
} from '../components/ui';
import { Logo, isCreated } from './ChannelsPage';
import { LogoPicker } from './LogoPicker';
import { ProviderStreamPicker, type PickerSlot } from './ProviderStreamPicker';
import { EPGPanel } from './EPGPicker';
import { NowPlaying, fmtDur } from './playout/PlayoutPage';
import { useStreamHealth } from '../lib/queries';
import { LiveRows, PreviewDrawer, codecLabel, codecName } from './StreamPreview';
import { ChannelStatusBadge } from './ChannelStatusBadge';
import { useEngineStates } from './EngineDashboard';
import { ModeCards, useRunStates } from './ChannelMode';
import { modeOf, withMode, type RunMode } from '../lib/runMode';
import { channelStatus, downReason, qualityOf, viewersOf, type ChannelFacts } from '../lib/channelStatus';
import { probeError, reasonKey, type EngineReason } from '../lib/engineStatus';
import { StartHistory, failedStarts, startReason, startServer, useStartOutcome, type ControlResult } from './StartReasons';
import { NameHistory } from './TitleSync';
import { normalizeRestart } from './StreamRestart';
import { ChannelStreams, newestTracks } from './ChannelStreams';
import { ChannelEngineServers, type ServersHandle } from './ChannelEngineServers';
import { ServerPicker, usePickableServers } from './ServerPicker';
import { foldIn, headersFor, playsOn, type SourceHeaders, type SourceRow } from '../lib/channelForm';
import { KeepProgramme } from './KeepProgramme';
import { QualitiesStatus } from './ChannelQualities';
import { EncoderBadge } from './ServerTranscoding';
import { MinuteDelayFields, RecordServer2, maxDelay, saveChannelDelay, useChannelDelay, type ChannelDelay } from './ChannelMinuteDelay';

export const slugify = (s: string) =>
  s.toLowerCase().normalize('NFKD').replace(/[̀-ͯ]/g, '').replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 64);

interface Form {
  name: string;
  slug: string;
  source: string;
  type: 'live' | 'vod';
  categoryIds: number[];
  logo: string;
  epg: string;
  epgOffset: number; // guide shift in minutes
  epgLanguage: string; // the guide language ('' = the category's)
  radio: boolean; // a radio station (live channels)
  sort: number;
  enabled: boolean;
  providerId: number;
  notes: string;
  bouquetIds: number[]; // bouquets containing the channel directly
  backups: SourceRow[]; // failover sources in order
  hlsMax: number; // the main source's highest HLS variant in kbit/s (0 = the highest)
  archiveDays: number; // catch-up, 0 = off
  delivery: StreamDelivery; // own output formats and buffer
  headers: { ua: string; referer: string; extra: string }; // request headers ("Name: value" per line in extra)
  nameSync: boolean; // the name follows the provider
  restart: RestartSchedule; // automatic restarts
  delay: ChannelDelay | null; // Minute Delay (2.0 engine); null: no 2.0 engine
  opts: ChannelOptions; // the channel settings of plan §8 (Advanced, #102); keep_running: Live
  stopped: boolean; // the mode Stopped (the mode before is in opts)
}

/** Extra request headers as text, one "Name: value" per line. */
const headerLines = (h?: Record<string, string>) => Object.entries(h ?? {}).sort(([a], [b]) => a.localeCompare(b)).map(([k, v]) => `${k}: ${v}`).join('\n');
/** Every line is "Name: value" and no name comes twice (names are case-insensitive). */
const headerLinesOk = (text: string) => {
  const seen = new Set<string>();
  for (const line of text.split('\n')) {
    if (!line.trim()) continue;
    const i = line.indexOf(':');
    const name = i > 0 ? line.slice(0, i).trim().toLowerCase() : '';
    if (!name || seen.has(name)) return false;
    seen.add(name);
  }
  return true;
};
/** Lines of "Name: value" as headers (a line without a colon or name is left out; the server checks the rest). */
const parseHeaderLines = (text: string) => {
  const out: Record<string, string> = {};
  for (const line of text.split('\n')) {
    const i = line.indexOf(':');
    if (i > 0 && line.slice(0, i).trim()) out[line.slice(0, i).trim()] = line.slice(i + 1).trim();
  }
  return out;
};

/** An HLS playlist by its URL (the field for the variant's bandwidth shows on such rows). */
const isHLSURL = (u: string) => /^https?:\/\/[^?#]*\.m3u8([?#]|$)/i.test(u.trim());
/** A DASH manifest by its URL (the same field picks its video quality). */
const isDASHURL = (u: string) => /^https?:\/\/[^?#]*\.mpd([?#]|$)/i.test(u.trim());
/** bits/s from the API ↔ kbit/s in the form. */
const toKbps = (bps?: number | null) => (bps ? Math.round(bps / 1000) : 0);

const fromStream = (s?: Stream, defType: 'live' | 'vod' = 'live'): Form => ({
  name: s?.name ?? '', slug: s?.stream_slug ?? '', source: s?.source_url ?? '', type: s?.stream_type ?? defType,
  categoryIds: s?.category_ids ?? [], logo: s?.logo_url ?? '', epg: s?.epg_channel_id ?? '', epgOffset: s?.epg_offset ?? 0, epgLanguage: s?.epg_language ?? '', radio: !!s?.radio, sort: s?.sort_order ?? 0,
  enabled: s?.enabled ?? true, providerId: s?.provider_id ?? 0, notes: s?.notes ?? '', bouquetIds: [], backups: [], hlsMax: toKbps(s?.source_hls_max_bandwidth), archiveDays: s?.archive_days ?? 0,
  delivery: s?.delivery ?? {},
  headers: { ua: s?.source_user_agent ?? '', referer: s?.source_referer ?? '', extra: headerLines(s?.source_headers) }, nameSync: s?.name_sync ?? false, restart: normalizeRestart(s?.restart_schedule),
  delay: null,
  opts: { ...DEFAULT_CHANNEL_OPTIONS, ...(s?.engine_options ?? {}) }, stopped: !!s?.stopped_at,
});

const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);
/** The main source's kind: an address the servers fetch, or the operator's own encoder over SRT or RTMP. */
type SourceKind = 'url' | 'srt' | 'rtmp';

const URL_RE = /^(https?|rtsps?|rtmps?|srt|udp|rtp):\/\/\S+$/i;
const STARTING_MS = 60_000;
const isMac = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform);

type SectionKey = 'sources' | 'details' | 'servers' | 'encoding' | 'advanced' | 'epg' | 'catchup' | 'logo';

/** Channel editor on its own page: /channels/new and /channels/:id. */
export function ChannelEditPage() {
  const { id: idParam } = useParams();
  const isNew = idParam === 'new';
  const id = isNew ? null : Number(idParam);
  const { t } = useI18n();
  const streams = useStreams();
  const stream = id ? streams.data?.find((s) => s.id === id) : undefined;

  if (!isNew && streams.isLoading) return <Skeleton className="h-96" />;
  if (!isNew && streams.isLoadingError) {
    return <EmptyState title={streams.error.message} action={<Link to="/channels" className="text-sm font-medium text-primary hover:underline">{t('admin.nav_streams')}</Link>} />;
  }
  if (!isNew && !stream) {
    return <EmptyState title={t('admin.not_found_channel')} action={<Link to="/channels" className="text-sm font-medium text-primary hover:underline">{t('admin.nav_streams')}</Link>} />;
  }
  return <Editor key={stream?.id ?? 'new'} stream={stream} siblings={streams.data ?? []} />;
}

function Editor({ stream, siblings }: { stream?: Stream; siblings: Stream[] }) {
  const { t, lang } = useI18n();
  const { canWrite, isStaff, can } = useAuth();
  const nav = useNavigate();
  const toast = useToast();
  const confirm = useConfirm();
  const deleteWith = useDeleteAction();
  const qc = useQueryClient();
  const edit = !!stream;
  const cats = useCategories();
  const providers = useProviders();
  const stats = useStats();
  const bouquets = useStreamBouquets(stream?.id ?? null);
  const save = useSaveStream();
  const saveBouquets = useSetStreamBouquets();
  const sources = useStreamSources(stream?.id ?? null);
  const checks = useStreamChecks(stream?.id ?? null);
  const saveSources = useSetStreamSources();
  const health = useStreamHealth(0, 60_000);
  const del = useDeleteStream();
  const check = useCheckStream();

  // New streams take the type of the list they were created from (?type=vod).
  const [initial, setInitial] = useState<Form>(() => fromStream(stream, new URLSearchParams(location.search).get('type') === 'vod' ? 'vod' : 'live'));
  const [f, setF] = useState<Form>(initial);
  const [slugTouched, setSlugTouched] = useState(edit);
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [rowErrors, setRowErrors] = useState<number[]>([]); // indexes of rows with an invalid URL
  const [formError, setFormError] = useState<string | null>(null);
  const [picking, setPicking] = useState(false);
  const [picker, setPicker] = useState<PickerSlot | null>(null); // provider streams picker: main source, a backup slot or a new backup
  const [more, setMore] = useState<boolean | null>(null); // Details › More: slug, type, sort order, notes (open on a new channel)
  const set = <K extends keyof Form>(k: K, v: Form[K]) => setF((s) => ({ ...s, [k]: v }));

  // What arrives separately, first or again (a refetch): into the snapshot, and into the fields nobody edited.
  const loaded = useRef(initial);
  loaded.current = initial;
  const arrive = useCallback((part: Partial<Form>) => {
    const was = loaded.current;
    setF((s) => foldIn(s, was, part));
    setInitial((s) => ({ ...s, ...part }));
  }, []);

  // Start, Stop and Restart above the form change the mode too
  useEffect(() => { if (stream) arrive({ stopped: !!stream.stopped_at }); }, [!!stream?.stopped_at, arrive]); // eslint-disable-line react-hooks/exhaustive-deps

  useEffect(() => { // direct bouquet memberships
    if (bouquets.data) arrive({ bouquetIds: bouquets.data.filter((b) => b.direct).map((b) => b.id) });
  }, [bouquets.data, arrive]);

  // The Minute Delay (2.0 engine) arrives separately too.
  const delay = useChannelDelay(stream?.id ?? null);
  useEffect(() => {
    if (!delay) return;
    arrive({ delay: { minute_delay: delay.minute_delay, delay_fallback: delay.delay_fallback } });
  }, [delay, arrive]);

  useEffect(() => {
    if (sources.data) arrive({ backups: sources.data.map((s) => ({ url: s.source_url, providerId: s.provider_id ?? 0, hlsMax: toKbps(s.hls_max_bandwidth) })) });
  }, [sources.data, arrive]);

  // ---- the sources table: row 0 = main source, rows 1…n = backups ----
  const isPlayout = f.source.startsWith('playout:');
  // the operator's own encoder sends the main source (ChannelIngest)
  const isIngest = ingestProtocol(f.source) !== null;
  const playoutCh = usePlayout(isPlayout && stream ? stream.id : null).data?.channel;
  const rows = useMemo<SourceRow[]>(() => [{ url: f.source, providerId: f.providerId, hlsMax: f.hlsMax }, ...f.backups], [f.source, f.providerId, f.hlsMax, f.backups]);
  const setRows = (list: SourceRow[]) => setF((s) => ({ ...s, source: list[0]?.url ?? '', providerId: list[0]?.providerId ?? 0, hlsMax: list[0]?.hlsMax ?? 0, backups: list.slice(1) }));
  // The user agent, referer and extra headers are the main source's: another row that takes its place brings its
  // own (from its playlist entry, or from when it was the main source), never the old one's.
  const headersOf = useRef(new Map<string, SourceHeaders>());
  const newMain = (url: string, known?: Partial<SourceHeaders>) => {
    const u = url.trim(), old = f.source.trim();
    if (u === old) return;
    if (old) headersOf.current.set(old, f.headers);
    set('headers', headersFor(u, { url: old, headers: f.headers }, known ?? headersOf.current.get(u)));
  };
  const orderRows = (list: SourceRow[]) => { newMain(list[0].url); setRows(list); };
  // the main source's kind: an address the servers fetch, or the operator's own encoder
  const setKind = (kind: SourceKind) => {
    const url = kind === 'url' ? '' : `ingest:${kind}`;
    newMain(url);
    setF((s) => ({ ...s, source: url, providerId: 0, hlsMax: 0 }));
  };
  const setRow = (i: number, patch: Partial<SourceRow>) => setRows(rows.map((r, j) => (j === i ? { ...r, ...patch } : r)));
  const moveRow = (i: number, d: number) => {
    const l = [...rows];
    [l[i], l[i + d]] = [l[i + d], l[i]];
    orderRows(l);
  };
  // Make primary: the row moves to the top, the old main source becomes the first backup.
  const makePrimary = (i: number) => orderRows([rows[i], ...rows.filter((_, j) => j !== i)]);
  const removeRow = (i: number) => orderRows(rows.length === 1 ? [{ url: '', providerId: 0, hlsMax: 0 }] : rows.filter((_, j) => j !== i));
  const addRow = () => rows.length < 11 && setRows([...rows, { url: '', providerId: f.providerId, hlsMax: 0 }]);
  // Picks from the provider catalogs only change the form; Save persists them.
  const pickSource = (url: string, providerId: number, headers: Partial<SourceHeaders>) => {
    if (typeof picker === 'number') setF((s) => ({ ...s, backups: s.backups.map((b, j) => (j === picker ? { ...b, url, providerId } : b)) }));
    else { newMain(url, headers); setF((s) => ({ ...s, source: url, providerId })); }
  };
  const pickBackup = (url: string, providerId: number) => setF((s) => (
    s.backups.length >= 10 || s.backups.some((b) => b.url.trim() === url) || s.source.trim() === url ? s : { ...s, backups: [...s.backups, { url, providerId, hlsMax: 0 }] }
  ));

  // the Servers card keeps its own state; the one Save stores it with the channel (#149)
  const serversRef = useRef<ServersHandle | null>(null);
  const [serversDirty, setServersDirty] = useState(false);
  // a new live channel's stream servers (#188: no channel without one)
  const [newServers, setNewServers] = useState<number[]>([]);
  const [serversMissing, setServersMissing] = useState(false);
  const pickable = usePickableServers();
  const [serversSaving, setServersSaving] = useState(false);
  const formDirty = !same(f, initial);
  const dirty = formDirty || serversDirty;
  const leave = useLeaveGuard(dirty);

  // ---- live state, status, scans ----
  const live = stats.data?.channels.find((c) => c.id === stream?.id);
  const liveData = useStreamLive(stream?.id ?? null, !!live?.online);
  const tracks = live?.online ? newestTracks(liveData.data?.streams) : undefined;
  const [previewOpen, setPreviewOpen] = useState(false);
  const [fpOpen, setFpOpen] = useState(false);
  const [startingAt, setStartingAt] = useState(0);
  const [, setTick] = useState(0);
  useEffect(() => {
    if (!startingAt) return;
    const id = setInterval(() => setTick((n) => n + 1), 5000);
    return () => clearInterval(id);
  }, [startingAt]);
  const healthRec = stream ? health.data?.records.get(stream.id) : undefined;
  const engine = useEngineStates(stream?.stream_type === 'live').data?.channels;
  const runs = useRunStates(stream?.stream_type === 'live').data?.states;
  const facts: ChannelFacts = { engine: stream && engine?.[stream.id], known: !!engine && !!runs, run: stream && runs?.[stream.id], live, health: health.data, starting: !!startingAt && Date.now() - startingAt < STARTING_MS };
  const status = stream ? channelStatus(stream, facts) : 'ready';
  const viewers = viewersOf(facts);
  const downWhy = status === 'down' ? reasonKey(downReason(facts) as EngineReason) : '';
  const quality = qualityOf(live, health.data, stream?.id);

  const serverNames = useMemo(() => new Map<number, string>(), []); // the stream servers' starts and tracks carry their names
  const startOutcome = useStartOutcome(serverNames);
  // why it did not start since it last worked, per server (newest first)
  const fails = stream && status !== 'online' && status !== 'starting' && status !== 'stopped' && status !== 'disabled' ? failedStarts(health.data, stream.id) : [];
  // Start / restart wait for the start to finish (at most 30 s) and say how it went.
  const control = useMutation({
    mutationFn: (action: 'start' | 'stop' | 'restart') => api<ControlResult>('POST', `/api/admin/streams/${stream!.id}/control`, { action, wait: action !== 'stop' }),
    onMutate: (action) => {
      if (action === 'stop') return;
      setStartingAt(Date.now());
      toast(t(`admin.ctl_done_${action}`, { name: stream!.name }));
      for (const ms of [1500, 5000, 12000]) setTimeout(() => qc.invalidateQueries({ queryKey: ['stats'] }), ms);
    },
    onSuccess: (r, action) => {
      qc.invalidateQueries({ queryKey: ['streams'] }); // stopped_at
      if (action === 'stop') {
        toast(t('admin.ctl_done_stop', { name: stream!.name, n: r?.disconnected ?? 0 }));
        for (const ms of [1500, 5000, 12000]) setTimeout(() => qc.invalidateQueries({ queryKey: ['stats'] }), ms);
        return;
      }
      startOutcome(stream!.name, r);
      if (r.start && !r.start.ok) setStartingAt(0); // "Down" with the reason at once
      qc.invalidateQueries({ queryKey: ['stream-health'] });
      qc.invalidateQueries({ queryKey: ['stream-starts', stream!.id] });
      qc.invalidateQueries({ queryKey: ['stats'] });
    },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  const stopStream = async () => {
    const n = viewers;
    if (n > 0 && !(await confirm({ title: t('admin.ctl_stop_title', { name: stream!.name }), description: t(stream!.run_mode === 'live' ? 'admin.ctl_stop_desc_always' : 'admin.ctl_stop_desc', { n }),
      confirmLabel: t('admin.ctl_stop'), cancelLabel: t('admin.cancel'), danger: true }))) return;
    control.mutate('stop');
  };
  const restartStream = async () => {
    const n = viewers;
    if (n > 0 && !(await confirm({ title: t('admin.ctl_restart_title', { name: stream!.name }), description: t('admin.ctl_restart_desc', { n }),
      confirmLabel: t('admin.ctl_restart'), cancelLabel: t('admin.cancel'), danger: true }))) return;
    control.mutate('restart');
  };

  // Scan results by URL: the stored probes first, a fresh scan replaces them right away.
  const [results, setResults] = useState<Record<string, ProbeResult>>({});
  const [scanningUrl, setScanningUrl] = useState<string | null>(null);
  const [scanAllState, setScanAllState] = useState<{ n: number; total: number } | null>(null);
  const resultOf = (url: string): ProbeResult | undefined => {
    const u = url.trim();
    return results[u] ?? checks.data?.[u] ?? sources.data?.find((s) => s.source_url === u)?.check ?? undefined;
  };
  // Only stored sources can be scanned (the server never probes arbitrary URLs through a channel).
  const savedUrls = useMemo(() => new Set([initial.source.trim(), ...initial.backups.map((b) => b.url.trim())].filter(Boolean)), [initial.source, initial.backups]);
  const scannable = (r: SourceRow) => edit && !isPlayout && !ingestProtocol(r.url) && savedUrls.has(r.url.trim());
  const scanOne = async (url: string) => {
    const u = url.trim();
    setScanningUrl(u);
    try {
      const r = await check.mutateAsync({ id: stream!.id, url: u }) as ProbeResult & { running?: boolean };
      setResults((m) => ({ ...m, [u]: r.running ? { ...r, ok: true, latency_ms: 0, checked_at: new Date().toISOString() } : r }));
    } catch (e) {
      setResults((m) => ({ ...m, [u]: { ok: false, error: (e as Error).message, latency_ms: 0, checked_at: new Date().toISOString() } }));
    } finally { setScanningUrl(null); }
  };
  const scanAll = async () => {
    const list = rows.filter(scannable);
    for (let i = 0; i < list.length; i++) {
      setScanAllState({ n: i + 1, total: list.length });
      await scanOne(list[i].url);
    }
    setScanAllState(null);
  };
  const anyResult = rows.some((r) => resultOf(r.url));
  // Working first, then by resolution and bitrate; the best row becomes the main source.
  const sortByQuality = () => {
    const score = (r: SourceRow) => { const p = resultOf(r.url); return !p ? -2 : !p.ok ? -1 : (p.height ?? 0) * 1e6 + (p.bitrate_kbps ?? 0); };
    const sorted = (isIngest ? rows.slice(1) : rows).map((r, i) => ({ r, i, s: score(r) })).sort((a, b) => b.s - a.s || a.i - b.i).map((x) => x.r);
    orderRows(isIngest ? [rows[0], ...sorted] : sorted); // an own encoder stays the main source
  };

  const provider = providers.data?.find((p) => p.id === f.providerId);
  const typeCats = useMemo(() => (cats.data ?? []).filter((c) => c.category_type === f.type)
    .sort((a, b) => a.sort_order - b.sort_order || a.name.localeCompare(b.name)), [cats.data, f.type]);
  const prefixOf = (n: string) => (n.includes('|') ? n.split('|')[0].trim() : t('admin.other'));
  // Grouped by prefix ("DE | SPORT" -> DE) so the dropdown shows headings.
  const categoryOptions = useMemo<MultiOption[]>(() => typeCats
    .map((c) => ({ id: c.id, label: c.name, group: prefixOf(c.name), hint: c.stream_count }))
    .sort((a, b) => a.group.localeCompare(b.group)), [typeCats]); // eslint-disable-line react-hooks/exhaustive-deps
  const allBouquets = useBouquets();
  const bouquetOptions = useMemo<MultiOption[]>(() => {
    if (bouquets.data) {
      return bouquets.data.map((b) => ({
        id: b.id, label: b.name, locked: b.via.length > 0,
        lockedHint: t('admin.via_category', { names: b.via.join(', ') }),
      }));
    }
    return (allBouquets.data ?? []).map((b) => ({ id: b.id, label: b.name, hint: b.channel_count }));
  }, [bouquets.data, allBouquets.data, t]);

  const changeType = (v: 'live' | 'vod') => {
    // Categories are typed; keep only the ones matching the new type.
    setF((s) => ({ ...s, type: v, categoryIds: s.categoryIds.filter((cid) => cats.data?.find((c) => c.id === cid)?.category_type === v) }));
  };

  // the mode: what is Live for its catch-up or for a platform it is sent to cannot be on demand
  const held = f.archiveDays > 0 && recordable(f.opts) ? 'catchup' : stream?.run_held === 'push' ? 'push' : undefined;
  const mode = modeOf({ stopped: f.stopped, opts: f.opts, held: !!held });
  const chooseMode = (m: RunMode) => setF((s) => ({ ...s, ...withMode({ stopped: s.stopped, opts: s.opts, held: !!held }, m) }));

  const jump = (k: SectionKey) => document.getElementById(`sec-${k}`)?.scrollIntoView({ behavior: 'smooth', block: 'start' });

  const one = useRef(oneAtATime());
  const created = useRef<CreatedChannel | null>(null); // a new channel whose later step failed: the next Save goes on with it
  const submit = () => one.current(async () => {
    const errs: Record<string, string> = {};
    if (!f.name.trim()) errs.name = t('admin.required');
    if (!edit && !/^[a-zA-Z0-9_-]{1,64}$/.test(f.slug)) errs.slug = t('admin.f_slug_hint');
    if (!f.source.trim()) errs.source = t('admin.required');
    const bad = f.backups.map((b, i) => (URL_RE.test(b.url.trim()) ? -1 : i + 1)).filter((i) => i >= 0);
    if (bad.length) errs.backups = t('admin.backup_invalid');
    if (f.type === 'live' && !headerLinesOk(f.headers.extra)) errs.headers = t('admin.source_headers_invalid');
    if (!f.source.trim()) bad.unshift(0);
    setErrors(errs);
    setRowErrors(bad);
    setFormError(null);
    if (Object.keys(errs).length) {
      if (errs.slug) setMore(true);
      jump(errs.name || errs.slug ? 'details' : 'sources');
      return;
    }
    if (f.type === 'live' && mode === 'live' && f.opts.keep_from && f.opts.keep_from === f.opts.keep_to) { jump('details'); return; } // the field says it
    const needServers = !edit && f.type === 'live' && !isPlayout && !!pickable && pickable.length > 0 && newServers.length === 0;
    setServersMissing(needServers);
    if (needServers) { jump('servers'); return; }

    // what restarts the running channel on the 2.0 servers: a change of the source it plays, one of its
    // stream settings with Restart on edit (not the SID, recording, the restart time); ask when viewers watch
    const streamOpts = (o: ChannelOptions) => ({ ...o, custom_sid: '', allow_recording: true, auto_restart: false, auto_restart_time: '', restart_on_edit: false, keep_running: false, keep_from: '', keep_to: '' });
    const sourcesOf = (x: Form) => [{ url: x.source, providerId: x.providerId, hlsMax: x.hlsMax }, ...x.backups];
    const direct = f.opts.direct_source || f.opts.direct_stream;
    const restarts = !playsOn(sourcesOf(initial), sourcesOf(f), live?.source ?? 0, direct) ||
      (f.opts.restart_on_edit && !same(streamOpts(f.opts), streamOpts(initial.opts)));
    const watching = live?.online ? live.viewers : 0;
    if (edit && restarts && watching > 0 && !(await confirm({
      title: t('admin.adv_restart_confirm_title', { name: stream!.name }), description: t('admin.adv_restart_confirm_desc', { n: watching }),
      confirmLabel: t('admin.adv_restart_confirm'), cancelLabel: t('admin.cancel'), danger: true }))) return;

    if (edit && f.stopped && !initial.stopped && viewers > 0 && !(await confirm({ title: t('admin.ctl_stop_title', { name: stream!.name }), description: t('admin.ctl_stop_desc', { n: viewers }),
      confirmLabel: t('admin.ctl_stop'), cancelLabel: t('admin.cancel'), danger: true }))) return;

    // an own encoder sends to the channel's source server: another one is another address for it
    if (edit && isIngest && ingestProtocol(initial.source) && serversRef.current?.homeChanged() && !(await confirm({
      title: t('admin.ingest_move_title'), description: t('admin.ingest_move_desc'), confirmLabel: t('admin.save'), cancelLabel: t('admin.cancel') }))) return;

    const body: StreamInput = {
      name: f.name.trim(), source_url: f.source.trim(), stream_type: f.type, category_ids: f.categoryIds,
      logo_url: f.logo.trim(), epg_channel_id: f.epg.trim(), sort_order: f.sort, provider_id: f.providerId, notes: f.notes, archive_days: f.archiveDays,
    };
    if (f.type === 'live' && (f.radio !== initial.radio || !edit)) body.radio = f.radio;
    if (f.type === 'live' && (f.stopped !== initial.stopped || f.opts.keep_running !== initial.opts.keep_running) && !(mode === 'on_demand' && held)) body.run_mode = mode;
    if (!same(f.delivery, initial.delivery)) body.delivery = f.delivery;
    if (f.nameSync !== initial.nameSync) body.name_sync = f.nameSync;
    if (f.type === 'live' && !same(f.restart, initial.restart)) body.restart_schedule = f.restart;
    const encBody: StreamInput = { epg_offset: f.epgOffset, epg_language: f.epgLanguage };
    const encChanged = f.epgOffset !== initial.epgOffset || f.epgLanguage !== initial.epgLanguage;
    if (!same(f.headers, initial.headers)) Object.assign(encBody, { source_user_agent: f.headers.ua.trim(), source_referer: f.headers.referer.trim(), source_headers: parseHeaderLines(f.headers.extra) });
    if (f.hlsMax !== initial.hlsMax) encBody.source_hls_max_bandwidth = f.hlsMax * 1000;
    if (f.type === 'live' && !same(f.opts, initial.opts)) encBody.engine_options = { ...f.opts, custom_sid: f.opts.custom_sid.trim() };
    const afterChanged = encChanged || !same(f.headers, initial.headers) || f.hlsMax !== initial.hlsMax || encBody.engine_options !== undefined;
    const backups = f.backups.map((b) => ({ source_url: b.url.trim(), provider_id: b.providerId || null, hls_max_bandwidth: b.hlsMax ? b.hlsMax * 1000 : null }));
    const backupsChanged = !same(f.backups, initial.backups);
    if (edit) {
      body.enabled = f.enabled;
      if (afterChanged) Object.assign(body, encBody);
      if (backupsChanged) body.backup_sources = backups; // in one step with the main source: a row that moved is never missing
    }
    else {
      body.stream_slug = f.slug;
      if (f.type === 'live' && newServers.length > 0) body.server_ids = newServers;
    }
    try {
      let savedId = stream?.id ?? 0;
      if (!edit || formDirty) {
        // a new channel that is stored already takes the whole form: a field may be back at its default
        const whole = { ...body, stream_slug: undefined, server_ids: undefined, delivery: f.delivery, name_sync: f.nameSync, ...(f.type === 'live' && { restart_schedule: f.restart }) };
        const { saved, resumed } = edit ? { saved: await save.mutateAsync({ id: stream!.id, body }), resumed: false }
          : await createOnce(created, { slug: f.slug, type: f.type, servers: f.type === 'live' ? newServers : [] }, {
            create: () => save.mutateAsync({ body }), change: (id) => save.mutateAsync({ id, body: whole }), remove: (id) => del.mutateAsync(id) });
        savedId = saved.id;
        if (resumed) Object.assign(encBody, { source_user_agent: f.headers.ua.trim(), source_referer: f.headers.referer.trim(), source_headers: parseHeaderLines(f.headers.extra),
          source_hls_max_bandwidth: f.hlsMax * 1000, ...(f.type === 'live' && { engine_options: { ...f.opts, custom_sid: f.opts.custom_sid.trim() } }) });
        if (!edit && (afterChanged || resumed)) await save.mutateAsync({ id: saved.id, body: encBody }); // creation takes no encoding fields / headers
        if (resumed || !same(f.bouquetIds, initial.bouquetIds)) await saveBouquets.mutateAsync({ id: saved.id, bouquetIds: f.bouquetIds });
        if (!edit && (backupsChanged || resumed)) await saveSources.mutateAsync({ id: saved.id, sources: backups });
        // last, after the catch-up days (the delay must be shorter): also when fewer days cut it
        if (f.delay && f.archiveDays > 0 && (!same(f.delay, initial.delay) || f.delay.minute_delay > maxDelay(f.archiveDays))) {
          try {
            await saveChannelDelay(saved.id, { ...f.delay, minute_delay: Math.min(f.delay.minute_delay, maxDelay(f.archiveDays)) });
            await qc.invalidateQueries({ queryKey: ['engine-channel-delay', saved.id] });
          } catch (e) { setFormError(t('admin.delay_not_saved', { error: (e as Error).message })); return; }
        }
      }
      // the Servers card's changes go with the one Save (#149), after the channel
      if (edit && serversDirty) {
        setServersSaving(true);
        try { await serversRef.current?.save(); } catch (e) {
          if (formDirty) setInitial(f); // the channel itself is stored
          setFormError((e as Error).message);
          return;
        } finally { setServersSaving(false); }
      }
      toast(t('admin.saved'));
      if (!edit) leave(() => nav(`/channels/${savedId}`, { replace: true }));
      else { setInitial(f); leave(backToList); } // saved: back to the list
    } catch (e) { setFormError((e as Error).message); }
  });
  const submitRef = useRef(submit);
  submitRef.current = submit;
  // Cmd/Ctrl+S saves.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's') { e.preventDefault(); if (canWrite) submitRef.current(); }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [canWrite]);

  // The list this stream belongs to: live streams, VOD streams or created (24/7) channels.
  const listPath = stream?.source_url.startsWith('playout:') ? '/playout' : f.type === 'vod' ? '/vod-streams' : '/channels';
  const listLabel = listPath === '/playout' ? 'admin.nav_playout' : listPath === '/vod-streams' ? 'admin.nav_vod_streams' : 'admin.nav_streams';
  const backToList = useBackToList(listPath, edit);
  const busy = save.isPending || saveBouquets.isPending || saveSources.isPending || serversSaving;

  const remove = async () => {
    if (!stream) return;
    if (await deleteWith({ title: t('admin.delete_stream_title', { name: stream.name }), description: t('admin.confirm_delete_stream', { name: stream.name }), action: () => del.mutateAsync(stream.id) })) leave(() => nav(listPath));
  };

  // Previous / next channel in the order of the list this one belongs to.
  const list = useMemo(() => (stream ? siblings.filter((s) => s.stream_type === stream.stream_type && isCreated(s) === isCreated(stream)) : []), [siblings, stream]);
  const pos = stream ? list.findIndex((s) => s.id === stream.id) : -1;
  const prev = pos > 0 ? list[pos - 1] : undefined;
  const next = pos >= 0 && pos < list.length - 1 ? list[pos + 1] : undefined;
  const goTo = (s: Stream) => nav(`/channels/${s.id}`);

  const moreOpen = more ?? !edit;
  const sections: { key: SectionKey; label: string }[] = [
    { key: 'details', label: t('admin.ed_details') },
    { key: 'sources', label: isPlayout ? t('admin.playout_programme') : t('admin.ed_sources') },
    ...(f.type === 'live' && !isPlayout ? [{ key: 'servers' as SectionKey, label: t('admin.ed_servers') }] : []),
    // a 24/7 channel's guide is its programme (made from it): no EPG to pick
    ...(isPlayout ? [] : [{ key: 'epg' as SectionKey, label: t('admin.nav_epg') }]),
    ...(f.type === 'live' && !isPlayout ? [{ key: 'catchup' as SectionKey, label: t('admin.ed_catchup') }] : []),
    ...(f.type === 'live' && !isPlayout ? [{ key: 'advanced' as SectionKey, label: t('admin.adv_title') }] : []),
    { key: 'logo', label: t('admin.ed_logo') },
  ];
  const active = useActiveSection(sections.map((s) => s.key));
  const copy = async (text: string) => toast(t((await copyText(text)) ? 'admin.copied' : 'admin.copy_failed'));
  const mainChanged = edit && f.source.trim() !== initial.source.trim();
  const canControl = edit && canWrite && isStaff && stream!.stream_type === 'live' && stream!.enabled;

  return (
    <form onSubmit={(e) => { e.preventDefault(); submit(); }}>
      {/* Sticky top bar + section jump bar (below the app header). */}
      <PageTopBar>
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2 px-4 pt-2.5 pb-2 lg:px-8">
          <Link to={listPath} className="inline-flex size-8 shrink-0 items-center justify-center rounded-md text-muted hover:bg-surface-2 hover:text-text" aria-label={t(listLabel)} title={t(listLabel)}><ArrowLeft className="size-4" /></Link>
          {edit && <Logo url={stream!.logo_url} size={32} />}
          <div className="min-w-0 flex-1 basis-40">
            <div className="flex min-w-0 items-center gap-2">
              <h1 className="truncate text-base leading-6 font-semibold text-text">{edit ? stream!.name : t('admin.new_stream')}</h1>
              {edit && <ChannelStatusBadge s={stream!} status={status} dead={healthRec?.status === 'dead'} />}
              {edit && live?.online && live.source > 0 && <Badge tone="warning">{t('admin.backup_badge', { n: live.source })}</Badge>}
            </div>
            {edit && (
              <div className="flex flex-wrap items-center gap-x-2 text-xs text-muted">
                <code>{stream!.stream_slug}</code>
                <span>{t('admin.col_id')} {stream!.id}</span>
                {live?.online && <span className="tabular">{viewers} {t('admin.col_viewers').toLowerCase()}</span>}
                {downWhy && <span className="text-danger">{t(downWhy)}</span>}
                {stream!.is_adult && <Badge tone="danger">18+</Badge>}
              </div>
            )}
          </div>
          <div className="flex flex-wrap items-center gap-1.5">
            {edit && (
              <span className="inline-flex items-center rounded-md border border-border-strong">
                <Button size="icon-sm" variant="ghost" icon={<ChevronLeft />} disabled={!prev} onClick={() => prev && goTo(prev)} aria-label={t('admin.ed_prev')} title={prev ? `${t('admin.ed_prev')}: ${prev.name}` : t('admin.ed_prev')} />
                <Button size="icon-sm" variant="ghost" icon={<ChevronRight />} disabled={!next} onClick={() => next && goTo(next)} aria-label={t('admin.ed_next')} title={next ? `${t('admin.ed_next')}: ${next.name}` : t('admin.ed_next')} />
              </span>
            )}
            {canControl && (status === 'online' || status === 'down'
              ? <Button size="sm" icon={<Square />} loading={control.isPending && control.variables === 'stop'} onClick={stopStream}>{t('admin.ctl_stop')}</Button>
              : <Button size="sm" icon={<Play />} loading={control.isPending && control.variables === 'start'} disabled={status === 'starting'} onClick={() => control.mutate('start')}
                  title={stream!.run_mode === 'on_demand' ? t('admin.ctl_test_hint') : undefined}>{t(stream!.run_mode === 'on_demand' ? 'admin.ctl_test' : 'admin.ctl_start')}</Button>)}
            {canControl && (status === 'online' || status === 'down' || stream!.run_mode === 'live') && (
              <Button size="icon-sm" icon={<RotateCw />} loading={control.isPending && control.variables === 'restart'} onClick={restartStream} aria-label={t('admin.ctl_restart')} title={t('admin.ctl_restart')} />
            )}
            {edit && stream!.stream_type === 'live' && <Button size="sm" icon={<Play />} onClick={() => setPreviewOpen(true)}>{t('admin.preview')}</Button>}
            {edit && !isPlayout && !isIngest && canWrite && (
              <Button size="sm" icon={<Radar />} loading={scanningUrl !== null && scanningUrl === f.source.trim()} disabled={mainChanged || scanningUrl !== null} onClick={() => scanOne(f.source)}
                title={mainChanged ? t('admin.save_to_check') : t('admin.check_source')}>{t('admin.check')}</Button>
            )}
            {edit && canWrite && <Button size="icon-sm" variant="danger-ghost" icon={<Trash2 />} onClick={remove} loading={del.isPending} aria-label={t('admin.delete')} title={t('admin.delete')} />}
          </div>
        </div>
        <nav aria-label={t('admin.ed_jump')} className="flex gap-1 overflow-x-auto px-4 pb-1.5 lg:px-8 [scrollbar-width:none]">
          {sections.map((s) => (
            <button key={s.key} type="button" onClick={() => jump(s.key)}
              className={cn('h-7 shrink-0 rounded-md px-2.5 text-xs font-medium whitespace-nowrap transition-colors',
                active === s.key ? 'bg-primary-soft text-primary' : 'text-muted hover:bg-surface-2 hover:text-text')}>{s.label}</button>
          ))}
        </nav>
      </PageTopBar>
      {formError && <Alert tone="danger" className="mb-4">{formError}</Alert>}

      {/* The channel at a glance (#146, K-228): name, categories and bouquets side by side; the rest under "More" */}
      <Section id="details">
        <Card>
          <CardBody className="space-y-4">
            {f.type === 'live' && (
              <div className="space-y-3 border-b border-border pb-4">
                <Field label={t('admin.rm_title')} hint={held ? t(`admin.rm_held_${held}`) : f.opts.direct_stream ? t('admin.adv_keep_running_direct') : undefined}>
                  {() => <ModeCards custom={isPlayout} value={mode} onChange={chooseMode} disabled={!canWrite} blocked={held ? ['on_demand'] : f.opts.direct_stream ? ['live'] : []} />}
                </Field>
                {mode === 'live' && !held && (
                  <div className="sm:max-w-sm">
                    <KeepTimes from={f.opts.keep_from} to={f.opts.keep_to} disabled={!canWrite} onChange={(from, to) => set('opts', { ...f.opts, keep_from: from, keep_to: to })} />
                  </div>
                )}
              </div>
            )}
            <div className="grid items-start gap-4 md:grid-cols-2 xl:grid-cols-3">
              {/* the name as high as every other field; only its weight sets it apart (#149) */}
              <Field label={t('admin.f_name')} required error={errors.name} className="min-w-0 md:col-span-2 xl:col-span-1">
                {(id) => (
                  <div className="flex min-w-0 items-center gap-2">
                    <button type="button" disabled={!canWrite} onClick={() => setPicking(true)}
                      className="flex size-9 shrink-0 items-center justify-center rounded-md border border-border-strong bg-surface-2 enabled:hover:bg-surface-3 disabled:cursor-default"
                      aria-label={t('admin.logo_from_library')} title={canWrite ? t('admin.logo_from_library') : undefined}>
                      {f.logo ? <Logo key={f.logo} url={f.logo} size={26} /> : <ImageOff className="size-4 text-muted" />}
                    </button>
                    <Input id={id} value={f.name} aria-invalid={!!errors.name} disabled={!canWrite} className="font-semibold"
                      onChange={(e) => setF((s) => ({ ...s, name: e.target.value, slug: slugTouched ? s.slug : slugify(e.target.value) }))} />
                  </div>
                )}
              </Field>
              <div className="min-w-0 space-y-1.5">
                <div className="flex h-5 items-center justify-between gap-2">
                  <span className="flex items-center gap-1 text-[13px] leading-5 font-medium text-text-2">{t('admin.nav_categories')}
                    <InfoTip label={t('admin.or_info')} title={t('admin.nav_categories')}>{t('admin.category_picker_hint')}</InfoTip></span>
                  <Link to="/categories" className="text-xs font-medium text-primary hover:underline">{t('admin.manage_categories')}</Link>
                </div>
                {typeCats.length === 0
                  ? <p className="flex h-9 items-center text-[13px] text-muted">{t('admin.empty_categories')}</p>
                  : <MultiSelect primary value={f.categoryIds} onChange={(v) => set('categoryIds', v)} disabled={!canWrite}
                      placeholder={t('admin.add_category')} emptyLabel={t('admin.no_results')} removeLabel={t('admin.remove')}
                      primaryLabel={t('admin.primary_category')} makePrimaryLabel={t('admin.make_primary')}
                      options={categoryOptions} />}
              </div>
              <div className="min-w-0 space-y-1.5">
                <span className="flex h-5 items-center gap-1 text-[13px] leading-5 font-medium text-text-2">{t('admin.nav_bouquets')}
                  <InfoTip label={t('admin.or_info')} title={t('admin.nav_bouquets')} align="end">{t('admin.channel_bouquets_sub')}</InfoTip></span>
                <MultiSelect value={f.bouquetIds} onChange={(v) => set('bouquetIds', v)} disabled={!canWrite}
                  placeholder={t('admin.add_bouquet')} emptyLabel={t('admin.no_results')} removeLabel={t('admin.remove')}
                  options={bouquetOptions} />
                {((bouquets.data ?? []).some((b) => b.via.length > 0) || !same(f.categoryIds, initial.categoryIds)) && (
                  <p className="text-xs text-muted">
                    {(bouquets.data ?? []).some((b) => b.via.length > 0) && t('admin.locked_bouquets_hint')}
                    {!same(f.categoryIds, initial.categoryIds) && <> {t('admin.bouquets_after_save')}</>}
                  </p>
                )}
              </div>
            </div>

            <div className="flex flex-wrap items-center gap-x-5 gap-y-2 border-t border-border pt-4">
              {edit && <Switch checked={f.enabled} onChange={(v) => set('enabled', v)} disabled={!canWrite} label={t('admin.f_enabled')} description={t('admin.enabled_desc')} />}
              {f.type === 'live' && <Switch checked={f.radio} onChange={(v) => set('radio', v)} disabled={!canWrite} label={t('admin.f_radio')} description={t('admin.f_radio_desc')} />}
              {edit && <span className="flex items-center gap-1.5 text-xs text-muted">{f.type === 'vod' ? <Film className="size-3.5" /> : <Radio className="size-3.5" />}{t(f.type === 'vod' ? 'admin.type_vod' : 'admin.type_channel')}</span>}
              {edit && stream!.is_adult && <span className="flex items-center gap-1.5 text-xs text-muted"><Badge tone="danger">18+</Badge>{t('admin.ed_adult')}</span>}
              <button type="button" className="ml-auto inline-flex items-center gap-1.5 text-[13px] font-medium text-text-2 hover:text-text" aria-expanded={moreOpen}
                aria-controls={moreOpen ? 'ed-more' : undefined} onClick={() => setMore(!moreOpen)}>
                {moreOpen ? <ChevronDown className="size-4" /> : <ChevronRight className="size-4" />}{t('admin.ed_more')}
                {!moreOpen && <span className="font-normal text-muted">{t('admin.ed_more_what')}</span>}
              </button>
            </div>

            {moreOpen && (
              <div id="ed-more" className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
                <Field label={t('admin.f_slug')} required={!edit} error={errors.slug} hint={edit ? t('admin.slug_fixed') : t('admin.f_slug_hint')}>
                  {(id) => <Input id={id} value={f.slug} disabled={edit} className="font-mono" aria-invalid={!!errors.slug}
                    onChange={(e) => { set('slug', e.target.value); setSlugTouched(true); }} />}
                </Field>
                {!edit && (
                  <Field label={t('admin.f_type')} hint={t('admin.ed_type_fixed')}>
                    {() => (
                      <div>
                        <Segmented<'live' | 'vod'> value={f.type} onChange={changeType} options={[
                          { value: 'live', label: <><Radio className="size-3.5" />{t('admin.type_channel')}</> },
                          { value: 'vod', label: <><Film className="size-3.5" />{t('admin.type_vod')}</> },
                        ]} />
                      </div>
                    )}
                  </Field>
                )}
                <Field label={t('admin.f_sort')} hint={t('admin.sort_hint')}>
                  {(id) => <NumberInput id={id} value={f.sort} disabled={!canWrite} onChange={(v) => set('sort', v)} className="tabular" />}
                </Field>
                <Field label={t('admin.notes')} hint={t('admin.channel_notes_hint')} className={edit ? 'sm:col-span-2' : 'sm:col-span-2 xl:col-span-1'}>
                  {(id) => <Textarea id={id} value={f.notes} disabled={!canWrite} onChange={(e) => set('notes', e.target.value)} rows={2} placeholder={t('admin.channel_notes_placeholder')} />}
                </Field>
              </div>
            )}
          </CardBody>
        </Card>
      </Section>

      {/* Sources on the left, the servers at the top of the right column; on a narrow screen the right column comes
          after the sources (#146) */}
      <div className="mt-4 grid gap-4 xl:grid-cols-[minmax(0,1fr)_22rem] xl:grid-rows-[auto_1fr]">
        <div className="min-w-0 xl:col-start-1 xl:row-start-1">
        <Section id="sources">
          <Card>
            <CardHeader icon={isPlayout ? <CalendarClock /> : <Server />} title={isPlayout ? t('admin.playout_programme') : t('admin.ed_sources')} description={isPlayout ? t('admin.ed_playout_sub') : t('admin.ed_sources_sub')} />
            {isPlayout ? (
              <CardBody className="space-y-4">
                {playoutCh ? <NowPlaying c={playoutCh} /> : <Skeleton className="h-16" />}
                <div className="flex flex-wrap items-center gap-3">
                  <Link to={`/playout/${stream!.id}`} className={buttonClass({ variant: 'primary', size: 'sm' })}><Pencil className="size-3.5" />{t('admin.playout_open_programme')}</Link>
                  {playoutCh && <span className="text-xs text-muted">{t('admin.playout_titles_n', { n: playoutCh.items })} · {t('admin.playout_loop')} {fmtDur(playoutCh.duration_ms)}</span>}
                </div>
                <p className="text-xs text-text-2">{t('admin.ed_playout_epg')}</p>
              </CardBody>
            ) : (
              <>
                {(errors.source || errors.backups) && <div className="px-5 pt-4"><Alert tone="danger">{errors.source ? t('admin.ed_main_required') : errors.backups}</Alert></div>}
                {live?.online && live.source > 0 && <div className="px-5 pt-4"><Alert tone="warning">{t('admin.backup_running', { n: live.source })}</Alert></div>}
                <SourcesTable rows={rows} canWrite={canWrite} providers={(providers.data ?? []).map((p) => ({ id: p.id, name: p.name }))}
                  activeIndex={live?.online ? live.source : -1} liveData={liveData.data} resultOf={resultOf} scannable={scannable}
                  scanningUrl={scanningUrl} rowErrors={rowErrors} onKind={f.type === 'live' ? setKind : undefined}
                  onChange={setRow} onMove={moveRow} onPrimary={makePrimary} onRemove={removeRow} onScan={(i) => scanOne(rows[i].url)} onPick={(i) => setPicker(i === 0 ? 'main' : i - 1)} />
                <div className="flex flex-wrap items-center gap-2 border-t border-border px-5 py-3">
                  {canWrite && <Button size="sm" icon={<Plus />} disabled={rows.length >= 11} onClick={addRow}>{t('admin.ed_add_row')}</Button>}
                  {canWrite && <Button size="sm" icon={<Antenna />} disabled={f.backups.length >= 10} onClick={() => setPicker('add')}>{t('admin.ed_providers')}</Button>}
                  {edit && (
                    <Button size="sm" icon={<Radar />} loading={!!scanAllState} disabled={scanningUrl !== null || !rows.some(scannable)} onClick={scanAll}>
                      {scanAllState ? t('admin.ed_scan_progress', { n: scanAllState.n, total: scanAllState.total }) : t('admin.ed_scan_all')}
                    </Button>
                  )}
                  {canWrite && rows.length > 1 && <Button size="sm" variant="ghost" icon={<ArrowUpToLine />} disabled={!anyResult} onClick={sortByQuality}>{t('admin.ed_sort_quality')}</Button>}
                  <span className="ml-auto basis-full text-xs text-muted sm:basis-auto">{t(edit ? 'admin.ed_scan_hint' : 'admin.ed_scan_after_create')}</span>
                </div>
                {/* request headers some sources need (usually from the playlist); an own encoder is not fetched */}
                <div className={cn('grid gap-4 border-t border-border p-5 sm:grid-cols-2', isIngest && 'hidden')}>
                  <Field label={t('admin.source_user_agent')} hint={t('admin.source_user_agent_hint')}>
                    {(id) => <Input id={id} value={f.headers.ua} maxLength={512} disabled={!canWrite} className="font-mono text-[13px]"
                      onChange={(e) => set('headers', { ...f.headers, ua: e.target.value })} />}
                  </Field>
                  <Field label={t('admin.source_referer')} hint={t('admin.source_referer_hint')}>
                    {(id) => <Input id={id} value={f.headers.referer} maxLength={512} disabled={!canWrite} className="font-mono text-[13px]"
                      onChange={(e) => set('headers', { ...f.headers, referer: e.target.value })} />}
                  </Field>
                  {f.type === 'live' && (
                    <Field label={t('admin.source_headers')} hint={t('admin.source_headers_hint')} error={errors.headers} className="sm:col-span-2">
                      {(id) => <Textarea id={id} value={f.headers.extra} rows={2} disabled={!canWrite} className="font-mono text-[13px]" placeholder="Cookie: name=value"
                        onChange={(e) => set('headers', { ...f.headers, extra: e.target.value })} />}
                    </Field>
                  )}
                </div>
              </>
            )}
          </Card>
          {/* Own encoder: where it sends to, its key, what the server sees of it */}
          {f.type === 'live' && isIngest && (edit && ingestProtocol(stream!.source_url) === ingestProtocol(f.source)
            ? <ChannelIngest key={stream!.id} streamId={stream!.id} disabled={!canWrite} />
            : <Alert tone="info" className="mt-4">{t('admin.ingest_save_first')}</Alert>)}
        </Section>
        </div>

        {/* Right column: servers, status, logo, info, name history */}
        <div className="min-w-0 space-y-4 xl:col-start-2 xl:row-span-2 xl:row-start-1">
          {/* Servers: a live channel's stream servers (#106) */}
          {f.type === 'live' && !isPlayout && (
            <Section id="servers">
              {edit ? <ChannelEngineServers key={stream!.id} streamId={stream!.id} canWrite={canWrite} handle={serversRef} onDirty={setServersDirty} encoder={ingestProtocol(initial.source) !== null} />
                : <Card><CardHeader icon={<Server />} title={t('admin.ed_servers')} /><CardBody>
                  <ServerPicker value={newServers} onChange={(ids) => { setNewServers(ids); if (ids.length) setServersMissing(false); }} error={serversMissing} disabled={!canWrite} />
                </CardBody></Card>}
            </Section>
          )}
          {edit && (
            <Card>
              <CardHeader icon={<Activity />} title={t('admin.col_status')} actions={stream!.enabled ? <Button size="sm" variant="ghost" icon={<Fingerprint />} onClick={() => setFpOpen(true)}>{t('admin.fp_short')}</Button> : undefined} />
              <CardBody className="space-y-4">
                {stream!.stream_type === 'live' && <LivePictureCard id={stream!.id} adult={stream!.is_adult} />}
                <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1.5 text-[13px]">
                  <Row label={t('admin.col_status')}><ChannelStatusBadge s={stream!} status={status} dead={healthRec?.status === 'dead'} /></Row>
                  <Row label={t('admin.col_viewers')}>{viewers}</Row>
                  {live?.online && live.since && <Row label={t('admin.since')}>{fmtRelative(live.since, lang)}</Row>}
                  <LiveRows live={liveData.data} />
                  {live?.online && <Row label={t('admin.traffic')}>↓ {fmtBytes(live.bytes_in)} · ↑ {fmtBytes(live.bytes_out)}</Row>}
                  {(quality.frozen || quality.noAudio || quality.loops > 0 || quality.lowBitrate || quality.slow || quality.input) && (
                    <Row label={t('admin.ed_quality')}>
                      <span className="flex flex-wrap gap-1">
                        {quality.frozen && <Badge tone="danger">{t('admin.st_frozen')}</Badge>}
                        {quality.noAudio && <Badge tone="warning">{t('admin.st_no_audio')}</Badge>}
                        {quality.loops > 0 && <Badge tone="warning">{t('admin.st_looping', { n: quality.loops })}</Badge>}
                        {quality.slow && <span title={t('admin.st_transcode_slow_hint')}><Badge tone="danger">{t('admin.st_transcode_slow')}</Badge></span>}
                        {quality.input && <span title={t('admin.st_input_damaged_hint', { s: quality.input.seconds })}><Badge tone="warning">{t('admin.st_input_damaged_n', { s: quality.input.seconds })}</Badge></span>}
                        {quality.lowBitrate && <Badge tone="neutral">{t('admin.st_low_bitrate')}</Badge>}
                      </span>
                    </Row>
                  )}
                  {live?.online && live.transcode && (
                    <Row label={t('admin.tc_title')}>
                      <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
                        <EncoderBadge tc={live.transcode} />
                        {live.transcode.encoder && <span className="tabular-nums text-text-2">{t('admin.tc_cpu_share', { pct: live.transcode.cpu_pct.toFixed(1) })}</span>}
                        <span className="text-text-2">{live.transcode.server}</span>
                      </span>
                      {live.transcode.note && <p className="mt-1 text-xs text-text-2">{t(`admin.tc_note_${live.transcode.note}`)}{live.transcode.detail ? ` (${live.transcode.detail})` : ''}</p>}
                    </Row>
                  )}
                  {live?.online && !!live.qualities?.length && <Row label={t('admin.q_lower')}><QualitiesStatus list={live.qualities} /></Row>}
                  {quality.input && <Row label={t('admin.ed_input')}>{t('admin.ed_input_counts', { ...quality.input })}</Row>}
                  {health.data && (health.data.recent.get(stream!.id) ?? 0) > 0 && (
                    <Row label={t('admin.ed_dropouts')}><Badge tone={(health.data.recent.get(stream!.id) ?? 0) >= health.data.threshold ? 'warning' : 'neutral'}>{t('admin.st_dropouts', { n: health.data.recent.get(stream!.id) ?? 0, h: health.data.hours })}</Badge></Row>
                  )}
                  {downWhy && <Row label={t('admin.ed_down_reason')}><span className="text-danger">{t(downWhy)}</span>{downWhy === 'admin.ch2_reason_server_full' && <p className="mt-0.5 text-xs text-text-2">{t('admin.ch2_server_full_todo')}</p>}</Row>}
                  {status === 'down' && !downWhy && !healthRec?.last_error && fails.length === 0 && <p className="col-span-2 text-xs text-text-2">{t('admin.ed_down_no_report')}</p>}
                  {fails.map((a) => (
                    <Row key={a.server} label={t('admin.ed_last_start', { server: startServer(a.server, t, serverNames, a.server_name) })}>
                      <span className="break-words text-danger">{startReason(a, t)}</span><span className="text-muted"> · {fmtRelative(a.at, lang)}</span>
                    </Row>
                  ))}
                  {healthRec?.last_error && status !== 'online' && !fails.some((a) => a.detail === healthRec.last_error) && <Row label={t('admin.ed_last_error')}><span className="break-words text-danger">{healthRec.last_error}</span>{healthRec.fail_at && <span className="text-muted"> · {fmtRelative(healthRec.fail_at, lang)}</span>}</Row>}
                </dl>
                {stream!.stream_type === 'live' && <StartHistory id={stream!.id} names={serverNames} />}
                {stream!.stream_type === 'live' && <Button size="sm" className="w-full justify-center" icon={<Play />} onClick={() => setPreviewOpen(true)}>{t('admin.preview_play')}</Button>}
              </CardBody>
            </Card>
          )}
          {edit && tracks && <ChannelStreams tracks={tracks} names={serverNames} />}

          <Section id="logo">
            <Card>
              <CardHeader icon={<Image />} title={t('admin.ed_logo')} />
              <CardBody className="space-y-4">
                <div className="flex items-center gap-3">
                  <div className="flex size-20 shrink-0 items-center justify-center rounded-lg border border-border bg-surface-2">
                    {f.logo ? <Logo key={f.logo} url={f.logo} size={64} /> : <ImageOff className="size-5 text-muted" />}
                  </div>
                  <div className="min-w-0 flex-1 space-y-2">
                    {canWrite && <Button size="sm" className="w-full justify-center" icon={<Images />} onClick={() => setPicking(true)}>{t('admin.logo_from_library')}</Button>}
                    <Field label={t('admin.f_logo')} hint={f.logo.startsWith('/logos/') ? t('admin.logo_hosted') : undefined}>
                      {(id) => <Input id={id} value={f.logo} disabled={!canWrite} onChange={(e) => set('logo', e.target.value)} placeholder="https://…" className="text-[13px]" />}
                    </Field>
                  </div>
                </div>
              </CardBody>
            </Card>
          </Section>

          {edit && (
            <Card>
              <CardHeader icon={<Info />} title={t('admin.info')} />
              <CardBody className="space-y-4">
                <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1.5 text-[13px]">
                  <Row label={<>{t('admin.col_id')} / <code className="text-xs">stream_id</code></>}>{stream!.id}</Row>
                  <Row label={t('admin.created')}>{fmtDate(stream!.created_at, lang)}</Row>
                  {provider && <Row label={t('admin.provider')}><Link to={`/providers/${provider.id}`} className="text-primary hover:underline">{provider.name}</Link></Row>}
                  <Row label={t('admin.nav_epg')}>{isPlayout ? <span className="text-text-2">{t('admin.ed_epg_from_programme')}</span> : <button type="button" onClick={() => jump('epg')} className="truncate font-mono text-primary hover:underline">{f.epg || t('admin.epg_not_set')}</button>}</Row>
                </dl>
                <div className="space-y-1.5">
                  <div className="text-xs font-medium text-text-2">{t('admin.ed_xc_urls')}</div>
                  {[`/live/USER/PASS/${stream!.id}.ts`, `/live/USER/PASS/${stream!.id}.m3u8`].map((u) => (
                    <div key={u} className="flex items-stretch overflow-hidden rounded-md border border-border-strong bg-surface-2">
                      <code className="min-w-0 flex-1 truncate px-2.5 py-1.5 text-xs text-text">{u}</code>
                      <button type="button" onClick={() => copy(u)} className="inline-flex items-center border-l border-border px-2 text-text-2 hover:bg-surface-3" aria-label={t('admin.copy')} title={t('admin.copy')}><Copy className="size-3.5" /></button>
                    </div>
                  ))}
                </div>
              </CardBody>
            </Card>
          )}

          {edit && <NameHistory streamId={stream!.id} canWrite={canWrite} onRestored={(s) => {
            // The restored name, title sync off – in the form too, so saving keeps it.
            setF((x) => ({ ...x, name: s.name, nameSync: false }));
            setInitial((x) => ({ ...x, name: s.name, nameSync: false }));
          }} />}
        </div>

        <div className="min-w-0 space-y-4 xl:col-start-1 xl:row-start-2">
          {/* 6. EPG */}
          {!isPlayout && <Section id="epg">
            <EPGPanel channelName={f.name} value={f.epg} onChange={(v) => set('epg', v)} offset={f.epgOffset} onOffset={(v) => set('epgOffset', v)}
              language={f.epgLanguage} onLanguage={(v) => set('epgLanguage', v)} disabled={!canWrite} />
          </Section>}

          {/* 7. Catch-up */}
          {f.type === 'live' && !isPlayout && (
            <Section id="catchup">
              <Card>
                <CardHeader icon={<History />} title={t('admin.archive_title')} description={t('admin.archive_hint')}
                  actions={
                    <Select value={f.archiveDays} disabled={!canWrite || !recordable(f.opts)} title={recordable(f.opts) ? undefined : t('admin.adv_catchup_off')}
                      onChange={(e) => set('archiveDays', Number(e.target.value))} className="w-36!" aria-label={t('admin.archive_days')}>
                      <option value={0}>{t('admin.archive_off')}</option>
                      {ARCHIVE_DAYS.map((d) => <option key={d} value={d}>{t('admin.archive_n_days', { n: d })}</option>)}
                    </Select>
                  } />
                {!recordable(f.opts) && <CardBody><p className="text-[13px] text-muted">{t('admin.adv_catchup_off')}</p></CardBody>}
                {/* a programme that has not begun: planned on the Recordings page, with or without catch-up */}
                {stream && recordable(f.opts) && can('servers', 'write') && (
                  <CardBody className="flex flex-wrap items-center justify-between gap-3">
                    <p className="min-w-0 text-[13px] text-muted">{t('admin.rec_channel_hint')}</p>
                    <Button icon={<CalendarPlus />} onClick={() => nav(`/recordings?channel=${stream.id}&name=${encodeURIComponent(stream.name)}`)}>{t('admin.rec_new')}</Button>
                  </CardBody>
                )}
                {f.archiveDays > 0 && (
                  <CardBody className="space-y-4">
                    {/* the stream servers record on the channel's timeshift server */}
                    {delay && <RecordServer2 info={delay} />}
                    {stream && delay && <KeepProgramme streamId={stream.id} disabled={!canWrite} />}
                    {f.delay && <MinuteDelayFields value={f.delay} onChange={(d) => set('delay', d)} archiveDays={f.archiveDays} disabled={!canWrite} />}
                    <Alert tone="warning">
                      {t('admin.archive_warn_connection')}
                      {live?.in_kbps ? ' ' + t('admin.archive_disk', { gb: fixed((live.in_kbps * 86400) / 8 / 1e6, 0) }) + '.' : ''}
                    </Alert>
                  </CardBody>
                )}
              </Card>
            </Section>
          )}

          {/* Other platforms: the channel sent on over RTMP */}
          {edit && f.type === 'live' && <ChannelPushes streamId={stream!.id} direct={f.opts.direct_source || f.opts.direct_stream} disabled={!canWrite} />}

          {/* Advanced: the channel settings of plan §8 (#102) */}
          {f.type === 'live' && !isPlayout && (
            <Section id="advanced">
              <ChannelAdvanced value={f.opts} engine disabled={!canWrite}
                onChange={(o) => setF((s) => ({ ...s, opts: o, archiveDays: recordable(o) ? s.archiveDays : 0 }))}
                nameSync={f.nameSync} onNameSync={(v) => set('nameSync', v)} hasProvider={f.providerId > 0} />
            </Section>
          )}
        </div>
      </div>

      {picking && <LogoPicker channelName={f.name} current={f.logo} onPick={(u) => set('logo', u)} onClose={() => setPicking(false)} />}
      {picker !== null && (
        <ProviderStreamPicker channelName={f.name} providerId={f.providerId} slot={picker} backupsFull={f.backups.length >= 10}
          inUse={[f.source.trim(), ...f.backups.map((b) => b.url.trim())].filter(Boolean)}
          onUseSource={pickSource} onAddBackup={pickBackup} onClose={() => setPicker(null)} />
      )}
      {previewOpen && stream && <PreviewDrawer stream={stream} onClose={() => setPreviewOpen(false)} />}
      {fpOpen && stream && <FingerprintModal stream={{ id: stream.id, name: stream.name }} onClose={() => setFpOpen(false)} />}
      {canWrite && <FormBar dirty={dirty} onDiscard={() => { setF(initial); serversRef.current?.reset(); setErrors({}); setRowErrors([]); }} onCancel={backToList}
        saving={busy} disabled={edit && !dirty} saveLabel={edit ? t('admin.save') : t('admin.create')} saveTitle={t('admin.ed_save_shortcut', { key: isMac ? '⌘' : 'Ctrl' })} />}
    </form>
  );
}

// ---- sources table ------------------------------------------------------------------------

function SourcesTable({ rows, canWrite, providers, activeIndex, liveData, resultOf, scannable, scanningUrl, rowErrors, onKind, onChange, onMove, onPrimary, onRemove, onScan, onPick }: {
  rows: SourceRow[]; canWrite: boolean; providers: { id: number; name: string }[];
  /** Row the running channel reads from (0 = main, n = backup n), -1 when not running. */
  activeIndex: number; liveData?: StreamLive;
  resultOf: (url: string) => ProbeResult | undefined; scannable: (r: SourceRow) => boolean; scanningUrl: string | null; rowErrors: number[];
  /** Sets the main source's kind (a live channel: an address, or the operator's own encoder). */
  onKind?: (kind: SourceKind) => void;
  onChange: (i: number, patch: Partial<SourceRow>) => void; onMove: (i: number, d: number) => void; onPrimary: (i: number) => void; onRemove: (i: number) => void; onScan: (i: number) => void; onPick: (i: number) => void;
}) {
  const { t } = useI18n();
  const cols = '@3xl:grid-cols-[2rem_1.5rem_minmax(0,1fr)_9rem_11rem_auto]';
  const encoder = ingestProtocol(rows[0]?.url ?? ''); // it stays the main source: no row takes its place
  return (
    <div aria-label={t('admin.ed_sources')} className="@container text-[13px]">
      <div className={cn('hidden gap-x-2 border-b border-border bg-surface-2 px-5 py-1.5 text-[11px] font-semibold tracking-wide text-muted uppercase @3xl:grid', cols)}>
        <span>#</span><span />
        <span>{t('admin.ed_col_url')}</span>
        <span>{t('admin.provider')}</span>
        <span>{t('admin.ed_col_info')}</span>
        <span className="text-right"><span className="sr-only">{t('admin.actions')}</span></span>
      </div>
      <div className="divide-y divide-border">
        {rows.map((r, i) => {
          const isActive = i === activeIndex;
          const res = resultOf(r.url);
          const invalid = rowErrors.includes(i);
          const canScan = scannable(r);
          const own = i === 0 && encoder !== null;
          const label = i === 0 ? t('admin.ed_main_source') : t('admin.backup_badge', { n: i });
          const num = (
            <span className={cn('inline-flex size-6 shrink-0 items-center justify-center rounded-md text-xs font-semibold tabular', i === 0 ? 'bg-primary-soft text-primary' : 'bg-surface-3 text-text-2')} title={label}>{i + 1}</span>
          );
          const arrows = canWrite && (
            <span className="flex items-center @3xl:flex-col">
              <button type="button" disabled={i === 0 || (encoder !== null && i === 1)} onClick={() => onMove(i, -1)} aria-label={t('admin.move_up')} className="rounded p-0.5 text-muted hover:bg-surface-3 hover:text-text disabled:opacity-30"><ArrowUp className="size-3.5" /></button>
              <button type="button" disabled={i === rows.length - 1 || own} onClick={() => onMove(i, 1)} aria-label={t('admin.move_down')} className="rounded p-0.5 text-muted hover:bg-surface-3 hover:text-text disabled:opacity-30"><ArrowDown className="size-3.5" /></button>
            </span>
          );
          const actions = (
            <span className="flex items-center justify-end gap-0.5">
              <Button size="icon-sm" variant="ghost" icon={<Radar />} loading={scanningUrl !== null && scanningUrl === r.url.trim()} disabled={!canScan || scanningUrl !== null} onClick={() => onScan(i)}
                aria-label={t('admin.ed_scan')} title={canScan ? t('admin.ed_scan') : t('admin.ed_scan_save_first')} />
              {canWrite && !own && <Button size="icon-sm" variant="ghost" icon={<Antenna />} onClick={() => onPick(i)} aria-label={t('admin.pick_from_providers')} title={t('admin.pick_from_providers')} />}
              {canWrite && i > 0 && encoder === null && <Button size="icon-sm" variant="ghost" icon={<ArrowUpToLine />} onClick={() => onPrimary(i)} aria-label={t('admin.make_primary')} title={t('admin.make_primary')} />}
              {canWrite && <Button size="icon-sm" variant="ghost" icon={<X />} disabled={rows.length === 1 && !r.url} onClick={() => onRemove(i)} aria-label={t('admin.ed_remove_row')} title={t('admin.ed_remove_row')} />}
            </span>
          );
          return (
            // Phone: a stacked card (header line, URL, provider, info); md+: one grid row.
            <div key={i} className={cn('flex flex-col gap-1.5 px-5 py-2 @3xl:grid @3xl:items-center @3xl:gap-x-2 @3xl:gap-y-0', cols, isActive && 'bg-success-soft/40')}>
              <span className="hidden @3xl:flex">{num}</span>
              <span className="hidden @3xl:flex">{arrows}</span>
              <div className="flex items-center gap-2 @3xl:hidden">
                {num}
                <span className="text-xs text-muted">{label}</span>
                {isActive && <Badge tone="success" dot pulse>{t('admin.ed_active')}</Badge>}
                <span className="ml-auto flex items-center gap-1">{arrows}{actions}</span>
              </div>
              <div className="min-w-0 space-y-1">
                <div className="flex flex-col gap-1.5 sm:flex-row">
                  {i === 0 && onKind && (
                    <Select value={encoder ?? 'url'} disabled={!canWrite} onChange={(e) => onKind(e.target.value as SourceKind)} className="text-[13px] sm:w-52 sm:shrink-0" aria-label={t('admin.src_kind')}>
                      <option value="url">{t('admin.src_kind_url')}</option>
                      <option value="srt">{t('admin.src_kind_srt')}</option>
                      <option value="rtmp">{t('admin.src_kind_rtmp')}</option>
                    </Select>
                  )}
                  {own ? <p className="min-w-0 flex-1 self-center text-xs text-muted">{t('admin.src_kind_own_hint')}</p> : (
                    <Input value={r.url} disabled={!canWrite} onChange={(e) => onChange(i, { url: e.target.value })} placeholder="https://…" aria-invalid={invalid || undefined}
                      className="font-mono text-[13px]" aria-label={i === 0 ? t('admin.f_source') : t('admin.backup_url', { n: i })} />
                  )}
                </div>
                {(isHLSURL(r.url) || isDASHURL(r.url) || r.hlsMax > 0) && (
                  <label className="flex items-center gap-1.5 text-xs text-muted" title={t(isDASHURL(r.url) ? 'admin.ed_dash_max_hint' : 'admin.ed_hls_max_hint')}>
                    <span className="whitespace-nowrap">{t(isDASHURL(r.url) ? 'admin.ed_dash_max' : 'admin.ed_hls_max')}</span>
                    <Input type="number" min={0} step={100} inputMode="numeric" value={r.hlsMax || ''} disabled={!canWrite} placeholder={t('admin.ed_hls_highest')}
                      onChange={(e) => onChange(i, { hlsMax: Math.max(0, Math.floor(Number(e.target.value) || 0)) })}
                      className="w-28 text-[13px] tabular" aria-label={t(isDASHURL(r.url) ? 'admin.ed_dash_max_n' : 'admin.ed_hls_max_n', { n: i + 1 })} />
                    <span>kbit/s</span>
                  </label>
                )}
              </div>
              <div className="min-w-0">
                <Select value={r.providerId} disabled={!canWrite || own} onChange={(e) => onChange(i, { providerId: Number(e.target.value) })} className="text-[13px]" aria-label={t('admin.provider')}>
                  <option value={0}>{t('admin.no_provider')}</option>
                  {providers.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
                </Select>
              </div>
              <div className="min-w-0">
                {(!own || isActive) && <StreamInfo res={own ? undefined : res} live={isActive ? liveData : undefined} scanning={scanningUrl !== null && scanningUrl === r.url.trim()} active={isActive} />}
              </div>
              <span className="hidden @3xl:flex @3xl:justify-end">{actions}</span>
            </div>
          );
        })}
        {rows.length === 0 && <EmptyState title={t('admin.ed_no_sources')} />}
      </div>
    </div>
  );
}

/** STREAM INFO cell: live stats of the active source, else the last probe of the URL. */
function StreamInfo({ res, live, scanning, active }: { res?: ProbeResult; live?: StreamLive; scanning: boolean; active: boolean }) {
  const { t, lang } = useI18n();
  const item = (icon: ReactNode, text: ReactNode, title?: string) => <span className="inline-flex items-center gap-1 whitespace-nowrap" title={title}>{icon}{text}</span>;
  if (scanning) return <span className="flex items-center gap-1.5 text-text-2"><Radar className="size-3.5 animate-pulse text-primary" />{t('admin.checking')}</span>;
  if (live?.online) {
    return (
      <div className="min-w-0 space-y-0.5">
        <div className="flex flex-wrap gap-x-2.5 gap-y-0.5 text-xs text-text-2 tabular">
          {live.height ? item(<Monitor className="size-3.5 text-muted" />, `${live.width}×${live.height}`) : null}
          {live.video && item(<Video className="size-3.5 text-muted" />, codecName(live.video))}
          {live.audio.length > 0 && item(<Volume2 className="size-3.5 text-muted" />, live.audio.map(codecLabel).join('+'))}
          {live.fps ? item(<Gauge className="size-3.5 text-muted" />, `${live.fps} FPS`) : null}
          {live.in_kbps ? item(<Activity className="size-3.5 text-muted" />, fmtKbps(live.in_kbps)) : null}
        </div>
        <div className="flex items-center gap-1.5 text-xs"><Badge tone="success" dot pulse>{t('admin.ed_active')}</Badge><span className="text-muted">{t('admin.ed_live_now')}</span></div>
      </div>
    );
  }
  if (!res) return <span className="flex items-center gap-1.5 text-xs text-muted">{active && <Badge tone="success" dot pulse>{t('admin.ed_active')}</Badge>}{t('admin.not_scanned')}</span>;
  if (!res.ok) {
    const why = probeError(res, t) || `HTTP ${res.http_status || '?'}`;
    return (
      <div className="min-w-0 text-xs">
        <div className="flex min-w-0 items-center gap-1 text-danger"><CircleAlert className="size-3.5 shrink-0" /><span className="truncate" title={why}>{t('admin.ed_failed', { error: why })}</span></div>
        <div className="text-muted">{fmtRelative(res.checked_at, lang)}</div>
      </div>
    );
  }
  const parts = [
    res.width ? item(<Monitor className="size-3.5 text-muted" />, `${res.width}×${res.height}`) : null,
    res.video ? item(<Video className="size-3.5 text-muted" />, codecName(res.video)) : null,
    res.audio?.length ? item(<Volume2 className="size-3.5 text-muted" />, res.audio.map(codecLabel).join('+')) : null,
    res.bitrate_kbps ? item(<Gauge className="size-3.5 text-muted" />, fmtKbps(res.bitrate_kbps)) : null,
  ].filter(Boolean);
  return (
    <div className="min-w-0 space-y-0.5 text-xs">
      <div className="flex flex-wrap gap-x-2.5 gap-y-0.5 text-text-2 tabular">{parts.length ? parts.map((p, i) => <span key={i}>{p}</span>) : <span>{res.format?.toUpperCase() || 'OK'}</span>}</div>
      <div className="flex items-center gap-1 text-muted"><CircleCheck className="size-3.5 text-success" />{t('admin.ed_ok_ago', { when: fmtRelative(res.checked_at, lang) })}{res.latency_ms ? ` · ${res.latency_ms} ms` : ''}{active && <Badge tone="success" dot pulse className="ml-1">{t('admin.ed_active')}</Badge>}</div>
    </div>
  );
}

// ---- small pieces -----------------------------------------------------------------------------

/** A section with an anchor id and scroll margin for the sticky bars. */
function Section({ id, children }: { id: SectionKey; children: ReactNode }) {
  return <section id={`sec-${id}`} className="scroll-mt-40">{children}</section>;
}

/** Which section is visible: of those whose top passed the line under the sticky bars, the one
 * nearest to it (the page has two columns, so the list order is not the order on screen). */
function useActiveSection(keys: SectionKey[]): SectionKey {
  const [active, setActive] = useState<SectionKey>(keys[0]);
  const list = keys.join(',');
  const update = useCallback(() => {
    const line = 170; // px from the top of the viewport: app header + top bar + jump bar
    let cur: SectionKey = keys[0];
    let best = -Infinity;
    for (const k of keys) {
      const top = document.getElementById(`sec-${k}`)?.getBoundingClientRect().top;
      if (top !== undefined && top <= line && top > best) { cur = k; best = top; }
    }
    setActive(cur);
  }, [list]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => {
    let raf = 0;
    const onScroll = () => { cancelAnimationFrame(raf); raf = requestAnimationFrame(update); };
    update();
    window.addEventListener('scroll', onScroll, { passive: true });
    window.addEventListener('resize', onScroll);
    return () => { cancelAnimationFrame(raf); window.removeEventListener('scroll', onScroll); window.removeEventListener('resize', onScroll); };
  }, [update]);
  return active;
}

function Row({ label, children }: { label: ReactNode; children: ReactNode }) {
  return <><dt className="text-muted">{label}</dt><dd className="min-w-0 text-text">{children}</dd></>;
}
