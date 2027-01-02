import { useEffect, useMemo, useState } from 'react';
import { Link, useParams } from 'react-router';
import { ArrowLeft, ChevronDown, ChevronLeft, ChevronRight, ChevronUp, GitCompareArrows, Link2, ListPlus, Radar, RefreshCw, Replace, Server, Trash2, Unlink } from 'lucide-react';
import { useQueryClient } from '@tanstack/react-query';
import { useI18n } from '../lib/i18n';
import { ModeCards } from './ChannelMode';
import type { RunMode } from '../lib/runMode';
import { ServerPicker } from './ServerPicker';
import { AccountCard, Expiry, storedAccount } from './ProviderAccount';
import { ProviderLoginsCard, useProviderLogins, type PoolUse } from './ProviderLogins';
import { useAuth } from '../lib/auth';
import { fmtRelative } from '../lib/format';
import {
  useAddEntries, useApplyEntry, useBouquets, useBulk, useCategories, useCheckEntry, useProviderEntries, useProviders, useRefreshProvider, useStreams, type EntryQuery,
} from '../lib/queries';
import type { MissingSource, ProbeResult, Provider, ProviderDiff, ProviderEntry } from '../lib/types';
import {
  Alert, Badge, BulkBar, Button, MultiSelect, Card, CardBody, CardHeader, CheckList, DataTable, Modal, EmptyState, Field, Input, PageHeader, SearchInput, Segmented, Select, Switch, Toolbar,
  cn, useConfirm, useToast, type Column,
} from '../components/ui';
import { Logo } from './ChannelsPage';
import { CheckResult, ConnectionUsage, limitFromLine } from './ProvidersPage';
import { TitleSyncButton } from './TitleSync';
import { AutoAddCard } from './ProviderAuto';
import { useSelection } from '../lib/listState';

type Filter = 'all' | 'unused' | 'used' | 'match';

