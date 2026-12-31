import { useEffect, useState } from 'react';
import { Link } from 'react-router';
import { ChevronLeft, ChevronRight, Film, LifeBuoy, Link2, Radar, Radio, Replace, Server } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { useCatalogEntries, useCheckEntry, useProviders, type CatalogQuery } from '../lib/queries';
import type { CatalogEntry, ProbeResult } from '../lib/types';
import { Alert, Badge, Button, Checkbox, DataTable, actionsColumn, EmptyState, Modal, SearchInput, Segmented, Select, useToast, type Column } from '../components/ui';
import { Logo } from './ChannelsPage';
import { CheckResult } from './ProvidersPage';

/**
 * Where the picked entry goes: the channel's main source, a new backup, or a
 * backup slot (index) that is replaced.
 */
export type PickerSlot = 'main' | 'add' | number;

const PER_PAGE = 50;

/**
 * "Provider streams": search the cached playlists of every enabled provider
 * and use an entry as the channel's source or as a backup. Nothing is saved
 * here – the editor's form takes the pick and its Save persists it.
 */
export function ProviderStreamPicker({ channelName, providerId, slot, inUse, backupsFull, onUseSource, onAddBackup, onClose }: {
  channelName: string;
  /** The channel's provider: preselected in the filter (0 = all). */
  providerId: number;
  slot: PickerSlot;
  /** URLs the channel already has (main source and backups): no duplicates. */
  inUse: string[];
  backupsFull: boolean;
  /** headers: the request headers the playlist names for the entry. */
  onUseSource: (url: string, providerId: number, headers: { ua: string; referer: string }) => void;
  onAddBackup: (url: string, providerId: number) => void;
  onClose: () => void;
}) {
  const { t, lang } = useI18n();
  const toast = useToast();
  const providers = useProviders();
  const check = useCheckEntry();
  const [q, setQ] = useState(channelName.trim());
  const [debounced, setDebounced] = useState(q);
  const [provider, setProvider] = useState(providerId);
  const [type, setType] = useState<CatalogQuery['type']>('live');
  const [working, setWorking] = useState(false);
  const [page, setPage] = useState(1);
  const [results, setResults] = useState<Record<string, ProbeResult>>({});
  const [checkingUrl, setCheckingUrl] = useState<string | null>(null);
  useEffect(() => { const h = setTimeout(() => setDebounced(q.trim()), 300); return () => clearTimeout(h); }, [q]);
  useEffect(() => setPage(1), [debounced, provider, type, working]);

  const entries = useCatalogEntries({ q: debounced, type, provider, filter: working ? 'working' : 'all', page, per_page: PER_PAGE });
  const data = entries.data;
  const [hasVOD, setHasVOD] = useState(false); // once seen, the Live / VOD switch stays
  useEffect(() => { if (data?.has_vod) setHasVOD(true); }, [data?.has_vod]);
  const pages = data ? Math.max(1, Math.ceil(data.total / data.per_page)) : 1;
  const from = data && data.total > 0 ? (data.page - 1) * data.per_page + 1 : 0;
  const to = data ? Math.min(data.total, data.page * data.per_page) : 0;

  const runCheck = async (e: CatalogEntry) => {
    setCheckingUrl(e.url);
    try {
      const r = await check.mutateAsync({ id: e.provider_id, url: e.url });
      setResults((m) => ({ ...m, [e.url]: r }));
    } catch (err) { toast((err as Error).message, 'error'); } finally { setCheckingUrl(null); }
  };
  const use = (e: CatalogEntry) => { onUseSource(e.url, e.provider_id, { ua: e.user_agent ?? '', referer: e.referer ?? '' }); onClose(); };
  const add = (e: CatalogEntry) => { onAddBackup(e.url, e.provider_id); toast(t('admin.pick_added', { name: e.name })); };

  // The primary action depends on where the picker was opened from.
  const primaryLabel = slot === 'main' ? t('admin.pick_use_source') : slot === 'add' ? t('admin.pick_add_backup') : t('admin.pick_use_backup', { n: slot + 1 });
  const primaryIcon = slot === 'add' ? <LifeBuoy /> : <Replace />;
  const primary = (e: CatalogEntry) => (slot === 'add' ? add(e) : use(e));
  const primaryDisabled = (e: CatalogEntry) => (slot === 'add' ? backupsFull || inUse.includes(e.url) : inUse.includes(e.url));

  const columns: Column<CatalogEntry>[] = [
    {
      key: 'name', header: t('admin.col_name'),
      cell: (e) => (
        <div className="flex min-w-0 items-center gap-3">
          <Logo url={e.logo} />
          <div className="min-w-0">
            <div className="flex items-center gap-1.5">
              <span className="max-w-64 truncate font-medium text-text">{e.name}</span>
              {e.type === 'vod' && <Badge tone="info">VOD</Badge>}
            </div>
            <div className="max-w-64 truncate text-xs text-muted">{e.group || '–'}</div>
          </div>
        </div>
      ),
    },
    {
      key: 'provider', header: t('admin.provider'), hideBelow: 'md',
      cell: (e) => <span className="flex items-center gap-1.5 text-[13px] text-text-2"><Server className="size-3.5 shrink-0 text-muted" /><span className="max-w-40 truncate">{e.provider_name}</span></span>,
    },
    {
      key: 'check', header: t('admin.last_check'),
      cell: (e) => {
        const r = results[e.url] ?? e.check;
        return checkingUrl === e.url
          ? <span className="flex items-center gap-1.5 text-[13px] text-text-2"><Radar className="size-3.5 animate-pulse text-primary" />{t('admin.checking')}</span>
          : r ? <CheckResult r={r} compact /> : <span className="text-xs text-muted">–</span>;
      },
    },
    {
      key: 'used', header: t('admin.pick_used_by'), hideBelow: 'lg',
      cell: (e) => e.used_by.length === 0 ? <span className="text-xs text-muted">{t('admin.entry_unused')}</span> : (
        <div className="flex max-w-56 flex-wrap gap-1">
          {e.used_by.map((s) => (
            <Link key={s.id} to={`/channels/${s.id}`} className="inline-flex max-w-full items-center gap-1 rounded-md bg-surface-3 px-1.5 py-0.5 text-xs text-text-2 hover:text-primary hover:underline">
              <Link2 className="size-3 shrink-0" /><span className="truncate">{s.name}</span>
            </Link>
          ))}
        </div>
      ),
    },
    actionsColumn(t('admin.actions'), (e) => (
        <div className="flex flex-wrap items-center justify-end gap-1 sm:flex-nowrap">
          <Button size="sm" variant="primary" icon={primaryIcon} disabled={primaryDisabled(e)} onClick={() => primary(e)}>{primaryLabel}</Button>
          {slot !== 'add' && (
            <Button size="sm" icon={<LifeBuoy />} disabled={backupsFull || inUse.includes(e.url)} onClick={() => add(e)}
              title={backupsFull ? t('admin.pick_backups_full') : inUse.includes(e.url) ? t('admin.pick_in_use') : undefined}>{t('admin.pick_add_backup')}</Button>
          )}
          <Button size="sm" icon={<Radar />} disabled={!!checkingUrl} loading={checkingUrl === e.url} onClick={() => runCheck(e)} aria-label={t('admin.check')} title={t('admin.check')} />
        </div>
      ),
    'w-px whitespace-nowrap'),
  ];

  return (
    <Modal open onClose={onClose} width={1040} title={t('admin.pick_title')} description={t('admin.pick_sub')}
      footer={<Button onClick={onClose}>{t('admin.cancel')}</Button>}>
      <div className="flex flex-wrap items-center gap-2">
        <SearchInput value={q} onChange={setQ} placeholder={t('admin.pick_search')} className="w-full sm:w-64" />
        <div className="w-full sm:w-56">
          <Select value={provider} onChange={(e) => setProvider(Number(e.target.value))} aria-label={t('admin.provider')}>
            <option value={0}>{t('admin.all_providers')}</option>
            {(providers.data ?? []).filter((p) => p.enabled).map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
          </Select>
        </div>
        {hasVOD && (
          <Segmented<CatalogQuery['type']> value={type} onChange={setType} size="sm" options={[
            { value: 'live', label: <><Radio className="size-3.5" />{t('admin.type_live')}</> },
            { value: 'vod', label: <><Film className="size-3.5" />{t('admin.type_vod')}</> },
          ]} />
        )}
        <Checkbox checked={working} onChange={setWorking} label={t('admin.pick_working_only')} />
      </div>
      {entries.error && <Alert tone="danger">{(entries.error as Error).message}</Alert>}
      {data && data.missing.length > 0 && <Alert tone="info">{t('admin.pick_missing', { names: data.missing.join(', ') })}</Alert>}
      <div className="-mx-6 border-t border-border">
        <DataTable rows={data?.entries} columns={columns} rowKey={(e) => `${e.provider_id}:${e.url}`} loading={entries.isLoading} pageSize={0}
          empty={<EmptyState icon={<Server />} title={t('admin.no_results')} description={data && data.missing.length > 0 && data.total === 0 && data.missing.length === (providers.data ?? []).filter((p) => p.enabled).length ? t('admin.pick_no_providers') : undefined} />} />
      </div>
      {data && data.total > 0 && (
        <div className="flex items-center justify-between text-[13px] text-muted">
          <span>{t('admin.pick_showing', { from: from.toLocaleString(lang), to: to.toLocaleString(lang), total: data.total.toLocaleString(lang) })}</span>
          <div className="flex items-center gap-2">
            <span className="tabular">{page} / {pages}</span>
            <button type="button" aria-label={t('ui.prev_page')} disabled={page <= 1} onClick={() => setPage(page - 1)}
              className="flex size-7 items-center justify-center rounded-md border border-border-strong text-text-2 hover:bg-surface-2 disabled:opacity-40"><ChevronLeft className="size-4" /></button>
            <button type="button" aria-label={t('ui.next_page')} disabled={page >= pages} onClick={() => setPage(page + 1)}
              className="flex size-7 items-center justify-center rounded-md border border-border-strong text-text-2 hover:bg-surface-2 disabled:opacity-40"><ChevronRight className="size-4" /></button>
          </div>
        </div>
      )}
    </Modal>
  );
}
