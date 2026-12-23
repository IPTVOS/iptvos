import { useState } from 'react';
import { Link } from 'react-router';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { AlertTriangle, CheckCircle2, ChevronDown, ChevronRight, Pencil, Plus, Search, Siren, X } from 'lucide-react';
import { api } from '../../lib/api';
import { useI18n } from '../../lib/i18n';
import { useAuth } from '../../lib/auth';
import { fmtRelative } from '../../lib/format';
import { useIncidents, type Incident, type Ticket } from '../../lib/tickets';
import { Alert, Badge, Button, Card, CardBody, CardHeader, Checkbox, EmptyState, Field, Input, Segmented, Skeleton, Textarea, cn, useConfirm, useToast } from '../../components/ui';
import { StatusBadge } from './parts';

/** Incidents: known problems customers see before they write; their tickets are answered together. */
export function IncidentsView() {
  const { t } = useI18n();
  const { isStaff, canWrite } = useAuth();
  const list = useIncidents();
  const [edit, setEdit] = useState<Partial<Incident> | null>(null);
  const team = isStaff && canWrite;
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="max-w-3xl text-[13px] text-text-2">{t(team ? 'admin.inc_sub_team' : 'admin.inc_sub_account')}</p>
        {team && !edit && <Button variant="primary" icon={<Plus />} onClick={() => setEdit({ title: '', message: '', resolution: '', stream_ids: [], streams: [], auto_resolve: true, notify: true, translations: {}, severity: 'warning' })}>{t('admin.inc_new')}</Button>}
      </div>
      {edit && <IncidentEditor inc={edit} onDone={() => setEdit(null)} />}
      {list.isError && <Alert tone="danger">{(list.error as Error).message}</Alert>}
      {list.isLoading && <Skeleton className="h-40" />}
      {list.data && list.data.length === 0 && !edit && <Card><EmptyState icon={<Siren />} title={t('admin.inc_empty')} description={t('admin.inc_empty_desc')} /></Card>}
      {(list.data ?? []).map((i) => <IncidentCard key={i.id} inc={i} team={team} onEdit={() => setEdit(i)} />)}
    </div>
  );
}

