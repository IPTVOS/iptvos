import { useEffect, useMemo, useState } from 'react';
import { Link, useSearchParams } from 'react-router';
import { Ban, CalendarClock, CalendarPlus, CircleCheck, Pencil, Radio, Repeat, RotateCw, Trash2, TriangleAlert } from 'lucide-react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { fromLocalInput, toLocalInput } from '../lib/statuspage';
import {
  Alert, Badge, Button, Card, CardHeader, Checkbox, ComboBox, DataTable, EmptyState, Field, FormModal, Input, PageHeader, RefreshButton, SearchInput,
  Segmented, Select, Skeleton, StatCard, Switch, Toolbar, useConfirmAction, useToast, errorMessage, type Column, type Tone,
} from '../components/ui';

// Planned recordings (streamlink/planned.go): a programme that has not begun
// is recorded when it is on and becomes a title of a library. A rule does the
// same for every episode of a programme.

type State = 'planned' | 'recording' | 'saving' | 'done' | 'failed' | 'cancelled';
interface Warning { code: string; arg: string }
interface Plan {
  id: number; stream_id: number | null; channel: string; rule_id: number | null; library_id: number | null; title: string; year: number; season: number;
  episode: number; sub_title: string; guide_title: string; starts_at: string; ends_at: string; pre_min: number; post_min: number; viewers_first: boolean;
  state: State; error: string; error_arg: string; server_name: string; missing_sec: number; item_id: number | null; removed_at: string | null; warnings: Warning[];
  guide_start: string | null; fixed: boolean; version: number;
}
interface Rule {
  id: number; stream_id: number; channel: string; guide_title: string; weekdays: number[]; from_minute: number | null; to_minute: number | null; only_new: boolean;
  library_id: number; title: string; season: number; pre_min: number; post_min: number; viewers_first: boolean; keep: 'all' | 'days' | 'last'; keep_n: number; version: number;
}
interface Library { id: number; name: string; kind: 'movie' | 'series' }
interface Listing { plans: Plan[]; rules: Rule[]; libraries: Library[]; max_per_server: number; days_ahead: number; history_days: number }
interface Programme { title: string; sub_title?: string; start: string; stop: string; season?: number; episode?: number; shown?: number }
interface Guide { channel: string; why: string; catchup_days: number; has_guide: boolean; repeats: boolean; episodes: boolean; programmes: Programme[] }
interface Chan { id: number; name: string; has_guide?: boolean }
interface Hit { programme: Programme; skip: '' | 'planned' | 'repeat' | 'recorded'; plan: Plan }

const BASE = '/api/admin/engine/recordings';
const MAX_HOURS = 12;
type T = ReturnType<typeof useI18n>['t'];

const when = (iso: string, lang: string) => new Date(iso).toLocaleString(lang, { weekday: 'short', day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });
const clock = (iso: string, lang: string) => new Date(iso).toLocaleTimeString(lang, { hour: '2-digit', minute: '2-digit' });
const whole = (v: string, min: number, max: number) => /^\d+$/.test(v) && Number(v) >= min && Number(v) <= max;
const episodeOf = (p: { season: number; episode: number }) => (p.episode > 0 ? ` · S${String(p.season).padStart(2, '0')}E${String(p.episode).padStart(2, '0')}` : '');

/** What may go wrong with a plan, or went wrong, in words. */
function whyText(t: T, code: string, arg: string): string {
  switch (code) {
    case 'channel_gone': return t('admin.rec_why_channel_gone');
    case 'channel_off': return t('admin.rec_why_channel_off');
    case 'not_allowed': return t('admin.rec_why_not_allowed');
    case 'library_gone': return t('admin.rec_why_library_gone');
    case 'no_server': return t('admin.rec_why_no_server');
    case 'server_away': return t('admin.rec_why_server_away', { server: arg });
    case 'update': return t('admin.rec_why_update', { server: arg });
    case 'library': return t('admin.rec_why_library', { server: arg });
    case 'disk': { const [need, free] = arg.split('/'); return t('admin.rec_why_disk', { need, free }); }
    case 'disk_full': return t('admin.rec_why_disk_full', { server: arg });
    case 'provider': return t('admin.rec_why_provider', { n: arg });
    case 'source': return t('admin.rec_why_source');
    case 'limit': return t('admin.rec_why_limit', { n: arg });
    case 'overlap': return t('admin.rec_why_overlap', { title: arg });
    case 'missed': return t('admin.rec_why_missed');
    case 'nothing': return t('admin.rec_why_nothing');
    case 'import': return t('admin.rec_why_import', { error: arg });
    case 'file_gone': return t('admin.rec_why_file_gone');
    case 'waiting': return t('admin.rec_why_waiting', { server: arg });
    default: return code;
  }
}

function stateLabel(t: T, s: State): string {
  switch (s) {
    case 'planned': return t('admin.rec_state_planned');
    case 'recording': return t('admin.rec_state_recording');
    case 'saving': return t('admin.rec_state_saving');
    case 'done': return t('admin.rec_state_done');
    case 'failed': return t('admin.rec_state_failed');
    default: return t('admin.rec_state_cancelled');
  }
}

/** Whether the plan moves with its programme when the guide moves it. */
const follows = (p: Plan) => !p.fixed && !!p.guide_title && !!p.guide_start;

/** Two plans sharing one recording is no problem: everything else is said as a warning. */
const worries = (p: Plan) => p.warnings.filter((w) => w.code !== 'overlap');

