import { useEffect, useRef, useState, type ReactNode } from 'react';
import { Link } from 'react-router';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ArrowRight, Check, CheckCircle2, Circle, CircleAlert, Download, Loader2, RefreshCw, ScrollText, X } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { dateTime, fmtRelative } from '../lib/format';
import { DISMISS_KEY, jobRunning, updateView } from '../lib/updateView';
import { noStableYet, stableOption } from '../lib/releaseChannel';
import { cn } from '../components/ui/cn';
import { Alert, Badge, Button, Field, Select, buttonClass, errorMessage, useConfirm, useToast } from '../components/ui';
import { ServerVersions, type Rollout } from './ServerVersions';

/** stable and beta are the customers' channels; dev is ours, set on the server only (#195, K-247). */
export type ReleaseChannel = 'stable' | 'beta' | 'dev';
interface UpdateStatus {
  current: string; latest?: string; available: boolean; channel: ReleaseChannel; configured: boolean; dev: boolean;
  /** whether the stable channel is published (known after a check): Stable is offered only then */
  stable?: 'published' | 'none';
  checked_at?: string; error?: string;
  /** when the panel reads the channel by itself next (every 2 hours; none on an older panel) */
  next_check_at?: string;
}
/** The host's update job (deploy/panel/iptvos): queued, running, done or failed, with its log. */
interface UpdateJob { id: string; status: 'queued' | 'running' | 'done' | 'failed'; params?: Record<string, string>; log?: string; created: string; ended?: string }
/** Which package runs (open, or with modules) and which one the module entitlement asks for (docs/modules.md). */
interface PackageState { edition: 'open' | 'modules'; built: string[]; needs: string[]; offer?: 'open' | 'modules' }
/** servers: every server's version and the load balancers' own updates after the panel's (#181). */
/** unfinished: this version was switched to, but its update was interrupted before its last steps. */
interface UpdatesState { status: UpdateStatus; host?: boolean; unfinished?: boolean; job?: UpdateJob | null; package?: PackageState; servers?: Rollout }

/** Release channel: installed / newest version and the last update job (owner only). */
export function useUpdates() {
  const { isOwner } = useAuth();
  return useQuery({
    queryKey: ['updates'], queryFn: () => api<UpdatesState>('GET', '/api/admin/updates'),
    enabled: isOwner,
    refetchInterval: (q) => { const j = q.state.data?.job; return (j && (j.status === 'queued' || j.status === 'running')) || q.state.data?.servers?.running ? 3000 : 300_000; },
  });
}

const jobActive = (j?: UpdateJob | null) => jobRunning(j, Date.now());

/** The channel's name in the panel's language. */
export const channelKey = (c: ReleaseChannel) => c === 'beta' ? 'admin.updp_beta' : c === 'dev' ? 'admin.updp_dev' : 'admin.updp_stable';

/**
 * The release channel select (Maintenance › Updates, Settings › General): Stable is refused only once a check said
 * no stable release is published; while that is unknown it stays selectable and is checked on the switch
 * (lib/releaseChannel.ts). A panel on Beta is never moved by itself; Dev is never offered – a panel on it shows it
 * read-only.
 */
export function ChannelSelect({ id, value, stable, disabled, onChange }: {
  id: string; value: string; stable?: 'published' | 'none'; disabled?: boolean; onChange: (c: ReleaseChannel) => void;
}) {
  const { t } = useI18n();
  if (value === 'dev') {
    return <Select id={id} value="dev" disabled aria-readonly><option value="dev">{t('admin.updp_dev')}</option></Select>;
  }
  const opt = stableOption(value, stable);
  return (
    <Select id={id} value={value} disabled={disabled} onChange={(e) => onChange(e.target.value as ReleaseChannel)}>
      <option value="stable" disabled={opt.disabled}>{t(opt.label)}</option>
      <option value="beta">{t('admin.updp_beta')}</option>
    </Select>
  );
}

/** The hint under the channel select: dev is set on the server; Stable comes once it is published. */
export function channelHint(t: (k: string) => string, value: string, stable?: 'published' | 'none') {
  if (value === 'dev') return t('admin.updp_dev_hint');
  if (noStableYet(value, stable)) return t('admin.updp_no_stable_hint');
  return undefined;
}