export function ProviderPage() {
  const { id: idStr } = useParams();
  const id = Number(idStr);
  const { t, lang } = useI18n();
  const { canWrite, admin } = useAuth();
  const isAdmin = admin?.role === 'owner' || admin?.role === 'admin';
  const logins = useProviderLogins(id, isAdmin && id > 0);
  const toast = useToast();
  const providers = useProviders();
  const provider = providers.data?.find((p) => p.id === id);
  const refresh = useRefreshProvider();
  const check = useCheckEntry();

  const [q, setQ] = useState('');
  const [debounced, setDebounced] = useState('');
  const [group, setGroup] = useState('');
  const [filter, setFilter] = useState<Filter>('all');
  const [page, setPage] = useState(1);
  const [checkingUrl, setCheckingUrl] = useState<string | null>(null);
  const [apply, setApply] = useState<{ entry: ProviderEntry; mode: 'replace' | 'create' } | null>(null);
  // several entries at once (rows of any page stay selected): added as channels in one go
  const { selection, selected, clear } = useSelection();
  const [seen, setSeen] = useState<Map<string, ProviderEntry>>(new Map());
  const [adding, setAdding] = useState(false);

  useEffect(() => { const h = setTimeout(() => setDebounced(q), 250); return () => clearTimeout(h); }, [q]);
  useEffect(() => setPage(1), [debounced, group, filter]);
  const query: EntryQuery = { q: debounced, group, filter, page };
  const entries = useProviderEntries(id, query);
  const data = entries.data;
  const pages = data ? Math.max(1, Math.ceil(data.total / data.per_page)) : 1;
  useEffect(() => { if (data?.entries.length) setSeen((m) => { const n = new Map(m); for (const e of data.entries) n.set(e.url, e); return n; }); }, [data]);
  const picked = [...selected].map((u) => seen.get(String(u))).filter((e): e is ProviderEntry => !!e);

  const runCheck = async (e: ProviderEntry) => {
    setCheckingUrl(e.url);
    try {
      const r = await check.mutateAsync({ id, url: e.url });
      toast(r.ok ? t('admin.provider_check_ok', { name: e.name }) : `${e.name}: ${r.error}`, r.ok ? 'success' : 'error');
    } catch (err) { toast((err as Error).message, 'error'); } finally { setCheckingUrl(null); }
  };
  const reload = async () => {
    try { await refresh.mutateAsync(id); toast(t('admin.provider_refreshed')); } catch (err) { toast((err as Error).message, 'error'); }
  };

  const columns: Column<ProviderEntry>[] = [
    {
      key: 'name', header: t('admin.col_name'),
      cell: (e) => (
        <div className="flex min-w-0 items-center gap-3">
          <Logo url={e.logo} />
          <div className="min-w-0">
            <div className="flex items-center gap-1.5">
              <span className="max-w-72 truncate font-medium text-text">{e.name}</span>
              {e.type === 'vod' && <Badge tone="info">VOD</Badge>}
            </div>
            <div className="max-w-72 truncate text-xs text-muted">{e.group}</div>
          </div>
        </div>
      ),
    },
    {
      key: 'status', header: t('admin.col_status'), hideBelow: 'md',
      cell: (e) => (
        <div className="flex max-w-64 flex-wrap gap-1">
          {e.used_by.map((s) => <Badge key={s.id} tone="success"><Link2 className="size-3" />{s.name}</Badge>)}
          {e.used_by.length === 0 && e.match && <Badge tone="warning" className="max-w-full truncate" >≈ {e.match.name}</Badge>}
          {e.used_by.length === 0 && !e.match && <span className="text-xs text-muted">{t('admin.entry_unused')}</span>}
        </div>
      ),
    },
    {
      key: 'check', header: t('admin.last_check'),
      cell: (e) => checkingUrl === e.url
        ? <span className="flex items-center gap-1.5 text-text-2"><Radar className="size-3.5 animate-pulse text-primary" />{t('admin.checking')}</span>
        : e.check ? <CheckResult r={e.check} /> : <span className="text-xs text-muted">{t('admin.not_checked')}</span>,
    },
    {
      key: 'actions', header: <span className="sr-only">{t('admin.actions')}</span>, align: 'right', className: 'w-44',
      // the frequent actions as visible buttons, not behind a menu
      cell: (e) => canWrite && (
        <div className="flex items-center justify-end gap-1">
          <Button size="sm" variant="secondary" icon={<Radar />} disabled={!!checkingUrl} loading={checkingUrl === e.url} onClick={() => runCheck(e)}>
            {t('admin.check')}
          </Button>
          <Button size="icon-sm" variant="ghost" icon={<ListPlus />} aria-label={t('admin.add_as_channel')} title={t('admin.add_as_channel')} onClick={() => setApply({ entry: e, mode: 'create' })} />
          <Button size="icon-sm" variant="ghost" icon={<Replace />} aria-label={t('admin.replace_channel')} title={t('admin.replace_channel')} onClick={() => setApply({ entry: e, mode: 'replace' })} />
        </div>
      ),
    },
  ];

  return (
    <>
      <Link to="/providers" className="mb-3 inline-flex items-center gap-1 text-sm text-muted hover:text-text"><ArrowLeft className="size-3.5" />{t('admin.nav_providers')}</Link>
      <PageHeader title={provider?.name ?? '…'} description={provider && <code className="text-xs">{provider.host}</code>}
        actions={canWrite && <>{provider && <TitleSyncButton providerId={provider.id} />}<Button icon={<RefreshCw />} loading={refresh.isPending} onClick={reload}>{t('admin.provider_refresh')}</Button></>} />

      {provider && <ProviderSummary p={provider} fetchedAt={data?.fetched_at} lang={lang} pool={logins.data?.pool} />}
      {provider && <AccountCard providerId={provider.id} ourLimit={provider.max_connections} stored={provider.account} />}
      {provider && isAdmin && <ProviderLoginsCard provider={provider} />}
      {provider && <AutoAddCard provider={provider} />}
      {provider && provider.missing_sources.length > 0 && <MissingSourcesCard list={provider.missing_sources} />}
      {provider && <DiffCard diff={provider.last_diff} at={provider.last_diff_at} onShowNew={() => { setFilter('unused'); setGroup(''); }} />}
      <Alert tone="info" className="mb-4">{t('admin.check_one_by_one')}</Alert>
      {entries.error && <Alert tone="danger" className="mb-4">{(entries.error as Error).message}</Alert>}

      <Card>
        <div className="border-b border-border p-3">
          <Toolbar>
            <SearchInput value={q} onChange={setQ} placeholder={t('admin.search')} className="w-full sm:w-64" />
            <div className="w-full sm:w-64">
              <Select value={group} onChange={(e) => setGroup(e.target.value)} aria-label={t('admin.group')}>
                <option value="">{t('admin.all_groups')}</option>
                {(data?.groups ?? []).map((g) => <option key={g.name} value={g.name}>{g.name} ({g.count})</option>)}
              </Select>
            </div>
            <Segmented<Filter> value={filter} onChange={setFilter} size="sm" options={[
              { value: 'all', label: t('admin.filter_all') },
              { value: 'unused', label: t('admin.filter_unused') },
              { value: 'used', label: t('admin.filter_used') },
              { value: 'match', label: t('admin.filter_match') },
            ]} />
          </Toolbar>
        </div>
        <DataTable rows={data?.entries} columns={columns} rowKey={(e) => e.url} loading={entries.isLoading} pageSize={0} selection={canWrite ? selection : undefined}
          empty={<EmptyState icon={<Server />} title={t('admin.no_results')} />} />
        {data && data.total > 0 && (
          <div className="flex items-center justify-between border-t border-border px-4 py-2.5 text-[13px] text-muted">
            <span>{t('admin.n_entries', { n: data.total.toLocaleString(lang) })}</span>
            <div className="flex items-center gap-2">
              <span className="tabular">{page} / {pages}</span>
              <button type="button" aria-label={t('ui.prev_page')} disabled={page <= 1} onClick={() => setPage(page - 1)}
                className="flex size-7 items-center justify-center rounded-md border border-border-strong text-text-2 hover:bg-surface-2 disabled:opacity-40"><ChevronLeft className="size-4" /></button>
              <button type="button" aria-label={t('ui.next_page')} disabled={page >= pages} onClick={() => setPage(page + 1)}
                className="flex size-7 items-center justify-center rounded-md border border-border-strong text-text-2 hover:bg-surface-2 disabled:opacity-40"><ChevronRight className="size-4" /></button>
            </div>
          </div>
        )}
      </Card>
      {canWrite && (
        <BulkBar count={selected.size} label={t('admin.t_bulk_selected', { n: selected.size })} clearLabel={t('admin.cancel')} onClear={clear}>
          <Button size="sm" variant="ghost" icon={<ListPlus />} onClick={() => setAdding(true)}>{t('admin.add_as_channels', { n: selected.size })}</Button>
        </BulkBar>
      )}
      {adding && <BulkAddModal providerId={id} entries={picked} onClose={() => setAdding(false)} onDone={clear} />}
      {apply && <ApplyDrawer providerId={id} entry={apply.entry} mode={apply.mode} onClose={() => setApply(null)} />}
    </>
  );
}

