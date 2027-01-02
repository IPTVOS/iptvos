import { useEffect, useState } from 'react';
import { Link, useSearchParams } from 'react-router';
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { CircleCheck, ListTree, Siren, TriangleAlert, X } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { dateTime, fmtRelative } from '../lib/format';
import { AlertRules } from './AlertRules';
import {
  Alert, Badge, Button, Card, DataTable, EmptyState, PageHeader, SearchInput, Select, StatCard, Tabs, Toolbar, type Column, type Tone,
} from '../components/ui';

// Streams › Events (internal/events): what goes wrong with the channels and
// the servers, one row per problem. "Now" is what is wrong at this moment.

interface Row {
  id: number; kind: string; severity: 'info' | 'warning' | 'critical'; stream_id: number; server_id: number; provider_id: number; detail: string;
  hits: number; first_at: string; last_at: string; ended_at: string | null; open: boolean; stream_name: string; server_name: string; provider_name: string;
}
interface Data {
  rows: Row[]; more: boolean; hours: number; severities: Record<string, number>; kinds: Record<string, number>; all_kinds: string[]; open: number;
  keep_days: number; max_rows: number; flap_minutes: number; servers: Record<string, string>; providers: Record<string, string>;
  links: { channels: boolean; servers: boolean };
}

const HOURS = [1, 24, 168, 336];
const SEVERITIES = ['critical', 'warning', 'info'] as const;
const tone: Record<string, Tone> = { critical: 'danger', warning: 'warning', info: 'info' };
const FILTERS = ['kind', 'severity', 'server', 'provider', 'stream', 'q'] as const;