function IncidentCard({ inc, team, onEdit }: { inc: Incident; team: boolean; onEdit: () => void }) {
  const { t, lang } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const [open, setOpen] = useState(false);
  const linked = useQuery({ queryKey: ['incident', inc.id], enabled: open, queryFn: () => api<{ tickets: Ticket[] }>('GET', `/api/admin/tickets/incidents/${inc.id}`) });
  const resolve = useMutation({
    mutationFn: () => api<{ answered: number }>('POST', `/api/admin/tickets/incidents/${inc.id}/resolve`),
    onSuccess: (r) => { qc.invalidateQueries({ queryKey: ['ticket-incidents'] }); qc.invalidateQueries({ queryKey: ['tickets'] }); toast(t('admin.inc_resolved_n', { n: r.answered })); },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  const live = inc.status === 'open';
  return (
    <Card>
      <CardBody className="space-y-2">
        <div className="flex flex-wrap items-start gap-2">
          {live ? <AlertTriangle className={cn('mt-0.5 size-4 shrink-0', inc.severity === 'critical' ? 'text-danger' : 'text-warning')} /> : <CheckCircle2 className="mt-0.5 size-4 shrink-0 text-success" />}
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-2">
              <span className="font-medium text-text">{inc.title}</span>
              <Badge tone={live ? (inc.severity === 'critical' ? 'danger' : 'warning') : 'success'} dot pulse={live}>{t(live ? 'admin.inc_open' : 'admin.inc_done')}</Badge>
              <Badge tone={inc.severity === 'critical' ? 'danger' : inc.severity === 'minor' ? 'success' : 'warning'}>{t(`admin.inc_sev_${inc.severity}`)}</Badge>
              {inc.source && <span title={t('admin.inc_auto_source_hint')}><Badge tone="info">{t('admin.inc_auto_source')}</Badge></span>}
              {live && inc.auto_resolve && inc.streams.length > 0 && <Badge>{t('admin.inc_auto')}</Badge>}
            </div>
            <div className="text-xs text-muted">{t('admin.inc_meta', { when: fmtRelative(inc.created_at, lang), by: inc.created_by || '—', n: inc.tickets, open: inc.open_tickets })}
              {inc.resolved_at && <> · {t('admin.inc_resolved_at', { when: fmtRelative(inc.resolved_at, lang) })}</>}</div>
          </div>
          {team && live && (
            <>
              <Button size="sm" variant="ghost" icon={<Pencil />} onClick={onEdit}>{t('admin.edit')}</Button>
              <Button size="sm" variant="primary" icon={<CheckCircle2 />} loading={resolve.isPending}
                onClick={async () => { if (await confirm({ title: t('admin.inc_resolve_title'), description: t(inc.notify ? 'admin.inc_resolve_desc' : 'admin.inc_resolve_desc_quiet', { n: inc.open_tickets }), confirmLabel: t('admin.inc_resolve'), cancelLabel: t('admin.cancel') })) resolve.mutate(); }}>
                {t('admin.inc_resolve')}
              </Button>
            </>
          )}
        </div>
        {inc.message && <p className="text-[13px] text-text-2">{inc.message}</p>}
        <div className="flex flex-wrap gap-1.5">
          {inc.streams.length === 0 ? <Badge>{t('admin.inc_everyone')}</Badge> : inc.streams.map((s) => <Badge key={s.id} tone="info">{s.name}</Badge>)}
        </div>
        {inc.tickets > 0 && (
          <button type="button" className="flex items-center gap-1 text-[13px] text-primary" onClick={() => setOpen(!open)}>
            {open ? <ChevronDown className="size-4" /> : <ChevronRight className="size-4" />}{t('admin.inc_tickets', { n: inc.tickets })}
          </button>
        )}
        {open && (
          <div className="divide-y divide-border rounded-lg border border-border">
            {(linked.data?.tickets ?? []).map((tk) => (
              <Link key={tk.id} to={`/tickets/${tk.id}`} className="flex items-center gap-2 px-3 py-2 text-[13px] hover:bg-surface-2">
                <span className="font-mono text-xs text-muted">#{tk.id}</span>
                <span className="min-w-0 flex-1 truncate text-text">{tk.subject}</span>
                <span className="text-xs text-muted">{tk.handler_name || t('admin.tk_the_operator')}</span>
                <StatusBadge status={tk.status} />
              </Link>
            ))}
            {linked.data && linked.data.tickets.length === 0 && <div className="px-3 py-2 text-[13px] text-muted">{t('admin.inc_tickets_hidden')}</div>}
          </div>
        )}
      </CardBody>
    </Card>
  );
}

function IncidentEditor({ inc, onDone }: { inc: Partial<Incident>; onDone: () => void }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const [v, setV] = useState(inc);
  const [q, setQ] = useState('');
  const [tr, setTr] = useState(!!inc.translations?.tr);
  const found = useQuery({ queryKey: ['inc-streams', q], enabled: q.trim().length > 1, queryFn: () => api<{ id: number; name: string }[]>('GET', `/api/admin/tickets/streams?q=${encodeURIComponent(q.trim())}`) });
  const streams = v.streams ?? [];
  const save = useMutation({
    mutationFn: () => api<Incident>(v.id ? 'PUT' : 'POST', `/api/admin/tickets/incidents${v.id ? `/${v.id}` : ''}`, {
      title: v.title, message: v.message ?? '', resolution: v.resolution ?? '', translations: v.translations ?? {},
      stream_ids: streams.map((s) => s.id), auto_resolve: !!v.auto_resolve, notify: !!v.notify, severity: v.severity ?? 'warning',
    }),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ['ticket-incidents'] }); toast(t('admin.saved')); onDone(); },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  const setTrField = (k: string, val: string) => setV({ ...v, translations: { ...v.translations, tr: { ...v.translations?.tr, [k]: val } } });
  return (
    <Card>
      <CardHeader icon={<Siren />} accent="amber" title={v.id ? t('admin.inc_edit') : t('admin.inc_new')} />
      <CardBody className="space-y-4">
        <Field label={t('admin.inc_title')} required>{(id) => <Input id={id} value={v.title ?? ''} maxLength={200} onChange={(e) => setV({ ...v, title: e.target.value })} placeholder={t('admin.inc_title_ph')} />}</Field>
        <Field label={t('admin.inc_severity')} hint={t('admin.inc_severity_hint')}>
          {() => <Segmented value={v.severity ?? 'warning'} onChange={(x) => setV({ ...v, severity: x as Incident['severity'] })}
            options={[{ value: 'minor', label: t('admin.inc_sev_minor') }, { value: 'warning', label: t('admin.inc_sev_warning') }, { value: 'critical', label: t('admin.inc_sev_critical') }]} />}
        </Field>
        <Field label={t('admin.inc_message')} hint={t('admin.inc_message_hint')}>{(id) => <Textarea id={id} rows={3} value={v.message ?? ''} maxLength={5000} onChange={(e) => setV({ ...v, message: e.target.value })} />}</Field>
        <Field label={t('admin.inc_channels')} hint={t('admin.inc_channels_hint')}>
          {(id) => (
            <div className="space-y-2">
              <div className="flex flex-wrap gap-1.5">
                {streams.map((s) => (
                  <span key={s.id} className="inline-flex items-center gap-1 rounded-md bg-primary-soft px-2 py-1 text-xs text-primary">
                    {s.name}<button type="button" aria-label={t('admin.remove')} onClick={() => setV({ ...v, streams: streams.filter((x) => x.id !== s.id) })}><X className="size-3.5" /></button>
                  </span>
                ))}
                {streams.length === 0 && <span className="text-xs text-muted">{t('admin.inc_everyone')}</span>}
              </div>
              <div className="relative">
                <Search className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted" />
                <Input id={id} value={q} onChange={(e) => setQ(e.target.value)} placeholder={t('admin.inc_channel_search')} className="pl-9!" />
              </div>
              {q.trim().length > 1 && (
                <div className="max-h-44 overflow-auto rounded-md border border-border">
                  {(found.data ?? []).filter((c) => !streams.some((s) => s.id === c.id)).map((c) => (
                    <button key={c.id} type="button" className="block w-full px-3 py-1.5 text-left text-[13px] text-text hover:bg-surface-2"
                      onClick={() => { setV({ ...v, streams: [...streams, c] }); setQ(''); }}>{c.name}</button>
                  ))}
                </div>
              )}
            </div>
          )}
        </Field>
        <Field label={t('admin.inc_resolution')} hint={t('admin.inc_resolution_hint')}>{(id) => <Textarea id={id} rows={2} value={v.resolution ?? ''} maxLength={5000} onChange={(e) => setV({ ...v, resolution: e.target.value })} />}</Field>
        <div className="flex flex-wrap gap-5">
          <Checkbox checked={!!v.auto_resolve} onChange={(x) => setV({ ...v, auto_resolve: x })} label={t('admin.inc_auto_resolve')} description={t('admin.inc_auto_resolve_desc')} />
          <Checkbox checked={!!v.notify} onChange={(x) => setV({ ...v, notify: x })} label={t('admin.inc_notify')} description={t('admin.inc_notify_desc')} />
        </div>
        <button type="button" className="text-[13px] text-primary" onClick={() => setTr(!tr)}>{tr ? '−' : '+'} {t('admin.inc_translation')}</button>
        {tr && (
          <div className="space-y-3 rounded-lg border border-border bg-surface-2 p-3">
            <Field label={`${t('admin.inc_title')} (TR)`}>{(id) => <Input id={id} value={v.translations?.tr?.title ?? ''} onChange={(e) => setTrField('title', e.target.value)} />}</Field>
            <Field label={`${t('admin.inc_message')} (TR)`}>{(id) => <Textarea id={id} rows={2} value={v.translations?.tr?.message ?? ''} onChange={(e) => setTrField('message', e.target.value)} />}</Field>
            <Field label={`${t('admin.inc_resolution')} (TR)`}>{(id) => <Textarea id={id} rows={2} value={v.translations?.tr?.resolution ?? ''} onChange={(e) => setTrField('resolution', e.target.value)} />}</Field>
          </div>
        )}
        <div className="flex justify-end gap-2">
          <Button onClick={onDone}>{t('admin.cancel')}</Button>
          <Button variant="primary" loading={save.isPending} disabled={!v.title?.trim()} onClick={() => save.mutate()}>{t('admin.save')}</Button>
        </div>
      </CardBody>
    </Card>
  );
}
