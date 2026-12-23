import { useState, type FormEvent } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Plus, Trash2 } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { fmtRelative } from '../lib/format';
import { Alert, Badge, Button, DataTable, EmptyState, Input, type Column } from './ui';

export interface WhitelistEntry { value: string; last_seen: string | null; last_ip?: string; hits: number; ips: number }
interface Whitelist { entries: WhitelistEntry[]; max: number }

/**
 * Server whitelist of a restream line as a table: each IP / network with its
 * last use. Adding and removing saves right away (PUT {ips}). Used in the
 * customer area and in the admin / reseller panel with their own paths.
 */
export function WhitelistEditor({ getPath, putPath, readOnly }: { getPath: string; putPath: string; readOnly?: boolean }) {
  const { t, lang } = useI18n();
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ['whitelist', getPath], queryFn: () => api<Whitelist>('GET', getPath) });
  const [text, setText] = useState('');
  const entries = q.data?.entries ?? [];
  const save = useMutation({
    mutationFn: (ips: string[]) => api('PUT', putPath, { ips }),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ['whitelist', getPath] }); qc.invalidateQueries({ queryKey: ['account-line'] }); },
  });
  const add = (e: FormEvent) => {
    e.preventDefault();
    const more = text.split(/[\s,;]+/).filter(Boolean);
    if (!more.length) return;
    save.mutate([...entries.map((x) => x.value), ...more], { onSuccess: () => setText('') });
  };
  const columns: Column<WhitelistEntry>[] = [
    { key: 'value', header: t('ui.wl_col_entry'), sortValue: (e) => e.value, cell: (e) => <code className="text-[13px] font-medium text-text">{e.value}</code> },
    {
      key: 'seen', header: t('ui.wl_col_last_seen'), sortValue: (e) => e.last_seen ?? '',
      cell: (e) => e.last_seen
        ? <span className="text-[13px] text-text-2">{fmtRelative(e.last_seen, lang)}{e.value.includes('/') && e.last_ip ? <span className="text-muted"> · {e.last_ip}</span> : null}</span>
        : <Badge tone="neutral">{t('ui.wl_never_seen')}</Badge>,
    },
    { key: 'hits', header: t('ui.wl_col_hits'), align: 'right', hideBelow: 'sm', sortValue: (e) => e.hits, cell: (e) => <span className="tabular text-[13px]">{e.hits.toLocaleString(lang)}</span> },
    {
      key: 'actions', header: <span className="sr-only">{t('ui.wl_remove')}</span>, align: 'right', className: 'w-12',
      cell: (e) => !readOnly && <Button size="icon-sm" variant="ghost" icon={<Trash2 />} aria-label={t('ui.wl_remove')} disabled={save.isPending}
        onClick={() => save.mutate(entries.filter((x) => x.value !== e.value).map((x) => x.value))} />,
    },
  ];
  return (
    <div className="space-y-3">
      {save.error && <Alert tone="danger">{(save.error as Error).message}</Alert>}
      {q.data && entries.length === 0 && <Alert tone="warning">{t('ui.wl_none')}</Alert>}
      {!readOnly && (
        <form onSubmit={add} className="flex flex-wrap gap-2">
          <Input value={text} onChange={(e) => setText(e.target.value)} placeholder="203.0.113.10, 198.51.100.0/24" className="min-w-56 flex-1 font-mono text-[13px]" aria-label={t('ui.wl_add')} />
          <Button type="submit" variant="primary" icon={<Plus />} loading={save.isPending} disabled={!text.trim()}>{t('ui.wl_add')}</Button>
        </form>
      )}
      <DataTable rows={q.data ? entries : undefined} loading={q.isLoading} columns={columns} rowKey={(e) => e.value} pageSize={0}
        empty={<EmptyState title={t('ui.wl_empty')} />} />
      {q.data && <p className="text-xs text-muted">{t('ui.wl_hint', { n: entries.length, max: q.data.max })}</p>}
    </div>
  );
}