/** The host command colours its lines for a terminal; the page shows them plain. */
const plain = (log?: string) => (log ?? '').replace(/\x1b\[[0-9;]*m/g, '');

/**
 * The steps of an update as the host command (deploy/panel/iptvos, cmd_update) reports them in its log, in order.
 * A step is done once a later one has begun; the last one seen is the one running.
 */
const STEPS = [
  { key: 'download', re: /Downloading IPTV OS/ },
  { key: 'verify', re: /Signature and checksum verified|Handing over to the host command/ },
  { key: 'backup', re: /Database dump before the update/ },
  { key: 'install', re: /Updating \S+ -> |Switching IPTV OS/ },
  { key: 'restart', re: /Restarting the panel/ },
  { key: 'done', re: /IPTV OS \S+ is running/ },
] as const;

export function updateProgress(job?: UpdateJob | null) {
  const log = plain(job?.log);
  let reached = -1;
  STEPS.forEach((st, i) => { if (st.re.test(log)) reached = i; });
  const backup = /Database dump before the update: (\S+)/.exec(log)?.[1];
  const rolledBack = /switching back to/.test(log);
  const finished = job?.status === 'done' ? STEPS.length - 1 : -1;
  return { reached: Math.max(reached, finished), backup, rolledBack, log };
}

/** A line of the host's output, coloured the way a terminal would show it. */
function TermLine({ line }: { line: string }) {
  if (/^==>\s/.test(line)) {
    const text = line.replace(/^==>\s*/, '');
    const ok = /verified|is running|Signature|agent updated to/.test(text);
    const lb = /: update failed:/.test(text) ? 'text-[#f87171]' : /: skipped:/.test(text) ? 'text-[#fde68a]' : ''; // a load balancer's step (#181)
    return <div><span className="text-[#22d3ee]">==&gt;</span> <span className={lb || (ok ? 'text-[#4ade80]' : 'text-[#e6edf3]')}>{text}</span></div>;
  }
  if (/^!!\s/.test(line)) return <div><span className="text-[#fbbf24]">!!</span> <span className="text-[#fde68a]">{line.replace(/^!!\s*/, '')}</span></div>;
  if (/^xx\s|error|failed|refus/i.test(line)) return <div className="text-[#f87171]">{line}</div>;
  if (/^==\s/.test(line)) return <div className="text-[#c084fc]">{line}</div>;
  return <div className="text-[#8b949e]">{line}</div>;
}

/** Confetti for a finished update (not with reduced motion: the CSS hides it). */
function Confetti() {
  const colors = ['#22d3ee', '#a78bfa', '#f472b6', '#4ade80', '#fbbf24', '#60a5fa'];
  const bits = Array.from({ length: 48 }, (_, i) => {
    const a = (i / 48) * Math.PI * 2 + (i % 3) * 0.3;
    const r = 140 + ((i * 37) % 120);
    return { dx: Math.cos(a) * r, dy: Math.sin(a) * r * 0.7 - 40, rot: (i * 47) % 720, c: colors[i % colors.length], d: (i % 6) * 40, w: 6 + (i % 3) * 2 };
  });
  return (
    <div aria-hidden className="iptv-confetti pointer-events-none absolute inset-0 flex items-center justify-center overflow-hidden">
      {bits.map((b, i) => (
        <span key={i} className="absolute rounded-[2px]"
          style={{ width: b.w, height: b.w * 0.45, background: b.c, animationDelay: `${b.d}ms`, ['--dx' as string]: `${b.dx}px`, ['--dy' as string]: `${b.dy}px`, ['--rot' as string]: `${b.rot}deg` }} />
      ))}
    </div>
  );
}

/**
 * The running (or the last) update as a terminal: its steps as a progress bar, the server's output as it
 * comes (coloured), the time it takes, the database backup it made; a finished update ends with a little
 * celebration (a recent one only), a failed one says where it stopped and whether the server went back.
 */
export function UpdateProgress({ job, celebrate = false }: { job: UpdateJob; celebrate?: boolean }) {
  const { t } = useI18n();
  const { reached, backup, rolledBack, log } = updateProgress(job);
  const failed = job.status === 'failed';
  const done = job.status === 'done';
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => { if (done || failed) return; const i = setInterval(() => setNow(Date.now()), 1000); return () => clearInterval(i); }, [done, failed]);
  const secs = Math.max(0, Math.round((now - new Date(job.created).getTime()) / 1000));
  const current = done ? -1 : job.status === 'queued' ? -1 : Math.min(reached + 1, STEPS.length - 1);
  const pct = done ? 100 : Math.round(((reached + 1) / STEPS.length) * 100);
  const lines = log.split('\n').filter((l) => l.trim() !== '');
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => { const el = box.current; if (el) el.scrollTop = el.scrollHeight; }, [lines.length]);
  const fresh = done && celebrate;
  const version = job.params?.version ?? '';
  return (
    <div className="relative overflow-hidden rounded-xl border border-black/30 bg-[#0b1020] font-mono text-[12.5px] leading-relaxed text-[#c9d1d9] shadow-lg">
      <div className="flex items-center gap-3 border-b border-white/10 bg-white/[0.03] px-4 py-2.5">
        <span aria-hidden className="flex gap-1.5"><span className="size-2.5 rounded-full bg-[#ff5f57]" /><span className="size-2.5 rounded-full bg-[#febc2e]" /><span className="size-2.5 rounded-full bg-[#28c840]" /></span>
        <span className="min-w-0 flex-1 truncate text-[#8b949e]">root@panel: <span className="text-[#e6edf3]">iptvos update</span>{version && <span className="text-[#c084fc]"> → {version}</span>}</span>
        <span className={cn('shrink-0 rounded-full px-2 py-0.5 text-[11px] font-semibold', failed ? 'bg-[#f87171]/15 text-[#f87171]' : done ? 'bg-[#4ade80]/15 text-[#4ade80]' : 'bg-[#22d3ee]/15 text-[#22d3ee]')}>
          {job.status === 'queued' ? t('admin.updp_queued') : done ? t('admin.updp_done') : failed ? t('admin.updp_failed') : `${t('admin.updp_updating')} ${secs}s`}
        </span>
      </div>
      <div className="h-1 bg-white/5" role="progressbar" aria-label={t('admin.updp_steps')} aria-valuemin={0} aria-valuemax={100} aria-valuenow={pct}>
        <div className={cn('iptv-stripes h-full bg-gradient-to-r from-[#22d3ee] via-[#a78bfa] to-[#f472b6] transition-[width] duration-700', failed && 'from-[#f87171] via-[#f87171] to-[#f87171]', !done && !failed && 'iptv-stripes-run')} style={{ width: `${Math.max(pct, 4)}%` }} />
      </div>
      <ol className="flex flex-wrap gap-x-4 gap-y-1 border-b border-white/10 px-4 py-2.5 text-[12px]">
        {STEPS.map((st, i) => {
          const isDone = i <= reached && !(failed && i === reached + 1);
          const isNow = i === current && !failed && !isDone;
          const isFail = failed && i === Math.min(reached + 1, STEPS.length - 1);
          return (
            <li key={st.key} aria-current={isNow ? 'step' : undefined}
              className={cn('flex items-center gap-1.5', isFail ? 'text-[#f87171]' : isNow ? 'text-[#22d3ee]' : isDone ? 'text-[#4ade80]' : 'text-[#6e7681]')}>
              {isFail ? <X className="size-3.5" aria-hidden /> : isNow ? <Loader2 className="size-3.5 motion-safe:animate-spin" aria-hidden /> : isDone ? <Check className="size-3.5" aria-hidden /> : <Circle className="size-3.5" aria-hidden />}
              <span>{t(`admin.updp_step_${st.key}`)}</span>
            </li>
          );
        })}
      </ol>
      <div ref={box} className="max-h-72 min-h-32 overflow-auto px-4 py-3 whitespace-pre-wrap" aria-live="polite">
        {lines.length === 0 ? <div className="text-[#6e7681]">{t('admin.updp_queued')}</div> : lines.map((l, i) => <TermLine key={i} line={l} />)}
        {!done && !failed && <span aria-hidden className="iptv-cursor inline-block h-4 w-2 translate-y-0.5 bg-[#22d3ee]" />}
      </div>
      {(backup || rolledBack || current === STEPS.findIndex((x) => x.key === 'restart')) && (
        <div className="space-y-1 border-t border-white/10 px-4 py-2.5 text-[12px]">
          {backup && <p className="text-[#8b949e]">💾 {t('admin.updp_backup_at', { path: backup })}</p>}
          {current === STEPS.findIndex((x) => x.key === 'restart') && !failed && <p className="text-[#fde68a]">↻ {t('admin.updp_restart_hint')}</p>}
          {rolledBack && <p className="text-[#f87171]">↩ {t('admin.updp_rolled_back')}</p>}
        </div>
      )}
      {fresh && (
        <div className="relative flex flex-col items-center gap-1 border-t border-white/10 px-4 py-6 text-center">
          <Confetti />
          <p className="iptv-pop bg-gradient-to-r from-[#22d3ee] via-[#a78bfa] to-[#f472b6] bg-clip-text font-sans text-xl font-bold text-transparent">{t('admin.updp_party', { v: version })}</p>
          <p className="font-sans text-[13px] text-[#8b949e]">{t('admin.updp_party_sub')}</p>
        </div>
      )}
    </div>
  );
}

