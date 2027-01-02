import { Suspense, lazy, useEffect, useMemo, useState, type ChangeEvent, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useNavigate, useParams, useSearchParams } from 'react-router';
import { Activity, Cable, Cpu, Download, FileVideo, Globe, HardDrive, KeyRound, Network, Save, ServerCog, Settings2, Tv, Users } from 'lucide-react';
import { api } from '../lib/api';
import { useAuth } from '../lib/auth';
import { useI18n } from '../lib/i18n';
import { dateTime, fixed, fmtBytes, fmtRelative, fmtUptime } from '../lib/format';
import { linkSpeed } from '../lib/viz';
import { useStreams } from '../lib/queries';
import type { Stream } from '../lib/types';
import { ChannelStatusBadge } from './ChannelStatusBadge';
import { useListParams } from '../lib/listState';
import {
  PROC_FILTERS, countProcStates, filterProcChannels, fmtBps, medianFirstPicture, reasonKey, sourceText,
  type ProcChannel, type ProcFilter, type ProcJob, type ProcProcess, type ProcessView,
} from '../lib/engineStatus';
import {
  NIC_IGNORE, loadAdvice, nicBusy, nicPct, nicSpeed, parseMbps, serverHost, serverState, sortDisks, vodUse, type CarriedChannel, type LoadPoint,
} from '../lib/serverPage';
import { DiskCell } from './EngineDashboard';
import { ENGINE_KEY, type EngineServer } from './EngineSettings';
import { useServerActions } from './EngineServersPage';
import { IPLine } from './ServerParts';
import { CertificateCard, ServerIssueList } from './ServerIssues';
import { AddressesTab } from './ServerAddresses';
import { PreferCard } from './ServerPrefer';
import { TranscodingCard } from './ServerTranscoding';
import { MoveChannelsCard } from './ServerMoveChannels';
import { ServerVitalsRow, stateTone, useStateWord } from './ServerVitals';
import {
  Alert, BackLink, Badge, Button, Card, CardBody, CardFooter, CardHeader, DataTable, EmptyState, EntityHeader, Field, Input,
  KeyValue, KeyValueList, SearchInput, Segmented, Skeleton, StatCard, StatusDot, Switch, Tabs, Toolbar, UsageBar, useConfirm,
  useToast, useToastError, type Column, type Tone,
} from '../components/ui';

const ServerCharts = lazy(() => import('./ServerCharts'));

// A server's page (#145, K-228; the process view #73, plan 21 §9): its header (name,
// role, state, addresses with their countries, agent, uptime) and three tabs –
// Overview (CPU, RAM, disk and network over the last 24 hours, its disks and storage),
// Settings (name, addresses, limits, drain, SSH), Addresses (its play
// addresses and proxy servers, #190, #191; ServerAddresses.tsx) and Processes (from
// its latest report: channels with their state, source and process, the agent and its
// worker processes with their memory, and the VOD imports).

type Tab = 'overview' | 'settings' | 'addresses' | 'processes';
const TABS: Tab[] = ['overview', 'settings', 'addresses', 'processes'];
const KEEP_TAB = ['tab'] as const;

const chTone: Record<ProcChannel['state'], Tone> = { running: 'success', starting: 'neutral', down: 'danger' };

/** A channel's state on the server, in the words of the channel list (s: the channel, which names the mode). */
function ChannelStateBadge({ state, reason, s }: { state: ProcChannel['state']; reason?: string; s?: Stream }) {
  const { t } = useI18n();
  const why = reason ? t(reasonKey(reason as ProcChannel['reason'])) : undefined;
  return <span title={why}>{s ? <ChannelStatusBadge s={s} status={state === 'running' ? 'online' : state} />
    : <Badge tone={chTone[state]} dot={state === 'running'}>{t(`admin.ch2_${state}`)}</Badge>}</span>;
}

