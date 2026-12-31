import { useState } from 'react';
import { Infinity as InfinityIcon, Pencil, Plus, Trash2 } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { fmtDate, fmtRelative, formatLocale } from '../lib/format';
import { useAccountPlan, useAccountPlans, useDeletePlan, useMyPlan, usePlanAction, usePlans, useSavePlan } from '../lib/queries';
import type { AccountPlan, UnlimitedPlan } from '../lib/types';
import {
  Alert, Badge, Button, Card, CardBody, CardHeader, DataTable, actionsColumn, FormModal, EmptyState, Field, Input, CreditInput, NumberInput, Menu, Meter, Select, Switch, Textarea,
  useConfirm, useDeleteAction, useToast, type Column, type Tone,
} from '../components/ui';

const statusTone: Record<AccountPlan['status'], Tone> = { active: 'success', overdue: 'warning', suspended: 'danger' };

export function PlanStatus({ ap }: { ap: AccountPlan }) {
  const { t } = useI18n();
  return <Badge tone={statusTone[ap.status]} dot>{t(`admin.plan_status_${ap.status}`)}</Badge>;
}

/** Usage and the next payment of a plan. */
function PlanFacts({ ap }: { ap: AccountPlan }) {
  const { t, lang } = useI18n();
  const extra = Math.max(0, ap.sub_accounts - ap.plan.included_subs);
  return (
    <div className="space-y-3 text-[13px]">
      <div>
        <div className="mb-1 flex justify-between"><span className="text-muted">{t('admin.plan_lines')}</span><span className="tabular font-medium">{ap.lines_active} / {ap.plan.max_lines}</span></div>
        <Meter value={ap.lines_active} max={ap.plan.max_lines} />
      </div>
      <dl className="grid grid-cols-2 gap-x-4 gap-y-1.5">
        <dt className="text-muted">{t('admin.plan_subs')}</dt>
        <dd className="tabular text-right">{ap.sub_accounts} <span className="text-muted">({t('admin.plan_subs_included', { n: ap.plan.included_subs })})</span></dd>
        <dt className="text-muted">{t('admin.plan_paid_until')}</dt>
        <dd className="text-right">{fmtDate(ap.paid_until, lang)} <span className="text-muted">· {fmtRelative(ap.paid_until, lang)}</span></dd>
        <dt className="text-muted">{t('admin.plan_next_fee')}</dt>
        <dd className="tabular text-right">{t(ap.fee === 1 ? 'admin.n_credits_one' : 'admin.n_credits', { n: ap.fee })}{extra > 0 && <span className="text-muted"> · {t('admin.plan_fee_extra', { n: extra, c: ap.plan.extra_sub_credits })}</span>}</dd>
        <dt className="text-muted">{t('admin.plan_balance')}</dt>
        <dd className={`tabular text-right ${ap.credits < ap.fee ? 'text-danger' : ''}`}>{t(ap.credits === 1 ? 'admin.n_credits_one' : 'admin.n_credits', { n: ap.credits })}</dd>
      </dl>
    </div>
  );
}

// ---- team: plans and subscriptions ----------------------------------------------------------

