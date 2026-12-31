import { useState } from 'react';
import { Landmark, TicketPercent } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { fmtMoney } from '../lib/money';
import { Button, Field, Input, Segmented } from '../components/ui';

export interface PayChoice { method: '11pay' | 'manual'; coupon: string; total?: number }
interface Quote { valid: boolean; price_cents: number; discount_cents: number; total_cents: number }

/**
 * Payment method (crypto / manual) and coupon of a renewal or shop order.
 * The coupon is checked on "Apply"; the order uses it only when valid.
 */
export function PayOptions({ pay11, manual, coupons, scope, packageId, check, currency, value, onChange }: {
  pay11: boolean; manual: boolean; coupons: boolean; scope: 'renew' | 'shop'; packageId: number; currency: string;
  /** prices the whole order with a code; without it the package alone */
  check?: (code: string) => Promise<{ valid: boolean; total_cents: number }>;
  value: PayChoice; onChange: (v: PayChoice) => void;
}) {
  const { t, lang } = useI18n();
  const [code, setCode] = useState('');
  const [state, setState] = useState<'idle' | 'ok' | 'bad'>('idle');
  const [err, setErr] = useState('');
  const [busy, setBusy] = useState(false);
  const apply = async () => {
    setBusy(true); setErr('');
    try {
      const q = check ? await check(code) : await api<Quote>('POST', '/api/account/quote', { code, scope, package_id: packageId });
      setState(q.valid ? 'ok' : 'bad');
      onChange({ ...value, coupon: q.valid ? code : '', total: q.valid ? q.total_cents : undefined });
    } catch (e) {
      // a failed check is no valid coupon
      setState('bad'); setErr((e as Error).message);
      onChange({ ...value, coupon: '', total: undefined });
    } finally { setBusy(false); }
  };
  const multiple = pay11 && manual;
  if (!coupons && !multiple) return null;
  return (
    <div className="space-y-3">
      {multiple && (
        <Field label={t('account.pay_method')}>
          {() => <Segmented value={value.method} onChange={(m) => onChange({ ...value, method: m })} options={[
            { value: '11pay' as const, label: '11Pay' },
            { value: 'manual' as const, label: <span className="flex items-center gap-1.5"><Landmark className="size-4" />{t('account.pay_method_manual')}</span> },
          ]} />}
        </Field>
      )}
      {coupons && (
        <Field label={t('account.coupon')} hint={state === 'ok' && value.total !== undefined ? t('account.coupon_ok', { total: fmtMoney(value.total, currency, lang) }) : state === 'bad' ? err || t('account.coupon_bad') : undefined}>
          {(id) => (
            <div className="flex gap-2">
              <Input id={id} value={code} onChange={(e) => { setCode(e.target.value.toUpperCase()); setState('idle'); setErr(''); onChange({ ...value, coupon: '', total: undefined }); }}
                className="w-48 font-mono uppercase" placeholder={t('account.coupon_ph')} aria-invalid={state === 'bad'} />
              <Button icon={<TicketPercent />} loading={busy} disabled={!code.trim()} onClick={apply}>{t('account.coupon_apply')}</Button>
            </div>
          )}
        </Field>
      )}
    </div>
  );
}

/** Payment details for a manual order: what to pay and the reference. */
export function ManualPayment({ info, ref8, amount }: { info?: string; ref8: string; amount: string }) {
  const { t } = useI18n();
  return (
    <div className="space-y-2 rounded-md border border-border bg-surface-2 p-3 text-sm">
      <p className="text-text-2">{t('account.manual_how', { amount, ref: ref8 })}</p>
      {info && <pre className="font-mono text-xs whitespace-pre-wrap text-text">{info}</pre>}
      <p className="text-[13px] text-muted">{t('account.order_manual_days')}</p>
    </div>
  );
}