function ProviderSummary({ p, fetchedAt, lang, pool }: { p: Provider; fetchedAt?: string; lang: string; pool?: PoolUse[] | null }) {
  const { t } = useI18n();
  const cell = 'rounded-lg border border-border bg-surface p-4';
  const label = 'mb-1 text-xs text-muted';
  const acc = storedAccount(p.account);
  const kinds = p.entry_live + p.entry_movies + p.entry_series > 0;
  const kind = (n: number, key: string) => (
    <div className={cell}><div className={label}>{t(key)}</div><div className="text-lg font-semibold tabular">{n.toLocaleString(lang)}</div></div>
  );
  return (
    <div className="mb-4 grid grid-cols-2 gap-3 sm:grid-cols-3 xl:grid-cols-4">
      <div className={cell}>
        <div className={label}>{t('admin.col_connections')}</div>
        <ConnectionUsage p={p} pool={pool} />
        {limitFromLine(p) && <div className="mt-1 text-xs text-muted" title={t('admin.provider_max_auto_hint')}>{t('admin.provider_limit_from_line')}</div>}
      </div>
      <div className={cell}>
        <div className={label}>{t('admin.provider_entries')}</div>
        <div className="text-lg font-semibold tabular">{p.entry_count.toLocaleString(lang)}</div>
        {!kinds && p.entry_count > 0 && <div className="text-xs text-muted">{t('admin.provider_kinds_pending')}</div>}
      </div>
      {kinds && kind(p.entry_live, 'admin.provider_kind_live')}
      {kinds && kind(p.entry_movies, 'admin.provider_kind_movies')}
      {kinds && kind(p.entry_series, 'admin.provider_kind_series')}
      {acc?.auth && (
        <div className={cell}><div className={label}>{t('admin.col_expires')}</div><Expiry a={acc} long /></div>
      )}
      <div className={cell}><div className={label}>{t('admin.nav_streams')}</div><div className="text-lg font-semibold tabular">{p.stream_count.toLocaleString(lang)}</div></div>
      <div className={cell}>
        <div className={label}>{t('admin.playlist_loaded')}</div>
        <div className="text-sm font-medium">{fetchedAt ? fmtRelative(fetchedAt, lang) : '–'}</div>
        <div className="text-xs text-muted">{p.enforce_limit ? t('admin.limit_enforced') : t('admin.limit_not_enforced')}</div>
      </div>
    </div>
  );
}