/** The Processes tab: what runs on the server now (#73), from its latest report. */
function ServerProcesses({ id }: { id: string }) {
  const { t } = useI18n();
  const nav = useNavigate();
  const l = useListParams(PROC_FILTERS, { keep: KEEP_TAB as unknown as string[] });
  const q = useQuery({ queryKey: ['engine-processes', id], queryFn: () => api<ProcessView>('GET', `/api/admin/engine/servers/${id}/processes`),
    refetchInterval: 5_000, retry: false });
  const v = q.data;
  const streams = useStreams().data;
  const byId = useMemo(() => new Map((streams ?? []).map((x) => [x.id, x])), [streams]);
  const s = v?.server;
  const counts = countProcStates(v?.channels ?? []);
  const rows = filterProcChannels(v?.channels ?? [], l.f as ProcFilter, l.q);
  const memory = (v?.processes ?? []).reduce((a, p) => a + (p.rss_bytes ?? 0), 0);
  const median = medianFirstPicture(v?.channels ?? []);
  const live = s?.state === 'up' || s?.state === 'draining';

  const chCols: Column<ProcChannel>[] = [
    { key: 'name', header: t('admin.col_channel'), sortValue: (c) => c.name.toLowerCase(),
      cell: (c) => <div className="min-w-0"><p className="truncate font-medium text-text">{c.name}</p>
        {c.state === 'down' && c.reason && <p className="truncate text-xs text-danger">{t(reasonKey(c.reason))}</p>}</div> },
    { key: 'state', header: t('admin.col_status'), sortValue: (c) => ['down', 'starting', 'running'].indexOf(c.state),
      cell: (c) => <ChannelStateBadge state={c.state} reason={c.reason} s={byId.get(c.stream_id)} /> },
    { key: 'source', header: t('admin.proc_col_source'), hideBelow: 'sm', sortValue: (c) => c.source,
      cell: (c) => { const [k, a] = sourceText(c.source, c.sources); return c.source > 0 ? <Badge tone="warning">{t(k, a)}</Badge> : <span className="text-text-2">{t(k, a)}</span>; } },
    { key: 'uptime', header: t('admin.proc_col_uptime'), align: 'right', hideBelow: 'md', sortValue: (c) => c.uptime_s,
      cell: (c) => <span className="tabular-nums text-text-2">{c.uptime_s > 0 ? fmtUptime(c.uptime_s) : '–'}</span> },
    { key: 'restarts', header: <span title={t('admin.proc_restarts_hint')}>{t('admin.proc_col_restarts')}</span>, title: t('admin.proc_col_restarts'),
      align: 'right', hideBelow: 'md', sortValue: (c) => c.restarts_24h,
      cell: (c) => <span className={c.restarts_24h > 0 ? 'tabular-nums text-warning' : 'tabular-nums text-text-2'} title={c.last_failure || undefined}>{c.restarts_24h}</span> },
    { key: 'first', header: <span title={t('admin.proc_first_hint')}>{t('admin.proc_col_first')}</span>, title: t('admin.proc_col_first'),
      align: 'right', hideBelow: 'md', sortValue: (c) => c.first_picture_ms ?? 0,
      cell: (c) => <span className="tabular-nums text-text-2">{c.first_picture_ms ? `${fixed(c.first_picture_ms / 1000, 1)} s` : '–'}</span> },
    { key: 'viewers', header: t('admin.col_viewers'), align: 'right', sortValue: (c) => c.viewers, cell: (c) => <span className="tabular-nums">{c.viewers}</span> },
    { key: 'bitrate', header: t('admin.col_bitrate'), align: 'right', hideBelow: 'lg', sortValue: (c) => c.in_bps,
      cell: (c) => <span className="tabular-nums text-text-2">{c.state === 'running' ? fmtBps(c.in_bps) : '–'}</span> },
    { key: 'process', header: t('admin.proc_col_process'), hideBelow: 'lg', sortValue: (c) => c.worker_pid ?? 0,
      cell: (c) => <span className="text-text-2">{c.worker_pid ? t('admin.proc_worker', { pid: c.worker_pid }) : t('admin.proc_agent')}</span> },
  ];
  const procCols: Column<ProcProcess>[] = [
    { key: 'kind', header: t('admin.proc_col_process'), cell: (p) => <span className="font-medium text-text">{p.kind === 'agent' ? t('admin.proc_agent') : t('admin.proc_worker_plain')}</span> },
    { key: 'pid', header: t('admin.proc_col_pid'), align: 'right', cell: (p) => <span className="tabular-nums text-text-2">{p.pid}</span> },
    { key: 'channels', header: t('admin.proc_col_channels'), align: 'right', cell: (p) => <span className="tabular-nums">{p.channels}</span> },
    { key: 'sessions', header: t('admin.proc_col_sessions'), align: 'right', hideBelow: 'sm', cell: (p) => <span className="tabular-nums text-text-2">{p.kind === 'worker' ? p.sessions ?? 0 : '–'}</span> },
    { key: 'memory', header: t('admin.proc_col_memory'), align: 'right', cell: (p) => <span className="tabular-nums">{p.rss_bytes ? fmtBytes(p.rss_bytes) : '–'}</span> },
  ];
  const jobCols: Column<ProcJob>[] = [
    { key: 'name', header: t('admin.proc_col_file'), cell: (j) => <div className="min-w-0"><p className="truncate font-medium text-text">{j.name}</p>
      {j.error && <p className="truncate text-xs text-danger" title={j.error}>{j.error}</p>}</div> },
    { key: 'stage', header: t('admin.proc_col_stage'), hideBelow: 'sm', cell: (j) => <span className="text-text-2">{j.stage}</span> },
    { key: 'state', header: t('admin.col_status'), cell: (j) => j.error ? <Badge tone="danger">{t('admin.proc_job_failed')}</Badge>
      : j.running ? <Badge tone="info" dot>{t('admin.proc_job_running')}</Badge> : <Badge tone="neutral">{t('admin.proc_job_waiting')}</Badge> },
  ];

  return (
    <div className="space-y-5">
      <p className="max-w-3xl text-sm text-text-2">{t('admin.proc_desc')}</p>
      {q.error && <Alert tone="danger">{(q.error as Error).message}</Alert>}
      {v && live && !v.detail && <Alert tone="warning">{t('admin.proc_old_agent', { n: s?.protocol ?? 0 })}</Alert>}

      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <StatCard label={t('admin.es_viewers')} icon={<Tv />} accent="blue" loading={!v} value={live ? s!.viewers : '–'}
          sub={live && t('admin.proc_channels_n', { n: counts.running })} />
        <StatCard label={t('admin.dash_traffic')} icon={<ServerCog />} accent="violet" loading={!v} value={live ? fmtBps(s!.out_bps) : '–'}
          sub={live && s!.in_bps != null ? t('admin.dash_traffic_in', { v: fmtBps(s!.in_bps) }) : undefined} />
        <StatCard label={t('admin.proc_memory')} icon={<Cpu />} accent="teal" loading={!v} value={memory > 0 ? fmtBytes(memory) : '–'}
          sub={v && v.processes.length > 0 ? t('admin.proc_processes_n', { n: v.processes.length }) : undefined} />
        <StatCard label={t('admin.dash_disk')} icon={<FileVideo />} accent="orange" loading={!v} value={s ? <DiskCell s={s} /> : '–'}
          sub={s?.agent_version ? `${t('admin.es_version')} ${s.agent_version}` : undefined} />
      </div>

      <Card>
        <CardHeader icon={<Tv />} title={t('admin.proc_channels')} description={median == null ? t('admin.proc_channels_desc')
          : `${t('admin.proc_channels_desc')} ${t('admin.proc_first_median', { s: fixed(median / 1000, 1) })}`} />
        <Toolbar>
          <Segmented<ProcFilter> value={l.f as ProcFilter} onChange={l.setF} fit options={PROC_FILTERS.map((f) => ({
            value: f, count: counts[f], label: f === 'all' ? t('admin.proc_f_all') : t(`admin.ch2_${f}`) }))} />
          <SearchInput value={l.q} onChange={l.setQ} placeholder={t('admin.proc_search')} className="sm:ml-auto" />
        </Toolbar>
        <DataTable rows={v ? rows : undefined} loading={q.isLoading} columns={chCols} rowKey={(c) => c.id} defaultSort={{ key: 'state', dir: 'asc' }}
          onRowClick={(c) => c.stream_id && nav(`/channels/${c.stream_id}`)} rowHref={(c) => (c.stream_id ? `/channels/${c.stream_id}` : '')}
          empty={l.filtered ? <EmptyState icon={<Tv />} title={t('admin.no_results')} />
            : <EmptyState icon={<Tv />} title={t('admin.proc_channels_empty')} description={t('admin.proc_channels_empty_desc')} />} />
      </Card>

      <div className="grid gap-5 xl:grid-cols-2">
        <Card>
          <CardHeader icon={<Cpu />} title={t('admin.proc_processes')} description={t('admin.proc_processes_desc')} />
          <DataTable rows={v?.processes} loading={q.isLoading} columns={procCols} rowKey={(p) => p.pid} pageSize={0}
            empty={<EmptyState icon={<Cpu />} title={t('admin.proc_processes_empty')} />} />
        </Card>
        <Card>
          <CardHeader icon={<FileVideo />} title={t('admin.proc_jobs')} description={t('admin.proc_jobs_desc')} />
          <DataTable rows={v?.jobs} loading={q.isLoading} columns={jobCols} rowKey={(j) => j.id} pageSize={20}
            empty={<EmptyState icon={<FileVideo />} title={t('admin.proc_jobs_empty')} />} />
        </Card>
      </div>
    </div>
  );
}

