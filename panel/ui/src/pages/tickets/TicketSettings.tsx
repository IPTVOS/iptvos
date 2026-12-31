import { useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { Link } from 'react-router';
import { ListChecks, Mail, Pencil, Plus, Settings2, Trash2 } from 'lucide-react';
import { api } from '../../lib/api';
import { useI18n } from '../../lib/i18n';
import { useAuth } from '../../lib/auth';
import { afterSave, changes, withEdits } from '../../lib/edits';
import { useSaveSettings, useSettings } from '../../lib/queries';
import type { SettingsValues } from '../../lib/types';
import { useTicketCategories, type Category, type Priority } from '../../lib/tickets';
import { HoursCard, SLACard } from './SLASettings';
import {
  Badge, Button, Card, CardActions, CardBody, CardGrid, CardHeader, Checkbox, Field, InfoTip, Input, NumberInput, Select, TipPart, Wide, useConfirm, useToast,
} from '../../components/ui';

/** The team's ticket settings: categories, rules (the support mailbox is in Settings › E-mail). */
export function TicketSettingsView() {
  const { t } = useI18n();
  return (
    <CardGrid>
      <Wide><Categories /></Wide>
      <Wide><SLACard /></Wide>
      <HoursCard />
      <Rules />
      <Card>
        <CardHeader icon={<Mail />} title={t('admin.tk_mailbox')} />
        <CardBody className="text-[13px] text-muted">
          {t('admin.tk_mailbox_moved')} <Link to="/settings#mail" className="font-medium text-primary hover:underline">{t('admin.tk_mailbox_moved_link')}</Link>
        </CardBody>
      </Card>
    </CardGrid>
  );
}

function Categories() {
  const { t } = useI18n();
  const list = useTicketCategories(true);
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const [edit, setEdit] = useState<Partial<Category> | null>(null);
  const save = useMutation({
    mutationFn: (c: Partial<Category>) => api<Category>(c.id ? 'PUT' : 'POST', `/api/admin/tickets/categories${c.id ? `/${c.id}` : ''}`, {
      name: c.name, description: c.description ?? '', audience: c.audience ?? 'all', default_priority: c.default_priority ?? 'normal',
      needs_line: !!c.needs_line, needs_channel: !!c.needs_channel, needs_device: !!c.needs_device, enabled: c.enabled ?? true, sort: c.sort ?? 0,
      translations: c.translations ?? {},
    }),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ['ticket-categories'] }); qc.invalidateQueries({ queryKey: ['ticket-meta'] }); setEdit(null); toast(t('admin.saved')); },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  const del = useMutation({
    mutationFn: (id: number) => api('DELETE', `/api/admin/tickets/categories/${id}`),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ['ticket-categories'] }); qc.invalidateQueries({ queryKey: ['ticket-meta'] }); },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  const trName = edit?.translations?.tr?.name ?? '';
  return (
    <Card>
      <CardHeader icon={<ListChecks />} title={t('admin.tk_categories')} description={t('admin.tk_categories_sub')}
        actions={!edit && <Button size="sm" icon={<Plus />} onClick={() => setEdit({ name: '', audience: 'all', default_priority: 'normal', enabled: true, sort: 100 })}>{t('admin.tk_category_new')}</Button>} />
      <CardBody className="space-y-3">
        {edit && (
          <div className="space-y-3 rounded-lg border border-border bg-surface-2 p-4">
            <div className="grid gap-3 sm:grid-cols-2">
              <Field label={t('admin.tk_category_name')} required>{(id) => <Input id={id} value={edit.name ?? ''} maxLength={80} onChange={(e) => setEdit({ ...edit, name: e.target.value })} />}</Field>
              <Field label={t('admin.tk_category_name_tr')}>{(id) => <Input id={id} value={trName} maxLength={80} onChange={(e) => setEdit({ ...edit, translations: { ...edit.translations, tr: { ...edit.translations?.tr, name: e.target.value } } })} />}</Field>
            </div>
            <Field label={t('admin.tk_category_desc')}>{(id) => <Input id={id} value={edit.description ?? ''} maxLength={300} onChange={(e) => setEdit({ ...edit, description: e.target.value })} />}</Field>
            <div className="grid gap-3 sm:grid-cols-3">
              <Field label={t('admin.tk_category_audience')}>
                {(id) => (
                  <Select id={id} value={edit.audience} onChange={(e) => setEdit({ ...edit, audience: e.target.value as Category['audience'] })}>
                    {(['all', 'customer', 'reseller'] as const).map((a) => <option key={a} value={a}>{t(`admin.tk_audience_${a}`)}</option>)}
                  </Select>
                )}
              </Field>
              <Field label={t('admin.tk_category_priority')}>
                {(id) => (
                  <Select id={id} value={edit.default_priority} onChange={(e) => setEdit({ ...edit, default_priority: e.target.value as Priority })}>
                    {['low', 'normal', 'high', 'urgent'].map((p) => <option key={p} value={p}>{t(`admin.tk_prio_${p}`)}</option>)}
                  </Select>
                )}
              </Field>
              <Field label={t('admin.tk_category_sort')}>{(id) => <NumberInput id={id} value={edit.sort ?? 0} onChange={(v) => setEdit({ ...edit, sort: v })} />}</Field>
            </div>
            <div className="flex flex-wrap gap-4">
              <Checkbox checked={!!edit.needs_line} onChange={(v) => setEdit({ ...edit, needs_line: v })} label={t('admin.tk_needs_line')} />
              <Checkbox checked={!!edit.needs_channel} onChange={(v) => setEdit({ ...edit, needs_channel: v })} label={t('admin.tk_needs_channel')} />
              <Checkbox checked={!!edit.needs_device} onChange={(v) => setEdit({ ...edit, needs_device: v })} label={t('admin.tk_needs_device')} />
              <Checkbox checked={edit.enabled ?? true} onChange={(v) => setEdit({ ...edit, enabled: v })} label={t('admin.tk_category_enabled')} />
            </div>
            <div className="flex justify-end gap-2">
              <Button onClick={() => setEdit(null)}>{t('admin.cancel')}</Button>
              <Button variant="primary" loading={save.isPending} disabled={!edit.name?.trim()} onClick={() => save.mutate(edit)}>{t('admin.save')}</Button>
            </div>
          </div>
        )}
        <div className="divide-y divide-border rounded-lg border border-border">
          {(list.data ?? []).map((c) => (
            <div key={c.id} className="flex flex-wrap items-center gap-2 px-4 py-2.5 text-[13px]">
              <span className={c.enabled ? 'font-medium text-text' : 'font-medium text-muted line-through'}>{c.name}</span>
              {c.audience !== 'all' && <Badge>{t(`admin.tk_audience_${c.audience}`)}</Badge>}
              {c.default_priority !== 'normal' && <Badge tone={c.default_priority === 'urgent' ? 'danger' : c.default_priority === 'high' ? 'warning' : 'neutral'}>{t(`admin.tk_prio_${c.default_priority}`)}</Badge>}
              <span className="min-w-0 flex-1 truncate text-muted">{[c.needs_line && t('admin.tk_needs_line'), c.needs_channel && t('admin.tk_needs_channel'), c.needs_device && t('admin.tk_needs_device')].filter(Boolean).join(' · ')}</span>
              <Button size="icon-sm" variant="ghost" icon={<Pencil />} aria-label={t('admin.edit')} onClick={() => setEdit(c)} />
              <Button size="icon-sm" variant="ghost" icon={<Trash2 />} aria-label={t('admin.delete')}
                onClick={async () => { if (await confirm({ title: t('admin.tk_category_delete'), description: t('admin.tk_category_delete_desc'), confirmLabel: t('admin.delete'), cancelLabel: t('admin.cancel'), danger: true })) del.mutate(c.id); }} />
            </div>
          ))}
        </div>
      </CardBody>
    </Card>
  );
}