/** What the last reload changed: "+12 new, −3 gone, 5 renamed" with the names behind each count. */
function DiffCard({ diff, at, onShowNew }: { diff: ProviderDiff | null; at: string | null; onShowNew: () => void }) {
  const { t, lang } = useI18n();
  const [open, setOpen] = useState<'added' | 'removed' | 'renamed' | 'url_changed' | null>(null);
  if (!diff) return null;
  const kinds = [
    { k: 'added' as const, n: diff.added_count, tone: 'success' as const, sign: '+', label: t('admin.pdiff_added') },
    { k: 'removed' as const, n: diff.removed_count, tone: 'danger' as const, sign: '−', label: t('admin.pdiff_removed') },
    { k: 'renamed' as const, n: diff.renamed_count, tone: 'info' as const, sign: '', label: t('admin.pdiff_renamed') },
    { k: 'url_changed' as const, n: diff.url_changed_count, tone: 'warning' as const, sign: '', label: t('admin.pdiff_url_changed') },
  ];
  const empty = kinds.every((x) => x.n === 0);
  const names = (k: NonNullable<typeof open>): string[] => {
    if (k === 'renamed') return diff.renamed.map((r) => `${r.from} → ${r.to}`);
    return diff[k].map((e) => (e.group ? `${e.name} · ${e.group}` : e.name));
  };
  const shown = open ? names(open) : [];
  const total = open ? kinds.find((x) => x.k === open)!.n : 0;
  return (
    <Card className="mb-4">
      <CardHeader icon={<GitCompareArrows />} title={t('admin.pdiff_title')}
        description={at ? t('admin.pdiff_sub', { time: fmtRelative(at, lang), previous: fmtRelative(diff.previous, lang) }) : undefined}
        actions={diff.added_count > 0 && <Button size="sm" variant="ghost" onClick={onShowNew}>{t('admin.pdiff_show_unused')}</Button>} />
      <CardBody className="space-y-3">
        {empty ? <p className="text-[13px] text-muted">{t('admin.pdiff_none')}</p> : (
          <div className="flex flex-wrap gap-2">
            {kinds.filter((x) => x.n > 0).map((x) => (
              <button key={x.k} type="button" onClick={() => setOpen(open === x.k ? null : x.k)} aria-expanded={open === x.k}
                className={cn('flex items-center gap-1.5 rounded-md border px-2.5 py-1.5 text-[13px] hover:bg-surface-2', open === x.k ? 'border-primary/40 bg-primary-soft' : 'border-border')}>
                <Badge tone={x.tone}>{x.sign}{x.n.toLocaleString(lang)}</Badge>
                <span>{x.label}</span>
                {open === x.k ? <ChevronUp className="size-3.5 text-muted" /> : <ChevronDown className="size-3.5 text-muted" />}
              </button>
            ))}
          </div>
        )}
        {open && (
          <ul className="max-h-64 columns-1 gap-x-6 overflow-y-auto rounded-md border border-border bg-surface-2 p-3 text-[13px] sm:columns-2">
            {shown.map((n, i) => <li key={i} className="truncate py-0.5" title={n}>{n}</li>)}
            {total > shown.length && <li className="py-0.5 text-muted">{t('admin.pdiff_more', { n: (total - shown.length).toLocaleString(lang) })}</li>}
          </ul>
        )}
      </CardBody>
    </Card>
  );
}