interface ServerPage { server: EngineServer; protocol: number }

/**
 * A tab's row: the main card (2/3) and the side cards (1/3), aligned and equal in height
 * (the owner's rule of 13 Dec 2026: boxes of a row start and end on one line).
 */
function Row({ main, side }: { main: ReactNode; side: ReactNode }) {
  return (
    <div className="grid items-stretch gap-5 lg:grid-cols-3">
      <div className="min-w-0 lg:col-span-2">{main}</div>
      <div className="flex min-w-0 flex-col gap-5 [&>*:last-child]:flex-1">{side}</div>
    </div>
  );
}

/** The channels a server carries and its part in each (#188): reads the source, pulls from a parent, or reads the
 *  source because its parent cannot be reached. */
function CarriedCard({ s }: { s: EngineServer }) {
  const { t } = useI18n();
  const nav = useNavigate();
  const list = s.detail?.channels;
  const cols: Column<CarriedChannel>[] = [
    { key: 'name', header: t('admin.col_channel'), sortValue: (c) => c.name.toLowerCase(),
      cell: (c) => <span className="truncate font-medium text-text">{c.name || `#${c.id}`}</span> },
    { key: 'role', header: t('admin.srv_ch_col_role'), sortValue: (c) => c.role, cell: (c) => <CarriedRole c={c} /> },
    { key: 'records', header: t('admin.srv_ch_col_records'), hideBelow: 'sm', align: 'right',
      cell: (c) => (c.timeshift ? <Badge tone="info">{t('admin.srv_ch_records')}</Badge> : <span className="text-muted">–</span>) },
  ];
  return (
    <Card className="h-full">
      <CardHeader icon={<Network />} accent="teal" title={t('admin.srv_ch_title')} description={t('admin.srv_ch_desc')} />
      <DataTable rows={list} loading={!s.detail} columns={cols} rowKey={(c) => c.id} pageSize={10} defaultSort={{ key: 'name', dir: 'asc' }}
        onRowClick={(c) => nav(`/channels/${c.id}`)} rowHref={(c) => `/channels/${c.id}`}
        empty={<EmptyState icon={<Tv />} title={t('admin.srv_ch_empty')} description={t(s.role === 'main' ? 'admin.srv_ch_empty_main' : 'admin.srv_ch_empty_desc')} />} />
    </Card>
  );
}