export function PlansTab() {
  const { t, lang } = useI18n();
  const { canWrite } = useAuth();
  const plans = usePlans();
  const subs = useAccountPlans();
  const del = useDeletePlan();
  const deleteWith = useDeleteAction();
  const [drawer, setDrawer] = useState<UnlimitedPlan | 'new' | null>(null);
  const columns: Column<UnlimitedPlan>[] = [
    { key: 'name', header: t('admin.col_name'), cell: (p) => <span className="flex items-center gap-2 font-medium">{p.name}{!p.enabled && <Badge>{t('admin.disabled_flag')}</Badge>}</span> },
    { key: 'lines', header: t('admin.plan_max_lines'), align: 'right', sortValue: (p) => p.max_lines, cell: (p) => <span className="tabular">{p.max_lines.toLocaleString(formatLocale())}</span> },
    { key: 'subs', header: t('admin.plan_included_subs'), align: 'right', hideBelow: 'md', cell: (p) => <span className="tabular">{p.included_subs}{p.extra_sub_credits > 0 && <span className="text-muted"> · +{p.extra_sub_credits}</span>}</span> },
    { key: 'fee', header: t('admin.plan_monthly'), align: 'right', sortValue: (p) => p.monthly_credits, cell: (p) => <span className="tabular">{t(p.monthly_credits === 1 ? 'admin.n_credits_one' : 'admin.n_credits', { n: p.monthly_credits })}</span> },
    { key: 'use', header: t('admin.plan_in_use'), align: 'right', hideBelow: 'sm', cell: (p) => <span className="tabular">{p.in_use}</span> },
    actionsColumn(t('admin.actions'), (p) => canWrite && <Menu label={t('admin.actions')} items={[
        { label: t('admin.edit'), icon: <Pencil />, onSelect: () => setDrawer(p) }, 'separator',
        {
          label: t('admin.delete'), icon: <Trash2 />, danger: true,
          onSelect: () => deleteWith({ title: t('admin.delete_pack_title', { name: p.name }), action: () => del.mutateAsync(p.id) }),
        },
      ]} />,
    ),
  ];
  const subColumns: Column<AccountPlan>[] = [
    { key: 'acc', header: t('admin.ledger_account'), cell: (a) => <span className="font-medium">{a.account_name}</span> },
    { key: 'plan', header: t('admin.plan'), cell: (a) => a.plan.name },
    { key: 'status', header: t('admin.col_status'), cell: (a) => <PlanStatus ap={a} /> },
    { key: 'lines', header: t('admin.plan_lines'), align: 'right', cell: (a) => <span className="tabular">{a.lines_active} / {a.plan.max_lines}</span> },
    { key: 'until', header: t('admin.plan_paid_until'), align: 'right', hideBelow: 'sm', sortValue: (a) => a.paid_until, cell: (a) => <span className="text-text-2">{fmtDate(a.paid_until, lang)}</span> },
    { key: 'bal', header: t('admin.plan_balance'), align: 'right', hideBelow: 'md', cell: (a) => <span className={`tabular ${a.credits < a.fee ? 'text-danger' : ''}`}>{a.credits} / {a.fee}</span> },
  ];
  return (
    <div className="space-y-4">
      <Card>
        <CardHeader icon={<InfinityIcon />} accent="violet" title={t('admin.plans_title')} description={t('admin.plans_sub')}
          actions={canWrite && <Button variant="primary" size="sm" icon={<Plus />} onClick={() => setDrawer('new')}>{t('admin.plan_new')}</Button>} />
        <DataTable rows={plans.data} columns={columns} rowKey={(p) => p.id} loading={plans.isLoading} onRowClick={canWrite ? (p) => setDrawer(p) : undefined}
          empty={<EmptyState icon={<InfinityIcon />} title={t('admin.plans_empty')} description={t('admin.plans_sub')} />} />
      </Card>
      <Card>
        <CardHeader title={t('admin.plan_accounts')} description={t('admin.plan_accounts_sub')} />
        <DataTable rows={subs.data} columns={subColumns} rowKey={(a) => a.account_id} loading={subs.isLoading} defaultSort={{ key: 'until', dir: 'asc' }}
          empty={<EmptyState title={t('admin.plan_accounts_empty')} />} />
      </Card>
      {drawer && <PlanDrawer plan={drawer === 'new' ? undefined : drawer} onClose={() => setDrawer(null)} />}
    </div>
  );
}

function PlanDrawer({ plan, onClose }: { plan?: UnlimitedPlan; onClose: () => void }) {
  const { t } = useI18n();
  const save = useSavePlan();
  const [f, setF] = useState({
    name: plan?.name ?? '', max_lines: plan?.max_lines ?? 500, included_subs: plan?.included_subs ?? 0, extra_sub_credits: plan?.extra_sub_credits ?? 0,
    monthly_credits: plan?.monthly_credits ?? 100, description: plan?.description ?? '', enabled: plan?.enabled ?? true,
  });
  const num = (k: keyof typeof f) => (v: number) => setF((x) => ({ ...x, [k]: v }));
  const submit = async () => {
    if (!f.name.trim()) throw new Error(t('admin.required'));
    await save.mutateAsync({ id: plan?.id, body: { ...f, name: f.name.trim() } });
  };
  return (
    <FormModal onClose={onClose} onSubmit={submit} saving={save.isPending} width={480} title={plan ? plan.name : t('admin.plan_new')} description={t('admin.plans_sub')}>
      <Field label={t('admin.col_name')} required>{(id) => <Input id={id} value={f.name} onChange={(e) => setF((x) => ({ ...x, name: e.target.value }))} placeholder="Unlimited 500" />}</Field>
      <div className="grid grid-cols-2 gap-4">
        <Field label={t('admin.plan_max_lines')} hint={t('admin.plan_max_lines_hint')}>{(id) => <NumberInput id={id} min={1} value={f.max_lines} onChange={num('max_lines')} className="tabular" />}</Field>
        <Field label={t('admin.plan_monthly')} hint={t('admin.plan_monthly_hint')}>{(id) => <CreditInput id={id} min={0.1} value={f.monthly_credits} onChange={num('monthly_credits')} className="tabular" />}</Field>
        <Field label={t('admin.plan_included_subs')}>{(id) => <NumberInput id={id} min={0} value={f.included_subs} onChange={num('included_subs')} className="tabular" />}</Field>
        <Field label={t('admin.plan_extra_sub')} hint={t('admin.plan_extra_sub_hint')}>{(id) => <CreditInput id={id} min={0} value={f.extra_sub_credits} onChange={num('extra_sub_credits')} className="tabular" />}</Field>
      </div>
      <Field label={t('admin.plan_description')}>{(id) => <Textarea id={id} rows={3} value={f.description} onChange={(e) => setF((x) => ({ ...x, description: e.target.value }))} />}</Field>
      <Switch checked={f.enabled} onChange={(v) => setF((x) => ({ ...x, enabled: v }))} label={t('admin.f_enabled')} description={t('admin.plan_enabled_desc')} />
    </FormModal>
  );
}

