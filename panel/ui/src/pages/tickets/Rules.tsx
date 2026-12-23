import { useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { Pencil, Plus, Trash2, Workflow, X } from 'lucide-react';
import { api } from '../../lib/api';
import { useI18n } from '../../lib/i18n';
import { useAuth } from '../../lib/auth';
import { useRules, useSavedReplies, useTicketMeta, type Rule, type RuleAction } from '../../lib/tickets';
import { Badge, Button, Card, CardBody, CardHeader, EmptyState, Field, Input, NumberInput, Select, Switch, useDeleteAction, useToast } from '../../components/ui';

const TRIGGERS: Rule['trigger'][] = ['created', 'requester_reply', 'unanswered', 'pending', 'resolved'];
const ACTIONS = ['set_priority', 'set_category', 'add_tag', 'assign', 'set_status', 'reply', 'note', 'notify'];

/** Automation rules: "when … and … then …" on the tickets this account (or the team) answers. */
export function RulesView() {
  const { t } = useI18n();
  const { canWrite } = useAuth();
  const rules = useRules();
  const qc = useQueryClient();
  const deleteWith = useDeleteAction();
  const toast = useToast();
  const [edit, setEdit] = useState<Partial<Rule> | null>(null);
  const toggle = useMutation({
    mutationFn: (r: Rule) => api('PUT', `/api/admin/tickets/rules/${r.id}`, { ...r, enabled: !r.enabled }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['ticket-rules'] }),
    onError: (e) => toast((e as Error).message, 'error'),
  });
  const del = useMutation({ mutationFn: (id: number) => api('DELETE', `/api/admin/tickets/rules/${id}`), onSuccess: () => qc.invalidateQueries({ queryKey: ['ticket-rules'] }) });
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="max-w-3xl text-[13px] text-text-2">{t('admin.rule_sub')}</p>
        {canWrite && !edit && <Button variant="primary" icon={<Plus />} onClick={() => setEdit({ name: '', enabled: true, trigger: 'created', after_minutes: 60, conditions: {}, actions: [{ type: 'add_tag', value: '' }] })}>{t('admin.rule_new')}</Button>}
      </div>
      {edit && <RuleEditor rule={edit} onDone={() => setEdit(null)} />}
      {rules.data && rules.data.length === 0 && !edit && <Card><EmptyState icon={<Workflow />} title={t('admin.rule_empty')} description={t('admin.rule_empty_desc')} /></Card>}
      {(rules.data ?? []).map((r) => (
        <Card key={r.id}>
          <CardBody className="flex flex-wrap items-start gap-3">
            <Switch checked={r.enabled} disabled={!canWrite} onChange={() => toggle.mutate(r)} label="" />
            <div className="min-w-0 flex-1 space-y-1">
              <div className="flex flex-wrap items-center gap-2"><span className="font-medium text-text">{r.name}</span>{r.runs > 0 && <Badge>{t('admin.rule_runs', { n: r.runs })}</Badge>}</div>
              <RuleSummary r={r} />
            </div>
            {canWrite && <>
              <Button size="icon-sm" variant="ghost" icon={<Pencil />} aria-label={t('admin.edit')} onClick={() => setEdit(r)} />
              <Button size="icon-sm" variant="ghost" icon={<Trash2 />} aria-label={t('admin.delete')}
                onClick={() => deleteWith({ title: t('admin.rule_delete'), description: r.name, action: () => del.mutateAsync(r.id) })} />
            </>}
          </CardBody>
        </Card>
      ))}
    </div>
  );
}