function stateTone(p: Plan): Tone {
  switch (p.state) {
    case 'planned': return p.error || worries(p).length ? 'warning' : 'info';
    case 'recording': return p.error === 'waiting' ? 'info' : p.error ? 'warning' : 'success';
    case 'saving': return 'info';
    case 'done': return p.missing_sec >= 60 ? 'warning' : 'success';
    case 'failed': return 'danger';
    default: return 'neutral';
  }
}

/** The line under a plan's state: what is wrong, or what the title lacks. */
function stateNote(t: T, p: Plan): string {
  switch (p.state) {
    // what keeps it from beginning now (it tries again until its end), then what may go wrong
    case 'planned': return [...(p.error ? [whyText(t, p.error, p.error_arg)] : []), ...p.warnings.filter((w) => w.code !== p.error).map((w) => whyText(t, w.code, w.arg))].join(' ');
    case 'recording': return p.error ? whyText(t, p.error, p.error_arg) : '';
    case 'failed': return whyText(t, p.error, p.error_arg);
    case 'done': return p.removed_at ? t('admin.rec_removed_by_rule') : p.missing_sec >= 60 ? t('admin.rec_missing', { n: Math.round(p.missing_sec / 60) }) : '';
    default: return '';
  }
}

function useDebounced<V>(value: V, ms = 400): V {
  const [v, setV] = useState(value);
  useEffect(() => { const id = setTimeout(() => setV(value), ms); return () => clearTimeout(id); }, [value, ms]);
  return v;
}

const searchChannels = (q: string) => api<Chan[]>('GET', `${BASE}/channels?q=${encodeURIComponent(q)}`);
const useGuide = (streamId?: number) => useQuery({ queryKey: ['recordings-guide', streamId], enabled: !!streamId, queryFn: () => api<Guide>('GET', `${BASE}/guide?stream_id=${streamId}`) });

type Filter = 'coming' | 'running' | 'done' | 'failed' | 'cancelled';
const filterOf = (s: State): Filter => (s === 'planned' ? 'coming' : s === 'recording' || s === 'saving' ? 'running' : s);

