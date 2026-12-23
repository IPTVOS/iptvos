import { useEffect, useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { Clock, Pencil, Plus, Timer, Trash2 } from 'lucide-react';
import { api } from '../../lib/api';
import { useI18n } from '../../lib/i18n';
import { useHours, useSLAPolicies, useTicketMeta, fmtDuration, type Hours, type SLAPolicy } from '../../lib/tickets';
import { Badge, Button, Card, CardActions, CardBody, CardHeader, Checkbox, Field, InfoTip, Input, NumberInput, Select, Switch, TipPart, useDeleteAction, useToast } from '../../components/ui';

const DAYS = ['mon', 'tue', 'wed', 'thu', 'fri', 'sat', 'sun'];
const hhmm = (m: number) => `${String(Math.floor(m / 60)).padStart(2, '0')}:${String(m % 60).padStart(2, '0')}`;
const minutes = (v: string) => { const [h, m] = v.split(':').map(Number); return (h || 0) * 60 + (m || 0); };

/** SLA policies: how fast the first answer and the solution must come. */
export function SLACard() {
  const { t } = useI18n();
  const list = useSLAPolicies();
  const meta = useTicketMeta().data;
  const qc = useQueryClient();
  const toast = useToast();
  const deleteWith = useDeleteAction();
  const [edit, setEdit] = useState<Partial<SLAPolicy> | null>(null);
  const save = useMutation({
    mutationFn: (p: Partial<SLAPolicy>) => api(p.id ? 'PUT' : 'POST', `/api/admin/tickets/sla${p.id ? `/${p.id}` : ''}`, {
      name: p.name, kind: p.kind ?? '', priority: p.priority ?? '', category_id: p.category_id ?? null, first_response_minutes: p.first_response_minutes,
      resolution_minutes: p.resolution_minutes, business_hours: !!p.business_hours, enabled: p.enabled ?? true, sort: p.sort ?? 0,
    }),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ['ticket-sla'] }); setEdit(null); toast(t('admin.saved')); },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  const del = useMutation({ mutationFn: (id: number) => api('DELETE', `/api/admin/tickets/sla/${id}`), onSuccess: () => qc.invalidateQueries({ queryKey: ['ticket-sla'] }) });
  const scope = (p: SLAPolicy) => [p.kind && t(`admin.tk_kind_${p.kind}`), p.priority && t(`admin.tk_prio_${p.priority}`),
    p.category_id && meta?.categories.find((c) => c.id === p.category_id)?.name].filter(Boolean).join(' · ') || t('admin.sla_all');
  return (
    <Card>
      <CardHeader icon={<Timer />} title={<span className="flex items-center gap-2">{t('admin.sla_title')}
        <InfoTip label={t('admin.or_info')} title={t('admin.sla_title')}>
          <TipPart label={t('admin.or_tip_does')}>{t('admin.sla_does')}</TipPart>
          <TipPart label={t('admin.or_tip_rec')}>{t('admin.sla_rec')}</TipPart>
        </InfoTip></span>}
        actions={!edit && <Button size="sm" icon={<Plus />} onClick={() => setEdit({ name: '', first_response_minutes: 240, resolution_minutes: 2880, business_hours: true, enabled: true, sort: 50 })}>{t('admin.sla_new')}</Button>} />
      <CardBody className="space-y-3">
        {edit && (
          <div className="space-y-3 rounded-lg border border-border bg-surface-2 p-4">
            <Field label={t('admin.sla_name')} required>{(id) => <Input id={id} value={edit.name ?? ''} maxLength={80} onChange={(e) => setEdit({ ...edit, name: e.target.value })} />}</Field>
            <div className="grid gap-3 sm:grid-cols-3">
              <Select value={edit.kind ?? ''} onChange={(e) => setEdit({ ...edit, kind: e.target.value as SLAPolicy['kind'] })} aria-label={t('admin.rule_cond_kind')}>
                <option value="">{t('admin.rule_any_kind')}</option><option value="customer">{t('admin.tk_kind_customer')}</option><option value="escalation">{t('admin.tk_kind_escalation')}</option>
              </Select>
              <Select value={edit.priority ?? ''} onChange={(e) => setEdit({ ...edit, priority: e.target.value as SLAPolicy['priority'] })} aria-label={t('admin.tk_priority')}>
                <option value="">{t('admin.tk_all_priorities')}</option>{['urgent', 'high', 'normal', 'low'].map((p) => <option key={p} value={p}>{t(`admin.tk_prio_${p}`)}</option>)}
              </Select>
              <Select value={edit.category_id ?? ''} onChange={(e) => setEdit({ ...edit, category_id: Number(e.target.value) || null })} aria-label={t('admin.tk_category')}>
                <option value="">{t('admin.tk_all_categories')}</option>{(meta?.categories ?? []).map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
              </Select>
            </div>
            <div className="grid gap-3 sm:grid-cols-2">
              <Field label={t('admin.sla_first')} hint={t('admin.sla_minutes')}>{(id) => <NumberInput id={id} min={1} fallback={1} value={edit.first_response_minutes ?? 60} onChange={(v) => setEdit({ ...edit, first_response_minutes: v })} />}</Field>
              <Field label={t('admin.sla_resolution')} hint={t('admin.sla_minutes')}>{(id) => <NumberInput id={id} min={1} fallback={1} value={edit.resolution_minutes ?? 1440} onChange={(v) => setEdit({ ...edit, resolution_minutes: v })} />}</Field>
            </div>
            <div className="flex flex-wrap gap-5">
              <Checkbox checked={!!edit.business_hours} onChange={(x) => setEdit({ ...edit, business_hours: x })} label={t('admin.sla_business')} description={t('admin.sla_business_desc')} />
              <Checkbox checked={edit.enabled ?? true} onChange={(x) => setEdit({ ...edit, enabled: x })} label={t('admin.tk_category_enabled')} />
            </div>
            <div className="flex justify-end gap-2">
              <Button onClick={() => setEdit(null)}>{t('admin.cancel')}</Button>
              <Button variant="primary" loading={save.isPending} disabled={!edit.name?.trim()} onClick={() => save.mutate(edit)}>{t('admin.save')}</Button>
            </div>
          </div>
        )}
        <div className="divide-y divide-border rounded-lg border border-border">
          {(list.data ?? []).map((p) => (
            <div key={p.id} className="flex flex-wrap items-center gap-2 px-4 py-2.5 text-[13px]">
              <span className={p.enabled ? 'font-medium text-text' : 'font-medium text-muted line-through'}>{p.name}</span>
              <span className="text-muted">{scope(p)}</span>
              <span className="ml-auto flex flex-wrap items-center gap-1.5">
                <Badge tone="info">{t('admin.sla_first_short', { d: fmtDuration(p.first_response_minutes, t) })}</Badge>
                <Badge>{t('admin.sla_res_short', { d: fmtDuration(p.resolution_minutes, t) })}</Badge>
                {p.business_hours && <Badge><Clock className="size-3" />{t('admin.sla_bh_short')}</Badge>}
              </span>
              <Button size="icon-sm" variant="ghost" icon={<Pencil />} aria-label={t('admin.edit')} onClick={() => setEdit(p)} />
              <Button size="icon-sm" variant="ghost" icon={<Trash2 />} aria-label={t('admin.delete')}
                onClick={() => deleteWith({ title: t('admin.sla_delete'), description: p.name, action: () => del.mutateAsync(p.id) })} />
            </div>
          ))}
        </div>
      </CardBody>
    </Card>
  );
}

/** Support hours for the SLA policies that count business hours. */
export function HoursCard() {
  const { t } = useI18n();
  const q = useHours();
  const qc = useQueryClient();
  const toast = useToast();
  const [h, setH] = useState<Hours | null>(null);
  useEffect(() => { if (q.data && !h) setH(q.data.hours); }, [q.data, h]);
  const save = useMutation({
    mutationFn: () => api('PUT', '/api/admin/tickets/hours', h),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ['ticket-hours'] }); toast(t('admin.saved')); },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  if (!h) return null;
  const setDay = (i: number, d: [number, number]) => setH({ ...h, days: h.days.map((x, j) => (j === i ? d : x)) as Hours['days'] });
  return (
    <Card>
      <CardHeader icon={<Clock />} title={t('admin.hours_title')} description={t('admin.hours_sub', { tz: q.data?.timezone || 'UTC' })} />
      <CardBody className="space-y-3">
        <Switch checked={h.enabled} onChange={(v) => setH({ ...h, enabled: v })} label={t('admin.hours_on')} description={t('admin.hours_on_desc')} />
        {h.enabled && (
          <div className="space-y-1.5">
            {DAYS.map((d, i) => {
              const [s, e] = h.days[i] ?? [0, 0];
              const open = e > s;
              return (
                <div key={d} className="flex items-center gap-3 text-[13px]">
                  <span className="w-24 text-text-2">{t(`admin.day_${d}`)}</span>
                  <Checkbox checked={open} onChange={(v) => setDay(i, v ? [540, 1080] : [0, 0])} label={t(open ? 'admin.hours_open' : 'admin.hours_closed')} />
                  {open && <>
                    <Input type="time" value={hhmm(s)} onChange={(ev) => setDay(i, [minutes(ev.target.value), e])} className="w-28!" />
                    <span className="text-muted">–</span>
                    <Input type="time" value={hhmm(e)} onChange={(ev) => setDay(i, [s, minutes(ev.target.value)])} className="w-28!" />
                  </>}
                </div>
              );
            })}
          </div>
        )}
      </CardBody>
      <CardActions><Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{t('admin.save')}</Button></CardActions>
    </Card>
  );
}
