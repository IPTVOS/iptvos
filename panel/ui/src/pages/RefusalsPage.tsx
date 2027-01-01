import { useEffect, useState } from 'react';
import { Link, useNavigate, useSearchParams } from 'react-router';
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { Ban, Cable, Network, ShieldPlus, ShieldX } from 'lucide-react';
import { api } from '../lib/api';
import { useAuth } from '../lib/auth';
import { useI18n } from '../lib/i18n';
import { dateTime, fmtRelative } from '../lib/format';
import { countryName, flag } from '../lib/countries';
import { denialTone } from '../lib/tickets';
import {
  Alert, Badge, Card, CardHeader, DataTable, actionsColumn, EmptyState, Menu, PageHeader, SearchInput, Select, StatCard, Toolbar, type Column, type MenuItem,
} from '../components/ui';
import { NetworkState, useRuleAction } from './SecurityPage';

// Monitor › Refusals (internal/refusals): what the panel refused over all
// lines, as counts per hour, reason, line and address.

interface Row {
  hour: string; reason: string; line_id: number; username: string; ip: string; asn: number; org: string; country: string; hits: number; last_at: string;
}
interface Top { ip?: string; asn: number; org: string; country?: string; hits: number; hosting: boolean }
interface Data {
  hours: number; reasons: Record<string, number>; rows: Row[]; more: boolean; top_ips: Top[]; top_networks: Top[];
  max_per_hour: number; keep_days: number; your_ip: string; names: boolean; since: string;
}

const HOURS = [1, 24, 168, 720];
const TILES = 7; // reasons with a tile of their own, next to the total