/** A server's part in a channel's tree, in words. */
export function CarriedRole({ c }: { c: Pick<CarriedChannel, 'role' | 'parent_name' | 'parent' | 'encoder'> }) {
  const { t } = useI18n();
  if (c.role === 'relay') return <span className="text-text-2">{t('admin.srv_ch_role_relay', { name: c.parent_name || `#${c.parent}` })}</span>;
  if (c.role === 'fallback') return <Badge tone="warning">{t('admin.srv_ch_role_fallback')}</Badge>;
  return <Badge tone="neutral">{c.encoder ? t('admin.srv_ch_role_encoder') : t('admin.srv_ch_role_source')}</Badge>;
}

/** The link to the panel (#188): drops in the last hour, since when it is up, the last report, the ping. */
function LinkCard({ s }: { s: EngineServer }) {
  const { t, lang } = useI18n();
  const l = s.detail?.link;
  const flaps = l?.flaps ?? 0;
  return (
    <Card className="h-full">
      <CardHeader icon={<Cable />} accent="blue" title={t('admin.srv_link_title')} description={t('admin.srv_link_desc')} />
      <CardBody>
        <KeyValueList>
          <KeyValue label={t('admin.srv_link_flaps')}>
            <span className={flaps >= 3 ? 'font-semibold tabular-nums text-warning' : 'tabular-nums'}>{flaps}</span>
          </KeyValue>
          <KeyValue label={t('admin.srv_link_up')}>{l?.up_since ? fmtRelative(l.up_since, lang) : '–'}</KeyValue>
          <KeyValue label={t('admin.es_last_report')}>{l?.last_contact ? fmtRelative(l.last_contact, lang) : '–'}</KeyValue>
          <KeyValue label={t('admin.srv2_col_ping')}><span className="tabular-nums">{s.ping_ms != null ? `${s.ping_ms} ms` : '–'}</span></KeyValue>
          <KeyValue label={t('admin.srv_link_relay')}><span className="tabular-nums">{l?.relay_rtt_ms != null ? `${l.relay_rtt_ms} ms` : '–'}</span></KeyValue>
          <KeyValue label={t('admin.srv_link_last_drop')}>{l?.last_drop ? fmtRelative(l.last_drop, lang) : '–'}</KeyValue>
          {l?.ingest && (
            <KeyValue label={t('admin.srv_ingest')}>
              <span className="block tabular-nums whitespace-normal">{t('admin.srv_ingest_ports', { srt: l.ingest.srt_port, rtmp: l.ingest.rtmp_port })}</span>
              {l.ingest.receiving > 0 && <span className="block text-xs text-muted">{t('admin.srv_ingest_receiving', { n: l.ingest.receiving })}</span>}
              {Object.entries(l.ingest.errors ?? {}).map(([proto, error]) => (
                <span key={proto} className="block text-xs break-words whitespace-normal text-danger">{t('admin.srv_ingest_error', { proto: proto.toUpperCase(), error })}</span>
              ))}
            </KeyValue>
          )}
        </KeyValueList>
      </CardBody>
    </Card>
  );
}