export function RecordingsPage() {
  const { t, lang } = useI18n();
  const { canWrite } = useAuth();
  const qc = useQueryClient();
  const act = useConfirmAction();
  const toast = useToast();
  const [sp, setSp] = useSearchParams();
  const list = useQuery({ queryKey: ['recordings'], queryFn: () => api<Listing>('GET', BASE), refetchInterval: 10_000 });
  const [q, setQ] = useState('');
  const [filter, setFilter] = useState<Filter | 'all'>('all');
  const [plan, setPlan] = useState<Plan | 'new' | null>(null);
  const [rule, setRule] = useState<Rule | 'new' | null>(null);
  // the channel editor's "Plan a recording": /recordings?channel=<id>&name=<name>
  const preset = useMemo<Chan | null>(() => (sp.get('channel') ? { id: Number(sp.get('channel')), name: sp.get('name') ?? '' } : null), [sp]);
  useEffect(() => { if (preset && canWrite) setPlan('new'); }, [preset, canWrite]);
  const close = () => { setPlan(null); setRule(null); if (preset) setSp({}, { replace: true }); void qc.invalidateQueries({ queryKey: ['recordings'] }); };

  const data = list.data;
  const plans = data?.plans ?? [];
  const libraries = data?.libraries ?? [];
  const kind = (id: number | null) => libraries.find((l) => l.id === id)?.kind;
  const counts = useMemo(() => {
    const n = { all: plans.length, coming: 0, running: 0, done: 0, failed: 0, cancelled: 0 };
    for (const p of plans) n[filterOf(p.state)]++;
    return n;
  }, [plans]);
  const rows = useMemo(() => {
    const s = q.trim().toLowerCase();
    return plans.filter((p) => (filter === 'all' || filterOf(p.state) === filter) && (!s || p.title.toLowerCase().includes(s) || p.channel.toLowerCase().includes(s)));
  }, [plans, q, filter]);

  const post = (p: Plan, action: 'cancel' | 'retry') => api('POST', `${BASE}/${p.id}/${action}`).then(() => qc.invalidateQueries({ queryKey: ['recordings'] }));
  const cancel = (p: Plan) => act({ title: t('admin.rec_cancel_title', { title: p.title }), confirmLabel: t('admin.rec_cancel_confirm'),
    description: t(p.state === 'recording' ? 'admin.rec_cancel_running' : p.rule_id ? 'admin.rec_cancel_rule' : 'admin.rec_cancel_desc'), success: t('admin.rec_cancelled'), action: () => post(p, 'cancel') });
  const retry = (p: Plan) => post(p, 'retry').then(() => toast(t('admin.rec_retrying')), (e) => toast(errorMessage(e), 'error'));
  const remove = (p: Plan) => api('DELETE', `${BASE}/${p.id}`).then(() => qc.invalidateQueries({ queryKey: ['recordings'] }), (e) => toast(errorMessage(e), 'error'));
  const dropRule = (r: Rule) => act({ title: t('admin.rec_rule_delete_title', { title: r.title }), description: t('admin.rec_rule_delete_desc'), danger: true,
    action: () => api('DELETE', `${BASE}/rules/${r.id}`).then(() => qc.invalidateQueries({ queryKey: ['recordings'] })) });

  const columns: Column<Plan>[] = [
    { key: 'title', header: t('admin.rec_col_programme'), sortValue: (p) => p.title.toLowerCase(), cell: (p) => (
      <span className="block min-w-0">
        {p.state === 'done' && p.item_id && !p.removed_at
          ? <Link to={`/${kind(p.library_id) === 'series' ? 'series' : 'movies'}/${p.item_id}`} className="block truncate font-medium text-text hover:text-primary">{p.title}{episodeOf(p)}</Link>
          : <span className="block truncate font-medium text-text">{p.title}{episodeOf(p)}</span>}
        <span className="block truncate text-[11px] text-muted">{p.channel}{p.server_name ? ` · ${p.server_name}` : ''}{p.sub_title ? ` · ${p.sub_title}` : ''}{p.rule_id ? ` · ${t('admin.rec_by_rule')}` : ''}</span>
      </span>
    ) },
    { key: 'when', header: t('admin.rec_col_when'), width: 'w-56', sortValue: (p) => Date.parse(p.starts_at), cell: (p) => (
      <span className="block whitespace-nowrap tabular">
        <span className="block text-[13px] text-text">{when(p.starts_at, lang)} – {clock(p.ends_at, lang)}</span>
        <span className="block text-[11px] text-muted">{t('admin.rec_margins', { pre: p.pre_min, post: p.post_min })}{p.state === 'planned' ? ` · ${t(follows(p) ? 'admin.rec_follows' : 'admin.rec_fixed')}` : ''}</span>
      </span>
    ) },
    { key: 'state', header: t('admin.status'), sortValue: (p) => ['recording', 'saving', 'planned', 'failed', 'done', 'cancelled'].indexOf(p.state), cell: (p) => {
      const note = stateNote(t, p);
      return (
        <span className="block min-w-0 max-w-96">
          <Badge tone={stateTone(p)} dot pulse={p.state === 'recording'}>{stateLabel(t, p.state)}</Badge>
          {note && <span className="mt-1 block text-xs whitespace-normal text-muted">{note}</span>}
        </span>
      );
    } },
    { key: 'library', header: t('admin.evod_library'), hideBelow: 'xl', cell: (p) => <span className="text-[13px] text-text-2">{libraries.find((l) => l.id === p.library_id)?.name ?? '–'}</span> },
    { key: 'actions', header: '', align: 'right', cell: (p) => canWrite && (
      <span className="flex justify-end gap-0.5">
        {(p.state === 'planned' || p.state === 'recording') && <Button size="icon-sm" variant="ghost" icon={<Pencil />} aria-label={t('admin.edit')} title={t('admin.edit')} onClick={() => setPlan(p)} />}
        {(p.state === 'planned' || p.state === 'recording') && <Button size="icon-sm" variant="ghost" icon={<Ban />} aria-label={t('admin.rec_cancel')} title={t('admin.rec_cancel')} onClick={() => void cancel(p)} />}
        {p.state === 'failed' && <Button size="icon-sm" variant="ghost" icon={<RotateCw />} aria-label={t('admin.retry')} title={t('admin.retry')} onClick={() => void retry(p)} />}
        {(p.state === 'failed' || p.state === 'done' || p.state === 'cancelled') && <Button size="icon-sm" variant="ghost" icon={<Trash2 />} aria-label={t('admin.rec_remove')} title={t('admin.rec_remove')} onClick={() => void remove(p)} />}
      </span>
    ) },
  ];
  const ruleColumns: Column<Rule>[] = [
    { key: 'title', header: t('admin.rec_col_programme'), cell: (r) => (
      <span className="block min-w-0"><span className="block truncate font-medium text-text">{r.title}</span><span className="block truncate text-[11px] text-muted">{r.channel} · {r.guide_title}</span></span>
    ) },
    { key: 'when', header: t('admin.rec_col_when'), cell: (r) => <span className="text-[13px] text-text-2">{ruleWhen(t, lang, r)}</span> },
    { key: 'keep', header: t('admin.rec_keep'), hideBelow: 'md', cell: (r) => <span className="text-[13px] text-text-2">{keepText(t, r.keep, r.keep_n)}</span> },
    { key: 'library', header: t('admin.evod_library'), hideBelow: 'lg', cell: (r) => <span className="text-[13px] text-text-2">{libraries.find((l) => l.id === r.library_id)?.name ?? '–'}</span> },
    { key: 'actions', header: '', align: 'right', cell: (r) => canWrite && (
      <span className="flex justify-end gap-0.5">
        <Button size="icon-sm" variant="ghost" icon={<Pencil />} aria-label={t('admin.edit')} title={t('admin.edit')} onClick={() => setRule(r)} />
        <Button size="icon-sm" variant="ghost" icon={<Trash2 />} aria-label={t('admin.delete')} title={t('admin.delete')} onClick={() => void dropRule(r)} />
      </span>
    ) },
  ];
  const noLibrary = !!data && libraries.length === 0;
  return (
    <div className="space-y-5">
      <PageHeader title={t('admin.nav_recordings')} description={t('admin.rec_sub')}
        actions={<>
          <RefreshButton keys={['recordings']} />
          {canWrite && <Button icon={<Repeat />} disabled={noLibrary} onClick={() => setRule('new')}>{t('admin.rec_rule_new')}</Button>}
          {canWrite && <Button variant="primary" icon={<CalendarPlus />} disabled={noLibrary} onClick={() => setPlan('new')}>{t('admin.rec_new')}</Button>}
        </>} />
      {list.isError && <Alert tone="danger">{(list.error as Error).message}</Alert>}
      {list.isLoading && <Skeleton className="h-40" />}
      {noLibrary && <Alert tone="info">{t('admin.keep_no_library')}</Alert>}
      {data && (
        <div className="grid grid-cols-2 items-stretch gap-4 lg:grid-cols-4">
          <StatCard label={t('admin.rec_filter_coming')} value={counts.coming} icon={<CalendarClock />} />
          <StatCard label={t('admin.rec_filter_running')} value={counts.running} icon={<Radio />} />
          <StatCard label={t('admin.rec_filter_done')} value={counts.done} icon={<CircleCheck />} />
          <StatCard label={t('admin.rec_filter_failed')} value={counts.failed} icon={<TriangleAlert />} />
        </div>
      )}
      {data && (
        <Card>
          {plans.length > 0 && (
            <Toolbar>
              <SearchInput value={q} onChange={setQ} placeholder={t('admin.rec_search')} className="w-full sm:w-72" />
              <Segmented<Filter | 'all'> size="sm" value={filter} onChange={setFilter} options={(['all', 'coming', 'running', 'done', 'failed', 'cancelled'] as const)
                .filter((f) => f === 'all' || counts[f] > 0 || f === filter).map((f) => ({ value: f, label: filterLabel(t, f), count: counts[f] }))} />
            </Toolbar>
          )}
          {plans.length === 0
            ? <EmptyState icon={<CalendarClock />} title={t('admin.rec_none')} description={t('admin.rec_none_desc')}
              action={canWrite && !noLibrary && <Button variant="primary" icon={<CalendarPlus />} onClick={() => setPlan('new')}>{t('admin.rec_new')}</Button>} />
            : <DataTable rows={rows} columns={columns} rowKey={(p) => p.id} pageSize={50} empty={<EmptyState title={t('admin.no_results')} />} />}
          {plans.length > 0 && <p className="border-t border-border px-5 py-3 text-xs text-muted">{t('admin.rec_history_hint', { n: data.history_days })}</p>}
        </Card>
      )}
      {data && (
        <Card>
          <CardHeader icon={<Repeat />} title={t('admin.rec_rules_title')} description={t('admin.rec_rules_desc', { n: data.days_ahead })} />
          {data.rules.length === 0
            ? <EmptyState title={t('admin.rec_rules_none')} description={t('admin.rec_rules_none_desc')} />
            : <DataTable rows={data.rules} columns={ruleColumns} rowKey={(r) => r.id} pageSize={50} />}
        </Card>
      )}
      {data && <LimitCard value={data.max_per_server} disabled={!canWrite} />}
      {plan && data && <PlanModal plan={plan === 'new' ? null : plan} preset={plan === 'new' ? preset : null} libraries={libraries} onClose={close} />}
      {rule && data && <RuleModal rule={rule === 'new' ? null : rule} libraries={libraries} daysAhead={data.days_ahead} onClose={close} />}
    </div>
  );
}

