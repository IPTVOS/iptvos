import { useEffect, useMemo, useState } from 'react';
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ArrowDownLeft, ArrowUpRight, BadgeCheck, Coins, RotateCcw, ShieldAlert, ShieldCheck, Undo2 } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { fmtDate, fmtRelative, formatLocale } from '../lib/format';
import { fmtMoney } from '../lib/money';
import type { CreditReason, LedgerCheck, LedgerRow, LedgerSummary } from '../lib/types';
import { creditReason } from './AccountsPage';
import { Alert, Badge, Button, Card, CardBody, CardGrid, DataTable, EmptyState, SearchInput, Select, StatCard, Toolbar, useToast, type Column } from '../components/ui';

const REASONS: CreditReason[] = ['purchase', 'sale', 'topup', 'adjust', 'transfer_in', 'transfer_out', 'line_create', 'line_extend', 'line_package', 'line_addon', 'line_refund', 'plan_fee', 'sub_fee', 'account_closed', 'opening'];

const PAGE = 500;

/** Owner: every credit booking (immutable ledger), totals and the integrity check. */
export function LedgerTab() {
  const { t, lang } = useI18n();
  const toast = useToast();
  const qc = useQueryClient();
  const [q, setQ] = useState('');
  const [dq, setDq] = useState(''); // debounced search
  useEffect(() => { const h = setTimeout(() => setDq(q.trim()), 250); return () => clearTimeout(h); }, [q]);
  const [reason, setReason] = useState('');
  const summary = useQuery({ queryKey: ['ledger-summary'], queryFn: () => api<LedgerSummary>('GET', '/api/admin/ledger/summary') });
  const pages = useInfiniteQuery({
    queryKey: ['ledger', dq, reason], initialPageParam: 0,
    queryFn: ({ pageParam }) => api<LedgerRow[]>('GET', `/api/admin/ledger?${new URLSearchParams({ limit: String(PAGE), ...(dq ? { q: dq } : {}), ...(reason ? { reason } : {}), ...(pageParam ? { before: String(pageParam) } : {}) })}`),
    getNextPageParam: (last) => (last.length === PAGE ? last[last.length - 1].id : undefined),
  });
  const rows = useMemo(() => pages.data?.pages.flat(), [pages.data]);
  const check = useMutation({
    mutationFn: () => api<LedgerCheck>('POST', '/api/admin/ledger/check'),
    onSuccess: (c) => {
      qc.invalidateQueries({ queryKey: ['ledger-summary'] });
      toast(c.ok ? t('admin.ledger_check_ok', { n: c.rows }) : t('admin.ledger_check_bad'), c.ok ? 'success' : 'error');
    },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  const tot = summary.data?.totals;
  const last = check.data ?? summary.data?.check ?? null;
  const currency = rows?.find((r) => r.currency)?.currency || 'EUR';

  const columns = useMemo<Column<LedgerRow>[]>(() => [
    { key: 'date', header: t('admin.col_date'), cell: (r) => <span className="text-text-2" title={fmtDate(r.created_at, lang)}>{fmtRelative(r.created_at, lang)}</span> },
    { key: 'account', header: t('admin.ledger_account'), cell: (r) => <span className="font-medium">{r.account_name || `#${r.account_id}`}</span> },
    {
      key: 'what', header: t('admin.ledger_booking'), cell: (r) => (
        <div className="min-w-0">
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
            <span>{creditReason(t, r)}</span>
            {r.value_cents != null && r.value_cents > 0 && <Badge tone="info">{fmtMoney(r.value_cents, r.currency || currency, lang)}</Badge>}
            {r.refunded && <Badge>{t('admin.credit_refunded')}</Badge>}
          </div>
          {r.note && r.note !== r.line_name && <div className="mt-0.5 max-w-md break-words text-xs text-text-2">{r.note}</div>}
        </div>
      ),
    },
    { key: 'by', header: t('admin.ledger_by'), hideBelow: 'md', cell: (r) => <span className="text-text-2">{r.actor_name || <span className="text-muted">{t('admin.ledger_system')}</span>}</span> },
    {
      key: 'delta', header: t('admin.ledger_delta'), align: 'right',
      cell: (r) => <span className={`tabular font-semibold ${r.delta > 0 ? 'text-success' : 'text-danger'}`}>{r.delta > 0 ? '+' : ''}{r.delta.toLocaleString(formatLocale())}</span>,
    },
    { key: 'balance', header: t('admin.ledger_balance'), align: 'right', hideBelow: 'sm', cell: (r) => <span className="tabular text-text-2">{r.balance.toLocaleString(formatLocale())}</span> },
    { key: 'id', header: '#', align: 'right', hideBelow: 'lg', cell: (r) => <span className="tabular text-xs text-muted" title={`tx ${r.tx_id}`}>{r.id}</span> },
  ], [t, lang, currency]);

  return (
    <div className="space-y-4">
      <CardGrid>
        <StatCard label={t('admin.ledger_issued')} value={tot ? tot.issued.toLocaleString(formatLocale()) : '–'} loading={summary.isLoading} icon={<ArrowDownLeft />} accent="green"
          sub={tot && tot.values.length > 0 ? t('admin.ledger_value', { v: tot.values.map((m) => fmtMoney(m.cents, m.currency || currency, lang)).join(' + ') }) : undefined} />
        <StatCard label={t('admin.ledger_consumed')} value={tot ? tot.consumed.toLocaleString(formatLocale()) : '–'} loading={summary.isLoading} icon={<ArrowUpRight />} accent="orange" />
        <StatCard label={t('admin.ledger_refunded')} value={tot ? tot.refunded.toLocaleString(formatLocale()) : '–'} loading={summary.isLoading} icon={<Undo2 />} accent="violet"
          sub={summary.data ? t('admin.ledger_refund_window', { n: summary.data.refund_minutes }) : undefined} />
        <StatCard label={t('admin.ledger_outstanding')} value={tot ? tot.outstanding.toLocaleString(formatLocale()) : '–'} loading={summary.isLoading} icon={<Coins />} accent="blue"
          sub={tot && tot.closed > 0 ? t('admin.ledger_outstanding_closed', { n: tot.closed }) : t('admin.ledger_outstanding_sub')} />
      </CardGrid>

      <Card>
        <CardBody className="flex flex-wrap items-center gap-3">
          {last == null ? <BadgeCheck className="size-5 text-muted" /> : last.ok ? <ShieldCheck className="size-5 text-success" /> : <ShieldAlert className="size-5 text-danger" />}
          <div className="min-w-0 flex-1 text-[13px]">
            <div className="font-medium text-text">
              {last == null ? t('admin.ledger_check_none') : last.ok ? t('admin.ledger_check_ok', { n: last.rows }) : t('admin.ledger_check_bad')}
            </div>
            <div className="text-muted">{last ? t('admin.ledger_checked_at', { when: fmtRelative(last.checked_at, lang) }) + ' · ' : ''}{t('admin.ledger_check_desc')}</div>
          </div>
          <Button size="sm" icon={<RotateCcw />} loading={check.isPending} onClick={() => check.mutate()}>{t('admin.ledger_check_now')}</Button>
        </CardBody>
        {last && !last.ok && (
          <div className="px-5 pb-4">
            <Alert tone="danger" title={t('admin.ledger_check_bad')}>
              <ul className="list-disc pl-4">
                {last.broken_at != null && <li>{last.broken_at < 0 ? t('admin.ledger_bad_tail') : t('admin.ledger_bad_row', { id: last.broken_at })}</li>}
                {last.unbalanced.length > 0 && <li>{t('admin.ledger_bad_tx', { ids: last.unbalanced.join(', ') })}</li>}
                {last.mismatch.length > 0 && <li>{t('admin.ledger_bad_accounts', { ids: last.mismatch.join(', ') })}</li>}
              </ul>
            </Alert>
          </div>
        )}
      </Card>

      <Card>
        <Toolbar>
          <SearchInput value={q} onChange={setQ} placeholder={t('admin.ledger_search')} />
          <Select value={reason} onChange={(e) => setReason(e.target.value)} className="w-auto" aria-label={t('admin.ledger_kind')}>
            <option value="">{t('admin.ledger_all_kinds')}</option>
            {REASONS.map((r) => <option key={r} value={r}>{t(`admin.credit_kind_${r}`)}</option>)}
          </Select>
          <span className="ml-auto text-xs text-muted">{t('admin.ledger_immutable')}</span>
        </Toolbar>
        <DataTable rows={rows} columns={columns} rowKey={(r) => r.id} loading={pages.isLoading}
          empty={<EmptyState icon={<Coins />} title={t('admin.no_credit_history')} />} />
        {pages.hasNextPage && (
          <div className="flex justify-center border-t border-border p-3">
            <Button loading={pages.isFetchingNextPage} onClick={() => { void pages.fetchNextPage(); }}>{t('admin.orders_older')}</Button>
          </div>
        )}
      </Card>
    </div>
  );
}
