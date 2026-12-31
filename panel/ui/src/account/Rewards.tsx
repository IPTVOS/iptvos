import { useEffect, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Check, Copy, Gift, Send, Share2, Users } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { fmtDate } from '../lib/format';
import { fmtMoney } from '../lib/money';
import { Button, Card, CardBody, CardHeader, Skeleton, cn, EmptyState } from '../components/ui';
import type { Rewards, Session } from './types';

// Invite friends, earn a balance that pays part of the next order.

export interface RewardEntry { id: number; delta: number; balance: number; reason: string; order_ref?: string; other?: string; note?: string; created_at: string }
export interface RewardStats { balance_cents: number; earned_cents: number; invited: number; rewarded: number }

export const useRewardLog = (enabled: boolean) => useQuery({ queryKey: ['account-rewards'], enabled, queryFn: () => api<{ stats: RewardStats; log: RewardEntry[]; rewards: Rewards }>('GET', '/api/account/rewards') });

const REF_KEY = 'iptvos.ref';

/** The invitation code of the link a visitor came with (kept 30 days). */
export function storedRef(): string {
  try {
    const v = JSON.parse(localStorage.getItem(REF_KEY) || 'null') as { code: string; at: number } | null;
    return v && Date.now() - v.at < 30 * 86_400_000 ? v.code : '';
  } catch { return ''; }
}
export function rememberRef(code: string) {
  try { if (/^[A-Z0-9]{4,16}$/i.test(code)) localStorage.setItem(REF_KEY, JSON.stringify({ code: code.toUpperCase(), at: Date.now() })); } catch { /* private window */ }
}
export function forgetRef() { try { localStorage.removeItem(REF_KEY); } catch { /* ignore */ } }

/** Remembers ?ref=CODE from the address (any page of the shop or the account). */
export function useCaptureRef() {
  useEffect(() => {
    const code = new URLSearchParams(location.search).get('ref');
    if (code) rememberRef(code);
  }, []);
}

/** What an invitation brings, shown on the sign-up (GET /api/shop/ref/{code}). */
export function useInvite(code: string) {
  return useQuery({ queryKey: ['invite', code], enabled: !!code, staleTime: 600_000,
    queryFn: () => api<{ valid: boolean; name?: string; referred_cents?: number; currency?: string }>('GET', `/api/shop/ref/${encodeURIComponent(code)}`) });
}