export function RefusalsPage() {
  const { t, lang } = useI18n();
  const { can, canWrite } = useAuth();
  const act = useRuleAction();
  const nav = useNavigate();
  const [sp, setSp] = useSearchParams();
  const hours = HOURS.includes(Number(sp.get('hours'))) ? Number(sp.get('hours')) : 24;
  const reason = sp.get('reason') ?? '';
  const q = sp.get('q') ?? '';
  const set = (k: string, v: string) => setSp((cur) => { const n = new URLSearchParams(cur); if (v) n.set(k, v); else n.delete(k); return n; }, { replace: true });
  const [text, setText] = useState(q);
  useEffect(() => { const h = setTimeout(() => { if (text !== q) set('q', text); }, 300); return () => clearTimeout(h); }, [text]); // eslint-disable-line react-hooks/exhaustive-deps
  const query = useQuery({
    // A day is read from the index in milliseconds and follows by itself; weeks are sums over
    // millions of counts: those are fetched when asked for and kept for five minutes.
    queryKey: ['refusals', hours, reason, q], placeholderData: keepPreviousData,
    refetchInterval: hours <= 24 ? 30_000 : false, staleTime: hours <= 24 ? 0 : 5 * 60_000, refetchOnWindowFocus: hours <= 24,
    queryFn: () => api<Data>('GET', `/api/admin/security/refusals?hours=${hours}&reason=${encodeURIComponent(reason)}&q=${encodeURIComponent(q)}`),
  });
  const d = query.data;
  const label = (r: string) => t(`admin.tk_deny_${r}`);
  const reasons = Object.entries(d?.reasons ?? {}).sort((a, b) => b[1] - a[1]);
  const total = reasons.reduce((a, [, n]) => a + n, 0);
  const link = (r: string) => { const n = new URLSearchParams(sp); if (r) n.set('reason', r); else n.delete('reason'); const s = n.toString(); return s ? `/refusals?${s}` : '/refusals'; };
  const seesLines = can('lines', 'read');

  const blockIP = (ip: string) => act('block_ip', ip, t('admin.rf_block_ip_title', { ip }), t('admin.rf_block_ip_desc'));
  const allowIP = (ip: string) => act('allow_ip', ip, t('admin.rf_allow_title', { name: ip }), t('admin.rf_allow_desc'));
  const ipActions = (ip: string): MenuItem[] => [
    { label: t('admin.rf_block_ip'), icon: <Ban />, danger: true, onSelect: () => blockIP(ip) },
    { label: t('admin.rf_allow'), icon: <ShieldPlus />, onSelect: () => allowIP(ip) },
  ];
  const netName = (x: { org: string; asn: number }) => x.org || `AS${x.asn}`;
  const address = (ip: string, country?: string) => ip
    ? <span className="inline-flex items-center gap-1.5">{country && <span title={countryName(country, lang)}>{flag(country)}</span>}<code className="text-[13px] font-medium break-all">{ip}</code></span>
    : <span className="text-muted">{t('admin.rf_other_ips')}</span>;
  const network = (x: { org: string; asn: number }) => x.asn
    ? <span className="text-[13px] text-text-2">{netName(x)}{x.org && <span className="text-muted"> · AS{x.asn}</span>}</span>
    : <span className="text-muted">–</span>;

  const columns: Column<Row>[] = [
    { key: 'when', header: t('admin.rf_col_when'), cell: (r) => <span className="text-[13px] whitespace-nowrap text-text-2" title={dateTime(r.last_at)}>{fmtRelative(r.last_at, lang)}</span> },
    { key: 'reason', header: t('admin.reason'), cell: (r) => <Badge tone={denialTone(r.reason)}>{label(r.reason)}</Badge> },
    {
      key: 'line', header: t('admin.rf_col_line'),
      cell: (r) => r.line_id === 0 ? <span className="text-muted">{t('admin.rf_no_line')}</span>
        : d?.names === false ? <span className="text-text-2">{t('admin.rf_col_line')} #{r.line_id}</span>
          : !r.username ? <span className="text-muted">{t('admin.rf_line_gone')}</span>
          : seesLines ? <Link to={`/lines/${r.line_id}/edit`} className="font-medium text-primary hover:underline">{r.username}</Link> : <span className="font-medium text-text">{r.username}</span>,
    },
    { key: 'ip', header: t('admin.col_ip'), cell: (r) => address(r.ip, r.country) },
    { key: 'net', header: t('admin.sec_col_network'), hideBelow: 'lg', cell: (r) => network(r) },
    { key: 'hits', header: t('admin.rf_col_hits'), align: 'right', cell: (r) => <span className="tabular" title={t('admin.rf_hits_title', { hour: dateTime(r.hour) })}>{r.hits.toLocaleString(lang)}</span> },
    actionsColumn(t('admin.actions'), (r) => {
      const items: MenuItem[] = [
        ...(canWrite && r.ip ? ipActions(r.ip) : []),
        ...(seesLines && r.line_id !== 0 && r.username ? [{ label: t('admin.rf_open_line'), icon: <Cable />, onSelect: () => nav(`/lines/${r.line_id}/edit`) }] : []),
      ];
      return items.length > 0 && <Menu label={t('admin.actions')} items={items} />;
    }),
  ];
  const topIPs: Column<Top>[] = [
    { key: 'ip', header: t('admin.col_ip'), cell: (x) => <div className="min-w-0">{address(x.ip ?? '', x.country)}<div className="text-xs text-muted">{x.asn ? netName(x) : '–'}</div></div> },
    { key: 'hits', header: t('admin.rf_col_hits'), align: 'right', cell: (x) => <span className="tabular">{x.hits.toLocaleString(lang)}</span> },
    actionsColumn(t('admin.actions'), (x) => canWrite && x.ip && <Menu label={t('admin.actions')} items={ipActions(x.ip)} />),
  ];
  const topNets: Column<Top>[] = [
    {
      key: 'net', header: t('admin.sec_col_network'),
      cell: (x) => (
        <span className="flex flex-wrap items-center gap-2">
          <span className="font-medium text-text">{netName(x)}</span>
          {x.org && <span className="text-[13px] text-muted">AS{x.asn}</span>}
          {x.hosting && <span title={t('admin.ln_hosting_title')}><Badge tone="warning">{t('admin.ln_hosting')}</Badge></span>}
          <NetworkState asn={x.asn} />
        </span>
      ),
    },
    { key: 'hits', header: t('admin.rf_col_hits'), align: 'right', cell: (x) => <span className="tabular">{x.hits.toLocaleString(lang)}</span> },
    actionsColumn(t('admin.actions'), (x) => canWrite && <Menu label={t('admin.actions')} items={[
      { label: t('admin.ln_block'), icon: <Ban />, danger: true, onSelect: () => act('block_asn', String(x.asn), t('admin.rf_block_net_title', { name: netName(x) }), t('admin.rf_block_net_desc')) },
      { label: t('admin.rf_allow'), icon: <ShieldPlus />, onSelect: () => act('allow_asn', String(x.asn), t('admin.rf_allow_title', { name: netName(x) }), t('admin.rf_allow_desc')) },
    ]} />),
  ];

  return (
    <>
      <PageHeader title={t('admin.nav_refusals')} description={t('admin.rf_sub')} />
      <div className="space-y-5">
        {query.isError && <Alert tone="danger">{(query.error as Error).message}</Alert>}
        <div className="grid grid-cols-2 items-stretch gap-5 md:grid-cols-4 2xl:grid-cols-8">
          <StatCard icon={<ShieldX />} label={t('admin.rf_all')} value={d ? total.toLocaleString(lang) : '–'} to={link('')} loading={query.isLoading} />
          {reasons.slice(0, TILES).map(([r, n]) => <StatCard key={r} label={label(r)} value={n.toLocaleString(lang)} to={link(r)} />)}
        </div>
        <Card>
          <Toolbar>
            <SearchInput value={text} onChange={setText} placeholder={t('admin.rf_search')} className="w-full sm:w-72" />
            <Select value={reason} onChange={(e) => set('reason', e.target.value)} aria-label={t('admin.reason')} className="w-full sm:w-56">
              <option value="">{t('admin.rf_reason_all')}</option>
              {reasons.map(([r, n]) => <option key={r} value={r}>{label(r)} ({n.toLocaleString(lang)})</option>)}
              {reason && !(reason in (d?.reasons ?? {})) && <option value={reason}>{label(reason)}</option>}
            </Select>
            <Select value={hours} onChange={(e) => set('hours', e.target.value === '24' ? '' : e.target.value)} aria-label={t('admin.rf_time')} className="w-full sm:w-44">
              {HOURS.map((h) => <option key={h} value={h}>{t(`admin.rf_hours_${h}`)}</option>)}
            </Select>
          </Toolbar>
          <DataTable rows={d?.rows} loading={query.isLoading} columns={columns} rowKey={(r) => `${r.hour}|${r.reason}|${r.line_id}|${r.ip}`}
            empty={<EmptyState icon={<ShieldX />} title={t('admin.rf_empty')} description={t('admin.rf_empty_sub')} />} />
          {d?.more && <p className="border-t border-border px-5 py-3 text-xs text-muted">{t('admin.rf_more', { n: d.rows.length })}</p>}
        </Card>
        <div className="grid items-stretch gap-5 lg:grid-cols-2">
          <Card className="h-full">
            <CardHeader icon={<Ban />} title={t('admin.rf_top_ips')} description={t('admin.rf_top_ips_sub')} />
            <DataTable rows={d?.top_ips} loading={query.isLoading} columns={topIPs} rowKey={(x) => x.ip ?? ''} empty={<EmptyState title={t('admin.rf_empty')} />} />
          </Card>
          <Card className="h-full">
            <CardHeader icon={<Network />} title={t('admin.rf_top_networks')} description={t('admin.rf_top_networks_sub')} />
            <DataTable rows={d?.top_networks} loading={query.isLoading} columns={topNets} rowKey={(x) => x.asn} empty={<EmptyState title={t('admin.rf_empty')} />} />
          </Card>
        </div>
        <Alert tone="info" title={t('admin.rf_help_title')}>
          {t('admin.rf_help', { days: d?.keep_days ?? 30, max: (d?.max_per_hour ?? 10000).toLocaleString(lang) })}
        </Alert>
      </div>
    </>
  );
}