/** Every page: an update runs – its step, and the way to Maintenance › Updates (owner only). */
export function UpdateStrip() {
  const { t } = useI18n();
  const u = useUpdates().data;
  const job = u?.job;
  if (!job || !jobActive(job)) return null;
  const { reached } = updateProgress(job);
  const step = STEPS[Math.min(reached + 1, STEPS.length - 1)].key;
  return (
    <div role="status" className="mb-5 flex flex-wrap items-center gap-x-3 gap-y-1 rounded-lg border border-primary/40 bg-primary-soft/40 px-4 py-2.5 text-sm text-text">
      <Loader2 className="size-4 shrink-0 text-primary motion-safe:animate-spin" aria-hidden />
      <span className="font-medium">{t('admin.updp_strip', { v: job.params?.version ?? '' })}</span>
      <span className="text-text-2">{t(`admin.updp_step_${step}`)}…</span>
      <Link to="/maintenance" className="ml-auto font-medium text-primary hover:underline">{t('admin.updp_strip_open')}</Link>
    </div>
  );
}

/** Dashboard: "IPTVOS x is available" – the owner updates on Maintenance › Updates. */
export function UpdateBanner({ className }: { className?: string }) {
  const { t } = useI18n();
  const u = useUpdates().data;
  if (!u?.status.available || jobActive(u.job)) return null;
  return (
    <Alert tone="info" className={className} title={<span className="inline-flex flex-wrap items-center gap-2">{t('admin.upd_available_title', { v: u.status.latest ?? '' })}
      <Badge tone={u.status.channel === 'stable' ? 'success' : 'warning'}>{t('admin.upd_on_channel', { channel: t(channelKey(u.status.channel)) })}</Badge></span>}
      action={<Link to="/maintenance" className={buttonClass({ variant: 'primary', size: 'sm' })}><ArrowRight className="mr-1.5" />{t('admin.updp_open')}</Link>}>
      {t('admin.updp_banner', { cur: u.status.current })}
    </Alert>
  );
}

