import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { CalendarClock, CalendarPlus, CircleStop, Clock, Pencil, Play, Siren, Wrench, XCircle } from 'lucide-react';
import { api } from '../lib/api';
import { useAuth } from '../lib/auth';
import { useI18n } from '../lib/i18n';
import { fromLocalInput, toLocalInput, type Maintenance, type StatusPageAdmin } from '../lib/statuspage';
import { spanText, useCountdown } from '../components/status/Maintenance';
import {
  Alert, Badge, Button, Card, Checkbox, DataTable, EmptyState, Field, FormModal, Input, Menu, NumberInput, Select, Switch, Textarea,
  actionsColumn, useConfirm, useToast, type Column, type MenuItem, type Tone,
} from '../components/ui';

// Monitor › Incidents › Maintenance (#187): windows announced ahead on the
// status page, the customer area, the reseller panel and (optionally) in the
// apps' broadcast message; started, extended, ended or cancelled here or with
// `iptvos maintenance` on the server. Their components' checks pause.

interface List { maintenance: Maintenance[]; now: string }

const stateTone: Record<Maintenance['state'], Tone> = { scheduled: 'info', running: 'warning', done: 'success', cancelled: 'neutral' };

function Left({ m }: { m: Maintenance }) {
  const { t } = useI18n();
  const d = useCountdown(m.state === 'running' ? m.ends_at : m.starts_at);
  return <span className="text-xs text-muted tabular-nums">{t(m.state === 'running' ? 'account.mt_ends_in' : 'account.mt_starts_in', { d })}</span>;
}