function filterLabel(t: T, f: Filter | 'all'): string {
  switch (f) {
    case 'coming': return t('admin.rec_filter_coming');
    case 'running': return t('admin.rec_filter_running');
    case 'done': return t('admin.rec_filter_done');
    case 'failed': return t('admin.rec_filter_failed');
    case 'cancelled': return t('admin.rec_state_cancelled');
    default: return t('admin.rec_filter_all');
  }
}

function keepText(t: T, keep: Rule['keep'], n: number): string {
  switch (keep) {
    case 'days': return t('admin.rec_keep_days_n', { n });
    case 'last': return t('admin.rec_keep_last_n', { n });
    default: return t('admin.rec_keep_all');
  }
}

const DAYS = [1, 2, 3, 4, 5, 6, 0]; // Monday first; 0 is Sunday, as the server counts
const dayName = (lang: string, d: number) => new Date(2024, 0, 7 + d).toLocaleDateString(lang, { weekday: 'short' }); // 7 January 2024 was a Sunday
const toClock = (m: number | null) => (m == null ? '' : `${String(Math.floor(m / 60)).padStart(2, '0')}:${String(m % 60).padStart(2, '0')}`);
const fromClock = (v: string) => (/^\d\d:\d\d$/.test(v) ? Number(v.slice(0, 2)) * 60 + Number(v.slice(3)) : null);

function ruleWhen(t: T, lang: string, r: Rule): string {
  const days = r.weekdays.length === 0 || r.weekdays.length === 7 ? t('admin.rec_every_day') : DAYS.filter((d) => r.weekdays.includes(d)).map((d) => dayName(lang, d)).join(', ');
  const time = r.from_minute == null || r.to_minute == null ? '' : ` · ${toClock(r.from_minute)}–${toClock(r.to_minute)}`;
  return `${days}${time}${r.only_new ? ` · ${t('admin.rec_only_new_short')}` : ''}`;
}

/** The limit of recordings at once per server. */
function LimitCard({ value, disabled }: { value: number; disabled: boolean }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const [v, setV] = useState(String(value));
  useEffect(() => setV(String(value)), [value]);
  const ok = whole(v, 1, 500);
  const save = () => api('PUT', `${BASE}/settings`, { max_per_server: Number(v) })
    .then(() => { toast(t('admin.saved')); void qc.invalidateQueries({ queryKey: ['recordings'] }); }, (e) => toast(errorMessage(e), 'error'));
  return (
    <Card>
      <CardHeader title={t('admin.rec_limit_title')} description={t('admin.rec_limit_desc')}
        actions={<span className="flex items-center gap-2">
          <Input value={v} inputMode="numeric" maxLength={3} disabled={disabled} aria-label={t('admin.rec_limit_title')} className="w-20!" onChange={(e) => setV(e.target.value)} />
          <Button disabled={disabled || !ok || Number(v) === value} onClick={() => void save()}>{t('admin.save')}</Button>
        </span>} />
    </Card>
  );
}