function RuleSummary({ r }: { r: Rule }) {
  const { t } = useI18n();
  const meta = useTicketMeta().data;
  const replies = useSavedReplies().data;
  const c = r.conditions;
  const conds = [
    c.kind && t(`admin.tk_kind_${c.kind}`), c.priority && t(`admin.tk_prio_${c.priority}`), c.via && t(`admin.rule_via_${c.via}`),
    c.category_id && meta?.categories.find((x) => x.id === c.category_id)?.name, c.contains && `“${c.contains}”`,
  ].filter(Boolean);
  const act = (a: RuleAction) => {
    const v = a.type === 'set_priority' ? t(`admin.tk_prio_${a.value}`) : a.type === 'set_status' ? t(`admin.tk_status_${a.value}`)
      : a.type === 'set_category' ? meta?.categories.find((x) => String(x.id) === a.value)?.name : a.type === 'reply' ? replies?.find((x) => String(x.id) === a.value)?.title
      : a.type === 'assign' ? meta?.assignees?.find((x) => String(x.id) === a.value)?.username : a.value;
    return t(`admin.rule_act_${a.type}`) + (v && a.type !== 'notify' ? `: ${v}` : '');
  };
  return (
    <p className="text-[13px] text-text-2">
      <span className="font-medium text-text">{t('admin.rule_when')}</span> {t(`admin.rule_trg_${r.trigger}`, { min: r.after_minutes })}
      {conds.length > 0 && <> · <span className="font-medium text-text">{t('admin.rule_if')}</span> {conds.join(', ')}</>}
      {' '}→ {r.actions.map(act).join(' · ')}
    </p>
  );
}