export function MaintenancePanel() {
  const { t, lang } = useI18n();
  const { canWrite } = useAuth();
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const q = useQuery({ queryKey: ['maintenance'], refetchInterval: 30_000, queryFn: () => api<List>('GET', '/api/admin/maintenance') });
  const comps = useQuery({ queryKey: ['status-page-admin'], queryFn: () => api<StatusPageAdmin>('GET', '/api/admin/status-page') });
  const [edit, setEdit] = useState<Partial<Maintenance> | null>(null);
  const [now, setNow] = useState(false);
  const [extend, setExtend] = useState<Maintenance | null>(null);
  const names: Record<string, string> = { servers: t('admin.st_all_servers') };
  for (const c of comps.data?.components ?? []) names[c.key] = c.kind === 'server' && c.team_name !== c.name ? `${c.name} (${c.team_name})` : c.name;
  const refresh = () => { qc.invalidateQueries({ queryKey: ['maintenance'] }); qc.invalidateQueries({ queryKey: ['public-maintenance'] }); };
  const act = async (m: Maintenance, action: string, body?: object) => {
    try { await api('POST', `/api/admin/maintenance/${m.id}/${action}`, body); refresh(); toast(t(`admin.mt_done_${action}`)); }
    catch (e) { toast((e as Error).message, 'error'); }
  };
  const menu = (m: Maintenance): (MenuItem | 'separator')[] => {
    const open = m.state === 'scheduled' || m.state === 'running';
    if (!canWrite || !open) return [];
    return [
      { label: t('admin.mt_edit'), icon: <Pencil />, onSelect: () => setEdit(m) },
      ...(m.state === 'scheduled' ? [{ label: t('admin.mt_start_now'), icon: <Play />, onSelect: async () => {
        if (await confirm({ title: t('admin.mt_start_title'), description: t('admin.mt_start_desc'), confirmLabel: t('admin.mt_start_now'), cancelLabel: t('admin.cancel') })) act(m, 'start');
      } }] : []),
      { label: t('admin.mt_extend'), icon: <Clock />, onSelect: () => setExtend(m) },
      ...(m.state === 'running' ? [{ label: t('admin.mt_end_now'), icon: <CircleStop />, onSelect: async () => {
        if (await confirm({ title: t('admin.mt_end_title'), description: t('admin.mt_end_desc'), confirmLabel: t('admin.mt_end_now'), cancelLabel: t('admin.cancel') })) act(m, 'end');
      } }] : []),
      ...(m.state === 'scheduled' ? ['separator' as const, { label: t('admin.mt_cancel'), icon: <XCircle />, danger: true, onSelect: async () => {
        if (await confirm({ title: t('admin.mt_cancel_title'), description: t('admin.mt_cancel_desc'), confirmLabel: t('admin.mt_cancel'), cancelLabel: t('admin.cancel'), danger: true })) act(m, 'cancel');
      } }] : []),
    ];
  };
  const cols: Column<Maintenance>[] = [
    { key: 'state', header: t('admin.oi_state'), width: 'w-36', cell: (m) => <span className="inline-flex flex-wrap gap-1">
      <Badge tone={stateTone[m.state]} dot pulse={m.state === 'running'}>{t(`admin.mt_state_${m.state}`)}</Badge>
      {m.emergency && <Badge tone="danger">{t('admin.mt_emergency')}</Badge>}</span> },
    { key: 'title', header: t('admin.mt_title'), className: 'w-full max-w-0', mobile: 'title', cell: (m) => <div className="min-w-0">
      <p className="truncate font-medium text-text" title={m.title}>{m.title}</p>
      <p className="truncate text-xs text-muted">{m.components.length === 0 ? t('admin.mt_all') : m.components.map((k) => names[k] ?? k).join(', ')}</p></div> },
    { key: 'when', header: t('admin.mt_when'), width: 'w-72', cell: (m) => <div className="min-w-0">
      <p className="text-sm text-text tabular-nums">{spanText(m.starts_at, m.ends_at, lang)}</p>
      {(m.state === 'scheduled' || m.state === 'running') && <Left m={m} />}</div> },
    { key: 'announce', header: t('admin.mt_announce'), width: 'w-48', hideBelow: 'lg', cell: (m) => <div className="text-sm text-text-2">
      <p className="tabular-nums">{m.announce_from ? new Date(m.announce_from).toLocaleString(lang, { dateStyle: 'medium', timeStyle: 'short' }) : t('admin.mt_announce_now')}</p>
      {m.broadcast && <p className="text-xs text-muted">{t('admin.mt_broadcast_short')}</p>}
      {m.reseller_read_only && <p className="text-xs text-muted">{t('admin.mt_read_only_short')}</p>}</div> },
    actionsColumn(t('admin.actions'), (m) => menu(m).length > 0 ? <Menu items={menu(m)} label={t('admin.actions')} /> : null),
  ];
  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <p className="max-w-3xl text-sm text-text-2">{t('admin.mt_sub')}</p>
        {canWrite && <div className="flex flex-wrap gap-2">
          <Button icon={<Siren />} onClick={() => setNow(true)}>{t('admin.mt_emergency_start')}</Button>
          <Button variant="primary" icon={<CalendarPlus />} onClick={() => setEdit({ title: '', body: '', components: [], broadcast: false })}>{t('admin.mt_new')}</Button>
        </div>}
      </div>
      {q.isError && q.data && <Alert tone="danger">{(q.error as Error).message}</Alert>}
      <Card>
        <DataTable rows={q.data?.maintenance} loading={q.isLoading} columns={cols} rowKey={(m) => m.id} fixed
          empty={<EmptyState icon={<CalendarClock />} title={t('admin.mt_empty')} description={t('admin.mt_empty_desc')} />} />
      </Card>
      {edit && <MaintenanceForm m={edit} names={names} onClose={() => setEdit(null)} onSaved={refresh} />}
      {now && <EmergencyForm names={names} onClose={() => setNow(false)} onSaved={refresh} />}
      {extend && <ExtendForm m={extend} onClose={() => setExtend(null)} onSaved={refresh} />}
    </div>
  );
}

/** Which components a window covers: everything, or the ones ticked. */
function ComponentsField({ value, onChange, names }: { value: string[]; onChange: (v: string[]) => void; names: Record<string, string> }) {
  const { t } = useI18n();
  const all = value.length === 0;
  const keys = Object.keys(names);
  return (
    <Field label={t('admin.mt_components')} hint={t('admin.mt_components_hint')}>
      {() => (
        <div className="space-y-2 rounded-md border border-border p-3">
          <Checkbox checked={all} onChange={(v) => onChange(v ? [] : keys.slice(0, 1))} label={t('admin.mt_all')} />
          {!all && <div className="grid gap-2 border-t border-border pt-2 sm:grid-cols-2">
            {keys.map((k) => <Checkbox key={k} checked={value.includes(k)} label={names[k]}
              onChange={(v) => onChange(v ? [...value, k] : value.filter((x) => x !== k))} />)}
          </div>}
        </div>
      )}
    </Field>
  );
}