/** What may go wrong, above the form's buttons. */
function Warnings({ list }: { list: Warning[] }) {
  const { t } = useI18n();
  if (list.length === 0) return null;
  const info = list.filter((w) => w.code === 'overlap'), bad = list.filter((w) => w.code !== 'overlap');
  return (
    <>
      {bad.length > 0 && <Alert tone="warning">{bad.map((w) => <span key={w.code} className="block">{whyText(t, w.code, w.arg)}</span>)}</Alert>}
      {info.map((w) => <Alert key={w.code} tone="info">{whyText(t, w.code, w.arg)}</Alert>)}
    </>
  );
}

function ChannelField({ value, onChange, fixed }: { value: Chan | null; onChange: (c: Chan | null) => void; fixed: boolean }) {
  const { t } = useI18n();
  return (
    <Field label={t('admin.col_channel')} required>
      {(id) => fixed && value ? <Input id={id} value={value.name} disabled readOnly />
        : <ComboBox<Chan> id={id} value={value} onChange={onChange} search={(q) => searchChannels(q)} getKey={(c) => c.id} getLabel={(c) => c.name}
          placeholder={t('admin.tk_channel_ph')} minCharsLabel={t('admin.tk_channel_min', { n: 2 })} emptyLabel={t('admin.tk_channel_none')}
          loadingLabel={t('admin.tk_channel_searching')} errorLabel={t('admin.tk_channel_failed')} clearLabel={t('admin.tk_channel_clear')} />}
    </Field>
  );
}

/** Before and after, the library and who goes first: what a plan and a rule share. */
function Margins({ pre, post, setPre, setPost, lockPre }: { pre: string; post: string; setPre: (v: string) => void; setPost: (v: string) => void; lockPre?: boolean }) {
  const { t } = useI18n();
  return (
    <div className="grid gap-3 sm:grid-cols-2">
      <Field label={t('admin.rec_pre')} hint={t('admin.rec_margin_hint')}>{(id) => <Input id={id} value={pre} inputMode="numeric" maxLength={2} disabled={lockPre} onChange={(e) => setPre(e.target.value)} />}</Field>
      <Field label={t('admin.rec_post')}>{(id) => <Input id={id} value={post} inputMode="numeric" maxLength={3} onChange={(e) => setPost(e.target.value)} />}</Field>
    </div>
  );
}