export function InviteCard({ s }: { s: Session }) {
  const { t, lang } = useI18n();
  const rw = s.rewards;
  const [open, setOpen] = useState(false);
  const [copied, setCopied] = useState(false);
  const log = useRewardLog(!!rw?.enabled);
  if (!rw?.enabled) return null;
  const cur = rw.currency;
  const link = `${location.origin}/shop?ref=${rw.code}`;
  const money = (c: number) => fmtMoney(c, cur, lang);
  const copy = async () => { try { await navigator.clipboard.writeText(link); setCopied(true); setTimeout(() => setCopied(false), 1500); } catch { /* no clipboard */ } };
  const text = encodeURIComponent(t('account.rw_share_text', { name: s.server_name, amount: money(rw.referred_cents), link }));
  const share = async () => { try { if (navigator.share) await navigator.share({ title: s.server_name, text: t('account.rw_share_text', { name: s.server_name, amount: money(rw.referred_cents), link }) }); else copy(); } catch { /* cancelled */ } };
  const reason = (e: RewardEntry) => e.reason === 'referral' ? t('account.rw_r_referral', { who: e.other ?? '' }) : e.reason === 'referred' ? t('account.rw_r_referred') : e.reason === 'loyalty' ? t('account.rw_r_loyalty')
    : e.reason === 'share' ? t('account.rw_r_share', { who: e.other ?? '' }) : e.reason === 'expired' ? t('account.rw_r_expired')
    : e.reason === 'spent' ? t('account.rw_r_spent', { ref: e.order_ref?.slice(0, 8) ?? '' }) : e.reason === 'released' ? t('account.rw_r_released') : e.note || t('account.rw_r_manual');
  return (
    <Card>
      <CardHeader icon={<Gift />} title={t('account.rw_title')} description={rw.referrer_cents > 0 || rw.referred_cents > 0
        ? t('account.rw_sub', { you: money(rw.referrer_cents), friend: money(rw.referred_cents) }) : t('account.rw_sub_plain')} />
      <CardBody className="space-y-4">
        <div className="grid gap-3 sm:grid-cols-3">
          <div className="rounded-lg bg-surface-2 p-3"><p className="text-xs text-text-2">{t('account.rw_balance')}</p><p className="text-xl font-semibold text-text tabular">{money(rw.balance_cents)}</p></div>
          <div className="rounded-lg bg-surface-2 p-3"><p className="text-xs text-text-2">{t('account.rw_invited')}</p>{log.data ? <p className="text-xl font-semibold text-text tabular">{log.data.stats.invited}</p> : log.isError ? <p className="text-xl font-semibold text-text tabular">–</p> : <Skeleton className="mt-1 h-6 w-12" />}</div>
          <div className="rounded-lg bg-surface-2 p-3"><p className="text-xs text-text-2">{t('account.rw_earned')}</p>{log.data ? <p className="text-xl font-semibold text-text tabular">{money(log.data.stats.earned_cents)}</p> : log.isError ? <p className="text-xl font-semibold text-text tabular">–</p> : <Skeleton className="mt-1 h-6 w-20" />}</div>
        </div>
        <div>
          <p className="mb-1.5 text-sm font-medium text-text">{t('account.rw_your_link')}</p>
          <div className="flex flex-wrap gap-2">
            <code className="min-w-0 flex-1 truncate rounded-md border border-border bg-surface px-3 py-2 text-sm">{link}</code>
            <Button icon={copied ? <Check /> : <Copy />} onClick={copy}>{copied ? t('account.rw_copied') : t('account.rw_copy')}</Button>
            <Button variant="primary" icon={<Share2 />} onClick={share}>{t('account.rw_share')}</Button>
          </div>
          <div className="mt-2 flex flex-wrap gap-3 text-sm">
            <a className="text-primary hover:underline" target="_blank" rel="noreferrer" href={`https://wa.me/?text=${text}`}>WhatsApp</a>
            <a className="text-primary hover:underline" target="_blank" rel="noreferrer" href={`https://t.me/share/url?url=${encodeURIComponent(link)}&text=${text}`}>Telegram</a>
            <a className="text-primary hover:underline" href={`mailto:?subject=${encodeURIComponent(s.server_name)}&body=${text}`}><Send className="mr-1 inline size-3.5" />{t('account.email')}</a>
          </div>
          <p className="mt-2 text-xs text-text-2">{t('account.rw_how', { pct: rw.max_spend_percent })}{rw.loyalty_percent > 0 ? ' ' + t('account.rw_loyalty', { pct: rw.loyalty_percent }) : ''}</p>
        </div>
        <button type="button" className="flex items-center gap-1.5 text-sm font-medium text-primary hover:underline" onClick={() => setOpen(!open)}><Users className="size-4" />{open ? t('account.rw_hide_log') : t('account.rw_show_log')}</button>
        {open && (
          log.isLoading ? <Skeleton className="h-24" /> : log.isError ? <p className="text-sm text-danger">{(log.error as Error).message}</p>
          : !log.data?.log.length ? <EmptyState title={t('account.rw_no_log')} /> : (
            <ul className="divide-y divide-border rounded-md border border-border text-sm">
              {log.data.log.map((e) => (
                <li key={e.id} className="flex items-center gap-3 px-3 py-2">
                  <span className="min-w-0 flex-1 truncate">{reason(e)}</span>
                  <span className="text-xs text-text-2">{fmtDate(e.created_at, lang)}</span>
                  <span className={cn('tabular font-medium', e.delta > 0 ? 'text-success' : 'text-text')}>{e.delta > 0 ? '+' : ''}{money(e.delta)}</span>
                </li>
              ))}
            </ul>
          )
        )}
      </CardBody>
    </Card>
  );
}

/** "Pay part with my balance" – on the checkout and the renewal, for prices in the balance's currency. */
export function UseRewards({ rewards, currency, value, onChange }: { rewards?: Rewards; currency: string; value: boolean; onChange: (v: boolean) => void }) {
  const { t, lang } = useI18n();
  if (!rewards?.enabled || rewards.balance_cents <= 0 || rewards.currency !== currency) return null;
  return (
    <label className={cn('flex cursor-pointer items-center gap-3 rounded-md border p-3.5 transition-colors', value ? 'border-primary bg-primary-soft' : 'border-border hover:bg-surface-3')}>
      <input type="checkbox" className="size-4 accent-[var(--primary)]" checked={value} onChange={(e) => onChange(e.target.checked)} />
      <Gift className="size-5 shrink-0 text-primary" />
      <span className="min-w-0 flex-1">
        <span className="block text-sm font-medium text-text">{t('account.rw_use', { amount: fmtMoney(rewards.balance_cents, currency, lang) })}</span>
        <span className="block text-xs text-text-2">{rewards.max_spend_percent < 100 ? t('account.rw_use_hint_pct', { pct: rewards.max_spend_percent }) : t('account.rw_use_hint')}</span>
      </span>
    </label>
  );
}
