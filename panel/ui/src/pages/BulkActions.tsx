import { isResellerRole } from '../lib/types';
import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { Antenna, Network, RefreshCcw, CalendarClock, Clock, CirclePause, ShieldAlert, CirclePlay, Eye, EyeOff, FolderTree, Languages, MoreHorizontal, Package as PackageIcon, RotateCcw, TimerReset, Trash2, UserCog, Users, Power, Square, History, Link2, MonitorCog, MonitorSmartphone, SlidersHorizontal, Radio } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { BULK_SYNC_MAX, OWN_PACKAGE, startBulkJob, useAccounts, useBouquets, useBulk, useBulkJobs, useCategories, useInvalidateBulk, useLineQuote, usePackages, useProviders, boxCount, type BoxChannel, type BulkJob, type BulkResult, type StartPassState } from '../lib/queries';
import { BulkJobModal, UnclearNote } from './BulkJob';
import { api, noAnswer } from '../lib/api';
import { BoxActionFields, BoxMessageFields, WAIT_DEFAULT, type BoxAction } from './BoxMessages';
import { startText } from './StartReasons';
import { ServerTree, useEngineServers, type EngineServer } from './ChannelEngineServers';
import { normaliseTree, type SourceMode, type TreeRow } from '../lib/serverTree';
import { ARCHIVE_DAYS } from './ChannelAdvanced';
import { BulkAdvancedDialog } from './BulkAdvanced';
import { SetModeDialog } from './ChannelMode';
import { OffsetSelect } from './EPGPicker';
import { RESTART_OFF, RestartScheduleFields } from './StreamRestart';
import type { Package, RestartSchedule } from '../lib/types';
import { Lock } from 'lucide-react';
import { BulkRulesDialog } from './BulkRules';
import { LinePrice, packageLabel, quoteReady } from './LinePrice';
import { bouquetHint } from '../lib/bouquets';
import { endOfPickedDay } from '../lib/linePatch';
import { LANGUAGES } from '../lib/languages';
import { Alert, BulkBar, Button, Menu, Modal, Field, Input, NumberInput, CheckList, Segmented, Select, errorMessage, toDateInput, useConfirm, useToast, type CheckOption } from '../components/ui';

type Kind = 'lines' | 'streams';

/** Toast for a bulk result; failures stay visible in a drawer (and stay selected). */
function useResult(kind: Kind, onFailed: (r: BulkResult) => void) {
  const { t } = useI18n();
  const toast = useToast();
  return (r: BulkResult) => {
    const never = r.never_expires ? ' ' + t('admin.bulk_never_expires', { n: r.never_expires }) : '';
    const noBox = (r.no_box ? ' ' + t('admin.bulk_no_box', { n: r.no_box }) : '') + (r.unchanged ? ' ' + t('admin.bulk_unchanged', { n: r.unchanged }) : '');
    const unclear = r.unclear_ids?.length ? ' ' + t(`admin.bulk_unclear_${kind}`, { n: r.unclear_ids.length }) : '';
    if (r.failed.length === 0 && !unclear) toast(t('admin.bulk_done', { n: r.ok }) + never + noBox);
    else {
      toast(`${t('admin.bulk_partial', { ok: r.ok, failed: r.failed.length })}.${never}${noBox}${unclear}${r.failed.length ? ' ' + t(`admin.bulk_failed_selected_${kind}`) : ''}`, 'error');
      onFailed(r);
    }
  };
}