/** The Overview tab: the resource charts, the disks and storage, a few facts; the channels it carries and its link. */
function Overview({ s }: { s: EngineServer }) {
  const { t } = useI18n();
  const hist = useQuery({ queryKey: ['engine-server-load', s.id], queryFn: () => api<{ points: LoadPoint[] }>('GET', `/api/admin/engine/servers/${s.id}/load`),
    refetchInterval: 60_000 });
  const points = hist.data?.points ?? [];
  const busy = s.connected && nicBusy(s);
  const advice = loadAdvice(points);
  const disks = sortDisks(s.host?.disks);
  const st = s.detail?.storage;
  const vod = vodUse(st);
  return (
    <div className="space-y-5">
    <Row
      main={<Card className="h-full">
        <CardHeader icon={<Activity />} accent="blue" title={t('admin.srv_res_title')} description={t('admin.srv_res_desc')} />
        <CardBody className="space-y-4">
          {hist.isLoading ? <Skeleton className="h-72" /> : points.length === 0 ? (
            <EmptyState icon={<Activity />} title={t('admin.srv_res_empty')}
              description={s.enrolled && s.protocol > 0 && s.protocol < 17 ? t('admin.srv_res_old', { n: s.protocol }) : t('admin.srv_res_empty_desc')} />
          ) : <Suspense fallback={<Skeleton className="h-72" />}><ServerCharts points={points} /></Suspense>}
          {advice && (advice.tight || !busy) && <Alert tone={advice.tight ? 'warning' : 'info'}>
            {t(advice.tight ? 'admin.srv_adv_tight' : 'admin.srv_adv_room', { what: t(`admin.srv_adv_${advice.what}`), pct: advice.pct, n: advice.viewers, time: dateTime(advice.at) })}
            {advice.tight && ` ${t(`admin.srv_iss_${advice.what}_busy_fix`)}`}
          </Alert>}
          {busy && <p className="text-xs text-muted">{t('admin.srv_nic_busy', { pct: Math.round(nicPct(s) ?? 0), n: nicSpeed(s).mbps })}</p>}
        </CardBody>
      </Card>}
      side={<>
        <CertificateCard c={s.cert} />
        <Card className="h-full">
          <CardHeader icon={<HardDrive />} accent="orange" title={t('admin.srv_storage')} />
          <CardBody className="space-y-4">
            {disks.length === 0 && !vod && !st?.record_disk && <p className="text-sm text-muted">{s.connected && s.protocol > 0 && s.protocol < 18 ? t('admin.srv_disks_old') : '–'}</p>}
            {disks.map((d) => <UsageBar key={d.mount} size="md" label={<span className="font-mono text-xs">{d.mount}</span>} value={d.used} max={d.total}
              sub={t('admin.srv_used_of', { used: fmtBytes(d.used), total: fmtBytes(d.total) })} />)}
            {(vod || st?.record_disk) && <div className={disks.length ? 'space-y-4 border-t border-border pt-5' : 'space-y-4'}>
              {vod && <UsageBar size="md" label={t(vod.kind === 'library' ? 'admin.srv_vod_library' : 'admin.srv_vod_cache')} value={vod.used} max={vod.total}
                sub={t('admin.srv_used_of', { used: fmtBytes(vod.used), total: fmtBytes(vod.total) })} />}
              {st?.record_disk && <UsageBar size="md" label={t('admin.srv_record_disk')} value={st.record_pct} max={100}
                sub={`${Math.round(st.record_pct)} % · ${t('admin.srv_free', { free: fmtBytes(st.record_free) })}${st.recording ? ` · ${t('admin.srv_recording_n', { n: st.recording })}` : ''}`} />}
            </div>}
          </CardBody>
        </Card>
      </>} />
    <Row main={<CarriedCard s={s} />} side={<LinkCard s={s} />} />
    {s.role !== 'proxy' && <TranscodingCard s={s} />}
    </div>
  );
}

/**
 * The card speed's hint (#189): the speed the agent detected and whether the typed value overrides it ("Use detected"
 * empties the field), a virtual card's speed (not used), the detected speed ignored by the operator ("Ignore":
 * nic_mbps -1), or, when the card names no speed, a request for the provider's port speed.
 */