export function EventsPage() {
  const { t, lang } = useI18n();
  const [sp, setSp] = useSearchParams();
  const { can } = useAuth();
  const view = sp.get('view') === 'all' ? 'all' : sp.get('view') === 'alerts' && can('settings', 'read') ? 'alerts' : 'now';
  const hours = HOURS.includes(Number(sp.get('hours'))) ? Number(sp.get('hours')) : 24;
  const f = Object.fromEntries(FILTERS.map((k) => [k, sp.get(k) ?? ''])) as Record<(typeof FILTERS)[number], string>;
  const set = (patch: Record<string, string>) => setSp((cur) => {
    const n = new URLSearchParams(cur);
    for (const [k, v] of Object.entries(patch)) { if (v) n.set(k, v); else n.delete(k); }
    return n;
  }, { replace: true });
  const [text, setText] = useState(f.q);
  useEffect(() => { const h = setTimeout(() => { if (text !== f.q) set({ q: text }); }, 300); return () => clearTimeout(h); }, [text]); // eslint-disable-line react-hooks/exhaustive-deps
  const params = new URLSearchParams(FILTERS.filter((k) => f[k]).map((k) => [k, f[k]]));
  if (view === 'now') params.set('view', 'now'); else params.set('hours', String(hours));
  const query = useQuery({
    queryKey: ['events', params.toString()], placeholderData: keepPreviousData, refetchInterval: 10_000, enabled: view !== 'alerts',
    queryFn: () => api<Data>('GET', `/api/admin/events?${params}`),
  });
  const d = query.data;
  const kind = (k: string) => t(`admin.ev_kind_${k}`);
  const narrowed = FILTERS.some((k) => f[k]);
  const names = (m: Record<string, string> | undefined) => Object.entries(m ?? {}).sort((a, b) => a[1].localeCompare(b[1]));
  const span = (from: string, to: string | null) => {
    const min = Math.max(0, Math.round(((to ? new Date(to).getTime() : Date.now()) - new Date(from).getTime()) / 60_000));
    if (min < 1) return t('admin.ev_span_short');
    if (min < 120) return t('admin.ev_span_min', { n: min });
    if (min < 48 * 60) return t('admin.ev_span_hours', { n: Math.round(min / 60) });
    return t('admin.ev_span_days', { n: Math.round(min / 1440) });
  };

  const columns: Column<Row>[] = [
    { key: 'what', header: t('admin.ev_col_what'), cell: (r) => (
      <div className="min-w-0">
        <span className="flex flex-wrap items-center gap-2">
          <Badge tone={tone[r.severity] ?? 'neutral'} dot={r.open} pulse={r.open}>{kind(r.kind)}</Badge>
          {r.hits > 1 && <span className="tabular text-xs font-medium text-text-2" title={t('admin.ev_hits_title', { n: r.hits, min: d?.flap_minutes ?? 15 })}>{t('admin.ev_hits', { n: r.hits })}</span>}
        </span>
        {r.detail && <div className="mt-1 max-w-md truncate text-xs text-muted" title={r.detail}>{r.detail}</div>}
      </div>
    ) },
    { key: 'channel', header: t('admin.col_channel'), cell: (r) => r.stream_id === 0 ? <span className="text-muted">–</span>
      : !r.stream_name ? <span className="text-muted">{t('admin.ev_channel_gone', { id: r.stream_id })}</span>
        : d?.links.channels ? <Link to={`/channels/${r.stream_id}`} className="font-medium text-primary hover:underline">{r.stream_name}</Link>
          : <span className="font-medium text-text">{r.stream_name}</span> },
    { key: 'server', header: t('admin.col_server'), cell: (r) => r.server_id === 0 ? <span className="text-muted">–</span>
      : !r.server_name ? <span className="text-muted">#{r.server_id}</span>
        : d?.links.servers ? <Link to={`/servers/${r.server_id}`} className="text-text-2 hover:text-primary hover:underline">{r.server_name}</Link>
          : <span className="text-text-2">{r.server_name}</span> },
    { key: 'provider', header: t('admin.col_provider'), hideBelow: 'lg', cell: (r) => r.provider_id === 0 || !r.provider_name ? <span className="text-muted">–</span>
      : <button type="button" className="text-left text-text-2 hover:text-primary hover:underline" title={t('admin.ev_only_provider')} onClick={() => set({ provider: String(r.provider_id) })}>{r.provider_name}</button> },
    { key: 'since', header: t('admin.ev_col_since'), hideBelow: 'sm', cell: (r) => <span className="text-[13px] whitespace-nowrap text-text-2" title={dateTime(r.first_at)}>{fmtRelative(r.first_at, lang)}</span> },
    { key: 'state', header: t('admin.ev_col_state'), cell: (r) => r.open
      ? <span className="text-[13px] whitespace-nowrap text-text" title={dateTime(r.last_at)}>{t('admin.ev_open_for', { span: span(r.last_at, null) })}</span>
      : <span className="text-[13px] whitespace-nowrap text-muted" title={dateTime(r.ended_at ?? r.last_at)}>{r.ended_at ? t('admin.ev_ended', { when: fmtRelative(r.ended_at, lang) }) : fmtRelative(r.last_at, lang)}</span> },
  ];

  return (
    <>
      <PageHeader title={t('admin.nav_events')} description={t('admin.ev_sub')}
        tabs={<Tabs value={view} onChange={(v) => set({ view: v === 'now' ? '' : v })} items={[
          { value: 'now', label: t('admin.ev_tab_now'), count: d?.open },
          { value: 'all', label: t('admin.ev_tab_all') },
          ...(can('settings', 'read') ? [{ value: 'alerts' as const, label: t('admin.ev_tab_alerts') }] : []),
        ]} />} />
      {view === 'alerts' ? <AlertRules /> : (
      <div className="space-y-5">
        {query.isError && <Alert tone="danger">{(query.error as Error).message}</Alert>}
        <div className="grid grid-cols-2 items-stretch gap-3 sm:gap-5 xl:grid-cols-4">
          <StatCard icon={view === 'now' ? <Siren /> : <ListTree />} label={t(view === 'now' ? 'admin.ev_tile_now' : 'admin.ev_tile_all')} loading={query.isLoading}
            value={<span className="tabular">{d ? SEVERITIES.reduce((a, s) => a + (d.severities[s] ?? 0), 0).toLocaleString(lang) : '–'}</span>} />
          {SEVERITIES.map((s) => <StatCard key={s} icon={s === 'info' ? <CircleCheck /> : <TriangleAlert />} label={t(`admin.ev_sev_${s}`)} loading={query.isLoading}
            value={<span className="tabular">{(d?.severities[s] ?? 0).toLocaleString(lang)}</span>} />)}
        </div>
        <Card>
          <Toolbar>
            <SearchInput value={text} onChange={setText} placeholder={t('admin.ev_search')} className="w-full sm:w-52" />
            <Select value={f.kind} onChange={(e) => set({ kind: e.target.value })} aria-label={t('admin.ev_filter_kind')} className="w-full sm:w-48">
              <option value="">{t('admin.ev_kind_all')}</option>
              {(d?.all_kinds ?? []).map((k) => <option key={k} value={k}>{kind(k)}{d?.kinds[k] ? ` (${d.kinds[k].toLocaleString(lang)})` : ''}</option>)}
            </Select>
            <Select value={f.severity} onChange={(e) => set({ severity: e.target.value })} aria-label={t('admin.ev_filter_severity')} className="w-full sm:w-48">
              <option value="">{t('admin.ev_sev_all')}</option>
              {SEVERITIES.map((s) => <option key={s} value={s}>{t(`admin.ev_sev_${s}`)}</option>)}
            </Select>
            <Select value={f.server} onChange={(e) => set({ server: e.target.value })} aria-label={t('admin.col_server')} className="w-full sm:w-48">
              <option value="">{t('admin.ev_server_all')}</option>
              {names(d?.servers).map(([id, name]) => <option key={id} value={id}>{name}</option>)}
            </Select>
            <Select value={f.provider} onChange={(e) => set({ provider: e.target.value })} aria-label={t('admin.col_provider')} className="w-full sm:w-48">
              <option value="">{t('admin.ev_provider_all')}</option>
              {names(d?.providers).map(([id, name]) => <option key={id} value={id}>{name}</option>)}
            </Select>
            {view === 'all' && (
              <Select value={hours} onChange={(e) => set({ hours: e.target.value === '24' ? '' : e.target.value })} aria-label={t('admin.ev_filter_time')} className="w-full sm:w-48">
                {HOURS.filter((h) => h <= Math.max(24, (d?.keep_days ?? 14) * 24)).map((h) => <option key={h} value={h}>{t(`admin.ev_hours_${h}`)}</option>)}
              </Select>
            )}
            {f.stream && <Button size="sm" variant="ghost" icon={<X />} onClick={() => set({ stream: '' })} title={t('ui.clear')}>{d?.rows.find((r) => String(r.stream_id) === f.stream)?.stream_name || `#${f.stream}`}</Button>}
            {narrowed && <Button size="sm" variant="ghost" onClick={() => { setText(''); set(Object.fromEntries(FILTERS.map((k) => [k, '']))); }}>{t('ui.an_filters_clear')}</Button>}
          </Toolbar>
          <DataTable rows={d?.rows} loading={query.isLoading} columns={columns} rowKey={(r) => r.id}
            empty={<EmptyState icon={view === 'now' && !narrowed ? <CircleCheck /> : <ListTree />}
              title={narrowed ? t('admin.no_results') : t(view === 'now' ? 'admin.ev_empty_now' : 'admin.ev_empty')}
              description={narrowed ? undefined : t(view === 'now' ? 'admin.ev_empty_now_sub' : 'admin.ev_empty_sub')} />} />
          {d?.more && <p className="border-t border-border px-5 py-3 text-xs text-muted">{t('admin.ev_more', { n: d.rows.length })}</p>}
        </Card>
        <Alert tone="info" title={t('admin.ev_help_title')}>
          {t('admin.ev_help', { days: d?.keep_days ?? 14, max: (d?.max_rows ?? 500000).toLocaleString(lang), min: d?.flap_minutes ?? 15 })}
        </Alert>
      </div>
      )}
    </>
  );
}