/** kept: the failed ones are what stays selected. */
function FailedDrawer({ r, kind, kept, onClose }: { r: BulkResult; kind: Kind; kept: boolean; onClose: () => void }) {
  const { t } = useI18n();
  return (
    <Modal open onClose={onClose} title={t('admin.bulk_failed_title', { n: r.failed.length })} description={kept && r.failed.length > 0 && t(`admin.bulk_failed_selected_${kind}`)} footer={<Button onClick={onClose}>{t('admin.close')}</Button>}>
      <UnclearNote kind={kind} ids={r.unclear_ids} />
      <ul className="divide-y divide-border text-[13px]">
        {r.failed.map((f) => <li key={f.id} className="flex gap-3 py-1.5"><span className="w-20 shrink-0 font-mono text-muted">#{f.id}</span><span className="text-danger">{f.message || `HTTP ${f.status}`}</span></li>)}
      </ul>
    </Modal>
  );
}

type Dialog = { title: string; body: ReactNode; submit: () => Promise<void>; width?: number } | null;

/** Small form drawer used by the parameterised bulk actions. */
function ParamDrawer({ d, count, busy, blocked, onClose, onError }: { d: NonNullable<Dialog>; count: number; busy: boolean; blocked: boolean; onClose: () => void; onError: (e: unknown) => void }) {
  const { t } = useI18n();
  return (
    <Modal open onClose={onClose} onSubmit={() => d.submit().catch(onError)} title={d.title} description={t('admin.bulk_applies_to', { n: count })} width={d.width}
      footer={<><Button onClick={onClose}>{t('admin.cancel')}</Button><Button type="submit" variant="primary" loading={busy} disabled={blocked}>{t('admin.bulk_apply', { n: count })}</Button></>}>
      {d.body}
    </Modal>
  );
}

function ModeSwitch({ value, onChange, withSet = true }: { value: string; onChange: (v: string) => void; withSet?: boolean }) {
  const { t } = useI18n();
  return <Segmented value={value} onChange={onChange} options={[
    { value: 'add', label: t('admin.bulk_mode_add') }, { value: 'remove', label: t('admin.bulk_mode_remove') },
    ...(withSet ? [{ value: 'set', label: t('admin.bulk_mode_set') }] : []),
  ]} />;
}

function Act({ icon, children, onClick, danger, title, count }: { icon: ReactNode; children: ReactNode; onClick: () => void; danger?: boolean; title?: string; count?: number }) {
  return (
    <Button size="sm" variant={danger ? 'danger-ghost' : 'ghost'} icon={icon} onClick={onClick} title={title}>
      {children}{count !== undefined && <span className="tabular ml-0.5 rounded-full bg-surface-3 px-1.5 text-[11px] text-text-2">{count}</span>}
    </Button>
  );
}

const Sep = () => <span aria-hidden className="mx-1 h-5 w-px self-center bg-border" />;

/** What the selected channels are like, so the bar offers only what changes something. */
/** encoders: those whose source is the operator's own encoder (it sends to the first server of the channel's list). */
export interface StreamSelection { enabled: number; disabled: number; running: number; stopped: number; encoders?: number }

/**
 * Action bar + dialogs for selected channels or lines; vod: the VOD titles' list (playback instead of the live actions).
 * onSelect replaces the selection: after a partial failure only the records not changed stay in it, so doing the
 * action again never does it twice for the others.
 */
export function BulkActions({ kind, vod = false, ids, onClear, onSelect, selection, encoders }: {
  kind: Kind; vod?: boolean; ids: number[]; onClear: () => void; onSelect: (ids: number[]) => void; selection?: StreamSelection;
  /** of the selected channels, those with an own encoder, where there is no `selection` */
  encoders?: number;
}) {
  const { t } = useI18n();
  const { isStaff } = useAuth();
  const bulk = useBulk(kind);
  const invalidateBulk = useInvalidateBulk(kind);
  // A large selection runs as a background job: its progress window (also for a job still running when the page opens).
  const [job, setJob] = useState<string | null>(null);
  const [starting, setStarting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [unclear, setUnclear] = useState<number[] | null>(null); // sent, but no answer came
  const jobs = useBulkJobs(kind);
  const closedHere = useRef(new Set<string>());
  useEffect(() => {
    const running = jobs.data?.find((j) => j.state === 'running' && !closedHere.current.has(j.id));
    if (running) setJob((cur) => cur ?? running.id);
  }, [jobs.data]);
  const confirm = useConfirm();
  const toast = useToast();
  const [failed, setFailed] = useState<BulkResult | null>(null);
  const [failedKept, setFailedKept] = useState(false); // the failed ones are the selection
  const report = useResult(kind, (r) => { setFailed(r); setFailedKept(true); });
  const [dialog, setDialogState] = useState<Dialog>(null);
  const [blocked, setBlocked] = useState(false); // the dialog cannot be confirmed yet (its price is unknown or too high)
  const setDialog = (d: Dialog) => { setBlocked(false); setDialogState(d); };
  const [advanced, setAdvanced] = useState(false); // the Advanced options window (BulkAdvanced.tsx)
  const [setsMode, setSetsMode] = useState(false); // the Set mode window (ChannelMode.tsx)
  const ownJob = useRef(''); // the job started here with the selection of now
  const startedHere = useRef('');
  const [rules, setRules] = useState(false); // the Restrict access window of lines (BulkRules.tsx)
  const cats = useCategories();
  const bouquets = useBouquets();
  const providers = useProviders();
  const packages = usePackages();
  const accounts = useAccounts(isStaff && kind === 'lines');

  const serverNames = useMemo(() => new Map<number, string>(), []); // the stream servers' starts carry their names
  const engineServers = useEngineServers(); // null: the 2.0 engine is off
  const serversBusy = useRef(false);
  // A bulk start goes on in the background: follow it, then say how many came up (the others, with why, in the drawer).
  const follow = async (p: NonNullable<BulkResult['starting']>) => {
    toast(t('admin.bulk_starting', { n: p.total }));
    const until = new Date(p.until).getTime() + 10_000;
    let last: StartPassState | null = null;
    while (Date.now() < until) {
      await new Promise((ok) => setTimeout(ok, 3000));
      try { last = await api<StartPassState>('GET', `/api/admin/start-passes/${p.id}`); } catch { continue; }
      if (last.done >= last.total) break;
    }
    if (!last) return;
    const notOver = last.total - last.done;
    if (last.failed.length === 0 && notOver === 0) { toast(t('admin.bulk_started', { n: last.ok, total: last.total }), 'success'); return; }
    toast(t('admin.bulk_started_partial', { n: last.ok, total: last.total, failed: last.failed.length + notOver }), 'error');
    setFailedKept(false);
    if (last.failed.length) setFailed({ ok: last.ok, failed: last.failed.map((a) => ({ id: a.stream_id, status: 0, message: startText(a, t, serverNames) })) });
  };
  const jobFinished = (j: BulkJob) => {
    void invalidateBulk();
    if (j.restarting) toast(t('admin.bulk_servers_restarting', { n: j.restarting }));
    if (j.starting) void follow(j.starting);
    if (ownJob.current === j.id) { ownJob.current = ''; onSelect(j.failed_ids ?? []); }
  };
  /** The panel's answer; null when none came: the change may be made or not, so the selection ends and is not offered again. */
  const answerOf = async <T,>(send: () => Promise<T>): Promise<T | null> => {
    try {
      const r = await send();
      if (r) return r;
    } catch (e) { if (!noAnswer(e)) throw e; }
    setDialog(null);
    setUnclear(ids);
    onClear();
    void invalidateBulk();
    return null;
  };
  /** Starts a job; one whose start got no answer but which runs all the same is found by the key sent with it. */
  const startJob = async (action: string, extra: Record<string, unknown>) => {
    const key = Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) => b.toString(16).padStart(2, '0')).join('');
    try {
      return await startBulkJob(kind, { ids, action, ...extra, key });
    } catch (e) {
      const j = noAnswer(e) ? (await jobs.refetch()).data?.find((x) => x.key === key) : undefined;
      if (!j) throw e;
      return j;
    }
  };
  // asJob: in the background whatever the size, so that its window can take it back (commands to boxes)
  const run = async (action: string, extra: Record<string, unknown> = {}, asJob = false) => {
    if ((ids.length > BULK_SYNC_MAX || asJob) && action !== 'start') {
      setStarting(true);
      try {
        const j = await answerOf(() => startJob(action, extra));
        if (!j) return;
        setDialog(null);
        ownJob.current = startedHere.current = j.id;
        setJob(j.id);
      } finally { setStarting(false); }
      return;
    }
    const r = await answerOf(() => bulk.mutateAsync({ ids, action, ...extra }));
    if (!r) return;
    report(r);
    if (r.restarting) toast(t('admin.bulk_servers_restarting', { n: r.restarting }));
    setDialog(null);
    onSelect(r.failed.map((f) => f.id));
    if (r.starting) void follow(r.starting);
  };
  // a refused bulk action (limit, permissions, server error) says so: a toast and a window that stays until closed
  const failedRun = (e: unknown) => { toast(errorMessage(e), 'error'); setError(errorMessage(e)); };
  const simple = (action: string) => () => run(action).catch(failedRun);
  // start / stop / restart running channels (stop asks first: viewers are disconnected)
  const startAll = () => {
    if (ids.length > 50) { toast(t('admin.bulk_start_limit', { n: 50 }), 'error'); return; }
    run('start').catch(failedRun);
  };
  const stopAll = async () => {
    if (!(await confirm({ title: t('admin.bulk_stop_title', { n: ids.length }), description: t('admin.bulk_stop_desc'),
      confirmLabel: t('admin.ctl_stop'), cancelLabel: t('admin.cancel'), danger: true }))) return;
    run('stop').catch(failedRun);
  };
  // Restart: running channels start over (asks first – their viewers drop out
  // for a moment); stopped ones (always on but down, on demand) are started.
  const restartAll = async () => {
    if ((selection?.running ?? 1) > 0 && !(await confirm({ title: t('admin.bulk_restart_title', { n: ids.length }), description: t('admin.bulk_restart_desc'),
      confirmLabel: t('admin.ctl_restart'), cancelLabel: t('admin.cancel'), danger: true }))) return;
    run('restart').catch(failedRun);
  };
  const remove = async () => {
    if (!(await confirm({ title: t('admin.bulk_delete_title', { n: ids.length }), description: t(kind === 'lines' ? 'admin.bulk_delete_lines_desc' : 'admin.bulk_delete_streams_desc'),
      confirmLabel: t('admin.delete'), cancelLabel: t('admin.cancel'), danger: true }))) return;
    run('delete').catch(failedRun);
  };

  // Parameter dialogs (state lives in small components so each opens fresh).
  // A checkbox list with search and select all (bouquets can be many), in a wider dialog.
  const listDialog = (title: string, prefix: 'categories' | 'bouquets', options: CheckOption[], withSet: boolean) => {
    let mode = 'add';
    let values: number[] = [];
    // a line without bouquets sees every channel: removing or replacing them says so (allowed, not blocked)
    const lineBouquets = kind === 'lines' && prefix === 'bouquets';
    const Body = () => {
      const [m, setM] = useState(mode);
      const [v, setV] = useState<number[]>(values);
      mode = m; values = v;
      return (
        <>
          <Field label={t('admin.bulk_mode')}>{() => <ModeSwitch value={m} onChange={setM} withSet={withSet} />}</Field>
          <CheckList options={options} value={v} onChange={setV} maxHeight={Math.max(240, Math.round(window.innerHeight * 0.5))}
            allLabel={t('admin.select_all')} searchPlaceholder={t('admin.search')} emptyLabel={t('admin.no_results')} />
          {m === 'set' && (lineBouquets && v.length === 0
            ? <Alert tone="warning">{t('admin.bulk_bouquets_clear_warning')}</Alert>
            : <Alert tone="warning">{t('admin.bulk_set_warning')}</Alert>)}
          {m === 'remove' && lineBouquets && v.length > 0 && <Alert tone="warning">{t('admin.bulk_bouquets_remove_warning')}</Alert>}
        </>
      );
    };
    setDialog({
      title, body: <Body />, width: 760,
      submit: async () => {
        if (lineBouquets && mode === 'set' && values.length === 0 && !(await confirm({ title: t('admin.bulk_bouquets_clear_title', { n: ids.length }),
          description: t('admin.bulk_bouquets_clear_warning'), confirmLabel: t('admin.bulk_mode_set'), cancelLabel: t('admin.cancel'), danger: true }))) return;
        await run(`${prefix}_${mode}`, { values });
      },
    });
  };
  const valueDialog = (title: string, render: (set: (v: Record<string, unknown>) => void) => ReactNode, action: string) => {
    let extra: Record<string, unknown> = {};
    setDialog({
      title, body: render((v) => { extra = v; }),
      submit: async () => {
        const { __action, ...rest } = extra;
        if (__action !== 'box_command') return run((__action as string) ?? action, rest);
        // a restart takes every box away for a minute: ask first, with the number of boxes among the selection
        if (rest.command === 'restart') {
          setStarting(true);
          let boxes = 0;
          try { boxes = (await boxCount(ids)).boxes; } finally { setStarting(false); }
          if (!(await confirm({ title: t('admin.box_restart_bulk_title', { n: boxes }), description: t('admin.box_restart_bulk_desc'),
            confirmLabel: t('admin.box_action_restart'), cancelLabel: t('admin.cancel'), danger: true }))) return;
        }
        return run('box_command', rest, true);
      },
    });
  };

  // Mass Edit › Servers (#143; tree #146): the stream servers of many live channels at once (replace, add, remove)
  const ownEncoders = encoders ?? selection?.encoders ?? 0;
  const serversDialog = (list: EngineServer[]) => {
    let mode = 'set';
    let rows: TreeRow[] = [];
    let source: SourceMode = 'single';
    const Body = () => {
      const [m, setM] = useState(mode);
      const [v, setV] = useState<TreeRow[]>(rows);
      const [sm, setSm] = useState<SourceMode>(source);
      mode = m; rows = v; source = sm;
      return (
        <div className="space-y-4">
          <Field label={t('admin.bulk_mode')}>{() => <ModeSwitch value={m} onChange={(x) => { setM(x); if (x === 'set') setV(normaliseTree(v, sm)); }} />}</Field>
          <p className="text-[13px] text-muted">{t(`admin.bulk_servers_${m}_hint`)}</p>
          {m !== 'add' && ownEncoders > 0 && <Alert tone="warning">{t('admin.bulk_servers_encoders', { n: ownEncoders })}</Alert>}
          <ServerTree servers={list} rows={v} onChange={setV} mode={sm} kind={m === 'set' ? 'tree' : m === 'add' ? 'list' : 'pick'}
            onMode={(x) => { setSm(x); setV(normaliseTree(v, x)); }} />
        </div>
      );
    };
    const sendServers = async () => {
      const r = await answerOf(() => api<{ changed: number; unchanged: number; skipped: number[] }>('POST', '/api/admin/engine/channels/servers', mode === 'set'
        ? { ids, mode, servers: rows.map((x) => x.id), source_mode: source, parents: source === 'multi' ? {} : Object.fromEntries(rows.filter((x) => x.parent).map((x) => [x.id, x.parent])) }
        : { ids, mode, servers: rows.map((x) => x.id) }));
      if (!r) return;
      toast(t('admin.bulk_servers_done', { changed: r.changed, unchanged: r.unchanged })
        + (r.skipped.length ? ' ' + t('admin.bulk_servers_skipped', { n: r.skipped.length }) : ''));
      setDialog(null);
      onSelect(r.skipped);
    };
    setDialog({
      title: t('admin.ed_servers'), body: <Body />, width: 560,
      submit: async () => {
        if (rows.length === 0) { toast(t('admin.bulk_servers_none'), 'error'); return; }
        if (serversBusy.current) return; // a second click while the first runs
        serversBusy.current = true;
        setStarting(true);
        try { await sendServers(); } finally { serversBusy.current = false; setStarting(false); }
      },
    });
  };

  const streamCats = (cats.data ?? []).filter((c) => c.category_type === (vod ? 'vod' : 'live')).map((c) => ({ id: c.id, label: c.name }));
  const bqs = (bouquets.data ?? []).map((b) => ({ id: b.id, label: b.name, hint: bouquetHint(t, b) }));

  return (
    <>
      <BulkBar count={ids.length} label={t('admin.bulk_selected', { n: ids.length })} clearLabel={t('admin.bulk_clear')} onClear={onClear}>
        {kind === 'streams' ? (() => {
          // only what changes something for the selection; a number when only part of it is affected
          const sel = selection;
          const part = (n: number) => (sel && n > 0 && n < ids.length ? n : undefined);
          const show = (n: number) => !sel || n > 0;
          // VOD titles always play on demand: the bar switches their playback, no live actions
          if (vod) return (
            <>
              <Sep />
              {show(sel?.disabled ?? 1) && <Act icon={<Eye />} onClick={simple('enable')} title={t('admin.bulk_activate_hint')} count={part(sel?.disabled ?? 0)}>{t('admin.bulk_activate')}</Act>}
              {show(sel?.enabled ?? 1) && <Act icon={<EyeOff />} onClick={simple('disable')} title={t('admin.bulk_deactivate_hint')} count={part(sel?.enabled ?? 0)}>{t('admin.bulk_deactivate')}</Act>}
              <Act icon={<FolderTree />} onClick={() => listDialog(t('admin.f_categories'), 'categories', streamCats, true)}>{t('admin.f_categories')}</Act>
              <Act icon={<PackageIcon />} onClick={() => listDialog(t('admin.nav_bouquets'), 'bouquets', bqs, false)}>{t('admin.nav_bouquets')}</Act>
              <Menu label={t('admin.bulk_more')} align="start"
                trigger={(p) => <Button size="sm" variant="ghost" icon={<MoreHorizontal />} {...p}>{t('admin.bulk_more')}</Button>}
                items={[
                  { label: t('admin.provider'), icon: <Antenna />, onSelect: () => valueDialog(t('admin.provider'), (set) => <ProviderBody set={set} providers={(providers.data ?? []).map((p) => ({ id: p.id, name: p.name }))} />, 'provider') },
                  { label: t('admin.title_sync'), icon: <RefreshCcw />, onSelect: () => valueDialog(t('admin.title_sync'), (set) => <NameSyncBody set={set} />, 'name_sync') },
                ]} />
            </>
          );
          return (
            <>
              {isStaff && show(sel?.stopped ?? 1) && <Act icon={<Power />} onClick={startAll} title={t('admin.bulk_start_hint')} count={part(sel?.stopped ?? 0)}>{t('admin.ctl_start')}</Act>}
              {isStaff && show(sel?.running ?? 1) && <Act icon={<Square />} onClick={stopAll} count={part(sel?.running ?? 0)}>{t('admin.ctl_stop')}</Act>}
              {isStaff && show((sel?.running ?? 1) + (sel?.stopped ?? 0)) && <Act icon={<RotateCcw />} onClick={restartAll} title={t('admin.bulk_restart_hint')} count={part((sel?.running ?? 0) + (sel?.stopped ?? 0))}>{t('admin.ctl_restart')}</Act>}
              {isStaff && <Act icon={<Radio />} onClick={() => setSetsMode(true)} title={t('admin.rm_set_hint')}>{t('admin.rm_set')}</Act>}
              <Sep />
              {show(sel?.disabled ?? 1) && <Act icon={<Eye />} onClick={simple('enable')} title={t('admin.bulk_activate_hint')} count={part(sel?.disabled ?? 0)}>{t('admin.bulk_activate')}</Act>}
              {show(sel?.enabled ?? 1) && <Act icon={<EyeOff />} onClick={simple('disable')} title={t('admin.bulk_deactivate_hint')} count={part(sel?.enabled ?? 0)}>{t('admin.bulk_deactivate')}</Act>}
              <Act icon={<FolderTree />} onClick={() => listDialog(t('admin.f_categories'), 'categories', streamCats, true)}>{t('admin.f_categories')}</Act>
              <Act icon={<PackageIcon />} onClick={() => listDialog(t('admin.nav_bouquets'), 'bouquets', bqs, false)}>{t('admin.nav_bouquets')}</Act>
              {isStaff && engineServers && engineServers.length > 0 && <Act icon={<Network />} onClick={() => serversDialog(engineServers)} title={t('admin.bulk_servers_hint')}>{t('admin.ed_servers')}</Act>}
              <Menu label={t('admin.bulk_more')} align="start"
                trigger={(p) => <Button size="sm" variant="ghost" icon={<MoreHorizontal />} {...p}>{t('admin.bulk_more')}</Button>}
                items={[
                  { label: t('admin.provider'), icon: <Antenna />, onSelect: () => valueDialog(t('admin.provider'), (set) => <ProviderBody set={set} providers={(providers.data ?? []).map((p) => ({ id: p.id, name: p.name }))} />, 'provider') },
                  { label: t('admin.title_sync'), icon: <RefreshCcw />, onSelect: () => valueDialog(t('admin.title_sync'), (set) => <NameSyncBody set={set} />, 'name_sync') },
                  { label: t('admin.epg_offset'), icon: <Clock />, onSelect: () => valueDialog(t('admin.epg_offset'), (set) => <EPGOffsetBody set={set} />, 'epg_offset') },
                  { label: t('admin.auto_restart'), icon: <TimerReset />, onSelect: () => valueDialog(t('admin.auto_restart'), (set) => <RestartBody set={set} />, 'restart_schedule') },
                  { label: t('admin.archive_title'), icon: <History />, onSelect: () => valueDialog(t('admin.archive_title'), (set) => <ArchiveBody set={set} />, 'archive_days') },
                  { label: t('admin.source_user_agent'), icon: <MonitorSmartphone />, onSelect: () => valueDialog(t('admin.source_user_agent'), (set) => <HeaderBody set={set} field="source_user_agent" />, 'user_agent') },
                  { label: t('admin.source_referer'), icon: <Link2 />, onSelect: () => valueDialog(t('admin.source_referer'), (set) => <HeaderBody set={set} field="source_referer" />, 'referer') },
                  ...(isStaff && engineServers ? [{ label: t('admin.bulk_adv_title'), icon: <SlidersHorizontal />, onSelect: () => setAdvanced(true) }] : []),
                ]} />
            </>
          );
        })() : (
          <>
            <Act icon={<CirclePlay />} onClick={simple('enable')} title={t('admin.bulk_line_activate_hint')}>{t('admin.bulk_activate')}</Act>
            <Act icon={<CirclePause />} onClick={simple('disable')} title={t('admin.bulk_line_deactivate_hint')}>{t('admin.bulk_deactivate')}</Act>
            <Act icon={<CalendarClock />} onClick={() => valueDialog(t('admin.extend'), (set) => <ExtendBody set={set} ids={ids} onBlocked={setBlocked} packages={(packages.data ?? []).filter((p) => p.enabled && (isStaff || !p.is_trial))} />, 'extend')}>{t('admin.extend')}</Act>
            {isStaff && <Act icon={<Users />} onClick={() => valueDialog(t('admin.f_max_connections'), (set) => <NumberBody set={set} field="max_connections" label={t('admin.f_max_connections')} hint={t('admin.zero_unlimited')} />, 'max_connections')}>{t('admin.bulk_connections')}</Act>}
            {isStaff && <Act icon={<CalendarClock />} onClick={() => valueDialog(t('admin.bulk_expiry'), (set) => <DateBody set={set} onBlocked={setBlocked} />, 'expiry')}>{t('admin.bulk_expiry')}</Act>}
            {isStaff && <Act icon={<PackageIcon />} onClick={() => listDialog(t('admin.nav_bouquets'), 'bouquets', bqs, true)}>{t('admin.nav_bouquets')}</Act>}
            <Act icon={<Lock />} onClick={() => setRules(true)} title={t('admin.bulk_rules_hint')}>{t('admin.restrict_section')}</Act>
            <Act icon={<ShieldAlert />} onClick={() => valueDialog(t('admin.adult_mode'), (set) => <AdultBody set={set} />, 'adult_mode')}>{t('admin.adult_short')}</Act>
            {isStaff && <Act icon={<Languages />} onClick={() => valueDialog(t('admin.vod_language'), (set) => <VodLanguageBody set={set} />, 'vod_language')}>{t('admin.vod_language')}</Act>}
            <Act icon={<MonitorCog />} onClick={() => valueDialog(t('admin.box_actions'), (set) => <BoxBody set={set} onBlocked={setBlocked} first={ids[0]} />, 'message')}>{t('admin.box_actions')}</Act>
            {isStaff && <Act icon={<UserCog />} onClick={() => valueDialog(t('admin.col_owner'), (set) => <OwnerBody set={set} accounts={(accounts.data ?? []).filter((a) => isResellerRole(a.role))} />, 'owner')}>{t('admin.col_owner')}</Act>}
          </>
        )}
        <Act icon={<Trash2 />} danger onClick={remove}>{t('admin.delete')}</Act>
      </BulkBar>
      {dialog && <ParamDrawer d={dialog} count={ids.length} busy={bulk.isPending || starting} blocked={blocked} onClose={() => setDialog(null)} onError={failedRun} />}
      {advanced && <BulkAdvancedDialog ids={ids} busy={bulk.isPending || starting} onClose={() => setAdvanced(false)}
        onApply={(extra) => run('advanced', extra).then(() => setAdvanced(false), failedRun)} />}
      {setsMode && <SetModeDialog ids={ids} busy={bulk.isPending || starting} onClose={() => setSetsMode(false)}
        onApply={(extra) => run('run_mode', extra).then(() => setSetsMode(false), failedRun)} />}
      {failed && <FailedDrawer r={failed} kind={kind} kept={failedKept} onClose={() => setFailed(null)} />}
      {rules && <BulkRulesDialog ids={ids} busy={bulk.isPending || starting} onClose={() => setRules(false)}
        onApply={(extra) => run('rules', extra).then(() => setRules(false), failedRun)} />}
      {job && <BulkJobModal kind={kind} id={job} kept={startedHere.current === job} onFinished={jobFinished} onClose={() => {
        // a job that goes on has taken the selection with it: a second click must not do it all again
        if (ownJob.current === job) { ownJob.current = ''; onClear(); }
        closedHere.current.add(job); setJob(null);
      }} />}
      {unclear && (
        // closing it reads the list again: the panel may have gone on after the connection dropped
        <Modal open onClose={() => { setUnclear(null); void invalidateBulk(); }} title={t('admin.bulk_no_answer_title')}
          footer={<Button onClick={() => { setUnclear(null); void invalidateBulk(); }}>{t('admin.close')}</Button>}>
          <UnclearNote kind={kind} ids={unclear} />
        </Modal>
      )}
      {error && (
        <Modal open onClose={() => setError(null)} title={t('admin.bulk_error_title')} footer={<Button onClick={() => setError(null)}>{t('admin.close')}</Button>}>
          <Alert tone="danger">{error}</Alert>
        </Modal>
      )}
    </>
  );
}

// ---- parameter bodies ------------------------------------------------------------------------


function NameSyncBody({ set }: { set: (v: Record<string, unknown>) => void }) {
  const { t } = useI18n();
  const [v, setV] = useState('name_sync_on');
  set({ __action: v });
  return (
    <div className="space-y-3">
      <Segmented value={v} onChange={(x) => { setV(x); set({ __action: x }); }} options={[{ value: 'name_sync_on', label: t('admin.title_sync_on') }, { value: 'name_sync_off', label: t('admin.title_sync_off') }]} />
      <p className="text-[13px] text-muted">{t('admin.title_sync_desc')}</p>
    </div>
  );
}

function RestartBody({ set }: { set: (v: Record<string, unknown>) => void }) {
  const { t } = useI18n();
  const [v, setV] = useState<RestartSchedule>(RESTART_OFF);
  set({ restart_schedule: v });
  return (
    <Field label={t('admin.auto_restart')} hint={t('admin.ar_bulk_hint')}>
      {() => <RestartScheduleFields value={v} onChange={(x) => { setV(x); set({ restart_schedule: x }); }} hint />}
    </Field>
  );
}


function ArchiveBody({ set }: { set: (v: Record<string, unknown>) => void }) {
  const { t } = useI18n();
  const [v, setV] = useState(0);
  set({ archive_days: v });
  return (
    <>
      <Field label={t('admin.archive_days')} hint={t('admin.bulk_archive_hint')}>
        {(id) => <Select id={id} value={v} onChange={(e) => { setV(Number(e.target.value)); set({ archive_days: Number(e.target.value) }); }}>
          <option value={0}>{t('admin.archive_off')}</option>
          {ARCHIVE_DAYS.map((d) => <option key={d} value={d}>{t('admin.archive_n_days', { n: d })}</option>)}
        </Select>}
      </Field>
      {v > 0 && <Alert tone="warning">{t('admin.bulk_archive_warning')}</Alert>}
    </>
  );
}

function HeaderBody({ set, field }: { set: (v: Record<string, unknown>) => void; field: 'source_user_agent' | 'source_referer' }) {
  const { t } = useI18n();
  const [v, setV] = useState('');
  set({ [field]: v });
  return (
    <Field label={t(`admin.${field}`)} hint={t(`admin.bulk_${field}_hint`)}>
      {(id) => <Input id={id} value={v} maxLength={512} className="font-mono text-[13px]" onChange={(e) => { setV(e.target.value); set({ [field]: e.target.value }); }} />}
    </Field>
  );
}

function EPGOffsetBody({ set }: { set: (v: Record<string, unknown>) => void }) {
  const { t } = useI18n();
  const [v, setV] = useState(0);
  set({ epg_offset: v });
  return (
    <Field label={t('admin.epg_offset')} hint={t('admin.epg_offset_hint')}>
      {(id) => <OffsetSelect id={id} value={v} onChange={(x) => { setV(x); set({ epg_offset: x }); }} />}
    </Field>
  );
}

function ProviderBody({ set, providers }: { set: (v: Record<string, unknown>) => void; providers: { id: number; name: string }[] }) {
  const { t } = useI18n();
  const [v, setV] = useState(0);
  set({ provider_id: v });
  return (
    <Field label={t('admin.provider')} hint={t('admin.bulk_provider_hint')}>
      {(id) => <Select id={id} value={v} onChange={(e) => { setV(Number(e.target.value)); set({ provider_id: Number(e.target.value) }); }}>
        <option value={0}>{t('admin.no_provider')}</option>
        {providers.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
      </Select>}
    </Field>
  );
}

function ExtendBody({ set, ids, onBlocked, packages }: { set: (v: Record<string, unknown>) => void; ids: number[]; onBlocked: (v: boolean) => void; packages: Package[] }) {
  const { t } = useI18n();
  const { isStaff: staff, admin } = useAuth();
  const [pkg, setPkg] = useState(OWN_PACKAGE);
  const [days, setDays] = useState(30);
  const apply = (p: number, d: number) => set(p === OWN_PACKAGE ? { own_package: true } : p ? { package_id: p } : { days: d });
  apply(pkg, days);
  const quote = useLineQuote(ids, 'extend', pkg);
  const ready = pkg === 0 ? staff : quoteReady(quote, admin?.credits ?? 0) && (quote.data?.lines ?? 0) > 0;
  useEffect(() => { onBlocked(!ready); }, [ready]); // eslint-disable-line react-hooks/exhaustive-deps
  if (packages.length === 0 && !staff) return <Alert tone="warning">{t('admin.no_packages')}</Alert>;
  return (
    <>
      <Field label={t('admin.package')} hint={t(pkg === OWN_PACKAGE ? 'admin.bulk_extend_own_hint' : pkg === 0 ? 'admin.bulk_extend_days_hint' : staff ? 'admin.extend_package_staff' : 'admin.bulk_extend_hint')}>
        {(id) => <Select id={id} value={pkg} onChange={(e) => { setPkg(Number(e.target.value)); apply(Number(e.target.value), days); }}>
          <option value={OWN_PACKAGE}>{t('admin.bulk_extend_own')}</option>
          {staff && <option value={0}>{t('admin.bulk_extend_days')}</option>}
          {packages.map((p) => <option key={p.id} value={p.id}>{packageLabel(p, t)}</option>)}
        </Select>}
      </Field>
      {staff && pkg === 0 && <Field label={t('admin.days')}>{(id) => <NumberInput id={id} min={1} max={3650} value={days} onChange={(n) => { setDays(n); apply(0, n); }} />}</Field>}
      {pkg !== 0 && <LinePrice quote={quote} action="extend" unlimited />}
    </>
  );
}

function NumberBody({ set, field, label, hint }: { set: (v: Record<string, unknown>) => void; field: string; label: string; hint?: string }) {
  const [v, setV] = useState(1);
  set({ [field]: v });
  return <Field label={label} hint={hint}>{(id) => <NumberInput id={id} min={0} max={1000} value={v} onChange={(n) => { setV(n); set({ [field]: n }); }} />}</Field>;
}

function DateBody({ set, onBlocked }: { set: (v: Record<string, unknown>) => void; onBlocked: (v: boolean) => void }) {
  const { t } = useI18n();
  const [v, setV] = useState(() => toDateInput(new Date(Date.now() + 30 * 86400000)));
  const at = endOfPickedDay(v);
  set({ exp_date: at });
  useEffect(() => { onBlocked(!at); }, [at]); // eslint-disable-line react-hooks/exhaustive-deps -- without a date there is nothing to apply
  return <Field label={t('admin.bulk_expiry')} hint={`${t('admin.bulk_expiry_hint')} ${t('admin.bulk_expiry_addons')}`}>{(id) => <Input id={id} type="date" value={v} onChange={(e) => setV(e.target.value)} />}</Field>;
}

function AdultBody({ set }: { set: (v: Record<string, unknown>) => void }) {
  const { t } = useI18n();
  const [v, setV] = useState('pin');
  set({ adult_mode: v });
  return (
    <Field label={t('admin.adult_mode')} hint={t(`admin.adult_mode_${v}_hint`)}>
      {(id) => <Select id={id} value={v} onChange={(e) => { setV(e.target.value); set({ adult_mode: e.target.value }); }}>
        {['allow', 'pin', 'hide'].map((m) => <option key={m} value={m}>{t(`admin.adult_mode_${m}`)}</option>)}
      </Select>}
    </Field>
  );
}

function VodLanguageBody({ set }: { set: (v: Record<string, unknown>) => void }) {
  const { t } = useI18n();
  const [v, setV] = useState('');
  set({ vod_language: v });
  return (
    <Field label={t('admin.vod_language')} hint={t('admin.line_vod_language_hint')}>
      {(id) => <Select id={id} value={v} onChange={(e) => { setV(e.target.value); set({ vod_language: e.target.value }); }}>
        <option value="">{t('admin.line_vod_language_inherit')}</option>
        {LANGUAGES.map(([code, label]) => <option key={code} value={code}>{label}</option>)}
      </Select>}
    </Field>
  );
}

/** A message or a command for the boxes of the selected lines; a channel is chosen among those of the first line. */
function BoxBody({ set, onBlocked, first }: { set: (v: Record<string, unknown>) => void; onBlocked: (v: boolean) => void; first: number }) {
  const { t } = useI18n();
  const [action, setAction] = useState<BoxAction>('message');
  const [text, setText] = useState('');
  const [days, setDays] = useState(WAIT_DEFAULT);
  const [channel, setChannel] = useState<BoxChannel | null>(null);
  set(action === 'message' ? { text, days } : { __action: 'box_command', command: action, stream_id: channel?.id });
  const empty = action === 'message' ? !text.trim() : action === 'channel' && !channel;
  useEffect(() => { onBlocked(empty); }, [empty]); // eslint-disable-line react-hooks/exhaustive-deps
  return (
    <>
      <p className="text-[13px] text-muted">{t('admin.box_message_bulk_hint')} {action !== 'message' && t('admin.box_command_bulk_hint')}</p>
      <BoxActionFields action={action} onAction={setAction} channelsOf={first} channel={channel} onChannel={setChannel} />
      {action === 'message' && <BoxMessageFields text={text} days={days} onText={setText} onDays={setDays} />}
    </>
  );
}

function OwnerBody({ set, accounts }: { set: (v: Record<string, unknown>) => void; accounts: { id: number; username: string; role: string }[] }) {
  const { t } = useI18n();
  const [v, setV] = useState(accounts[0]?.id ?? 0);
  set({ owner_id: v });
  return (
    <Field label={t('admin.col_owner')} hint={t('admin.bulk_owner_hint')}>
      {(id) => <Select id={id} value={v} onChange={(e) => { setV(Number(e.target.value)); set({ owner_id: Number(e.target.value) }); }}>
        {accounts.map((a) => <option key={a.id} value={a.id}>{a.username} · {t(`admin.role_${a.role}`)}</option>)}
      </Select>}
    </Field>
  );
}