const ANNOUNCE = [0, 1, 3, 7] as const; // days ahead; -1: custom

/** Schedule a window ahead, or change one. */
function MaintenanceForm({ m, names, onClose, onSaved }: { m: Partial<Maintenance>; names: Record<string, string>; onClose: () => void; onSaved: () => void }) {
  const { t } = useI18n();
  const running = m.state === 'running';
  const start0 = m.starts_at ?? new Date(Date.now() + 2 * 86400_000).toISOString();
  const [title, setTitle] = useState(m.title ?? '');
  const [body, setBody] = useState(m.body ?? '');
  const [start, setStart] = useState(toLocalInput(start0));
  const [end, setEnd] = useState(toLocalInput(m.ends_at ?? new Date(new Date(start0).getTime() + 2 * 3600_000).toISOString()));
  const ahead0 = m.id ? (m.announce_from ? -1 : 0) : 3;
  const [ahead, setAhead] = useState<number>(ahead0);
  const [announce, setAnnounce] = useState(toLocalInput(m.announce_from));
  const [components, setComponents] = useState<string[]>(m.components ?? []);
  const [broadcast, setBroadcast] = useState(!!m.broadcast);
  const [readOnly, setReadOnly] = useState(!!m.reseller_read_only);
  const announceAt = () => {
    if (ahead === 0) return null;
    if (ahead === -1) return fromLocalInput(announce);
    const s = fromLocalInput(start);
    return s ? new Date(new Date(s).getTime() - ahead * 86400_000).toISOString() : null;
  };
  const submit = async () => {
    const body_ = { title, body, components, starts_at: fromLocalInput(start), ends_at: fromLocalInput(end), announce_from: announceAt(), broadcast, reseller_read_only: readOnly };
    if (m.id) await api('PUT', `/api/admin/maintenance/${m.id}`, body_);
    else await api('POST', '/api/admin/maintenance', body_);
    onSaved();
    onClose();
  };
  return (
    <FormModal title={m.id ? t('admin.mt_edit_title') : t('admin.mt_new_title')} description={t('admin.mt_form_sub')} onClose={onClose} onSubmit={submit} width={640}
      submitLabel={m.id ? t('admin.save') : t('admin.mt_schedule')} submitDisabled={!title.trim() || !start || !end} success={t('admin.saved')}>
      <div className="space-y-4">
        <Field label={t('admin.mt_title')} required>{(id) => <Input id={id} value={title} maxLength={120} onChange={(e) => setTitle(e.target.value)} placeholder={t('admin.mt_title_ph')} />}</Field>
        <Field label={t('admin.mt_text')} hint={t('admin.mt_text_hint')}>{(id) => <Textarea id={id} rows={3} value={body} maxLength={2000} onChange={(e) => setBody(e.target.value)} />}</Field>
        <div className="grid items-start gap-4 sm:grid-cols-2">
          <Field label={t('admin.mt_starts')} hint={running ? t('admin.mt_running_start') : undefined}>{(id) => <Input id={id} type="datetime-local" value={start} disabled={running} onChange={(e) => setStart(e.target.value)} />}</Field>
          <Field label={t('admin.mt_ends')}>{(id) => <Input id={id} type="datetime-local" value={end} onChange={(e) => setEnd(e.target.value)} />}</Field>
        </div>
        {!running && <div className="grid items-start gap-4 sm:grid-cols-2">
          <Field label={t('admin.mt_announce')} hint={t('admin.mt_announce_hint')}>
            {(id) => (
              <Select id={id} value={ahead} onChange={(e) => setAhead(Number(e.target.value))}>
                {ANNOUNCE.map((d) => <option key={d} value={d}>{d === 0 ? t('admin.mt_announce_now') : t('admin.mt_announce_days', { n: d })}</option>)}
                <option value={-1}>{t('admin.mt_announce_custom')}</option>
              </Select>
            )}
          </Field>
          {ahead === -1 && <Field label={t('admin.mt_announce_from')}>{(id) => <Input id={id} type="datetime-local" value={announce} onChange={(e) => setAnnounce(e.target.value)} />}</Field>}
        </div>}
        <ComponentsField value={components} onChange={setComponents} names={names} />
        <Switch checked={broadcast} onChange={setBroadcast} label={t('admin.mt_broadcast')} description={t('admin.mt_broadcast_desc')} />
        <Switch checked={readOnly} onChange={setReadOnly} label={t('admin.mt_read_only')} description={t('admin.mt_read_only_desc')} />
      </div>
    </FormModal>
  );
}