function PlanModal({ plan, preset, libraries, onClose }: { plan: Plan | null; preset: Chan | null; libraries: Library[]; onClose: () => void }) {
  const { t, lang } = useI18n();
  const running = plan?.state === 'recording'; // only its end can change
  const [chan, setChan] = useState<Chan | null>(plan?.stream_id ? { id: plan.stream_id, name: plan.channel } : preset);
  const guide = useGuide(chan?.id).data;
  const [pick, setPick] = useState('');
  const [from, setFrom] = useState(toLocalInput(plan?.starts_at));
  const [to, setTo] = useState(toLocalInput(plan?.ends_at));
  const [pre, setPre] = useState(String(plan?.pre_min ?? 2));
  const [post, setPost] = useState(String(plan?.post_min ?? 10));
  const [library, setLibrary] = useState(String(plan?.library_id ?? libraries[0]?.id ?? ''));
  const [title, setTitle] = useState(plan?.title ?? '');
  const [year, setYear] = useState(plan?.year ? String(plan.year) : '');
  const [season, setSeason] = useState(String(plan?.season || 1));
  const [episode, setEpisode] = useState(plan?.episode ? String(plan.episode) : '');
  const [subTitle, setSubTitle] = useState(plan?.sub_title ?? '');
  const [guideTitle, setGuideTitle] = useState(plan?.guide_title ?? '');
  const [keeps, setKeeps] = useState(plan ? !plan.viewers_first : false);
  // times that are the guide's programme follow it; times set by hand are fixed
  const [fixed, setFixed] = useState(plan ? !follows(plan) : true);
  const series = libraries.find((l) => String(l.id) === library)?.kind === 'series';
  const choose = (v: string) => {
    setPick(v);
    const p = guide?.programmes.find((x) => x.start === v);
    if (!p) { if (!plan?.rule_id) setGuideTitle(''); setFixed(true); return; }
    setFixed(false);
    setFrom(toLocalInput(p.start)); setTo(toLocalInput(p.stop)); setTitle(p.title); setGuideTitle(p.title); setSubTitle(p.sub_title ?? '');
    if (p.episode) { setEpisode(String(p.episode)); if (p.season) setSeason(String(p.season)); }
  };
  const start = fromLocalInput(from), end = fromLocalInput(to);
  const length = start && end ? Date.parse(end) - Date.parse(start) : 0;
  const wrong = !!start && !!end && (length <= 0 || length > MAX_HOURS * 3_600_000);
  const ready = !!chan && !!start && !!end && !wrong && !!title.trim() && !!library && whole(pre, 0, 60) && whole(post, 0, 180) && (year === '' || whole(year, 1900, 2100)) &&
    (!series || (whole(season, 0, 999) && whole(episode, 1, 9999)));
  const body = useMemo(() => ({ stream_id: chan?.id ?? 0, library_id: Number(library), title: title.trim(), year: Number(year || 0), season: series ? Number(season) : 0,
    episode: series ? Number(episode) : 0, sub_title: subTitle, guide_title: guideTitle, starts_at: start, ends_at: end, pre_min: Number(pre), post_min: Number(post), viewers_first: !keeps,
    version: plan?.version ?? 0 }),
  [chan, library, title, year, series, season, episode, subTitle, guideTitle, start, end, pre, post, keeps, plan]);
  // what may go wrong, asked while the form is filled in
  const asked = useDebounced(ready && !running ? JSON.stringify(body) : '');
  const check = useQuery({ queryKey: ['recordings-check', asked], enabled: !!asked, retry: false, queryFn: () => api<Plan>('POST', `${BASE}/check`, JSON.parse(asked)) });
  const coming = (guide?.programmes ?? []).filter((p) => Date.parse(p.stop) > Date.now());
  return (
    <FormModal onClose={onClose} title={t(plan ? 'admin.rec_edit_title' : 'admin.rec_new')} submitLabel={t(plan ? 'admin.save' : 'admin.rec_submit')} submitDisabled={!ready}
      success={t(plan ? 'admin.saved' : 'admin.rec_planned')} description={t(running ? 'admin.rec_edit_running' : 'admin.rec_new_desc')}
      onSubmit={async () => { await api(plan ? 'PUT' : 'POST', plan ? `${BASE}/${plan.id}` : BASE, body); onClose(); }}>
      <ChannelField value={chan} onChange={(c) => { setChan(c); setPick(''); }} fixed={!!plan} />
      {chan && guide && guide.why !== '' && <Alert tone="warning">{whyText(t, guide.why, '')}</Alert>}
      {chan && guide && !guide.has_guide && !running && <Alert tone="info">{t('admin.rec_no_guide')}</Alert>}
      {chan && guide && coming.length > 0 && !running && <Field label={t('admin.keep_programme')}>
        {(id) => <Select id={id} value={pick} onChange={(e) => choose(e.target.value)}>
          <option value="">{plan && !fixed ? t('admin.rec_keep_programme', { title: plan.guide_title }) : t('admin.keep_own_time')}</option>
          {coming.map((p) => <option key={p.start} value={p.start}>{when(p.start, lang)} · {p.title}{p.sub_title ? ` · ${p.sub_title}` : ''}</option>)}
        </Select>}
      </Field>}
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={t('admin.keep_from')}>
          {(id) => <Input id={id} type="datetime-local" value={from} disabled={running} onChange={(e) => { setFrom(e.target.value); setPick(''); setFixed(true); }} />}
        </Field>
        <Field label={t('admin.keep_to')} error={wrong ? t('admin.keep_too_long', { n: MAX_HOURS }) : undefined}>
          {(id) => <Input id={id} type="datetime-local" value={to} onChange={(e) => { setTo(e.target.value); setPick(''); setFixed(true); }} />}
        </Field>
      </div>
      <p className="text-xs text-muted"><span className="font-semibold text-text-2">{t(fixed ? 'admin.rec_fixed' : 'admin.rec_follows')}.</span> {t(fixed ? 'admin.rec_fixed_hint' : 'admin.rec_follows_hint')}</p>
      <Margins pre={pre} post={post} setPre={setPre} setPost={setPost} lockPre={running} />
      {!running && <>
        <Field label={t('admin.evod_library')}>
          {(id) => <Select id={id} value={library} onChange={(e) => setLibrary(e.target.value)}>
            {libraries.map((l) => <option key={l.id} value={l.id}>{l.name} · {t(l.kind === 'series' ? 'admin.evod_kind_series' : 'admin.evod_kind_movie')}</option>)}
          </Select>}
        </Field>
        <div className="grid gap-3 sm:grid-cols-[1fr_7rem]">
          <Field label={t('admin.keep_name')}>{(id) => <Input id={id} value={title} maxLength={200} onChange={(e) => setTitle(e.target.value)} />}</Field>
          <Field label={t('admin.keep_year')}>{(id) => <Input id={id} value={year} inputMode="numeric" maxLength={4} onChange={(e) => setYear(e.target.value)} />}</Field>
        </div>
        {series && <div className="grid gap-3 sm:grid-cols-2">
          <Field label={t('admin.keep_season')}>{(id) => <Input id={id} value={season} inputMode="numeric" maxLength={3} onChange={(e) => setSeason(e.target.value)} />}</Field>
          <Field label={t('admin.keep_episode')}>{(id) => <Input id={id} value={episode} inputMode="numeric" maxLength={4} onChange={(e) => setEpisode(e.target.value)} />}</Field>
        </div>}
        <Switch checked={keeps} onChange={setKeeps} label={t('admin.rec_keeps_conn')} description={t(keeps ? 'admin.rec_keeps_conn_on' : 'admin.rec_keeps_conn_off')} />
        {chan && guide && guide.why === '' && guide.catchup_days === 0 && <p className="text-xs text-muted">{t('admin.rec_no_catchup_hint')}</p>}
        <Warnings list={check.data?.warnings ?? []} />
      </>}
    </FormModal>
  );
}