function NicHint({ s, typed, ignored, ro, onUseDetected, onIgnore }: {
  s: EngineServer; typed: number; ignored: boolean; ro: boolean; onUseDetected: () => void; onIgnore: () => void;
}) {
  const { t } = useI18n();
  const detected = s.host?.nic_mbps ?? 0;
  const btn = (label: string, onClick: () => void) => !ro && <>{' '}
    <button type="button" className="font-medium text-primary hover:underline" onClick={onClick}>{label}</button></>;
  if (ignored) return <>{t('admin.srv_nic_hint_ignored', { speed: detected > 0 ? linkSpeed(detected) : '–' })}{btn(t('admin.srv_nic_use_detected'), onUseDetected)}</>;
  if (typed > 0) {
    if (!(detected > 0)) return <>{t('admin.srv_nic_hint_manual')}</>;
    return <>{t('admin.srv_nic_hint_manual_detected', { speed: linkSpeed(detected) })}{typed !== detected && btn(t('admin.srv_nic_use_detected'), onUseDetected)}</>;
  }
  if (detected > 0 && s.host?.nic_virtual) return <>{t('admin.srv_nic_hint_virtual', { speed: linkSpeed(detected) })}</>;
  if (detected > 0) return <>{t('admin.srv_nic_hint_detected', { speed: linkSpeed(detected) })}{btn(t('admin.srv_nic_ignore'), onIgnore)}</>;
  if (!s.connected) return <>{t('admin.srv_nic_mbps_hint')}</>;
  return <>{t('admin.srv_nic_hint_unknown')}</>;
}