/** Start a window now: no announcement ahead (an urgent update, a server down). */
function EmergencyForm({ names, onClose, onSaved }: { names: Record<string, string>; onClose: () => void; onSaved: () => void }) {
  const { t } = useI18n();
  const [title, setTitle] = useState('');
  const [body, setBody] = useState('');
  const [minutes, setMinutes] = useState(60);
  const [components, setComponents] = useState<string[]>([]);
  const [broadcast, setBroadcast] = useState(false);
  const [readOnly, setReadOnly] = useState(false);
  return (
    <FormModal title={t('admin.mt_emergency_title')} description={t('admin.mt_emergency_sub')} onClose={onClose} width={640}
      submitLabel={t('admin.mt_start_now')} submitIcon={<Wrench />} submitDisabled={!title.trim() || minutes < 1} success={t('admin.mt_done_start')}
      onSubmit={async () => { await api('POST', '/api/admin/maintenance', { title, body, components, now: true, minutes, broadcast, reseller_read_only: readOnly }); onSaved(); onClose(); }}>
      <div className="space-y-4">
        <Field label={t('admin.mt_title')} required>{(id) => <Input id={id} value={title} maxLength={120} onChange={(e) => setTitle(e.target.value)} placeholder={t('admin.mt_title_ph')} />}</Field>
        <Field label={t('admin.mt_text')} hint={t('admin.mt_text_hint')}>{(id) => <Textarea id={id} rows={3} value={body} maxLength={2000} onChange={(e) => setBody(e.target.value)} />}</Field>
        <Field label={t('admin.mt_length')} hint={t('admin.mt_length_hint')}>{(id) => <NumberInput id={id} value={minutes} min={1} max={20160} onChange={setMinutes} integer trailing={t('admin.minutes')} />}</Field>
        <ComponentsField value={components} onChange={setComponents} names={names} />
        <Switch checked={broadcast} onChange={setBroadcast} label={t('admin.mt_broadcast')} description={t('admin.mt_broadcast_desc')} />
        <Switch checked={readOnly} onChange={setReadOnly} label={t('admin.mt_read_only')} description={t('admin.mt_read_only_desc')} />
      </div>
    </FormModal>
  );
}

function ExtendForm({ m, onClose, onSaved }: { m: Maintenance; onClose: () => void; onSaved: () => void }) {
  const { t, lang } = useI18n();
  const [minutes, setMinutes] = useState(30);
  const until = new Date(new Date(m.ends_at).getTime() + minutes * 60_000).toISOString();
  return (
    <FormModal title={t('admin.mt_extend_title')} description={m.title} onClose={onClose} submitLabel={t('admin.mt_extend')} submitDisabled={minutes < 1} success={t('admin.mt_done_extend')}
      onSubmit={async () => { await api('POST', `/api/admin/maintenance/${m.id}/extend`, { minutes }); onSaved(); onClose(); }}>
      <Field label={t('admin.mt_extend_by')} hint={t('admin.mt_extend_until', { when: new Date(until).toLocaleString(lang, { dateStyle: 'medium', timeStyle: 'short' }) })}>
        {(id) => <NumberInput id={id} value={minutes} min={1} max={20160} onChange={setMinutes} integer trailing={t('admin.minutes')} />}
      </Field>
    </FormModal>
  );
}