/** Servers › main server: version state, the check and the way to the update. */
export function UpdateInline() {
  const { t, lang } = useI18n();
  const q = useUpdates();
  const check = useCheck();
  const u = q.data;
  if (!u) return null;
  const st = u.status;
  return (
    <div className="flex flex-wrap items-center gap-2 text-xs">
      {st.dev ? <span className="text-muted">{t('admin.upd_dev', { v: st.current })}</span>
        : !st.configured ? <span className="text-muted">{t('admin.upd_no_server')}</span>
        : st.available ? <Link to="/maintenance"><Badge tone="info">{t('admin.upd_available_title', { v: st.latest ?? '' })}</Badge></Link>
        : st.error ? <span className="text-danger">{t('admin.upd_check_error', { error: st.error })}</span>
        : <span className="text-muted">{t('admin.upd_up_to_date', { v: st.current })}{st.checked_at && <> · {t('admin.upd_checked', { when: fmtRelative(st.checked_at, lang) })}</>}</span>}
      {st.configured && !st.dev && !st.available && (
        <Button size="sm" variant="ghost" icon={<RefreshCw className={cn(check.isPending && 'animate-spin')} />} onClick={() => check.mutate()} disabled={check.isPending}>{t('admin.upd_check')}</Button>
      )}
    </div>
  );
}