/** Channels whose entry disappeared from the playlist: flagged, never deleted. */
function MissingSourcesCard({ list }: { list: MissingSource[] }) {
  const { t, lang } = useI18n();
  const [all, setAll] = useState(false);
  const shown = all ? list : list.slice(0, 8);
  const { canWrite } = useAuth();
  const bulk = useBulk('streams');
  const qc = useQueryClient();
  const confirm = useConfirm();
  const toast = useToast();
  const remove = async () => {
    const ids = list.map((m) => m.id); // the ones on the screen, not what a reload finds meanwhile
    if (!await confirm({ title: t('admin.psrc_remove_title', { n: ids.length }), description: t('admin.psrc_remove_desc'), confirmLabel: t('admin.psrc_remove'), cancelLabel: t('admin.cancel'), danger: true })) return;
    let ok = 0;
    try {
      for (let i = 0; i < ids.length; i += 500) ok += (await bulk.mutateAsync({ ids: ids.slice(i, i + 500), action: 'delete' })).ok;
      toast(t('admin.psrc_removed', { n: ok }), ok === ids.length ? 'success' : 'error');
    } catch (e) { toast((e as Error).message, 'error'); }
    void qc.invalidateQueries({ queryKey: ['providers'] });
  };
  return (
    <Card className="mb-4 border-danger/40">
      <CardHeader icon={<Unlink />} accent="red" title={t('admin.psrc_missing_title', { n: list.length })} description={t('admin.psrc_missing_sub')}
        actions={canWrite && <Button size="sm" variant="danger-ghost" icon={<Trash2 />} loading={bulk.isPending} onClick={remove}>{t('admin.psrc_remove')}</Button>} />
      <CardBody>
        <ul className="divide-y divide-border text-[13px]">
          {shown.map((m) => (
            <li key={m.id} className="flex items-center gap-3 py-1.5">
              <Link to={`/channels/${m.id}`} className="min-w-0 flex-1 truncate font-medium text-text hover:underline">{m.name}</Link>
              {!m.enabled && <Badge>{t('admin.disabled_flag')}</Badge>}
              <span className="shrink-0 text-xs text-muted">{t('admin.psrc_missing_since', { time: fmtRelative(m.since, lang) })}</span>
            </li>
          ))}
        </ul>
        {list.length > 8 && <Button size="sm" variant="ghost" className="mt-2" onClick={() => setAll(!all)}>{all ? t('admin.pdiff_less') : t('admin.pdiff_more', { n: list.length - 8 })}</Button>}
      </CardBody>
    </Card>
  );
}