// ---- team: the plan of one account (account drawer) ------------------------------------------

export function AccountPlanSection({ accountId, topLevel }: { accountId: number; topLevel: boolean }) {
  const { t } = useI18n();
  const { isStaff, isOwner } = useAuth();
  const cur = useAccountPlan(accountId);
  const plans = usePlans();
  const act = usePlanAction();
  const confirm = useConfirm();
  const toast = useToast();
  const ap = cur.data?.plan ?? null;
  const own = !!ap && ap.account_id === accountId;
  const [planId, setPlanId] = useState(0);
  const [charge, setCharge] = useState(true);
  const run = (method: 'POST' | 'DELETE', path: string, body?: unknown, ok = t('admin.saved')) =>
    act.mutateAsync({ method, path, body }).then(() => toast(ok), (e) => toast((e as Error).message, 'error'));
  const choices = (plans.data ?? []).filter((p) => p.enabled || p.id === ap?.plan.id);
  return (
    <section className="space-y-3 border-t border-border pt-4">
      <h3 className="flex items-center gap-2 text-xs font-semibold tracking-wide text-muted uppercase"><InfinityIcon className="size-4" />{t('admin.plan_billing')}</h3>
      {ap && !own && <Alert>{t('admin.plan_covered_by', { name: ap.account_name, plan: ap.plan.name })}</Alert>}
      {own && <>
        <div className="flex items-center gap-2"><span className="font-medium text-text">{ap.plan.name}</span><PlanStatus ap={ap} /></div>
        <PlanFacts ap={ap} />
        {ap.status !== 'active' && isStaff && <Button size="sm" onClick={() => run('POST', `/api/admin/accounts/${accountId}/plan/pay`)}>{t('admin.plan_pay_now')}</Button>}
      </>}
      {!ap && <p className="text-[13px] text-text-2">{t('admin.plan_credits_mode')}</p>}
      {isStaff && topLevel && (
        <div className="space-y-2">
          <div className="flex flex-wrap items-end gap-2">
            <Field label={own ? t('admin.plan_change') : t('admin.plan_assign')}>
              {(id) => (
                <Select id={id} value={planId} onChange={(e) => setPlanId(Number(e.target.value))} className="min-w-48">
                  <option value={0}>–</option>
                  {choices.filter((p) => p.id !== ap?.plan.id).map((p) => <option key={p.id} value={p.id}>{p.name} · {t(p.monthly_credits === 1 ? 'admin.n_credits_one' : 'admin.n_credits', { n: p.monthly_credits })}</option>)}
                </Select>
              )}
            </Field>
            <Button disabled={!planId} loading={act.isPending} onClick={async () => {
              if (!own && !(await confirm({ title: t('admin.plan_assign_title'), description: t('admin.plan_no_way_back'), confirmLabel: t('admin.plan_assign'), cancelLabel: t('admin.cancel') }))) return;
              run('POST', `/api/admin/accounts/${accountId}/plan`, { plan_id: planId, charge });
            }}>{own ? t('admin.plan_change') : t('admin.plan_assign')}</Button>
          </div>
          {!own && <Switch checked={charge} onChange={setCharge} label={t('admin.plan_charge_now')} description={t('admin.plan_charge_now_desc')} />}
        </div>
      )}
      {own && isOwner && (
        <Button variant="danger-ghost" size="sm" onClick={async () => {
          if (!(await confirm({ title: t('admin.plan_end_title'), description: t('admin.plan_end_desc'), confirmLabel: t('admin.plan_end'), cancelLabel: t('admin.cancel'), danger: true }))) return;
          run('DELETE', `/api/admin/accounts/${accountId}/plan`, undefined, t('admin.plan_ended'));
        }}>{t('admin.plan_end')}</Button>
      )}
    </section>
  );
}