/** Reads the release channel now and says what it found. */
function useCheck() {
  const { t } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  return useMutation({
    mutationFn: () => api<UpdatesState>('GET', '/api/admin/updates?check=1'),
    onSuccess: (r) => {
      qc.setQueryData(['updates'], (old?: UpdatesState) => ({ ...old, ...r }));
      const st = r.status;
      if (st.error) return; // the page shows the reason with a retry
      toast(st.available ? t('admin.updp_available', { v: st.latest ?? '' })
        : t('admin.updp_check_none', { channel: t(channelKey(st.channel)) }));
    },
    onError: (e) => toast(errorMessage(e), 'error'),
  });
}

/** After an update the panel restarts on the new version: the page reloads once it answers with it. */
function useReloadOnNewVersion(on: boolean, from: string) {
  useEffect(() => {
    if (!on) return;
    const id = setInterval(async () => {
      try {
        const r = await fetch('/api/admin/updates', { headers: { 'X-Requested-With': 'iptvos' } });
        if (r.ok) { const j = await r.json() as UpdatesState; if (j.status.current !== from) location.reload(); }
      } catch { /* the panel restarts */ }
    }, 5000);
    return () => clearInterval(id);
  }, [on, from]);
}

/** The failed update the owner put away (per job id; the browser may forget it, then it shows again). */
function useDismissed(): [string | null, (id: string) => void] {
  const [v, setV] = useState<string | null>(() => { try { return localStorage.getItem(DISMISS_KEY); } catch { return null; } });
  const set = (id: string) => { setV(id); try { localStorage.setItem(DISMISS_KEY, id); } catch { /* a convenience */ } };
  return [v, set];
}

/** Now, ticking at the given time (the end of the celebration) so the page goes back by itself. */
function useNowUntil(until?: number) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!until) return;
    const id = setTimeout(() => setNow(Date.now()), Math.max(0, until - Date.now()) + 500);
    return () => clearTimeout(id);
  }, [until, now]);
  return now;
}

/** One fact of the status: a label over its value. */
function Fact({ label, children }: { label: ReactNode; children: ReactNode }) {
  return (
    <div className="min-w-0">
      <dt className="text-[13px] leading-5 font-medium text-text-2">{label}</dt>
      <dd className="mt-1 text-sm text-text">{children}</dd>
    </div>
  );
}

/**
 * Maintenance › Updates: the installed version, the release channel (stable, beta; dev read-only), the check and the
 * update itself. The server's host command installs it (the panel and the stream agent, which hands its
 * viewers over to the new program) and switches back when the new panel does not start.
 *
 * An update shows as a terminal while it runs and for two minutes after it finished; then the page is back
 * to its normal state with the update as one line ("Show log"). A failed one stays until dismissed (#184).
 */
