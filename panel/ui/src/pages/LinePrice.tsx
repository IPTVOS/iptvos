import { useEffect, useState } from 'react';
import { useAuth } from '../lib/auth';
import { useI18n } from '../lib/i18n';
import { useChangePackage, useLineQuote, usePackages, type LineQuote } from '../lib/queries';
import type { Package, User } from '../lib/types';
import { Alert, Button, Field, Modal, Select, Skeleton, useToast } from '../components/ui';
import { dateTime, formatLocale } from '../lib/format';
import { fromFirstUse, waitingDays } from '../lib/lineStart';

type Translate = ReturnType<typeof useI18n>['t'];

const creditsText = (t: Translate, n: number) => t(n === 1 ? 'admin.n_credits_one' : 'admin.n_credits', { n });

/** "Germany · 1 Monat — 30 d · 1 conn · 1 credit" */
export function packageLabel(p: Package, t: Translate) {
  const cost = p.credits === 0 ? t('admin.free') : creditsText(t, p.credits);
  return `${p.name} — ${t('admin.n_days', { n: p.duration_days })} · ${t('admin.n_conn', { n: p.max_connections || '∞' })} · ${cost}`;
}

/** The price of an action before it is confirmed (POST /api/admin/lines/quote), or why it has none yet. */
export function LinePrice({ quote: q, action, unlimited }: { quote: { data?: LineQuote; error: Error | null; isFetching: boolean }; action: 'extend' | 'package'; unlimited?: boolean }) {
  const { t } = useI18n();
  const { isStaff, admin } = useAuth();
  if (q.error) return <Alert tone="danger">{q.error.message}</Alert>;
  const d = q.isFetching ? undefined : q.data;
  if (!d) return isStaff ? null : <Skeleton className="h-6" />;
  const balance = admin?.credits ?? 0;
  const row = 'flex justify-between gap-4';
  const many = d.lines + d.never_expires + d.no_package + d.skipped > 1;
  return (
    <>
      {d.no_package > 0 && <Alert tone="warning">{t('admin.quote_no_package', { n: d.no_package.toLocaleString(formatLocale()) })}</Alert>}
      {many && d.never_expires > 0 && <Alert tone="info">{t('admin.quote_never_expires', { n: d.never_expires.toLocaleString(formatLocale()) })}</Alert>}
      {d.skipped > 0 && <Alert tone="info">{t('admin.quote_skipped', { n: d.skipped.toLocaleString(formatLocale()) })}</Alert>}
      {!d.free && (
        <div className="space-y-2 text-sm">
          {(d.upgrade > 0 || (d.addons ?? 0) > 0) && action === 'extend' && (
            <div className={row}><span className="text-muted">{t('admin.quote_period')}</span><span className="tabular-nums">{creditsText(t, Number((d.credits - d.upgrade - (d.addons ?? 0)).toFixed(1)))}</span></div>
          )}
          {d.upgrade > 0 && (
            <div className={row}><span className="text-muted">{many ? t('admin.quote_upgrade_lines', { n: d.upgraded.toLocaleString(formatLocale()) }) : t('admin.quote_upgrade')}</span><span className="tabular-nums">{creditsText(t, d.upgrade)}</span></div>
          )}
          {(d.addons ?? 0) > 0 && (
            <div className={row}><span className="text-muted">{many ? t('admin.quote_addons_lines', { n: (d.addon_lines ?? 0).toLocaleString(formatLocale()) }) : t('admin.quote_addons')}</span><span className="tabular-nums">{creditsText(t, d.addons ?? 0)}</span></div>
          )}
          <div className={row}><span className="text-muted">{t('admin.cost')}</span>
            <span className="text-right font-medium tabular-nums">{creditsText(t, d.credits)} · {t('admin.balance_after', { n: Number((balance - d.credits).toFixed(1)) })}</span></div>
        </div>
      )}
      {d.free && !isStaff && unlimited && <div className={`${row} text-sm`}><span className="text-muted">{t('admin.cost')}</span><span className="font-medium">{t('admin.plan_free')}</span></div>}
      {!d.free && d.credits > balance && <Alert tone="danger">{t('error.insufficient_credits')}</Alert>}
    </>
  );
}