/** Replace a channel's source with the entry, or add the entry as a new channel. */
function ApplyDrawer({ providerId, entry, mode: initialMode, onClose }: { providerId: number; entry: ProviderEntry; mode: 'replace' | 'create'; onClose: () => void }) {
  const { t } = useI18n();
  const toast = useToast();
  const apply = useApplyEntry();
  const check = useCheckEntry();
  const streams = useStreams();
  const cats = useCategories();
  const [mode, setMode] = useState(initialMode);
  const [result, setResult] = useState<ProbeResult | null>(entry.check);
  const [target, setTarget] = useState<number>(entry.match?.id ?? 0);
  const [search, setSearch] = useState('');
  const [takeLogo, setTakeLogo] = useState(false);
  const [restart, setRestart] = useState(true);
  const [name, setName] = useState(entry.name);
  const [nameSync, setNameSync] = useState(false);
  const [serverIds, setServerIds] = useState<number[]>([]);
  const [runMode, setRunMode] = useState<RunMode>('on_demand');
  const sameGroup = (cats.data ?? []).find((c) => c.name === entry.group && c.category_type === entry.type);
  const [catIds, setCatIds] = useState<number[]>(sameGroup ? [sameGroup.id] : []);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => { if (sameGroup && catIds.length === 0) setCatIds([sameGroup.id]); }, [sameGroup]); // eslint-disable-line react-hooks/exhaustive-deps

  const targetStream = streams.data?.find((s) => s.id === target);
  const candidates = useMemo(() => {
    const n = search.trim().toLowerCase();
    if (!n) return [];
    return (streams.data ?? []).filter((s) => s.name.toLowerCase().includes(n) || s.stream_slug.includes(n)).slice(0, 8);
  }, [streams.data, search]);

  const runCheck = async () => {
    setError(null);
    try { setResult(await check.mutateAsync({ id: providerId, url: entry.url })); } catch (e) { setError((e as Error).message); }
  };

  const submit = async () => {
    setError(null);
    try {
      if (mode === 'replace') {
        if (!target) { setError(t('admin.pick_channel')); return; }
        const r = await apply.mutateAsync({ id: providerId, body: { url: entry.url, stream_id: target, take_logo: takeLogo, restart } });
        toast(r.restarted ? t('admin.source_replaced_restarted', { name: r.stream.name }) : t('admin.source_replaced', { name: r.stream.name }));
      } else {
        const r = await apply.mutateAsync({ id: providerId, body: { url: entry.url, create: { name: name.trim(), category_ids: catIds, name_sync: nameSync, server_ids: serverIds, ...(entry.type === 'live' && { run_mode: runMode }) } } });
        toast(t('admin.channel_added', { name: r.stream.name }));
      }
      onClose();
    } catch (e) { setError((e as Error).message); }
  };

  return (
    <Modal open onClose={onClose} onSubmit={submit} width={560} title={entry.name} description={entry.group}
      footer={<>
        <Button onClick={onClose}>{t('admin.cancel')}</Button>
        <Button type="submit" variant="primary" loading={apply.isPending} disabled={mode === 'replace' && !target}>
          {mode === 'replace' ? t('admin.replace_source') : t('admin.add_channel')}
        </Button>
      </>}>
      {error && <Alert tone="danger">{error}</Alert>}
      <Segmented<'replace' | 'create'> value={mode} onChange={setMode} options={[
        { value: 'replace', label: t('admin.replace_channel') }, { value: 'create', label: t('admin.add_as_channel') },
      ]} />

      <section className="space-y-3 rounded-lg border border-border bg-surface-2 p-4">
        <div className="flex items-center justify-between gap-3">
          <h3 className="text-xs font-semibold tracking-wide text-muted uppercase">{t('admin.stream_check')}</h3>
          <Button size="sm" icon={<Radar />} loading={check.isPending} onClick={runCheck}>{result ? t('admin.check_again') : t('admin.check_now')}</Button>
        </div>
        {result ? <CheckResult r={result} /> : <p className="text-[13px] text-muted">{t('admin.check_before_replace')}</p>}
        {result && !result.ok && <Alert tone="warning">{t('admin.check_failed_warning')}</Alert>}
      </section>

      {mode === 'replace' ? (
        <>
          <Field label={t('admin.target_channel')} hint={t('admin.target_channel_hint')}>
            {(id) => (
              <div className="space-y-2">
                {targetStream && (
                  <div className="flex items-center gap-3 rounded-md border border-primary/40 bg-primary-soft px-3 py-2">
                    <Logo url={targetStream.logo_url} />
                    <div className="min-w-0 flex-1">
                      <div className="truncate font-medium">{targetStream.name}</div>
                      <code className="block truncate text-xs text-muted">{targetStream.source_url.replace(/\/\/[^/]*@/, '//')}</code>
                    </div>
                    {entry.match?.id === targetStream.id && <Badge tone="warning">{t('admin.name_match')}</Badge>}
                  </div>
                )}
                <Input id={id} value={search} onChange={(e) => setSearch(e.target.value)} placeholder={t('admin.search_channel')} />
                {candidates.length > 0 && (
                  <div className="max-h-64 overflow-y-auto rounded-md border border-border">
                    {candidates.map((s) => (
                      <button key={s.id} type="button" onClick={() => { setTarget(s.id); setSearch(''); }}
                        className={cn('flex w-full items-center gap-3 px-3 py-2 text-left text-sm hover:bg-surface-2', s.id === target && 'bg-primary-soft')}>
                        <Logo url={s.logo_url} size={22} />
                        <span className="flex-1 truncate">{s.name}</span>
                        <span className="text-xs text-muted">{s.category_name}</span>
                      </button>
                    ))}
                  </div>
                )}
              </div>
            )}
          </Field>
          <Switch checked={takeLogo} onChange={setTakeLogo} label={t('admin.take_logo')} disabled={!entry.logo} />
          <Switch checked={restart} onChange={setRestart} label={t('admin.restart_now')} description={t('admin.restart_now_desc')} />
        </>
      ) : (
        <>
          <Field label={t('admin.col_name')} required>{(id) => <Input id={id} value={name} onChange={(e) => setName(e.target.value)} maxLength={200} />}</Field>
          <Field label={t('admin.nav_categories')} hint={sameGroup ? undefined : t('admin.no_matching_category', { group: entry.group })}>
            {() => (
              <CheckList value={catIds} onChange={setCatIds} maxHeight={220} searchPlaceholder={t('admin.search')} emptyLabel={t('admin.no_results')}
                options={(cats.data ?? []).filter((c) => c.category_type === entry.type).map((c) => ({ id: c.id, label: c.name }))} />
            )}
          </Field>
          {entry.type === 'live' && <Field label={t('admin.rm_title')}>{() => <ModeCards value={runMode} onChange={setRunMode} />}</Field>}
          <Switch checked={nameSync} onChange={setNameSync} label={t('admin.title_sync_switch')} description={t('admin.title_sync_switch_desc')} />
          <Field label={t('admin.sp_label')}>{() => <ServerPicker value={serverIds} onChange={setServerIds} titles={entry.type === 'live' ? undefined : 'only'} />}</Field>
        </>
      )}
    </Modal>
  );
}