export function UpdatePanel() {
  const { t, lang } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const q = useUpdates();
  const check = useCheck();
  const u = q.data;
  const st = u?.status;
  const job = u?.job;
  const [dismissed, dismiss] = useDismissed();
  const [showLog, setShowLog] = useState(false);
  const first = updateView(job, Date.now(), dismissed);
  const now = useNowUntil(first.kind === 'finished' ? first.until : undefined);
  const view = updateView(job, now, dismissed);
  const running = view.kind === 'running';
  useReloadOnNewVersion(running, st?.current ?? '');
  const channel = useMutation({
    mutationFn: (c: string) => api<UpdatesState>('PUT', '/api/admin/updates/channel', { channel: c }),
    onSuccess: (r) => qc.setQueryData(['updates'], (old?: UpdatesState) => ({ ...old, ...r })),
    onError: (e) => toast(errorMessage(e), 'error'),
  });
  const install = useMutation({
    mutationFn: (v: string) => api('POST', '/api/admin/updates/install', { version: v }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['updates'] }),
    onError: (e) => toast(errorMessage(e), 'error'),
  });
  const switchPkg = useMutation({
    mutationFn: (edition: string) => api('POST', '/api/admin/updates/switch', { edition }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['updates'] }),
    onError: (e) => toast(errorMessage(e), 'error'),
  });
  if (!st) return null;
  const pkg = u?.package;
  const offerTitle = pkg?.offer === 'modules' ? t('admin.updp_switch_modules_title') : t('admin.updp_switch_open_title');
  const offerDesc = pkg?.offer === 'modules' ? t('admin.updp_switch_modules_desc', { modules: pkg.needs.join(', '), v: st.current }) : t('admin.updp_switch_open_desc', { v: st.current });
  const startSwitch = async () => {
    if (!pkg?.offer) return;
    const ok = await confirm({ title: offerTitle, description: offerDesc, confirmLabel: t('admin.updp_switch_now'), cancelLabel: t('admin.cancel') });
    if (ok) switchPkg.mutate(pkg.offer);
  };
  const start = async () => {
    if (!st.latest) return;
    const ok = await confirm({ title: t('admin.updp_confirm_title', { v: st.latest }), description: t('admin.updp_confirm_desc'), confirmLabel: t('admin.updp_update_now'), cancelLabel: t('admin.cancel') });
    if (ok) install.mutate(st.latest);
  };
  const finish = async () => {
    const ok = await confirm({ title: t('admin.updp_unfinished_title', { v: st.current }), description: t('admin.updp_unfinished_desc'), confirmLabel: t('admin.updp_finish'), cancelLabel: t('admin.cancel') });
    if (ok) install.mutate(st.current);
  };
  const checks = st.configured && !st.dev;
  const channelName = t(channelKey(st.channel));
  const checkButton = checks && (
    <Button size="sm" icon={<RefreshCw className={cn(check.isPending && 'motion-safe:animate-spin')} />} onClick={() => check.mutate()} disabled={check.isPending || running}>
      {check.isPending ? t('admin.updp_checking') : t('admin.upd_check')}
    </Button>
  );
  const terminal = job && (view.kind === 'running' || view.kind === 'finished' || view.kind === 'failed' || (view.kind === 'line' && showLog));
  const jobVersion = job?.params?.version ?? '';
  const jobWhen = job ? fmtRelative(job.ended ?? job.created, lang) : '';
  return (
    <div className="space-y-4">
      {/* the state in one line: up to date, an update, the check that failed */}
      {st.dev ? <Alert tone="info">{t('admin.upd_dev', { v: st.current })}</Alert>
        : u?.unfinished && !st.available && !running ? (
          <Alert tone="warning" title={t('admin.updp_unfinished_title', { v: st.current })}
            action={<Button variant="primary" size="sm" loading={install.isPending} onClick={finish}>{t('admin.updp_finish')}</Button>}>
            {t('admin.updp_unfinished_desc')}
          </Alert>
        )
        : !st.configured ? <Alert tone="info">{t('admin.upd_no_server')}</Alert>
        : running ? <p className="text-sm text-text-2">{t('admin.updp_updating_desc')}</p>
        : st.available ? (
          <Alert tone="info" title={t('admin.updp_available', { v: st.latest ?? '' })}
            action={u?.host
              ? <Button variant="primary" size="sm" icon={<Download />} loading={install.isPending} onClick={start}>{t('admin.updp_update_now')}</Button>
              : undefined}>
            {u?.host ? t('admin.updp_available_desc') : t('admin.updp_no_host')}
          </Alert>
        )
        : st.error ? (
          <Alert tone="danger" title={t('admin.updp_check_failed', { channel: channelName })}
            action={<Button size="sm" icon={<RefreshCw className={cn(check.isPending && 'motion-safe:animate-spin')} />} loading={check.isPending} onClick={() => check.mutate()}>{t('admin.updp_retry')}</Button>}>
            <p className="break-words">{t('admin.updp_check_reason', { error: st.error })}</p>
            <p className="mt-1 text-text-2">{t('admin.updp_check_failed_hint')}</p>
          </Alert>
        )
        : (
          <p className="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-sm text-text-2">
            <span className="inline-flex items-center gap-2 font-medium whitespace-nowrap text-text"><CheckCircle2 className="size-4 text-success" aria-hidden />{t('admin.updp_up_to_date')}</span>
            <span>{t('admin.updp_up_to_date_on', { v: st.current, channel: channelName })}</span>
          </p>
        )}
      <dl className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
        <Fact label={t('admin.updp_installed')}><span className="font-mono">{st.current}</span>{pkg && <span className="text-text-2"> · {pkg.edition === 'modules' ? t('admin.updp_pkg_modules') : t('admin.updp_pkg_open')}</span>}</Fact>
        <Field label={t('admin.updp_channel')} hint={channelHint(t, st.channel, st.stable)}>
          {(id) => <ChannelSelect id={id} value={st.channel} stable={st.stable} disabled={channel.isPending || running || st.dev} onChange={(c) => channel.mutate(c)} />}
        </Field>
        {checks && (
          <>
            <Fact label={t('admin.updp_last_check')}>
              {st.checked_at
                ? <span title={dateTime(st.checked_at)} className={cn(st.error && 'text-danger')}>{fmtRelative(st.checked_at, lang)}{st.error && <> · {t('admin.updp_check_failed_short')}</>}</span>
                : <span className="text-muted">{t('admin.updp_not_checked')}</span>}
            </Fact>
            <Fact label={t('admin.updp_next_check')}>
              {st.next_check_at ? <span title={dateTime(st.next_check_at)}>{fmtRelative(st.next_check_at, lang)}</span> : <span className="text-text-2">{t('admin.updp_every_2h')}</span>}
            </Fact>
          </>
        )}
      </dl>
      <p className="max-w-3xl text-xs text-muted">{t('admin.updp_channel_hint')}</p>
      {u?.servers && <ServerVersions r={u.servers} />}
      {pkg?.offer && u?.host && !st.dev && !running && (
        <Alert tone="info" title={offerTitle}
          action={<Button variant="primary" size="sm" loading={switchPkg.isPending} onClick={startSwitch}>{t('admin.updp_switch_now')}</Button>}>
          {offerDesc}
        </Alert>
      )}
      {job && view.kind === 'line' && (
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2 border-t border-border pt-4 text-sm">
          {view.outcome === 'done' ? <CheckCircle2 className="size-4 shrink-0 text-success" aria-hidden /> : <CircleAlert className="size-4 shrink-0 text-danger" aria-hidden />}
          <span className="min-w-0 text-text" title={dateTime(job.ended ?? job.created)}>
            {t(view.outcome === 'done' ? 'admin.updp_last_done' : view.outcome === 'failed' ? 'admin.updp_last_failed' : 'admin.updp_last_stale', { v: jobVersion, when: jobWhen })}
          </span>
          <Button size="sm" variant="ghost" icon={<ScrollText />} aria-expanded={showLog} onClick={() => setShowLog((x) => !x)}>
            {showLog ? t('admin.updp_hide_log') : t('admin.updp_show_log')}
          </Button>
        </div>
      )}
      {terminal && job && (
        <div className="space-y-2">
          <UpdateProgress job={job} celebrate={view.kind === 'finished'} />
          {view.kind === 'failed' && (
            <div className="flex flex-wrap items-center justify-between gap-3">
              <p className="text-[13px] text-text-2">{t('admin.updp_failed_note', { when: jobWhen })}</p>
              <Button size="sm" icon={<X />} onClick={() => dismiss(job.id)}>{t('admin.updp_dismiss')}</Button>
            </div>
          )}
          {view.kind === 'finished' && <p className="text-xs text-muted">{t('admin.updp_finished_note')}</p>}
        </div>
      )}
      <div className="flex flex-wrap items-center justify-between gap-3 border-t border-border pt-4">
        <p className="max-w-3xl text-xs text-muted">{t('admin.updp_privacy')}</p>
        {checkButton}
      </div>
    </div>
  );
}