// ---- reseller: own plan ----------------------------------------------------------------------

/** The reseller's plan, or the plans it can switch to (no way back to credits by itself). */
export function MyPlanCard() {
  const { t } = useI18n();
  const { admin } = useAuth();
  const my = useMyPlan();
  const plans = usePlans();
  const act = usePlanAction();
  const confirm = useConfirm();
  const toast = useToast();
  const d = my.data;
  if (!d || (!d.plan && !d.can_subscribe)) return null;
  const ap = d.plan;
  // The plan may belong to the account above (it pays; this one only uses it).
  const own = !!ap && ap.account_id === admin?.id;
  const offered = (plans.data ?? []).filter((p) => p.enabled);
  if (!ap && offered.length === 0) return null;
  return (
    <Card className="xl:col-span-2">
      <CardHeader icon={<InfinityIcon />} accent="violet" title={t('admin.plan_unlimited')} description={ap ? ap.plan.name : t('admin.plan_offer_sub')}
        actions={ap && <PlanStatus ap={ap} />} />
      <CardBody className="space-y-4">
        {ap && !own && <Alert>{t('admin.plan_covered_by', { name: ap.account_name, plan: ap.plan.name })}</Alert>}
        {ap && own && <>
          {ap.status === 'overdue' && <Alert tone="warning" title={t('admin.plan_overdue_title')}>{t('admin.plan_overdue_desc', { fee: ap.fee, days: d.grace_days })}</Alert>}
          {ap.status === 'suspended' && <Alert tone="danger" title={t('admin.plan_suspended_title')}>{t('admin.plan_suspended_desc', { fee: ap.fee })}</Alert>}
          <PlanFacts ap={ap} />
          {ap.status !== 'active' && (
            <Button variant="primary" loading={act.isPending} disabled={ap.credits < ap.fee}
              onClick={() => act.mutateAsync({ method: 'POST', path: '/api/admin/my-plan/pay' }).then(() => toast(t('admin.plan_paid')), (e) => toast((e as Error).message, 'error'))}>
              {t('admin.plan_pay_now')}
            </Button>
          )}
          <p className="text-xs text-muted">{t('admin.plan_how')}</p>
        </>}
        {!ap && (
          <>
            <Alert tone="warning">{t('admin.plan_no_way_back')}</Alert>
            <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
              {offered.map((p) => (
                <div key={p.id} className="space-y-2 rounded-md border border-border p-4">
                  <div className="font-medium text-text">{p.name}</div>
                  <div className="text-2xl font-semibold tracking-tight">{t(p.monthly_credits === 1 ? 'admin.n_credits_one' : 'admin.n_credits', { n: p.monthly_credits })}<span className="text-sm font-normal text-muted"> / {t('admin.plan_month')}</span></div>
                  <ul className="space-y-0.5 text-[13px] text-text-2">
                    <li>{t('admin.plan_feature_lines', { n: p.max_lines.toLocaleString(formatLocale()) })}</li>
                    <li>{t('admin.plan_feature_subs', { n: p.included_subs })}{p.extra_sub_credits > 0 && ` · ${t('admin.plan_feature_extra', { c: p.extra_sub_credits })}`}</li>
                    <li>{t('admin.plan_feature_free')}</li>
                  </ul>
                  {p.description && <p className="text-xs whitespace-pre-wrap text-muted">{p.description}</p>}
                  <Button variant="primary" className="w-full" loading={act.isPending && (act.variables?.body as { plan_id?: number })?.plan_id === p.id} onClick={async () => {
                    if (!(await confirm({ title: t('admin.plan_subscribe_title', { name: p.name }), description: t('admin.plan_subscribe_desc', { n: p.monthly_credits }), confirmLabel: t('admin.plan_subscribe'), cancelLabel: t('admin.cancel') }))) return;
                    act.mutateAsync({ method: 'POST', path: '/api/admin/my-plan', body: { plan_id: p.id } }).then(() => toast(t('admin.plan_started')), (e) => toast((e as Error).message, 'error'));
                  }}>{t('admin.plan_subscribe')}</Button>
                </div>
              ))}
            </div>
          </>
        )}
      </CardBody>
    </Card>
  );
}