function RuleEditor({ rule, onDone }: { rule: Partial<Rule>; onDone: () => void }) {
  const { t } = useI18n();
  const { isStaff } = useAuth();
  const meta = useTicketMeta().data;
  const replies = useSavedReplies().data ?? [];
  const qc = useQueryClient();
  const toast = useToast();
  const [v, setV] = useState(rule);
  const c = v.conditions ?? {};
  const actions = v.actions ?? [];
  const setC = (k: string, val: unknown) => setV({ ...v, conditions: { ...c, [k]: val || undefined } });
  const setA = (i: number, a: Partial<RuleAction>) => setV({ ...v, actions: actions.map((x, j) => (j === i ? { ...x, ...a } : x)) });
  const timed = v.trigger === 'unanswered' || v.trigger === 'pending';
  const save = useMutation({
    mutationFn: () => api<Rule>(v.id ? 'PUT' : 'POST', `/api/admin/tickets/rules${v.id ? `/${v.id}` : ''}`, {
      name: v.name, enabled: v.enabled ?? true, trigger: v.trigger, after_minutes: timed ? v.after_minutes ?? 60 : 0, conditions: c, actions, sort: v.sort ?? 0,
    }),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ['ticket-rules'] }); toast(t('admin.saved')); onDone(); },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  const valueInput = (a: RuleAction, i: number) => {
    switch (a.type) {
      case 'set_priority':
        return <Select value={a.value} onChange={(e) => setA(i, { value: e.target.value })}><option value="">—</option>{['low', 'normal', 'high', 'urgent'].map((p) => <option key={p} value={p}>{t(`admin.tk_prio_${p}`)}</option>)}</Select>;
      case 'set_status':
        return <Select value={a.value} onChange={(e) => setA(i, { value: e.target.value })}><option value="">—</option>{['open', 'pending', 'resolved', 'closed'].map((s) => <option key={s} value={s}>{t(`admin.tk_status_${s}`)}</option>)}</Select>;
      case 'set_category':
        return <Select value={a.value} onChange={(e) => setA(i, { value: e.target.value })}><option value="">—</option>{(meta?.categories ?? []).map((x) => <option key={x.id} value={x.id}>{x.name}</option>)}</Select>;
      case 'assign':
        return <Select value={a.value} onChange={(e) => setA(i, { value: e.target.value })}><option value="">—</option>{(meta?.assignees ?? []).map((x) => <option key={x.id} value={x.id}>{x.username}</option>)}</Select>;
      case 'reply':
        return <Select value={a.value} onChange={(e) => setA(i, { value: e.target.value })}><option value="">—</option>{replies.map((x) => <option key={x.id} value={x.id}>{x.title}</option>)}</Select>;
      case 'notify':
        return <span className="text-[13px] text-muted">{t('admin.rule_notify_hint')}</span>;
      default:
        return <Input value={a.value} maxLength={a.type === 'note' ? 2000 : 30} onChange={(e) => setA(i, { value: e.target.value })} placeholder={t(`admin.rule_ph_${a.type}`)} />;
    }
  };
  return (
    <Card>
      <CardHeader icon={<Workflow />} title={v.id ? t('admin.rule_edit') : t('admin.rule_new')} />
      <CardBody className="space-y-4">
        <Field label={t('admin.rule_name')} required>{(id) => <Input id={id} value={v.name ?? ''} maxLength={100} onChange={(e) => setV({ ...v, name: e.target.value })} />}</Field>
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={t('admin.rule_when')}>
            {(id) => <Select id={id} value={v.trigger} onChange={(e) => setV({ ...v, trigger: e.target.value as Rule['trigger'] })}>
              {TRIGGERS.map((x) => <option key={x} value={x}>{t(`admin.rule_trigger_${x}`)}</option>)}
            </Select>}
          </Field>
          {timed && <Field label={t('admin.rule_after')} hint={t('admin.rule_after_hint')}>{(id) => <NumberInput id={id} min={5} fallback={5} value={v.after_minutes ?? 60} onChange={(n) => setV({ ...v, after_minutes: n })} />}</Field>}
        </div>
        <div className="space-y-2">
          <div className="text-[13px] font-medium text-text-2">{t('admin.rule_if_all')}</div>
          <div className="grid gap-3 sm:grid-cols-3">
            <Select value={c.kind ?? ''} onChange={(e) => setC('kind', e.target.value)} aria-label={t('admin.rule_cond_kind')}>
              <option value="">{t('admin.rule_any_kind')}</option><option value="customer">{t('admin.tk_kind_customer')}</option><option value="escalation">{t('admin.tk_kind_escalation')}</option>
            </Select>
            <Select value={c.category_id ?? ''} onChange={(e) => setC('category_id', Number(e.target.value) || null)} aria-label={t('admin.tk_category')}>
              <option value="">{t('admin.tk_all_categories')}</option>{(meta?.categories ?? []).map((x) => <option key={x.id} value={x.id}>{x.name}</option>)}
            </Select>
            <Select value={c.priority ?? ''} onChange={(e) => setC('priority', e.target.value)} aria-label={t('admin.tk_priority')}>
              <option value="">{t('admin.tk_all_priorities')}</option>{['urgent', 'high', 'normal', 'low'].map((p) => <option key={p} value={p}>{t(`admin.tk_prio_${p}`)}</option>)}
            </Select>
            <Select value={c.via ?? ''} onChange={(e) => setC('via', e.target.value)} aria-label={t('admin.tk_via')}>
              <option value="">{t('admin.rule_any_via')}</option><option value="web">{t('admin.rule_via_web')}</option><option value="email">{t('admin.rule_via_email')}</option>
            </Select>
            <div className="sm:col-span-2"><Input value={c.contains ?? ''} maxLength={100} onChange={(e) => setC('contains', e.target.value)} placeholder={t('admin.rule_contains')} /></div>
          </div>
        </div>
        <div className="space-y-2">
          <div className="text-[13px] font-medium text-text-2">{t('admin.rule_then')}</div>
          {actions.map((a, i) => (
            <div key={i} className="flex items-center gap-2">
              <Select value={a.type} onChange={(e) => setA(i, { type: e.target.value, value: '' })} className="w-48!">
                {ACTIONS.filter((x) => x !== 'assign' || isStaff).map((x) => <option key={x} value={x}>{t(`admin.rule_act_${x}`)}</option>)}
              </Select>
              <div className="min-w-0 flex-1">{valueInput(a, i)}</div>
              <Button size="icon-sm" variant="ghost" icon={<X />} aria-label={t('admin.remove')} disabled={actions.length === 1} onClick={() => setV({ ...v, actions: actions.filter((_, j) => j !== i) })} />
            </div>
          ))}
          {actions.length < 10 && <Button size="sm" variant="ghost" icon={<Plus />} onClick={() => setV({ ...v, actions: [...actions, { type: 'add_tag', value: '' }] })}>{t('admin.rule_add_action')}</Button>}
        </div>
        <div className="flex justify-end gap-2">
          <Button onClick={onDone}>{t('admin.cancel')}</Button>
          <Button variant="primary" loading={save.isPending} disabled={!v.name?.trim() || actions.some((a) => a.type !== 'notify' && !a.value)} onClick={() => save.mutate()}>{t('admin.save')}</Button>
        </div>
      </CardBody>
    </Card>
  );
}