/** Whether the price of an action is known and affordable. */
export const quoteReady = (q: { data?: LineQuote; isFetching: boolean; error: Error | null }, balance: number) =>
  !!q.data && !q.isFetching && !q.error && (q.data.free || q.data.credits <= balance);

/** Moves a line to another package: its expiry stays, a bigger package costs the difference for the time left. */
export function ChangePackageModal({ line, onClose, onChanged }: { line: User; onClose: () => void; onChanged?: () => void }) {
  const { t } = useI18n();
  const { admin, isStaff } = useAuth();
  const packages = usePackages();
  const change = useChangePackage();
  const toast = useToast();
  const choices = (packages.data ?? []).filter((p) => p.enabled && !p.is_trial && p.id !== line.package_id);
  const current = packages.data?.find((p) => p.id === line.package_id);
  const [picked, setPicked] = useState(0);
  const pkgId = picked || choices[0]?.id || 0;
  const pkg = choices.find((p) => p.id === pkgId);
  const quote = useLineQuote([line.id], 'package', pkgId);
  const [error, setError] = useState<string | null>(null);
  useEffect(() => setError(null), [pkgId]);
  const submit = async () => {
    try {
      const r = await change.mutateAsync({ id: line.id, package_id: pkgId });
      toast(r.charged > 0 ? t('admin.package_changed_charged', { name: pkg?.name ?? '', credits: creditsText(t, r.charged) }) : t('admin.package_changed', { name: pkg?.name ?? '' }));
      if (r.addons_ended?.length) toast(t('admin.addons_ended_package', { names: r.addons_ended.map((a) => a.name).join(', ') }));
      onChanged?.();
      onClose();
    } catch (e) { setError((e as Error).message); }
  };
  return (
    <Modal open onClose={onClose} onSubmit={submit} width={480} title={t('admin.change_package_title', { name: line.username })} description={t('admin.change_package_sub')}
      footer={<><Button onClick={onClose}>{t('admin.cancel')}</Button><Button type="submit" variant="primary" loading={change.isPending} disabled={!pkg || !quoteReady(quote, admin?.credits ?? 0)}>{t('admin.change_package')}</Button></>}>
      {error && <Alert tone="danger">{error}</Alert>}
      {packages.data && choices.length === 0 ? <Alert tone="warning">{t('admin.change_package_none')}</Alert> : <>
        <Field label={t('admin.change_package_to')} hint={t(isStaff ? 'admin.change_package_hint_staff' : 'admin.change_package_hint')}>
          {(id) => (
            <Select id={id} value={pkgId} onChange={(e) => setPicked(Number(e.target.value))}>
              {choices.map((p) => <option key={p.id} value={p.id}>{packageLabel(p, t)}</option>)}
            </Select>
          )}
        </Field>
        <div className="space-y-2 rounded-md border border-border bg-surface-2 p-4 text-sm">
          <div className="flex justify-between gap-4"><span className="text-muted">{t('admin.change_package_now')}</span><span className="text-right">{current?.name ?? t('admin.change_package_no_package')}</span></div>
          <div className="flex justify-between gap-4"><span className="text-muted">{t('admin.change_package_expiry')}</span><span className="text-right">{line.start_hours ? fromFirstUse(waitingDays(line), t) : line.exp_date ? dateTime(line.exp_date) : t('admin.never')}</span></div>
          {pkgId > 0 && <LinePrice quote={quote} action="package" unlimited />}
        </div>
        {(line.addon_ids ?? []).length > 0 && <Alert tone="info">{t('admin.change_package_addons')}</Alert>}
      </>}
    </Modal>
  );
}