/** The Settings tab: the server's own settings, its drain and SSH (with Update agent…). */
function SettingsTab({ s, onInstall }: { s: EngineServer; onInstall: () => void }) {
  const { t } = useI18n();
  const { canWrite } = useAuth();
  const qc = useQueryClient();
  const toast = useToast();
  const toastError = useToastError();
  const main = s.role === 'main';
  const init = () => ({ name: s.name, play: s.play_url, relay: s.relay_addr, capacity: String(s.capacity || ''), max: String(s.max_mbps || ''),
    nic: s.nic_mbps > 0 ? String(s.nic_mbps) : '', ign: s.nic_mbps === NIC_IGNORE ? '1' : '' });
  const [f, setF] = useState(init);
  const [busy, setBusy] = useState(false);
  const [draining, setDraining] = useState(false);
  const [forgetting, setForgetting] = useState(false);
  const confirm = useConfirm();
  // a save elsewhere (or the 5-second refresh after a save) brings the stored values back
  const key = `${s.name}|${s.play_url}|${s.relay_addr}|${s.capacity}|${s.max_mbps}|${s.nic_mbps}`;
  useEffect(() => { setF(init()); }, [key]); // eslint-disable-line react-hooks/exhaustive-deps
  const set = (k: keyof typeof f) => (e: ChangeEvent<HTMLInputElement>) => setF({ ...f, [k]: e.target.value });
  const capacity = parseMbps(f.capacity), max = parseMbps(f.max), nic = parseMbps(f.nic);
  const dirty = JSON.stringify(f) !== JSON.stringify(init());
  const valid = !!f.name.trim() && (main || !!f.play.trim()) && capacity != null && capacity <= 1_000_000 && max != null && nic != null;
  const save = async () => {
    setBusy(true);
    try {
      await api('PUT', `/api/admin/engine/servers/${s.id}`, { name: f.name.trim(), play_url: f.play.trim(), relay_addr: f.relay.trim(), capacity, max_mbps: max, nic_mbps: f.ign ? NIC_IGNORE : nic });
      await qc.invalidateQueries({ queryKey: ['engine-server', String(s.id)] });
      await qc.invalidateQueries({ queryKey: ENGINE_KEY });
      toast(t('admin.srv_saved'));
    } catch (e) { toastError(e); } finally { setBusy(false); }
  };
  const drain = async (on: boolean) => {
    setDraining(true);
    try {
      await api('PUT', `/api/admin/engine/servers/${s.id}/drain`, { drain: on });
      await qc.invalidateQueries({ queryKey: ['engine-server', String(s.id)] });
      await qc.invalidateQueries({ queryKey: ENGINE_KEY });
      toast(t(on ? 'admin.srv_drain_on' : 'admin.srv_drain_off', { name: s.name }));
    } catch (e) { toastError(e); } finally { setDraining(false); }
  };
  // a reinstalled server shows a new SSH key: the saved one is forgotten, the next update takes the new one
  const forgetKey = async () => {
    const ok = await confirm({ title: t('admin.srv_ssh_forget_title', { name: s.name }), description: t('admin.srv_ssh_forget_desc'),
      confirmLabel: t('admin.srv_ssh_forget_go'), cancelLabel: t('admin.cancel'), danger: true });
    if (!ok) return;
    setForgetting(true);
    try {
      await api('DELETE', `/api/admin/engine/servers/${s.id}/ssh-key`);
      await qc.invalidateQueries({ queryKey: ['engine-server', String(s.id)] });
      await qc.invalidateQueries({ queryKey: ENGINE_KEY });
      toast(t('admin.srv_ssh_forget_done'));
    } catch (e) { toastError(e); } finally { setForgetting(false); }
  };
  const ro = !canWrite || s.status === 'cancelled';
  return (
    <div className="space-y-5">
    <Row
      main={<Card className="h-full">
        <form onSubmit={(e) => { e.preventDefault(); if (dirty && valid) void save(); }}>
          <CardHeader icon={<Settings2 />} accent="blue" title={t('admin.srv_settings')} description={t('admin.srv_settings_desc')} />
          <CardBody className="space-y-5">
            <div className="grid items-start gap-4 md:grid-cols-2">
              <Field label={t('admin.name')} className="md:col-span-2">{(id) => <Input id={id} value={f.name} maxLength={100} disabled={ro} onChange={set('name')} />}</Field>
              <Field label={t('admin.es_play_url')} hint={main ? t('admin.srv_main_play_hint') : t('admin.es_play_url_hint')}>
                {(id) => <Input id={id} value={f.play} disabled={ro} placeholder={main ? s.play_at || 'https://panel.example.com' : 'https://lb1.example.com'} onChange={set('play')} />}
              </Field>
              <Field label={t('admin.es_relay_addr')} hint={main ? t('admin.srv_main_relay_hint') : t('admin.es_relay_addr_hint')}>
                {(id) => <Input id={id} value={f.relay} disabled={ro} placeholder={main ? 'panel.example.com:8445' : 'lb1.example.com:443'} onChange={set('relay')} />}
              </Field>
            </div>
            <div className="space-y-4 border-t border-border pt-5">
              <h3 className="text-sm font-semibold text-text">{t('admin.srv_limits')}</h3>
              <div className="grid items-start gap-4 md:grid-cols-3">
                <Field label={t('admin.srv_max_viewers')} hint={t('admin.srv_max_viewers_hint')}>
                  {(id) => <Input id={id} inputMode="numeric" value={f.capacity} disabled={ro} placeholder="0" onChange={set('capacity')} className="tabular-nums" />}
                </Field>
                <Field label={t('admin.srv_max_mbps')} hint={t('admin.srv_max_mbps_hint')}>
                  {(id) => <Input id={id} inputMode="numeric" value={f.max} disabled={ro} placeholder="0" onChange={set('max')} className="tabular-nums" trailing="Mbit/s" />}
                </Field>
                <Field label={t('admin.srv_nic_mbps')} hint={<NicHint s={s} typed={nic ?? 0} ignored={!!f.ign} ro={ro}
                  onUseDetected={() => setF({ ...f, nic: '', ign: '' })} onIgnore={() => setF({ ...f, nic: '', ign: '1' })} />}>
                  {(id) => <Input id={id} inputMode="numeric" value={f.nic} disabled={ro || !!f.ign}
                    placeholder={s.host?.nic_mbps && !s.host.nic_virtual && !f.ign ? String(s.host.nic_mbps) : '0'}
                    onChange={set('nic')} className="tabular-nums" trailing="Mbit/s" />}
                </Field>
              </div>
            </div>
          </CardBody>
          {!ro && <CardFooter className="flex items-center justify-end gap-2">
            {dirty && <Button type="button" onClick={() => setF(init())}>{t('ui.discard')}</Button>}
            <Button type="submit" variant="primary" icon={<Save />} loading={busy} disabled={!dirty || !valid}>{t('admin.save')}</Button>
          </CardFooter>}
        </form>
      </Card>}
      side={<>
        <Card>
          <CardHeader icon={<Users />} accent="teal" title={t('admin.srv_new_viewers')} />
          <CardBody className="space-y-4">
            <Switch checked={s.drain} disabled={ro || draining || s.status === 'cancelled'} onChange={(v) => void drain(v)}
              label={t('admin.srv_drain')} description={t('admin.srv_drain_desc')} />
            {s.draining && !s.drain && <p className="text-xs text-muted">{t('admin.srv_drain_agent')}</p>}
          </CardBody>
        </Card>
        {s.role !== 'proxy' && <MoveChannelsCard s={s} disabled={!canWrite} />}
        <Card>
          <CardHeader icon={<KeyRound />} accent="slate" title={t('admin.srv_ssh')} />
          <CardBody className="space-y-4">
            {s.ssh_host ? <>
              <KeyValueList>
                <KeyValue label={t('admin.srv_ssh_host')} mono>{s.ssh_host}</KeyValue>
                <KeyValue label={t('admin.srv_ssh_port')} mono>{s.ssh_port}</KeyValue>
                <KeyValue label={t('admin.srv_ssh_key')} mono><span className="break-all">{s.detail?.host_key_fp || '–'}</span></KeyValue>
              </KeyValueList>
              {s.detail?.host_key_fp && s.ssh_key_first_use && <p className="text-xs text-muted">{t('admin.srv_ssh_key_first_use')}</p>}
              {s.detail?.host_key_fp && !main && canWrite && s.status !== 'cancelled' &&
                <Button variant="secondary" loading={forgetting} onClick={() => void forgetKey()}>{t('admin.srv_ssh_forget')}</Button>}
              {!main && canWrite && s.status !== 'cancelled' && <Button icon={<Download />} onClick={onInstall}>{t('admin.srv_update_dots')}</Button>}
            </> : <p className="text-sm text-muted">{main ? t('admin.srv_ssh_main') : t('admin.srv_ssh_none')}</p>}
          </CardBody>
        </Card>
      </>} />
    {s.role !== 'proxy' && <PreferCard s={s} />}
    </div>
  );
}