function RuleModal({ rule, libraries, daysAhead, onClose }: { rule: Rule | null; libraries: Library[]; daysAhead: number; onClose: () => void }) {
  const { t, lang } = useI18n();
  const [chan, setChan] = useState<Chan | null>(rule ? { id: rule.stream_id, name: rule.channel } : null);
  const guide = useGuide(chan?.id).data;
  const [guideTitle, setGuideTitle] = useState(rule?.guide_title ?? '');
  const [title, setTitle] = useState(rule?.title ?? '');
  const [days, setDays] = useState<number[]>(rule?.weekdays ?? []);
  const [from, setFrom] = useState(toClock(rule?.from_minute ?? null));
  const [to, setTo] = useState(toClock(rule?.to_minute ?? null));
  const [onlyNew, setOnlyNew] = useState(rule?.only_new ?? false);
  const [library, setLibrary] = useState(String(rule?.library_id ?? libraries[0]?.id ?? ''));
  const [season, setSeason] = useState(String(rule?.season || 1));
  const [pre, setPre] = useState(String(rule?.pre_min ?? 2));
  const [post, setPost] = useState(String(rule?.post_min ?? 10));
  const [keeps, setKeeps] = useState(rule ? !rule.viewers_first : false);
  const [older, setOlder] = useState<'' | 'delete' | 'keep'>('');
  const [keep, setKeep] = useState<Rule['keep']>(rule?.keep ?? 'all');
  const [keepN, setKeepN] = useState(String(rule?.keep_n || 10));
  const series = libraries.find((l) => String(l.id) === library)?.kind === 'series';
  const titles = useMemo(() => [...new Set((guide?.programmes ?? []).map((p) => p.title))].sort((a, b) => a.localeCompare(b, lang)), [guide, lang]);
  const windowOk = (from === '') === (to === '') && (from === '' || (fromClock(from) != null && fromClock(to) != null));
  const ready = !!chan && !!guideTitle.trim() && !!title.trim() && !!library && windowOk && whole(pre, 0, 60) && whole(post, 0, 180) && (!series || whole(season, 0, 999)) &&
    (keep === 'all' || whole(keepN, 1, 3650));
  const body = useMemo(() => ({ id: rule?.id ?? 0, stream_id: chan?.id ?? 0, guide_title: guideTitle.trim(), weekdays: days.length === 7 ? [] : days, from_minute: fromClock(from), to_minute: fromClock(to),
    only_new: onlyNew, library_id: Number(library), title: title.trim(), season: series ? Number(season) : 0, pre_min: Number(pre), post_min: Number(post), viewers_first: !keeps,
    keep, keep_n: keep === 'all' ? 0 : Number(keepN), version: rule?.version ?? 0 }), [rule, chan, guideTitle, days, from, to, onlyNew, library, title, series, season, pre, post, keeps, keep, keepN]);
  const asked = useDebounced(ready ? JSON.stringify(body) : '');
  const preview = useQuery({ queryKey: ['recordings-rule-preview', asked], enabled: !!asked, retry: false, queryFn: () => api<{ hits: Hit[]; keep_older: number }>('POST', `${BASE}/rules/preview`, JSON.parse(asked)) });
  const hits = preview.data?.hits ?? [];
  // a changed "keep" deletes nothing recorded before by itself: the operator says what happens to those
  const keepOlder = preview.data?.keep_older ?? 0;
  const keepChanged = !!rule && (keep !== rule.keep || (keep !== 'all' && Number(keepN) !== rule.keep_n));
  const taken = hits.filter((h) => h.skip !== 'repeat' && h.skip !== 'recorded').length;
  return (
    <FormModal onClose={onClose} width={640} title={t(rule ? 'admin.rec_rule_edit' : 'admin.rec_rule_new')} submitLabel={t('admin.save')}
      submitDisabled={!ready || (keepChanged && (!preview.data || preview.isFetching || asked !== JSON.stringify(body) || (keepOlder > 0 && !older)))}
      description={t('admin.rec_rule_desc')}
      onSubmit={async () => { await api(rule ? 'PUT' : 'POST', rule ? `${BASE}/rules/${rule.id}` : `${BASE}/rules`, keepOlder > 0 ? { ...body, older, older_n: keepOlder } : body); onClose(); }}>
      <ChannelField value={chan} onChange={(c) => { setChan(c); if (!rule) setGuideTitle(''); }} fixed={!!rule} />
      {chan && guide && guide.why !== '' && <Alert tone="warning">{whyText(t, guide.why, '')}</Alert>}
      {chan && guide && !guide.has_guide && <Alert tone="warning">{t('admin.rec_rule_no_guide')}</Alert>}
      <Field label={t('admin.rec_rule_programme')} hint={t('admin.rec_rule_programme_hint')} required>
        {(id) => titles.length > 0 && (guideTitle === '' || titles.includes(guideTitle))
          ? <Select id={id} value={guideTitle} onChange={(e) => { setGuideTitle(e.target.value); if (!title) setTitle(e.target.value); }}>
            <option value="">–</option>
            {titles.map((x) => <option key={x} value={x}>{x}</option>)}
          </Select>
          : <Input id={id} value={guideTitle} maxLength={200} onChange={(e) => setGuideTitle(e.target.value)} />}
      </Field>
      <Field label={t('admin.rec_days')} hint={t('admin.rec_days_hint')}>
        {() => <div className="flex flex-wrap gap-x-4 gap-y-2">
          {DAYS.map((d) => <Checkbox key={d} checked={days.includes(d)} label={dayName(lang, d)} onChange={(on) => setDays(on ? [...days, d] : days.filter((x) => x !== d))} />)}
        </div>}
      </Field>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={t('admin.rec_starts_from')} hint={t('admin.rec_window_hint')} error={windowOk ? undefined : t('admin.rec_window_both')}>
          {(id) => <Input id={id} type="time" value={from} onChange={(e) => setFrom(e.target.value)} />}
        </Field>
        <Field label={t('admin.rec_starts_to')}>{(id) => <Input id={id} type="time" value={to} onChange={(e) => setTo(e.target.value)} />}</Field>
      </div>
      <Switch checked={onlyNew} onChange={setOnlyNew} label={t('admin.rec_only_new')}
        description={t(chan && guide && !guide.repeats ? 'admin.rec_only_new_untold' : 'admin.rec_only_new_desc')} />
      <Field label={t('admin.evod_library')}>
        {(id) => <Select id={id} value={library} onChange={(e) => setLibrary(e.target.value)}>
          {libraries.map((l) => <option key={l.id} value={l.id}>{l.name} · {t(l.kind === 'series' ? 'admin.evod_kind_series' : 'admin.evod_kind_movie')}</option>)}
        </Select>}
      </Field>
      <div className={series ? 'grid gap-3 sm:grid-cols-[1fr_7rem]' : undefined}>
        <Field label={t('admin.keep_name')} hint={series ? undefined : t('admin.rec_rule_films_hint')}>{(id) => <Input id={id} value={title} maxLength={150} onChange={(e) => setTitle(e.target.value)} />}</Field>
        {series && <Field label={t('admin.keep_season')}>{(id) => <Input id={id} value={season} inputMode="numeric" maxLength={3} onChange={(e) => setSeason(e.target.value)} />}</Field>}
      </div>
      {series && <p className="text-xs text-muted">{t(chan && guide?.episodes ? 'admin.rec_rule_numbers_guide' : 'admin.rec_rule_numbers_count')}</p>}
      <Margins pre={pre} post={post} setPre={setPre} setPost={setPost} />
      <div className="grid gap-3 sm:grid-cols-[1fr_7rem]">
        <Field label={t('admin.rec_keep')} hint={t('admin.rec_keep_hint')}>
          {(id) => <Select id={id} value={keep} onChange={(e) => setKeep(e.target.value as Rule['keep'])}>
            <option value="all">{t('admin.rec_keep_all')}</option>
            <option value="days">{t('admin.rec_keep_days')}</option>
            <option value="last">{t('admin.rec_keep_last')}</option>
          </Select>}
        </Field>
        {keep !== 'all' && <Field label={t(keep === 'days' ? 'admin.rec_keep_n_days' : 'admin.rec_keep_n_last')}>
          {(id) => <Input id={id} value={keepN} inputMode="numeric" maxLength={4} onChange={(e) => setKeepN(e.target.value)} />}
        </Field>}
      </div>
      {keepChanged && keepOlder > 0 && <Field label={t('admin.rec_older', { n: keepOlder })} hint={t('admin.rec_older_hint')} required>
        {(id) => <Select id={id} value={older} onChange={(e) => setOlder(e.target.value as typeof older)}>
          <option value="">–</option>
          <option value="keep">{t('admin.rec_older_keep')}</option>
          <option value="delete">{t('admin.rec_older_delete', { n: keepOlder })}</option>
        </Select>}
      </Field>}
      <Switch checked={keeps} onChange={setKeeps} label={t('admin.rec_keeps_conn')} description={t(keeps ? 'admin.rec_keeps_conn_on' : 'admin.rec_keeps_conn_off')} />
      {ready && (
        <div className="rounded-lg border border-border p-4">
          <div className="text-[13px] font-medium text-text-2">{t('admin.rec_rule_preview', { n: daysAhead })}</div>
          {preview.isError && <p className="mt-2 text-[13px] text-danger">{(preview.error as Error).message}</p>}
          {preview.data && hits.length === 0 && <p className="mt-2 text-[13px] text-muted">{t('admin.rec_rule_preview_none')}</p>}
          {hits.length > 0 && <ul className="mt-2 max-h-56 space-y-2 overflow-y-auto">
            {hits.map((h) => {
              const notes = h.skip ? [skipText(t, h.skip)] : h.plan.warnings.map((w) => whyText(t, w.code, w.arg));
              return (
                <li key={h.programme.start} className="text-[13px]">
                  <span className={h.skip === 'repeat' || h.skip === 'recorded' ? 'text-muted' : 'text-text'}>
                    {when(h.programme.start, lang)} – {clock(h.programme.stop, lang)}{h.programme.sub_title ? ` · ${h.programme.sub_title}` : ''}{h.skip ? '' : episodeOf(h.plan)}
                  </span>
                  {notes.length > 0 && <span className="block text-xs text-muted">{notes.join(' ')}</span>}
                </li>
              );
            })}
          </ul>}
          {hits.length > 0 && <p className="mt-2 text-xs text-muted">{t('admin.rec_rule_preview_n', { n: taken })}</p>}
        </div>
      )}
    </FormModal>
  );
}

function skipText(t: T, skip: Hit['skip']): string {
  switch (skip) {
    case 'repeat': return t('admin.rec_skip_repeat');
    case 'recorded': return t('admin.rec_skip_recorded');
    default: return t('admin.rec_skip_planned');
  }
}