/** Adds the selected entries as channels in one go (#provider bulk add): each into the category
 *  of its group (created when missing); entries whose source is a channel already are skipped;
 *  films go into the library. */
function BulkAddModal({ providerId, entries, onClose, onDone }: { providerId: number; entries: ProviderEntry[]; onClose: () => void; onDone: () => void }) {
  const { t } = useI18n();
  const toast = useToast();
  const add = useAddEntries();
  const [nameSync, setNameSync] = useState(false);
  const [serverIds, setServerIds] = useState<number[]>([]);
  const cats = useCategories();
  const bouquets = useBouquets();
  // the category: '' = each entry's provider group, 'new' = a new one by name, else an existing one's id
  const [cat, setCat] = useState('');
  const [catName, setCatName] = useState('');
  const [bouquetIds, setBouquetIds] = useState<number[]>([]);
  const types = new Set<string>(entries.map((e) => e.type));
  const groups = [...new Set(entries.map((e) => e.group || '–'))];
  const ok = entries.length > 0 && (cat !== 'new' || catName.trim() !== '');
  const go = async () => {
    try {
      const r = await add.mutateAsync({ id: providerId, body: { urls: entries.map((e) => e.url), name_sync: nameSync, server_ids: serverIds,
        ...(cat === 'new' ? { category_name: catName.trim() } : cat ? { category_id: Number(cat) } : {}), bouquet_ids: bouquetIds } });
      toast(t('admin.provider_bulk_added', { created: r.created, skipped: r.skipped }), 'success');
      onDone();
      onClose();
    } catch (e) { toast((e as Error).message, 'error'); }
  };
  return (
    <Modal open onClose={onClose} onSubmit={go} width={620} title={t('admin.add_as_channels', { n: entries.length })}
      description={t('admin.t_bulk_selected', { n: entries.length })}
      footer={<><Button onClick={onClose}>{t('admin.cancel')}</Button><Button type="submit" variant="primary" icon={<ListPlus />} loading={add.isPending} disabled={!ok}>{t('admin.add_as_channels', { n: entries.length })}</Button></>}>
      <div className="space-y-4">
        <Field label={t('admin.col_category')} hint={cat === '' ? t('admin.provider_bulk_desc', { groups: groups.slice(0, 4).join(', ') + (groups.length > 4 ? ' …' : '') }) : types.size > 1 ? t('admin.provider_bulk_cat_mixed') : undefined}>
          {(id) => <Select id={id} value={cat} onChange={(e) => setCat(e.target.value)}>
            <option value="">{t('admin.provider_bulk_cat_group')}</option>
            <option value="new">{t('admin.provider_bulk_cat_new')}</option>
            {(cats.data ?? []).filter((c) => types.has(c.category_type) && !c.auto).map((c) => <option key={c.id} value={c.id}>{c.name}{types.size > 1 ? ` (${c.category_type === 'vod' ? 'VOD' : 'TV'})` : ''}</option>)}
          </Select>}
        </Field>
        {cat === 'new' && <Field label={t('admin.import_category_name')}>{(id) => <Input id={id} value={catName} maxLength={100} onChange={(e) => setCatName(e.target.value)} />}</Field>}
        <Field label={t('admin.nav_bouquets')} hint={t('admin.provider_bulk_bouquets_hint')}>
          {() => <MultiSelect options={(bouquets.data ?? []).map((b) => ({ id: b.id, label: b.name }))} value={bouquetIds} onChange={setBouquetIds} placeholder={t('admin.import_no_bouquet')} removeLabel={t('admin.remove')} />}
        </Field>
        <Switch checked={nameSync} onChange={setNameSync} label={t('admin.title_sync_switch')} description={t('admin.title_sync_switch_desc')} />
        <Field label={t('admin.sp_label')}>{() => <ServerPicker value={serverIds} onChange={setServerIds} titles={types.size === 1 && types.has('live') ? undefined : types.has('live') ? 'also' : 'only'} />}</Field>
        <p className="text-xs text-muted">{t('admin.provider_bulk_skip')}</p>
      </div>
    </Modal>
  );
}