export function EngineServerPage() {
  const { t, lang } = useI18n();
  const { canWrite } = useAuth();
  const nav = useNavigate();
  const { id = '' } = useParams();
  const [params, setParams] = useSearchParams();
  const tab: Tab = TABS.find((x) => x === params.get('tab')) ?? 'overview';
  const q = useQuery({ queryKey: ['engine-server', id], queryFn: () => api<ServerPage>('GET', `/api/admin/engine/servers/${id}`),
    refetchInterval: 5_000, retry: false });
  const actions = useServerActions(() => nav('/servers'));
  const stateWord = useStateWord();
  const s = q.data?.server;
  if (q.error && !s) return <div className="space-y-5"><BackLink to="/servers">{t('admin.nav_servers')}</BackLink><Alert tone="danger">{(q.error as Error).message}</Alert></div>;
  if (!s) return <div className="space-y-5"><BackLink to="/servers">{t('admin.nav_servers')}</BackLink><Skeleton className="h-40" /><Skeleton className="h-80" /></div>;
  const ips = s.ips ?? [];
  const shown = serverHost(s);
  const host = shown && !ips.some((x) => x.ip === shown) ? shown : ''; // the address is in IP addresses already
  const meta = [s.role === 'main' ? `${t('admin.srv_role_main')} · ${t('admin.srv_main_sub')}` : s.role === 'proxy' ? t('admin.srv_role_proxy') : t('admin.srv_role_lb'), host].filter(Boolean).join(' · ');
  return (
    <div className="space-y-5">
      <BackLink to="/servers">{t('admin.nav_servers')}</BackLink>
      {q.error && <Alert tone="warning">{(q.error as Error).message}</Alert>}
      <EntityHeader title={s.name} icon={<ServerCog />} badges={<StatusDot tone={stateTone[serverState(s)]} pulse={serverState(s) === 'up'} label={stateWord(s)} />}
        meta={meta} more={canWrite ? actions.items(s) : undefined}
        facts={[
          { label: t('admin.srv_ips'), value: ips.length ? <span className="flex flex-col gap-0.5">{ips.slice(0, 3).map((x) => <IPLine key={x.ip} ip={x} />)}
            {ips.length > 3 && <span className="text-xs text-muted" title={ips.slice(3).map((x) => x.ip).join('\n')}>{t('admin.srv_ips_more', { n: ips.length - 3 })}</span>}</span> : '–' },
          { label: t('admin.srv_col_channels'), value: <span className="tabular-nums">{s.connected ? s.channels_running : '–'}</span> },
          { label: t('admin.es_last_report'), value: s.last_report_at ? fmtRelative(s.last_report_at, lang) : '–' },
        ]}>
        {s.status !== 'cancelled' && !s.enrolled && <Alert tone="info">{t(s.role === 'main' ? 'admin.srv_page_main_waiting' : 'admin.srv_page_pending')}</Alert>}
        {s.enrolled && !s.connected && s.status !== 'cancelled' && !s.issues?.some((i) => i.kind === 'away') && <Alert tone="danger">
          {s.last_report_at ? t('admin.proc_away', { when: fmtRelative(s.last_report_at, lang) }) : t('admin.proc_not_live')}</Alert>}
        <ServerIssueList s={s} onUpdate={canWrite && s.status !== 'cancelled' ? () => actions.update(s) : undefined} />
        {s.connected && <ServerVitalsRow s={s} />}
      </EntityHeader>
      <Tabs<Tab> value={tab} onChange={(v) => setParams(v === 'overview' ? {} : { tab: v }, { replace: true })} items={[
        { value: 'overview', label: t('admin.srv_tab_overview'), icon: <Activity /> },
        { value: 'settings', label: t('admin.srv_tab_settings'), icon: <Settings2 /> },
        { value: 'addresses', label: t('admin.srv_tab_addresses'), icon: <Globe />,
          count: (s.detail?.addresses ?? []).filter((a) => a.enabled && a.state === 'failed').length || undefined },
        { value: 'processes', label: t('admin.srv_tab_processes'), icon: <Cpu />, count: s.connected ? s.channels_running : undefined },
      ]} />
      {tab === 'overview' && <Overview s={s} />}
      {tab === 'settings' && <SettingsTab s={s} onInstall={() => actions.update(s)} />}
      {tab === 'addresses' && <AddressesTab s={s} />}
      {tab === 'processes' && <ServerProcesses id={id} />}
      {actions.dialogs}
    </div>
  );
}
