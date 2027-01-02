import { useEffect, useState } from 'react';
import { useSearchParams } from 'react-router';
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { ScrollText } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { fmtTime } from '../lib/format';
import { LiveControl } from './ServerVitals';
import { Alert, Badge, Card, DataTable, EmptyState, PageHeader, SearchInput, Select, Toolbar, type Column, type Tone } from '../components/ui';

// Settings › Maintenance › Logs: the last log lines of the panel and of each
// stream server's agent, without a shell. The lines are kept in memory
// without access data (internal/engine/logring).

interface Sources { panel: boolean; servers: { id: number; name: string; connected: boolean; logs: boolean }[]; addresses: boolean; names: boolean; kept: number; shown: number }
interface Line { at: string; level: 'debug' | 'info' | 'warn' | 'error'; text: string }
const LEVELS = ['debug', 'info', 'warn', 'error'] as const;
const tone: Record<string, Tone> = { debug: 'neutral', info: 'info', warn: 'warning', error: 'danger' };

export function LogsPage() {
  const { t, lang } = useI18n();
  const [sp, setSp] = useSearchParams();
  const set = (k: string, v: string) => setSp((cur) => { const n = new URLSearchParams(cur); if (v) n.set(k, v); else n.delete(k); return n; }, { replace: true });
  const source = sp.get('source') || 'panel';
  const level = (LEVELS as readonly string[]).includes(sp.get('level') ?? '') ? sp.get('level')! : '';
  const q = sp.get('q') ?? '';
  const [text, setText] = useState(q);
  useEffect(() => { const h = setTimeout(() => { if (text !== q) set('q', text); }, 300); return () => clearTimeout(h); }, [text]); // eslint-disable-line react-hooks/exhaustive-deps
  const [live, setLive] = useState(true);
  const sources = useQuery({ queryKey: ['server-logs', 'sources'], refetchInterval: 30_000, queryFn: () => api<Sources>('GET', '/api/admin/server-logs/sources') });
  const lines = useQuery({
    queryKey: ['server-logs', source, level, q], placeholderData: keepPreviousData, refetchInterval: live ? 5_000 : false, retry: false,
    queryFn: () => api<{ lines: Line[] }>('GET', `/api/admin/server-logs?source=${encodeURIComponent(source)}&level=${level}&q=${encodeURIComponent(q)}`),
  });
  const s = sources.data;
  const rows = lines.isError ? [] : [...(lines.data?.lines ?? [])].reverse(); // newest first
  const columns: Column<Line & { n: number }>[] = [
    { key: 'at', header: t('admin.lg_col_time'), width: 'w-28', cell: (l) => <span className="tabular text-[13px] whitespace-nowrap text-text-2" title={new Date(l.at).toLocaleString(lang)}>{fmtTime(new Date(l.at).getTime(), lang, true)}</span> },
    { key: 'level', header: t('admin.lg_col_level'), width: 'w-24', cell: (l) => <Badge tone={tone[l.level] ?? 'neutral'}>{t(`admin.lg_level_${l.level}`)}</Badge> },
    { key: 'text', header: t('admin.lg_col_text'), cell: (l) => <code className="block text-[13px] break-words whitespace-pre-wrap text-text">{l.text}</code> },
  ];
  return (
    <>
      <PageHeader title={t('admin.nav_logs')} description={t('admin.lg_sub')}
        actions={<LiveControl live={live} onToggle={() => setLive((v) => !v)} at={lines.dataUpdatedAt} />} />
      <div className="space-y-5">
        {sources.isError && <Alert tone="danger">{(sources.error as Error).message}</Alert>}
        <Card>
          <Toolbar>
            <Select value={source} onChange={(e) => set('source', e.target.value === 'panel' ? '' : e.target.value)} aria-label={t('admin.lg_source')} className="w-full sm:w-60">
              <option value="panel">{t('admin.lg_source_panel')}</option>
              {(s?.servers ?? []).map((x) => (
                <option key={x.id} value={x.id} disabled={!x.connected || !x.logs}>
                  {x.name}{!x.connected ? ` (${t('admin.lg_server_away')})` : !x.logs ? ` (${t('admin.lg_server_old')})` : ''}
                </option>
              ))}
            </Select>
            <Select value={level} onChange={(e) => set('level', e.target.value)} aria-label={t('admin.lg_col_level')} className="w-full sm:w-52">
              <option value="">{t('admin.lg_level_all')}</option>
              {LEVELS.slice(1).map((l) => <option key={l} value={l}>{t(`admin.lg_level_from_${l}`)}</option>)}
            </Select>
            <SearchInput value={text} onChange={setText} placeholder={t('admin.lg_search')} className="w-full sm:w-72" />
          </Toolbar>
          {lines.isError && <div className="p-5"><Alert tone="warning">{(lines.error as Error).message}</Alert></div>}
          {!lines.isError && (
            <DataTable rows={lines.data ? rows.map((l, n) => ({ ...l, n })) : undefined} loading={lines.isLoading} columns={columns} rowKey={(l) => `${l.at}|${l.n}`} fixed dense
              empty={<EmptyState icon={<ScrollText />} title={level || q ? t('admin.no_results') : t('admin.lg_empty')} />} />
          )}
        </Card>
        <Alert tone="info" title={t('admin.lg_help_title')}>
          {t('admin.lg_help', { kept: (s?.kept ?? 2000).toLocaleString(lang), shown: s?.shown ?? 500 })}{' '}
          {s && !s.addresses && t('admin.lg_help_addresses')}{' '}
          {s && !s.names && t('admin.lg_help_names')}
        </Alert>
      </div>
    </>
  );
}