type TicketRules = Pick<SettingsValues, 'tickets_autoclose_days' | 'tickets_reopen_days' | 'tickets_per_day' | 'tickets_file_mb'>;

function Rules() {
  const { t } = useI18n();
  const { isOwner } = useAuth();
  const s = useSettings().data?.values;
  const save = useSaveSettings();
  const toast = useToast();
  const [edits, setEdits] = useState<Partial<TicketRules>>({}); // only what was changed here (lib/edits.ts)
  if (!s) return null;
  const v = withEdits<TicketRules>(s, edits);
  const patch = changes<TicketRules>(s, edits);
  const num = (label: string, hint: string, key: keyof TicketRules, min: number, max: number) => (
    <Field label={label} hint={hint}>
      {(id) => <NumberInput id={id} min={min} max={max} value={v[key]} disabled={!isOwner} className="tabular w-28!"
        onChange={(n) => setEdits((x) => changes<TicketRules>(s, { ...x, [key]: n }))} />}
    </Field>
  );
  return (
    <Card>
      <CardHeader icon={<Settings2 />} title={<span className="flex items-center gap-2">{t('admin.tk_rules')}
        <InfoTip label={t('admin.or_info')} title={t('admin.tk_rules')}>
          <TipPart label={t('admin.or_tip_does')}>{t('admin.tk_rules_does')}</TipPart>
          <TipPart label={t('admin.or_tip_rec')}>{t('admin.tk_rules_rec')}</TipPart>
        </InfoTip></span>} />
      <CardBody className="space-y-4">
        <div className="grid grid-cols-2 gap-4">
          {num(t('admin.tk_autoclose'), t('admin.tk_autoclose_hint'), 'tickets_autoclose_days', 0, 60)}
          {num(t('admin.tk_reopen_days'), t('admin.tk_reopen_hint'), 'tickets_reopen_days', 0, 365)}
          {num(t('admin.tk_per_day'), t('admin.tk_per_day_hint'), 'tickets_per_day', 1, 100)}
          {num(t('admin.tk_file_mb'), t('admin.tk_file_mb_hint'), 'tickets_file_mb', 1, 20)}
        </div>
      </CardBody>
      {isOwner && (
        <CardActions>
          <Button variant="primary" loading={save.isPending} disabled={Object.keys(patch).length === 0} onClick={() => save.mutate(patch,
            { onSuccess: () => { setEdits((x) => afterSave(x, patch)); toast(t('admin.saved')); }, onError: (e) => toast((e as Error).message, 'error') })}>{t('admin.save')}</Button>
        </CardActions>
      )}
    </Card>
  );
}
